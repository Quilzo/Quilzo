// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

const wallApp = `{"name":"wall","title":"Wall","purpose":"Bookings.",
 "app_data":[{"name":"bookings","title":"Bookings","seen_by":"nobody","purpose":"to keep your place","basis":"contract","notice":"You and the desk see it.",
  "fields":[{"name":"time","label":"Starts at","kind":"choice","choices":["10:00","12:00"],"required":true},
    {"name":"climbers","label":"How many of you","kind":"number","required":true},
    {"name":"turned_up","label":"Turned up","kind":"choice","choices":["Yes","No"]}],
  "places":{"most":3,"per":["time"],"of":"climbers"},
  "roles":[{"role":"desk","read":["time","climbers"],"decide":["turned_up"]}]}],
 "pages":[{"name":"wallbook","body":{"title":"Book","members_only":true,"sections":[{"app_data":{"name":"bookings"}}]}}]}`

// The assistant said an app worked having seen its door: a page for members
// answered every try with the way to sign in.
func TestAnAppIsTriedByWhoeverUsesIt(t *testing.T) {
	root, tpl := tryingSite(t)
	if _, err := installApp(t, root, wallApp); err != nil {
		t.Fatal(err)
	}
	by := tryBy{Principal: "dana", Kind: audit.KindHuman}
	do := func(steps ...tryStep) *tryResult {
		t.Helper()
		res, err := trySiteSteps(root, tpl, "/wallbook", true, steps, by)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := do(); res.Start.Status != 403 {
		t.Fatalf("a visitor is shown the page for members: %d", res.Start.Status)
	}
	book := func(n string) []tryStep {
		return []tryStep{{Fill: "Starts at", Value: "10:00"}, {Fill: "How many of you", Value: n}, {Press: "Add"}}
	}
	steps := append([]tryStep{{As: asMember}}, book("2")...)
	steps = append(steps, tryStep{As: asAnother})
	steps = append(steps, book("2")...)
	steps = append(steps, tryStep{As: "desk"}, tryStep{As: asMember}, tryStep{As: asVisitor}, tryStep{Open: "contact"})
	res := do(steps...)
	if res.As != asMember || res.Start.Status != 200 || len(res.Steps) != len(steps)-1 {
		t.Fatalf("as %q, %d: %s", res.As, res.Start.Status, res.words())
	}
	for i, want := range map[int]string{2: "2", 6: "here is room for 1 more", 7: "1 waits for you to decide", 9: "This page is for members", 10: "Contact"} {
		s := res.Steps[i]
		if s.Refused != "" || s.Page == nil || !strings.Contains(s.Page.Outline, want) {
			t.Errorf("%d, %s, shows no %q: %s\n%s", i, s.Did, want, s.Refused, s.Page.Outline)
		}
	}
	if said := res.Steps[2].Page.Said + "|" + res.Steps[6].Page.Said; said != "Added.|There is room for 1 more for that “Starts at”, and this asks for 2." {
		t.Errorf("the page says %s", said)
	}
	if another := res.Steps[3].Page.Outline; strings.Contains(another, "Take back") || strings.Contains(another, "listitem") {
		t.Errorf("one member sees another's booking:\n%s", another)
	}
	// Whoever is gone back to finds what they left.
	if res.Steps[8].Page.Outline != res.Steps[2].Page.Outline && !strings.Contains(res.Steps[8].Page.Outline, "10:00") {
		t.Errorf("the first one's booking is gone:\n%s", res.Steps[8].Page.Outline)
	}
	// None of it is in the store.
	if res := do(tryStep{As: "desk"}); strings.Contains(res.Start.Outline, "1 waits for you to decide") {
		t.Errorf("a booking of an earlier try is there:\n%s", res.Start.Outline)
	}
	if _, err := trySiteSteps(root, tpl, "/wallbook", true, []tryStep{{As: "boss"}}, by); err == nil || !strings.Contains(err.Error(), "visitor, member, another member, desk") {
		t.Errorf("a role there is not: %v", err)
	}
	for _, bad := range []tryStep{{}, {Fill: "a", Press: "b"}, {Press: "a", Value: "b"}, {Press: "a", As: "member"}} {
		if _, err := trySiteSteps(root, tpl, "/wallbook", true, []tryStep{bad}, by); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}

	// The last check fills in the app's forms as a member would.
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := pagesOrNone(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	sent := func() (n int) {
		events, err := auditEntries(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if e.Action == "site.try" {
				n++
			}
		}
		return n
	}
	before := sent()
	who := admin.Actor{Name: "dana", Role: auth.RoleAdmin, Scope: "/"}
	got, err := proveSite(context.Background(), root, s, tpl, pages, []string{"wallbook"}, who, "stand-in")
	if err != nil || len(got.Found) != 0 {
		t.Errorf("%+v %v", got.Found, err)
	}
	if n := sent() - before; n != 2 {
		t.Errorf("the page was used %d times, and is opened once and booked on once", n)
	}
}
