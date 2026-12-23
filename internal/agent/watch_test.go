// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"testing"
	"time"
)

// A declaration watched beside the one in force is asked of every call a
// run makes, and what it says otherwise is kept in the step and counted in
// the receipt. Nothing it says is acted on: the run does what the
// declaration in force allows, and is refused what it refuses.
func TestAWatchedDeclarationIsAskedAndNotActedOn(t *testing.T) {
	inForce := replayManifest()
	watched := replayManifest()
	watched.Capabilities = []string{"read_page", "list_pages"} // write_draft goes, list_pages comes
	watched.AskFirst = []string{"crm"}                         // and crm asks first
	s := NewSession(inForce, time.Now)
	r := Runner{
		Decide: script(
			Action{Op: "read_page"},
			Action{Op: "write_draft"},
			Action{Tool: "crm", Input: map[string]any{"host": "crm.example.com"}},
			Action{Op: "list_pages"}, // refused now, allowed by the watched one
			Action{Op: "write_draft"},
			Action{Say: "done"},
		),
		Perform: echoPerform,
		Watch:   Watching(inForce, watched, nil, nil),
	}
	tr, err := r.Run(context.Background(), s, "tidy the books")
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Complete {
		t.Fatalf("the run did not finish: %s", tr.Stopped)
	}
	want := []struct {
		allowed bool
		watched GateVerdict // "" for the same as in force
	}{
		{true, ""},
		{true, GateRefused},
		{true, GateAsks},
		{false, GateAllowed},
		{true, GateRefused},
		{true, ""}, // the answer is asked of nobody
	}
	if len(tr.Steps) != len(want) {
		t.Fatalf("%d steps, want %d", len(tr.Steps), len(want))
	}
	for i, w := range want {
		st := tr.Steps[i]
		if st.Allowed != w.allowed {
			t.Errorf("step %d (%s): allowed is %v, want %v: the watched declaration decided it", st.N, st.Action.Name(), st.Allowed, w.allowed)
		}
		switch {
		case w.watched == "" && st.Watched != nil:
			t.Errorf("step %d (%s): watched says %+v where both decide alike", st.N, st.Action.Name(), *st.Watched)
		case w.watched != "" && (st.Watched == nil || st.Watched.Verdict != w.watched):
			t.Errorf("step %d (%s): watched says %+v, want %s", st.N, st.Action.Name(), st.Watched, w.watched)
		case w.watched == GateRefused && st.Watched.Why == "":
			t.Errorf("step %d: a watched refusal has no reason", st.N)
		}
	}
	rc := tr.Receipt(s)
	if rc.Watched != 4 || len(rc.WouldStop) != 2 || rc.WouldStop[0] != "crm" || rc.WouldStop[1] != "write_draft" {
		t.Errorf("the receipt counts %d watched and would stop %v; want 4 and [crm write_draft], each once", rc.Watched, rc.WouldStop)
	}
	if rc.Did != 4 || rc.Refused != 1 {
		t.Errorf("the receipt says did %d, refused %d; want 4 and 1, as the declaration in force decided", rc.Did, rc.Refused)
	}
	d := rc.Detail()
	if d["watched"] != "4" || d["watched_would_stop"] != "crm,write_draft" {
		t.Errorf("the log's detail says watched %q, would stop %q", d["watched"], d["watched_would_stop"])
	}

	// Unwatched, the receipt says nothing of it.
	s2 := NewSession(inForce, time.Now)
	r.Decide, r.Watch = script(Action{Op: "write_draft"}, Action{Say: "done"}), nil
	tr2, _ := r.Run(context.Background(), s2, "again")
	if tr2.Steps[0].Watched != nil {
		t.Error("an unwatched run recorded a watched ruling")
	}
	if d := tr2.Receipt(s2).Detail(); d["watched"] != "" || d["watched_would_stop"] != "" {
		t.Errorf("an unwatched run's detail has %v", d)
	}
}

// A watched declaration that only lets through what is refused now counts
// the calls, and names none it would stop.
func TestAWatchThatOnlyLoosensStopsNothing(t *testing.T) {
	inForce := replayManifest()
	wider := replayManifest()
	wider.Capabilities = append(wider.Capabilities, "list_pages")
	s := NewSession(inForce, time.Now)
	r := Runner{Decide: script(Action{Op: "list_pages"}, Action{Say: "done"}), Perform: echoPerform,
		Watch: Watching(inForce, wider, nil, nil)}
	tr, err := r.Run(context.Background(), s, "list")
	if err != nil {
		t.Fatal(err)
	}
	d := tr.Receipt(s).Detail()
	if d["watched"] != "1" {
		t.Errorf("watched %q, want 1", d["watched"])
	}
	if v, ok := d["watched_would_stop"]; ok {
		t.Errorf("a watch that stops nothing says it would stop %q", v)
	}
}

// A watched declaration that decides every call alike says nothing.
func TestAWatchThatAgreesSaysNothing(t *testing.T) {
	m := replayManifest()
	same := replayManifest()
	same.Purpose = "keep the books, carefully"
	ask := Watching(m, same, nil, nil)
	for _, a := range []Action{{Op: "read_page"}, {Op: "publish"}, {Tool: "pay", Input: map[string]any{"host": "pay.example.com"}}} {
		if got := ask(Asked{Action: a}); got != nil {
			t.Errorf("%s: %+v", a.Name(), *got)
		}
	}
}
