// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/feature"
)

// halfOfIt leaves every second thing empty.
const halfOfIt = "somebody who writes half of it"

// whoWrites are people who make a web app: what it is called, what they say of
// it, and what they write into every blank. Each has a way with words that has
// gone wrong somewhere.
var whoWrites = []struct{ name, called, say, writes string }{
	{"nobody writes", "Momo House", "", ""},
	{"English", "Hart & Daughters' \"Bakery\"", "We bake bread, cakes and pies in Leeds", "Every day, from 7 to 5. Ask for Ana!"},
	{"Nepali", strings.TrimSpace(strings.Repeat("मोमो घर ", 10)), "हामी पोखरामा मोमो र थुक्पा बनाउँछौं। " + strings.Repeat("स्वादिष्ट खाना ", 60), "हामी बिहान ७ देखि बेलुका ५ सम्म खुला छौं। " + strings.Repeat("सबैलाई स्वागत छ। ", 60)},
	{"Arabic", "بيت المومو", "نبيع الخبز والكعك في دبي", "نفتح كل يوم من الساعة ٧ صباحًا حتى ٥ مساءً. أهلاً وسهلاً!"},
	{"Chinese", "饺子馆", "我们在北京卖饺子和面条", "每天早上七点到下午五点营业。欢迎光临！" + strings.Repeat("我们的饺子是手工做的", 40)},
	{"marks", `<b>Tom</b> & "Jerry's" {{ bar }}`, `<script>alert("say")</script> {% for x in y %}`,
		`</textarea><script>alert("hi")</script> "quoted" 'single' & <b>bold</b> {{ page.title }} {% if x %} $& $1 \n %s %d 100% [link](javascript:alert(1))`},
	{"one long word", strings.Repeat("Aa", 40), strings.Repeat("longword", 100), strings.Repeat("Donaudampfschifffahrtsgesellschaft", 30)},
	{halfOfIt, "The Corner", "We mend shoes", "On the corner. Ring twice."},
	{"lines, tabs and what Word puts between them", "Tea", "First\r\nsecond\tthird", "First line\r\nsecond line\twith a tab\vand a soft line\u0000 [[not a blank]] \u202Ebackwards"},
}

var (
	emptyHeading = regexp.MustCompile(`(?s)<(h[1-6]|li|td|th|p|figcaption|dt|dd|button)\b[^>]*>\s*</(?:h[1-6]|li|td|th|p|figcaption|dt|dd|button)>`)
	emptyLink    = regexp.MustCompile(`(?s)<a\b[^>]*>\s*</a>`)
	goesNowhere  = regexp.MustCompile(`href="(?:tel:|mailto:|#|)"`)
	boxScript    = regexp.MustCompile(`(?s)<script type="application/json" id="qz-box">.*?</script>\s*<script>.*?</script>`)
	tagsGotIn    = regexp.MustCompile(`<script>alert|<b>Tom|<b>bold|="javascript:`)
)

// From the first screen to a published web app, for each beginning and each
// way people have with words; each takes the place of the one before, in one
// studio, as somebody does who tries them all.
func TestEveryBeginningForEverybodyWhoWrites(t *testing.T) {
	if testing.Short() {
		t.Skip("it makes every beginning in every language")
	}
	for _, k := range feature.SiteKinds() {
		if k.Name == "app" {
			continue
		}
		t.Run(k.Name, func(t *testing.T) {
			r := insideStudio(t, t.TempDir())
			visitor := newTab(t, r.ready.Site)
			for _, who := range whoWrites {
				code, at, page := r.press("/build", url.Values{"kind": {k.Name}, "name": {who.called}, "say": {who.say}, "replace": {"1"}})
				if code != http.StatusOK || !isMade(at) {
					t.Errorf("%s: it is not made: %d %s %.400s", who.name, code, at, wordsIn(page))
					continue
				}
				given := url.Values{}
				if who.writes != "" {
					on := map[string]url.Values{}
					for i, q := range r.questions() {
						if i%2 == 1 && who.name == halfOfIt {
							continue
						}
						if on[q[0]] == nil {
							on[q[0]] = url.Values{"page": {q[0]}, "do": {"fill"}}
						}
						on[q[0]].Add("asks", q[1])
						on[q[0]].Add("value", who.writes)
					}
					if len(on) < 2 {
						t.Errorf("%s: only %d pages ask for anything", who.name, len(on))
					}
					for page, form := range on {
						if !r.sends("/change", form) {
							t.Errorf("%s: %q is not taken on %s", who.name, form["asks"], page)
						}
					}
					given = url.Values{"value0": {who.called}, "value1": {"hello@example.org"}}
				}
				if code, said := r.publish(given); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
					// What is found is read and published all the same, and
					// nothing was lost of what was written.
					if _, _, again := r.get("/review"); !strings.Contains(again, `name="reason"`) {
						t.Errorf("%s: it is not published: %d %.500s", who.name, code, said)
						continue
					}
					t.Logf("%s: asked once more: %.400s", who.name, said)
					if code, said := r.publish(url.Values{"reason": {"The owner read what was found and chose to publish"}}); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
						t.Errorf("%s: it is not published the second time: %d %.500s", who.name, code, said)
						continue
					}
				}
				visitor.readsAll(who.name)
			}
			r.end(t)
		})
	}
}

