// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "testing"

// A layout shows the disclosure when it prints it, and not when it only
// asks whether there is one, or prints something whose name begins the same.
func TestShowsDisclosureIsPrintingIt(t *testing.T) {
	for layout, want := range map[string]bool{
		`<p>{{ provenance.disclosure }}</p>`:                                              true,
		`<p>{{provenance.disclosure}}</p>`:                                                true,
		`<p>{{ provenance.disclosure | upper }}</p>`:                                      true,
		`<p>{% raw provenance.disclosure %}</p>`:                                          true,
		`{% if provenance.disclosure %}<p>{{ provenance.disclosure }}</p>{% end %}`:       true,
		`{% if provenance.disclosure %}<p>This page was written by a model.</p>{% end %}`: false,
		`<p>{{ provenance.disclosure_note }}</p>`:                                         false,
		`<p>{{ page.body }}</p>`:                                                          false,
	} {
		if got := ShowsDisclosure(layout); got != want {
			t.Errorf("ShowsDisclosure(%q) = %v, want %v", layout, got, want)
		}
	}
}
