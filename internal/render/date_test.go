// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "testing"

// A date in words is shown as words. Asked for as a date it failed the whole
// page, and a year alone was read as seconds and shown as 1 January 1970.
func TestADateInWordsIsShownAsWritten(t *testing.T) {
	for when, words := range map[string]bool{"2026-06-18": false, "2026-06-18T10:00:00Z": false,
		"Friday 18 June": true, "1998": true, "Spring 1998": true, " ": false} {
		m := map[string]any{"date": when}
		derive(m)
		_, asWords := m["date_words"]
		_, asDate := m["date_on"]
		if asWords != words || asDate == words && when != " " {
			t.Errorf("%q: %v", when, m)
		}
	}
}
