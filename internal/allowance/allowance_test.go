// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package allowance

import (
	"testing"
	"time"
)

func TestADayIsMeasuredInWords(t *testing.T) {
	now := time.Date(2026, 12, 27, 23, 30, 0, 0, time.FixedZone("", 3600)) // 22:30 UTC
	m, err := Measure([]byte(`[{"day":"2026-12-27","asked":900,"ms":5400000,"read":120000,"written":4000,"size":52428800},
	  {"day":"2026-12-27","asked":11100,"ms":19800000,"read":80000,"written":1000,"size":10485760}]`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []MeterLine{{"Time awake", "7.0 hours of about 28 hours", 24, false}, {"Requests", "12,000 of 100,000", 12, false},
		{"Changes written", "5,000 of 100,000", 5, false}, {"Things read", "200,000 of 5,000,000", 4, false},
		{"Space", "60 MB of files, pages and records", 4, true}}
	for i, l := range m.Lines {
		if l != want[i] {
			t.Errorf("%+v, not %+v", l, want[i])
		}
	}
	if m.Percent != 24 || m.Near() || !m.Again.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("%+v", m)
	}
	// Yesterday's count is not today's, and space is always.
	m, _ = Measure([]byte(`[{"day":"2026-12-26","asked":99999,"ms":90000000,"size":966000000}]`), now)
	if m.Lines[1].Percent != 0 || m.Lines[4].Percent != 89 || !m.Near() || m.Full() {
		t.Errorf("%+v", m)
	}
	if _, err := Measure([]byte(`null and void`), now); err == nil {
		t.Error("anything is a measure")
	}
}
