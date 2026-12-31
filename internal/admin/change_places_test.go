// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

const openingHours = `[{"table":{"columns":["Day","From","To"],"rows":[{"cells":["Sat","9","17"]},{"cells":["Sun","closed","closed"]}]}}]`

// TestWordsGoWithTheirColumn: the page somebody writes on was drawn before a
// column of it was moved or taken away, by themselves or by somebody else.
func TestWordsGoWithTheirColumn(t *testing.T) {
	const from = "sections.0.table.rows.1.cells.1"
	for _, c := range []struct{ do, column, at, clash string }{
		{"down", "sections.0.table.columns.1", "sections.0.table.rows.1.cells.2", ""},
		{"up", "sections.0.table.columns.2", "sections.0.table.rows.1.cells.2", ""},
		{"copy", "sections.0.table.columns.0", "sections.0.table.rows.1.cells.2", ""},
		{"remove", "sections.0.table.columns.1", "", "gone"},
		{"remove", "sections.0.table.columns.2", "sections.0.table.rows.1.cells.1", ""},
	} {
		srv, token := draftWith(t, openingHours)
		_, other := signedInAs(t, srv, "bo", auth.RoleAdmin)
		drawn := srv.Store.GetRef(site.RefDraft)
		if _, a := touch(t, srv, other, does(c.do, c.column, "of", "column")); a.Error != "" {
			t.Fatal(a.Error)
		}
		_, a := touch(t, srv, token, with(say(from, "10"), "was", "closed", "drawn", drawn, "base", drawn))
		if a.Clash != c.clash {
			t.Errorf("after %s of %s the answer is %+v", c.do, c.column, a)
		} else if c.at != "" && valueAt(t, srv, "index", c.at) != "10" {
			t.Errorf("after %s of %s the row is %v", c.do, c.column, valueAt(t, srv, "index", "sections.0.table.rows.1.cells"))
		}
	}
}

// TestOneLineAfterAnotherIsEmptied: the next line is written in, twice, on the
// page as it was before the one above it went.
func TestOneLineAfterAnotherIsEmptied(t *testing.T) {
	srv, token := draftWith(t, `[{"pricing":{"title":"P","items":[{"name":"Small","features":["Tea","Coffee","Cake"]}]}}]`)
	drawn := srv.Store.GetRef(site.RefDraft)
	const line = "sections.0.pricing.items.0.features."
	if _, a := touch(t, srv, token, with(say(line+"1", ""), "was", "Coffee", "drawn", drawn)); !a.Gone || a.From != drawn {
		t.Fatalf("the emptied line answered %+v", a)
	}
	was := "Cake"
	for _, words := range []string{"Chocolate cake", "Chocolate cake with cream", "Cake again"} {
		if _, a := touch(t, srv, token, with(say(line+"2", words), "was", was, "drawn", drawn)); a.Error != "" || a.Path != line+"1" || valueAt(t, srv, "index", line+"1") != words {
			t.Fatalf("%q answered %+v; the lines are %v", words, a, valueAt(t, srv, "index", "sections.0.pricing.items.0.features"))
		}
		was = words
	}
}

