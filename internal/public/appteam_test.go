// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/render"
)

func crewProjects() memberdata.Collection {
	return memberdata.Collection{Name: "projects", Title: "Projects", Notice: "We keep the projects.", Purpose: "to plan the work", Basis: "contract",
		UntilErased: true, Signed: true,
		Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line, Required: true}, {Name: "budget", Label: "Budget", Kind: form.Number}},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"name", "budget"}},
			{Who: "role:manager", May: memberdata.Create, Fields: []string{"name", "budget"}},
			{Who: "role:crew", May: memberdata.Read, Fields: []string{"name"}},
			{Who: memberdata.Owner, May: memberdata.Delete}}}
}

func crewHours() memberdata.Collection {
	return memberdata.Collection{Name: "hours", Title: "Hours", Notice: "We keep your hours.", Purpose: "to pay you", Basis: "contract",
		UntilErased: true, Signed: true,
		Fields: []form.Field{{Name: "project", Label: "Project", Kind: form.Record, In: "projects", Required: true},
			{Name: "did", Label: "What you did", Kind: form.Line, Required: true}, {Name: "worked", Label: "Hours", Kind: form.Number, Required: true},
			{Name: "decision", Label: "Decision", Kind: form.Choice, Choices: []string{"Approved", "Declined"}}},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"project", "did", "worked", "decision"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"project", "did", "worked"}},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: []string{"project", "did", "worked"}},
			{Who: "role:manager", May: memberdata.Read, Fields: []string{"project", "did", "worked", "decision"}},
			{Who: "role:manager", May: memberdata.Approve, Fields: []string{"decision"}},
			{Who: memberdata.Owner, May: memberdata.Delete}}}
}

func crewSite(t *testing.T) (*Site, *memberdata.Store, *visitor, *visitor, *visitor) {
	t.Helper()
	was, store, ana, bo, _ := appSite(t, nil)
	section := func(name string) map[string]any { return map[string]any{"app_data": map[string]any{"name": name}} }
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"},
		"projects": map[string]any{"title": "Projects", "sections": []any{section("projects")}},
		"hours":    map[string]any{"title": "Hours", "sections": []any{section("hours")}}})
	st.Layouts, st.Members, st.MemberData = render.OneLayout(appLayout), was.Members, was.MemberData
	set := &memberdata.Set{Collections: []memberdata.Collection{crewProjects(), crewHours()}}
	for i := range set.Collections {
		if err := set.Collections[i].Validate(); err != nil {
			t.Fatal(err)
		}
	}
	st.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }
	cy := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, cy, newDevice(t), "Cy", ""); w.Code != 200 {
		t.Fatalf("Cy signs up: %d %v", w.Code, out)
	}
	ana.st, bo.st = st, st
	for v, role := range map[*visitor]string{ana: "manager", bo: "crew"} {
		if _, err := st.Members.Store.SetRoles(v.memberID(t), []string{role}); err != nil {
			t.Fatal(err)
		}
	}
	return st, store, ana, bo, cy
}

func (v *visitor) see(at string) string { return v.do(http.MethodGet, at, nil, "").Body.String() }

func fromPage(page string, values url.Values) url.Values {
	values.Set(AppPage, page)
	values.Set(AppKey, page)
	return values
}

var reWas = regexp.MustCompile(`name="app-was" value="([^"]*)"`)

