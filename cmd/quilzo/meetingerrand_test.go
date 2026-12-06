// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/meeting"
)

// danasStandup is a meeting everybody agreed to, in which Grace Hopper,
// who is dana here, agreed to post the news, and confirmed it.
func danasStandup(t *testing.T, root string) string {
	t.Helper()
	_, spans, err := meeting.Parse("standup.vtt", []byte(standupVTT))
	if err != nil {
		t.Fatal(err)
	}
	m, err := meeting.New("Standup", time.Now(), meeting.Workplace, nil, "vtt", spans, "sam", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.Names() {
		if err := m.Answer(n, "texas", true, "sam", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Link("Grace Hopper", "dana"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write(meeting.Draft{Kind: meeting.Action, Text: "Post that the importer ships on Friday",
		Owner: "Grace Hopper", Anchors: []int{1}}, "sam", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := meeting.At(root).Add(m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

// A commitment handed to an agent carries the meeting with it. The agent
// that posts as declared when dana starts it herself
// (TestARunAPersonStartsStillPostsAsDeclared) waits for a person when it
// carries out what she agreed to in a meeting: what it would send came
// from people who agreed to minutes, not to a social account. Only the
// person who made and confirmed the commitment hands it on, and once the
// words behind it are taken out nobody lets the run go on.
func TestAnErrandsSendOutsideTheMeetingWaitsForAPerson(t *testing.T) {
	root, posted := postingStore(t)
	postingModel(t, "The importer ships on Friday")
	id := danasStandup(t, root)
	ctx := context.Background()

	if run, _, err := handCommitment(ctx, root, id, 1, "poster", asAdmin("dana")); run != "" ||
		err == nil || !strings.Contains(err.Error(), "not confirmed yet") {
		t.Fatalf("an unconfirmed commitment was handed on: %q %v", run, err)
	}
	if err := meeting.At(root).Change(id, func(m *meeting.Meeting) error {
		return m.AnswerCommitment(1, "dana", true, "", time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	if run, _, err := handCommitment(ctx, root, id, 1, "poster", asAdmin("sam")); run != "" ||
		err == nil || !strings.Contains(err.Error(), "handing it on is theirs") {
		t.Fatalf("an administrator handed dana's commitment on: %q %v", run, err)
	}

	run, out, err := handCommitment(ctx, root, id, 1, "poster", asAdmin("dana"))
	if run == "" {
		t.Fatalf("no run: %v", err)
	}
	if len(*posted) != 0 || out.Trace.Waiting == nil {
		t.Fatalf("the errand posted with nobody asked: %v %+v", *posted, out.Trace.Waiting)
	}
	if why := out.Trace.Waiting.Why; !strings.Contains(why, `the meeting "Standup"`) {
		t.Errorf("the hold does not say it is the meeting: %s", why)
	}
	rec, err := loadAgentRun(root, run)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Errand != id+"/1" || rec.By != "dana" || !strings.Contains(rec.Goal, "Post that the importer ships on Friday") ||
		strings.Contains(rec.Goal, "I will write") {
		t.Errorf("the run is kept as %q by %q: %s", rec.Errand, rec.By, rec.Goal)
	}
	m, err := meeting.At(root).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Commitment(1); len(c.Errands) != 1 || c.Errands[0].Run != run || c.Errands[0].Agent != "poster" ||
		c.Errands[0].By != "dana" {
		t.Errorf("the commitment does not say where it went: %+v", c.Errands)
	}
	// A program is not told whose it was.
	if v := m.View(meeting.Program, 0); v.Commitments[0].By != "" || v.Commitments[0].Errands[0].By != "" {
		t.Errorf("a program is told who answered and handed it on: %+v", v.Commitments[0])
	}

	// Grace's words are taken out: there is nothing left to carry out, and
	// letting the post go is refused, while declining it is not.
	if err := meeting.At(root).Change(id, func(m *meeting.Meeting) error {
		e, err := m.Erase("Grace Hopper", time.Now())
		if err == nil && (len(e.Runs) != 1 || e.Runs[0] != run) {
			t.Errorf("the erasure names the runs %v", e.Runs)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	step := out.Trace.Waiting.N
	if _, err := continueAgentRun(ctx, root, run, &agent.Verdict{N: step, Approve: true}, asAdmin("sam")); err == nil ||
		!strings.Contains(err.Error(), "taken out") {
		t.Fatalf("an orphaned errand was let go on: %v", err)
	}
	if len(*posted) != 0 {
		t.Fatalf("it posted: %v", *posted)
	}
	if _, _, err := prepareReplay(root, run, step-1, asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "taken out") {
		t.Errorf("an orphaned errand was run again: %v", err)
	}
	if _, err := continueAgentRun(ctx, root, run, &agent.Verdict{N: step, Approve: false}, asAdmin("sam")); err != nil {
		t.Errorf("declining an orphaned errand: %v", err)
	}
}

// A meeting let go at the end of meeting.keep ends what it started, as one
// deleted by hand does: a run still carrying out one of its commitments is
// asked to stop. It was left to carry on.
func TestAMeetingLetGoAsksItsRunsToStop(t *testing.T) {
	root, _ := accessStore(t)
	id := danasStandup(t, root)
	run, err := newAgentRunID(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAgentRun(root, agent.Record{ID: run, Agent: "poster", State: agent.Running, Errand: id + "/1"}); err != nil {
		t.Fatal(err)
	}
	if err := meeting.At(root).Change(id, func(m *meeting.Meeting) error {
		return m.Handed(1, meeting.Errand{Run: run, Agent: "poster", By: "dana", At: time.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := expireMeetings(root, time.Hour, time.Now().Add(2*time.Hour)); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := os.Stat(stopPath(root, run)); err != nil {
		t.Fatalf("the run carrying out its commitment was not asked to stop: %v", err)
	}
}
