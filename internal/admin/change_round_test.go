// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// Every kind of part there is goes all the way round: put on the page, its
// words changed, copied, moved, taken away; then each of it taken back until
// the page is as it was, and put back until it is as it became. After every
// step the page can be looked at.
func TestEveryKindOfPartGoesRoundAndBack(t *testing.T) {
	srv, token := changeSite(t)
	seen := 0
	for _, kind := range section.Names() {
		start := map[string]any{"index": map[string]any{"title": "Vale Joinery", "hero": map[string]any{"lead": "Doors"}, "sections": []any{
			map[string]any{"cta": map[string]any{"title": "Talk to us", "cta_label": "Write", "cta_href": "/about"}}}},
			"about": map[string]any{"title": "About", "body": "Who we are."}}
		if _, err := site.SaveDraft(srv.Store, start, "begin", "somebody else"); err != nil && !strings.Contains(err.Error(), "nothing") {
			t.Fatal(kind, err)
		}
		states := []string{inJSON(t, draftPages(t, srv)["index"])}
		looks := func(when string) {
			t.Helper()
			if w := get(t, srv, "/preview/index", token); w.Code != http.StatusOK {
				t.Errorf("%s: %s the page answers %d", kind, when, w.Code)
			}
		}
		do := func(form url.Values) bool {
			t.Helper()
			code, a := touch(t, srv, token, form)
			if code != http.StatusOK || a.Error != "" {
				t.Errorf("%s: %s answers %d %q", kind, form.Get("do"), code, a.Error)
				return false
			}
			states = append(states, inJSON(t, draftPages(t, srv)["index"]))
			looks("after " + form.Get("do"))
			return true
		}
		if code, a := touch(t, srv, token, url.Values{"do": {"add"}, "kind": {kind}}); code != http.StatusOK || a.Error != "" {
			// One that needs something set up first says what, and changes nothing.
			if a.Error == "" || inJSON(t, draftPages(t, srv)["index"]) != states[0] {
				t.Errorf("%s: cannot be added, and says %d %+v", kind, code, a)
			}
			continue
		}
		seen++
		states = append(states, inJSON(t, draftPages(t, srv)["index"]))
		looks("after add")
		part := "sections.0." + kind
		fields, _ := section.Fields(draftPages(t, srv)["index"], 0)
		if i := slices.IndexFunc(fields, func(f section.Editable) bool {
			return !section.IsLook(f.Path) && kindOf(section.Editable{Path: part + "." + f.Path}) == "" && !strings.HasSuffix(f.Path, "href")
		}); i >= 0 {
			do(say(part+"."+fields[i].Path, "Momo “tea” & <more> मोमो"))
		}
		at := part
		if len(fields) > 0 {
			at += "." + fields[0].Path
		}
		do(does("copy", at, "whole", "1"))
		do(does("down", at, "whole", "1"))
		do(does("remove", at, "whole", "1"))

		for i := len(states) - 2; i >= 0; i-- {
			if code, a := touch(t, srv, token, url.Values{"do": {"undo"}}); code != http.StatusOK || a.Error != "" {
				t.Errorf("%s: taking back step %d answers %d %q", kind, i+1, code, a.Error)
				break
			}
			if got := inJSON(t, draftPages(t, srv)["index"]); got != states[i] {
				t.Errorf("%s: step %d taken back leaves\n%s\nand it was\n%s", kind, i+1, got, states[i])
			}
			looks("after undo")
		}
		for i := 1; i < len(states); i++ {
			if code, a := touch(t, srv, token, url.Values{"do": {"redo"}}); code != http.StatusOK || a.Error != "" {
				t.Errorf("%s: putting back step %d answers %d %q", kind, i, code, a.Error)
				break
			}
			if got := inJSON(t, draftPages(t, srv)["index"]); got != states[i] {
				t.Errorf("%s: step %d put back leaves\n%s\nand it was\n%s", kind, i, got, states[i])
			}
		}
	}
	if seen < 20 {
		t.Errorf("only %d of %d kinds could be put on a page", seen, len(section.Names()))
	}
}

// One person with two windows open on one page: they are the same person, and
// no words of theirs go without being told.
func TestTwoWindowsOnOnePage(t *testing.T) {
	srv, token := changeSite(t)
	at := func(path string) any { return valueAt(t, srv, "index", path) }
	base := srv.Store.GetRef(site.RefDraft)
	from := func(v url.Values) url.Values { v.Set("base", base); return v }
	// The first window takes the saying away while the second writes in it.
	if code, a := touch(t, srv, token, from(does("remove", "sections.1.quote.text", "whole", "1"))); code != http.StatusOK {
		t.Fatalf("%d %+v", code, a)
	}
	code, a := touch(t, srv, token, from(say("sections.1.quote.text", "It closes softly, every time.")))
	if code == http.StatusOK || a.Error == "" {
		t.Errorf("words in a part that is gone are answered %d %+v", code, a)
	}
	if got := inJSON(t, draftPages(t, srv)); strings.Contains(got, "every time") {
		t.Error("words were written into another part")
	}
	// Moved in one, written in the other: the words follow the part.
	base = srv.Store.GetRef(site.RefDraft)
	if code, a := touch(t, srv, token, from(does("down", "sections.0.features.title", "whole", "1"))); code != http.StatusOK {
		t.Fatalf("%d %+v", code, a)
	}
	if code, a := touch(t, srv, token, from(say("sections.0.features.title", "What we make"))); code != http.StatusOK {
		t.Fatalf("%d %+v", code, a)
	}
	if at("sections.1.features.title") != "What we make" {
		t.Errorf("the words did not follow the part: %s", inJSON(t, draftPages(t, srv)["index"]))
	}
	// The whole list sent from the second window, over a change of the first.
	base = srv.Store.GetRef(site.RefDraft)
	if code, a := touch(t, srv, token, from(say("sections.0.cta.title", "From the first window"))); code != http.StatusOK {
		t.Fatalf("%d %+v", code, a)
	}
	code, a = touch(t, srv, token, from(url.Values{"do": {"fields"}, "v.sections.0.cta.title": {"From the second window"}, "v.hero.lead": {"Doors"}}))
	if at("sections.0.cta.title") != "From the first window" {
		t.Errorf("the first window's words went without a word: %d %+v", code, a)
	}
	if code == http.StatusOK && a.Error == "" && a.Clash == "" {
		t.Errorf("nobody is told: %d %+v", code, a)
	}
}
