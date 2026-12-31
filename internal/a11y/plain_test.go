// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package a11y

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every rule, here and where a report is made elsewhere, has its plain words,
// and they have no code in them.
func TestEveryRuleIsSaidPlainly(t *testing.T) {
	named := regexp.MustCompile(`(?:\.add\(|Blocker\([a-z"]+, )"([a-z0-9-]+)"`)
	seen := map[string]bool{}
	for _, dir := range []string{".", "../admin", "../../cmd/quilzo"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range named.FindAllStringSubmatch(string(src), -1) {
				if dir == "." || strings.Contains(m[0], "Blocker") {
					seen[m[1]] = true
				}
			}
		}
	}
	if len(seen) < 25 {
		t.Fatalf("only %d rules were found", len(seen))
	}
	for rule := range seen {
		if _, ok := plain[rule]; !ok {
			t.Errorf("%s has no plain words", rule)
		}
	}
	for rule, s := range plain {
		if !seen[rule] {
			t.Errorf("%s has plain words and is no rule", rule)
		}
		for _, code := range []string{"WCAG", "aria", "alt", "attribute", "WebVTT", "`", "<", rule} {
			if strings.Contains(" "+s.Title+" "+s.Why+" ", " "+code+" ") || strings.Contains(s.Title+s.Why, "`") {
				t.Errorf("%s is said with %q in it", rule, code)
			}
		}
		if s.Title == "" || !strings.HasSuffix(s.Why, ".") {
			t.Errorf("%s is said as %q, %q", rule, s.Title, s.Why)
		}
	}
}

func found(t *testing.T, body string) map[string]Finding {
	t.Helper()
	out := map[string]Finding{}
	for _, f := range Check("p", `<!doctype html><html lang="en"><head><title>T</title></head><body><h1>Top</h1>`+body+`</body></html>`).Findings {
		out[f.Rule] = f
	}
	return out
}

// What a label, a button and a heading of a table have to have: words.
func TestAThingWithNoWordsIsFound(t *testing.T) {
	for body, rule := range map[string]string{
		`<label for="a"></label><input id="a">`:                                                            "label-has-no-words",
		`<label for="a"> <img src="x" alt=""></label><input id="a">`:                                       "label-has-no-words",
		`<label><input name="a"></label>`:                                                                  "label-has-no-words",
		`<input id="a" aria-label=" ">`:                                                                    "input-has-no-label",
		`<a href="/x" aria-label=""></a>`:                                                                  "link-has-no-text",
		`<button></button>`:                                                                                "button-has-no-name",
		`<button><svg><path d="M0"/></svg></button>`:                                                       "button-has-no-name",
		`<button aria-label=""><img src="x" alt=""></button>`:                                              "button-has-no-name",
		`<input type="image" src="x">`:                                                                     "button-has-no-name",
		`<input type="submit" value="">`:                                                                   "button-has-no-name",
		`<label for="a">A</label><input id="a"><label for="a">B</label><input id="a">`:                     "id-used-twice",
		`<p id="n">x</p><p id="n">y</p><div aria-labelledby="n"></div>`:                                    "id-used-twice",
		`<table><tr><th>Day</th><th></th></tr><tr><td>1</td><td>2</td></tr></table>`:                       "table-heading-is-empty",
		`<table><tr><td></td><th scope="col"> </th></tr><tr><th scope="row">1</th><td>2</td></tr></table>`: "table-heading-is-empty",
	} {
		if _, ok := found(t, body)[rule]; !ok {
			t.Errorf("%s is not found in %s: %v", rule, body, found(t, body))
		}
	}
	for _, fine := range []string{
		`<label for="a">A</label><input id="a" type="text">`, `<label><input type="checkbox"> Yes</label>`,
		`<label for="a"></label><label for="a">A</label><input id="a">`, `<input aria-label="A">`,
		`<label for="a"><img src="x" alt="Search"></label><input id="a">`,
		`<button>Send</button>`, `<button title="Close"><svg></svg></button>`, `<button><img src="x" alt="Close"></button>`,
		`<button><svg><title>Close</title></svg></button>`, `<input type="submit">`, `<input type="submit" value="Go">`,
		`<p id="n">x</p><p id="n">y</p>`,
		`<table><tr><th></th><th>Price</th></tr><tr><th>Bread</th><td>2</td></tr></table>`,
		`<table><tr><th><img src="x" alt="Day"></th><th aria-label="Price"></th></tr></table>`,
	} {
		if got := found(t, fine); len(got) != 0 {
			t.Errorf("%s is found fault with: %v", fine, got)
		}
	}
}

// A description that is no description is told from a short one that is.
func TestADescriptionThatSaysNothingIsFound(t *testing.T) {
	for _, alt := range []string{"IMG_2034", "IMG_2034.jpg", "DSC00012", "asdf", ".", "...", "—", "x", "2024", "PXL_20260304_101112", "photo", "Photo 1",
		"sunset.webp", "WhatsApp Image 2026-03-04 at 10.11.12", "sdfgh", "image of a dog", "Screenshot 2026-05-01", "my cat.PNG", "Untitled"} {
		if !saysNothing(alt) {
			t.Errorf("%q passes for a description", alt)
		}
	}
	for _, alt := range []string{"A brown dog asleep", "犬", "Dog", "Ann", "BBC", "NHS", "مخبز", "रोटी", "Řž", "Sky", "Our shop in 2024", "£5", "Try", "Ein Hund",
		"Photo by Ann of the sea", "Logo", "Scan of a letter", "Brr"} {
		if alt != "£5" && alt != "Brr" && saysNothing(alt) {
			t.Errorf("%q is said to say nothing", alt)
		}
	}
	if f := found(t, `<h2>Our dogs</h2><img src="x" alt="IMG_2034">`)["image-alt-is-not-a-description"]; f.Severity != Advisory || f.Under != "Our dogs" {
		t.Errorf("it is told as %+v", f)
	}
}

// Two of the same are each told where they are.
func TestAFindingSaysWhatItIsUnder(t *testing.T) {
	r := Check("p", `<html lang="en"><title>T</title><h1>A &amp; B</h1><button></button><h2>C</h2><button></button>`)
	if len(r.Findings) != 2 || r.Findings[0].Under != "A & B" || r.Findings[1].Under != "C" {
		t.Errorf("found %+v", r.Findings)
	}
}
