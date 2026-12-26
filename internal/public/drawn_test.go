// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/marking"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/render"
)

// forget drops what st has drawn, as a second passing does. A test that
// changes a setting in place needs it; the program builds a new Site.
func forget(st *Site) {
	st.drawings.mu.Lock()
	defer st.drawings.mu.Unlock()
	st.drawings.by = nil
}

func layoutSaying(s string) render.Layouts {
	return render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
		`{% for m in menus.main %}<a href="{{ m.url }}">{{ m.label }}</a>{% end %}` + s + `</body></html>`)
}

// Somebody who has been here before sees a new layout, a new menu and a new
// banner, and is not sent a page that did not change.
//
// The tag was the content's hash, so a browser coming back after a new
// layout was published was told its old page was still good.
func TestAReturningVisitorSeesANewLayoutAndANewMenu(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}, "about": map[string]any{"title": "About"}})
	set := &menu.Set{}
	st.Menus = func() (*menu.Set, error) { return set, nil }
	st.Layouts = layoutSaying("first")

	has := ""
	returning := func(what string, want int) {
		t.Helper()
		forget(st)
		w := get(st, "/", map[string]string{"If-None-Match": has})
		if w.Code != want {
			t.Errorf("%s: a browser coming back is answered %d, not %d", what, w.Code, want)
		}
		if tag := w.Header().Get("ETag"); tag == "" {
			t.Errorf("%s: the answer has no tag", what)
		} else {
			has = tag
		}
	}
	returning("a first visit", http.StatusOK)
	returning("nothing changed", http.StatusNotModified)
	st.Layouts = layoutSaying("second")
	returning("a new layout", http.StatusOK)
	returning("the new layout again", http.StatusNotModified)
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "a", Label: "About", Kind: menu.Page, Target: "about"}}}); err != nil {
		t.Fatal(err)
	}
	returning("a new menu", http.StatusOK)
	returning("the new menu again", http.StatusNotModified)
	st.Marking = &marking.Policy{Levels: []string{"PUBLIC", "INTERNAL"}, Banner: "INTERNAL"}
	if !st.Marking.Enabled() {
		t.Fatal("the marking this test sets is not one")
	}
	returning("a new banner", http.StatusOK)
	returning("the banner again", http.StatusNotModified)
}

// When a form's page was drawn is in the page, and is not a change to it.
func TestAFormsStampIsNotAChange(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	st.Layouts = render.OneLayout(`<!doctype html><html lang="en"><head><title>x</title></head><body><i>{{ stamp }}</i></body></html>`)
	st.StampKey = []byte("one key")
	first := get(st, "/", nil)
	forget(st)
	st.StampKey = []byte("another, so another stamp")
	second := get(st, "/", nil)
	if first.Body.String() == second.Body.String() {
		t.Fatal("both pages carry the same stamp, so this tests nothing")
	}
	if a, b := first.Header().Get("ETag"), second.Header().Get("ETag"); a != b {
		t.Errorf("a page that says the same has two tags, %s and %s", a, b)
	}
}

// drawsOf counts the drawings of st's pages: each reads the menus once.
func drawsOf(st *Site) *atomic.Int64 {
	var n atomic.Int64
	st.Menus = func() (*menu.Set, error) {
		n.Add(1)
		time.Sleep(20 * time.Millisecond)
		return &menu.Set{}, nil
	}
	return &n
}

// Everybody who arrives together is given one drawing, and a publish is on
// the next answer.
func TestEverybodyAtOnceIsOneDrawing(t *testing.T) {
	st, s := livePages(t, map[string]any{"index": map[string]any{"title": "Before"}})
	st.Index, st.Layouts = "index", layoutSaying("x")
	draws := drawsOf(st)
	var wg sync.WaitGroup
	var wrong atomic.Int64
	began := time.Now()
	for range 60 {
		wg.Go(func() {
			if w := get(st, "/", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Before") {
				wrong.Add(1)
			}
		})
	}
	wg.Wait()
	if n := wrong.Load(); n > 0 {
		t.Errorf("%d of 60 were not given the page", n)
	}
	// One for each second it took, and one for the second it began in.
	if n, most := draws.Load(), int64(time.Since(began)/drawnFor)+1; n > most {
		t.Errorf("sixty visitors at once were %d drawings, not %d", n, most)
	}
	republish(t, s, map[string]any{"index": map[string]any{"title": "After"}})
	if got := get(st, "/", nil).Body.String(); !strings.Contains(got, "After") {
		t.Errorf("a publish is not on the next page served: %s", got)
	}
}

