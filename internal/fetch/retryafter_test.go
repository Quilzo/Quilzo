// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"math"
	"testing"
	"time"
)

// Retry-After in both its forms, measured from the moment given rather
// than the wall clock, never negative and never overflowing.
func TestRetryAfterReadsBothFormsFromTheMomentGiven(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Duration{
		"0":                             0,
		" 120 ":                         2 * time.Minute,
		"Wed, 02 Dec 2026 10:00:30 GMT": 30 * time.Second,
		"Wed, 02 Dec 2026 09:59:00 GMT": 0,
		"99999999999999999999":          time.Duration(math.MaxInt64/time.Second) * time.Second, // a very long time
		"9223372036854775807":           time.Duration(math.MaxInt64/time.Second) * time.Second,
	} {
		got, ok := RetryAfter(header, now)
		if want < 0 {
			if ok {
				t.Errorf("%q read as %s", header, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%q: %s %v, want %s", header, got, ok, want)
		}
	}
	for _, header := range []string{"", "-5", "soon", "1.5", "02 Dec 2026"} {
		if got, ok := RetryAfter(header, now); ok {
			t.Errorf("%q read as %s", header, got)
		}
	}
}
