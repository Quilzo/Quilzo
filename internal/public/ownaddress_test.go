// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/store"
)

// A page called "board", "media" or "form" was never served: the mux sent its
// address on to the site's own, and a reader got "use POST". So a page is
// asked for at every address the site itself has, and at one under it: it is
// what is there, or OwnAddress says what is, and nothing in between.
func TestAPageIsAtItsOwnAddress(t *testing.T) {
	pages := map[string]any{"index": map[string]any{"title": "Home"}}
	for _, p := range (&Site{}).Patterns() {
		path := p.Pattern
		if _, after, ok := strings.Cut(path, " "); ok {
			path = after
		}
		path, _, _ = strings.Cut(path, "{")
		path = strings.Trim(path, "/")
		for _, n := range []string{path, path + "/rules"} {
			// The pages of a mailing list's own letters are single words
			// under newsletter/ and push/, which nobody gives a page.
			if store.ValidPageName(n) && !strings.HasPrefix(n, "newsletter/") && !strings.HasPrefix(n, "push/") {
				pages[n] = map[string]any{"title": "THE PAGE " + n}
			}
		}
	}
	for _, n := range []string{"board", "board/rules", "media/rules", "form", "ask", "ask/rules", "book/rules", "share", "notifications", "account"} {
		if pages[n] == nil {
			t.Fatalf("%q is not among the names tried: %v", n, slices.Sorted(maps.Keys(pages)))
		}
	}
	st := published(t, pages)
	for n := range pages {
		if n == "index" {
			continue
		}
		served := strings.Contains(get(st, "/"+n, nil).Body.String(), "THE PAGE "+n)
		if own := OwnAddress(n, false, false, false); served == (own != "") {
			t.Errorf("a page called %q: served %v, and the site's own is said to be %q", n, served, own)
		}
	}
	for _, name := range []string{"account", "account/recover", "notifications", "share"} {
		if OwnAddress(name, true, true, true) == "" {
			t.Errorf("nothing is said of a page called %q where the site has that itself", name)
		}
	}
	for _, name := range []string{"about", "blog/share", "accounts", "docs.v2"} {
		if own := OwnAddress(name, true, true, true); own != "" {
			t.Errorf("a page called %q is taken for %s", name, own)
		}
	}
}
