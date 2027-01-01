// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package ical

import (
	"slices"
	"strings"
	"testing"
)

// A city or a country as somebody writes it is the clock there, and what is
// neither is none.
func TestACityIsTheClockThere(t *testing.T) {
	for said, want := range map[string]string{
		"Asia/Kathmandu": "Asia/Kathmandu", "kathmandu": "Asia/Kathmandu", " Kathmandu ": "Asia/Kathmandu", "asia/kathmandu": "Asia/Kathmandu",
		"Nepal": "Asia/Kathmandu", "Nepal Standard Time": "Asia/Kathmandu", "India": "Asia/Kolkata", "london": "Europe/London", "New York": "America/New_York",
		"new  york": "America/New_York", "lima": "America/Lima", "port of spain": "America/Port_of_Spain", "Europe/Zurich": "Europe/Zurich", "zurich": "Europe/Zurich", "UTC": "Etc/UTC",
		"": "", "Local": "", "Nowhere": "", "../etc/passwd": "", "europe/kathmandu": "", "/": "", "काठमाडौं": "", strings.Repeat("x", 5000): "",
	} {
		if got := ClockOf(said); got != want {
			t.Errorf("%.40q is %q, want %q", said, got, want)
		}
	}
	list := Clocks()
	if len(list) < 60 || !slices.Contains(list, "Asia/Kathmandu") || slices.ContainsFunc(list, func(s string) bool { return !strings.Contains(s, "/") }) {
		t.Errorf("the list is %v", list)
	}
	for _, name := range list {
		if ClockOf(name) != name {
			t.Errorf("%s, of the list, is %q", name, ClockOf(name))
		}
	}
}
