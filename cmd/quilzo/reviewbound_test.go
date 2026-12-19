// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collab"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// aDraftForLee is dana's draft, one person's approval asked for it, with
// lee's token in use: the review lee is about to give.
func aDraftForLee(t *testing.T) (root, dana, lee string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root, dana, lee = twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	page := t.TempDir() + "/p.json"
	if err := os.WriteFile(page, []byte(`{"title":"T","body":"b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "index=" + page, "-m", "first"},
		{"provenance", "set", "index", "--source", "humanEdits", "--author", "dana"},
	} {
		if err := runCmd(t, root, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdReview(root, []string{"require", "1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", lee)
	return root, dana, lee
}

// theDraft is the draft's proposal as publishing reads it, each approval
// judged for whether it holds.
func theDraft(t *testing.T, root string) collab.Proposal {
	t.Helper()
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	prop, _, err := currentProposal(root, s)
	if err != nil {
		t.Fatal(err)
	}
	return *prop
}

// holding is how many of prop's approvals publishing counts.
func holding(prop collab.Proposal) int {
	n := 0
	for _, a := range prop.Approvals {
		if a.Holds {
			n++
		}
	}
	return n
}

// `quilzo review approve` shows the change and its hash and approves
// nothing; with another hash typed back it approves nothing either; with
// the hash it showed it approves, and the approval holds.
func TestAReviewIsApprovedOverTheHashItShows(t *testing.T) {
	root, _, _ := aDraftForLee(t)
	d, err := waitlist.ReviewDecision(theDraft(t, root))
	if err != nil {
		t.Fatal(err)
	}

	said, err := humanOutput(t, func() error { return cmdReview(root, []string{"approve", "--note", "read it"}) })
	var blocked errBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("approve without the hash did not stop at showing it: %v", err)
	}
	if !strings.Contains(said, string(d.Digest())) || !strings.Contains(said, "--surface") {
		t.Errorf("approve without the hash did not show it:\n%s", said)
	}
	if n := len(theDraft(t, root).Approvals); n != 0 {
		t.Fatalf("approve without the hash recorded %d approval(s)", n)
	}

	other := "sha256:" + strings.Repeat("0", 64)
	if err := cmdReview(root, []string{"approve", "--surface", other}); err == nil {
		t.Fatal("an approval over a hash the change does not have was taken")
	}
	if n := len(theDraft(t, root).Approvals); n != 0 {
		t.Fatalf("an approval over another hash recorded %d approval(s)", n)
	}

	if err := approveReview(root, "--note", "read it"); err != nil {
		t.Fatal(err)
	}
	prop := theDraft(t, root)
	if len(prop.Approvals) != 1 || holding(prop) != 1 || prop.Approvals[0].Surface != string(d.Digest()) {
		t.Fatalf("lee's approval over the hash shown does not hold: %+v", prop.Approvals)
	}
	if e := lastEvent(t, root, "review.approve"); e == nil || e.Detail["surface"] != string(d.Digest()) {
		t.Errorf("the record of lee's approval does not name the hash approved: %+v", e)
	}
}

// An approval written into proposals.json, by hand or by anything that can
// write the file, is not counted: not one made up, not lee's copied under
// another name, and not lee's own once the change it was given for reads
// otherwise. Publishing counted whatever the file said.
func TestAnApprovalTheStoreDidNotRecordDoesNotCount(t *testing.T) {
	root, _, _ := aDraftForLee(t)
	if err := approveReview(root, "--note", "read it"); err != nil {
		t.Fatal(err)
	}
	f := &proposalFile{}
	if err := loadJSON(proposalsPath(root), f); err != nil {
		t.Fatal(err)
	}
	draft := theDraft(t, root)
	at := -1
	for i := range f.Proposals {
		if f.Proposals[i].Content == draft.Content {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("the draft's proposal is not in the file")
	}
	lees := f.Proposals[at].Approvals[0]
	write := func(change func(p *collab.Proposal)) {
		t.Helper()
		g := &proposalFile{}
		if err := loadJSON(proposalsPath(root), g); err != nil {
			t.Fatal(err)
		}
		change(&g.Proposals[at])
		if err := saveJSON(proposalsPath(root), g); err != nil {
			t.Fatal(err)
		}
	}

	write(func(p *collab.Proposal) {
		p.Approvals = append(p.Approvals,
			collab.Approval{Content: draft.Content, By: "kim", At: time.Now().Unix(),
				Surface: "sha256:" + strings.Repeat("1", 64), Evidence: "sha256:" + strings.Repeat("2", 64)},
			collab.Approval{Content: draft.Content, By: "sam", At: time.Now().Unix(),
				Surface: lees.Surface, Evidence: lees.Evidence},
			collab.Approval{Content: draft.Content, By: "pat", At: time.Now().Unix()})
	})
	prop := theDraft(t, root)
	if holding(prop) != 1 || len(prop.Unchecked()) != 3 {
		t.Fatalf("approvals the store did not record are counted: %d hold of %+v", holding(prop), prop.Approvals)
	}
	said, err := humanOutput(t, func() error { return cmdReview(root, []string{"status"}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"kim", "sam", "pat"} {
		if strings.Contains(said, who+" approved") {
			t.Errorf("review status lists %s's approval, which the store never recorded:\n%s", who, said)
		}
	}

	write(func(p *collab.Proposal) { p.Message = "something else entirely" })
	if prop := theDraft(t, root); holding(prop) != 0 {
		t.Fatalf("lee's approval still counts for a change that reads otherwise than the one lee approved: %+v",
			prop.Approvals)
	}
}
