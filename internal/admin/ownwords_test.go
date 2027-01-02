// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/quilzo/quilzo/internal/section"
)

// addPart puts a part of a kind on a page, above everything else on it.
func (b *deskBrowser) addPart(kind, page string) changed {
	b.t.Helper()
	return b.did(url.Values{"do": {"add"}, "kind": {kind}, "page": {page}})
}

// saidIn are the words of the first part of a page that a reader reads. How
// long a bar is drawn is no word, and "Choose one" is over whatever is chosen.
func saidIn(t *testing.T, srv *Server, page string) []string {
	t.Helper()
	body, kind := draftPages(t, srv)[page], ""
	kind, _ = section.KindAt(body, 0)
	fields, err := section.Fields(body, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range fields {
		if strings.ContainsFunc(f.Value, unicode.IsLetter) && f.Path != "legend" && isSaid("sections.0."+kind+"."+f.Path) {
			out = append(out, f.Value)
		}
	}
	return out
}

// What one person adds says what belongs in it, and nothing of a sample that
// somebody would have to find and take out again. A team gets the sample.
func TestAPartOnePersonAddsHasNothingOfASample(t *testing.T) {
	srv, b := bakery(t)
	team, token := setup(t)
	bakeryPages(t, team)
	for _, k := range section.Kinds() {
		if ownWords(k.Name) == nil {
			continue
		}
		a := b.addPart(k.Name, "about")
		if !strings.Contains(a.Say, "dashed box") {
			t.Errorf("%s: nobody is told where to write: %q", k.Name, a.Say)
		}
		if _, a := touch(t, team, token, url.Values{"do": {"add"}, "kind": {k.Name}, "page": {"about"}}); a.Error != "" {
			t.Fatalf("%s: %s", k.Name, a.Error)
		}
		sample, mine, waits := saidIn(t, team, "about"), saidIn(t, srv, "about"), 0
		for _, says := range mine {
			if len(section.Unfilled(says)) > 0 {
				waits++
			} else if slices.Contains(sample, says) {
				t.Errorf("%s: the page says %q, which nobody wrote", k.Name, says)
			}
		}
		if waits == 0 && k.Name != "gallery" {
			t.Errorf("%s has no place to write in: %q", k.Name, mine)
		}
		if blocking, _ := section.Validate(draftPages(t, srv)["about"]); len(blocking) > 0 {
			t.Errorf("%s: the page cannot be kept so: %v", k.Name, blocking)
		}
		b.did(url.Values{"do": {"undo"}, "page": {"about"}})
	}
}

// A second part of a kind, and a card like the one above it, ask for words of
// their own. What the whole site asks for is still one question.
func TestWhatIsCopiedAsksForItsOwnWords(t *testing.T) {
	srv, b := bakery(t)
	b.addPart("steps", "about")
	b.addPart("steps", "about")
	b.did(url.Values{"do": {"fill"}, "page": {"about"}, "asks": {"the first step"}, "value": {"Order a cake"}})
	if got := valueAt(t, srv, "about", "sections.1.steps.items.0.title"); got != "Order a cake" {
		t.Errorf("the step that was there first says %q", got)
	}
	if got := valueAt(t, srv, "about", "sections.0.steps.items.0.title"); got != "[[the first step (2)]]" {
		t.Errorf("the second part says %q after the first one was filled in", got)
	}

	// A row like the last one, before that one was written.
	b.addPart("table", "about")
	b.did(url.Values{"do": {"copy"}, "page": {"about"}, "path": {"sections.0.table.rows.1.cells.0"}})
	b.did(url.Values{"do": {"fill"}, "page": {"about"}, "asks": {"the second row"}, "value": {"Rye"}})
	if one, two := valueAt(t, srv, "about", "sections.0.table.rows.1.cells.0"), valueAt(t, srv, "about", "sections.0.table.rows.2.cells.0"); one != "Rye" || two != "[[the second row (2)]]" {
		t.Errorf("the rows say %q and %q", one, two)
	}

	// The address stands on the first page and under Visit. A copy of the part
	// waits for the same address.
	b.did(url.Values{"do": {"copy"}, "path": {"sections.1"}, "whole": {"1"}})
	b.did(url.Values{"do": {"fill"}, "asks": {"your address"}, "value": {"4 Market Square"}})
	for _, at := range []string{"sections.1", "sections.2"} {
		if got := valueAt(t, srv, "index", at+".split.paragraphs.0"); got != "4 Market Square" {
			t.Errorf("%s says %q", at, got)
		}
	}

	// A team's copy says what the part said, as it did.
	team, token := setup(t)
	bakeryPages(t, team)
	if _, a := touch(t, team, token, url.Values{"do": {"copy"}, "path": {"sections.0.features.items.0.title"}}); a.Error != "" {
		t.Fatal(a.Error)
	}
	if one, two := valueAt(t, team, "index", "sections.0.features.items.0.title"), valueAt(t, team, "index", "sections.0.features.items.1.title"); one != two {
		t.Errorf("a team's card %q was copied as %q", one, two)
	}
}

// Whoever fills in the last thing of all is told that it was.
func TestTheLastAnswerIsSaidToBeTheLast(t *testing.T) {
	srv, b := bakery(t)
	last := ""
	for again := true; again; {
		again = false
		for _, body := range draftPages(t, srv) {
			left := section.Unfilled(body)
			if len(left) == 0 {
				continue
			}
			if strings.Contains(last, "Everything") {
				t.Fatalf("it was said that %q, and %q is asked for", last, left[0].What)
			}
			value := "Here"
			if strings.Contains(left[0].What, "phone") {
				value = "01555 010020"
			} else if strings.Contains(left[0].What, "email") {
				value = "hello@example.com"
			}
			last, again = b.did(url.Values{"do": {"fill"}, "asks": {left[0].What}, "value": {value}}).Say, true
			break
		}
	}
	if last != "That was the last one. Everything is filled in." {
		t.Errorf("after the last answer it says %q", last)
	}
}

// What publishing asks for is told from what somebody wrote by these: a place
// it does not know goes live with its brackets.
func TestEveryPlaceThatWaitsIsKnownToPublishing(t *testing.T) {
	n := 0
	for _, kind := range section.Names() {
		for _, b := range section.Unfilled(ownWords(kind)) {
			if n++; !AsksByHand(b.What) || !AsksByHand(AskedFirst(b.What+" (12)")) {
				t.Errorf("%s: nobody asks for %q before it is published", kind, b.What)
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d places wait", n)
	}
	for _, what := range []string{pageAsks("Our cakes"), askPicture("counter.jpg")} {
		if !AsksByHand(what) {
			t.Errorf("nobody asks for %q before it is published", what)
		}
	}
	for _, what := range []string{" -f file ", "a heading", "the first step of my recipe"} {
		if AsksByHand(what) {
			t.Errorf("%q is somebody's own", what)
		}
	}
}
