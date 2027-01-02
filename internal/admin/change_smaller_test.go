// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// does one thing to a place, as a button of the panel does.
func does(what, path string, more ...string) url.Values {
	f := url.Values{"do": {what}, "path": {path}}
	for i := 0; i+1 < len(more); i += 2 {
		f.Set(more[i], more[i+1])
	}
	return f
}

// draftWith is a site whose first page has these parts.
func draftWith(t *testing.T, parts string) (*Server, string) {
	t.Helper()
	srv, token := changeSite(t)
	pages := draftPages(t, srv)
	var list []any
	if err := json.Unmarshal([]byte(parts), &list); err != nil {
		t.Fatal(err)
	}
	pages["index"].(map[string]any)["sections"] = list
	if _, err := site.SaveDraft(srv.Store, pages, "arrange the parts", "somebody"); err != nil {
		t.Fatal(err)
	}
	return srv, token
}

func inJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const pricesAndTable = `[{"pricing":{"title":"Prices","items":[
	{"name":"Wash","price":"10","features":["a","b","c"]},{"name":"Cut","price":"20","features":["d","e"]}]}},
	{"table":{"title":"Hours","columns":["Day","From","To"],"rows":[{"cells":["Mon","9","5"]},{"cells":["Tue","10","6"]}]}}]`

// TestALineOfAPriceIsMovedAddedAndTakenAway: what is in a price is a line in
// it, and nothing done to it touches the price beside it.
func TestALineOfAPriceIsMovedAddedAndTakenAway(t *testing.T) {
	srv, token := draftWith(t, pricesAndTable)
	const second = "sections.0.pricing.items.1.features"
	lines := func(want, undo string, a changed, code int) {
		t.Helper()
		if code != http.StatusOK || a.Error != "" {
			t.Fatalf("answered %d %+v", code, a)
		}
		if got := inJSON(t, valueAt(t, srv, "index", second)); got != want {
			t.Errorf("the lines are %s, want %s", got, want)
		}
		if a.Undo != undo || a.At != 0 {
			t.Errorf("Undo says %q and the part shown is %d", a.Undo, a.At)
		}
		if got := inJSON(t, valueAt(t, srv, "index", "sections.0.pricing.items.0.features")); got != `["a","b","c"]` {
			t.Errorf("the other price has %s", got)
		}
	}
	code, a := touch(t, srv, token, does("up", second+".1", "of", "line"))
	lines(`["e","d"]`, "move a line up", a, code)
	code, a = touch(t, srv, token, does("copy", second+".0", "of", "line"))
	lines(`["e","e","d"]`, "copy a line", a, code)
	code, a = touch(t, srv, token, does("remove", second+".0", "of", "line"))
	lines(`["e","d"]`, "take away a line", a, code)
	code, a = touch(t, srv, token, does("line", second))
	lines(`["e","d","Another thing"]`, "add a line", a, code)
	code, a = touch(t, srv, token, say(second+".2", ""))
	lines(`["e","d"]`, "take out “Another thing”", a, code)
	if !a.Gone || !a.Redraw || !strings.Contains(a.Say, "line is taken away") {
		t.Errorf("a line that went with its last word was answered with %+v", a)
	}
	for _, bad := range []url.Values{does("up", second+".0", "of", "line"), does("down", second+".1", "of", "line"),
		does("remove", second+".7", "of", "line"), does("line", "sections.0.pricing.items.1.name"), does("line", "hero.title")} {
		if _, a := touch(t, srv, token, bad); a.Error == "" {
			t.Errorf("%v was done", bad)
		}
	}
}

// TestALineEmptiedInTheListGoes: several at once, from anywhere, and the others
// keep the words typed for them.
func TestALineEmptiedInTheListGoes(t *testing.T) {
	srv, token := draftWith(t, pricesAndTable)
	const first = "sections.0.pricing.items.0.features."
	code, a := touch(t, srv, token, url.Values{"do": {"fields"}, "v." + first + "0": {""}, "v." + first + "1": {"B"}, "v." + first + "2": {""}})
	if code != http.StatusOK || a.Error != "" || a.At != -1 && a.At != 0 {
		t.Fatalf("answered %d %+v", code, a)
	}
	if got := inJSON(t, valueAt(t, srv, "index", "sections.0.pricing.items.0.features")); got != `["B"]` {
		t.Errorf("the lines are %s", got)
	}
}

