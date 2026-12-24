// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io/fs"
	"regexp"
	"testing"
)

// A label names the control inside it, and a button inside one is named by
// the label rather than by its own words: the audit log's Filter and the
// records' Search had no name at all for somebody who hears the screen, and
// software that finds a button by its name could not find them.
func TestNoButtonStandsInsideALabel(t *testing.T) {
	label := regexp.MustCompile(`(?s)<label\b.*?</label>`)
	button := regexp.MustCompile(`<button\b|<input[^>]*type="?(submit|button|reset)`)
	names, err := fs.Glob(assets, "assets/*.html")
	if err != nil || len(names) < 50 {
		t.Fatalf("%d screens read: %v", len(names), err)
	}
	seen := 0
	for _, name := range names {
		b, err := assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range label.FindAllString(string(b), -1) {
			seen++
			if button.MatchString(l) {
				t.Errorf("%s has a button inside a label: %s", name, l)
			}
		}
	}
	if seen < 100 {
		t.Errorf("only %d labels were found, so nothing was checked", seen)
	}
}
