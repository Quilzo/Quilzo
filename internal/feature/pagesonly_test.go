// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/section"
)

// A site with nothing behind it promises nothing that needs an answer, in any
// kind of beginning, and says how to get in touch where a form would be.
func TestASiteOfPagesPromisesNoAnswer(t *testing.T) {
	promises := regexp.MustCompile(`(?i)send a message|question box|box below|\bform\b|straight away|registering|counted on the server`)
	for _, k := range SiteKinds() {
		if k.Name == "app" {
			continue
		}
		p, err := BuildSite(SiteBrief{Name: "Sample", Kind: k.Name, Description: "A small place by the lake", PagesOnly: true}, "dana", time.Now())
		if err != nil {
			t.Fatal(k.Name, err)
		}
		if len(p.Forms)+len(p.Chatbots) > 0 {
			t.Errorf("%s: it still has %d forms and %d question boxes", k.Name, len(p.Forms), len(p.Chatbots))
		}
		asked := map[string]int{}
		for _, pg := range p.Pages {
			b, _ := json.Marshal(pg.Body)
			if at := promises.FindIndex(b); at != nil {
				t.Errorf("%s: /%s says %q", k.Name, pg.Name, b[max(0, at[0]-60):min(len(b), at[1]+40)])
			}
			if _, has := pg.Body["form"]; has {
				t.Errorf("%s: /%s shows a form", k.Name, pg.Name)
			}
			for _, bl := range section.Unfilled(pg.Body) {
				asked[bl.What]++
			}
			if pg.Name == "contact" && !reachable(pg.Body) {
				t.Errorf("%s: the contact page shows no way to get in touch: %s", k.Name, b)
			}
			if pg.Name == "privacy" && !strings.Contains(string(b), `"show":"owner"`) {
				t.Errorf("%s: the privacy page does not say who runs it: %s", k.Name, b)
			}
		}
		// These stand on the card, and no page asks for them a second time.
		for what := range asked {
			for _, fact := range []string{"phone", "email", "address", "hours", "runs this site"} {
				if strings.Contains(what, fact) {
					t.Errorf("%s: a page asks for %q, which is on the card", k.Name, what)
				}
			}
		}
	}
}

// Whatever is left empty of a beginning, a visitor reads no half of it: no
// heading over nothing, no blank, and no promise of a way to get in touch where
// nobody gave one.
func TestWhatIsLeftEmptyOfABeginningLeavesNoHalf(t *testing.T) {
	for _, k := range SiteKinds() {
		if k.Name == "app" {
			continue
		}
		p, err := BuildSite(SiteBrief{Name: "Sample", Kind: k.Name, PagesOnly: true}, "dana", time.Now())
		if err != nil {
			t.Fatal(k.Name, err)
		}
		stock, whats := map[string]bool{}, map[string]bool{}
		for _, pg := range p.Pages {
			eachText(pg.Body, func(s string) { stock[s] = true })
			for _, b := range section.Unfilled(pg.Body) {
				whats[b.What] = true
			}
		}
		// Nothing written; one thing alone; all but one.
		tries := map[string]func(string) bool{"nothing": func(string) bool { return false }, "all": func(string) bool { return true }}
		for one := range whats {
			tries["only "+one] = func(w string) bool { return w == one }
			tries["all but "+one] = func(w string) bool { return w != one }
		}
		for name, wrote := range tries {
			for _, card := range []business.Details{{}, {Reach: business.Visit, Phone: "+44 113 496 0000"}} {
				gone, values := map[string]bool{}, map[string]string{}
				for w := range whats {
					values[w] = ""
					if gone[w] = !wrote(w); wrote(w) {
						values[w] = "Something"
					}
				}
				pages := map[string]any{}
				for _, pg := range p.Pages {
					pages[pg.Name] = pg.Body
				}
				reached := card.Says(business.OnlyReach)
				for at, body := range Unreached(pages, gone, reached) {
					body, _ = section.LeaveOut(body, gone, stock, card.Says)
					body, _ = section.Fill(body, values)
					page := body.(map[string]any)
					b, _ := json.Marshal(page)
					where := k.Name + ", " + name + ": /" + at
					if strings.Contains(string(b), "[[") {
						t.Errorf("%s has a blank left: %s", where, b)
					}
					if !reached {
						for _, promise := range saidOfForms {
							if strings.Contains(string(b), `"`+promise+`"`) {
								t.Errorf("%s says %q, and nobody can be reached", where, promise)
							}
						}
					}
					hero, _ := page["hero"].(map[string]any)
					parts, _ := page["sections"].([]any)
					for _, s := range parts {
						for kind, v := range s.(map[string]any) {
							part, _ := v.(map[string]any)
							for _, list := range []string{"items", "rows", "paragraphs"} {
								if l, has := part[list].([]any); has && (len(l) == 0 || len(l) == 1 && l[0] == "") {
									t.Errorf("%s has a heading over nothing: %s %v", where, kind, part)
								}
							}
							show, _ := part["show"].(string)
							if kind != "business" || card.Says(show) {
								hero = nil // something is there to read
							}
						}
					}
					if lead, _ := hero["lead"].(string); hero != nil && lead == "" {
						t.Errorf("%s says nothing at all: %s", where, b)
					}
				}
			}
		}
	}
}

