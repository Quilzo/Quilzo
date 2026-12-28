// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
)

// Records staff bring in from a spreadsheet: the jobs a business already has
// on its books, a register of instruments, last year's samples.
//
// Each belongs to an account, as any record does, and is that person's from
// then on: shown, changed, exported and erased as though they had written it
// that day. What a row may fill in is what the collection's rules let
// somebody write: its owner when they add one, or staff.

// MaxBrought is how many records of a collection may be ones staff brought
// in. The site reads a collection whole to draw it.
const MaxBrought = 10000

// Brings is the fields a row may fill in, in the collection's order: a file
// is not one a spreadsheet holds.
func (c *Collection) Brings() []string {
	may := append(c.Creatable(), c.FieldsFor(Who{Kind: Staff}, Change)...)
	var out []string
	for _, fl := range c.Fields {
		if fl.Kind != form.File && slices.Contains(may, fl.Name) {
			out = append(out, fl.Name)
		}
	}
	return out
}

// TakeRow checks what a row says for the fields it may fill in, each as its
// kind, and answers the values to keep.
func (c *Collection) TakeRow(values map[string]string) (map[string]string, error) {
	sub, err := form.AcceptShare(c.asForm(c.Brings()), values, "", time.Now())
	if err != nil {
		return nil, err
	}
	return sub.Values, nil
}

// Row is a record to bring in: whose it is to be, and what it says, checked
// by TakeRow. Line is where in the spreadsheet it was.
type Row struct {
	Owner  string
	Values map[string]string
	Line   int
}

// says is what makes two records of one person's say the same, as far as a
// row can say it.
func says(owner string, fields []string, values map[string]string) string {
	var b strings.Builder
	b.WriteString(owner)
	for _, f := range fields {
		b.WriteString("|" + strconv.Quote(values[f]))
	}
	return b.String()
}

// Fresh is the rows that say what no record kept says already. The same
// spreadsheet brought in twice adds nothing the second time, and two rows
// alike in one spreadsheet are two records.
func (c *Collection) Fresh(kept []Record, rows []Row) []Row {
	fields := c.Brings()
	there := map[string]int{}
	for _, r := range kept {
		there[says(r.Owner, fields, r.Values)]++
	}
	var out []Row
	for _, row := range rows {
		if key := says(row.Owner, fields, row.Values); there[key] > 0 {
			there[key]--
			continue
		}
		out = append(out, row)
	}
	return out
}

// Room is how many more of the collection's records staff may bring in,
// beside those kept.
func Room(kept []Record) int {
	return max(0, MaxBrought-(len(kept)-Counted(kept)))
}

// ErrTooMany is more rows than there is room for.
type ErrTooMany struct {
	Rows, Room int
	Title      string
}

func (e ErrTooMany) Error() string {
	return fmt.Sprintf("this would add %d records, and %s has room for %d more brought in from a spreadsheet (%d in all)",
		e.Rows, e.Title, e.Room, MaxBrought)
}

// Bring adds every row that says something new (Fresh), or none of them. It
// is asked under the store's hold, so the same spreadsheet sent twice at
// once adds its rows once. A person has looked at what they bring in, so
// none of them waits for one.
func (s *Store) Bring(c *Collection, rows []Row) ([]Record, error) {
	done, err := s.hold()
	if err != nil {
		return nil, err
	}
	defer done()
	have, _, err := s.all(c.Name)
	if err != nil {
		return nil, err
	}
	rows = c.Fresh(have, rows)
	if room := Room(have); len(rows) > room {
		return nil, ErrTooMany{Rows: len(rows), Room: room, Title: c.Title}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	for _, row := range rows {
		if err := s.checkLinks(c, Taken{Values: row.Values}, nil); err != nil {
			return nil, fmt.Errorf("line %d: %w", row.Line, err)
		}
	}
	b := batch{Collection: c.Name}
	if b.ID, err = collection.NewID(); err != nil {
		return nil, err
	}
	// Records of one moment go by their ids, so these are the order of the
	// spreadsheet. All are of the moment they came: a total shown a second
	// before (totals.go) has none of them in it, and has to know.
	ids := make([]string, len(rows))
	for i := range ids {
		if ids[i], err = collection.NewID(); err != nil {
			return nil, err
		}
	}
	slices.Sort(ids)
	now := s.now().UTC()
	var taken map[string]int
	if c.Places != nil {
		taken = c.Places.taken(have, "")
	}
	out := make([]Record, 0, len(rows))
	for i, row := range rows {
		r := Record{ID: ids[i], Collection: c.Name, Owner: row.Owner, Values: maps.Clone(row.Values), Created: now, Updated: now, Brought: b.ID}
		r.written(c)
		r.Held = false
		if c.Places != nil {
			if err := c.fits(taken, r); err != nil {
				return nil, fmt.Errorf("line %d: %w", row.Line, err)
			}
			taken[c.Places.spot(r)] += c.Places.takes(r)
		}
		out = append(out, r)
	}
	if err = s.begin(b); err == nil {
		err = s.writeAll(out)
	}
	if err == nil {
		err = s.finish()
	}
	if err != nil {
		_, _, back := s.takeBack(b)
		return nil, errors.Join(err, back)
	}
	return out, nil
}

// A spreadsheet is brought in whole or not at all, whenever the computer
// stops: bringing says which one is being, from before its first record is
// written until after its last. Whoever next holds the store and finds it
// takes that one's records away, and whoever reads waits until it is gone.
const bringing = ".bringing"

// batch is the records one spreadsheet brought in.
type batch struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
}

