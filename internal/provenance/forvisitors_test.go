// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package provenance

import "testing"

// What visitors get of a page was written by whoever wrote the page: the mark
// that an assistant did is on it there too, and goes when the page is another.
func TestWhatVisitorsGetWasWrittenByTheSameHands(t *testing.T) {
	i := NewIndex()
	i.Records["index"] = Record{ContentHash: "a", SourceType: TrainedAlgorithmicMedia, Author: "an assistant"}
	i.Records["about"] = Record{ContentHash: "older", SourceType: TrainedAlgorithmicMedia}
	pages, theirs := map[string]string{"index": "a", "about": "b", "menu": "m"}, map[string]string{"index": "a2", "about": "b2", "menu": "m2"}
	if !i.ForVisitors(pages, theirs) || i.ForVisitors(pages, theirs) {
		t.Error("it is news once")
	}
	r := i.Records["index"]
	if !r.Of("a") || !r.Of("a2") || r.Of("b") || r.Of("") {
		t.Errorf("it is of %+v", r)
	}
	if i.Records["about"].Visitors != "" || i.Records["menu"].Visitors != "" {
		t.Error("a record of something else was said to be of this page")
	}
	for _, st := range Check(i, map[string]string{"index": "a2"}) {
		if st.Stale {
			t.Errorf("what visitors get is taken for changed since: %+v", st)
		}
	}
}
