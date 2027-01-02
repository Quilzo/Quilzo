// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package egress_test

import "github.com/quilzo/quilzo/internal/egress"

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Nothing reaches the network except through this package.
//
// A boundary a new feature can quietly step over is a boundary for exactly as
// long as nobody adds a feature. Before this existed there were six places
// constructing an HTTP client — internal/fetch and four others — and no list
// of them, so the question "what would this program talk to" was answered by
// reading all of it.
//
// So this reads all of it, once, and fails when a seventh appears. The same
// shape as the privilege table and the crypto inventory: a capability that is
// not written down is one nobody reviewed.
func TestNothingReachesTheNetworkOutsideThisPackage(t *testing.T) {
	// Each exemption is a real one, and each says why. A pattern-based excuse
	// would also excuse the next thing that happens to match it.
	exempt := map[string]string{
		"internal/egress/egress.go": "this package is the boundary",
		"internal/fetch/fetch.go": "builds a transport with its own address " +
			"rules — SSRF checks, per-hop revalidation — and calls " +
			"egress.Allowed in front of its dialler, which a test below checks",
		"internal/fetch/speaking.go": "the same boundary for the callers that " +
			"speak their own protocol and cannot use Get: an address rule in " +
			"Control, no redirects, and egress.Allowed in front of the " +
			"dialler, which the test below checks too",
		"internal/logd/logd.go": "dials a unix socket, which does not leave " +
			"the host and is not egress",
		"internal/cell/cell.go": "speaks the microVM's own API over the unix " +
			"socket it owns on this machine — a cell's only door to the host " +
			"is that socket, and nothing in the guest is reached by it; the " +
			"guest's own network is the microVM's, not this program's",
		"internal/agentbox/forward.go": "joins a port inside an agent program's " +
			"box to its run's service on a unix socket on this machine; nothing " +
			"leaves the host here, and the run's proxy goes through egress.Allowed",
		"cmd/quilzo/lazysite.go": "hands a connection on to the made site's own " +
			"listener, which this process opened on 127.0.0.1",
		"cmd/quilzo/onedesk.go": "asks ::1, this computer, whether another " +
			"program answers at the port it is about to use",
		"internal/window/window_windows.go": "asks this PC, at an address of " +
			"127.0.0.1 or localhost, whether the studio answers there yet",
		"scripts/genicons/main.go": "a maintainer runs it by hand to " +
			"refresh the icon set from Google's Material Symbols; the " +
			"program never fetches an icon",
	}

	var found []string
	err := filepath.Walk("../..", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			// A directory whose name starts with a dot is not part of the
			// build (the go tool skips it too): .git, and worktrees and
			// tool state kept inside a checkout.
			switch n := info.Name(); {
			case n == "node_modules", n == "testdata", n == "scratchpad",
				strings.HasPrefix(n, ".") && path != "../..":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
		if _, ok := exempt[rel]; ok {
			return nil
		}
		body, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		text := string(body)
		for _, construct := range []string{
			"&http.Client{",
			"http.DefaultClient",
			"http.Get(",
			"http.Post(",
			"net.Dial(",
			"net.DialTimeout(",
		} {
			if strings.Contains(text, construct) {
				found = append(found, rel+": "+construct)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range found {
		t.Errorf("%s reaches the network without going through "+
			"internal/egress.\n"+
			"  An isolated deployment cannot be told what this program would "+
			"connect to,\n  and turning the network off would not turn this "+
			"off. Use egress.Client\n  with a declared purpose, or add an "+
			"exemption saying why it is not egress.", f)
	}
}

// The exemption for internal/fetch is only true while it consults the mode.
//
// It has its own dialler, for good reasons, so it cannot use egress.Client.
// That makes it the one place where the boundary depends on a call rather
// than on a type — which is exactly the kind of thing that gets refactored
// away by somebody who does not know why it is there.
func TestFetchStillConsultsTheMode(t *testing.T) {
	for _, file := range []string{"fetch.go", "speaking.go"} {
		body, err := os.ReadFile("../fetch/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "egress.Allowed(") {
			t.Fatalf("internal/fetch/%s no longer checks the network mode, "+
				"so an offline\n  deployment still reaches the model, the "+
				"collector, the authority and the chat API", file)
		}
	}
}

// And the clients it hands out still refuse to follow a redirect.
//
// The protocols on the other end of these — a model API, a collector, a
// timestamping authority — do not redirect, so following one is all risk and
// no function: Go strips the Authorization header across hosts, but not a
// credential carried in the URL itself.
func TestTheProtocolClientsRefuseRedirects(t *testing.T) {
	body, err := os.ReadFile("../fetch/speaking.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "CheckRedirect") {
		t.Fatal("fetch.Speaking no longer sets CheckRedirect, so Go's " +
			"default applies:\n  up to ten hops, to wherever the far end " +
			"names, carrying any credential in\n  the URL it was asked to " +
			"forward")
	}
}

// Every purpose says what stops working without it.
//
// The consequence has to be visible before the mode is turned on, not
// discovered after by somebody wondering why followers stopped receiving
// posts.
func TestEveryPurposeSaysWhatBreaks(t *testing.T) {
	if len(egress.Purposes) < 5 {
		t.Fatalf("%d purposes; the list is not the program's network use",
			len(egress.Purposes))
	}
	for _, p := range egress.Purposes {
		if strings.TrimSpace(p.What) == "" {
			t.Errorf("%s does not say what it is for", p.Name)
		}
		if strings.TrimSpace(p.Without) == "" {
			t.Errorf("%s does not say what stops working without it, so "+
				"turning the network off is a decision nobody can weigh",
				p.Name)
		}
	}
}

// Every fetch client names what it is for.
//
// One that does not is counted as an import, so an operator who allows a
// purpose and not another is deciding about the wrong feature: webhooks,
// sign-in discovery and federation were all, for a while,
// imports to this package. fetch.For names it; fetch.New may only be used
// where the purpose is set on the next line.
func TestEveryFetchClientNamesItsPurpose(t *testing.T) {
	var found []string
	err := filepath.WalkDir("../..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "testdata" || n == "node_modules" || (strings.HasPrefix(n, ".") && path != "../..") {
				return filepath.SkipDir
			}
			return nil
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(rel, "internal/fetch/") {
			return nil
		}
		body, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		lines := strings.Split(string(body), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "fetch.New()") {
				continue
			}
			next := ""
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				next += lines[j]
			}
			if !strings.Contains(next, ".Purpose = ") {
				found = append(found, fmt.Sprintf("%s:%d", rel, i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("%s makes a fetch client without naming its purpose; use fetch.For(purpose)", f)
	}
}