func TestAColumnOfATableIsWhole(t *testing.T) {
	srv, token := draftWith(t, pricesAndTable)
	for _, c := range []struct{ do, path, heads, row, undo string }{
		{"up", "sections.1.table.rows.1.cells.2", `["Day","To","From"]`, `["Mon","5","9"]`, "move a column"},
		{"copy", "sections.1.table.columns.0", `["Day","Day","To","From"]`, `["Mon","Mon","5","9"]`, "copy a column"},
		{"remove", "sections.1.table.rows.0.cells.1", `["Day","To","From"]`, `["Mon","5","9"]`, "take away a column"},
	} {
		code, a := touch(t, srv, token, does(c.do, c.path, "of", "column"))
		if code != http.StatusOK || a.Error != "" || a.Undo != c.undo {
			t.Fatalf("%s answered %d %+v", c.do, code, a)
		}
		if heads, row := inJSON(t, valueAt(t, srv, "index", "sections.1.table.columns")), inJSON(t, valueAt(t, srv, "index", "sections.1.table.rows.0.cells")); heads != c.heads || row != c.row {
			t.Errorf("%s: %s over %s", c.do, heads, row)
		}
	}
}

// TestEveryPressOnEveryPartIsAnswered: whatever is pressed on whatever kind of
// part, it is done or refused in words.
func TestEveryPressOnEveryPartIsAnswered(t *testing.T) {
	srv, token := changeSite(t)
	for _, k := range section.Names() {
		page, err := section.Insert(map[string]any{"title": "T"}, k, 0)
		if err != nil {
			continue
		}
		fields, _ := section.Fields(page, 0)
		pages := map[string]any{"index": page, "about": map[string]any{"title": "About"}}
		for _, f := range fields {
			path := "sections.0." + k + "." + f.Path
			for _, form := range []url.Values{does("up", path), does("down", path), does("copy", path), does("remove", path),
				does("up", path, "of", "line"), does("copy", path, "of", "line"), does("remove", path, "of", "line"), does("remove", path, "of", "column"),
				does("copy", path, "of", "column"), does("line", path), does("words", path, "value", ""), does("remove", path, "whole", "1")} {
				form.Set("page", "index")
				if _, err := site.SaveDraft(srv.Store, pages, "again", "somebody"); err != nil && !strings.Contains(err.Error(), "nothing") {
					t.Fatalf("%s: %v", k, err)
				}
				code, a := touch(t, srv, token, form)
				if code >= 500 || a.Say == "" && a.Error == "" && a.Clash == "" {
					t.Errorf("%s of %s at %s answered %d %+v", form.Get("do"), form.Get("of"), path, code, a)
				}
			}
		}
	}
}