// Nothing drawn for one visitor is kept to give to another.
func TestWhatIsDrawnForOneVisitorIsNotKept(t *testing.T) {
	kept := func(st *Site) int {
		st.drawings.mu.Lock()
		defer st.drawings.mu.Unlock()
		return len(st.drawings.by)
	}
	variants, _ := experimentSite(t)
	visitAs(variants, "/pricing", "203.0.113.4")
	if n := kept(variants); n != 0 {
		t.Errorf("a variant is kept (%d)", n)
	}
	plain := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	get(plain, "/?q=mine", nil)
	get(plain, "/", map[string]string{CopyHeader: "static"})
	if n := kept(plain); n != 0 {
		t.Errorf("a page asked for with a query, or for a copy, is kept (%d)", n)
	}
	// Drawn again for somebody whose writing was not taken, with what they
	// wrote in it.
	back := httptest.NewRequest(http.MethodGet, "/", nil)
	plain.Handler().ServeHTTP(httptest.NewRecorder(), back.WithContext(context.WithValue(back.Context(), appTypedKey{}, &appTyped{})))
	if n := kept(plain); n != 0 {
		t.Errorf("a page holding what somebody typed is kept (%d)", n)
	}
	get(plain, "/", nil)
	if n := kept(plain); n != 1 {
		t.Errorf("a page everybody sees is kept %d times, not once", n)
	}
	private, _ := memberSite(t, "open")
	for _, p := range []string{"/", "/lounge", "/account/sign-in", "/nothing-here"} {
		w := get(private, p, nil)
		if cc := w.Header().Get("Cache-Control"); !strings.HasPrefix(cc, "public") {
			forgot := kept(private)
			forget(private)
			get(private, p, nil)
			if n := kept(private); n != 0 {
				t.Errorf("%s is answered %q and is kept (%d, %d)", p, cc, n, forgot)
			}
		}
		forget(private)
	}
}

// A drawing that failed is tried again, one that panics leaves nobody
// waiting, and a flood of addresses does not fill the memory.
func TestDrawingsThatFailAndTooMany(t *testing.T) {
	var d drawings
	tries := 0
	fails := func() (string, string, error) { tries++; return "", "", errors.New("no") }
	for range 2 {
		if _, _, err := d.get("a", fails); err == nil {
			t.Fatal("a drawing that failed was given out")
		}
	}
	if tries != 2 {
		t.Errorf("a failure was kept: tried %d times, not 2", tries)
	}

	started, waited := make(chan struct{}), make(chan error, 1)
	go func() {
		defer func() { _ = recover() }()
		_, _, _ = d.get("b", func() (string, string, error) {
			close(started)
			time.Sleep(30 * time.Millisecond)
			panic("a layout nobody expected")
		})
	}()
	<-started
	go func() {
		_, _, err := d.get("b", func() (string, string, error) { return "mine", "", nil })
		waited <- err
	}()
	select {
	case err := <-waited:
		if err == nil {
			t.Error("somebody was given the drawing of one that panicked")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("somebody is still waiting for a drawing that panicked")
	}

	// One is good for a second, and then the page is drawn again.
	draws := 0
	again := func() (string, string, error) { draws++; return "x", "", nil }
	_, _, _ = d.get("c", again)
	_, _, _ = d.get("c", again)
	d.by["c"].at = time.Now().Add(-drawnFor)
	_, _, _ = d.get("c", again)
	if draws != 2 {
		t.Errorf("drawn %d times for two moments a second apart", draws)
	}

	for i := range 4 * drawnMost {
		if html, _, err := d.get(fmt.Sprint("page ", i), func() (string, string, error) { return "x", "", nil }); err != nil || html != "x" {
			t.Fatal("an address past the most kept was not drawn", err)
		}
	}
	if n := len(d.by); n > drawnMost {
		t.Errorf("%d drawings are held, over the most, %d", n, drawnMost)
	}
}

// A record's own page, a product or a post, has a tag like any other: it had
// none, so it was sent whole at every visit. It is drawn once for everybody,
// follows the clock, and is not kept when something on it is one visitor's.
func TestARecordsPageIsNamedAndSharedToo(t *testing.T) {
	st, at := eventsSite(t)
	first := get(st, "/event/rye-night", nil)
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" {
		t.Fatalf("a record's page: %d, tag %q", first.Code, tag)
	}
	if n := len(st.drawings.by); n != 1 {
		t.Errorf("a record's page is kept %d times, not once", n)
	}
	forget(st)
	if w := get(st, "/event/rye-night", map[string]string{"If-None-Match": tag}); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("a record that did not change is answered %d with %d bytes", w.Code, w.Body.Len())
	}
	if w := get(st, "/event/class", map[string]string{"If-None-Match": tag}); w.Code != 200 || w.Header().Get("ETag") == tag {
		t.Errorf("another record is answered %d with the first one's tag", w.Code)
	}
	if w := get(st, "/event/nobody", nil); w.Code != 404 {
		t.Errorf("a record there is not: %d", w.Code)
	}
	at("2026-11-15T10:00")
	if w := get(st, "/event/rye-night", nil); w.Code != 404 {
		t.Errorf("an event that is over is answered %d, from what was drawn before", w.Code)
	}

	forget(st)
	st.Scripts = true
	st.ScriptApproved = func(string, string) bool { return true }
	republish(t, st.Store, map[string]any{
		"index": map[string]any{"title": "Crumb"},
		"event": map[string]any{"detail": "upcoming_events", "detail_key": "slug"},
		"ads":   scriptPages()["ads"],
	})
	if len(st.asksOn("event", map[string]any{"detail": "upcoming_events"}, st.runnableScripts())) == 0 {
		t.Fatal("no script here asks for consent, so this tests nothing")
	}
	w := get(st, "/event/class", nil)
	if cc := w.Header().Get("Cache-Control"); w.Code != 200 || !strings.HasPrefix(cc, "private") {
		t.Errorf("a record's page with a question for the visitor is answered %d %q", w.Code, cc)
	}
	if n := len(st.drawings.by); n != 0 {
		t.Errorf("it is kept for other visitors (%d)", n)
	}
}
