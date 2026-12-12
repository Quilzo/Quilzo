// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"strings"
	"testing"
	"time"
)

// Raised access is a role, for a person, for hours; cover a permission of
// somebody away, held by a deputy until a day. Every way a binding is made
// is held to it, since the rules are in Grant.
func TestRaisedAccessAndCoverAreWhatTheySay(t *testing.T) {
	now := time.Now()
	hour := now.Add(time.Hour).Unix()
	for _, c := range []struct {
		b    Binding
		want string
	}{
		{Binding{Principal: "erin", Role: RolePublisher, Resource: "/blog", Expires: hour, Raised: "r1", Deny: true}, "deny is not raised"},
		{Binding{Principal: "erin", Role: RoleReader, Resource: "/", Expires: hour, Raised: "r1", Guest: true}, "guest's access is not raised"},
		{Binding{Principal: "erin", Role: RoleAdmin, Resource: "/", Expires: hour, Raised: "r1", Covers: "ivy"}, "not cover"},
		{Binding{Principal: "erin", Permission: ActAcceptRisk, Resource: "/", Expires: hour, Raised: "r1"}, "raised to a role"},
		{Binding{Principal: "agent/drafter", Role: RolePublisher, Resource: "/", Expires: hour, Raised: "r1"}, "agent's access is not raised"},
		{Binding{Principal: "erin", Role: RolePublisher, Resource: "/", Raised: "r1"}, "ends by itself"},
		{Binding{Principal: "erin", Role: RolePublisher, Resource: "/", Expires: now.Add(9 * time.Hour).Unix(), Raised: "r1"}, "8 hours at most"},
		{Binding{Principal: "erin", Permission: ActAcceptRisk, Resource: "/", Expires: hour, Covers: "ivy", Deny: true}, "deny is not cover"},
		{Binding{Principal: "erin", Role: RoleAdmin, Resource: "/", Expires: hour, Covers: "ivy"}, "a role is granted as a role"},
		{Binding{Principal: "agent/x", Permission: ActAcceptRisk, Resource: "/", Expires: hour, Covers: "ivy"}, "agent does not stand in"},
		{Binding{Principal: "Ivy", Permission: ActAcceptRisk, Resource: "/", Expires: hour, Covers: "ivy"}, "does not cover for themselves"},
		{Binding{Principal: "mailto:ivy", Permission: ActAcceptRisk, Resource: "/", Expires: hour, Covers: " IVY"}, "does not cover for themselves"},
		{Binding{Principal: "erin", Permission: ActAcceptRisk, Resource: "/", Covers: "ivy"}, "cover ends by itself"},
		{Binding{Principal: "erin", Permission: ActAcceptRisk, Resource: "/", Expires: now.Add(91 * 24 * time.Hour).Unix(), Covers: "ivy"}, "90 days at most"},
	} {
		p := &Policy{}
		if err := p.Grant(c.b); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.b, err, c.want)
		}
	}
	p := &Policy{}
	for _, b := range []Binding{
		{Principal: "erin", Role: RolePublisher, Resource: "/blog", Expires: now.Add(8 * time.Hour).Unix(), Raised: "r1"},
		{Principal: "erin", Permission: ActAcceptRisk, Resource: AreaCompliance, Expires: now.Add(90 * 24 * time.Hour).Unix(), Covers: "ivy"},
		{Principal: "sam", Role: RoleAdmin, Resource: "/", Expires: now.Add(-time.Minute).Unix(), Raised: "r0"},
	} {
		if err := p.Grant(b); err != nil && b.Raised != "r0" {
			t.Fatalf("%+v: %v", b, err)
		}
	}
	if !p.Evaluate("erin", ActPublish, "/blog/launch").Allowed {
		t.Error("raised access does not reach what it raised")
	}
	raised := p.RaisedNow(now)
	if len(raised) != 1 || raised[0].Raised != "r1" {
		t.Errorf("RaisedNow = %+v, want erin's alone: cover is not raised access, and what ended is not in force", raised)
	}
	if got := p.RaisedNow(now.Add(9 * time.Hour)); len(got) != 0 {
		t.Errorf("raised access in force after it ended: %+v", got)
	}
}
