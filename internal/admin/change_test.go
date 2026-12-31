// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// changeSite is a draft with a page of parts, and one block two pages use.
func changeSite(t *testing.T) (*Server, string) {
	t.Helper()
	srv, token := setup(t)
	card := func(title string) map[string]any { return map[string]any{"title": title, "body": title + ", in full."} }
	pages := map[string]any{
		"index": map[string]any{"title": "Vale Joinery", "hero": map[string]any{"lead": "[[what you make]]"},
			"sections": []any{
				map[string]any{"features": map[string]any{"title": "What we do", "items": []any{card("Doors"), card("Windows")}}},
				map[string]any{"quote": map[string]any{"text": "It closes softly.", "by": "Ann"}},
				map[string]any{"cta": map[string]any{"title": "Talk to us", "cta_label": "Write", "cta_href": "/about"}},
			}},
		"about": map[string]any{"title": "About", "body": "Who we are."},
	}
	if _, err := site.SaveDraft(srv.Store, pages, "arrange it", "editor"); err != nil {
		t.Fatal(err)
	}
	return srv, token
}

// touch does one thing as the screen does, and reads its answer.
func touch(t *testing.T, srv *Server, token string, form url.Values) (int, changed) {
	t.Helper()
	if form.Get("page") == "" {
		form.Set("page", "index")
	}
	r := httptest.NewRequest(http.MethodPost, "/change", strings.NewReader(form.Encode()))
	for k, v := range map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Authorization": "Bearer " + token,
		"Sec-Fetch-Site": "same-origin", "X-Quilzo-Change": "1"} {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	var a changed
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("the answer is not what the screen reads: %v", err)
		}
	}
	return w.Code, a
}

func say(path, value string) url.Values {
	return url.Values{"do": {"words"}, "path": {path}, "value": {value}}
}

