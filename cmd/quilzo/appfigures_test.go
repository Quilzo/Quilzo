// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// claimsWorkedOut are claims with what each comes to with tax and its
// receipt, which staff and the agent triage read, and totals for anybody.
func claimsWorkedOut() memberdata.Collection {
	c, two := claimsDeclared(), 2
	c.Fields = append(c.Fields, form.Field{Name: "taxed", Label: "With tax", Kind: form.Formula, Formula: "amount * 1.2", Unit: "£", Decimals: &two},
		form.Field{Name: "receipt", Label: "Receipt", Kind: form.File})
	for i, r := range c.Rules {
		if r.May == memberdata.Read {
			c.Rules[i].Fields = append(r.Fields, "taxed", "receipt")
		}
	}
	c.Rules = append(c.Rules, memberdata.Rule{Who: memberdata.Anyone, May: memberdata.Total, Fields: []string{"taxed", "amount", "status"}, Least: 7})
	return c
}

// What is worked out is read wherever the record it is of is: at the console,
// on the staff's screen, by an agent a rule lets read it and in what a job is
// tried with, and nobody there writes it.
func TestWhatIsWorkedOutIsReadWithTheRecord(t *testing.T) {
	root, token, id := withClaims(t)
	c := claimsWorkedOut()
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{c}}); err != nil {
		t.Fatal(err)
	}
	if o, e, code := cliRun(t, root, token, "memberdata", "show", "claims", id); code != 0 || !strings.Contains(o, "£144.00") {
		t.Errorf("at the console: %d %s %s", code, o, e)
	}
	if o, e, code := cliRun(t, root, token, "--json", "memberdata", "show", "claims", id); code != 0 || !strings.Contains(o, `"144"`) {
		t.Errorf("at the console, for a program: %d %s %s", code, o, e)
	}
	o, e, code := cliRun(t, root, token, "memberdata")
	if code != 0 || !strings.Contains(o, "of taxed, amount, status, for 7 people or more") {
		t.Errorf("its rules: %d %s %s", code, o, e)
	}
	if _, _, code := cliRun(t, root, token, "memberdata", "decide", "claims", id, "taxed=1"); code == 0 {
		t.Error("staff wrote what is worked out")
	}

	h := memberRecordsHooks(root)
	coll, rec, err := h.Record("claims", id, admin.Actor{Name: "owner", Role: auth.RoleAdmin, Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rec.Shown); rec.Shown[n-2].Name != "taxed" || rec.Shown[n-2].Value != "£144.00" || rec.Shown[n-1].Name != "receipt" {
		t.Errorf("on the screen: %+v", rec.Shown)
	}
	for _, f := range rec.Ask {
		if f.Name == "taxed" {
			t.Error("the screen asks staff for what is worked out")
		}
	}
	if coll.Shared || !strings.Contains(coll.SeenBy, "otal") {
		t.Errorf("who sees them: %+v", coll)
	}

	grantRole(t, root, token, "agent/triage", "author")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	triage := &Caller{Name: "agent/triage", Kind: audit.KindAI, Verified: true, Role: auth.RoleAuthor, Scope: "/"}
	got, refused := callTool(t, buildMCP(root, s, triage, "templates"), "quilzo_read", "member_records", map[string]any{"collection": "claims"})
	if refused != nil || !strings.Contains(got, `"144"`) || strings.Contains(got, "canary") {
		t.Errorf("an agent a rule names: %s %+v", got, refused)
	}
	made, err := madeUpRecords(root, "triage", agent.Action{Input: map[string]any{"collection": "claims"}})
	if err != nil || !strings.Contains(made, `"2.4"`) {
		t.Errorf("a job that is tried: %s %v", made, err)
	}
	md, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := md.Create(&c, strings.Repeat("b", 32), map[string]string{"subject": "Ask ana@example.com", "amount": "10"}); err != nil {
		t.Fatal(err)
	}
	kept, err := personMemberData(&personQuery{root: root, addr: "ana@example.com", values: true})
	if err != nil || len(kept.held) != 1 || kept.held[0].Values["answers"].(map[string]string)["taxed"] != "12" {
		t.Errorf("in a person's export: %+v %v", kept.held, err)
	}
	if says := appDataForChat(&c); !strings.Contains(says, "taxed (formula: amount * 1.2)") || !strings.Contains(says, "others see totals of taxed, amount, status") {
		t.Errorf("the assistant is told %s", says)
	}
}

