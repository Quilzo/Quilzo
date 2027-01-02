// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/feature"
)

// A link to a page that is not there is found wherever it stands on a page, and
// what a web app answers at by itself is no such page.
func TestALinkToNoPageIsFound(t *testing.T) {
	pages := map[string]any{
		"index": map[string]any{"title": "Home", "hero": map[string]any{"cta": map[string]any{"href": "/visit#when"}, "image": "/media/nothing"},
			"sections": []any{
				map[string]any{"kind": "cta", "href": "/about", "second_href": "/", "other_href": "/Visit/"},
				map[string]any{"kind": "text", "body": "See [our prices](/prices?x=1) or [us](/about), or /nowhere said in words."},
				map[string]any{"kind": "links", "items": []any{map[string]any{"link": "https://example.com/gone"}, map[string]any{"href": "tel:123"}, map[string]any{"href": "#top"}, map[string]any{"href": "//example.com/x"}}},
			}},
		"about":   map[string]any{"title": "About", "cta": map[string]any{"href": "/search?q=tea"}, "more": []any{map[string]any{"href": "/book/table.ics"}, map[string]any{"href": "/media/abc"}, map[string]any{"href": "/events.ics"}}},
		"ne/home": map[string]any{"title": "घर", "cta": map[string]any{"href": "/ne/home"}, "b": map[string]any{"href": "/ne/%E0%A4%98%E0%A4%B0"}},
	}
	want := []nowhere{{"", "index", "visit"}, {"", "index", "Visit"}, {"our prices", "index", "prices"}, {"", "ne/home", "ne/घर"}}
	srv, _ := atTheDesk(t)
	if got := leadNowhere(pages); !reflect.DeepEqual(got, want) {
		t.Errorf("found %v, want %v", got, want)
	}
	if said := srv.leadHere([]string{"visit", "prices"}, pages); !strings.HasSuffix(said, "Something on “The first page” still leads there. Change that before you put it online.") {
		t.Errorf("it says %q", said)
	}
	if said := srv.leadHere([]string{"old"}, pages); said != "" {
		t.Errorf("it says %q", said)
	}
}

// No beginning has one.
func TestNoBeginningLeadsNowhere(t *testing.T) {
	for _, kind := range feature.SiteKinds() {
		pkg, err := feature.BuildSite(feature.SiteBrief{Kind: kind.Name, Name: "Momo House", PagesOnly: true}, "me", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		pages := map[string]any{}
		for _, pg := range pkg.Pages {
			pages[pg.Name] = pg.Body
		}
		if got := leadNowhere(pages); len(pages) == 0 || len(got) > 0 {
			t.Errorf("%s: %v", kind.Name, got)
		}
	}
}
