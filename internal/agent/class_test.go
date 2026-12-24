// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/dataclass"
)

// A run's label is the highest class it has read and never goes down; what
// is above internal is private as well, for the breaker.
func TestARunsLabelOnlyRises(t *testing.T) {
	s := NewSession(poster(), nil)
	if s.Class() != "" {
		t.Fatalf("a run that read nothing is labelled %q", s.Class())
	}
	s.ReadClass(dataclass.Internal, "the controls")
	if s.Class() != dataclass.Internal || len(s.Private()) != 0 {
		t.Fatalf("%q %v", s.Class(), s.Private())
	}
	s.ReadClass(dataclass.Restricted, "the incidents")
	s.ReadClass(dataclass.Confidential, "the vendors")
	s.ReadClass("secret", "nothing")
	if s.Class() != dataclass.Restricted {
		t.Fatalf("labelled %q after reading restricted, then confidential", s.Class())
	}
	if p := s.Private(); len(p) != 2 || p[0] != "the incidents" || p[1] != "the vendors" {
		t.Fatalf("private: %v", p)
	}
	// The one message a run is about raises the label as any read does, and
	// is nobody else's to keep from anybody.
	one := NewSession(poster(), nil)
	one.ReadTheirs(dataclass.Restricted)
	one.ReadTheirs("secret")
	if one.Class() != dataclass.Restricted || len(one.Private()) != 0 {
		t.Fatalf("after one person's own words: %q %v", one.Class(), one.Private())
	}
	d := NewSession(poster(), nil)
	d.Inherit(s)
	if d.Class() != dataclass.Restricted {
		t.Fatalf("a delegate starts labelled %q", d.Class())
	}
	// What a delegate read, it hands back: its supervisor is labelled with
	// it, so the supervisor's next model call is one that accepts it.
	sup, del := NewSession(poster(), nil), NewSession(poster(), nil)
	del.Inherit(sup)
	del.ReadClass(dataclass.Confidential, "a vendor's report")
	sup.Fold(del)
	if sup.Class() != dataclass.Confidential {
		t.Fatalf("a supervisor whose delegate read confidential data is labelled %q", sup.Class())
	}
}

// Every model call the run makes carries its label as it stands when the
// call is made, and the record keeps it, so a run continued from its
// record carries it on.
func TestEveryModelCallCarriesWhatTheRunHasRead(t *testing.T) {
	var floors []dataclass.Class
	turn := 0
	decide := func(ctx context.Context, _ string, _ []Observation) (Action, error) {
		floors = append(floors, dataclass.Floor(ctx))
		turn++
		if turn == 1 {
			return Action{Op: "read_page", Input: map[string]any{"page": "index"}}, nil
		}
		return Action{Say: "done"}, nil
	}
	s := NewSession(poster(), nil)
	r := Runner{RunID: "run-1", Decide: decide, Perform: func(context.Context, Action) (string, error) {
		s.ReadClass(dataclass.Confidential, "a vendor's report")
		return "read", nil
	}}
	tr, err := r.Run(context.Background(), s, "read it")
	if err != nil {
		t.Fatal(err)
	}
	if len(floors) != 2 || floors[0] != "" || floors[1] != dataclass.Confidential {
		t.Fatalf("the model calls carried %v", floors)
	}
	if tr.Class != dataclass.Confidential {
		t.Fatalf("the record says %q", tr.Class)
	}
	if rc := tr.Receipt(s); rc.Class != dataclass.Confidential || rc.Detail()["class"] != "confidential" {
		t.Fatalf("the receipt says %q, %v", rc.Class, rc.Detail())
	}
	if _, said := (Trace{}).Receipt(nil).Detail()["class"]; said {
		t.Fatal("a run that read nothing classed has a class in its record")
	}

	// Run again from before it finished, with nothing read since, it is
	// still so: the record cannot say which step read what.
	up, err := tr.Upto(1)
	if err != nil || up.Class != dataclass.Confidential {
		t.Fatalf("cut back, the label is %q (%v)", up.Class, err)
	}
	floors = nil
	turn = 1
	again := NewSession(poster(), nil)
	r.Perform = func(context.Context, Action) (string, error) { return "", nil }
	if _, err := r.Continue(context.Background(), again, up, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if again.Class() != dataclass.Confidential || len(floors) == 0 || floors[0] != dataclass.Confidential {
		t.Fatalf("continued: labelled %q, calls carried %v", again.Class(), floors)
	}
}