// TestAButtonIsAboutTheLineItWasBeside: lines emptied beside it go first.
func TestAButtonIsAboutTheLineItWasBeside(t *testing.T) {
	for _, c := range []struct{ emptied, button, line, want, says string }{
		{"0", "card-remove", "1", "C D", "The paragraph is taken away."},
		{"0", "card-copy", "1", "B B C D", "There are two"},
		{"0", "card-down", "1", "C B D", "The paragraph moved down."},
		{"0", "card-up", "3", "B D C", "The paragraph moved up."},
		{"3", "card-remove", "1", "A C", "The paragraph is taken away."},
		{"0 1", "card-remove", "2", "D", "The paragraph is taken away."},
		{"1", "card-remove", "1", "A C D", "The paragraph was empty, so it is taken away."},
	} {
		srv, token := draftWith(t, `[{"prose":{"title":"We","paragraphs":["A","B","C","D"]}}]`)
		_, form := changeList(t, srv, token, "/change?page=index&view=list")
		for _, n := range strings.Fields(c.emptied) {
			form.Set("v.sections.0.prose.paragraphs."+n, "")
		}
		card := "card.0"
		if _, there := form[card]; !there {
			t.Fatalf("the list has no choice of paragraphs: %v", form)
		}
		form.Set(card, strings.Replace(form.Get(card), "paragraphs.0", "paragraphs."+c.line, 1))
		code, loc := postFormLoc(t, srv, token, "/change", with(form, "do", c.button+"@sections.0"))
		to, _ := url.Parse(loc)
		if code != http.StatusSeeOther || to == nil || !strings.HasPrefix(to.Query().Get("m"), c.says) {
			t.Errorf("%+v answered %d to %s", c, code, loc)
			continue
		}
		var got []string
		for _, v := range valueAt(t, srv, "index", "sections.0.prose.paragraphs").([]any) {
			got = append(got, fmt.Sprint(v))
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%+v leaves %v", c, got)
		}
	}
}

