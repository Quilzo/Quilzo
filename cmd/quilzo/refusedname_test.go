// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
)

// actionName is how an act is named in the log.
var actionName = regexp.MustCompile(`^[a-z0-9_]+([.-][a-z0-9_]+)*$`)

// An act refused for want of a right has the name it has when it is done.
// "token issue" was refused and "token.issue" done, so an alert on the one
// missed the other; and what followed the command went in too, a person's
// name among it.
func TestARefusedActHasTheNameOfTheAct(t *testing.T) {
	for line, want := range map[string]string{
		"token issue deploy --principal kim": "token.issue",
		"auth grant kim admin":               "auth.granted",
		"auth enrol kim":                     "enrol.issued",
		"env promote draft production":       "env.promote",
		"publish":                            "publish",
		"records recipes add":                "records.write",
		"record recipes add":                 "records.write",
		"webhooks add https://example.com":   "webhook.add",
		"integrations pin crm":               "integration.pinned",
		"auditlog witness add w.example":     "auditlog.witness.added",
		"share about":                        "share.created",
		"config set session.max 4h":          "config.set",
	} {
		f := strings.Fields(line)
		if got := refusedName(f[0], f[1:]); got != want {
			t.Errorf("quilzo %s is refused as %q, and done as %q", line, got, want)
		}
	}
	root, _, _ := twoAdmins(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	if err := authoriseCommand(root, "auth", []string{"grant", "kim", "admin"}); err == nil {
		t.Fatal("a grant by nobody was let through")
	}
	e := lastEvent(t, root, "auth.granted")
	if e == nil || e.Outcome != audit.Denied {
		t.Fatalf("the refused grant is not in the log as one: %+v", e)
	}
}

// Every subcommand the help offers is refused under a name an act has, not
// under the command's word where the act is recorded a little differently:
// "redirect.add" beside "redirect.added".
func TestNoRefusedActHasAWordOfItsOwn(t *testing.T) {
	acts := map[string]bool{}
	quoted := regexp.MustCompile(`"([a-z0-9_]+(?:\.[a-z0-9_-]+)+)"`)
	for _, dir := range []string{".", "../../internal/admin", "../../internal/engagement"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "refusedname.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range quoted.FindAllSubmatch(b, -1) {
				acts[string(m[1])] = true
			}
		}
	}
	for words, name := range refusedAs {
		if !acts[name] {
			t.Errorf("%q is refused as %q, which nothing records", words, name)
		}
	}
	var cmds []string
	for key := range commandNeeds {
		if c, _, _ := strings.Cut(key, " "); !slices.Contains(cmds, c) && !strings.HasPrefix(c, "-") {
			cmds = append(cmds, c)
		}
	}
	slices.Sort(cmds)
	// Lists the witnesses, where auditlog.witnessed is a head being signed.
	acts["auditlog.witness"] = true
	for _, cmd := range cmds {
		for _, sub := range append([]string{""}, helpSubcommandsOf([]string{cmd})...) {
			var args []string
			if sub != "" {
				args = []string{sub}
			}
			name := refusedName(cmd, args)
			if !actionName.MatchString(name) {
				t.Errorf("quilzo %s %s is refused as %q", cmd, sub, name)
			}
			if acts[name] {
				continue
			}
			for _, done := range []string{name + "d", name + "ed", name + name[len(name)-1:] + "ed", name + "n",
				strings.TrimSuffix(name, "y") + "ied"} {
				if acts[done] {
					t.Errorf("quilzo %s %s is refused as %q, and done as %q", cmd, sub, name, done)
				}
			}
		}
	}
}
