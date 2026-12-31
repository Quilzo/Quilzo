// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// changeList is the list as it is drawn, and its form as a browser sends it.
func changeList(t *testing.T, srv *Server, token, address string) (string, url.Values) {
	t.Helper()
	w := get(t, srv, address, token)
	if w.Code != http.StatusOK {
		t.Fatalf("%s answered %d", address, w.Code)
	}
	return w.Body.String(), pageForm(t, w.Body.String())
}

// TestUndoTakesBackThePressAndNotTheWordsBeforeIt: words typed in the list and
// a button pressed beside them are two steps, each taken back by itself.
func TestUndoTakesBackThePressAndNotTheWordsBeforeIt(t *testing.T) {
	srv, token := changeSite(t)
	_, form := changeList(t, srv, token, "/change?page=index&view=list")
	form = with(form, "v.sections.1.quote.text", "It closes without a sound.", "do", "copy@sections.1")
	if code, loc := postFormLoc(t, srv, token, "/change", form); code != http.StatusSeeOther || strings.Contains(loc, "&e=") {
		t.Fatalf("answered %d, to %s", code, loc)
	}
	if got := valueAt(t, srv, "index", "sections.2.quote.text"); got != "It closes without a sound." {
		t.Fatalf("the second one says %v", got)
	}
	for _, c := range []struct{ said, words, second any }{
		{"Taken back: copy “Something a customer said”.", "It closes without a sound.", nil},
		{"Taken back: change “It closes without a sound.”.", "It closes softly.", nil},
	} {
		_, a := touch(t, srv, token, url.Values{"do": {"undo"}})
		if a.Say != c.said || valueAt(t, srv, "index", "sections.1.quote.text") != c.words {
			t.Errorf("Undo says %q, and the words are %v", a.Say, valueAt(t, srv, "index", "sections.1.quote.text"))
		}
	}
	// Sent twice, both are done once.
	_, form = changeList(t, srv, token, "/change?page=index&view=list")
	form = with(form, "v.sections.1.quote.text", "Twice.", "do", "copy@sections.1")
	for range 2 {
		if code, _ := postFormLoc(t, srv, token, "/change", form); code != http.StatusSeeOther {
			t.Fatalf("answered %d", code)
		}
	}
	if n := len(draftPages(t, srv)["index"].(map[string]any)["sections"].([]any)); n != 4 {
		t.Errorf("one press sent twice left %d parts", n)
	}
}

// TestARefusedListAsksBeforeItIsLeft: it comes with the scripts that ask, and
// the box that is wrong says so, beside itself and to who cannot see it.
func TestARefusedListAsksBeforeItIsLeft(t *testing.T) {
	srv, token := changeSite(t)
	page, form := changeList(t, srv, token, "/change?page=index&view=list")
	w := postForm(t, srv, "/change", token, with(form, "v.sections.2.cta.title", "Ring us", "v.sections.2.cta.cta_href", "ring the office", "do", "fields@").Encode())
	body := w.Body.String()
	if w.Code != http.StatusConflict {
		t.Fatalf("answered %d", w.Code)
	}
	ordinary := get(t, srv, "/change?page=index", token).Header().Get("Content-Security-Policy")
	shape := func(policy string) string {
		return regexp.MustCompile(`'nonce-[^']*'`).ReplaceAllString(policy, "nonce")
	}
	if got := w.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src") || shape(got) != shape(ordinary) {
		t.Errorf("the refused list has the policy %q, and the list %q", got, ordinary)
	}
	const id = "c-sections-2-cta-cta_href"
	box := regexp.MustCompile(`<input id="` + id + `"[^>]*>`)
	if b := box.FindString(body); !strings.Contains(b, ` autofocus aria-invalid="true"`) || !strings.Contains(b, `aria-describedby="`+id+`-w"`) || !strings.Contains(b, `value="ring the office"`) {
		t.Errorf("the box is %s", b)
	}
	if strings.Count(body, `aria-invalid="true"`) != 1 || !strings.Contains(body, `id="`+id+`-w">Nothing is found there.`) || !strings.Contains(body, `<a href="#`+id+`">Go to that box</a>`) {
		t.Error("the box that is wrong is not named")
	}
	if !strings.Contains(body, `value="Ring us"`) || strings.Contains(page, "aria-invalid") {
		t.Error("the other box lost its words, or a list that is right says something is wrong")
	}
}