// TestALinkIsWrittenAsPeopleWriteOne in the box and in the list.
func TestALinkIsWrittenAsPeopleWriteOne(t *testing.T) {
	pages := map[string]any{"contact": 1, "index": 1, "about.us": 1, "our-prices": 1, "2026-2027": 1, "123456": 1}
	for value, want := range map[string]string{
		"": "", " /contact ": "/contact", "contact": "/contact", "index": "/", "about.us": "/about.us", "#prices": "#prices",
		"example.com": "https://example.com", "www.example.co.uk/a?b=c": "https://www.example.co.uk/a?b=c", "https://example.com/": "https://example.com/",
		"hello@example.com": "mailto:hello@example.com", "mailto: hello@example.com": "mailto:hello@example.com",
		"+44 (0)20 7946 0123": "tel:+4402079460123", "020-7946 0123": "tel:02079460123", "tel:٠٢٠ ٧٩٤٦ ٠١٢٣": "tel:02079460123", "०१-४२३४५६७": "tel:014234567",
		"tel:112": "tel:112", "tel:*123#": "tel:*123#", "Contact": "/contact", "2026-2027": "/2026-2027", "123456": "/123456", "/2024-12-31": "/2024-12-31", "#2024-2025": "#2024-2025", "030/123456": "tel:030123456",
		"mailto:hello\u200b@exam\tple.com": "mailto:hello@example.com", "tel:02241 / 123456": "tel:02241123456", "CONTACT": "/contact", "Our prices": "/our-prices", "https://hello@example.com": "mailto:hello@example.com",
		"मेरो.नेपाल": "https://मेरो.नेपाल", "http://localhost:8080/a": "http://localhost:8080/a",
	} {
		if got, err := linkOf(value, pages); err != nil || got != want {
			t.Errorf("%q is kept as %q (%v), want %q", value, got, err, want)
		}
	}
	for value, why := range map[string]error{
		"tel:": errNoPhone, "tel:ring us": errNoPhone, "tel:call 020 7946 0123": errNoPhone, "tel:+": errNoPhone,
		"tel:020 7946 0123 07700 900123": errTwoPhones, "tel:+44 20 7946 +44 77": errTwoPhones,
		"mailto:": errNoMail, "mailto:hello": errNoMail, "me@example": errNoMail, "mailto:a@b.com, c@d.com": errNoMail,
		"javascript:alert(1)": errNoSuchLink, "contact.html": errNoSuchLink, "their prices": errNoSuchLink, "prices": errNoWebsite,
		"facebook": errNoWebsite, "555 0123 / 555 0124": errTwoPhones, "tel:555 0123/555 0124": errTwoPhones, "https://facebook": errNoWebsite, "https://contact": errNoWebsite, "https://me@example.com/a": errNoWebsite,
	} {
		if got, err := linkOf(value, pages); err != why {
			t.Errorf("%q is kept as %q (%v), want %v", value, got, err, why)
		}
	}
	srv, token := changeSite(t)
	const at = "sections.2.cta.cta_href"
	if code, a := touch(t, srv, token, say(at, "tel:٠٢٠ ٧٩٤٦ ٠١٢٣")); code != http.StatusOK || a.Now != "tel:02079460123" || a.Undo != "change where a button goes" {
		t.Errorf("answered %d %+v", code, a)
	}
	if _, a := touch(t, srv, token, url.Values{"do": {"fields"}, "v." + at: {"tel:ring us"}}); !strings.Contains(a.Error, "not a telephone number") {
		t.Errorf("the list answered %+v", a)
	}
}

// TestASampleLeadsNowhereThereIsNot: its button goes to a page there is or
// nowhere yet, and never to an error.
func TestASampleLeadsNowhereThereIsNot(t *testing.T) {
	srv, token := changeSite(t)
	if code, a := touch(t, srv, token, url.Values{"do": {"add"}, "kind": {"pricing"}}); code != http.StatusOK || a.Error != "" || a.Undo != "add “Prices”" {
		t.Fatalf("answered %d %+v", code, a)
	}
	for _, i := range []string{"0", "1"} {
		if got := valueAt(t, srv, "index", "sections.0.pricing.items."+i+".cta_href"); got != nil && got != "" {
			t.Errorf("a sample's button leads to %v, and there is no such page", got)
		}
	}
	pages := draftPages(t, srv)
	pages["contact"] = map[string]any{"title": "Contact", "body": "Write to us."}
	if _, err := site.SaveDraft(srv.Store, pages, "a way to reach us", "somebody"); err != nil {
		t.Fatal(err)
	}
	touch(t, srv, token, url.Values{"do": {"add"}, "kind": {"pricing"}})
	if got := valueAt(t, srv, "index", "sections.0.pricing.items.0.cta_href"); got != "/contact" {
		t.Errorf("with a page to reach them the button leads to %v", got)
	}
}

const wanted = `[{"prose":{"paragraphs":["Run by [[the owner's name]].","Ask [[the owner's name]] or ring [[your telephone number]]."]}},
	{"cta":{"title":"Ring us","cta_label":"Ring","cta_href":"tel:[[your telephone number]]"}},{"block":{"page":"foot"}}]`

