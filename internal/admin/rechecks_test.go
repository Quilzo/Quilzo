// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/decide"
)

// recheckRig is the deciders' screen with the decider ticket and one
// re-check of it waiting, kept in memory.
type recheckRig struct {
	rs       []decide.Recheck
	opened   int
	answered []string
	right    bool
	given    map[string]string
}

func (rr *recheckRig) wire(d *Deciders) {
	d.Rechecks = func(string) ([]decide.Recheck, error) { return rr.rs, nil }
	d.OpenRecheck = func(_, id string) (decide.Recheck, error) {
		for i := range rr.rs {
			if rr.rs[i].ID == id {
				rr.opened++
				return rr.rs[i], nil
			}
		}
		return decide.Recheck{}, errors.New("no such re-check")
	}
	d.AnswerRecheck = func(_, id, by string, right bool, given map[string]string) error {
		rr.answered = append(rr.answered, id+" by "+by)
		rr.right, rr.given = right, given
		return nil
	}
}

func recheckScreen(t *testing.T) (*Server, string, *recheckRig) {
	t.Helper()
	srv, token := setup(t)
	d, set := decidersRig()
	set.Deciders = []decide.Decider{{Name: "ticket", Title: "Ticket triage", Questions: []decide.Question{
		{Name: "queue", Ask: "Which team?", Kind: decide.Choice, Options: []string{"billing", "returns"}},
		{Name: "due", Ask: "When is it due?", Kind: decide.Date}}}}
	rr := &recheckRig{rs: []decide.Recheck{{ID: "a1b2c3", At: time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC),
		Model: "model-a", Route: "main", State: json.RawMessage(`{"body": "<script>x</script> refund"}`),
		Answers: []decide.Answer{{Question: "queue", Value: "returns", Confidence: 0.97},
			{Question: "due", Value: "2026-12-31", Confidence: 0.9}}}}}
	rr.wire(d)
	d.Standing = func(decide.Decider) decide.Standing {
		return decide.Standing{Answering: "model-a (route main)", Alone: true, Held: true,
			Rechecks: decide.RecheckView{Waiting: 1}}
	}
	srv.Deciders = d
	return srv, token, rr
}

// A publisher sees what is waiting, opens one with the state it was about,
// is asked about each answer in its shape, filled in with what it decided,
// and records what they found.
func TestADeciderIsRecheckedOnTheScreen(t *testing.T) {
	srv, token, rr := recheckScreen(t)
	if page := get(t, srv, "/decisions/ticket", token).Body.String(); !strings.Contains(page,
		`<a href="/decisions/ticket/rechecks">Re-checks</a>: 1 waiting`) {
		t.Error("a decider's page does not offer its re-checks")
	}
	list := get(t, srv, "/decisions/ticket/rechecks", token)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `href="/decisions/ticket/rechecks/a1b2c3"`) ||
		!strings.Contains(list.Body.String(), "5% of the asks") || !strings.Contains(list.Body.String(), "after 30 days") {
		t.Fatalf("the re-checks list: %d\n%s", list.Code, list.Body.String())
	}
	one := get(t, srv, "/decisions/ticket/rechecks/a1b2c3", token)
	body := one.Body.String()
	if one.Code != http.StatusOK || rr.opened != 1 {
		t.Fatalf("opening a re-check: %d, opened %d times", one.Code, rr.opened)
	}
	if strings.Contains(body, "<script>x</script>") || !strings.Contains(body, "&lt;script&gt;x&lt;/script&gt; refund") {
		t.Error("the state is not shown, or is shown unescaped")
	}
	for _, want := range []string{`value="returns" required checked`, `type="date" name="a.due" value="2026-12-31"`,
		`name="verdict" value="right"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the re-check form has no %q", want)
		}
	}
	for path, page := range map[string]string{"rechecks": list.Body.String(), "recheck": body} {
		for _, f := range a11y.Check(path, page).Findings {
			if f.Severity == a11y.Blocking {
				t.Errorf("%s: %s (%s) — %s", path, f.Rule, f.Criterion, f.Detail)
			}
		}
	}

	w := decideForm(t, srv, "/decisions/ticket/rechecks/a1b2c3", token,
		url.Values{"a.queue": {"billing"}, "a.due": {"2026-12-31"}})
	if w.Code != http.StatusSeeOther || len(rr.answered) != 1 || rr.right ||
		rr.given["queue"] != "billing" || rr.given["due"] != "2026-12-31" {
		t.Fatalf("a correction was recorded as %v %v %v (%d)", rr.answered, rr.right, rr.given, w.Code)
	}
	decideForm(t, srv, "/decisions/ticket/rechecks/a1b2c3", token, url.Values{"verdict": {"right"}})
	if len(rr.answered) != 2 || !rr.right || len(rr.given) != 0 {
		t.Errorf("every answer right was recorded as %v %v", rr.right, rr.given)
	}
	if w := get(t, srv, "/decisions/ticket/rechecks/nope", token); w.Code != http.StatusNotFound {
		t.Errorf("an unknown re-check answered %d", w.Code)
	}
}

// A re-check shows the state somebody's ask was about, and one that finds
// a decider wrong withdraws deciding alone: an author may not see or
// answer one.
func TestOnlyAPublisherRechecksADecider(t *testing.T) {
	srv, _, rr := recheckScreen(t)
	author, token := asRole(t, auth.RoleAuthor)
	author.Deciders = srv.Deciders
	if w := get(t, author, "/decisions/ticket/rechecks/a1b2c3", token); w.Code != http.StatusForbidden || rr.opened != 0 {
		t.Errorf("an author opened a re-check: %d, opened %d", w.Code, rr.opened)
	}
	decideForm(t, author, "/decisions/ticket/rechecks/a1b2c3", token, url.Values{"verdict": {"right"}})
	if len(rr.answered) != 0 {
		t.Error("an author answered a re-check")
	}
	if strings.Contains(get(t, author, "/decisions/ticket", token).Body.String(), "/rechecks") {
		t.Error("an author is offered the re-checks")
	}
}

// Today tells a publisher how many of the deciders' answers wait to be
// re-checked, and tells nobody who may not re-check them.
func TestTodayCountsTheRechecksWaiting(t *testing.T) {
	srv, token, _ := recheckScreen(t)
	body := get(t, srv, "/today", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, `<dt>Decider answer to re-check</dt><dd><a href="/decisions">1</a></dd>`) {
		t.Errorf("the re-checks waiting are not counted as a link:\n%s", firstLines(body[strings.Index(body, "happening"):], 12))
	}
	author, atoken := asRole(t, auth.RoleAuthor)
	author.Deciders = srv.Deciders
	if strings.Contains(get(t, author, "/today", atoken).Body.String(), "to re-check") {
		t.Error("an author is told of re-checks they may not answer")
	}
}
