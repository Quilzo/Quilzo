// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/rated"
)

// From the visit to the page: somebody comes, is asked by letter, says how it
// was on the site, and the next visitor reads it with the owner's answer.
func TestACustomerSaysHowItWas(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"words": map[string]any{"title": "What they say", "description": "What customers say of us.",
		"sections": []any{map[string]any{"reviews": map[string]any{"title": "What they say"}}}}})
	if err := setMail(root, goodMail, mailOwner); err != nil {
		t.Fatal(err)
	}
	dana := asAdmin("dana")
	if err := turnLetters(root, true, dana); err != nil {
		t.Fatal(err)
	}
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	defer func() { deliverMail = old }()

	p, err := newPostman(root)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().Add(-24 * time.Hour)
	about := letters.About{ID: "20261213-000000000001", What: "Haircut", Of: "service:cut", Made: day, Start: day, End: day, Email: "Ann@example.com", Name: "Ann"}
	if err := p.send(letters.Thanks, about, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, link, ok := strings.Cut(got[0].Body, "Say how it was: https://harts.example")
	if !ok {
		t.Fatalf("no link:\n%s", got[0].Body)
	}
	link, _, _ = strings.Cut(link, "\n")

	site := siteAsServed(t, root)
	ask := func(method, at string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://harts.example"+at, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		res := httptest.NewRecorder()
		site.ServeHTTP(res, r)
		return res
	}
	// Drawn for this one asker: everybody else's is drawn once a second.
	drawn := 0
	thePage := func() string { drawn++; return ask("GET", fmt.Sprint("/words?n=", drawn), nil).Body.String() }
	if strings.Contains(thePage(), "out of 5") {
		t.Error("something is shown where nobody said anything")
	}
	res := ask("GET", link, nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "Haircut") || res.Header().Get("Referrer-Policy") != "no-referrer" || res.Header().Get("X-Robots-Tag") != "noindex" || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the page the link opens: %d %v", res.Code, res.Header())
	}
	if res := ask("GET", link+"x", nil); res.Code != http.StatusNotFound {
		t.Errorf("a link that is not whole: %d", res.Code)
	}
	if res := ask("POST", link, url.Values{"words": {"<script>alert(1)</script>"}}); res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "&lt;script&gt;") || strings.Contains(res.Body.String(), "<script>alert") {
		t.Errorf("without stars: %d", res.Code)
	}
	if res := ask("POST", link, url.Values{"stars": {"2"}, "words": {"It took <i>two</i> hours."}, "name": {"Ann"}}); res.Code != 200 || !strings.Contains(res.Body.String(), "Thank you") {
		t.Fatalf("saying it: %d", res.Code)
	}
	page := thePage()
	if !strings.Contains(page, "2.0 out of 5") || !strings.Contains(page, "It took &lt;i&gt;two&lt;/i&gt; hours.") || strings.Contains(page, "example.com") {
		t.Errorf("what was said is not on the page as it was said:\n%s", around(page, "out of 5"))
	}

	all, _ := saidStore(root).All()
	words, why, none := "We are sorry, Ann. We have hired somebody.", "abuse", ""
	reader := human("rae")
	reader.Role = "author"
	if err := answerReview(root, all[0].ID, &words, nil, reader); err == nil {
		t.Error("somebody who may not publish answered")
	}
	job := asAdmin("dana")
	job.Actor = "agent/helper"
	if err := answerReview(root, all[0].ID, &words, nil, job); err == nil {
		t.Error("a job answered")
	}
	if err := answerReview(root, all[0].ID[:8], &words, nil, dana); err != nil {
		t.Fatal(err)
	}
	if err := answerReview(root, all[0].ID, nil, &why, dana); err != nil {
		t.Fatal(err)
	}
	page = thePage()
	if !strings.Contains(page, "We have hired somebody.") || strings.Contains(page, "two") || !strings.Contains(page, "2.0 out of 5") {
		t.Errorf("the answer is not there, or the words are, or the stars went with them:\n%s", around(page, "out of 5"))
	}
	if err := answerReview(root, all[0].ID, nil, &none, dana); err != nil {
		t.Fatal(err)
	}
	// Machines read the same.
	if md := ask("GET", "/words.md", nil).Body.String(); !strings.Contains(md, "2 out of 5, Ann, Haircut") || !strings.Contains(md, "We have hired somebody.") {
		t.Errorf("the plain copy:\n%s", md)
	}
	// Told to the owner's side by name, and never what was said.
	evs, _, err := adminEvents(root).Read(0, 10)
	if err != nil || len(evs) != 1 || evs[0].Type != event.ReviewLeft || evs[0].Subject != "cut" || evs[0].Ref != all[0].ID {
		t.Errorf("events: %+v %v", evs, err)
	}

	if res := ask("POST", link, url.Values{"do": {"back"}}); res.Code != 200 || strings.Contains(thePage(), "out of 5") {
		t.Errorf("taken back: %d", res.Code)
	}
	// Written down as not having come, they say nothing of it, and a mail
	// program's own button still stops the asking.
	if err := saidStore(root).Shut(about.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, res := range []*httptest.ResponseRecorder{ask("GET", link, nil), ask("POST", link, url.Values{"stars": {"1"}})} {
		if res.Code != 200 || !strings.Contains(res.Body.String(), "This visit is not asked about") || strings.Contains(thePage(), "out of 5") {
			t.Errorf("somebody who did not come: %d", res.Code)
		}
	}
	if res := ask("POST", link+"?stop", url.Values{"List-Unsubscribe": {"One-Click"}}); res.Code != 200 || !p.stopped("ann@example.com") || p.stopped("ben@example.com") {
		t.Errorf("stopped: %d", res.Code)
	}
	raw, _ := os.ReadFile(auditPath(root))
	if log := strings.ToLower(string(raw)); strings.Contains(log, "ann@example.com") || strings.Contains(log, "two") || !strings.Contains(log, "review.left") || !strings.Contains(log, "review.answered") {
		t.Error("the record says who or what, or not that it happened")
	}
	// Nothing the site keeps says who.
	_ = filepath.WalkDir(saidStore(root).Dir, func(path string, d os.DirEntry, _ error) error {
		if b, err := os.ReadFile(path); err == nil && strings.Contains(strings.ToLower(string(b)), "example.com") {
			t.Errorf("%s holds an address", path)
		}
		return nil
	})
	if a, err := loadReviewAnswers(root); err != nil || a[rated.ID(about.ID)].Words != words {
		t.Errorf("the answer: %v %v", a, err)
	}
}

// around is what a page says about something, for a failure to show.
func around(page, what string) string {
	i := strings.Index(page, what)
	if i < 0 {
		return "(nothing with " + what + ")"
	}
	return page[max(0, i-200):min(len(page), i+900)]
}