// A crew keeps hours against projects: a manager makes the project, one of the
// crew writes hours on it, and the manager approves them.
func TestACrewWorksTogether(t *testing.T) {
	st, store, ana, bo, cy := crewSite(t)

	// Only the manager may add a project, by the page and by hand.
	holdsAll(t, "the manager's projects", ana.see("/projects"), `action="/app/projects"`, "People with the role crew can see “Name”.")
	for name, v := range map[string]*visitor{"the crew": bo, "somebody without a role": cy} {
		holdsNone(t, name, v.see("/projects"), `action="/app/projects" class`)
		if w := v.form("/app/projects", fromPage("projects", url.Values{"name": {"Mine"}})); w.Code != http.StatusForbidden {
			t.Errorf("%s added a project: %d", name, w.Code)
		}
	}
	ana.form("/app/projects", fromPage("projects", url.Values{"name": {"The <old> barn"}, "budget": {"9000"}}))
	recs, _ := store.All("projects")
	if len(recs) != 1 {
		t.Fatalf("%d projects", len(recs))
	}
	barn := recs[0].ID

	// The crew choose it by its name. Somebody not shown it is offered none,
	// and cannot name it.
	holdsAll(t, "the crew's form", bo.see("/hours"), `<option value="`+barn+`">The &lt;old&gt; barn</option>`)
	holdsNone(t, "the form of somebody else", cy.see("/hours"), barn, "barn")
	if w := cy.form("/app/hours", fromPage("hours", url.Values{"project": {barn}, "did": {"x"}, "worked": {"1"}})); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "not there any more") || strings.Contains(w.Body.String(), "The &lt;old&gt;") {
		t.Errorf("hours on a project they are not shown: %d", w.Code)
	}
	// The project's page leads to a form with the project in it.
	one := bo.see("/projects?projects=" + barn)
	add := "/hours?hours-in-project=" + barn + "#app-hours"
	holdsAll(t, "the project for the crew", one, `href="`+add+`"`, "Hours")
	holdsNone(t, "the project for the crew", one, "9000", "9,000")
	holdsAll(t, "the form it leads to", bo.see(strings.TrimSuffix(add, "#app-hours")), `<option value="`+barn+`" selected>`, `qz-app-add" open`)

	if w := bo.form("/app/hours", fromPage("hours", url.Values{"project": {barn}, "did": {"Laid the floor"}, "worked": {"8"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("hours: %d\n%s", w.Code, w.Body)
	}
	recs, _ = store.All("hours")
	hours := recs[0]

	// The manager is told one waits, opens it and decides.
	list := ana.see("/hours")
	holdsAll(t, "the manager's list", list, "1 waits for you to decide", "Waits for you", `href="/projects?projects=`+barn+`#app-projects"`)
	holdsNone(t, "the crew's list", bo.see("/hours"), "for you to decide", "Waits for you")
	holdsNone(t, "the list of somebody else", cy.see("/hours"), "Laid the floor", hours.ID)
	holdsAll(t, "the project for the manager", ana.see("/projects?projects="+barn), "Laid the floor")
	page := ana.see("/hours?hours=" + hours.ID)
	holdsAll(t, "what waits", page, ">Decide</summary>", `name="decision"`)
	holdsNone(t, "what waits", page, `name="worked"`)
	was := reWas.FindStringSubmatch(page)
	if was == nil {
		t.Fatal("the form has no mark")
	}
	// Bo changes it meanwhile, so what Ana read is not what is there.
	if w := bo.form("/app/hours/"+hours.ID, fromPage("hours", url.Values{"project": {barn}, "did": {"Laid the floor"}, "worked": {"80"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("Bo changes it: %d", w.Code)
	}
	yes := func(v *visitor, was string) int {
		return v.form("/app/hours/"+hours.ID, fromPage("hours", url.Values{"decision": {"Approved"}, AppWas: {was}})).Code
	}
	if code := yes(ana, was[1]); code != http.StatusUnprocessableEntity {
		t.Errorf("a decision on hours that had changed: %d", code)
	}
	if code := yes(ana, ""); code != http.StatusUnprocessableEntity {
		t.Errorf("a decision that does not say on what: %d", code)
	}
	for name, v := range map[string]*visitor{"its owner": bo, "somebody else": cy} {
		_ = yes(v, "")
		if r, _ := store.Get("hours", hours.ID); r.Values["decision"] != "" {
			t.Fatalf("%s decided", name)
		}
	}
	was = reWas.FindStringSubmatch(ana.see("/hours?hours=" + hours.ID))
	if code := yes(ana, was[1]); code != http.StatusSeeOther {
		t.Fatalf("Ana decides: %d", code)
	}
	done := html.UnescapeString(bo.see("/hours?hours=" + hours.ID))
	holdsAll(t, "what Bo is shown", done, "Approved", "What it said before", "<del>8</del> <ins>80</ins>", ">, Ana</p>", ">, You</p>")

	// A role taken away is gone from the next page on.
	if _, err := st.Members.Store.SetRoles(ana.memberID(t), nil); err != nil {
		t.Fatal(err)
	}
	holdsNone(t, "Ana without the role", ana.see("/hours?hours="+hours.ID), "Laid the floor")

	// The project goes, and what belonged to it says nothing of it.
	if w := ana.form("/app/projects/"+barn, fromPage("projects", url.Values{AppDo: {"delete"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("deleting the project: %d", w.Code)
	}
	gone := bo.see("/hours?hours=" + hours.ID)
	holdsNone(t, "hours of a project that went", gone, "barn")
	holdsAll(t, "hours of a project that went", gone, "Not shown to you", "Approved")
	if w := bo.form("/app/hours/"+hours.ID, fromPage("hours", url.Values{"project": {barn}, "did": {"Laid it"}, "worked": {"7"}})); w.Code != http.StatusSeeOther {
		t.Errorf("hours of a project that went cannot be changed: %d", w.Code)
	}
	// What was approved is not what it says now, so it waits again.
	if r, _ := store.Get("hours", hours.ID); r.Values["worked"] != "7" || r.Values["decision"] != "" {
		t.Errorf("after a change of approved hours: %v", r.Values)
	}
}

// On their own page, somebody sees the same: names and not numbers.
func TestWhatBelongsToAnotherOnOnesOwnPage(t *testing.T) {
	_, store, ana, bo, cy := crewSite(t)
	projects, hours := crewProjects(), crewHours()
	p, err := store.Create(&projects, ana.memberID(t), map[string]string{"name": "The barn"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.Create(&hours, bo.memberID(t), map[string]string{"project": p.ID, "did": "Laid the floor", "worked": "8"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rewrite(&hours, r, memberdata.Reader{ID: bo.memberID(t)}, []string{"worked"}, map[string]string{"worked": "9"}, ""); err != nil {
		t.Fatal(err)
	}
	mine := bo.see("/my/hours/" + r.ID)
	holdsAll(t, "Bo's own", mine, "The barn", `<option value="`+p.ID+`" selected>The barn</option>`, "What it said before", "was 8, now 9")
	holdsAll(t, "Bo's list", bo.see("/my/hours"), ">Laid the floor</a>")
	sendFrom(t, cy, cy.see("/my/hours"), "/my/hours", url.Values{"project": {p.ID}, "did": {"x"}, "worked": {"1"}})
	if recs, _ := store.All("hours"); slices.ContainsFunc(recs, func(r memberdata.Record) bool { return r.Owner == cy.memberID(t) }) {
		t.Error("hours were kept on a project they are not shown")
	}
	// A role that adds what others may not has it on its account page.
	holdsAll(t, "the manager's account", ana.see("/account"), `href="/my/projects"`)
}
