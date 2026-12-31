// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/site"
)

// Promoting into production on the Publishing screen is publishing, and
// takes every check Review → Publish takes, on what is promoted.
//
// It took none. With one approval required and no provenance recorded,
// Publish refused the draft and Promote put it live, straight from the
// draft or by way of staging, and told no webhook it had.
func TestPromotingIntoProductionOnTheScreenTakesThePublishChecks(t *testing.T) {
	srv, token := fullyWired(t)
	envs := &site.Envs{Environments: []site.Env{
		{Name: "staging", Ref: "env-staging", Order: 50},
		{Name: "production", Ref: site.RefLive, Order: 100, Production: true},
	}}
	srv.Publishing.Envs = func() (*site.Envs, error) { return envs, nil }
	required := 1
	srv.Approvals = &Approvals{
		Policy: func() (collab.Policy, error) { return collab.Policy{Required: required}, nil },
		Current: func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: srv.Store.GetRef(site.RefDraft), Author: "someone"}, nil
		},
		Save:   func(*collab.Proposal) error { return nil },
		KindOf: func(string) string { return "human" },
	}
	told := make(chan string, 8)
	srv.Told = func(event, commit string, _ []string) { told <- event + " " + commit }
	promote := func(form url.Values) *http.Response {
		return postForm(t, srv, "/publishing/promote", token, form.Encode()).Result()
	}

	if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code == http.StatusOK {
		t.Fatal("control: Publish did not refuse")
	}
	promote(url.Values{"from": {"draft"}, "to": {"production"}, "skip": {"1"}, "skip_reason": {"a test"}})
	promote(url.Values{"from": {"draft"}, "to": {"production"}, "skip": {"1"}, "skip_reason": {"a test"}, "reason": {"go"}})
	if live := srv.Store.GetRef(site.RefLive); live != "" {
		t.Fatal("the Publishing screen put an unchecked draft live")
	}
	// Staging is not public, and the draft goes there as before.
	promote(url.Values{"from": {"draft"}, "to": {"staging"}})
	if srv.Store.GetRef("env-staging") == "" {
		t.Fatal("the draft did not reach staging")
	}
	r := promote(url.Values{"from": {"staging"}, "to": {"production"}, "reason": {"go"}})
	if live := srv.Store.GetRef(site.RefLive); live != "" {
		t.Fatalf("an unchecked draft reached production by way of staging (%d)", r.StatusCode)
	}

	// With nothing left in the way but what a reason waives, the reason
	// promotes it, as publishing does, and the webhooks are told.
	required = 0
	if r := promote(url.Values{"from": {"staging"}, "to": {"production"}}); srv.Store.GetRef(site.RefLive) != "" {
		t.Fatalf("unmarked pages went live with no reason given (%d)", r.StatusCode)
	}
	page := postForm(t, srv, "/publishing/promote", token, url.Values{"from": {"staging"}, "to": {"production"}}.Encode()).Body.String()
	if !strings.Contains(page, `action="/publishing/promote"`) || !strings.Contains(page, `name="from" value="staging"`) {
		t.Error("the refusal's reason box does not promote what was being promoted")
	}
	promote(url.Values{"from": {"staging"}, "to": {"production"}, "reason": {"hand-written, marking pending"}})
	staged := srv.Store.GetRef("env-staging")
	if live := srv.Store.GetRef(site.RefLive); live != staged {
		t.Fatalf("live is %q, staging holds %q", live, staged)
	}
	select {
	case got := <-told:
		if got != "published "+staged {
			t.Fatalf("told %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("promoting into production told nobody it was published")
	}
}

// Promoting what production already holds moves nothing, so nothing is
// published and no check about publishing applies: the screen says nothing
// moved, as it did before promotion into production became publishing.
// Routed through publishing whole, it refused instead, on whatever the
// version already live would fail today.
func TestPromotingWhatProductionHoldsOnTheScreenMovesNothing(t *testing.T) {
	srv, token := fullyWired(t)
	envs := &site.Envs{Environments: []site.Env{
		{Name: "staging", Ref: "env-staging", Order: 50},
		{Name: "production", Ref: site.RefLive, Order: 100, Production: true},
	}}
	srv.Publishing.Envs = func() (*site.Envs, error) { return envs, nil }
	draft := srv.Store.GetRef(site.RefDraft)
	if _, err := site.Publish(srv.Store, draft); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef("env-staging", draft); err != nil {
		t.Fatal(err)
	}
	w := postForm(t, srv, "/publishing/promote", token, url.Values{"from": {"staging"}, "to": {"production"}}.Encode())
	if loc, _ := url.QueryUnescape(w.Header().Get("Location")); w.Code != http.StatusSeeOther || !strings.Contains(loc, "nothing moved") {
		t.Fatalf("promoting what production already holds: %d %s", w.Code, loc)
	}
	if srv.Store.GetRef(site.RefLive) != draft {
		t.Fatal("promoting what production already holds moved it")
	}
}

// Once an environment comes before production, Review sends the draft
// there rather than publishing it, and Publish refuses what it does not
// hold. Publish put the draft live past staging, so "what production
// serves is what staging served" held only until somebody pressed it.
func TestReviewSendsTheDraftToStagingFirst(t *testing.T) {
	srv, token := fullyWired(t)
	envs := &site.Envs{Environments: []site.Env{
		{Name: "staging", Ref: "env-staging", Order: 50},
		{Name: "production", Ref: site.RefLive, Order: 100, Production: true},
	}}
	srv.Publishing.Envs = func() (*site.Envs, error) { return envs, nil }

	review := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(review, "Promote draft to staging") || strings.Contains(review, "Publish to live") ||
		!strings.Contains(review, `action="/publishing/promote"`) {
		t.Fatalf("Review offers to publish past staging:\n%s", review)
	}
	w := postForm(t, srv, "/publish", token, "reason=go")
	if w.Code != http.StatusConflict || srv.Store.GetRef(site.RefLive) != "" {
		t.Fatalf("Publish past staging answered %d and live is %q", w.Code, srv.Store.GetRef(site.RefLive))
	}
	if !strings.Contains(w.Body.String(), "Promote draft to staging") {
		t.Errorf("the refusal does not offer to send the draft to staging:\n%s", w.Body.String())
	}

	// What staging holds is published from Review as before.
	postForm(t, srv, "/publishing/promote", token, url.Values{"from": {"draft"}, "to": {"staging"}}.Encode())
	if srv.Store.GetRef("env-staging") != srv.Store.GetRef(site.RefDraft) {
		t.Fatal("the draft did not reach staging")
	}
	if review := get(t, srv, "/review", token).Body.String(); !strings.Contains(review, "Publish to live") {
		t.Error("Review does not offer to publish what staging holds")
	}

	// And a store that cannot read its environments publishes nothing
	// past them.
	srv.Publishing.Envs = func() (*site.Envs, error) { return nil, errors.New("unreadable") }
	if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code == http.StatusOK || srv.Store.GetRef(site.RefLive) != "" {
		t.Fatalf("with the environments unreadable, Publish answered %d", w.Code)
	}
}
