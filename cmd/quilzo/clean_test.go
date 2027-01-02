// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/agentbox"
	"github.com/quilzo/quilzo/internal/assist"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Running the tests does not write into the source tree.
//
// A command whose path flag defaults to a relative directory writes into the
// working directory, and for a test the working directory is the package
// directory. `quilzo demo` defaults --templates to "templates", so a test
// calling it without that flag leaves cmd/quilzo/templates/page.html and
// site.css behind.
//
// They were then committed, because .gitignore anchors /templates/ at the
// repository root — deliberately, its comment says so: "templates, which is
// also the name of a directory a package could [have]" — and `git add -A`
// takes anything one directory down.
//
// Nothing failed. The tests passed, the build was fine, and two files nobody
// meant to ship went in with a commit about something else entirely, which is
// exactly the shape of mistake that gets through review.
//
// # Why TestMain and not a test
//
// The first version of this was an ordinary test, and it did not work. Go runs
// test files in alphabetical order, so clean_test.go ran before the test that
// made the mess and reported a clean tree. It would have caught it on the
// *next* run, which is a guard that tells you about yesterday.
//
// TestMain runs after everything, which is the only place this can be checked
// at all.
// hasteEnv makes the program a test starts ask a model that failed again at
// once, and not after more than a minute.
const hasteEnv = "QUILZO_TEST_HASTE"

// isProgramEnv makes this binary the command line itself, under a name of its
// own, for a test that types at a prompt (everycommandprompt_windows_test.go).
const isProgramEnv = "QUILZO_TEST_IS_PROGRAM"

// noRoom limits how large a file may grow in a program that a test starts with a
// full disk, where the system can (everycommandfull_linux_test.go).
var noRoom = func() {}

// itsCloudflare has a program that a test starts find the letterbox in that test
// (everycommandonline_test.go).
var itsCloudflare = func() {}

// shopsToRemove are folders several tests use, which outlive the one that made
// them: they go when all are over.
var shopsToRemove []string

func TestMain(m *testing.M) {
	// The confined public site, executed again under Landlock by the site a
	// test started (siteconfine.go): it is the command line, as it was.
	if os.Getenv(siteConfinedEnv) != "" {
		main()
		os.Exit(0)
	}
	if os.Getenv(isProgramEnv) != "" {
		main()
		os.Exit(0)
	}
	// What the program runs itself again as, its own box for one, when it is
	// this binary that is the program (quilzo-main below).
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "__") {
		main()
		os.Exit(0)
	}
	// This test binary is also an agent program's box, its shim, and the
	// program in it: see agentprogram_test.go.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agentbox-init":
			agentbox.InitMain()
		case "agentbox-shim":
			agentbox.ShimMain(os.Args[2])
			os.Exit(125)
		case "agentbox-program":
			programAgentMain()
			os.Exit(0)
		case "agentbox-program-leak":
			programLeakMain()
			os.Exit(0)
		case "agentbox-program-calls":
			programCallsMain(os.Args[2])
			os.Exit(0)
		case "agentrun-dies":
			// A process that dies half way through a run: see runalive_test.go.
			runDiesMain(os.Args[2], os.Args[3])
			os.Exit(3)
		case "quilzo-main":
			// The command line itself, for a test that needs what a
			// caller gets on stdout and nothing a function returns.
			os.Args = append([]string{"quilzo"}, os.Args[2:]...)
			// The site `quilzo start` runs is this same command line.
			siteArgs = func() []string { return []string{"quilzo-main"} }
			noRoom()
			itsCloudflare()
			if os.Getenv(hasteEnv) != "" {
				for i := range assist.Waits {
					assist.Waits[i] = time.Millisecond
				}
			}
			main()
			os.Exit(0)
		}
	}
	// A test that calls a command is a script, whatever terminal the tests
	// were started from: an erasure it asks for goes ahead (erasureHeld).
	// One that is about the terminal says so itself.
	stdinIsTerminal = func() bool { return false }
	before := looseEntries()
	code := m.Run()
	for _, at := range shopsToRemove {
		os.RemoveAll(at)
	}

	if left := newEntries(before, looseEntries()); len(left) > 0 {
		fmt.Fprintf(os.Stderr,
			"\nthe tests left %s in cmd/quilzo:\n  %s\n"+
				"A path flag defaulted to a relative directory, and the working "+
				"directory of a test is the package directory. Pass the flag "+
				"somewhere disposable (t.TempDir()), and delete what is listed "+
				"above — .gitignore anchors /templates/ at the repository root, "+
				"so `git add -A` will otherwise commit it.\n",
			count(len(left), "unexpected entry"), strings.Join(left, "\n  "))
		if code == 0 {
			code = 1
		}
	}
	if leaks := namesLeaked(); len(leaks) > 0 {
		fmt.Fprintf(os.Stderr, "\naudit records name people where the log does not pseudonymise them:\n  %s\n"+
			"Carry the person under a key in audit.IdentityKeys, not in a resource or a sentence.\n",
			strings.Join(leaks, "\n  "))
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

// looseEntries is everything in the package directory that is not source.
func looseEntries() map[string]bool {
	out := map[string]bool{}
	entries, err := os.ReadDir(".")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			switch filepath.Ext(e.Name()) {
			case ".go", ".md":
				continue
			}
		}
		out[e.Name()] = true
	}
	return out
}

// newEntries is what appeared while the tests ran.
//
// A difference rather than an absolute list, so a directory somebody has for
// their own reasons — a scratch checkout, an editor's cache — is not reported
// as something the suite created.
func newEntries(before, after map[string]bool) []string {
	var out []string
	for name := range after {
		if !before[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// The ignore rule that let this through is anchored on purpose.
//
// Widening /templates/ to templates/ would hide the next occurrence rather
// than prevent it, and would also ignore a real templates package if anybody
// writes one. The fix is that tests do not write there; this records why the
// other fix was not taken, so somebody does not "helpfully" widen it later.
func TestTheTemplatesIgnoreRuleStaysAnchored(t *testing.T) {
	body, err := os.ReadFile("../../.gitignore")
	if err != nil {
		t.Skip("no .gitignore from here")
	}
	text := string(body)
	if !strings.Contains(text, "\n/templates/") {
		t.Error("/templates/ is no longer anchored to the repository root. " +
			"Unanchored, it would also ignore a templates directory inside a " +
			"package — including one a test wrote by accident, which is the " +
			"thing TestTheTestsDoNotWriteIntoTheSourceTree exists to report " +
			"rather than hide")
	}
}
