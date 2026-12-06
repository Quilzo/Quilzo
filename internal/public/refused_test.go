// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/activitypub"
)

// A follower blocked while the site runs gets nothing more from it, and is
// not written back into the list by the next save. The block is made by
// the command line, against the file; the site had read the list at start
// and went on delivering to everybody on it.
func TestAFollowerBlockedWhileTheSiteRunsGetsNothingMore(t *testing.T) {
	st, s := fedLoopSite(t)
	if _, err := st.Federation.Followers.Add(activitypub.Follower{
		Actor: "https://b.example/users/y", Inbox: "https://b.example/inbox",
	}); err != nil {
		t.Fatal(err)
	}
	saved := 0
	st.Federation.Save = func() error { saved++; return nil }
	st.Federation.Refuses = func() (func(string) bool, error) {
		return func(actor string) bool { return strings.HasPrefix(actor, "https://b.example/") }, nil
	}
	publish(t, s, map[string]any{"index": map[string]any{"title": "Home", "body": "<p>Hi.</p>"}})

	if _, err := st.Announce(nil); err != nil {
		t.Fatal(err)
	}
	if got := st.Federation.Queue.Len(); got != 1 {
		t.Fatalf("%d deliveries queued, and one follower is left", got)
	}
	for _, f := range st.Federation.Followers.All() {
		if strings.HasPrefix(f.Actor, "https://b.example/") {
			t.Fatal("a refused follower is still on the list")
		}
	}
	if saved == 0 {
		t.Fatal("the list without the refused follower was not saved")
	}
}

// A blocklist that cannot be read drops nobody: it refuses an inbound
// activity, which is the safe direction there, and dropping every follower
// is not the safe direction here.
func TestAnUnreadableBlocklistDropsNoFollower(t *testing.T) {
	st, _ := fedLoopSite(t)
	st.Federation.Refuses = func() (func(string) bool, error) { return nil, errors.New("unreadable") }
	if st.dropRefused() || st.Federation.Followers.Len() != 1 {
		t.Fatalf("%d followers left", st.Federation.Followers.Len())
	}
}
