// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"fmt"
	"strings"
	"time"
)

// MaxRaise bounds raised access: a working day. Access somebody needs for
// longer is granted, by an administrator who means it to stay, and the
// access review asks about it; raised access is for the hour a change
// takes, and leaves nothing standing afterwards.
const MaxRaise = 8 * time.Hour

// MaxCover bounds a deputy's cover: an absence, as a guest's engagement
// is bounded. Cover that runs longer is renewed by somebody who looks at
// it again.
const MaxCover = 90 * 24 * time.Hour

// raiseRules refuses a raised binding that is more than raised access,
// and cover that is more than cover. Checked in Grant, so every surface
// that applies one is held to it.
//
// Raised access is a role, for a person, for hours: what somebody needs
// for the change in front of them, asked for with a reason and decided by
// another administrator (internal/dual's Elevate). Cover is a permission
// of somebody away, held by a deputy until a day.
func raiseRules(b Binding, now time.Time) error {
	if b.Raised != "" {
		switch {
		case b.Deny:
			return fmt.Errorf("a deny is not raised access")
		case b.Guest:
			return fmt.Errorf("a guest's access is not raised")
		case b.Covers != "":
			return fmt.Errorf("raised access is the person's own, not cover for somebody else")
		case b.Permission != "" || b.Via != "":
			return fmt.Errorf("access is raised to a role: reader, author, publisher or admin")
		case strings.HasPrefix(b.Principal, agentPrincipalPrefix):
			return fmt.Errorf("an agent's access is not raised: it holds what it is granted, and acts within its sponsor's")
		case b.Expires == 0:
			return fmt.Errorf("raised access ends by itself, and this has no end")
		case b.Expires > now.Add(MaxRaise+time.Minute).Unix():
			return fmt.Errorf("access is raised for %d hours at most; what is needed for longer is granted", int(MaxRaise.Hours()))
		}
	}
	if b.Covers != "" {
		switch {
		case b.Deny:
			return fmt.Errorf("a deny is not cover")
		case b.Permission == "":
			return fmt.Errorf("cover is a permission of the person away; a role is granted as a role")
		case strings.HasPrefix(b.Principal, agentPrincipalPrefix):
			return fmt.Errorf("an agent does not stand in for a person: a deputy is somebody who works here")
		case SamePerson(b.Principal, b.Covers):
			return fmt.Errorf("%s does not cover for themselves", b.Principal)
		case b.Expires == 0:
			return fmt.Errorf("cover ends by itself: give the day the person is back (--until, or --for 14d)")
		case b.Expires > now.Add(MaxCover).Unix():
			return fmt.Errorf("cover is for %d days at most; renew it when it ends", int(MaxCover.Hours()/24))
		}
	}
	return nil
}

// RaisedNow is the raised access in force at now.
func (p *Policy) RaisedNow(now time.Time) []Binding {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []Binding
	for _, b := range p.Bindings {
		if b.Raised != "" && b.Live(now) {
			out = append(out, b)
		}
	}
	return out
}
