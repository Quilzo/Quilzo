// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package whatnext

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/found"
)

func ids(all []Step) string {
	var out []string
	for _, s := range all {
		out = append(out, s.ID)
	}
	return strings.Join(out, " ")
}

func TestOneForEachThing(t *testing.T) {
	quiet := []analytics.Day{{Visitors: 200}}
	acts := map[string]any{"title": "Home", "form": "ask"}
	for name, c := range map[string]struct {
		f    Facts
		want string
		says string
	}{
		"all is well":          {Facts{Days: quiet}, "", ""},
		"somebody waits":       {Facts{Days: quiet, Waiting: 1, Longest: 50 * time.Hour}, "waiting", "One has waited a day or more, the longest 2 days."},
		"people wait":          {Facts{Days: quiet, Waiting: 3, Longest: 9 * 24 * time.Hour}, "waiting", "3 have waited a day or more, the longest 9 days."},
		"a poor review":        {Facts{Days: quiet, Unanswered: 1}, "reviews", "1 review of three stars or fewer is without"},
		"something stands out": {Facts{Days: quiet, Points: []found.Point{{ID: "own", Title: "O"}, {ID: "act", Title: "A"}, {ID: "listed", Done: true}}}, "found:act found:own", ""},
		"an address that is gone": {Facts{Days: []analytics.Day{{Visitors: 100, Missing: map[string]int{"/menu": 3}}, {Visitors: 100, Missing: map[string]int{"/menu": 2, "/a": 1}}}},
			"missing:/menu", "asked for it 5 times"},
		"a gone address few ask for": {Facts{Days: []analytics.Day{{Visitors: 200, Missing: map[string]int{"/menu": 4}}}}, "", ""},
		"a search":                   {Facts{Days: []analytics.Day{{Visitors: 200, NoResults: map[string]int{"gluten free": 3}}}}, "search:gluten free", "searched for 3 times"},
		"a page that leads nowhere": {Facts{Site: found.Site{Index: "index", Pages: map[string]any{"index": map[string]any{}, "story": map[string]any{}, "ask": acts, "prices": map[string]any{"cta_href": "/ask"}}},
			Days: []analytics.Day{{Visitors: 200, Pages: map[string]analytics.Page{"/": {Views: 900}, "/gone": {Views: 300}, "/prices": {Views: 90}, "/story": {Views: 60}}}}}, "leads:story", "read 60 times"},
		"bookings and no letters": {Facts{Days: []analytics.Day{acted(200, "booked", map[string]int{"maps": 3}, nil)}}, "letters", "3 visitors booked"},
		"letters that do not ask": {Facts{Letters: true, Days: []analytics.Day{acted(200, "booked", map[string]int{"maps": 3}, nil)}}, "asks", "nobody was asked"},
		"a place worth more": {Facts{Letters: true, Asks: true, Days: []analytics.Day{acted(240, "booked", map[string]int{"maps": 8, "search": 4}, map[string]int{"maps": 40, "search": 200})}},
			"more:maps", "Of 40 who came from " + analytics.SourceTitle("maps") + ", 8 booked"},
		"nobody says from where": {Facts{Letters: true, Asks: true, Days: []analytics.Day{acted(240, "wrote", map[string]int{analytics.FromNowhere: 9, "search": 2}, map[string]int{analytics.FromNowhere: 100, "search": 90})}},
			"apart", "9 of the 11"},
		"too few to say":              {Facts{Days: []analytics.Day{{Visitors: 7}}}, "first", "7 visits in four weeks is too few"},
		"too few, and links are made": {Facts{Links: 1}, "", ""},
	} {
		all := All(c.f)
		if ids(all) != c.want {
			t.Errorf("%s: %q, want %q", name, ids(all), c.want)
			continue
		}
		if len(all) > 0 {
			if all[0].Where == "" || all[0].Button == "" || !strings.Contains(all[0].Why, c.says) {
				t.Errorf("%s: %+v", name, all[0])
			}
		}
	}
	// Whoever waits comes before anything else.
	if all := All(Facts{Waiting: 1, Unanswered: 1, Points: []found.Point{{ID: "online"}, {ID: "business"}}}); ids(all) != "waiting found:online reviews found:business first" {
		t.Errorf("the order is %s", ids(all))
	}
}

