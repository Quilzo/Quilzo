// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/theme"
)

// aWardrobe is a desk whose look is kept in memory.
func aWardrobe(t *testing.T) (*Server, *deskBrowser, func() map[string]string) {
	t.Helper()
	srv, b := atTheDesk(t)
	tokens := map[string]string{}
	var steps []LookStep
	srv.DesignSet = &Design{
		Tokens: func() (map[string]string, error) { return maps.Clone(tokens), nil },
		Save:   func(next map[string]string) error { tokens = maps.Clone(next); return nil },
		In: func(next map[string]string) (string, *theme.Theme, error) {
			th, problems := theme.New(next, nil)
			if len(problems) > 0 {
				t.Errorf("%v", problems)
			}
			return "/* " + th.Style() + " */", th, nil
		},
		Steps:     func() ([]LookStep, error) { return steps, nil },
		SaveSteps: func(next []LookStep) error { steps = next; return nil },
	}
	return srv, b, func() map[string]string { return tokens }
}

// Every way something can look has words for somebody who never drew: a look
// added later fails here until it has some.
func TestEveryLookHasWordsAChildKnows(t *testing.T) {
	hard := regexp.MustCompile(`(?i)\b(tonal|serif|sans|chamfer\w*|radius|palette|scheme|monochrome|vibrant|typeface|material|contrast|WCAG|motion|neutral|token|stylesheet|backdrop|density|translucent|gradient)\b`)
	for _, style := range theme.Styles {
		if lookSays[style] == "" || hard.MatchString(lookSays[style]) {
			t.Errorf("the look %s is said to be %q", style, lookSays[style])
		}
	}
	for list, names := range map[string][]string{"Schemes": theme.Schemes, "Levels": theme.ContrastLevels, "DrawnIn": theme.SchemeChoices, "Motions": theme.Motions, "Corners": theme.Corners} {
		for _, n := range names {
			if c := plainChoices[list][n]; c.Label == "" || hard.MatchString(c.Label+" "+c.Words) {
				t.Errorf("%s in %s is called %q, %q", n, list, c.Label, c.Words)
			}
		}
	}
	for _, n := range icons.Styles {
		if plainIcons[n] == "" {
			t.Errorf("the drawings %s have no words", n)
		}
	}
	_, b, _ := aWardrobe(t)
	page := b.page(t, "/design")
	_, page, _ = strings.Cut(page, "<main")
	page, _, _ = strings.Cut(page, "</main>")
	if w := hard.FindString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(page, " ")); w != "" {
		t.Errorf("the screen says %q", w)
	}
}

// One press wears a look, a colour or letters. The one that is worn is marked,
// and each press is taken back by one more.
func TestALookIsWornByOnePressAndTakenBackByOne(t *testing.T) {
	_, b, worn := aWardrobe(t)
	first := b.page(t, "/design")
	for _, style := range theme.Styles {
		if !strings.Contains(first, "look="+style+"&amp;") || !strings.Contains(first, `name="light" value="`+style+`"`) {
			t.Errorf("%s is not there to be seen and pressed", style)
		}
	}
	if strings.Contains(first, `action="/design/undo"`) {
		t.Error("there is an Undo before anything was done")
	}
	for token, values := range map[string][]string{"scheme": theme.SchemeChoices, "motion": theme.Motions, "corner": theme.Corners, "icons": icons.Styles} {
		for _, v := range values {
			if said := wornAs(token, v); said == "" || strings.Contains(said, v) && v != "light" && v != "dark" && v != "round" {
				t.Errorf("%s %s is said as %q", token, v, said)
			}
		}
	}
	var was []map[string]string
	for _, press := range []struct {
		to    string
		form  url.Values
		holds string
	}{
		{"/design/save", url.Values{"token": {"style"}, "light": {"poster"}}, `value="poster" aria-pressed="true"`},
		{"/design/save", url.Values{"token": {"letters"}, "light": {"thick"}}, `value="thick" class="letters-thick" aria-pressed="true"`},
		{"/design/save", url.Values{"token": {"corner"}, "light": {"chamfer"}}, `value="chamfer" aria-pressed="true" autofocus`},
		{"/design/save", url.Values{"token": {"motion"}, "light": {"expressive"}}, `value="expressive" aria-pressed="true" autofocus`},
		{"/design/generate", url.Values{"seed": {"#2e7d32"}, "scheme": {"tonal"}, "contrast": {"standard"}}, `value="#2e7d32" aria-pressed="true"`},
	} {
		was = append(was, maps.Clone(worn()))
		w := b.do(http.MethodPost, press.to, press.form)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%v answers %d: %.300s", press.form, w.Code, w.Body)
		}
		page := b.page(t, w.Header().Get("Location"))
		if !strings.Contains(page, press.holds) || !strings.Contains(page, `action="/design/undo"`) || !strings.Contains(page, "Your web app has ") {
			t.Errorf("after %v it is not marked, or nothing is said, or there is no Undo", press.form)
		}
	}
	for i := len(was) - 1; i >= 0; i-- {
		w := b.do(http.MethodPost, "/design/undo", url.Values{})
		if at := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.Contains(at, "Taken+back") {
			t.Fatalf("Undo answers %d %s", w.Code, at)
		}
		if !maps.Equal(worn(), was[i]) {
			t.Errorf("Undo leaves %v, and it was %v", worn(), was[i])
		}
	}
	if w := b.do(http.MethodPost, "/design/undo", url.Values{}); !strings.Contains(w.Header().Get("Location"), "e=There+is+no+change") {
		t.Errorf("Undo with nothing to take back answers %s", w.Header().Get("Location"))
	}
}