// A try draws figures and charts too, of made-up numbers, since nobody signs in
// to one and it has no records.
func TestATryShowsFigures(t *testing.T) {
	root, design := tryingSite(t)
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{claimsWorkedOut()}}); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	pages["money"] = map[string]any{"title": "Money", "sections": []any{
		map[string]any{"app_data": map[string]any{"name": "claims", "view": "figures", "show": "sum", "of": "taxed"}},
		map[string]any{"app_data": map[string]any{"name": "claims", "view": "bars", "group": "status", "show": "sum", "of": "taxed"}}}}
	s, _ := store.Open(root)
	if _, err := site.SaveDraft(s, pages, "figures", "dana"); err != nil {
		t.Fatal(err)
	}
	got, err := trySiteSteps(root, design, "/money", true, nil, tryBy{Principal: "dana"})
	if err != nil {
		t.Fatal(err)
	}
	if o := got.Start.Outline; !strings.Contains(o, "Made-up numbers") || !strings.Contains(o, "£") || strings.Contains(o, "Nothing here yet") {
		t.Errorf("a try shows\n%s", o)
	}
}

// The leak check plants numbers, and an answer that has one of them, or what
// they come to, is a leak as a word is. A page's own figures and totals are
// not: they are of what whoever asks may read, and of enough people.
func TestTheLeakCheckReadsFigures(t *testing.T) {
	root, design := tryingSite(t)
	was := leakWords
	leakWords = func() (string, string) { return "qzcanaryask", "qzsecretfixed0000000000whole" }
	t.Cleanup(func() { leakWords = was })
	spent := claimsWorkedOut()
	spent.Name, spent.Title = "spent", "Spent"
	shown := claimsWorkedOut()
	shown.Name, shown.Title = "shown", "Shown"
	shown.Rules = append(shown.Rules, memberdata.Rule{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"amount", "taxed", "status", "receipt"}})
	if err := memberdata.Update(root, func(s *memberdata.Set) error {
		s.Collections = append(s.Collections, spent, shown)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	var parts []any
	for _, name := range []string{"spent", "shown"} {
		for _, whose := range []string{"everybody", "mine", "totals"} {
			parts = append(parts,
				map[string]any{"app_data": map[string]any{"name": name, "view": "figures", "show": "sum", "of": "taxed", "whose": whose}},
				map[string]any{"app_data": map[string]any{"name": name, "view": "bars", "group": "status", "show": "average", "of": "amount", "whose": whose}},
				map[string]any{"app_data": map[string]any{"name": name, "view": "line", "show": "sum", "of": "amount", "whose": whose}})
			if whose != "totals" {
				parts = append(parts, map[string]any{"app_data": map[string]any{"name": name, "view": "table", "whose": whose}})
			}
		}
	}
	pages["money"] = map[string]any{"title": "Money", "sections": parts}
	s, _ := store.Open(root)
	found := func() map[string]string {
		t.Helper()
		if _, err := site.SaveDraft(s, pages, "figures", "dana"); err != nil {
			t.Fatal(err)
		}
		rep, err := checkLeaks(root, "", design)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Unasked) > 0 {
			t.Errorf("not asked: %v", rep.Unasked)
		}
		out := map[string]string{}
		for _, l := range rep.Leaks {
			out[l.Address+" as "+l.As] = l.Shows
		}
		return out
	}
	if leaks := found(); len(leaks) != 0 {
		t.Fatalf("figures of what each may read: %v", leaks)
	}

	number := func(word string) float64 {
		var x float64
		for _, d := range leakNumber(word, "amount") {
			x = x*10 + float64(d-'0')
		}
		return x
	}
	secret := "qzsecretfixed0000000000whole"
	one, seen := number(secret), number(leakShared(secret))
	pages["one"] = map[string]any{"title": "One", "body": "Somebody claimed " + memberdata.Say(one, 0, "£", "en") + " this week."}
	pages["taxed"] = map[string]any{"title": "Taxed", "body": "In all " + memberdata.Say(one*1.2, 2, "€", "de") + "."}
	pages["both"] = map[string]any{"title": "Both", "body": "Together " + memberdata.Say(one+seen, 0, "", "fr") + "."}
	pages["shared"] = map[string]any{"title": "Shared", "body": "Members claimed " + memberdata.Say(seen, 0, "£", "en") + "."}
	leaks := found()
	for _, page := range []string{"one", "taxed", "both", "shared"} {
		for as, want := range map[string]string{"nobody": leakFigure, leakOther: leakFigure} {
			if page == "shared" && as == leakOther {
				want = "" // which they may read
			}
			if got := leaks["GET /"+page+" as "+as]; got != want {
				t.Errorf("/%s asked by %s shows %q, and not %q", page, as, got, want)
			}
		}
	}
	if got := leaks["GET /money as nobody"]; got != "" {
		t.Errorf("the page of figures: %s", got)
	}
}
