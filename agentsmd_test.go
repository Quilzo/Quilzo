// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// AGENTS.md is read by coding agents as the truth about this tree, and an
// agent does not stop to wonder whether a path it was told about still
// exists. So every path and function it names is checked here: a file
// moved or a registration renamed fails this test, not the next agent's
// first change.
func TestAgentsMDNamesWhatTheTreeHas(t *testing.T) {
	doc := read(t, "AGENTS.md")
	paths := regexp.MustCompile("`((?:cmd|internal|docs)/[a-z0-9_/.-]+)`").FindAllStringSubmatch(doc, -1)
	if len(paths) < 8 {
		t.Fatalf("found %d paths in AGENTS.md; the pattern is wrong and a test that reads nothing passes", len(paths))
	}
	for _, m := range paths {
		if _, err := os.Stat(m[1]); err != nil {
			t.Errorf("AGENTS.md names %s, which is not in the tree", m[1])
		}
	}
	// The registration functions it names, in the files it says they are in.
	for fn, file := range map[string]string{
		"func registerCLI(":     "cmd/quilzo/modules.go",
		"func registerScreens(": "internal/admin/modules.go",
		"func registerRoutes(":  "internal/api/modules.go",
		"func Without(":         "internal/register/surface.go",
	} {
		if !strings.Contains(read(t, file), fn) {
			t.Errorf("AGENTS.md sends agents to %s in %s, which is not there", strings.TrimPrefix(fn, "func "), file)
		}
	}
}
