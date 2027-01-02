// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package material

import (
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"
)

var write = flag.Bool("write", false, "write tokens.css as the admin's stylesheet has it now")

var (
	remark = regexp.MustCompile(`(?s)/\*.*?\*/`)
	value  = regexp.MustCompile(`(--[a-z0-9-]+):\s*([^;]+);`)
)

// values are the design's, out of a stylesheet's first block of them.
func values(t *testing.T, css string) []string {
	t.Helper()
	_, css, _ = strings.Cut(css, "\n:root {")
	css, _, ok := strings.Cut(css, "\n}\n")
	if !ok {
		t.Fatal("no block of values")
	}
	var out []string
	for _, m := range value.FindAllStringSubmatch(remark.ReplaceAllString(css, ""), -1) {
		out = append(out, "  "+m[1]+": "+strings.Join(strings.Fields(m[2]), " ")+";")
	}
	return out
}

func TestTheDesignIsTheAdmins(t *testing.T) {
	b, err := os.ReadFile("../admin/assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	want := values(t, string(b))
	if len(want) < 150 {
		t.Fatalf("%d values were read from the admin's stylesheet", len(want))
	}
	if *write {
		head, _, _ := strings.Cut(Tokens, "\n  --")
		if err := os.WriteFile("tokens.css", []byte(head+"\n"+strings.Join(want, "\n")+"\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got := values(t, Tokens)
	if a, b := strings.Join(got, "\n"), strings.Join(want, "\n"); a != b {
		t.Errorf("the design here is not the admin's: go test ./internal/material -write\n%d values, the admin has %d", len(got), len(want))
	}
}

func TestTheTypefaceIsThere(t *testing.T) {
	if len(Font) < 10<<10 || string(Font[:4]) != "wOF2" {
		t.Errorf("%d bytes that are no typeface", len(Font))
	}
}
