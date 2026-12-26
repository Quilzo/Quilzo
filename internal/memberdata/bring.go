// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"slices"
	"time"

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
const MaxBrought = 5000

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
// by TakeRow.
type Row struct {
	Owner  string
	Values map[string]string
}

// Bring adds every row, or none. A person has looked at what they bring in,
// so none of them waits for one.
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
	brought := len(have) - Counted(have)
	if brought+len(rows) > MaxBrought {
		return nil, fmt.Errorf("%s holds %d records brought in, and at most %d may be: there is room for %d more",
			c.Title, brought, MaxBrought, max(0, MaxBrought-brought))
	}
	now := s.now().UTC()
	var out []Record
	undo := func(err error) ([]Record, error) {
		for _, r := range out {
			_, gone := s.remove(r.Collection, r.Owner, r.ID)
			err = errors.Join(err, gone)
		}
		return nil, err
	}
	for i, row := range rows {
		id, err := collection.NewID()
		if err != nil {
			return undo(err)
		}
		// Each a moment before the one above it, so newest first is the
		// order of the spreadsheet.
		at := now.Add(-time.Duration(i) * time.Millisecond)
		r := Record{ID: id, Collection: c.Name, Owner: row.Owner, Values: map[string]string{}, Created: at, Updated: at, Brought: true}
		for k, v := range row.Values {
			r.Values[k] = v
		}
		r.written(c)
		r.Held = false
		if err := s.write(r); err != nil {
			return undo(err)
		}
		out = append(out, r)
	}
	return out, nil
}
