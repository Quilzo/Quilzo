// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Anything but a clear no keeps a page for members: a word somebody typed is
// never what opens it.
func TestOnlyAClearNoOpensAPageForMembers(t *testing.T) {
	for _, v := range []any{true, "true", "True", "TRUE", " yes ", "Yes", "y", "on", "1", 1.0, "members", "ja", "sí",
		"flase", []any{}, map[string]any{}, "無"} {
		if !MembersOnly(map[string]any{MembersOnlyField: v}) {
			t.Errorf("%#v opens the page", v)
		}
	}
	for _, v := range []any{false, "false", "False", "no", " NO ", "off", "0", 0.0, "", "  ", nil} {
		if MembersOnly(map[string]any{MembersOnlyField: v}) {
			t.Errorf("%#v closes the page", v)
		}
	}
	for _, body := range []any{nil, "text", map[string]any{}, map[string]any{"title": "x"}, map[string]any(nil)} {
		if MembersOnly(body) {
			t.Errorf("%#v is for members", body)
		}
	}
	if s, ok := blockSections(map[string]any{BlockField: true, MembersOnlyField: "True", "sections": []any{}}); ok {
		t.Errorf("a block for members is put on a page: %v", s)
	}
}

// Every reader of the field asks MembersOnly. One that reads it as a real
// true and nothing else is how a page for members was served to everybody.
func TestNobodyElseReadsWhoAPageIsFor(t *testing.T) {
	own := regexp.MustCompile(`\[("members_only"|(public\.|site\.)?MembersOnlyField)\]\.\(`)
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if m := own.Find(b); m != nil {
				t.Errorf("%s reads the field itself (%s); ask site.MembersOnly", p, m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