// value is what a page of the draft holds at a path of map keys and places.
func valueAt(t *testing.T, srv *Server, page, path string) any {
	t.Helper()
	pages, err := site.PagesAt(srv.Store, srv.Store.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	v := pages[page]
	for _, k := range strings.Split(path, ".") {
		switch at := v.(type) {
		case map[string]any:
			v = at[k]
		case []any:
			i := int(k[0] - '0')
			if i >= len(at) {
				return nil
			}
			v = at[i]
		default:
			return nil
		}
	}
	return v
}

// TestTouchedWordsAreSaved: words changed on the page are saved where they are
// kept, one undo takes them back and one puts them there again.
func TestTouchedWordsAreSaved(t *testing.T) {
	srv, token := changeSite(t)
	const at = "sections.0.features.items.1.title"
	code, a := touch(t, srv, token, say(at, "Sash windows"))
	if code != http.StatusOK || a.Error != "" || a.Redraw {
		t.Fatalf("saving words answered %d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", at); got != "Sash windows" {
		t.Fatalf("the draft holds %q", got)
	}
	if a.Undo == "" || a.Base != srv.Store.GetRef(site.RefDraft) {
		t.Errorf("nothing is offered to take back, or the screen is told of another version: %+v", a)
	}
	if code, a = touch(t, srv, token, url.Values{"do": {"undo"}}); code != http.StatusOK || valueAt(t, srv, "index", at) != "Windows" {
		t.Fatalf("undo answered %d %+v and left %q", code, a, valueAt(t, srv, "index", at))
	}
	if a.Redo == "" {
		t.Error("what was taken back cannot be put there again")
	}
	if code, _ = touch(t, srv, token, url.Values{"do": {"redo"}}); code != http.StatusOK || valueAt(t, srv, "index", at) != "Sash windows" {
		t.Fatalf("putting it back answered %d and left %q", code, valueAt(t, srv, "index", at))
	}
}

// TestAHeadlineNobodyWroteCanBeWritten: the headline a visitor sees is the
// page's name until somebody writes one, and it can be touched all the same.
func TestAHeadlineNobodyWroteCanBeWritten(t *testing.T) {
	srv, token := changeSite(t)
	st := srv.changeStateOf(principal{Name: "editor", Role: auth.RoleAdmin}, "index", "", draftPages(t, srv))
	if len(st.Top) == 0 || st.Top[0].Path != "hero.title" || st.Top[0].Now != "Vale Joinery" {
		t.Fatalf("the headline is not offered, or not as what the page shows: %+v", st.Top)
	}
	if code, a := touch(t, srv, token, say("hero.title", "Doors that close softly")); code != http.StatusOK {
		t.Fatalf("answered %d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", "hero.title"); got != "Doors that close softly" {
		t.Errorf("the headline is %v", got)
	}
	if got := valueAt(t, srv, "index", "title"); got != "Vale Joinery" {
		t.Errorf("the page was given another name with it: %v", got)
	}
}

func draftPages(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	pages, err := site.PagesAt(srv.Store, srv.Store.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// TestPartsAreMovedCopiedAddedAndTakenAway, by buttons and by dragging, which
// is "to" and lands in the same place.
func TestPartsAreMovedCopiedAddedAndTakenAway(t *testing.T) {
	srv, token := changeSite(t)
	kinds := func() string {
		var out []string
		parts, _ := draftPages(t, srv)["index"].(map[string]any)["sections"].([]any)
		for i := range parts {
			k, _ := section.KindAt(draftPages(t, srv)["index"], i)
			out = append(out, k)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		do   url.Values
		want string
		at   int
	}{
		{url.Values{"do": {"down"}, "path": {"sections.0"}}, "quote features cta", 1},
		{url.Values{"do": {"up"}, "path": {"sections.1"}}, "features quote cta", 0},
		{url.Values{"do": {"to"}, "path": {"sections.2"}, "to": {"0"}}, "cta features quote", 0},
		{url.Values{"do": {"copy"}, "path": {"sections.2"}}, "cta features quote quote", 3},
		{url.Values{"do": {"remove"}, "path": {"sections.0"}}, "features quote quote", 0},
		{url.Values{"do": {"add"}, "kind": {"faq"}, "path": {"sections.0"}}, "features faq quote quote", 1},
	} {
		code, a := touch(t, srv, token, c.do)
		if code != http.StatusOK || kinds() != c.want || a.At != c.at || !a.Redraw || a.Say == "" {
			t.Fatalf("%v answered %d %+v and left %q, want %q at %d", c.do, code, a, kinds(), c.want, c.at)
		}
	}
	// Each is one step back.
	for range 6 {
		if code, a := touch(t, srv, token, url.Values{"do": {"undo"}}); code != http.StatusOK {
			t.Fatalf("undo answered %d %+v", code, a)
		}
	}
	if kinds() != "features quote cta" {
		t.Errorf("six undos left %q", kinds())
	}
}

// TestTwoPeopleChangeOnePage: two who change different things both keep them,
// each from the version they were looking at. Over the same words the second
// is told, keeps what they typed, and nothing of the first is lost.
func TestTwoPeopleChangeOnePage(t *testing.T) {
	srv, token := changeSite(t)
	base := srv.Store.GetRef(site.RefDraft)
	from := func(v url.Values) url.Values { v.Set("base", base); return v }
	if code, a := touch(t, srv, token, from(say("hero.lead", "Doors for old houses"))); code != http.StatusOK {
		t.Fatalf("the first answered %d %+v", code, a)
	}
	code, a := touch(t, srv, token, from(say("sections.2.cta.title", "Write to us")))
	if code != http.StatusOK || !a.Redraw {
		t.Fatalf("a change elsewhere answered %d %+v; it should be saved, and the page drawn with both", code, a)
	}
	if valueAt(t, srv, "index", "hero.lead") != "Doors for old houses" || valueAt(t, srv, "index", "sections.2.cta.title") != "Write to us" {
		t.Fatal("one of two changes was lost")
	}
	code, a = touch(t, srv, token, from(say("hero.lead", "Windows")))
	if code != http.StatusConflict || a.Error == "" || a.Kept != "Windows" {
		t.Fatalf("the same words changed twice answered %d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", "hero.lead"); got != "Doors for old houses" {
		t.Errorf("the first person's words became %v", got)
	}
}

// TestWhatCannotBeTouched: nothing but a value that is there, by somebody who
// may change the page.
func TestWhatCannotBeTouched(t *testing.T) {
	srv, token := changeSite(t)
	was := srv.Store.GetRef(site.RefDraft)
	for name, v := range map[string]url.Values{
		"a value no page has":        say("sections.0.features.secret", "x"),
		"a part that is not there":   say("sections.9.cta.title", "x"),
		"a part of another kind":     say("sections.1.cta.title", "x"),
		"another page by its path":   say("../about.title", "x"),
		"a link that runs a script":  say("sections.2.cta.cta_href", "javascript:alert(1)"),
		"more than a page holds":     say("hero.lead", strings.Repeat("a", maxTouched+1)),
		"a part nobody has heard of": {"do": {"add"}, "kind": {"nothing"}, "path": {"sections.0"}},
		"nothing at all":             {"do": {""}},
		"a page that is not there":   {"do": {"words"}, "page": {"gone"}, "path": {"title"}, "value": {"x"}},
	} {
		code, a := touch(t, srv, token, v)
		if code != http.StatusConflict || a.Error == "" {
			t.Errorf("%s answered %d %+v", name, code, a)
		}
	}
	if srv.Store.GetRef(site.RefDraft) != was {
		t.Error("something was saved all the same")
	}
	_, viewer := signedInAs(t, srv, "rae", auth.RoleReader)
	if code, _ := touch(t, srv, viewer, say("hero.lead", "x")); code != http.StatusForbidden {
		t.Errorf("somebody who may only look was answered %d", code)
	}
	if w := get(t, srv, "/change", ""); w.Code == http.StatusOK {
		t.Error("the screen is shown to somebody not signed in")
	}
}

// signedInAs is another person of the site, signed in as people are.
func signedInAs(t *testing.T, srv *Server, name string, role auth.Role) (*Server, string) {
	t.Helper()
	if err := srv.Policy.Grant(auth.Binding{Principal: name, Role: role, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := srv.Tokens.IssueSession(name, name, role, "/", 3600e9, role, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	return srv, secret
}

// TestTheListDoesWhatTouchingDoes: for a screen reader, a switch or a browser
// without scripts, the same page as forms: every value has a box with a name,
// and each form does what it says and comes back to its part.
func TestTheListDoesWhatTouchingDoes(t *testing.T) {
	srv, token := changeSite(t)
	page := get(t, srv, "/change?view=list", token).Body.String()
	for _, f := range srv.changeStateOf(principal{Name: "editor", Role: auth.RoleAdmin}, "index", "", draftPages(t, srv)).Parts[0].Fields {
		if !strings.Contains(page, `id="`+f.ID()+`"`) || !strings.Contains(page, `for="`+f.ID()+`"`) {
			t.Errorf("%s has no box, or its box no name", f.Path)
		}
	}
	code, to := postFormLoc(t, srv, token, "/change", url.Values{"page": {"index"}, "do": {"down"}, "path": {"sections.0"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(to, "/change?") || !strings.HasSuffix(to, "#part-2") {
		t.Errorf("moving a part answered %d, to %q", code, to)
	}
	if k, _ := section.KindAt(draftPages(t, srv)["index"], 1); k != "features" {
		t.Errorf("the part was not moved: %s is second", k)
	}
}

// TestWhatIsTypedGoesWithAnyButton: a part is one form on the list, so words
// typed and not saved are not lost to a press of Move down, and a refusal
// draws them again.
func TestWhatIsTypedGoesWithAnyButton(t *testing.T) {
	srv, token := changeSite(t)
	w := postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"down"}, "whole": {"1"}, "path": {"sections.0"},
		"v.sections.0.features.title": {"What we make"}, "v.sections.0.features.items.0.title": {"Oak doors"}}.Encode())
	if w.Code != http.StatusSeeOther || valueAt(t, srv, "index", "sections.1.features.title") != "What we make" ||
		valueAt(t, srv, "index", "sections.1.features.items.0.title") != "Oak doors" {
		t.Fatalf("answered %d, and the part holds %v", w.Code, valueAt(t, srv, "index", "sections.1"))
	}
	// A card, by the list's own names.
	postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"card-down"}, "whole": {"1"}, "path": {"sections.1"},
		"card": {"sections.1.features.items.0.title"}}.Encode())
	if got := valueAt(t, srv, "index", "sections.1.features.items.1.title"); got != "Oak doors" {
		t.Errorf("the card was not moved: %v is second", got)
	}
	was := srv.Store.GetRef(site.RefDraft)
	w = postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"fields"}, "path": {"sections.2"},
		"v.sections.2.cta.title": {"Come and see us"}, "v.sections.2.cta.cta_href": {"javascript:alert(1)"}}.Encode())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `value="Come and see us"`) || !strings.Contains(w.Body.String(), "Nothing is found there") {
		t.Errorf("a refusal answered %d and lost what was typed, or did not say why", w.Code)
	}
	if srv.Store.GetRef(site.RefDraft) != was {
		t.Error("half of what was refused was saved")
	}
}

// TestABlankIsAskedForAndNotWritten: a value only the owner knows is an empty
// box that says what goes in it, and saving the rest does not empty it.
func TestABlankIsAskedForAndNotWritten(t *testing.T) {
	srv, token := changeSite(t)
	page := get(t, srv, "/change?view=list", token).Body.String()
	if strings.Contains(page, "[[what you make]]") || !strings.Contains(page, `placeholder="what you make"`) {
		t.Error("the blank is shown as its marks")
	}
	postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"fields"}, "v.hero.lead": {""}, "v.hero.title": {""},
		"v.title": {"Vale Joiners"}}.Encode())
	if got := valueAt(t, srv, "index", "hero.lead"); got != "[[what you make]]" {
		t.Errorf("the blank became %v", got)
	}
	if got := valueAt(t, srv, "index", "title"); got != "Vale Joiners" {
		t.Errorf("the name beside it is %v", got)
	}
}

