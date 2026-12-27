// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A record that belongs to another: a task to its project, hours to a job.
//
// The field keeps the other's id and nothing of what it says, so whoever may
// not read the project learns from its tasks that there is one, and no more.
// It is chosen from the records somebody is shown, and one they are not shown
// is refused in the words for one that is not there.

// ErrNoLink is a record that is not there to belong to, or not to whoever
// asks.
var ErrNoLink = errors.New("what you chose is not there any more; choose another")

// Links is the fields that name a record.
func (c *Collection) Links() []form.Field {
	var out []form.Field
	for _, fl := range c.Fields {
		if fl.Kind == form.Record {
			out = append(out, fl)
		}
	}
	return out
}

// Called is what a record is called in a list, in a page's words, of the
// fields somebody is shown: the first that is no file, no link and not empty.
func (c *Collection) Called(r Record, reads []string, lang string) string {
	for _, fl := range c.Fields {
		if !slices.Contains(reads, fl.Name) || fl.Kind == form.File || fl.Kind == form.Record || fl.Kind == form.Agree {
			continue
		}
		if s := strings.TrimSpace(Written(fl, r.Values[fl.Name], lang)); s != "" {
			return plaintext.Clip(strings.Join(strings.Fields(s), " "), 120, "…")
		}
	}
	return r.Created.Format("2 January 2006")
}

// Linked refuses a record named in taken that find does not know, where the
// record did not name it already.
func (c *Collection) Linked(taken Taken, had *Record, find func(coll, id string) bool) error {
	for _, fl := range c.Links() {
		id := taken.Values[fl.Name]
		if id == "" || had != nil && (!slices.Contains(taken.Fields, fl.Name) || had.Values[fl.Name] == id) {
			continue
		}
		if !reID.MatchString(id) || !find(fl.In, id) {
			return ErrNoLink
		}
	}
	return nil
}

// checkLinks is Linked of what is kept, asked under the store's hold, so a
// record is never made to belong to one that is not there.
func (s *Store) checkLinks(c *Collection, taken Taken, had *Record) error {
	return c.Linked(taken, had, func(coll, id string) bool { _, err := s.get(coll, id); return err == nil })
}