// Every point Get found can name is one a week can suggest: getting on the map
// was asked for under another name here, and never was.
func TestEveryPointToBeFoundCanBeSuggested(t *testing.T) {
	src, err := os.ReadFile("../found/found.go")
	if err != nil {
		t.Fatal(err)
	}
	names := regexp.MustCompile(`Point\{ID: "([a-z]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(names) < 12 {
		t.Fatalf("%d points are read from Get found, and it has twelve", len(names))
	}
	for _, m := range names {
		if got := ids(All(Facts{Days: []analytics.Day{{Visitors: 200}}, Points: []found.Point{{ID: m[1], Title: "T"}}})); got != "found:"+m[1] {
			t.Errorf("with %q to do, the week suggests %q", m[1], got)
		}
	}
}

func acted(visitors int, goal string, by, from map[string]int) analytics.Day {
	return analytics.Day{Visitors: visitors, Sources: from, Acted: map[string]map[string]int{goal: by, "did": by}}
}

// This week's stays this week's when another is asked for more often, one that
// is not for them makes room for the next, and what a robot tried is no advice.
func TestAnotherOvertakesAndThisWeeksStays(t *testing.T) {
	mon := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	f := Facts{Days: []analytics.Day{{Visitors: 200, Missing: map[string]int{"/menu": 6, "/old": 5, analytics.Other: 900}}}}
	now, k := Kept{}.Of(f, mon)
	if now.Step == nil || now.Step.ID != "missing:/menu" {
		t.Fatalf("%+v", now)
	}
	f.Days[0].Missing["/old"] = 7
	if now, k = k.Of(f, mon.AddDate(0, 0, 1)); now.Step == nil || now.Step.ID != "missing:/menu" {
		t.Errorf("overtaken, it says %+v", now)
	}
	k, err := k.Without("missing:/menu", mon)
	if err != nil {
		t.Fatal(err)
	}
	if now, k = k.Of(f, mon.AddDate(0, 0, 1)); now.Step == nil || now.Step.ID != "missing:/old" {
		t.Errorf("the next one is %+v", now)
	}
	delete(f.Days[0].Missing, "/old")
	if now, _ = k.Of(f, mon.AddDate(0, 0, 2)); !now.Done {
		t.Errorf("mended, it says %+v", now)
	}
}

func TestOneAWeek(t *testing.T) {
	mon := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	f := Facts{Waiting: 1, Longest: 30 * time.Hour, Unanswered: 2, Days: []analytics.Day{{Visitors: 200}}}
	now, k := Kept{}.Of(f, mon)
	if now.Step == nil || now.Step.ID != "waiting" || k.Week != "2026-W53" {
		t.Fatalf("%+v %+v", now, k)
	}
	b, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	if k, err = Parse(b); err != nil {
		t.Fatal(err)
	}
	// The same all week, with the figures as they are now.
	f.Waiting = 4
	if now, k = k.Of(f, mon.AddDate(0, 0, 3)); now.Step == nil || now.Step.Title != "Answer 4 people who wrote to you" {
		t.Errorf("on Thursday: %+v", now)
	}
	// Done, and not another at once.
	f.Waiting = 0
	if now, k = k.Of(f, mon.AddDate(0, 0, 4)); !now.Done || now.Step != nil || !strings.Contains(now.Says, "Monday") {
		t.Errorf("once done: %+v", now)
	}
	if now, k = k.Of(f, mon.AddDate(0, 0, 7)); now.Step == nil || now.Step.ID != "reviews" {
		t.Errorf("the next Monday: %+v", now)
	}
	// Not for them: the next one takes its place, and it is left alone for
	// three months.
	if _, err := k.Without("waiting", mon); err != ErrNone {
		t.Errorf("one that is not this week's: %v", err)
	}
	at := mon.AddDate(0, 0, 8)
	if k, err = k.Without("reviews", at); err != nil {
		t.Fatal(err)
	}
	if now, k = k.Of(f, at); now.Step != nil || now.Done || now.Says == "" {
		t.Errorf("with nothing left: %+v", now)
	}
	if now, _ = k.Of(f, at.AddDate(0, 0, 80)); now.Step != nil {
		t.Errorf("after 80 days: %+v", now)
	}
	if now, _ = k.Of(f, at.AddDate(0, 0, 97)); now.Step == nil || now.Step.ID != "reviews" {
		t.Errorf("after 97 days: %+v", now)
	}
}
