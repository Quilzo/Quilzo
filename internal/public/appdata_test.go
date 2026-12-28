// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/render"
)

func teamTasks() memberdata.Collection {
	owner := []string{"what", "status", "due", "cost", "note"}
	return memberdata.Collection{Name: "tasks", Title: "Tasks", Notice: "Your team sees what you add.",
		Purpose: "to plan the work", Basis: "contract", UntilErased: true, Signed: true,
		Fields: []form.Field{
			{Name: "what", Label: "What", Kind: form.Line, Required: true},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"To do", "Doing", "Done"}},
			{Name: "due", Label: "Due", Kind: form.Date},
			{Name: "cost", Label: "Cost", Kind: form.Number},
			{Name: "note", Label: "Private note", Kind: form.Para},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Delete},
			{Who: memberdata.Member, May: memberdata.Read, Fields: owner[:4]},
			{Who: memberdata.Member, May: memberdata.Change, Fields: []string{"status"}},
		}}
}

const appLayout = `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
	`{% for s in page.sections %}{% if s.app_data %}{{ s.app_data.body }}{% end %}{% end %}</body></html>`

// appSite is a site whose pages show a team's tasks, with Ana and Bo
// signed in to it and what its jobs were told.
func appSite(t *testing.T, look map[string]any) (*Site, *memberdata.Store, *visitor, *visitor, *[]string) {
	t.Helper()
	_, members := memberSite(t, "open")
	d := map[string]any{"name": "tasks", "view": "board", "group": "status"}
	for k, v := range look {
		d[k] = v
	}
	st := published(t, map[string]any{
		"index": map[string]any{"title": "Home"},
		"plan":  map[string]any{"title": "Plan", "sections": []any{map[string]any{"app_data": d}}},
		"mine": map[string]any{"title": "Mine", MembersOnlyField: true, "sections": []any{
			map[string]any{"app_data": map[string]any{"name": "tasks", "whose": "mine", "view": "table"}}}},
	})
	st.Layouts = render.OneLayout(appLayout)
	st.Members = &Members{Store: members, Mode: "open", Party: memberSiteParty}
	store, err := memberdata.Open(filepath.Join(t.TempDir(), "memberdata"))
	if err != nil {
		t.Fatal(err)
	}
	set := &memberdata.Set{Collections: []memberdata.Collection{teamTasks(), claimsKept()}}
	told := &[]string{}
	st.MemberData = &MemberData{Set: func() (*memberdata.Set, error) { return set, nil }, Store: store,
		Notify: func(what, coll, id string) { *told = append(*told, what+" "+coll+"/"+id) }}
	ana, bo := &visitor{t: t, st: st, site: "same-origin"}, &visitor{t: t, st: st, site: "same-origin"}
	for v, name := range map[*visitor]string{ana: "Ana", bo: "Bo"} {
		if w, out := signUp(t, v, newDevice(t), name, ""); w.Code != 200 {
			t.Fatalf("%s signs up: %d %v", name, w.Code, out)
		}
	}
	return st, store, ana, bo, told
}

func plan(v *visitor, q string) string { return v.do(http.MethodGet, "/plan"+q, nil, "").Body.String() }

func fromPlan(values url.Values) url.Values {
	values.Set(AppPage, "plan")
	values.Set(AppKey, "tasks")
	return values
}

func holdsAll(t *testing.T, what, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("%s does not hold %q:\n%s", what, w, page)
		}
	}
}

func holdsNone(t *testing.T, what, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if strings.Contains(page, w) {
			t.Errorf("%s holds %q", what, w)
		}
	}
}

func TestPeopleKeepTheirWorkOnAPageTogether(t *testing.T) {
	_, store, ana, bo, told := appSite(t, nil)
	empty := ana.do(http.MethodGet, "/plan", nil, "")
	if cc := empty.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("a page drawn for one person may be kept: %q", cc)
	}
	holdsAll(t, "the page", empty.Body.String(), `action="/app/tasks"`, `name="what"`, `type="date"`, `step="any"`,
		"Other people with an account here can see “What”, “Status”, “Due” and “Cost”.", "Your name is shown with it.",
		"We keep it until you delete it", `href="/app.css"`, `data-live="/live/app/tasks/plan"`)

	w := ana.form("/app/tasks", fromPlan(url.Values{"what": {"Paint <b>the gate</b>"}, "status": {"To do"}, "due": {"2026-06-01"},
		"cost": {"12.50"}, "note": {"Ask the neighbour"}, appKept: {"tasks-by=due&other=1"}}))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/plan?tasks-by=due&tasks-done=added#app-tasks" {
		t.Fatalf("adding one: %d %s\n%s", w.Code, loc, w.Body)
	}
	all, _ := store.All("tasks")
	if len(all) != 1 || all[0].Owner != ana.memberID(t) || all[0].Values["cost"] != "12.50" {
		t.Fatalf("the store holds %+v", all)
	}
	id := all[0].ID
	if len(*told) != 1 || (*told)[0] != "added tasks/"+id {
		t.Errorf("the app's jobs were told %v", *told)
	}
	holdsAll(t, "Ana's page", plan(ana, "?tasks-done=added"), "Added.", "Paint &lt;b&gt;the gate&lt;/b&gt;", "1 June 2026", "12.50", ">You<")
	theirs := plan(bo, "")
	holdsAll(t, "Bo's page", theirs, "Paint &lt;b&gt;the gate", ">Ana<")
	holdsNone(t, "Bo's page", theirs, "neighbour", "Private note:")
	holdsNone(t, "Bo's page of it", plan(bo, "?tasks="+id), "neighbour", "Delete it")
	holdsAll(t, "Ana's page of it", plan(ana, "?tasks="+id), "Ask the neighbour", "Delete it", `name="note"`)

	// Bo moves it on, from the page as Bo saw it, and may do no more.
	was := regexp.MustCompile(`name="app-was" value="([0-9a-f]+)"`).FindStringSubmatch(theirs)
	if len(was) == 0 {
		t.Fatalf("Bo has nothing to move it on with:\n%s", theirs)
	}
	if w := bo.form("/app/tasks/"+id, fromPlan(url.Values{appOnly: {"status"}, "status": {"Doing"}, AppWas: {was[1]}})); w.Code != http.StatusSeeOther {
		t.Fatalf("Bo moving it on: %d %s", w.Code, w.Body)
	}
	for _, x := range []url.Values{{appOnly: {"what"}, "what": {"Bo's"}}, {AppDo: {"delete"}}} {
		if w := bo.form("/app/tasks/"+id, fromPlan(x)); w.Code != http.StatusForbidden {
			t.Errorf("Bo sending %v is answered %d", x, w.Code)
		}
	}
	// What Bo may not change is left as it is, whatever else is sent.
	if w := bo.form("/app/tasks/"+id, fromPlan(url.Values{"what": {"Bo's"}, "status": {"Done"}, "note": {"x"}})); w.Code != http.StatusSeeOther {
		t.Errorf("%d", w.Code)
	}
	if r, _ := store.Get("tasks", id); r.Values["what"] != "Paint <b>the gate</b>" || r.Values["status"] != "Done" || r.Values["note"] != "Ask the neighbour" {
		t.Errorf("it is now %v", r.Values)
	}

	// Ana saves over a change made since: told, with Ana's words in the form.
	w = ana.form("/app/tasks/"+id, fromPlan(url.Values{"what": {"Paint it green"}, "status": {"To do"}, AppWas: {"0000000000000000"}}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a change made meanwhile was written over: %d", w.Code)
	}
	holdsAll(t, "the page again", w.Body.String(), "Somebody changed this while you were writing", `value="Paint it green"`)
	// What is not taken comes back with the reason and what was typed.
	w = ana.form("/app/tasks", fromPlan(url.Values{"what": {"Order paint"}, "due": {"soon"}}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a due date of %q was taken: %d", "soon", w.Code)
	}
	holdsAll(t, "the form again", w.Body.String(), "must be a day", `value="Order paint"`, `<details class="qz-app-add" open>`)

	if w := ana.form("/app/tasks/"+id, fromPlan(url.Values{AppDo: {"delete"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("Ana deleting it: %d", w.Code)
	}
	if all, _ := store.All("tasks"); len(all) != 0 {
		t.Errorf("it is still there: %+v", all)
	}
}

func TestAnAppsRecordsAreAskedForByTheirOwnPages(t *testing.T) {
	st, store, ana, _, _ := appSite(t, nil)
	good := fromPlan(url.Values{"what": {"Paint"}})
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	if w := nobody.form("/app/tasks", good); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?next=%2Fplan" {
		t.Errorf("a visitor adding one: %d %s", w.Code, w.Header().Get("Location"))
	}
	page := plan(nobody, "")
	holdsAll(t, "a visitor's page", page, "Sign in to take part", "/account?next=")
	holdsNone(t, "a visitor's page", page, "<form method=\"post\"", `data-live="/live`)
	ana.site = "cross-site"
	if w := ana.form("/app/tasks", good); w.Code != http.StatusForbidden {
		t.Errorf("another site adding one is answered %d", w.Code)
	}
	ana.site = "same-origin"
	for why, x := range map[string]url.Values{
		"a page that does not show them": {AppPage: {"index"}, AppKey: {"tasks"}, "what": {"Paint"}},
		"a page that is not there":       {AppPage: {"../etc"}, AppKey: {"tasks"}, "what": {"Paint"}},
		"another part of the page":       {AppPage: {"plan"}, AppKey: {"claims"}, "what": {"Paint"}},
	} {
		if w := ana.form("/app/tasks", x); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", why, w.Code)
		}
	}
	// A collection kept for members that no page shows is written at /my/.
	if w := ana.form("/app/claims", url.Values{AppPage: {"plan"}, AppKey: {"claims"}, "subject": {"x"}}); w.Code != http.StatusNotFound {
		t.Errorf("a collection the page does not show: %d", w.Code)
	}
	if w := ana.form("/app/tasks", fromPlan(url.Values{"what": {"Paint"}, form.Honeypot: {"x"}})); w.Code != http.StatusBadRequest {
		t.Errorf("a script filling every field is answered %d", w.Code)
	}
	if all, _ := store.All("tasks"); len(all) != 0 {
		t.Errorf("something was kept: %+v", all)
	}
}