// The colour the web app began with stays in the row, under its own name, until
// it is worn again; what another web app wore before it does not.
func TestTheirOwnColourStaysInTheRow(t *testing.T) {
	srv, b, worn := aWardrobe(t)
	own, err := theme.Generate("#9a3412")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.DesignSet.Save(own); err != nil {
		t.Fatal(err)
	}
	yours := regexp.MustCompile(`value="(#[0-9a-f]{6})" aria-pressed="(true|false)"[^>]*>\s*<svg.*?</svg>Yours</button>`)
	is := func(on string) {
		t.Helper()
		if m := yours.FindStringSubmatch(b.page(t, "/design")); m == nil || m[1] != "#9a3412" || m[2] != on {
			t.Errorf("Yours is %q", m)
		}
	}
	wear := func(seed string) {
		b.do(http.MethodPost, "/design/generate", url.Values{"seed": {seed}, "scheme": {"tonal"}, "contrast": {"standard"}})
	}
	is("true")
	wear("#2e7d32")
	wear("#2f4fe0")
	is("false")
	wear("#9a3412")
	is("true")
	if !sameColours(worn(), own) {
		t.Error("Yours is not the colour it was")
	}
	wear("#2e7d32")
	another, _ := theme.Generate("#c62828")
	if err := srv.DesignSet.Save(another); err != nil {
		t.Fatal(err)
	}
	if m := yours.FindString(b.page(t, "/design")); m != "" {
		t.Error("the colour of an earlier web app is called Yours")
	}
}

// A look somebody changed since by another way is theirs, and no Undo of an
// earlier press takes it away.
func TestUndoLeavesALookThatWasChangedSince(t *testing.T) {
	srv, b, worn := aWardrobe(t)
	b.do(http.MethodPost, "/design/save", url.Values{"token": {"style"}, "light": {"soft"}})
	if err := srv.DesignSet.Save(map[string]string{"style": "glass"}); err != nil {
		t.Fatal(err)
	}
	b.do(http.MethodPost, "/design/undo", url.Values{})
	if worn()["style"] != "glass" {
		t.Errorf("it is %v", worn())
	}
}

// A picture of the page in a look is the page in that look, and the page
// somebody wears stays as it is.
func TestAPictureInALookIsDrawnInThatLook(t *testing.T) {
	_, b, _ := aWardrobe(t)
	const page = `<link rel="stylesheet" href="/site.css">`
	for look, want := range map[string]string{"poster": "/site.css?little=1&look=poster", "nothing": "/site.css?little=1", "": "/site.css?little=1"} {
		if got := asPicture(page, b.request(http.MethodGet, "/preview/index?picture=1&look="+look, nil)); !strings.Contains(got, `"`+want+`"`) {
			t.Errorf("in the look %q it is %s", look, got)
		}
	}
	if css := b.do(http.MethodGet, "/site.css?look=poster", nil).Body.String(); !strings.Contains(css, "/* poster */") {
		t.Errorf("the look is %.100s", css)
	}
	for _, other := range []string{"/site.css", "/site.css?look=nothing"} {
		if css := b.do(http.MethodGet, other, nil).Body.String(); strings.Contains(css, "/* poster */") || strings.Contains(css, "nothing") {
			t.Errorf("%s is %.100s", other, css)
		}
	}
}
