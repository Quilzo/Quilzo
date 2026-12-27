// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The public part faces everybody, so what only the owner's part does is not
// in it: not switched off there, but absent. Nothing in the source says so,
// since the linker is what leaves it out, and one new call somewhere would
// bring all of it back. So the program itself is read: Go keeps the name of
// each function in it.

// owners are the packages that let people in and change what they may do,
// that write what is published, and that run or bring in what somebody else
// made.
var owners = []string{"accessreview", "admin", "agentbox", "agentexec", "api", "backup", "buildchat", "collab", "connect",
	"dual", "enrol", "evals", "export", "importer", "mcpclient", "oauthas", "oidc", "saml", "schedule", "scim",
	"shell", "siem", "ssf", "webimport"}

// kept is a function another package could call: exported, or a method of
// something exported. What a package does as the program starts stays with
// any of it that is linked, and is none of these.
var kept = regexp.MustCompile(`quilzo/internal/([a-z0-9]+)\.(?:[A-Z]\w*|\(\*?[A-Z]\w*\)\.\w+)`)

// apart says which of the owner's packages a public part has functions of.
func apart(program []byte) error {
	var wrong []string
	of := map[string]bool{}
	for _, m := range kept.FindAllSubmatch(program, -1) {
		pkg := string(m[1])
		if !of[pkg] && slices.Contains(owners, pkg) {
			wrong = append(wrong, string(m[0][len("quilzo/internal/"):]))
		}
		of[pkg] = true
	}
	if !of["public"] {
		return fmt.Errorf("no function of the site was found in the public part, so its functions are not named as this expects")
	}
	if len(wrong) > 0 {
		return fmt.Errorf("the public part holds what only the owner's does: %s", strings.Join(wrong, ", "))
	}
	return nil
}
