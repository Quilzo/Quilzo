// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/section"
)

// What can be seen to be dull without looking: the signs that a page was
// filled in rather than designed. A drafted site is held to them once, and
// the pages that show them are asked for again with the reasons. They are
// matters of taste, so none of them stops anything.

// Dull is one such sign.
type Dull struct {
	Page string `json:"page"`
	Why  string `json:"why"`
}

// emptyWords say nothing about anybody. The words are looked for whole.
var emptyWords = []string{"seamless", "seamlessly", "elevate", "elevated", "unlock", "empower", "empowering", "leverage",
	"cutting-edge", "state-of-the-art", "world-class", "best-in-class", "next-level", "game-changing", "revolutionize",
	"revolutionise", "synergy", "one-stop", "passionate about", "tailored solutions", "innovative solutions",
	"take your business", "in today's", "look no further", "supercharge", "effortless", "effortlessly"}

var emptyButtons = []string{"learn more", "get started", "submit", "click here", "read more", "discover more", "find out more", "explore"}

// Judge lists the signs a site's pages show, the first page first. An app's
// screens are judged for their words alone.
func (p *Package) Judge() []Dull {
	var out []Dull
	app := !hasPage(p, "contact")
	for i := range p.Pages {
		pg := &p.Pages[i]
		if pg.Name == "privacy" {
			continue
		}
		say := func(format string, a ...any) { out = append(out, Dull{pg.Name, fmt.Sprintf(format, a...)}) }
		words := strings.ToLower(allText(pg.Body))
		var found []string
		for _, w := range emptyWords {
			if hasWord(words, w) {
				found = append(found, w)
			}
		}
		if len(found) > 0 {
			say("words that would fit any company: %s. Say what is true of this one instead", strings.Join(found, ", "))
		}
		// A field a section does not have is drawn as nothing: a quote with its
		// words under another name is an empty place on the page.
		// A picture still to be chosen is not one of those: the owner is told.
		_, advice := section.Validate(pg.Body)
		waits := section.Waiting(pg.Body)
		for _, a := range advice {
			if slices.Contains(waits, a) {
				continue
			}
			say("section %d %s", a.At+1, a.Detail)
		}
		hero, _ := pg.Body["hero"].(map[string]any)
		for _, k := range []string{"cta_label", "secondary_label"} {
			if l, _ := hero[k].(string); slices.Contains(emptyButtons, strings.ToLower(strings.TrimSpace(l))) {
				say("the button %q does not say what happens", l)
			}
		}
		if app {
			continue
		}
		kinds := sectionKinds(pg.Body)
		for n := 1; n < len(kinds); n++ {
			if kinds[n] == kinds[n-1] && kinds[n] != "split" {
				say("two %s sections in a row; give the second another shape", kinds[n])
			}
		}
		if n := count(kinds, "features"); n > 1 {
			say("%d grids of cards; keep the one that matters and say the others another way", n)
		}
		if len(kinds) > 9 {
			say("%d sections; at most seven are read. Leave out what repeats", len(kinds))
		}
		if pg.Name != "index" {
			continue
		}
		if t, _ := pg.Body["title"].(string); len(strings.Fields(t)) > 10 {
			say("the opening line is %d words; 2 to 7 can be read at the size it is set in", len(strings.Fields(t)))
		}
		if im, _ := hero["image"].(string); hero != nil && im == "" {
			say("nothing to look at in the opening: give the hero a picture from the list")
		}
	}
	return out
}

func count(in []string, what string) (n int) {
	for _, k := range in {
		if k == what {
			n++
		}
	}
	return n
}

func sectionKinds(body map[string]any) (out []string) {
	list, _ := body["sections"].([]any)
	for _, s := range list {
		m, _ := s.(map[string]any)
		for k := range m {
			out = append(out, k)
			break
		}
	}
	return out
}

// allText is every string in a page's body, addresses aside.
func allText(v any) string {
	switch v := v.(type) {
	case string:
		if strings.HasPrefix(v, "/") {
			return ""
		}
		return v + "\n"
	case []any:
		var b strings.Builder
		for _, x := range v {
			b.WriteString(allText(x))
		}
		return b.String()
	case map[string]any:
		var b strings.Builder
		for _, k := range slices.Sorted(maps.Keys(v)) {
			b.WriteString(allText(v[k]))
		}
		return b.String()
	}
	return ""
}

func hasWord(text, word string) bool {
	for at := 0; ; {
		i := strings.Index(text[at:], word)
		if i < 0 {
			return false
		}
		from, to := at+i, at+i+len(word)
		if (from == 0 || !unicode.IsLetter(rune(text[from-1]))) && (to == len(text) || !unicode.IsLetter(rune(text[to]))) {
			return true
		}
		at = to
	}
}

// maxJudged is how many pages are asked for again.
const maxJudged = 2

// AgainPrompt and AgainRequest ask for the pages that came out dull once
// more, with the reasons. The first page comes first.
func AgainPrompt(kinds []section.Kind) string { return SitePrompt(kinds) + againRules }

const againRules = `
You wrote this site, and somebody with a good eye has read it. Answer this time with only the pages they name, as {"pages": [{"name": "...", "body": {...}}]}, each whole. Put right what they say and keep the rest.
`

// AgainRequest is the user turn for it, and the pages it names; "" when
// there is nothing to ask.
func AgainRequest(p *Package, found []Dull) (string, []string, error) {
	var names []string
	for _, f := range found {
		if !slices.Contains(names, f.Page) && len(names) < maxJudged {
			names = append(names, f.Page)
		}
	}
	if len(names) == 0 {
		return "", nil, nil
	}
	var b strings.Builder
	b.WriteString("What they say:\n")
	for _, f := range found {
		if slices.Contains(names, f.Page) {
			b.WriteString("- " + f.Page + ": " + f.Why + "\n")
		}
	}
	b.WriteString("\nThe pages:\n")
	for _, pg := range p.Pages {
		if slices.Contains(names, pg.Name) {
			j, err := json.Marshal(pg)
			if err != nil {
				return "", nil, err
			}
			b.Write(append(j, '\n'))
		}
	}
	return b.String(), names, nil
}

// Again is p with the pages a model wrote once more in their places, put
// right as the first ones were; p itself is not changed. It is refused when
// it is no better.
func (p *Package) Again(answer string, names []string, b SiteBrief, start *Package) (*Package, error) {
	var got struct {
		Pages []struct {
			Name string         `json:"name"`
			Body map[string]any `json:"body"`
		} `json:"pages"`
	}
	if err := json.Unmarshal([]byte(reJSONObject.FindString(answer)), &got); err != nil {
		return nil, fmt.Errorf("the pages cannot be read: %w", err)
	}
	next, err := p.Clone()
	if err != nil {
		return nil, err
	}
	n := 0
	for _, pg := range got.Pages {
		i := slices.IndexFunc(next.Pages, func(x Page) bool { return x.Name == pg.Name })
		if i >= 0 && slices.Contains(names, pg.Name) && len(pg.Body) > 0 {
			next.Pages[i].Body = pg.Body
			n++
		}
	}
	if n == 0 {
		return nil, errors.New("it wrote none of the pages it was asked for")
	}
	RepairSite(next, b, start)
	if b.PagesOnly {
		pagesOnly(next)
	}
	finishSite(next, b.PagesOnly)
	if len(next.Judge()) >= len(p.Judge()) {
		return nil, errors.New("they are no better")
	}
	return next, nil
}

// Clone is a copy that shares nothing with p.
func (p *Package) Clone() (*Package, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	next := &Package{}
	return next, json.Unmarshal(raw, next)
}
