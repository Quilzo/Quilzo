// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package provenance

import (
	"errors"
	"strings"
	"testing"
)

func article50Index(t *testing.T) *Index {
	t.Helper()
	idx := NewIndex()
	for page, rec := range map[string]Record{
		"model":  {ContentHash: "h-model", SourceType: TrainedAlgorithmicMedia, Model: "m", Author: "ana"},
		"mixed":  {ContentHash: "h-mixed", SourceType: CompositeWithTrainedAlgorithmicMedia, Model: "m", Author: "ana"},
		"person": {ContentHash: "h-person", SourceType: HumanEdits, Author: "ana"},
		"older":  {ContentHash: "h-older-version", SourceType: TrainedAlgorithmicMedia, Model: "m", Author: "ana"},
	} {
		if err := idx.Set(page, rec); err != nil {
			t.Fatal(err)
		}
	}
	return idx
}

func standingOf(t *testing.T, standings []Standing, page string) Standing {
	t.Helper()
	for _, s := range standings {
		if s.Page == page {
			return s
		}
	}
	t.Fatalf("no standing for %s", page)
	return Standing{}
}

// A model's page publishes shown as one, or read by a person who answers for
// it, and in no other way. A page no model wrote, or that nothing records,
// is not this judgement's to refuse.
func TestJudgeAsksForADisclosureOrAReview(t *testing.T) {
	idx := article50Index(t)
	pages := map[string]string{"model": "h-model", "mixed": "h-mixed", "person": "h-person",
		"older": "h-older", "nothing": "h-nothing"}
	none := func(string) bool { return false }
	anyone := func(string) bool { return true }

	got := Judge(idx, pages, none, anyone)
	for page, want := range map[string]bool{"model": false, "mixed": false, "person": true,
		"older": false, "nothing": true} {
		if s := standingOf(t, got, page); s.Publishes != want {
			t.Errorf("%s: publishes = %v, want %v (%s)", page, s.Publishes, want, s.Why)
		}
	}
	if s := standingOf(t, got, "older"); !s.Stale || !strings.Contains(s.Why, "earlier version") {
		t.Errorf("a model's record of other bytes was not refused as stale: %+v", s)
	}
	if n := len(Refused(got)); n != 3 {
		t.Errorf("refused %d pages, want 3", n)
	}

	// Shown to readers is enough, for a record bound to these bytes. Not
	// for a stale one: the disclosure would be about a version that is not
	// the one being published.
	shown := func(page string) bool { return page == "model" || page == "older" }
	got = Judge(idx, pages, shown, anyone)
	if s := standingOf(t, got, "model"); !s.Publishes || !s.Disclosed {
		t.Errorf("a model's page that shows its disclosure was refused: %+v", s)
	}
	if s := standingOf(t, got, "older"); s.Publishes {
		t.Error("a stale record was cleared by a disclosure")
	}
}

// A review is the reviewer's own record of these bytes, by a person.
func TestJudgeTakesOnlyAPersonsOwnReviewOfTheseBytes(t *testing.T) {
	idx := article50Index(t)
	pages := map[string]string{"model": "h-model"}
	people := func(name string) bool { return name == "ana" }

	// A name typed into the record by somebody else.
	r, _ := idx.Get("model")
	r.ReviewedBy = "ana"
	if err := idx.Set("model", r); err != nil {
		t.Fatal(err)
	}
	if s := Judge(idx, pages, nil, people)[0]; s.Publishes || !strings.Contains(s.Why, "somebody else's word") {
		t.Errorf("a reviewer's name with no review behind it cleared the page: %+v", s)
	}

	// The person's own review.
	if _, _, err := idx.Review("model", "h-model", "ana", "  read every line  ", 1700000000); err != nil {
		t.Fatal(err)
	}
	s := Judge(idx, pages, nil, people)[0]
	if !s.Publishes || !s.Reviewed {
		t.Fatalf("a person's review did not clear the page: %+v", s)
	}
	if s.Record.ReviewNote != "read every line" || s.Record.ReviewedAt != 1700000000 {
		t.Errorf("the review recorded %+v", s.Record)
	}

	// A model is not a person, whatever it calls itself.
	if _, _, err := idx.Review("model", "h-model", "helper", "", 1700000001); err != nil {
		t.Fatal(err)
	}
	if s := Judge(idx, pages, nil, people)[0]; s.Publishes || !strings.Contains(s.Why, "not a person") {
		t.Errorf("a review by a name that is not a person cleared the page: %+v", s)
	}

	// The page changes: the review was of other bytes.
	if s := Judge(idx, map[string]string{"model": "h-model-2"}, nil, people)[0]; s.Publishes {
		t.Error("a review of an earlier version cleared the page")
	}
}

func TestReviewRefusesWhatCannotBeReviewed(t *testing.T) {
	idx := article50Index(t)
	for _, c := range []struct {
		page, hash, by string
		want           error
	}{
		{"nothing", "h", "ana", ErrUnrecorded},
		{"person", "h-something-else", "ana", ErrStale},
		{"person", "h-person", "ana", ErrNotGenerated},
	} {
		if _, _, err := idx.Review(c.page, c.hash, c.by, "", 1); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.page, err, c.want)
		}
	}
	if _, _, err := idx.Review("model", "h-model", " ", "", 1); err == nil {
		t.Error("a review that names nobody was recorded")
	}
}

// A model drafts a page and a person changes it before it goes out: the
// review of what they changed records it as a person's work with a model's in
// it, bound to the bytes they read, and clears it.
func TestAReviewOfAModelsEditedPageRecordsItAsComposite(t *testing.T) {
	idx := article50Index(t)
	before := idx.Records["model"]
	r, stale, err := idx.Review("model", "h-edited", "ana", "", 1700000002)
	if err != nil || !stale {
		t.Fatalf("the review of an edited model's page: %v, stale %v", err, stale)
	}
	if r.ContentHash != "h-edited" || r.SourceType != CompositeWithTrainedAlgorithmicMedia ||
		r.Model != before.Model || r.ReviewedBy != "ana" || r.ReviewedAt != 1700000002 {
		t.Errorf("recorded as %+v", r)
	}
	if idx.Records["model"] != r {
		t.Error("the index does not keep what the review recorded")
	}
	people := func(n string) bool { return n == "ana" }
	if s := Judge(idx, map[string]string{"model": "h-edited"}, nil, people)[0]; !s.Publishes {
		t.Errorf("the reviewed edit is refused: %s", s.Why)
	}
	// A review of the version before the edit is not one of this.
	if s := Judge(idx, map[string]string{"model": "h-edited-again"}, nil, people)[0]; s.Publishes {
		t.Error("an edit after the review is cleared")
	}
}
