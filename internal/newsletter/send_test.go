// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package newsletter

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// joined is a list with these addresses on it, confirmed, and their ids.
func joined(t *testing.T, addrs ...string) (*List, map[string]string) {
	t.Helper()
	l, ids := openList(t), map[string]string{}
	for _, a := range addrs {
		s, _, err := l.SignUp(Subscriber{Email: a}, t0)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Confirm(s.ID, l.Token(ForConfirm, s.ID), t0); err != nil {
			t.Fatal(err)
		}
		ids[a] = s.ID
	}
	return l, ids
}

func sendAll(l *List, id string, got map[string]int, stopAfter int) (Issue, error) {
	stop, n := make(chan struct{}), 0
	return l.Send(id, "ann", func(s Subscriber) error {
		got[s.Email]++
		if n++; n == stopAfter {
			close(stop)
		}
		return nil
	}, 0, func() time.Time { return t0 }, stop, nil)
}

// What was written down as sent, and cut short by a full disk or a power
// cut, does not take the next address with it: it was sent the issue twice.
func TestALineCutShortSendsNobodyTheIssueTwice(t *testing.T) {
	l, _ := joined(t, "a@example.com", "b@example.com", "c@example.com", "d@example.com")
	is, err := l.NewIssue("october", "October", Sending, "ann", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.reachedPath(is.ID), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	if res, err := sendAll(l, is.ID, got, 2); err != nil || res.State != Stopped {
		t.Fatalf("stopped after two: %+v %v", res, err)
	}
	if res, err := sendAll(l, is.ID, got, 0); err != nil || res.State != Sent || res.Sent != 4 {
		t.Fatalf("carried on: %+v %v", res, err)
	}
	for a, n := range got {
		if n != 1 {
			t.Errorf("%s got the issue %d times", a, n)
		}
	}
}

// One address whose record is damaged is named, and everybody else gets the
// issue. It ended there, for all after it, every time it was carried on.
func TestADamagedAddressKeepsTheIssueFromNobodyElse(t *testing.T) {
	l, ids := joined(t, "a@example.com", "b@example.com", "c@example.com")
	torn := ids["b@example.com"]
	if err := os.WriteFile(l.subscriberPath(torn), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	is, _ := l.NewIssue("october", "October", Sending, "ann", "", t0)
	got := map[string]int{}
	res, err := sendAll(l, is.ID, got, 0)
	if err != nil || res.State != Sent || res.Sent != 2 || res.Failed != 1 || !strings.Contains(res.Problem, torn) {
		t.Fatalf("%+v %v", res, err)
	}
	if got["a@example.com"] != 1 || got["c@example.com"] != 1 {
		t.Errorf("the others got it %v", got)
	}
}

// Send pressed twice makes one issue.
func TestSendPressedTwiceGoesOnce(t *testing.T) {
	l, _ := joined(t, "a@example.com")
	is, err := l.NewIssue("october", "October", Sending, "ann", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.NewIssue("october", " October ", Sending, "ann", "", t0); err == nil || !strings.Contains(err.Error(), is.ID) {
		t.Errorf("pressed again before the first began: %v", err)
	}
	if _, err := sendAll(l, is.ID, map[string]int{}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := l.NewIssue("october", "October", Sending, "ann", "", t0.Add(time.Second)); err == nil {
		t.Error("pressed again as the first ended, it was made again")
	}
	if _, err := l.NewIssue("october", "October, again", Sending, "ann", "", t0.Add(time.Second)); err != nil {
		t.Errorf("under another subject: %v", err)
	}
	if _, err := l.NewIssue("october", "October", Sending, "ann", "", t0.Add(time.Hour)); err != nil {
		t.Errorf("an hour later: %v", err)
	}
	if _, err := l.NewIssue("november", "October", Proposed, "agent", "", t0); err != nil {
		t.Errorf("another page, proposed: %v", err)
	}
}

// Somebody who asks to stop is taken off the list when there is no room to
// write down that they left, and whoever types their address later waits for
// the link as anybody does.
func TestLeavingWorksWithNoRoomToWriteItDown(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder nobody may write to is not one here")
	}
	l, ids := joined(t, "a@example.com", "b@example.com")
	a, b := ids["a@example.com"], ids["b@example.com"]
	shut := func(kind string) func() {
		dir := l.marker(kind, "")
		_ = os.Chmod(dir, 0o500)
		open := func() { _ = os.Chmod(dir, 0o700) }
		t.Cleanup(open)
		return open
	}
	open := shut("left")
	if _, err := l.Leave(a, l.Token(ForLeave, a), "page", t0); err == nil {
		t.Error("nothing says it could not be written down")
	}
	open()
	if on, err := l.ConfirmedIDs(); err != nil || len(on) != 1 || on[0] != b {
		t.Fatalf("the next issue goes to %v, %v", on, err)
	}

	open = shut("confirmed")
	_, _ = l.Leave(b, l.Token(ForLeave, b), "page", t0)
	open()
	if l.Has(b) {
		t.Fatal("still on the list")
	}
	if _, _, err := l.SignUp(Subscriber{Email: "b@example.com"}, t0.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if on, _ := l.ConfirmedIDs(); len(on) != 0 {
		t.Error("back on the list with no link opened")
	}
}

// A list that gives the day somebody stopped says that they did, as one
// that says yes does.
func TestADayAnAddressStoppedIsReadAsStopped(t *testing.T) {
	for _, col := range []string{"Unsubscribed", "unsubscribed_at", "UNSUB_TIME"} {
		rows, err := ReadCSV(strings.NewReader("Email," + col + "\n" +
			"gone@example.com,2024-05-06 10:11:12\nhere@example.com,\nstays@example.com,0000-00-00 00:00:00\n"))
		if err != nil || len(rows) != 3 {
			t.Fatalf("%s: %+v %v", col, rows, err)
		}
		if !rows[0].Left || rows[1].Left || rows[2].Left {
			t.Errorf("%s: %+v", col, rows)
		}
	}
}
