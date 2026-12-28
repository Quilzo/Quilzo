// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

func visits() *Collection {
	all := []string{"what", "day", "stage"}
	return &Collection{Name: "visits", Title: "Visits", Notice: "Kept.", Purpose: "to plan the week", Basis: "contract", UntilErased: true,
		Fields: []form.Field{{Name: "what", Label: "What", Kind: form.Line}, {Name: "day", Label: "Day", Kind: form.Date},
			{Name: "stage", Label: "Stage", Kind: form.Choice, Choices: []string{"Planned", "Done"}}},
		Rules: []Rule{{Who: Owner, May: Create, Fields: all}, {Who: Owner, May: Read, Fields: all}, {Who: Owner, May: Change, Fields: all}, {Who: Owner, May: Delete},
			{Who: Role + ":lead", May: Read, Fields: all}},
		Remind: &Remind{On: "day", Before: 1, Roles: []string{"lead"}, Unless: map[string][]string{"stage": {"Done"}}}}
}

func TestWhoIsRemindedOfWhat(t *testing.T) {
	c := visits()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	rec := func(id, owner, day, stage string) Record {
		return Record{ID: id, Owner: owner, Values: map[string]string{"what": id, "day": day, "stage": stage},
			Open: map[string][]string{Role + ":lead": {"what", "day", "stage"}}}
	}
	recs := []Record{rec("a", "ana", "2027-01-05", "Planned"), rec("b", "bo", "2027-01-05", ""), rec("c", "ana", "2027-01-06", "Planned"),
		rec("d", "ana", "2027-01-05", "Done"), rec("e", "ana", "", "Planned")}
	today := time.Date(2027, 1, 4, 23, 30, 0, 0, time.FixedZone("", -8*3600))
	got := func(who Reader) string {
		var ids []string
		for _, r := range c.Remembers(recs, who, today) {
			ids = append(ids, r.ID)
		}
		return strings.Join(ids, "")
	}
	for _, x := range []struct {
		who  Reader
		want string
	}{{Reader{ID: "ana"}, "a"}, {Reader{ID: "bo"}, "b"}, {Reader{ID: "cy"}, ""}, {Reader{}, ""},
		{Reader{ID: "cy", Roles: []string{"lead"}}, "ab"}, {Reader{ID: "cy", Roles: []string{"crew"}}, ""}} {
		if s := got(x.who); s != x.want {
			t.Errorf("%+v is reminded of %q, not %q", x.who, s, x.want)
		}
	}
}

func TestWhatNobodyCanBeRemindedOf(t *testing.T) {
	for says, change := range map[string]func(*Collection){
		"not a day it keeps":     func(c *Collection) { c.Remind.On = "what" },
		"not a day":              func(c *Collection) { c.Remind.On = "never" },
		"between 0 and":          func(c *Collection) { c.Remind.Before = 61 },
		"none of its choices":    func(c *Collection) { c.Remind.Unless = map[string][]string{"stage": {"Gone"}} },
		"not a choice it keeps":  func(c *Collection) { c.Remind.Unless = map[string][]string{"what": {"x"}} },
		"which it does not read": func(c *Collection) { c.Remind.Roles = []string{"crew"} },
		"they do not read":       func(c *Collection) { c.Rules[1].Fields = []string{"what"} },
		"marked sensitive":       func(c *Collection) { c.Fields[1].Sensitive = true },
	} {
		c := visits()
		change(c)
		if err := c.validateRemind(); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v", says, err)
		}
	}
}

// A locked screen shows a reminder to whoever holds the phone.
func TestAReminderSaysNothingSensitive(t *testing.T) {
	c := visits()
	r := Record{Values: map[string]string{"what": "Clinic", "day": "2027-01-05", "stage": "Planned"}}
	if s := c.Reminding(r, []string{"what", "day", "stage"}); s != "Clinic" {
		t.Errorf("it is called %q", s)
	}
	c.Fields[0].Sensitive = true
	if s := c.Reminding(r, []string{"what", "day"}); s != "" {
		t.Errorf("what is sensitive is said: %q", s)
	}
}
