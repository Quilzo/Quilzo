// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/out"
)

// A guest is granted from the command line for a time, is listed as one,
// holds nothing else, and answers for no agent.
func TestAGuestIsGrantedForATimeAndIsNothingElse(t *testing.T) {
	root, _ := identityStore(t)
	asOnly(t, root, "dana")
	if err := cmdAuth(root, []string{"grant", "ana", "auditor", "--guest", "--for", "30d"}); err != nil {
		t.Fatal(err)
	}
	p, _ := loadPolicy(root)
	if _, guest := p.GuestUntil("ana", time.Now()); !guest || !p.Evaluate("ana", auth.ActView, auth.AreaLog).Allowed {
		t.Fatalf("the auditor was not granted as a guest: %+v", p.Bindings)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"grant", "fay", "author", "--on", "/blog", "--guest"}, "ends by itself"},
		{[]string{"grant", "fay", "admin", "--guest", "--for", "30d"}, "never publishes or administers"},
		{[]string{"grant", "fay", "analyst", "--guest", "--for", "30d"}, "never publishes or administers"},
		{[]string{"grant", "ana", "author"}, "a guest here until"},
		{[]string{"grant", "sam", "reader", "--guest", "--for", "30d"}, "works here"},
	} {
		if err := cmdAuth(root, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
	if pending, _ := dualStore(root).Pending(time.Now()); len(pending) > 0 {
		t.Errorf("a guest made an administrator was proposed before it was refused: %+v", pending)
	}

	saved := w
	var b bytes.Buffer
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
	err := authList(root)
	w = saved
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Bindings []struct {
			Principal string `json:"principal"`
			Guest     bool   `json:"guest"`
		} `json:"bindings"`
	}
	if err := json.Unmarshal(b.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, row := range list.Bindings {
		if (row.Principal == "ana") != row.Guest {
			t.Errorf("auth list: %+v", row)
		}
	}

	// A guest does not answer for an agent.
	if err := cmdAgent(root, []string{"sponsor", "tidy", "ana"}); err == nil || !strings.Contains(err.Error(), "a guest does not answer") {
		t.Errorf("a guest sponsored an agent: %v", err)
	}
	if canSponsor(root, "ana") || !canSponsor(root, "dana") {
		t.Error("canSponsor")
	}
}

// Internal audit reads the shield's state and the posture from the command
// line, and changes neither.
func TestInternalAuditReadsFromTheCommandLine(t *testing.T) {
	root, _ := identityStore(t)
	asOnly(t, root, "dana")
	if err := cmdAuth(root, []string{"grant", "iris", "internal-audit"}); err != nil {
		t.Fatal(err)
	}
	ts, _ := loadTokens(root)
	secret, _, err := ts.Issue("t", "iris", auth.RoleReader, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	for _, c := range [][]string{{"shield", "status"}, {"posture", "scan"}, {"log"}} {
		if err := authoriseCommand(root, c[0], c[1:]); err != nil {
			t.Errorf("internal audit cannot run %v: %v", c, err)
		}
	}
	for _, c := range [][]string{{"shield", "pause", "tidy"}, {"publish"}, {"auth", "grant", "x", "admin"}, {"posture", "suppress", "x"}} {
		if err := authoriseCommand(root, c[0], c[1:]); err == nil {
			t.Errorf("internal audit may run %v", c)
		}
	}
}
