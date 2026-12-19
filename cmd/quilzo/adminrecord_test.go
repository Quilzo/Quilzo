// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
)

// What the admin reports is kept: a person signed in as the verified human
// they are, and a refusal at the door, with nobody signed in, as an
// anonymous caller — written, not refused by the log for having no
// principal, and as the refusal it was. A publish or promotion the admin
// refused, which its detail says ("outcome": "refused" or "denied"), is a
// denied record: they were written as successes, so the log said the
// publish Review refused had happened.
func TestTheAdminsRecordsAreKeptAndSayWhatHappened(t *testing.T) {
	root := connectStore(t)
	record(root, adminRecord("enrol.refused", "/", map[string]string{"source": "p_1"}))
	record(root, adminRecord("publish", "/", map[string]string{"by": "dana", "commit": "abc"}))
	record(root, adminRecord("publish", "/", map[string]string{"by": "dana", "outcome": "failed"}))
	record(root, adminRecord("publish", "/", map[string]string{"by": "dana", "outcome": "refused", "reason": "unstaged"}))
	record(root, adminRecord("env.promote", "/", map[string]string{"by": "dana", "outcome": "denied", "reason": "a11y"}))
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]audit.Event{}
	for _, e := range evs {
		got[e.Action+"/"+string(e.Outcome)] = e
	}
	door, ok := got["enrol.refused/denied"]
	if !ok || door.Verified || door.Kind != audit.KindUnknown {
		t.Fatalf("a refusal at the door was not kept as an unverified, denied attempt: %+v", evs)
	}
	if e, ok := got["publish/success"]; !ok || !e.Verified || e.Kind != audit.KindHuman {
		t.Errorf("a person's publish was not kept as theirs: %+v", evs)
	}
	if _, ok := got["publish/failure"]; !ok {
		t.Errorf("a failed publish was kept as something else: %+v", evs)
	}
	if e, ok := got["publish/denied"]; !ok || e.Detail["reason"] != "unstaged" {
		t.Errorf("a publish the admin refused was not kept as denied: %+v", evs)
	}
	if _, ok := got["env.promote/denied"]; !ok {
		t.Errorf("a promotion the admin refused was not kept as denied: %+v", evs)
	}
}
