// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// TestWhatHappenedIsSaidOnEveryScreen: a message is heard, not only seen. The
// role is what a screen reader speaks a message for, and a template that
// leaves it out is silent about the one thing somebody waits for.
func TestWhatHappenedIsSaidOnEveryScreen(t *testing.T) {
	files, err := fs.Glob(assets, "assets/*.html")
	if err != nil || len(files) == 0 {
		t.Fatal("no templates were found:", err)
	}
	silent := regexp.MustCompile(`<p class="notice(?: bad)?">\{\{\.(?:Message|Error|LayerError)\}\}`)
	for _, f := range files {
		b, err := fs.ReadFile(assets, f)
		if err != nil {
			t.Fatal(err)
		}
		if m := silent.Find(b); m != nil {
			t.Errorf("%s draws a message without a role: %s", f, m)
		}
	}
}

// TestTheTabSaysWhatHappenedFirst: a page's name is what is spoken first after
// a press, so it starts with what the press did.
func TestTheTabSaysWhatHappenedFirst(t *testing.T) {
	srv, token := changeSite(t)
	w := postForm(t, srv, "/sections/edit", token, url.Values{"page": {"index"}, "at": {"1"}, "do": {"up"}}.Encode())
	page := followed(t, srv, token, w)
	if !strings.Contains(page, "moved up on index") {
		t.Fatalf("the press did not say what it did: %d %s", w.Code, w.Header().Get("Location"))
	}
	title := page[strings.Index(page, "<title>"):strings.Index(page, "</title>")]
	if !strings.Contains(title, "moved up on index — ") {
		t.Errorf("the tab is called %q", title)
	}
}

// TestNoTwoButtonsOnSectionsSoundAlike: somebody who hears a list of buttons
// has only their names to tell them apart.
func TestNoTwoButtonsOnSectionsSoundAlike(t *testing.T) {
	srv, token := changeSite(t)
	page := get(t, srv, "/sections?page=index", token).Body.String()
	tags, spaces := regexp.MustCompile(`<[^>]*>`), regexp.MustCompile(`\s+`)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?s)<button type="submit"[^>]*>(.*?)</button>`).FindAllStringSubmatch(page, -1) {
		name := strings.TrimSpace(spaces.ReplaceAllString(tags.ReplaceAllString(m[1], ""), " "))
		if strings.HasPrefix(name, "Move") || strings.HasPrefix(name, "Remove") {
			if seen[name] {
				t.Errorf("two buttons are called %q", name)
			}
			seen[name] = true
		}
	}
	if len(seen) < 4 {
		t.Errorf("only %d buttons were found, so nothing was checked", len(seen))
	}
}

// TestABoxTakesTheDirectionOfItsWords and leaves alone the ones no words go in.
func TestABoxTakesTheDirectionOfItsWords(t *testing.T) {
	for in, want := range map[string]string{
		`<textarea name="b" rows="3">`:                  `<textarea name="b" rows="3" dir="auto">`,
		`<input id="q" name="q" value="{{.Q}}">`:        `<input id="q" name="q" value="{{.Q}}" dir="auto">`,
		`<input name="p" placeholder="a > b" required>`: `<input name="p" placeholder="a > b" required dir="auto">`,
		`<input type="hidden" name="page">`:             `<input type="hidden" name="page">`,
		`<input id="d" type="checkbox">`:                `<input id="d" type="checkbox">`,
		`<input name="a" type="url">`:                   `<input name="a" type="url">`,
		`<input dir="ltr" name="code">`:                 `<input dir="ltr" name="code">`,
	} {
		if got := withDirections(in); got != want {
			t.Errorf("%s became %s", in, got)
		}
	}
}

// TestASwatchIsOnlyEverAColour: it is written into the page as it is.
func TestASwatchIsOnlyEverAColour(t *testing.T) {
	for _, ok := range []string{"#0b57d0", "#fff", "rgb(1, 2, 3)", "oklch(0.7 0.1 200 / 50%)"} {
		if !strings.Contains(string(swatch(ok)), `fill="`+ok+`"`) {
			t.Errorf("%s was not drawn", ok)
		}
	}
	for _, bad := range []string{"", "red", `#fff"/><script>`, "url(//x)", "rgb(1,2,3)\"", "var(--x)", "#fff;}"} {
		if got := swatch(bad); got != "" {
			t.Errorf("%q was drawn as %s", bad, got)
		}
	}
}
