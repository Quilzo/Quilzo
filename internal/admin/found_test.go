// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/found"
)

// foundOver is the screen's hooks over details held in memory.
func foundOver(d **business.Details, told *bool) *FoundHooks {
	return &FoundHooks{
		Look: func() (FoundNow, error) {
			s := found.Site{Base: "https://harts.example", Index: "index", Business: *d, Told: *told, Pages: map[string]any{"index": map[string]any{"title": "Hart's"}}}
			now := FoundNow{Points: found.Look(s), Site: "Hart's Bakery"}
			if *d != nil {
				now.Set, now.Texts = true, (*d).Texts()
			}
			return now, nil
		},
		Save: func(pieces map[string]string, _ Actor) error {
			next, err := business.Details{}.With(pieces)
			if err == nil {
				*d = &next
			}
			return err
		},
		Off:  func(Actor) error { *d = nil; return nil },
		Tell: func(Actor) error { *told = true; return nil },
	}
}

// Get found says what to do first, keeps the details from its form, gives
// back what was typed when it cannot be kept, and forgets them.
func TestGetFoundScreen(t *testing.T) {
	srv, token := setup(t)
	var kept *business.Details
	told := false
	srv.Found = foundOver(&kept, &told)

	page := get(t, srv, "/found", token).Body.String()
	whole(t, page)
	for _, w := range []string{"Say who and where you are", "Tell search engines when a page changes", "Already right: ", `placeholder="Hart&#39;s Bakery"`, `value="tell"`, `<option value="other" selected>`} {
		if !strings.Contains(page, w) {
			t.Errorf("%q is not on the screen", w)
		}
	}
	if strings.Contains(page, "Forget my details") {
		t.Error("there is something to forget before anything was said")
	}

	form := url.Values{"do": {"save"}, "kind": {"bakery"}, "reach": {"visit"}, "street": {"4 Mill Lane"}, "town": {"Leeds"}, "country": {"GB"},
		"phone": {"+44 113 496 0000"}, "day-tue": {"7:00-15:30"}, "day-sat": {"8:00-12:00, 13:00-14:00"}, "special": {"2026-12-25 to 2026-12-27: closed\r\n"},
		"links": {"https://www.instagram.com/harts\r\nhttps://harts.blog.example/"}}
	code, loc := postFormLoc(t, srv, token, "/found/do", form)
	if code != http.StatusSeeOther || strings.Contains(loc, "e=") || kept == nil || kept.Hours == nil || kept.Hours[1] != "07:00-15:30" ||
		kept.Hours[5] != "08:00-12:00, 13:00-14:00" || kept.Hours[0] != "" || len(kept.Links) != 2 || len(kept.Special) != 1 {
		t.Fatalf("%d %s %+v", code, loc, kept)
	}
	page = get(t, srv, "/found", token).Body.String()
	for _, w := range []string{`value="07:00-15:30"`, `value="bakery" selected`, `value="visit" required checked`, `<option value="GB" selected>`, "2026-12-25 to 2026-12-27: closed", "Forget my details", "Get on the map"} {
		if !strings.Contains(page, w) {
			t.Errorf("%q is not on the screen once it is kept", w)
		}
	}
	if strings.Contains(page, "Say who and where you are") {
		t.Error("the details are complete and still asked for")
	}

	// Something wrong keeps nothing and loses nothing.
	form.Set("day-wed", "nine to five")
	form.Set("street", "5 Mill Lane")
	w := postForm(t, srv, "/found/do", token, form.Encode())
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `value="nine to five"`) || !strings.Contains(body, `value="5 Mill Lane"`) ||
		!strings.Contains(body, "Wednesday") || !strings.Contains(body, `role="alert"`) || kept.Street != "4 Mill Lane" {
		t.Errorf("%d: what was typed is lost, or was kept: %+v", w.Code, kept)
	}

	if _, loc := postFormLoc(t, srv, token, "/found/do", url.Values{"do": {"tell"}}); !told || strings.Contains(loc, "e=") {
		t.Errorf("search engines are not told: %s", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/found/do", url.Values{"do": {"off"}}); kept != nil || strings.Contains(loc, "e=") {
		t.Errorf("they are not forgotten: %s", loc)
	}
	srv.Found.Look = func() (FoundNow, error) {
		return FoundNow{Products: ProductsNow{List: "https://harts.example/products.xml", Listed: 3, Unlisted: []found.Product{{ID: "loaf", Name: "Rye loaf", Lacks: []string{"a picture"}}}}}, nil
	}
	page = get(t, srv, "/found", token).Body.String()
	whole(t, page)
	for _, w := range []string{"https://harts.example/products.xml", "Rye loaf", "a picture"} {
		if !strings.Contains(page, w) {
			t.Errorf("%q is not said of the products", w)
		}
	}
	if strings.Contains(page, "their own assistant") {
		t.Error("an address is offered to assistants before the site has one")
	}
	word := ""
	srv.Found.Prove = func(w string, _ Actor) error { word = w; return nil }
	srv.Found.Look = func() (FoundNow, error) {
		return FoundNow{Asked: AskedNow{At: "https://harts.example/mcp", Hours: true, Free: true, Proof: word}}, nil
	}
	if _, loc := postFormLoc(t, srv, token, "/found/do", url.Values{"do": {"prove"}, "word": {" abc-123 "}}); word != "abc-123" || strings.Contains(loc, "e=") {
		t.Errorf("the word: %q %s", word, loc)
	}
	page = get(t, srv, "/found", token).Body.String()
	whole(t, page)
	for _, w := range []string{"https://harts.example/mcp", "when you are open, when you have a free time, as it is", `value="abc-123"`} {
		if !strings.Contains(page, w) {
			t.Errorf("%q is not said of a visitor's assistant", w)
		}
	}
	srv.Found.Look = func() (FoundNow, error) { return FoundNow{Broken: "bad letter"}, errors.New("no store") }
	if page := strings.ToLower(get(t, srv, "/found", token).Body.String()); !strings.Contains(page, "bad letter") || !strings.Contains(page, "no store") {
		t.Error("what is wrong is not said")
	}
}

// A suggestion comes with the address and is there to read and change:
// opening it asks nothing.
func TestAnotherScreensSuggestionIsOnlyTyped(t *testing.T) {
	srv, admin := fullyWired(t)
	b := bench(t, srv, "unused")
	at := "/assist?asked=" + url.QueryEscape(`Add a <b>price</b>`)
	is := func(when string) {
		t.Helper()
		if page := get(t, srv, at, admin).Body.String(); !strings.Contains(page, "Add a &lt;b&gt;price&lt;/b&gt;</textarea>") {
			t.Errorf("%s, what another screen suggests is not there to send", when)
		}
	}
	is("with a model")
	// Quilzo's first screen takes 2,000 letters of a wish, in any script, and
	// says that what was said is there.
	long := strings.Repeat("ज", 1999) + "ञ"
	if page := get(t, srv, "/assist?asked="+url.QueryEscape(long), admin).Body.String(); !strings.Contains(page, long+"</textarea>") {
		t.Error("a long wish loses its end")
	}
	aConnector(srv)
	b.Assist.Model = func(string) (assist.Model, error) { return nil, nil }
	is("with nobody to answer yet")
	if talks, err := srv.Assist.Talks.List("editor"); err != nil || len(talks) != 0 {
		t.Errorf("opening the address asked it: %v %v", talks, err)
	}
}
