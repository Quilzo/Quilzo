// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/out"
)

// boxedStore is a store whose records go through the box, as the public part's
// do where it shares no files with the log.
func boxedStore(t *testing.T) (root string, leave func(action string)) {
	t.Helper()
	w = out.New(false)
	root = t.TempDir()
	if _, err := makeStore(root); err != nil {
		t.Fatal(err)
	}
	return root, func(action string) {
		t.Helper()
		logIsElsewhere = true
		defer func() { logIsElsewhere = false }()
		if err := recordE(root, audit.Record{Action: action, Resource: "/", Outcome: audit.Success,
			Principal: "visitor", Kind: audit.KindUnknown, Detail: map[string]string{"form": "contact"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func whatWasLogged(t *testing.T, root string) []string {
	t.Helper()
	events, err := auditEntries(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var said []string
	for _, e := range events {
		said = append(said, e.Action)
	}
	return said
}

func TestWhatTheSiteLeavesInTheBoxIsInTheLogOnce(t *testing.T) {
	root, leave := boxedStore(t)
	leave("form.submit")
	leave("member.join")
	if got := whatWasLogged(t, root); len(got) != 0 {
		t.Fatalf("the public part wrote the log itself: %v", got)
	}
	box := &logBox{root: root}
	if n, err := box.take(); n != 2 || err != nil {
		t.Fatalf("took %d, %v", n, err)
	}
	if n, err := box.take(); n != 0 || err != nil {
		t.Fatalf("took %d again, %v", n, err)
	}
	leave("form.submit")
	if n, err := box.take(); n != 1 || err != nil {
		t.Fatalf("took %d of the next, %v", n, err)
	}
	if got := strings.Join(whatWasLogged(t, root), " "); got != "form.submit member.join form.submit" {
		t.Errorf("the log holds %q", got)
	}
	events, _ := auditEntries(root)
	if e := events[0]; e.Detail[logBoxNumber] == "" || e.Detail["form"] != "contact" || e.Detail[logBoxTime] != "" {
		t.Errorf("the entry says %v", e.Detail)
	}
	if rep, err := audit.Check(audit.Read(auditPath(root))); err != nil || !rep.Intact {
		t.Errorf("the chain: %+v %v", rep, err)
	}
}

// A program that stops between writing the log and emptying the box finds the
// box as it was. What is in the log already is not written again.
func TestAStopInTheMiddleOfTakingWritesNothingTwice(t *testing.T) {
	root, leave := boxedStore(t)
	leave("one")
	leave("two")
	b, err := os.ReadFile(logBoxPath(root))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	if err := os.WriteFile(logBoxPath(root), []byte(first+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&logBox{root: root}).take(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logBoxPath(root), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := (&logBox{root: root}).take(); n != 1 || err != nil {
		t.Fatalf("took %d, %v", n, err)
	}
	if got := strings.Join(whatWasLogged(t, root), " "); got != "one two" {
		t.Errorf("the log holds %q", got)
	}
}

func TestALateRecordSaysWhenItHappened(t *testing.T) {
	root, leave := boxedStore(t)
	leave("form.submit")
	b, _ := os.ReadFile(logBoxPath(root))
	then := time.Now().Add(-time.Hour).UTC()
	i := strings.Index(string(b), `"at":"`) + len(`"at":"`)
	j := i + strings.IndexByte(string(b[i:]), '"')
	if err := os.WriteFile(logBoxPath(root), []byte(string(b[:i])+then.Format(time.RFC3339Nano)+string(b[j:])), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&logBox{root: root}).take(); err != nil {
		t.Fatal(err)
	}
	events, _ := auditEntries(root)
	if len(events) != 1 || events[0].Detail[logBoxTime] != then.Format(time.RFC3339) {
		t.Errorf("%+v", events)
	}
}

// A public part somebody has taken over can write anything there. It stops
// nothing after it, and that it was unreadable is on the record.
func TestRubbishInTheBoxIsPassedOverAndSaid(t *testing.T) {
	root, leave := boxedStore(t)
	leave("before")
	f, err := os.OpenFile(logBoxPath(root), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{\n\n{\"n\":\"\"}\n{\"n\":\"x\",\"record\":{\"Action\":\"\"}}\nnot json\n")
	f.Close()
	leave("after")
	if n, err := (&logBox{root: root}).take(); n != 2 || err != nil {
		t.Fatalf("took %d, %v", n, err)
	}
	if got := strings.Join(whatWasLogged(t, root), " "); got != "before after auditlog.unreadable" {
		t.Errorf("the log holds %q", got)
	}
}

func TestAFullBoxRefusesWhatMustBeOnTheRecord(t *testing.T) {
	root, leave := boxedStore(t)
	leave("one")
	if err := os.Truncate(logBoxPath(root), logBoxMost); err != nil {
		t.Fatal(err)
	}
	logIsElsewhere = true
	defer func() { logIsElsewhere = false; auditFaults.Clear() }()
	if err := auditReady(root); err == nil {
		t.Error("an agent may act while nothing can be put on the record")
	}
	if err := recordE(root, audit.Record{Action: "x", Resource: "/", Outcome: audit.Success,
		Principal: "visitor", Kind: audit.KindUnknown}); !errors.Is(err, errLogBoxFull) {
		t.Errorf("a record past the end of the box: %v", err)
	}
	if err := putInLogBox(root, audit.Record{Action: "x"}); err == nil || errors.Is(err, errLogBoxFull) {
		t.Errorf("one the log would refuse: %v", err)
	}
}
