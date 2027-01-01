// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheCornerSaysHowManyAndNoMore(t *testing.T) {
	for in, want := range map[string]string{
		`{"messages":2,"bookings":1,"cancelled":0,"unreadable":3,"late":1,"at":"2027-01-01T00:00:00Z"}`: "2 new messages, 1 new booking",
		`{"messages":1}`:               "1 new message",
		`{"bookings":4,"cancelled":1}`: "4 new bookings, 1 booking cancelled",
		`{"cancelled":2}`:              "2 bookings cancelled",
		`{"messages":0,"bookings":0}`:  "",
		`{"unreadable":5,"late":2}`:    "", // probably junk, and nobody is called for it
		`{"messages":-3}`:              "",
		`{"messages":"Free money"}`:    "",
		`{"error":"2 new messages"}`:   "",
		``:                             "",
		`[1,2]`:                        "",
	} {
		if got := heard([]byte(in)); got != want {
			t.Errorf("%s is told as %q, want %q", in, got, want)
		}
	}
}

func TestWhatTheStudioWroteAboutLooking(t *testing.T) {
	root := t.TempDir()
	if c, known := wantsLook(root); c.Online || !known {
		t.Errorf("a web app that is not online: %+v %v", c, known)
	}
	if c, known := wantsLook(filepath.Join(root, "gone")); c.Online || !known {
		t.Errorf("a web app that was removed: %+v %v", c, known)
	}
	at := filepath.Join(root, closedLookFile)
	for in, want := range map[string]closedLook{`{"online":true}`: {Online: true}, `{"online":true,"quiet":true}`: {Online: true, Quiet: true}, `{}`: {}} {
		if err := os.WriteFile(at, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if c, known := wantsLook(root); c != want || !known {
			t.Errorf("%s is read as %+v, %v", in, c, known)
		}
	}
	for _, in := range []string{"", `{"onl`} { // half of it says nothing, neither yes nor no
		if err := os.WriteFile(at, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, known := wantsLook(root); known {
			t.Errorf("%q counts as an answer", in)
		}
	}
}
