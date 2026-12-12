// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"fmt"
	"strings"
	"time"
)

// MaxGuestTTL bounds a guest's grant. An engagement that runs longer is
// renewed, by somebody who looks at it again: a guest nobody remembers is
// the finding an access review exists to make.
const MaxGuestTTL = 90 * 24 * time.Hour

// guestRules refuses a binding that would make a guest more than a guest,
// or a member of staff a guest. Checked in Grant, so every way a binding
// is made (the command line, the admin, a job, an app's role, provisioning)
// is held to it.
//
// A guest reads, anywhere they are granted to, as an assessor reads the
// evidence; or drafts content, as a freelance writer does. They never
// publish, administer, approve or write in an area, and they hold nothing
// else here: somebody who works here is granted as staff, and a guest who
// joins has their guest access ended first.
func (p *Policy) guestRules(b Binding, now time.Time) error {
	if b.Guest {
		switch {
		case b.Deny:
			return fmt.Errorf("a deny is not granted as a guest; it refuses whoever it names")
		case b.Expires == 0:
			return fmt.Errorf("a guest's access ends by itself: give the day it ends (--until, or --for 30d)")
		case b.Expires > now.Add(MaxGuestTTL).Unix():
			return fmt.Errorf("a guest is granted for %d days at most; renew it when it ends", int(MaxGuestTTL.Hours()/24))
		case b.Permission != "":
			return fmt.Errorf("a guest is not granted %s: a guest reads, or drafts content, and decides nothing here", b.Permission)
		case b.Role != RoleReader && b.Role != RoleAuthor:
			return fmt.Errorf("a guest is a reader or an author at most, not %s: a guest never publishes or administers", b.Role)
		case b.Role == RoleAuthor && IsArea(b.Resource):
			return fmt.Errorf("a guest drafts content, and writes nothing in %s", b.Resource)
		}
	}
	if b.Deny {
		return nil
	}
	for _, e := range p.Bindings {
		if e.Deny || !e.Live(now) || !strings.EqualFold(e.Principal, b.Principal) || e.Guest == b.Guest {
			continue
		}
		if b.Guest {
			return fmt.Errorf("%s works here (%s on %s), and a guest is somebody from outside: "+
				"grant them as staff, or revoke what they hold first", b.Principal, e.What(), e.Resource)
		}
		return fmt.Errorf("%s is a guest here until %s, and a guest holds nothing else: "+
			"if they have joined, revoke their guest access first", b.Principal,
			time.Unix(e.Expires, 0).UTC().Format("2 January 2006"))
	}
	return nil
}

// GuestUntil reports whether principal is a guest now, and until when:
// the latest end of the live guest grants they hold.
func (p *Policy) GuestUntil(principal string, now time.Time) (time.Time, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var until int64
	for _, b := range p.Bindings {
		if b.Guest && !b.Deny && b.Live(now) && strings.EqualFold(b.Principal, principal) && b.Expires > until {
			until = b.Expires
		}
	}
	return time.Unix(until, 0).UTC(), until > 0
}