// Asked about a record they are not shown, somebody is told what they are
// told of one that never was: a different answer would say it is there.
func TestARecordNotShownIsOneThatIsNotThere(t *testing.T) {
	_, store, ana, bo, _ := appSite(t, nil)
	c := teamTasks()
	rec, err := store.Create(&c, ana.memberID(t), map[string]string{"what": "Paint", "status": "To do"})
	if err != nil {
		t.Fatal(err)
	}
	if rec, err = store.Hold("tasks", rec.ID); err != nil {
		t.Fatal(err)
	}
	never := strings.Repeat("0", len(rec.ID))
	for _, x := range []url.Values{{appOnly: {"status"}, "status": {"Done"}}, {"status": {"Done"}}, {AppDo: {"delete"}}} {
		held := bo.form("/app/tasks/"+rec.ID, fromPlan(x))
		none := bo.form("/app/tasks/"+never, fromPlan(x))
		if held.Code != none.Code || strings.ReplaceAll(held.Body.String(), rec.ID, never) != none.Body.String() {
			t.Errorf("Bo sending %v about one that is held is answered %d, and %d about one that never was", x, held.Code, none.Code)
		}
	}
	if r, _ := store.Get("tasks", rec.ID); r.Values["status"] != "To do" {
		t.Errorf("Bo changed one they are not shown: %v", r.Values)
	}
}

