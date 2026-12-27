// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// crewKept is projects a manager keeps, and hours the crew keep on them that
// a manager approves.
func crewKept() []memberdata.Collection {
	to := func(who, may string, fields ...string) memberdata.Rule {
		return memberdata.Rule{Who: who, May: may, Fields: fields}
	}
	return []memberdata.Collection{
		{Name: "projects", Title: "Projects", Notice: "We keep the projects.", Purpose: "to plan the work", Basis: "contract", UntilErased: true,
			Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line, Required: true}, {Name: "budget", Label: "Budget", Kind: form.Number}},
			Rules: []memberdata.Rule{to("owner", "read", "name", "budget"), to("role:manager", "create", "name", "budget"),
				to("role:crew", "read", "name"), to("owner", "delete"), to("staff", "read", "name", "budget")}},
		{Name: "hours", Title: "Hours", Notice: "We keep your hours.", Purpose: "to pay you", Basis: "contract", UntilErased: true, History: true,
			Fields: []form.Field{{Name: "project", Label: "Project", Kind: form.Record, In: "projects"}, {Name: "did", Label: "What you did", Kind: form.Line, Required: true},
				{Name: "worked", Label: "Hours", Kind: form.Number}, {Name: "decision", Label: "Decision", Kind: form.Choice, Choices: []string{"Approved", "Declined"}}},
			Rules: []memberdata.Rule{to("owner", "read", "project", "did", "worked", "decision"), to("owner", "create", "project", "did", "worked"),
				to("owner", "change", "project", "did", "worked"), to("role:manager", "read", "project", "did", "worked", "decision"),
				to("role:manager", "approve", "decision"), to("owner", "delete"), to("staff", "read", "project", "did", "worked", "decision"), to("staff", "change", "project")}},
	}
}