func (s *Store) begin(b batch) error {
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.Dir, bringing), body, 0o600)
}

func (s *Store) finish() error {
	err := atomicfile.Remove(filepath.Join(s.Dir, bringing))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// stopped takes back what was being brought in when it was stopped. Under
// hold, so nothing is being now.
func (s *Store) stopped() error {
	body, err := atomicfile.Read(filepath.Join(s.Dir, bringing))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var b batch
	if json.Unmarshal(body, &b) != nil || b.ID == "" {
		return s.finish() // not one begin wrote, and it stops everybody
	}
	_, _, err = s.takeBack(b)
	return err
}

// settled is for whoever reads without holding the store: nothing is being
// brought in, or was and is not whole.
func (s *Store) settled() error {
	if _, err := os.Lstat(filepath.Join(s.Dir, bringing)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	done, err := s.hold()
	if err == nil {
		done()
	}
	return err
}

// takeBack removes a spreadsheet's records, under hold, but those somebody
// has changed since: they are no longer only what it said.
func (s *Store) takeBack(b batch) (gone, kept int, err error) {
	recs, _, err := s.all(b.Collection)
	if err != nil {
		return 0, 0, err
	}
	for _, r := range recs {
		switch {
		case r.Brought != b.ID:
			continue
		case r.changedSince():
			kept++
			continue
		}
		went, err := s.remove(r.Collection, r.Owner, r.ID)
		if err != nil {
			return gone, kept, err
		}
		if went {
			gone++
		}
	}
	if err := s.sweepFiles(b.Collection); err != nil {
		return gone, kept, err
	}
	return gone, kept, s.finish()
}

// changedSince reports whether a record says something else than when it was
// added.
func (r Record) changedSince() bool { return !r.Updated.Equal(r.Created) }

// LastBrought is the spreadsheet brought in last, of those with a record
// here: the word for it, when it was, and how many of its records nobody has
// changed since, which are those Undo takes away.
func LastBrought(recs []Record) (id string, when time.Time, left int) {
	for _, r := range recs {
		if r.Brought != "" && !r.changedSince() && r.Created.After(when) {
			id, when = r.Brought, r.Created
		}
	}
	for _, r := range recs {
		if id != "" && r.Brought == id && !r.changedSince() {
			left++
		}
	}
	return id, when, left
}

// Undo takes away what a spreadsheet brought in, as LastBrought names it,
// and answers how many records went and how many stay because somebody has
// changed them.
func (s *Store) Undo(coll, id string) (gone, kept int, err error) {
	if collection.ValidName(coll) != nil || !reID.MatchString(id) {
		return 0, 0, ErrNotFound
	}
	done, err := s.hold()
	if err != nil {
		return 0, 0, err
	}
	defer done()
	return s.takeBack(batch{Collection: coll, ID: id})
}

// writeAll writes records, under hold, and answers what went wrong first.
func (s *Store) writeAll(recs []Record) error {
	files := make([]atomicfile.One, 0, len(recs))
	for _, r := range recs {
		p, body, err := s.asFile(r)
		if err != nil {
			return err
		}
		files = append(files, atomicfile.One{Path: p, Data: body})
	}
	return atomicfile.WriteMany(files, 0o600)
}
