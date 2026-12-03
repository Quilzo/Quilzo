// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

// An agent made from a template is answered for by whoever made it, as one
// declared from a file is: agent new wrote the manifest itself, so the
// Quickstart's helper had nobody answering for it, which the fleet said,
// its triggers never started it on, and the posture check listed.
func TestAnAgentMadeFromATemplateHasItsMakerAsSponsor(t *testing.T) {
	root, owner := accessStore(t)
	if _, e, code := cliRun(t, root, owner, "agent", "new", "helper", "--kind", "task"); code != 0 {
		t.Fatalf("agent new: %s", e)
	}
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	if id := set.identityOf("helper"); id == nil || id.Sponsor != "owner" {
		t.Fatalf("nobody answers for it: %+v", id)
	}
	if o, e, code := cliRun(t, root, owner, "fleet"); code != 0 || strings.Contains(o, "nobody answers for it") {
		t.Errorf("the fleet says nobody answers for it: %d %s %s", code, o, e)
	}
	if _, e, code := cliRun(t, root, owner, "agent", "new", "helper", "--kind", "task"); code == 0 ||
		!strings.Contains(e, "already declared") {
		t.Errorf("a second agent of the same name exited %d: %s", code, e)
	}
}
