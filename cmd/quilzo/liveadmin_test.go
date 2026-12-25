// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"regexp"
	"testing"
)

// Every topic a screen is about is one this program knows the place of, and
// every place is some screen's: a topic spelled differently in the two would
// leave a screen that never changes, and say nothing.
func TestEveryTopicOfAScreenHasAPlace(t *testing.T) {
	src, err := os.ReadFile("../../internal/admin/live.go")
	if err != nil {
		t.Fatal(err)
	}
	table := regexp.MustCompile(`(?s)var liveAbout = map\[string\]\[\]string\{(.*?)\n\}`).FindSubmatch(src)
	if table == nil {
		t.Fatal("the table of screens is not where it was")
	}
	look, asked := looks(t.TempDir()), map[string]bool{}
	for _, row := range regexp.MustCompile(`"[^"]+":\s+\{([^}]*)\}`).FindAllSubmatch(table[1], -1) {
		for _, m := range regexp.MustCompile(`"([a-z]+)"`).FindAllSubmatch(row[1], -1) {
			asked[string(m[1])] = true
		}
	}
	if len(asked) < 8 {
		t.Fatalf("only %d topics read from the table: %v", len(asked), asked)
	}
	for topic := range asked {
		if len(look(topic)) == 0 {
			t.Errorf("a screen is about %q, and nothing says where that is", topic)
		}
	}
	mine, err := os.ReadFile("liveadmin.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`(?m)^\t\t"([a-z]+)": `).FindAllSubmatch(mine, -1) {
		if !asked[string(m[1])] {
			t.Errorf("%q has a place, and no screen is about it", m[1])
		}
	}
}
