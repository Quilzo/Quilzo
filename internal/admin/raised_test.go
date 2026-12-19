// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
)

// Raised access approved on the admin is applied there, as the role asked
// for from the approval; People marks it and cover; Today counts it for
// whoever administers people, and tells the person raised their own, and
// that a session begun before it does not carry it.
func TestRaisedAccessOnTheAdmin(t *testing.T) {
	srv, token := setup(t)
	var told []auth.Binding
	srv.Dual = &Dual{Store: &dual.Store{Path: filepath.Join(t.TempDir(), "dual.json")},
		Raised: func(b auth.Binding, _ dual.Request) { told = append(told, b) }}
	now := time.Now()
	if err := srv.Policy.Grant(auth.Binding{Principal: "erin", Role: auth.RoleAuthor, Resource: "/blog"}); err != nil {
		t.Fatal(err)
	}
	r, err := srv.Dual.Store.Propose(dual.Elevate, "raise erin to publisher on /blog for 1 hour",
		dual.ElevateChange{Principal: "erin", Role: auth.RolePublisher, Resource: "/blog", For: time.Hour},
		"the launch", "erin", false, now)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = srv.Dual.Store.Approve(r.ID, "admin", false, signedAny(), now); err != nil {
		t.Fatal(err)
	}
	said, err := srv.applyDual(r, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, "erin signs in again") {
		t.Errorf("the approver was told %q", said)
	}
	if !srv.Policy.Evaluate("erin", auth.ActPublish, "/blog/launch").Allowed {
		t.Fatal("approved on the admin, erin was not raised")
	}
	if len(told) != 1 || told[0].Principal != "erin" || told[0].Raised != r.ID {
		t.Errorf("the security contact was told of %+v", told)
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "erin", Permission: auth.ActAcceptRisk, Resource: auth.AreaCompliance,
		Expires: now.Add(24 * time.Hour).Unix(), Covers: "ivy", Note: "covering for ivy"}); err != nil {
		t.Fatal(err)
	}
	people := get(t, srv, "/people", token).Body.String()
	for _, want := range []string{"raised for a time", "covering for ivy"} {
		if !strings.Contains(people, want) {
			t.Errorf("People does not say %q", want)
		}
	}
	// One person raised on two paths is one person raised.
	if err := srv.Policy.Grant(auth.Binding{Principal: "Erin", Role: auth.RoleAuthor, Resource: "/docs",
		Expires: now.Add(time.Hour).Unix(), Raised: "r2"}); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/today", token).Body.String()
	i := strings.Index(body, "Person with access raised for a time, in force now")
	if i < 0 || !strings.Contains(body[i:min(len(body), i+300)], ">1<") {
		t.Error("Today does not count the one person raised for whoever administers people")
	}
	// Somebody else raised is not erin's.
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAuthor, Resource: "/docs",
		Expires: now.Add(time.Hour).Unix(), Raised: "r3"}); err != nil {
		t.Fatal(err)
	}
	// Signed in after it was approved, as Today tells her to.
	mine, _, err := srv.Tokens.IssueSession("erin", "erin", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	body = get(t, srv, "/today", mine).Body.String()
	i = strings.Index(body, "Raised access of yours in force")
	if i < 0 || !strings.Contains(body, "sign in again") || !strings.Contains(body[i:min(len(body), i+400)], ">2<") {
		t.Error("Today does not tell erin her two raised grants, lee's left out, and that this session does not carry them")
	}
	if strings.Contains(body, "with access raised for a time") {
		t.Error("Today counted everybody's raised access for erin")
	}
}
