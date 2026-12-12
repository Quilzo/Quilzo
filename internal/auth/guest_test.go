// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"strings"
	"testing"
	"time"
)

// A guest reads, or drafts content, for a time, and is nothing else here.
func TestAGuestIsOnlyAGuest(t *testing.T) {
	now := time.Now()
	month := now.Add(30 * 24 * time.Hour).Unix()
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "ana", Role: RoleReader, Resource: AreaCompliance, Guest: true, Expires: month}))
	must(t, p.Grant(Binding{Principal: "ana", Role: RoleReader, Resource: AreaLog, Guest: true, Expires: month}))
	must(t, p.Grant(Binding{Principal: "fay", Role: RoleAuthor, Resource: "/blog", Guest: true, Expires: month}))
	if until, ok := p.GuestUntil("Ana", now); !ok || until.Unix() != month {
		t.Errorf("ana is a guest until %v, %v", until, ok)
	}
	for _, c := range []struct {
		b    Binding
		want string
	}{
		{Binding{Principal: "x", Role: RoleReader, Resource: "/", Guest: true}, "ends by itself"},
		{Binding{Principal: "x", Role: RoleReader, Resource: "/", Guest: true, Expires: now.Add(MaxGuestTTL + time.Hour).Unix()}, "at most"},
		{Binding{Principal: "x", Role: RolePublisher, Resource: "/", Guest: true, Expires: month}, "never publishes"},
		{Binding{Principal: "x", Role: RoleAdmin, Resource: AreaSecurity, Guest: true, Expires: month}, "never publishes or administers"},
		{Binding{Principal: "x", Permission: ActApprove, Resource: "/", Guest: true, Expires: month}, "decides nothing"},
		{Binding{Principal: "x", Role: RoleAuthor, Resource: AreaInbox, Guest: true, Expires: month}, "writes nothing in /@inbox"},
		{Binding{Principal: "x", Role: RoleReader, Resource: "/", Guest: true, Deny: true, Expires: month}, "not granted as a guest"},
		{Binding{Principal: "ana", Role: RoleAuthor, Resource: "/"}, "a guest here until"},
		{Binding{Principal: "ANA", Permission: ActApprove, Resource: "/"}, "a guest here until"},
	} {
		if err := p.Grant(c.b); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.b, err, c.want)
		}
	}
	// Staff are not made guests, and a deny still refuses a guest.
	must(t, p.Grant(Binding{Principal: "dana", Role: RoleAdmin, Resource: "/"}))
	if err := p.Grant(Binding{Principal: "dana", Role: RoleReader, Resource: "/", Guest: true, Expires: month}); err == nil ||
		!strings.Contains(err.Error(), "works here") {
		t.Errorf("staff made a guest: %v", err)
	}
	must(t, p.Grant(Binding{Principal: "fay", Role: RoleReader, Resource: "/blog/private", Deny: true}))
	if p.Evaluate("fay", ActEditDraft, "/blog/private/x").Allowed {
		t.Error("a deny did not refuse a guest")
	}
	// Once the guest's access has ended, they may be granted as staff.
	q := &Policy{}
	must(t, q.Grant(Binding{Principal: "ana", Role: RoleReader, Resource: "/", Guest: true, Expires: now.Add(-time.Hour).Unix()}))
	if _, ok := q.GuestUntil("ana", now); ok {
		t.Error("an ended guest is still a guest")
	}
	must(t, q.Grant(Binding{Principal: "ana", Role: RoleAuthor, Resource: "/"}))
}

// Internal audit reads everything but the meetings, and changes nothing.
func TestInternalAuditReadsEverythingAndChangesNothing(t *testing.T) {
	job, ok := JobNamed("internal-audit")
	if !ok || job.Ends {
		t.Fatalf("%+v", job)
	}
	p := &Policy{}
	for _, b := range job.Bindings {
		b.Principal = "iris"
		must(t, p.Grant(b))
	}
	for _, at := range []string{"/about", AreaSecurity, AreaCompliance, AreaLog, AreaInbox, DataResource("orders"), AgentResource("tidy")} {
		if !p.Evaluate("iris", ActView, at).Allowed {
			t.Errorf("internal audit cannot read %s", at)
		}
	}
	if p.Evaluate("iris", ActView, AreaMeetings).Allowed {
		t.Error("internal audit reads meeting transcripts")
	}
	for _, a := range []Action{ActEditDraft, ActPublish, ActGrant, ActApprove, ActToken} {
		for _, at := range []string{"/", AreaSecurity, AreaLog} {
			if p.Evaluate("iris", a, at).Allowed {
				t.Errorf("internal audit may %s on %s", a, at)
			}
		}
	}
}