func eachText(v any, do func(string)) {
	switch t := v.(type) {
	case string:
		do(t)
	case map[string]any:
		for _, e := range t {
			eachText(e, do)
		}
	case []any:
		for _, e := range t {
			eachText(e, do)
		}
	}
}

// What a model adds that needs an answer is not kept, whatever it was told.
func TestAModelsSiteOfPagesHasNoFormEither(t *testing.T) {
	b := SiteBrief{Name: "Momo House", Kind: "restaurant", Description: "A momo restaurant", PagesOnly: true}
	start, err := BuildSite(b, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ask, err := SiteRequest(b, start)
	if err != nil || !strings.Contains(ask, "nothing behind them") {
		t.Fatalf("the model is not told: %v", err)
	}
	p, _, err := ReadSiteDraft(`{"format":1,"name":"momo-house","version":"1.0.0","title":"Momo House","purpose":"A site",
		"site":{"name":"Momo House","starter":"sections"},
		"forms":[{"name":"table","label":"Book a table","fields":[{"name":"email","label":"Your email","kind":"email","required":true}],
			"purpose":"to keep a table","basis":"contract","retention_days":30}],
		"chatbots":[{"name":"help","title":"Ask","public":true}],
		"pages":[{"name":"index","body":{"title":"Momo House","hero":{"title":"Momo House","lead":"Dumplings"},"form":"contact","sections":[
			{"ask":{"title":"Ask","assistant":"help"}},{"newsletter":{"title":"News"}},{"prose":{"title":"Hello","paragraphs":["Come in."]}}]}}]}`,
		b, start, "dana", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Forms)+len(p.Chatbots)+len(p.AppData) > 0 {
		t.Errorf("kept: %+v %+v %+v", p.Forms, p.Chatbots, p.AppData)
	}
	for _, pg := range p.Pages {
		body, _ := json.Marshal(pg.Body)
		if regexp.MustCompile(`"form"|"ask"|"newsletter"|question box|on the server`).Match(body) {
			t.Errorf("/%s: %s", pg.Name, body)
		}
		if (pg.Name == "index" || pg.Name == "contact") && !reachable(pg.Body) {
			t.Errorf("/%s had a form, and nothing says how to get in touch: %s", pg.Name, body)
		}
	}
}

// Where the owner said that people should be able to write to them, the form is
// there, and everything it says is true: who reads it, and that there is no
// question box.
func TestASiteOfPagesPeopleWriteTo(t *testing.T) {
	promises := regexp.MustCompile(`(?i)question box|box below|ask a question|straight away|counted on the server|asks you for nothing`)
	for _, k := range SiteKinds() {
		if k.Name == "app" {
			continue
		}
		b := SiteBrief{Name: "Sample", Kind: k.Name, Description: "A small place by the lake", PagesOnly: true, Writes: true}
		p, err := BuildSite(b, "dana", time.Now())
		if err != nil {
			t.Fatal(k.Name, err)
		}
		if len(p.Forms) == 0 || len(p.Chatbots) > 0 {
			t.Errorf("%s: it has %d forms and %d question boxes", k.Name, len(p.Forms), len(p.Chatbots))
		}
		on := map[string]bool{}
		for _, pg := range p.Pages {
			body, _ := json.Marshal(pg.Body)
			if at := promises.FindIndex(body); at != nil {
				t.Errorf("%s: /%s says %q", k.Name, pg.Name, body[max(0, at[0]-60):min(len(body), at[1]+40)])
			}
			f, _ := pg.Body["form"].(string)
			on[f] = true
			if pg.Name == "contact" && !reachable(pg.Body) {
				t.Errorf("%s: whoever has no script cannot get in touch", k.Name)
			}
			if pg.Name == "privacy" && !strings.Contains(string(body), "locked in your browser. Sample opens it on its own computer.") {
				t.Errorf("%s: the privacy page says %s", k.Name, body)
			}
		}
		for _, f := range p.Forms {
			if !on[f.Name] {
				t.Errorf("%s: no page shows the form %s", k.Name, f.Name)
			}
		}
		ask, err := SiteRequest(b, p)
		if err != nil || !strings.Contains(ask, "Its forms work there") || strings.Contains(ask, "Give it no form,") {
			t.Errorf("%s: a model is not told that forms work: %v", k.Name, err)
		}
	}
}