func keepCrew(t *testing.T, root string) {
	t.Helper()
	if err := memberdata.Update(root, func(s *memberdata.Set) error {
		s.Collections = append(s.Collections, crewKept()...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAPersonIsGivenARole(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	keepCrew(t, root)
	if o, e, code := cliRun(t, root, token, "member", "roles", ana, "manager,crew"); code != 0 || !strings.Contains(o, "Ana Reyes is crew, manager") {
		t.Fatalf("giving two: %d %s %s", code, o, e)
	}
	if o, _, code := cliRun(t, root, token, "member", "roles", ana, "crew"); code != 0 || !strings.Contains(o, "Ana Reyes is crew\n") ||
		!strings.Contains(o, "have rules for manager, crew") && !strings.Contains(o, "have rules for crew, manager") {
		t.Errorf("taking one: %d %s", code, o)
	}
	if n, m := len(logged(t, root, "member.role-given")), len(logged(t, root, "member.role-taken")); n != 2 || m != 1 {
		t.Errorf("on the record: %d given, %d taken", n, m)
	}
	if _, e, code := cliRun(t, root, token, "member", "roles", ana, "The Boss"); code == 0 || !strings.Contains(e, "not a usable role") {
		t.Errorf("a role that is none: %d %s", code, e)
	}
	if o, _, _ := cliRun(t, root, token, "member", "roles", ana, "none"); !strings.Contains(o, "no role here") {
		t.Errorf("taking all: %s", o)
	}
	if _, e, code := cliRun(t, root, token, "member", "invite", "--role", "manager", "--people", "2"); code != 0 {
		t.Fatalf("inviting managers: %s", e)
	}
	members, _ := openMembers(root)
	if in := members.Invites(); len(in) != 1 || !slices.Equal(in[0].Roles, []string{"manager"}) {
		t.Errorf("the invitation: %+v", in)
	}
}

// A spreadsheet names a project as people do, and one that could be two, or
// none, is said.
func TestASpreadsheetNamesWhatItsRowsBelongTo(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	keepCrew(t, root)
	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	projects := crewKept()[0]
	ids := map[string]string{}
	for _, name := range []string{"The barn", "Shed", "shed"} {
		r, err := st.Create(&projects, ana, map[string]string{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = r.ID
	}
	file := filepath.Join(t.TempDir(), "hours.csv")
	if err := os.WriteFile(file, []byte("Project,What you did,Hours,Account\nthe  barn,Floor,8,Ana Reyes\n"+ids["Shed"]+",Roof,2,Ana Reyes\n"+
		"Shed,Door,1,Ana Reyes\nCastle,Moat,3,Ana Reyes\n,Sweeping,1,Ana Reyes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, e, _ := cliRun(t, root, token, "memberdata", "import", "hours", file, "--dry-run")
	for _, want := range []string{`line 4: 2 in Projects are called "Shed"`, `line 5: nothing in Projects is called "Castle"`} {
		if !strings.Contains(o, want) {
			t.Errorf("the look does not say %q:\n%s%s", want, o, e)
		}
	}
	if o, e, code := cliRun(t, root, token, "memberdata", "import", "hours", file, "--skip-bad"); code != 0 {
		t.Fatalf("bringing in the rest: %s %s", o, e)
	}
	recs, _ := st.All("hours")
	in := map[string]string{}
	for _, r := range recs {
		in[r.Values["did"]] = r.Values["project"]
	}
	if len(in) != 3 || in["Floor"] != ids["The barn"] || in["Roof"] != ids["Shed"] || in["Sweeping"] != "" {
		t.Errorf("what was brought in: %v", in)
	}
}

// Staff see what a record belongs to by name where they may read that too,
// and what it said before; and can say it belongs only to what they may read.
func TestStaffSeeWhatARecordBelongsTo(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	keepCrew(t, root)
	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	projects, hours := crewKept()[0], crewKept()[1]
	barn, err := st.Create(&projects, ana, map[string]string{"name": "The barn"})
	if err != nil {
		t.Fatal(err)
	}
	shed, _ := st.Create(&projects, ana, map[string]string{"name": "Shed"})
	r, err := st.Create(&hours, ana, map[string]string{"project": barn.ID, "did": "Floor", "worked": "8"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rewrite(&hours, r, memberdata.Reader{ID: ana}, []string{"worked"}, map[string]string{"worked": "9"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, token, "auth", "grant", "hours-desk", "author", "--on", auth.DataResource("hours")); code != 0 {
		t.Fatal(e)
	}
	h := memberRecordsHooks(root)
	owner := admin.Actor{Name: "owner", Role: auth.RoleAdmin, Scope: "/"}
	desk := admin.Actor{Name: "hours-desk", Role: auth.RoleAuthor, Scope: "/"}
	_, got, err := h.Record("hours", r.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if got.Shown[0].Value != "The barn" || len(got.Ask) != 1 || len(got.Ask[0].Options) != 2 || got.Ask[0].Value != barn.ID {
		t.Errorf("the owner of the site sees %+v, may set %+v", got.Shown[0], got.Ask)
	}
	if len(got.Past) != 1 || got.Past[0].By != "Ana Reyes" || got.Past[0].Said[0].Was != "8" || got.Past[0].Said[0].Now != "9" {
		t.Errorf("what it said before: %+v", got.Past)
	}
	if _, got, err = h.Record("hours", r.ID, desk); err != nil || strings.Contains(got.Shown[0].Value, "barn") || len(got.Ask[0].Options) != 1 {
		t.Errorf("somebody who may not read projects sees %+v %+v %v", got.Shown[0], got.Ask, err)
	}
	set := func(id string, by admin.Actor) error {
		_, err := h.Decide("hours", r.ID, memberdata.Sent{Values: map[string]string{"project": id}}, by)
		return err
	}
	if err := set(shed.ID, desk); err == nil {
		t.Error("a record was put under one its editor may not read")
	}
	if err := set(shed.ID, owner); err != nil {
		t.Errorf("putting it under another: %v", err)
	}
	if _, got, _ = h.Record("hours", r.ID, owner); len(got.Past) != 2 || got.Past[0].By != "owner" || got.Past[0].Said[0].Now != "Shed" {
		t.Errorf("after staff changed it: %+v", got.Past)
	}
}

// What a role alone may see is looked for as somebody without it.
func TestTheLeakCheckKnowsRoles(t *testing.T) {
	root, design := tryingSite(t)
	was := leakWords
	leakWords = func() (string, string) { return "qzcanaryask", "qzsecretfixed0000000000whole" }
	t.Cleanup(func() { leakWords = was })
	keepCrew(t, root)
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	shows := func(name string) any {
		return map[string]any{"app_data": map[string]any{"name": name, "view": "table"}}
	}
	pages["work"] = map[string]any{"title": "Work", public.MembersOnlyField: true, "sections": []any{shows("hours"), shows("projects")}}
	s, _ := store.Open(root)
	if _, err := site.SaveDraft(s, pages, "an app", "dana"); err != nil {
		t.Fatal(err)
	}
	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Refused() || !slices.Contains(rep.Collections, "hours") || !slices.Contains(rep.Collections, "projects") {
		t.Fatalf("an app that shows a role what its rules say: %+v", rep)
	}
	// The rules opened to anybody, with the records written before it: what
	// was planted under the role's rule is found where the site shows it.
	pages["leaky"] = map[string]any{"title": "Lately", "body": "qzsecretfixed0000000000whole"}
	if _, err := site.SaveDraft(s, pages, "an app", "dana"); err != nil {
		t.Fatal(err)
	}
	if rep, err = checkLeaks(root, "", design); err != nil || !rep.Refused() {
		t.Errorf("a page that shows what a role alone sees: %+v %v", rep, err)
	}
}
