// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/claim"
)

// A kept run is for seeing what happened, not a second copy of the content.
func TestAKeptRunBoundsWhatEachStepReturned(t *testing.T) {
	long := strings.Repeat("x", MaxStored*3)
	tr := Trace{Agent: "answers", Goal: "g", Answer: long, Steps: []Step{
		{N: 1, Allowed: true, Result: long}, {N: 2, Allowed: true, Result: "short"}}}
	rec := Keep("run-20260930-0000beef", "dana", "", time.Now(), tr,
		Receipt{Kind: KindRetrieval})

	if n := len(rec.Trace.Steps[0].Result); n > MaxStored+4 {
		t.Errorf("a step kept %d bytes", n)
	}
	if n := len(rec.Trace.Answer); n > MaxStored+4 {
		t.Errorf("the answer kept %d bytes", n)
	}
	if rec.Trace.Steps[1].Result != "short" {
		t.Error("a short result was changed")
	}
	// The run that was just made is not altered by keeping it.
	if len(tr.Steps[0].Result) != len(long) {
		t.Error("keeping a run cut the trace it was made from")
	}
}

func TestARunIsNamedInAWordByHowItEnded(t *testing.T) {
	for want, r := range map[string]Record{
		"complete": {Trace: Trace{Complete: true}, Receipt: Receipt{Did: 2}},
		"refused":  {Trace: Trace{Complete: true}, Receipt: Receipt{Refused: 2}},
		"failed":   {Trace: Trace{Complete: true}, Receipt: Receipt{Did: 1, Failed: 1}},
		"stopped":  {Receipt: Receipt{Did: 1}},
	} {
		if got := r.Outcome(); got != want {
			t.Errorf("%+v is called %q, wanted %q", r.Receipt, got, want)
		}
	}
	for _, bad := range []string{"", "run-2026093-0000beef", "run-20260930-0000BEEF",
		"run-20260930-0000beef.json", "../run-20260930-0000beef"} {
		if ValidRecordID(bad) {
			t.Errorf("%q names a run", bad)
		}
	}
	if !ValidRecordID("run-20260930-0000beef") {
		t.Error("a well-formed identifier was refused")
	}
}

// A pipeline's model step is kept whole: its claims are what the steps
// after it rest on, read back from the record when the run is taken on,
// and cut at MaxStored they read as none, so a writer that waited for a
// person was shown no claim at all.
func TestAKeptRunKeepsAPipelinesClaimsWhole(t *testing.T) {
	var held Claims
	for i := range MaxPipelineClaims {
		quote := fmt.Sprintf("Opening hours are 9 to 5, Monday to Friday, at the branch numbered %d", i)
		held.Stood = append(held.Stood, Claimed{By: "read", Checks: []string{"check: supported: the words say so"},
			Checked: claim.Checked{Text: quote + ".", Spans: []claim.Span{{Source: "page:/about", Start: 0, End: len(quote), Text: quote}}}})
	}
	result := marshalClaims(held)
	if len(result) <= MaxStored {
		t.Fatalf("the claims are %d bytes, which a cut at %d would not reach", len(result), MaxStored)
	}
	long := strings.Repeat("x", MaxStored*3)
	tr := Trace{Agent: "drafter", Goal: "g", Steps: []Step{
		{N: 1, Allowed: true, Action: Action{Op: "read_page"}, Result: long},
		{N: 2, Allowed: true, Stage: "read", Role: RoleReader, Result: result}}}
	rec := Keep("run-20261206-0000beef", "dana", "", time.Now(), tr, Receipt{Kind: KindPipeline})
	if n := len(rec.Trace.Steps[0].Result); n > MaxStored+4 {
		t.Errorf("the page read kept %d bytes", n)
	}
	got, ok := ReadClaims(rec.Trace.Steps[1].Result)
	if !ok || len(got.Stood) != MaxPipelineClaims {
		t.Errorf("the reader's claims, kept, read as %d claims (%v)", len(got.Stood), ok)
	}
}
