// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"maps"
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
	may := append(c.FieldsFor(Who{Kind: Owner}, Create), c.FieldsFor(Who{Kind: Staff}, Change)...)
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
	now := s.now().UTC()
	out := make([]Record, 0, len(rows))
	for i, row := range rows {
		id, err := collection.NewID()
		if err != nil {
			return nil, err
		}
		// Each a moment before the one above it, so newest first is the
		// order of the spreadsheet.
		at := now.Add(-time.Duration(i) * time.Millisecond)
		r := Record{ID: id, Collection: c.Name, Owner: row.Owner, Values: maps.Clone(row.Values), Created: at, Updated: at, Brought: true}
		r.written(c)
		r.Held = false
		out = append(out, r)
	}
	if err := s.writeAll(out); err != nil {
		for _, r := range out {
			if _, gone := s.remove(r.Collection, r.Owner, r.ID); gone != nil {
				err = errors.Join(err, gone)
			}
		}
		return nil, err
	}
	return out, nil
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
