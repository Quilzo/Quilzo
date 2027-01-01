// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/section"
)

// A button that leads to a page that is not there.
//
// The menus were looked at before a publish and the buttons on the pages were
// not. Somebody took a page away, its line in the menu went with it, and the
// button on their first page that led to it stayed and was public: whoever
// pressed it read that there is nothing at that address.

// firstPageStays is why the first page cannot be taken away.
const firstPageStays = "The first page stays: it is what people see when they open your web app. Change what is on it, or make something else under Your web app."

// nowhere is one link that leads to no page: the page it is on, and where it
// says that it goes.
type nowhere struct{ Page, To string }

// inText is a link in the middle of what somebody wrote.
var inText = lazyre.New(`\]\((/[^)\s]*)\)`)

// ownAddresses are the addresses a web app answers at beside its pages: its
// calendar, its search, its pictures.
var ownAddresses = sync.OnceValue(func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, p := range public.New(nil, render.Layouts{}).Patterns() {
		mux.HandleFunc(p.Pattern, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
})

// leadNowhere is every link on these pages to a page that is not among them,
// once for each page it is on.
func leadNowhere(pages map[string]any) []nowhere {
	var out []nowhere
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		to := map[string]bool{}
		linksOn(pages[name], "", func(link string) {
			if at, is := missingPage(link, pages); is {
				to[at] = true
			}
		})
		for _, at := range slices.Sorted(maps.Keys(to)) {
			out = append(out, nowhere{Page: name, To: at})
		}
	}
	return out
}

// linksOn gives each link to somewhere in this web app in a part of a page.
func linksOn(v any, key string, each func(link string)) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			linksOn(x, k, each)
		}
	case []any:
		for _, x := range v {
			linksOn(x, key, each)
		}
	case string:
		if (key == "href" || strings.HasSuffix(key, "_href") || key == "link") && strings.HasPrefix(v, "/") {
			each(v)
			return
		}
		for _, m := range inText.FindAllStringSubmatch(v, -1) {
			each(m[1])
		}
	}
}

// missingPage is the page a link names when there is none, and false where
// there is something at its address.
func missingPage(link string, pages map[string]any) (string, bool) {
	u, err := url.Parse(link)
	if err != nil || u.Host != "" || u.Scheme != "" {
		return "", false
	}
	name := strings.Trim(u.Path, "/")
	if name == "" {
		name = "index"
	}
	if _, there := pages[name]; there {
		return "", false
	}
	r := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: u.Path}, Host: "localhost"}
	if _, pattern := ownAddresses().Handler(r); pattern != "/" {
		return "", false
	}
	return name, true
}

// leadHere says on which pages something still leads to the ones taken away.
func leadHere(names []string, pages map[string]any) string {
	var on []string
	for _, n := range leadNowhere(pages) {
		if slices.Contains(names, n.To) && !slices.Contains(on, "“"+calledIn(pages, n.Page)+"”") {
			on = append(on, "“"+calledIn(pages, n.Page)+"”")
		}
	}
	switch len(on) {
	case 0:
		return ""
	case 1:
		return " Something on " + on[0] + " still leads there. Change that before you put it online."
	}
	return " Something on " + strings.Join(on[:len(on)-1], ", ") + " and " + on[len(on)-1] + " still leads there. Change that before you put it online."
}

// sample is a part of a page that still says what it came with.
type sample struct{ Page, What string }

// samplesOn is every part on these pages that nobody has written their own
// words in yet. A part comes with an example, to show what goes where, and the
// example was published as it stood: "A sentence about it."
func samplesOn(pages map[string]any) []sample {
	var out []sample
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, s := range section.Samples(pages[name]) {
			out = append(out, sample{Page: name, What: s.What})
		}
	}
	return out
}
