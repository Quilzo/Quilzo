// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/store"
)

// What a programme's record says is due is on the one list: an exception
// past its day for whoever may ask for another, and a decision one person
// approved alone for whoever may review it and never for that person. What
// waits for its approval is left to the register's own list. The command
// beside each is one to copy, so a reference a shell would run is left out.
func TestWhatTheProgrammeSaysIsDueWaits(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	clock := now.AddDate(0, 0, -90)
	r := register.Open(s)
	r.Audit = func(audit.Record) error { return nil }
	r.Now = func() time.Time { return clock }
	allow := func(auth.Action, string) error { return nil }
	id, err := r.SubjectFor("olu", "person")
	if err != nil {
		t.Fatal(err)
	}
	olu := register.Actor{Name: "olu", Subject: id, Kind: audit.KindHuman, Verified: true, May: allow}
	p := &programme.Programme{Reg: r, Now: r.Now}
	if _, err := r.Put(olu, "a control", register.Control{Ref: "AC-1", Title: "Second factors", Domain: "identity", Owner: id}); err != nil {
		t.Fatal(err)
	}
	ask := func(ref, after, changed string) programme.Decided {
		t.Helper()
		d, err := p.AskException(olu, programme.ExceptionAsk{Ref: ref, Control: "AC-1", Days: 30, Reason: "The keys are late.",
			Renews: after, Changed: changed})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := ask("EX-1 $(id)", "", "")
	if _, err := p.Approve(approval.Person{Name: "olu", Kind: audit.KindHuman, Verified: true, Console: true, May: allow}, d.ID,
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Surface, Verified: true}}); err != nil {
		t.Fatal(err)
	}
	clock = now
	waits := ask("EX-2", "EX-1 $(id)", "Half of them came.")

	list := func(name string, may func(auth.Action, string) bool) []Item {
		t.Helper()
		items, err := List(Sources{Name: name, May: may, Due: func() ([]Due, error) { return OfProgramme(p) }}, now)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	resource := "/@compliance/register/"
	all := func(_ auth.Action, res string) bool { return strings.HasPrefix(res, resource) }
	var lapsed, review *Item
	items := list("ann", all)
	for i, it := range items {
		switch {
		case it.ID == string(waits.ID):
			t.Errorf("what waits for its approval is listed twice: %+v", it)
		case it.Kind == "review":
			review = &items[i]
		case strings.Contains(it.What, "EX-1"):
			lapsed = &items[i]
		}
	}
	if lapsed == nil || lapsed.Source != "programme" || lapsed.Decide != "quilzo exception show REF" || lapsed.Since.IsZero() ||
		lapsed.Href != "/programme/exceptions/item/"+string(d.ID) {
		t.Errorf("the lapsed exception is listed as %+v", lapsed)
	}
	if review != nil {
		t.Errorf("an approval that lapsed with what it approved is still owed a review: %+v", review)
	}
	if got := list("ann", func(act auth.Action, res string) bool { return act == auth.ActView }); len(got) != 0 {
		t.Errorf("somebody who may only read is offered %+v", got)
	}
}

// A decision one person made alone, and nobody has looked at in time, is
// for anybody who may approve but the person who made it.
func TestALoneApprovalIsReviewedBySomebodyElse(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	r := register.Open(s)
	r.Audit, r.Now = func(audit.Record) error { return nil }, func() time.Time { return clock }
	allow := func(auth.Action, string) error { return nil }
	id, err := r.SubjectFor("olu", "person")
	if err != nil {
		t.Fatal(err)
	}
	olu := register.Actor{Name: "olu", Subject: id, Kind: audit.KindHuman, Verified: true, May: allow}
	p := &programme.Programme{Reg: r, Now: r.Now}
	if _, err := r.Put(olu, "a control", register.Control{Ref: "AC-1", Title: "Second factors", Domain: "identity", Owner: id}); err != nil {
		t.Fatal(err)
	}
	d, err := p.AskException(olu, programme.ExceptionAsk{Ref: "EX-1", Control: "AC-1", Days: 90, Reason: "The keys are late."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Approve(approval.Person{Name: "olu", Kind: audit.KindHuman, Verified: true, Console: true, May: allow}, d.ID,
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Surface, Verified: true}}); err != nil {
		t.Fatal(err)
	}
	clock = clock.AddDate(0, 0, 60)
	all := func(auth.Action, string) bool { return true }
	for name, want := range map[string]int{"olu": 0, "ann": 1} {
		items, err := List(Sources{Name: name, May: all, Due: func() ([]Due, error) { return OfProgramme(p) }}, clock)
		if err != nil || len(items) != want {
			t.Fatalf("%s is offered %+v (%v)", name, items, err)
		}
		if want == 1 && (items[0].Kind != "review" || items[0].Decide != "quilzo approval show "+string(d.ID)) {
			t.Errorf("the review is listed as %+v", items[0])
		}
	}
}

// Whoever approved something alone is not offered their own review of it,
// under any spelling of their name.
func TestNobodyIsOfferedTheReviewOfTheirOwnApproval(t *testing.T) {
	due := func() ([]Due, error) {
		return []Due{{ID: "0123456789abcdef0123456789abcdef", What: "Review it", Kind: "review", Act: auth.ActApprove,
			Resource: "/@compliance/register/sec_risk", Not: []string{"olu"}, Since: time.Now()}}, nil
	}
	may := func(act auth.Action, _ string) bool { return act == auth.ActApprove }
	for name, want := range map[string]int{"olu": 0, "Olu": 0, "ann": 1} {
		items, err := List(Sources{Name: name, May: may, Due: due}, time.Now())
		if err != nil || len(items) != want {
			t.Errorf("%s is offered %d reviews, not %d (%v)", name, len(items), want, err)
		}
	}
}
