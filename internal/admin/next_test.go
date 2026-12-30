// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/whatnext"
)

func TestTodaySaysTheOneThingToDo(t *testing.T) {
	srv, token := setup(t)
	now := whatnext.Now{Step: &whatnext.Step{ID: "search:oats", Title: "Say something about “oats & <b>”", Why: "Searched 9 times.", Where: "/analytics", Button: "Open Analytics", Ask: "Add “oats”"}}
	var left string
	srv.Next = &NextHooks{Now: func() (whatnext.Now, error) { return now, nil },
		Not: func(id string, _ Actor) error {
			if id != now.Step.ID {
				return whatnext.ErrNone
			}
			left = id
			return nil
		}}
	page := get(t, srv, "/today", token).Body.String()
	whole(t, page)
	for _, want := range []string{"This week</h2>", "oats &amp; &lt;b&gt;", "Searched 9 times.", `href="/analytics">Open Analytics`, `href="/assist?asked=Add%20%E2%80%9Coats%E2%80%9D"`, "Not for us"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on Today", want)
		}
	}
	if res := postForm(t, srv, "/today/not", token, "id=search%3Aoats"); left != "search:oats" || !strings.HasPrefix(res.Header().Get("Location"), "/today?m=Left") {
		t.Errorf("left out %q, sent to %q", left, res.Header().Get("Location"))
	}
	if res := postForm(t, srv, "/today/not", token, "id=other"); !strings.Contains(res.Header().Get("Location"), "not+this+week") {
		t.Errorf("one that is not this week's: %q", res.Header().Get("Location"))
	}
	now = whatnext.Now{Done: true, Says: "This week’s is done."}
	if page := get(t, srv, "/today", token).Body.String(); !strings.Contains(page, "This week’s is done.") || strings.Contains(page, "Not for us") {
		t.Error("a week that is done is not said so")
	}
	srv.Next = nil
	if page := get(t, srv, "/today", token).Body.String(); strings.Contains(page, "This week</h2>") {
		t.Error("a store that has none shows an empty one")
	}
}
