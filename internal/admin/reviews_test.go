// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/site"
)

func reviewsOver(a *rated.Answers, all ...rated.Entry) *ReviewHooks {
	return &ReviewHooks{
		Now: func() (ReviewsNow, error) {
			return ReviewsNow{All: all, Sum: rated.Sum(all, ""), Answers: *a}, nil
		},
		Answer: func(id string, words, hidden *string, _ Actor) error {
			next, err := a.With(id, func(one *rated.Answer) error {
				if words != nil {
					one.Words = *words
				}
				if hidden != nil {
					one.Hidden = *hidden
				}
				return nil
			})
			if err == nil {
				*a = next
			}
			return err
		},
	}
}

func aReview(about string, stars int, words string) rated.Entry {
	return rated.Entry{ID: rated.ID(about), What: "Haircut", Day: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Said: &rated.Said{Stars: stars, Words: words, Name: "Ann"}}
}

func TestReviewsScreen(t *testing.T) {
	srv, token := setup(t)
	answers := rated.Answers{}
	bad := aReview("a", 2, "It was <b>late</b>.")
	srv.Reviews = reviewsOver(&answers, bad, aReview("b", 5, "Lovely."))
	page := get(t, srv, "/reviews", token).Body.String()
	for _, want := range []string{"3.5 out of 5, from 2 customers", "It was &lt;b&gt;late&lt;/b&gt;.", "One unhappy customer has no answer", "Nobody is being asked", "2 stars"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	// The way to show them is said until a page does.
	const hint = "Put a <strong>reviews</strong> section on a page"
	if !strings.Contains(page, hint) {
		t.Error("nothing says how to show them on a page")
	}
	c, err := site.SaveDraft(srv.Store, map[string]any{"index": map[string]any{"title": "Home", "sections": []any{map[string]any{"reviews": map[string]any{"title": "What people say"}}}}}, "live", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef(site.RefLive, c); err != nil {
		t.Fatal(err)
	}
	if page := get(t, srv, "/reviews", token).Body.String(); strings.Contains(page, hint) || !strings.Contains(page, "3.5 out of 5") {
		t.Error("a page shows them already, and the screen still says to put them on one")
	}
	do := func(v url.Values) *url.URL {
		t.Helper()
		v.Set("id", bad.ID)
		res := postForm(t, srv, "/reviews/do", token, v.Encode())
		if res.Code != http.StatusSeeOther {
			t.Fatalf("%v: %d", v, res.Code)
		}
		at, _ := url.Parse(res.Header().Get("Location"))
		return at
	}
	do(url.Values{"do": {"answer"}, "words": {" We are sorry. "}})
	do(url.Values{"do": {"hide"}, "because": {"abuse"}})
	if got := answers[bad.ID]; got.Words != "We are sorry." || got.Hidden != "abuse" {
		t.Errorf("kept %+v", got)
	}
	if page := get(t, srv, "/reviews", token).Body.String(); !strings.Contains(page, "because they were abusive") || !strings.Contains(page, "3.5 out of 5") {
		t.Error("the screen does not say the words are off, or the stars went with them")
	}
	if at := do(url.Values{"do": {"hide"}}); at.Query().Get("e") == "" {
		t.Error("taken off for no reason")
	}
	do(url.Values{"do": {"show"}})
	if answers[bad.ID].Hidden != "" {
		t.Error("the words are not back")
	}
	// Too long to keep, it is there to put right.
	long := strings.Repeat("x", rated.MaxAnswer+1)
	res := postForm(t, srv, "/reviews/do", token, url.Values{"do": {"answer"}, "id": {bad.ID}, "words": {long}}.Encode())
	if !strings.Contains(res.Body.String(), long) || !strings.Contains(res.Body.String(), "at most") {
		t.Errorf("an answer that is too long: %d", res.Code)
	}
	if res := postForm(t, srv, "/reviews/do", token, "do=else"); res.Code != http.StatusBadRequest {
		t.Errorf("an action there is none of: %d", res.Code)
	}
}