// TestThePageToTouchIsThePage: what is drawn to be touched is what a visitor
// gets and marks that show nowhere, and a visitor's page has none of them.
func TestThePageToTouchIsThePage(t *testing.T) {
	srv, token := changeSite(t)
	plain, marked := get(t, srv, "/preview/index?plain=1", token).Body.String(), get(t, srv, "/preview/index?plain=1&touch=1", token).Body.String()
	if strings.Contains(plain, "qz=") || strings.Contains(plain, "quilzo-change") {
		t.Error("the page a visitor gets carries the marks")
	}
	if !strings.Contains(marked, "<!--qz=page.") {
		t.Fatal("nothing on the page to touch is marked")
	}
	bare := regexp.MustCompile(`<!--/?qz[^>]*-->|<meta name="quilzo-change"[^>]*>`).ReplaceAllString(marked, "")
	if squash(bare) != squash(plain) {
		t.Error("the page to touch is not the page a visitor gets")
	}
	m := regexp.MustCompile(`<meta name="quilzo-change" content="([^"]*)">`).FindStringSubmatch(marked)
	if m == nil {
		t.Fatal("the page does not say what is on it")
	}
	var st changeState
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Parts) != 3 || st.Base != srv.Store.GetRef(site.RefDraft) {
		t.Errorf("the page tells of %d parts at %s", len(st.Parts), st.Base)
	}
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
