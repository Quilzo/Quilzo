// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/memberdata"
)

const gymDraft = `{"name":"gym","title":"Gym","purpose":"Bookings.","app_data":[{"name":"bookings","title":"Bookings","seen_by":"nobody",
 "fields":[{"name":"day","label":"Day","kind":"date","required":true},
  {"name":"time","label":"Time","kind":"choice","choices":["Morning","Evening"]},
  {"name":"climbers","label":"How many of you","kind":"number","required":true}]}],
 "pages":[{"name":"book","body":{"title":"Book","members_only":true,"sections":[{"app_data":{"name":"bookings"}}]}}]}`

// "Sessions start at ten, noon and two, and no more than twenty fit": said of
// an app that asked for Morning or Evening, it could not be done.
func TestWhatAnAppAsksCanBeAskedDifferently(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	draft := func(raw string, have ...memberdata.Collection) (*Package, error) {
		p, _, err := ReadDraft(raw, kinds, "dana", "x", "m", time.Now(), Around{AppData: have})
		return p, err
	}
	base, err := draft(gymDraft)
	if err != nil {
		t.Fatal(err)
	}
	was := base.AppData[0]
	p, err := draft(`{"name":"times","title":"Times","purpose":"Six starts.","app_data":[{"name":"bookings",
	  "fields":[{"name":"time","label":"Starts at","kind":"choice","required":true,"choices":["10:00","12:00","14:00"]}],
	  "places":{"most":20,"per":["day","time"],"of":"climbers"}}]}`, was)
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	with, err := p.AppParts[0].With(was)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := with.Field("time")
	if f.Label != "Starts at" || !f.Required || len(f.Choices) != 3 || with.Places == nil || with.Places.Most != 20 {
		t.Errorf("%+v %+v", f, with.Places)
	}
	card, _ := p.appLines()
	for _, want := range []string{"“Time” is called “Starts at”", "offers 10:00, 12:00, 14:00 in place of Morning, Evening", "has to be answered",
		"there is room for 20, counted by climbers, for each day and time"} {
		if !strings.Contains(card[0].Text, want) {
			t.Errorf("whoever decides is not told %q:\n%s", want, card[0].Text)
		}
	}
	same := func(a, b memberdata.Collection) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	if out := p.AppParts[0].Without(with, nil); !same(out, was) {
		t.Errorf("taken out again it is\n%+v, and was\n%+v", out, was)
	}

	// Another feature changes the same thing after it: taken out and put
	// back together, in whatever order they are read, they come to the same.
	again, err := draft(`{"name":"late","title":"Late","purpose":"One more.","app_data":[{"name":"bookings",
	  "fields":[{"name":"time","kind":"choice","choices":["10:00","12:00","14:00","21:00"]}],"optional":["climbers"],
	  "places":{"most":12,"per":["day","time"]}}]}`, with)
	if err != nil {
		t.Fatal(err)
	}
	both, err := again.AppParts[0].With(with)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := both.Field("time"); !f.Required || f.Label != "Starts at" {
		t.Errorf("what was not said again was lost: %+v", f)
	}
	if f, _ := both.Field("climbers"); f.Required {
		t.Error("climbers still has to be answered")
	}
	parts := []AppPart{p.AppParts[0], again.AppParts[0]}
	for range 2 {
		if out := Apart(both, parts); !same(out, was) {
			t.Errorf("apart it is\n%+v, and was\n%+v", out, was)
		}
		if in, err := Together(was, parts); err != nil || !same(in, both) {
			t.Errorf("together it is\n%+v, and was\n%+v (%v)", in, both, err)
		}
		slices.Reverse(parts)
	}

	// Said again as it is, it is told what can change.
	if _, err := draft(`{"name":"no","title":"No","purpose":"No.","app_data":[{"name":"bookings","fields":[{"name":"day","label":"Day","kind":"date"}]}]}`, was); err == nil ||
		!strings.Contains(err.Error(), "the choices and required") {
		t.Errorf("%v", err)
	}
	// A limit by a choice that is not there is the model's to put right.
	if _, err := draft(`{"name":"no","title":"No","purpose":"No.","app_data":[{"name":"bookings","places":{"most":2,"per":["court"]}}]}`, was); err == nil ||
		!strings.Contains(err.Error(), "court") {
		t.Errorf("%v", err)
	}
}