// readsAll has a visitor open everything the site leads to, from its first
// page, and look for what nobody should read.
func (b *tab) readsAll(who string) {
	b.t.Helper()
	seen, todo := map[string]bool{}, []string{"/"}
	from := map[string]string{}
	for len(todo) > 0 && len(seen) < 120 {
		at := todo[0]
		todo = todo[1:]
		if seen[at] {
			continue
		}
		seen[at] = true
		code, _, page := b.get(at)
		if code != http.StatusOK && code != http.StatusForbidden {
			b.t.Errorf("%s: %s leads to %s, which answers %d", who, from[at], at, code)
			continue
		}
		if !strings.Contains(page, "<html") {
			continue
		}
		page = boxScript.ReplaceAllString(page, " ")
		said := func(what, found string) {
			i := strings.Index(page, found)
			b.t.Errorf("%s: %s %s: …%s…", who, at, what, strings.Join(strings.Fields(page[max(0, i-160):min(len(page), i+len(found)+60)]), " "))
		}
		for what, found := range map[string]string{
			"has a blank left": "[[", "has a mark of a program": "&lt;no value&gt;", "did not draw": "render error",
		} {
			if strings.Contains(page, found) {
				said(what, found)
			}
		}
		for what, re := range map[string]*regexp.Regexp{"has an empty place": emptyHeading, "has a link of no words": emptyLink,
			"has a link that goes nowhere": goesNowhere, "has somebody's marks in it": tagsGotIn} {
			for _, m := range re.FindAllString(page, 2) {
				if m == "<td></td>" && who == halfOfIt {
					continue // a price that was written, of a dish that was not
				}
				said(what, m)
			}
		}
		for _, m := range leadsTo.FindAllStringSubmatch(page, -1) {
			if to := html.UnescapeString(m[1]); !seen[to] {
				from[to] = at
				todo = append(todo, to)
			}
		}
	}
	if len(seen) < 6 {
		b.t.Errorf("%s: a visitor finds only %d addresses", who, len(seen))
	}
}

// What somebody wrote beside Publish is there still when it was not published:
// something had changed in another window, and every box came back empty.
func TestWhatWasWrittenStaysWhenItIsNotPublished(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	_, _, page := r.get("/review")
	old := shownNow.FindStringSubmatch(page)[1]
	whats := leftOpen.FindAllStringSubmatch(page, -1)
	if len(whats) != 2 {
		t.Fatalf("%d things are asked", len(whats))
	}
	// Another window changes the heading, which moves no blank.
	if code, _, _ := r.press("/change", url.Values{"page": {"visit"}, "do": {"words"}, "path": {"title"}, "value": {"Come by"}}); code != http.StatusOK {
		t.Fatal(code)
	}
	form := url.Values{"shown": {old}, "value0": {"Buff momo & <chutney>"}, "value1": {"momo@example.org"}}
	for _, w := range whats {
		form.Add("what", html.UnescapeString(w[1]))
	}
	code, _, page := r.press("/publish", form)
	if code != http.StatusConflict || !strings.Contains(wordsIn(page), "omething changed while this page was open") {
		t.Errorf("%d %.300s", code, wordsIn(page))
	}
	for _, want := range []string{`value="Buff momo &amp; &lt;chutney&gt;"`, `value="momo@example.org"`} {
		if !strings.Contains(page, want) {
			t.Errorf("%s is gone", want)
		}
	}
	if code, said := r.publish(url.Values{"value0": {"Buff momo & <chutney>"}}); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.300s", code, said)
	}
	r.end(t)
}

// Two pages made by hand, one written on and one not, and published: each is
// asked about by its name, and nobody reads that something is to be written.
func TestAPageNobodyWroteOnSaysNothingStrange(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.press("/pages/new", url.Values{"title": {"Our story"}, "menu": {"1"}})
	r.press("/pages/new", url.Values{"title": {"Our [[best]] “day”"}, "menu": {"1"}})
	asked := 0
	for _, q := range r.questions() {
		if strings.Contains(q[1], "“Our story”") {
			if !r.answers(q, "We began in a garage.") {
				t.Errorf("%q cannot be answered", q[1])
			}
			asked++
		}
		if strings.Contains(q[1], "“Our best day”") {
			asked++
		}
	}
	if asked != 2 {
		t.Errorf("of the two new pages %d are asked about: %v", asked, r.questions())
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Fatalf("%d %.400s", code, said)
	}
	visitor := newTab(t, r.ready.Site)
	if _, _, page := visitor.get("/our-story"); !strings.Contains(wordsIn(page), "We began in a garage.") {
		t.Errorf("what was written is not there: %.300s", wordsIn(page))
	}
	if _, _, page := visitor.get("/our-best-day"); strings.Contains(page, "what the page") || !strings.Contains(wordsIn(page), "Coming soon.") {
		t.Errorf("a page nobody wrote on: %.300s", wordsIn(page))
	}
	r.end(t)
}
