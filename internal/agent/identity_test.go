// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"strings"
	"testing"
	"time"
)

func TestAnIdentityHasASponsorAndAnEnd(t *testing.T) {
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	id, err := NewIdentity("dana", "dana", 0, now)
	if err != nil || !id.Expires.Equal(now.Add(DefaultLifetime)) {
		t.Fatalf("%+v %v", id, err)
	}
	for name, bad := range map[string]func() (Identity, error){
		"no sponsor":    func() (Identity, error) { return NewIdentity(" ", "dana", 0, now) },
		"agent sponsor": func() (Identity, error) { return NewIdentity("agent/other", "dana", 0, now) },
		"a line break":  func() (Identity, error) { return NewIdentity("dana\nsmith", "dana", 0, now) },
		"a control":     func() (Identity, error) { return NewIdentity("dana\x1b[2Jsmith", "dana", 0, now) },
		"too long":      func() (Identity, error) { return NewIdentity("dana", "dana", MaxLifetime+time.Hour, now) },
		"already over":  func() (Identity, error) { return NewIdentity("dana", "dana", -time.Hour, now) },
	} {
		if _, err := bad(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A name with a space in it, as quilzo init --admin "Dana Reyes" makes
	// the first administrator: refused, the first administrator could
	// sponsor no agent, so none could be declared.
	if _, err := NewIdentity("Dana Reyes", "Dana Reyes", 0, now); err != nil {
		t.Fatalf("a person whose name has a space in it: %v", err)
	}
	if err := id.MayRun(true, now); err != nil {
		t.Fatal(err)
	}
	if err := id.MayRun(false, now); err == nil || !strings.Contains(err.Error(), "dana") {
		t.Fatalf("a sponsor who left: %v", err)
	}
	later := now.Add(DefaultLifetime)
	if err := id.MayRun(true, later); err == nil || !strings.Contains(err.Error(), "renew") {
		t.Fatalf("expired: %v", err)
	}
	renewed, err := id.Renew("sam", 30*24*time.Hour, later)
	if err != nil || renewed.MayRun(true, later) != nil || renewed.RenewedBy != "sam" {
		t.Fatalf("renewed: %+v %v", renewed, err)
	}
	if _, err := id.Renew("sam", MaxLifetime+24*time.Hour, later); err == nil {
		t.Fatal("renewed beyond a year")
	}
	var none *Identity
	if none.MayRun(false, now) != nil {
		t.Fatal("an agent from before identities was stopped")
	}
	if (&Identity{}).MayRun(true, now) != ErrNoSponsor {
		t.Fatal("an identity with no sponsor ran")
	}
	if Principal("triage") != "agent/triage" {
		t.Fatal(Principal("triage"))
	}
}

func TestSubtreesAreWholeSegments(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"/blog", "/blog/2026", "/blog/2026"},
		{"/blog", "/blogger", pathNothing},
		{"blog", "/Blog/post", "/Blog/post"},
		{"", "/docs", "/docs"},
		{"/docs", "/", "/docs"},
	} {
		if got := longerPath(c.a, c.b); got != c.want {
			t.Errorf("%q, %q: %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

func TestPinsAreOnlyForToolsInUse(t *testing.T) {
	in := Integration{Name: "tracker", Kind: IntegrationMCP, Purpose: "issues", Endpoint: "tracker.example",
		Uses: []string{"create_issue"}, Pins: map[string]string{"create_issue": strings.Repeat("a", 64)}}
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	in.Pins["delete_project"] = strings.Repeat("b", 64)
	if err := in.Validate(); err == nil {
		t.Fatal("a pin for a tool not in use")
	}
	delete(in.Pins, "delete_project")
	in.Pins["create_issue"] = "sha256:abc"
	if err := in.Validate(); err == nil {
		t.Fatal("a pin that is not a digest")
	}
}

func TestARunsModelSpendingIsCapped(t *testing.T) {
	m := Manifest{Name: "spender", Kind: KindRetrieval, Purpose: "p", Capabilities: []string{"list_pages"},
		Autonomy: AutonomyPropose, Budget: Budget{Steps: 10, Tools: 1, Duration: Duration(time.Minute), Tokens: 1000, Money: "0.01"}}
	if err := m.Validate(map[string]bool{"list_pages": true}); err != nil {
		t.Fatal(err)
	}
	s := NewSession(m, nil)
	if err := s.Authorize("list_pages"); err != nil {
		t.Fatal(err)
	}
	s.Tokens(600)
	s.Charge(4000)
	if err := s.Authorize("list_pages"); err != nil {
		t.Fatalf("under both caps: %v", err)
	}
	s.Tokens(400)
	if err := s.Authorize("list_pages"); err == nil || !strings.Contains(err.Error(), "tokens") {
		t.Fatalf("past the token cap: %v", err)
	}
	m.Budget.Tokens = 0
	s = NewSession(m, nil)
	s.Charge(10000)
	if err := s.Authorize("list_pages"); err == nil || !strings.Contains(err.Error(), "0.01") {
		t.Fatalf("past the money cap: %v", err)
	}
	for _, bad := range []string{"-1", "1.0000001", "ten"} {
		m.Budget.Money = bad
		if m.Validate(map[string]bool{"list_pages": true}) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// Narrowing keeps the smaller cap, and a cap over none.
	a, b := Budget{Money: "0.50", Tokens: 0}, Budget{Money: "", Tokens: 200}
	if lessMoney(a, b) != "0.50" || lessMoney(b, a) != "0.50" || lessMoney(Budget{Money: "2"}, Budget{Money: "1.5"}) != "1.5" ||
		minSet(0, 200) != 200 || minSet(100, 200) != 100 || lessMoney(Budget{}, Budget{}) != "" {
		t.Fatal("narrowing a budget")
	}
	// A delegate's spending is its parent's.
	parent, child := NewSession(m, nil), NewSession(m, nil)
	child.Charge(1234)
	parent.Fold(child)
	if parent.Cost() != 1234 {
		t.Fatalf("folded cost %d", parent.Cost())
	}
}
