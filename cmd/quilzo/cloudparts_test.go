// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/gateway"
)

// sharedList is a list of names in cloud/share.js.
func sharedList(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("../../cloud/share.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\b` + name + ` = \[([^\]]*)\]`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("cloud/share.js has no list called %s", name)
	}
	var out []string
	for _, q := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, q[1])
	}
	slices.Sort(out)
	return out
}

// What the public part keeps on somebody's own account at a platform is what
// the confined site may write on a computer, and the box its records wait in.
func TestTheFrontKeepsWhatTheConfinedSiteWrites(t *testing.T) {
	const root = "/s"
	dirs, _ := siteWritable(root)
	want := map[string]bool{}
	for _, d := range append(dirs, filepath.Dir(logBoxPath(root))) {
		rel, err := filepath.Rel(root, d)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("%s: %v", d, err)
		}
		want[filepath.ToSlash(rel)] = true
	}
	got := sharedList(t, "FRONT")
	for _, d := range got {
		if !want[d] {
			t.Errorf("the front keeps %s, which the site may not write", d)
		}
		delete(want, d)
	}
	for d := range want {
		t.Errorf("the site writes %s, and cloud/share.js does not have the front keep it", d)
	}
}

// neverGiven are what decides who may do what, and what nobody published.
var neverGiven = []string{"policy.json", "tokens.json", "passkeys.json", "mfa.json", "enrolments.json", "lockout.json",
	"apps.json", "audit.jsonl", "refs/draft", "dual.json", "schedule.json", "connect", "signins", "agents"}

func TestTheFrontIsGivenNothingThatDecidesAccess(t *testing.T) {
	given := sharedList(t, "GIVEN")
	for _, f := range given {
		for _, no := range neverGiven {
			if f == no || strings.HasPrefix(f, no+"/") {
				t.Errorf("the front is given %s", f)
			}
		}
	}
	// And each is a file the program knows, by the name it has here.
	var code strings.Builder
	files, _ := filepath.Glob("*.go")
	more, _ := filepath.Glob("../../internal/*/*.go")
	for _, f := range append(files, more...) {
		if !strings.HasSuffix(f, "_test.go") {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			code.Write(b)
		}
	}
	for _, f := range given {
		if f != "refs/live" && !strings.Contains(code.String(), `"`+filepath.Base(f)+`"`) {
			t.Errorf("no code names %s", f)
		}
	}
}

// Of the sealed credentials, the front is given those these fields name.
func TestTheFieldsThatNameACredentialAreWhatTheFrontIsGivenBy(t *testing.T) {
	names := sharedList(t, "NAMES")
	tag := func(v any, field string) string {
		f, ok := reflect.TypeOf(v).FieldByName(field)
		if !ok {
			t.Fatalf("%T has no %s", v, field)
		}
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		return tag
	}
	want := []string{tag(assistant.Assistant{}, "IdentitySecret"), tag(gateway.Route{}, "KeySecret")}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("cloud/share.js looks for %v, and they are called %v", names, want)
	}
}