// TestWhatIsMovedStaysChosen: the same button pressed twice moves one card two
// places, and each is called by what it says.
func TestWhatIsMovedStaysChosen(t *testing.T) {
	srv, token := draftWith(t, `[{"features":{"title":"What we do","items":[{"title":"Doors"},{"title":"Windows"},{"title":"Stairs"}]}},
		{"table":{"columns":["Day","From","To"],"rows":[{"cells":["Mon","9","5"]}]}}]`)
	for _, c := range []struct{ button, path, want string }{
		{"card-down@sections.0", "sections.0.features.items", "Windows,Stairs,Doors"},
		{"column-down@sections.1", "sections.1.table.columns", "From,To,Day"},
	} {
		address := "/change?page=index&view=list"
		for range 2 {
			_, form := changeList(t, srv, token, address)
			code, loc := postFormLoc(t, srv, token, "/change", with(form, "do", c.button))
			if code != http.StatusSeeOther {
				t.Fatalf("%s answered %d", c.button, code)
			}
			address, _, _ = strings.Cut(loc, "#")
			address += "&view=list"
		}
		var got []string
		for _, v := range valueAt(t, srv, "index", c.path).([]any) {
			if m, card := v.(map[string]any); card {
				v = m["title"]
			}
			got = append(got, v.(string))
		}
		if strings.Join(got, ",") != c.want {
			t.Errorf("%s twice leaves %v", c.button, got)
		}
		page, _ := changeList(t, srv, token, address)
		if !strings.Contains(page, `selected>Card 3: Doors</option>`) && !strings.Contains(page, `selected>Column 3: Day</option>`) {
			t.Error("what was moved is not the one that is chosen, or is not named")
		}
	}
	for _, on := range []string{"9.card.1", "0.card.99", "0.card.-1", "x", "0.card"} {
		changeList(t, srv, token, "/change?page=index&view=list&on="+on)
	}
}

func TestACardIsDraggedToItsPlace(t *testing.T) {
	srv, token := changeSite(t)
	_, a := touch(t, srv, token, does("to", "sections.0.features.items.0.title", "to", "1"))
	if a.Error != "" || a.Say != "The card is moved." || a.Undo != "move a card" || valueAt(t, srv, "index", "sections.0.features.items.1.title") != "Doors" {
		t.Errorf("answered %+v", a)
	}
	for _, to := range []string{"2", "-1", "x", ""} {
		if code, a := touch(t, srv, token, does("to", "sections.0.features.items.0.title", "to", to)); code != http.StatusConflict || a.Error == "" {
			t.Errorf("a card put at %q answered %d", to, code)
		}
	}
	if _, a := touch(t, srv, token, does("to", "sections.0", "to", "2")); a.Error != "" || a.At != 2 {
		t.Errorf("a part is not dragged any more: %+v", a)
	}
}

// TestWhatIsLeftOutIsLookedAt: a sentence that lost its end is shown, and so
// are the other pages the site still waits for.
func TestWhatIsLeftOutIsLookedAt(t *testing.T) {
	srv, token := changeSite(t)
	pages := draftPages(t, srv)
	pages["privacy"] = map[string]any{"title": "Privacy", "body": "Ask us to delete it. You can also complain to [[your authority]].",
		"sections": []any{map[string]any{"cta": map[string]any{"title": "Ask", "cta_label": "Call [[your authority]]", "cta_href": "tel:[[your authority]]"}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "arrange it", "editor"); err != nil {
		t.Fatal(err)
	}
	st := srv.changeStateOf(principal{}, "index", srv.Store.GetRef(site.RefDraft), pages)
	if len(st.Waits) != 0 {
		t.Errorf("somebody who may change nothing is told of %v", st.Waits)
	}
	_, a := touch(t, srv, token, url.Values{"page": {"privacy"}, "do": {"fill"}, "asks": {"your authority"}, "value": {""}})
	want := []looseEnd{{"body", "You can also complain to.", true}, {"sections.0.cta.cta_label", "Call", false}}
	if a.Error != "" || inJSON(t, a.Loose) != inJSON(t, want) {
		t.Errorf("answered %+v", a)
	}
	list, err := srv.blanksFor(principal{})
	if err != nil || len(list) != 0 {
		t.Errorf("somebody who may write nothing is asked %v (%v)", list, err)
	}
}

func TestAWordIsTakenForWhatItIs(t *testing.T) {
	srv, token := changeSite(t)
	const at = "sections.2.cta.cta_href"
	for wrote, said := range map[string]string{"About": "Saved. It goes to your page “about”.", "index": "Saved. It goes to your first page.",
		"hello@example.com": "Saved. It writes to hello@example.com.", "020 7946 0123": "Saved. It calls 02079460123.", "example.com": "Saved.", "/about": "Saved."} {
		if _, a := touch(t, srv, token, say(at, wrote)); a.Say != said {
			t.Errorf("%q answered %q %s", wrote, a.Say, a.Error)
		}
	}
	if _, a := touch(t, srv, token, say(at, "facebook")); a.Error != sentenceCase(errNoWebsite.Error())+"." {
		t.Errorf("facebook answered %+v", a)
	}
	// Undo and Put back keep their places, whether or not they have anything to do.
	page, _ := changeList(t, srv, token, "/change?page=about&view=list")
	if !regexp.MustCompile(`data-redo disabled>`).MatchString(page) || strings.Contains(page, "data-redo hidden") {
		t.Error("Put back is not where it will be")
	}
}