// twiceOver is a site whose first page shows one part, kept elsewhere, twice.
func twiceOver(t *testing.T) (*Server, string) {
	t.Helper()
	srv, token := draftWith(t, `[{"pricing":{"title":"Ours","items":[{"name":"One","features":["A thing"]}]}},{"block":{"page":"kept"}},{"block":{"page":"kept"}}]`)
	pages := draftPages(t, srv)
	pages["kept"] = map[string]any{"block": true, "title": "Kept", "sections": []any{map[string]any{"pricing": map[string]any{"title": "Theirs",
		"items": []any{map[string]any{"name": "Two", "features": []any{"A", "B", "C", "D"}}}}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "a part to use again", "somebody"); err != nil {
		t.Fatal(err)
	}
	return srv, token
}

func TestAPartThatStandsTwiceIsOnePlace(t *testing.T) {
	srv, token := twiceOver(t)
	const first, second, kept = "v.sections.1.pricing.items.0.features.0", "v.sections.2.pricing.items.0.features.0", "sections.0.pricing.items.0.features"
	lines := func() string { return inJSON(t, valueAt(t, srv, "kept", kept)) }
	_, form := changeList(t, srv, token, "/change?page=index&view=list")
	w := postForm(t, srv, "/change", token, with(form, first, "one", second, "two", "do", "fields@").Encode())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "two different things were written in it") || lines() != `["A","B","C","D"]` {
		t.Errorf("two different things answered %d and left %s", w.Code, lines())
	}
	for _, c := range []struct{ one, two, want string }{{"one", "one", `["one","B","C","D"]`}, {"one", "two", `["two","B","C","D"]`}, {"", "", `["B","C","D"]`}} {
		if code, loc := postFormLoc(t, srv, token, "/change", with(form, first, c.one, second, c.two, "do", "fields@", "base", srv.Store.GetRef(site.RefDraft))); code != http.StatusSeeOther || lines() != c.want {
			t.Errorf("%q and %q answered %d (%s) and left %s", c.one, c.two, code, loc, lines())
		}
	}
	// One more line, in the list, goes to the part it is under.
	_, form = changeList(t, srv, token, "/change?page=index&view=list")
	if code, _ := postFormLoc(t, srv, token, "/change", with(form, "do", "line@sections.2.pricing.items.0.features")); code != http.StatusSeeOther || lines() != `["B","C","D","Another thing"]` ||
		inJSON(t, valueAt(t, srv, "index", kept)) != `["A thing"]` {
		t.Errorf("one more line answered %d and left %s here and %s there", code, valueAt(t, srv, "index", kept), lines())
	}
}

// TestWordsOfAClosedPageStayThere: somebody who may not read a page reads none
// of it in the history, is not offered its part and cannot put it on a page.
func TestWordsOfAClosedPageStayThere(t *testing.T) {
	srv, token, _ := sharedSite(t)
	_, sam := signedInAs(t, srv, "sam", auth.RoleAuthor)
	if err := srv.Policy.Grant(auth.Binding{Principal: "sam", Role: auth.RoleReader, Resource: "/hours", Deny: true}); err != nil {
		t.Fatal(err)
	}
	const secret = "Ada is let go in March"
	if _, a := touch(t, srv, token, with(say("sections.0.cta.title", secret), "page", "hours")); a.Error != "" || a.Undo != "change “"+secret+"”" {
		t.Fatalf("answered %+v", a)
	}
	mine, theirs := html.UnescapeString(get(t, srv, "/history", token).Body.String()), html.UnescapeString(get(t, srv, "/history", sam).Body.String())
	if !strings.Contains(mine, "change “"+secret+"” on hours") || strings.Contains(theirs, secret) || !strings.Contains(theirs, "change words on hours") {
		t.Errorf("the history shows it to who may read it: %v, and to who may not: %v", strings.Contains(mine, secret), strings.Contains(theirs, secret))
	}
	touch(t, srv, token, url.Values{"page": {"hours"}, "do": {"undo"}})
	if got := html.UnescapeString(get(t, srv, "/history", sam).Body.String()); strings.Contains(got, secret) {
		t.Error("taking it back says it")
	}
	if page := get(t, srv, "/change?page=index&view=list", sam).Body.String(); strings.Contains(page, "@=hours") || !strings.Contains(get(t, srv, "/change?page=index&view=list", token).Body.String(), "@=hours") {
		t.Error("the part is offered to who may not read it, or not to who may")
	}
	pages := draftPages(t, srv)
	pages["extra"] = map[string]any{"title": "Extra", "sections": []any{map[string]any{"quote": map[string]any{"text": "Good."}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "one more page", "somebody"); err != nil {
		t.Fatal(err)
	}
	if code, a := touch(t, srv, sam, url.Values{"page": {"extra"}, "do": {"add"}, "path": {"sections.0"}, "block": {"hours"}}); code == http.StatusOK || !strings.Contains(a.Error, "may not read") {
		t.Errorf("putting it on a page answered %d %+v", code, a)
	}
	sam_ := principal{Name: "sam"}
	body := map[string]any{"sections": []any{map[string]any{"block": map[string]any{"page": "hours"}}}}
	if srv.hiddenReuse(sam_, "extra", body) == "" || srv.hiddenReuse(sam_, "index", body) != "" {
		t.Error("a page saved whole may show it, or one that did before may not be saved")
	}
}

// TestAPageBroughtInIsListed: one text and no parts.
func TestAPageBroughtInIsListed(t *testing.T) {
	srv, token := changeSite(t)
	page, form := changeList(t, srv, token, "/change?page=about&view=list")
	if form.Get("v.body") != "Who we are." || !strings.Contains(page, "v.body") {
		t.Errorf("the list of a page that is one text has %v", form)
	}
	if _, a := touch(t, srv, token, with(say("body", "Who we were."), "page", "about", "was", "Who we are.")); a.Error != "" || valueAt(t, srv, "about", "body") != "Who we were." {
		t.Errorf("answered %+v", a)
	}
	// A box the screen did not list says nothing of what was there, and nothing
	// somebody else wrote meanwhile is written over.
	drawn := srv.Store.GetRef(site.RefDraft)
	if _, a := touch(t, srv, token, with(say("body", "Who we are now."), "page", "about", "drawn", drawn)); a.Error != "" {
		t.Errorf("answered %+v", a)
	}
	if _, a := touch(t, srv, token, with(say("body", "Not seen."), "page", "about", "drawn", drawn)); a.Clash != "changed" || a.Theirs != "Who we are now." {
		t.Errorf("words nobody saw were written over: %+v", a)
	}
}

// TestADrawingSaysWhatTurned: which parts are arranged otherwise since the
// drawing the screen had, and where a place in one is.
func TestADrawingSaysWhatTurned(t *testing.T) {
	srv, token := changeSite(t)
	const doors = "sections.0.features.items.0.title"
	state := func(then string, ask ...string) changeState {
		q := url.Values{"plain": {"1"}, "touch": {"1"}, "then": {then}, "at": ask}
		body := get(t, srv, "/preview/index?"+q.Encode(), token).Body.String()
		_, meta, _ := strings.Cut(body, `<meta name="quilzo-change" content="`)
		meta, _, _ = strings.Cut(meta, `"`)
		var st struct {
			changeState
			Parts []struct {
				changePart
				Turned bool `json:"turned"`
			} `json:"parts"`
		}
		if err := json.Unmarshal([]byte(html.UnescapeString(meta)), &st); err != nil {
			t.Fatal(err)
		}
		out := st.changeState
		out.Parts = nil
		for _, p := range st.Parts {
			p.changePart.Turned = p.Turned
			out.Parts = append(out.Parts, p.changePart)
		}
		return out
	}
	turned := func(st changeState) string {
		out := ""
		for _, p := range st.Parts {
			out += map[bool]string{true: "x", false: "-"}[p.Turned]
		}
		return out
	}
	drawn := srv.Store.GetRef(site.RefDraft)
	if st := state(drawn, doors); turned(st) != "---" || st.Moved != nil {
		t.Errorf("nothing was done, and it says %s %v", turned(st), st.Moved)
	}
	touch(t, srv, token, say("sections.1.quote.text", "Other words."))
	if st := state(drawn, doors); turned(st) != "---" || st.Moved[doors] != doors {
		t.Errorf("after words it says %s %v", turned(st), st.Moved)
	}
	touch(t, srv, token, does("down", doors))
	if st := state(drawn, doors, "sections.0", "sections.9.x"); turned(st) != "x--" || st.Moved[doors] != "sections.0.features.items.1.title" || st.Moved["sections.0"] != "sections.0" || len(st.Moved) != 2 {
		t.Errorf("after a card moved it says %s %v", turned(st), st.Moved)
	}
	touch(t, srv, token, does("down", "sections.0", "whole", "1"))
	if st := state(drawn, doors); turned(st) != "-x-" || st.Moved[doors] != "sections.1.features.items.1.title" {
		t.Errorf("after the part moved too it says %s %v", turned(st), st.Moved)
	}
	if st := state("nothing", doors); turned(st) != "xxx" || st.Moved != nil {
		t.Errorf("of a version there is not it says %s %v", turned(st), st.Moved)
	}
}

// TestAnAnswerAndTheWordsBesideIt are both saved, also in a part kept elsewhere.
func TestAnAnswerAndTheWordsBesideIt(t *testing.T) {
	srv, token, _ := sharedSite(t)
	form := with(url.Values{"do": {"fill"}, "asks": {"what you make"}, "value": {"Doors"}}, "v.sections.3.cta.title", "By appointment")
	if _, a := touch(t, srv, token, form); a.Error != "" || valueAt(t, srv, "hours", "sections.0.cta.title") != "By appointment" || valueAt(t, srv, "index", "hero.lead") != "Doors" {
		t.Errorf("answered %+v; the part says %v and the page %v", a, valueAt(t, srv, "hours", "sections.0.cta.title"), valueAt(t, srv, "index", "hero.lead"))
	}
	for _, path := range []string{"sections.0.features.3", "sections.0.features", "sections.0.features.items"} {
		if code, a := touch(t, srv, token, say(path, "")); code != http.StatusConflict || a.Error == "" {
			t.Errorf("a place there is not answered %d %+v", code, a)
		}
	}
	if code, a := touch(t, srv, token, does("remove", "sections.1.quote.text", "whole", "")); code == 0 {
		t.Error(a)
	}
}