// TestWhatOnlyTheOwnerKnowsIsAskedOnce: one answer goes everywhere it is
// wanted, inside a sentence and in a part shown from elsewhere, or is left out.
func TestWhatOnlyTheOwnerKnowsIsAskedOnce(t *testing.T) {
	srv, token := draftWith(t, wanted)
	pages := draftPages(t, srv)
	delete(pages["index"].(map[string]any), "hero")
	pages["foot"] = map[string]any{"title": "Foot", "block": true, "sections": []any{map[string]any{"prose": map[string]any{"paragraphs": []any{"© [[the owner's name]]"}}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "with a foot", "somebody"); err != nil {
		t.Fatal(err)
	}
	fill := func(asks, value string) changed {
		t.Helper()
		code, a := touch(t, srv, token, url.Values{"do": {"fill"}, "asks": {asks}, "value": {value}})
		if code >= 500 {
			t.Fatalf("answered %d %+v", code, a)
		}
		return a
	}
	a := fill("the owner's name", "Ada & Co")
	if a.Error != "" || a.Undo != "fill in “the owner's name”" || a.At != 0 || !strings.Contains(a.Say, "3 places") || !strings.Contains(a.Say, "One more to go") {
		t.Fatalf("answered %+v", a)
	}
	if got := valueAt(t, srv, "index", "sections.0.prose.paragraphs.0"); got != "Run by Ada & Co." {
		t.Errorf("the sentence says %q", got)
	}
	if got := valueAt(t, srv, "foot", "sections.0.prose.paragraphs.0"); got != "© Ada & Co" {
		t.Errorf("the shared part says %q", got)
	}
	if a = fill("the owner's name", "Again"); a.Error == "" {
		t.Errorf("what was filled in was filled in again: %+v", a)
	}
	if a = fill("your telephone number", "ring the shop"); !strings.Contains(a.Error, "not a telephone number") || valueAt(t, srv, "index", "sections.1.cta.cta_href") != "tel:[[your telephone number]]" {
		t.Errorf("answered %+v and the link is %v", a, valueAt(t, srv, "index", "sections.1.cta.cta_href"))
	}
	if a = fill("your telephone number", "020 7946 0123"); a.Error != "" || !strings.Contains(a.Say, "Nothing on this page is left") {
		t.Errorf("answered %+v", a)
	}
	if got := valueAt(t, srv, "index", "sections.1.cta.cta_href"); got != "tel:02079460123" {
		t.Errorf("the button rings %v", got)
	}
	if got := valueAt(t, srv, "index", "sections.0.prose.paragraphs.1"); got != "Ask Ada & Co or ring 020 7946 0123." {
		t.Errorf("the sentence says %q", got)
	}
	if _, a = touch(t, srv, token, url.Values{"do": {"undo"}}); a.At < 0 || !strings.Contains(a.Say, "fill in “your telephone number”") {
		t.Errorf("undo answered %+v", a)
	}
	if a = fill("your telephone number", ""); a.Error != "" || strings.Contains(inJSON(t, draftPages(t, srv)["index"]), "[[") {
		t.Errorf("left out, answered %+v; the page is %s", a, inJSON(t, draftPages(t, srv)["index"]))
	}
	if got := valueAt(t, srv, "index", "sections.1.cta.cta_href"); got != nil && got != "" {
		t.Errorf("a button with no number rings %v", got)
	}
}

// TestUndoIsNotOfferedForTheBeginningOfAPage, which it would refuse.
func TestUndoIsNotOfferedForTheBeginningOfAPage(t *testing.T) {
	srv, token := changeSite(t)
	pages := draftPages(t, srv)
	pages["prices"] = map[string]any{"title": "Prices", "body": "What it costs."}
	if _, err := site.SaveDraft(srv.Store, pages, "a page of prices", "editor"); err != nil {
		t.Fatal(err)
	}
	_, a := touch(t, srv, token, url.Values{"page": {"prices"}, "do": {"words"}, "path": {"title"}, "value": {"Our prices"}})
	if a.Undo != "change “Our prices”" {
		t.Fatalf("a change to it can be taken back as %q", a.Undo)
	}
	if _, a = touch(t, srv, token, url.Values{"page": {"prices"}, "do": {"undo"}}); a.Error != "" || a.Undo != "" {
		t.Errorf("after that Undo offers %q (%s)", a.Undo, a.Error)
	}
}

// TestUndoNamesWhatGoesAndShowsWhere: somebody who presses it knows what goes,
// and sees the place.
func TestUndoNamesWhatGoesAndShowsWhere(t *testing.T) {
	srv, token := changeSite(t)
	_, _ = touch(t, srv, token, say("sections.0.features.items.0.title", "Oak doors, made to measure in Vale"))
	_, a := touch(t, srv, token, url.Values{"do": {"down"}, "path": {"sections.0"}, "whole": {"1"}})
	if a.Undo != "move “Cards” down" {
		t.Errorf("a moved part is called %q", a.Undo)
	}
	_, a = touch(t, srv, token, url.Values{"do": {"undo"}})
	if a.Say != "Taken back: move “Cards” down." || a.At != 0 && a.At != 1 || a.Undo != "change “Oak doors, made to measure i…”" || a.Redo != "move “Cards” down" {
		t.Errorf("undo answered %+v", a)
	}
	if _, a = touch(t, srv, token, url.Values{"do": {"undo"}}); a.At != 0 || a.Undo != "arrange it" {
		t.Errorf("the second undo answered %+v", a)
	}
}

func TestThePlaceOfAChange(t *testing.T) {
	page := func(s string) map[string]any {
		var parts []any
		for _, r := range s {
			parts = append(parts, map[string]any{"quote": map[string]any{"text": string(r)}})
		}
		return map[string]any{"index": map[string]any{"sections": parts}}
	}
	for _, c := range []struct {
		was, now string
		at       int
	}{{"abc", "abc", -1}, {"abc", "aXc", 1}, {"abc", "abXc", 2}, {"abc", "ac", 0}, {"abc", "bc", 0}, {"abc", "ab", 1}, {"abc", "bac", 1}, {"abcd", "bcda", 3}, {"", "a", 0}, {"a", "", -1}} {
		if got := firstChanged("index", page(c.was), page(c.now)); got != c.at {
			t.Errorf("%q to %q is shown at %d, want %d", c.was, c.now, got, c.at)
		}
	}
}

func TestSmallPicturesAreChosenByWhatTheyShow(t *testing.T) {
	srv, token := changeSite(t)
	r := httptest.NewRequest(http.MethodGet, "/change?icons=1", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	var a struct{ Icons []drawing }
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || len(a.Icons) < 90 {
		t.Fatalf("answered %d with %d (%v)", w.Code, len(a.Icons), err)
	}
	for i, d := range a.Icons {
		if d.Line == "" || d.Words == "" || d.Also == "" || i > 0 && d.Words < a.Icons[i-1].Words {
			t.Errorf("%+v cannot be drawn or found", d)
		}
	}
	const at = "sections.0.features.items.0.icon"
	if _, a := touch(t, srv, token, say(at, "home")); a.Error != "" || valueAt(t, srv, "index", at) != "home" || a.Undo != "change a small picture" {
		t.Errorf("choosing one answered %+v", a)
	}
	if _, a := touch(t, srv, token, say(at, "a house")); a.Error == "" {
		t.Error("a small picture there is not was chosen")
	}
}

// TestAScreenAPartComesFromIsNamed: what is shown on a page and kept on another
// screen says which one, as the menu calls it.
func TestAScreenAPartComesFromIsNamed(t *testing.T) {
	for _, kind := range section.Names() {
		if from := section.PlainOf(kind).From; from != "" && screenAt(from) == "" {
			t.Errorf("%s comes from %s, which has no name in the menu", kind, from)
		}
	}
	if got := backWords("“Book a time” added to index", "index"); got != "“Book a time” added" {
		t.Errorf("Undo says %q", got)
	}
	if got := backWords("“Book a time” added to index", "about"); got != "“Book a time” added to index" {
		t.Errorf("another page's change is called %q", got)
	}
}
