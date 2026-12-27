// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

// Remind has whoever a record is somebody's reminded of a day in it: the day
// itself, or some days before. Said on a device that asked for it, in the
// morning, once (cmd/quilzo, appremind.go).
type Remind struct {
	// On is the field that is the day, and Before how many days earlier.
	On     string `json:"on"`
	Before int    `json:"before,omitempty"`
	// Roles are reminded as well as whoever wrote it.
	Roles []string `json:"roles,omitempty"`
	// Unless is what a record says once nobody need be reminded: its status
	// is Done.
	Unless map[string][]string `json:"unless,omitempty"`
}

// MaxBefore is the most days before a day somebody is reminded of it.
const MaxBefore = 60

func (c *Collection) validateRemind() error {
	r := c.Remind
	if r == nil {
		return nil
	}
	if fl, ok := c.Field(r.On); ok && fl.Sensitive {
		return fmt.Errorf("%s reminds people of %s, which is marked sensitive, and a reminder is shown on a locked screen", c.Name, r.On)
	}
	if fl, ok := c.Field(r.On); !ok || fl.Kind != form.Date {
		return fmt.Errorf("%s reminds people of %q, which is not a day it keeps", c.Name, r.On)
	}
	if r.Before < 0 || r.Before > MaxBefore {
		return fmt.Errorf("%s reminds people %d days before; it is between 0 and %d", c.Name, r.Before, MaxBefore)
	}
	for f, says := range r.Unless {
		fl, ok := c.Field(f)
		if !ok || fl.Kind != form.Choice || len(says) == 0 {
			return fmt.Errorf("%s reminds nobody when %q is something, and that is not a choice it keeps", c.Name, f)
		}
		for _, s := range says {
			if !slices.Contains(fl.Choices, s) {
				return fmt.Errorf("%s reminds nobody when %s is %q, which is none of its choices", c.Name, f, s)
			}
		}
	}
	reads := func(who Who) bool { return slices.Contains(c.FieldsFor(who, Read), r.On) }
	if !reads(Who{Kind: Owner}) {
		return fmt.Errorf("%s reminds whoever wrote one of %s, which they do not read", c.Name, r.On)
	}
	for _, role := range r.Roles {
		if !reads(Who{Kind: Role, Name: role}) && !reads(Who{Kind: Member}) {
			return fmt.Errorf("%s reminds the role %s of %s, which it does not read", c.Name, role, r.On)
		}
	}
	return nil
}

// Remembers is the records somebody is to be reminded of today: theirs, or
// their role's, whose day it is, that they read, and that are not done with.
func (c *Collection) Remembers(recs []Record, who Reader, today time.Time) []Record {
	r := c.Remind
	if r == nil || who.ID == "" {
		return nil
	}
	day := today.AddDate(0, 0, r.Before).Format(time.DateOnly)
	theirs := slices.ContainsFunc(r.Roles, func(role string) bool { return slices.Contains(who.Roles, role) })
	var out []Record
	for _, rec := range recs {
		if rec.Values[r.On] != day || rec.Owner != who.ID && !theirs || !slices.Contains(c.Reads(rec, who), r.On) {
			continue
		}
		done := false
		for f, says := range r.Unless {
			done = done || c.Fits(rec, f, says)
		}
		if !done {
			out = append(out, rec)
		}
	}
	return out
}

// Reminding is what one is called in a reminder, which a locked screen may
// show: by nothing marked sensitive, and "" when nothing else says it.
func (c *Collection) Reminding(r Record, reads []string) string {
	var may []string
	for _, f := range reads {
		if fl, ok := c.Field(f); ok && !fl.Sensitive && fl.Kind != form.Date && strings.TrimSpace(r.Values[f]) != "" {
			may = append(may, f)
		}
	}
	if len(may) == 0 {
		return ""
	}
	return c.Called(r, may, "en")
}