// whileRead is what somebody sends, with something happening while it is
// being read.
type whileRead struct {
	strings.Reader
	do func()
}

func (b *whileRead) Read(p []byte) (int, error) {
	if b.do != nil {
		b.do()
		b.do = nil
	}
	return b.Reader.Read(p)
}

// An account deleted while something it sent was on its way keeps nothing:
// its records went with it, and this would be one nobody owns.
func TestNothingIsKeptForAnAccountDeletedMeanwhile(t *testing.T) {
	st, store, ana, _, told := appSite(t, nil)
	id := ana.memberID(t)
	body := &whileRead{Reader: *strings.NewReader(fromPlan(url.Values{"what": {"Paint"}}).Encode()),
		do: func() {
			if gone, err := st.forgetMember(id, func() error { return st.Members.Store.Delete(id) }); err != nil || !gone {
				t.Errorf("the account is not deleted: %v %v", gone, err)
			}
		}}
	w := ana.send(http.MethodPost, "/app/tasks", body, "application/x-www-form-urlencoded")
	if w.Code != http.StatusForbidden {
		t.Errorf("answered %d: %s", w.Code, w.Body)
	}
	if all, _ := store.All("tasks"); len(all) != 0 || len(*told) != 0 {
		t.Errorf("kept %+v, and told the app's jobs %v", all, *told)
	}
}

