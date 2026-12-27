// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"fmt"
	"slices"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Adding without a connection.
//
// A collection may say so (Offline). What somebody writes then waits on
// their own device until there is a network, so two things follow. A field
// marked sensitive is not left on one, and a collection that asks for one
// may not say so. And what was sent may have arrived with its answer lost,
// so it is sent again: each carries a word of its own, made on the device,
// and one that has been kept under it is the answer to being sent again.

var reOnce = lazyre.New(`^[a-z0-9][a-z0-9-]{15,63}$`)

// ValidOnce reports whether something may be the word a device marks one
// sending with.
func ValidOnce(once string) bool { return reOnce.MatchString(once) }

func (c *Collection) validateOffline() error {
	if !c.Offline {
		return nil
	}
	if !slices.ContainsFunc(c.Rules, func(r Rule) bool { return r.May == Create }) {
		return fmt.Errorf("%s is said to be added to without a connection, and nobody may add to it", c.Name)
	}
	for _, fl := range c.Fields {
		if fl.Sensitive {
			return fmt.Errorf("%s asks for %s, which is marked sensitive, and what is added without a connection waits on "+
				"a device others may use; take offline away, or the field", c.Name, fl.Name)
		}
	}
	return nil
}

// Sent is the record owner has already from the same sending. It is the
// answer whatever has changed since: one that is kept was taken.
func (s *Store) Sent(coll, owner, once string) (Record, bool) {
	if once == "" || s.settled() != nil {
		return Record{}, false
	}
	mine, _, err := s.owned(coll, owner)
	if err != nil {
		return Record{}, false
	}
	return sentBefore(mine, once)
}

// sentBefore is the record already kept from the same sending, of its
// owner's own.
func sentBefore(mine []Record, once string) (Record, bool) {
	if once == "" {
		return Record{}, false
	}
	i := slices.IndexFunc(mine, func(r Record) bool { return r.Once == once })
	if i < 0 {
		return Record{}, false
	}
	return mine[i], true
}
