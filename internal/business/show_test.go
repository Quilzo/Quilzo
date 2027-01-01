// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"strings"
	"testing"
	"time"
)

// A part that shows one thing shows that and nothing of the rest, and one with
// nothing to show is not there.
func TestAPartShowsWhatItIsFor(t *testing.T) {
	now := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	full, err := Details{}.With(map[string]string{"reach": Visit, "phone": "+44 113 496 0000", "email": "ada@mill.example", "owner": "Ada Hart",
		"street": "12 Mill Lane", "town": "Leeds", "hours": "Mon-Fri 8-17; Sat 9-13", "special": "2027-01-05: closed"})
	if err != nil {
		t.Fatal(err)
	}
	for show, want := range map[string][2]string{
		OnlyReach: {"+44 113 496 0000|12 Mill Lane|ada@mill.example", "Ada Hart|08:00|5 January"},
		OnlyHours: {"08:00|5 January", "+44 113|Mill Lane|Ada Hart|ada@"},
		OnlyOwner: {"Ada Hart|ada@mill.example", "+44 113|Mill Lane|08:00"},
	} {
		got := Only(show, full.Shown("Hart's Bakery", now))
		says, _ := got["plain"].(string)
		for _, w := range strings.Split(want[0], "|") {
			if !strings.Contains(says, w) {
				t.Errorf("%s does not say %q: %s", show, w, says)
			}
		}
		for _, w := range strings.Split(want[1], "|") {
			if strings.Contains(says, w) {
				t.Errorf("%s says %q as well: %s", show, w, says)
			}
		}
		if !full.Says(show) {
			t.Errorf("%s: nothing to show", show)
		}
	}
	bare := Details{Name: "Hart's Bakery", Reach: Visit, Kind: "bakery"}
	for _, show := range []string{"", OnlyReach, OnlyHours, OnlyOwner} {
		if bare.Says(show) || Only(show, bare.Shown("Hart's Bakery", now)) != nil {
			t.Errorf("%q shows something of a card that says only a name", show)
		}
	}
	// Mail alone does not say who runs it.
	if Only(OnlyOwner, map[string]any{"email": "ada@mill.example"}) != nil {
		t.Error("a part on who runs it has only an address to write to")
	}
}