func TestFindingAndOrderingTellNothingThatIsNotShown(t *testing.T) {
	_, store, ana, bo, _ := appSite(t, map[string]any{"view": "list"})
	c := teamTasks()
	id := ana.memberID(t)
	for _, x := range [][3]string{{"Alpha", "2026-06-03", "zebra"}, {"Beta", "2026-06-01", "apple"}, {"Gamma", "2026-06-02", "mango"}, {"Delta", "", "kiwi"}} {
		if _, err := store.Create(&c, id, map[string]string{"what": x[0], "due": x[1], "note": x[2], "status": "Doing"}); err != nil {
			t.Fatal(err)
		}
	}
	order := func(page string) string {
		var out []string
		for _, m := range regexp.MustCompile(`qz-app-title"><a [^>]*>([^<]+)`).FindAllStringSubmatch(page, -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	if got := order(plan(bo, "?tasks-by=due")); got != "Beta Gamma Alpha Delta" {
		t.Errorf("by when they are due: %s", got)
	}
	if got := order(plan(bo, "?tasks-by=-due")); got != "Alpha Gamma Beta Delta" {
		t.Errorf("the other way: %s", got)
	}
	// The private note's words find nothing, and order nothing, for Bo.
	if got := order(plan(bo, "?tasks-q=zebra")); got != "" {
		t.Errorf("Bo finds %q by a note that is not shown", got)
	}
	if got := order(plan(ana, "?tasks-q=zebra")); got != "Alpha" {
		t.Errorf("Ana finds %q by the note", got)
	}
	if a, b := order(plan(bo, "?tasks-by=note")), order(plan(bo, "")); a != b {
		t.Errorf("the note orders Bo's list: %s, not %s", a, b)
	}
	if got := order(plan(bo, "?tasks-is-status=Done")); got != "" {
		t.Errorf("none is done, and %q is shown", got)
	}
	if got := order(plan(bo, "?tasks-q=ana")); len(strings.Fields(got)) != 4 {
		t.Errorf("by whose they are: %q", got)
	}
	// One's own page of them, for members, has nobody else's.
	if got := bo.do(http.MethodGet, "/mine", nil, "").Body.String(); strings.Contains(got, "Alpha") || !strings.Contains(got, "Nothing here yet.") {
		t.Errorf("Bo's own list:\n%s", got)
	}
	holdsAll(t, "Ana's own list", ana.do(http.MethodGet, "/mine", nil, "").Body.String(), "<table>", "Alpha", "Private note")
}

func TestAPageIsToldOfWhatItsReaderCanSee(t *testing.T) {
	st, store, ana, bo, _ := appSite(t, nil)
	c := teamTasks()
	r, err := store.Create(&c, ana.memberID(t), map[string]string{"what": "Paint", "note": "one"})
	if err != nil {
		t.Fatal(err)
	}
	at := func(v *visitor) string { return st.appVersion(&c, memberdata.Reader{ID: v.memberID(t)}) }
	a, b := at(ana), at(bo)
	if r, err = store.Rewrite(&c, r, memberdata.Reader{ID: ana.memberID(t)}, []string{"note"}, map[string]string{"note": "two"}, ""); err != nil {
		t.Fatal(err)
	}
	if at(ana) == a {
		t.Error("Ana's page is not told of Ana's note")
	}
	if at(bo) != b {
		t.Error("Bo's page is told that something Bo cannot see changed")
	}
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	if w := nobody.do(http.MethodGet, "/live/app/tasks/plan", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("a visitor may listen to what they cannot see: %d", w.Code)
	}
	if w := ana.do(http.MethodGet, "/live/app/tasks/index", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("a page that shows none is streamed to: %d", w.Code)
	}
}

// A preview and the publish checks draw one with nobody asking.
func TestASectionIsDrawnWithMadeUpRowsBeforeItIsPublished(t *testing.T) {
	st, store, ana, _, _ := appSite(t, nil)
	c := teamTasks()
	if _, err := store.Create(&c, ana.memberID(t), map[string]string{"what": "Something of Ana's"}); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"board", "table", "cards", "list", "nonsense"} {
		got := string(st.appDataSample(map[string]any{"name": "tasks", "view": view}, 1, "plan", nil))
		holdsAll(t, view, got, "Made-up rows", "What 1", "<fieldset disabled>")
		holdsNone(t, view, got, "Something of Ana", "data-live")
	}
	holdsAll(t, "one nobody declared", string(st.appDataSample(map[string]any{"name": "nothing"}, 1, "plan", nil)), "once it is published")
}

// Every class the markup and the script use is one the stylesheet has, or
// the site's own.
func TestTheSectionsClassesAreStyled(t *testing.T) {
	script, _ := os.ReadFile("live.js")
	for _, m := range regexp.MustCompile(`qz-app[a-z-]*`).FindAllString(appHTML+string(script), -1) {
		if !strings.Contains(appCSS, "."+m) {
			t.Errorf("%s is not styled", m)
		}
	}
}

// A field may be called what the part's own forms call something: what
// somebody types in it is what is kept, and it does nothing else.
func TestAFieldMayBeCalledPageOrDo(t *testing.T) {
	st, store, ana, _, _ := appSite(t, nil)
	names := []string{"page", "key", "with", "was", "only", "stay", "do"}
	books := memberdata.Collection{Name: "tasks", Title: "Reading", Notice: "Yours.", Purpose: "to keep a place", Basis: "contract",
		UntilErased: true, Rules: []memberdata.Rule{{Who: memberdata.Owner, May: memberdata.Read, Fields: names},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: names}, {Who: memberdata.Owner, May: memberdata.Change, Fields: names},
			{Who: memberdata.Owner, May: memberdata.Delete}}}
	for _, n := range names {
		books.Fields = append(books.Fields, form.Field{Name: n, Label: "É" + n, Kind: form.Line, Required: n == "page"})
	}
	if err := books.Validate(); err != nil {
		t.Fatal(err)
	}
	set := &memberdata.Set{Collections: []memberdata.Collection{books}}
	st.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }

	// fill sends the first form on the page that goes to action, as a
	// browser would, with word typed in each of its fields.
	fill := func(at, action, word string) *httptest.ResponseRecorder {
		t.Helper()
		html := ana.do(http.MethodGet, at, nil, "").Body.String()
		from := strings.Index(html, `<form method="post" action="`+action+`"`)
		if from < 0 {
			t.Fatalf("no form goes to %s:\n%s", action, html)
		}
		part, _, _ := strings.Cut(html[from:], "</form>")
		sent := url.Values{}
		for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(part, -1) {
			sent.Add(m[1], strings.ReplaceAll(m[2], "&amp;", "&"))
		}
		for _, n := range names {
			sent.Add(n, word)
		}
		return ana.form(action, sent)
	}
	if w := fill("/plan", "/app/tasks", "42"); w.Code != http.StatusSeeOther {
		t.Fatalf("adding one: %d %s", w.Code, w.Body)
	}
	all, _ := store.All("tasks")
	if len(all) != 1 {
		t.Fatalf("%+v", all)
	}
	for _, n := range names {
		if got := all[0].Values[n]; got != "42" {
			t.Errorf("%s was typed as 42 and kept as %q", n, got)
		}
	}
	id := all[0].ID
	if w := fill("/plan?tasks="+id, "/app/tasks/"+id, "delete"); w.Code != http.StatusSeeOther {
		t.Fatalf("changing it: %d %s", w.Code, w.Body)
	}
	if r, err := store.Get("tasks", id); err != nil || r.Values["page"] != "delete" || r.Values["do"] != "delete" {
		t.Errorf("after a change it is %+v, %v", r.Values, err)
	}

	// What is wrong is said with the field's name as it is written.
	w := fill("/plan", "/app/tasks", "")
	holdsAll(t, "the form again", w.Body.String(), "Épage is required.")
}
