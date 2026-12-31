// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package provenance

import (
	"slices"
	"testing"
)

// TestAChangeByHandIsRecorded: what a person changes by hand is recorded as
// theirs, a model's words stay marked, and words nobody accounted for stay so.
func TestAChangeByHandIsRecorded(t *testing.T) {
	idx := NewIndex()
	for page, r := range map[string]Record{
		"mine":     {ContentHash: "m1", SourceType: HumanEdits, Author: "ann"},
		"template": {ContentHash: "t1", SourceType: AlgorithmicMedia, Author: "ann"},
		"model": {ContentHash: "a1", SourceType: TrainedAlgorithmicMedia, Model: "some-model", Author: "ann",
			ReviewedBy: "bo", ReviewedAt: 5, ReviewNote: "read"},
		"still":      {ContentHash: "s1", SourceType: TrainedAlgorithmicMedia, Model: "some-model", Author: "ann"},
		"stalehuman": {ContentHash: "older", SourceType: HumanEdits, Author: "ann"},
		"stalemodel": {ContentHash: "older", SourceType: TrainedAlgorithmicMedia, Model: "some-model", Author: "ann"},
	} {
		if err := idx.Set(page, r); err != nil {
			t.Fatal(err)
		}
	}
	was := map[string]string{"mine": "m1", "template": "t1", "model": "a1", "still": "s1", "stalehuman": "h1",
		"stalemodel": "x1", "unknown": "u1"}
	now := map[string]string{"mine": "m2", "template": "t2", "model": "a2", "still": "s1", "stalehuman": "h2",
		"stalemodel": "x2", "unknown": "u2", "new": "n1"}
	got := idx.ByHand(was, now, "cy", 9)
	if want := []string{"mine", "model", "new", "stalemodel", "template"}; !slices.Equal(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	for page, want := range map[string]SourceType{"mine": HumanEdits, "template": HumanEdits, "new": HumanEdits,
		"model": CompositeWithTrainedAlgorithmicMedia, "stalemodel": CompositeWithTrainedAlgorithmicMedia} {
		r, _ := idx.Get(page)
		if r.SourceType != want || r.ContentHash != now[page] || r.Author != "cy" || r.At != 9 {
			t.Errorf("%s: %+v", page, r)
		}
	}
	if r, _ := idx.Get("model"); r.Model != "some-model" || r.ReviewedBy != "" || r.ReviewRecorded() || r.Disclosure() == "" {
		t.Errorf("a model's words a person changed: %+v", r)
	}
	if r, _ := idx.Get("still"); r.ContentHash != "s1" || r.Author != "ann" {
		t.Errorf("a page nobody changed was recorded again: %+v", r)
	}
	if r, _ := idx.Get("stalehuman"); r.ContentHash != "older" {
		t.Errorf("words nobody accounted for were given to somebody: %+v", r)
	}
	if _, ok := idx.Get("unknown"); ok {
		t.Error("a page with no record was given one by a change to part of it")
	}
	if got := idx.ByHand(was, now, " ", 9); got != nil {
		t.Errorf("nobody changed %v", got)
	}
}
