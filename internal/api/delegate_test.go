// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

// An agent acting for a person reads and writes through the API as both:
// a page the agent is denied is refused though the person may, and the
// whole store is not replicated to it.
func TestTheAPIChecksAnAgentActingForAPersonAsBoth(t *testing.T) {
	s, _, _ := setup(t)
	s.Writable = true
	for _, b := range []auth.Binding{
		{Principal: "agent/drafter", Role: auth.RoleAuthor, Resource: "/"},
		{Principal: "agent/drafter", Role: auth.RoleReader, Resource: "/pricing", Deny: true},
	} {
		if err := s.Policy.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	del, _, err := s.Tokens.IssueDelegation("writer", "agent/drafter", auth.RoleAuthor, "/", auth.Scope{}, time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	own, _, err := s.Tokens.Issue("own", "agent/drafter", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	acting, _, err := s.Tokens.Delegate(del, own, auth.RoleNone, "", 0, "", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w := req(t, s, "GET", "/api/v1/pages/about", acting, nil, nil); w.Code != http.StatusOK {
		t.Errorf("reading what both may: %d %s", w.Code, w.Body)
	}
	if w := req(t, s, "GET", "/api/v1/pages/pricing", acting, nil, nil); w.Code == http.StatusOK {
		t.Error("the agent read for writer a page it is denied")
	}
	if w := req(t, s, "GET", "/api/v1/pages/pricing", del, nil, nil); w.Code == http.StatusOK {
		t.Error("the delegation itself was a credential")
	}
	head := s.Store.GetRef(site.RefLive)
	if w := req(t, s, "GET", "/api/v1/replica/ref/live", acting, nil, nil); w.Code == http.StatusOK || head == "" ||
		!strings.Contains(w.Body.String(), "acts for writer") {
		t.Errorf("the whole store to an agent acting for a person: %d %s", w.Code, w.Body)
	}
}
