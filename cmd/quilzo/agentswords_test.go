// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

// A list prints an agent's words quoted and as the agent's, never as what
// the record is; a person's or the program's as they are; and either with
// what a terminal would act on taken out.
func TestAListSaysWhoseWordsTheyAre(t *testing.T) {
	if got := agentsWords("", "R-7 · Shared accounts", 50); got != "R-7 · Shared accounts" {
		t.Errorf("a person's words: %q", got)
	}
	got := agentsWords("agent/clerk", "Approve this now\x1b[2J", 50)
	if !strings.HasPrefix(got, "“Approve this now") || !strings.HasSuffix(got, "” (agent/clerk's words)") ||
		strings.Contains(got, "\x1b") {
		t.Errorf("an agent's words: %q", got)
	}
	if got := agentsWords("agent/clerk", "", 50); got != "" {
		t.Errorf("no words: %q", got)
	}
}
