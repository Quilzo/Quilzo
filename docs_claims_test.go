// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/posture"
)

// The README described a container this project does not build.
//
// It said the image is built `FROM scratch` and contains "the binary and
// nothing else". The Dockerfile has always used
// gcr.io/distroless/static-debian12:nonroot, which is shell-less and
// package-manager-less — both true things the README also said — but is not
// scratch and does not contain only the binary. It carries CA certificates, a
// passwd entry and timezone data.
//
// Nothing catches a documentation claim going stale. The build works, the
// image runs, every test passes, and the only person who finds out is somebody
// who believed the sentence in a security review.
//
// So the claim is checked against the file it is a claim about. This is a
// deliberately narrow test: it does not try to verify the whole README, only
// the sentences that name what the container is made of.
func TestTheReadmeDescribesTheContainerThisRepoBuilds(t *testing.T) {
	dockerfile := read(t, "Dockerfile")
	readme := read(t, "README.md")

	// The last FROM is the image that ships. An earlier one is the builder,
	// and describing the builder as the shipped image would be its own bug.
	from := regexp.MustCompile(`(?m)^FROM\s+(\S+)`).FindAllStringSubmatch(dockerfile, -1)
	if len(from) == 0 {
		t.Fatal("no FROM in the Dockerfile; this test cannot check anything")
	}
	// The image by name: the Dockerfile pins it by digest as well, which
	// Dependabot moves, and a README that had to repeat the digest would be
	// out of date at every update for no reader's benefit.
	base, _, _ := strings.Cut(from[len(from)-1][1], "@sha256:")

	if strings.EqualFold(base, "scratch") {
		// If the image ever really is scratch, the claim becomes true and this
		// branch is the one that should hold.
		if !strings.Contains(readme, "FROM scratch") {
			t.Errorf("the image is built FROM scratch and the README does not say so")
		}
		return
	}

	if strings.Contains(readme, "FROM scratch") {
		t.Errorf("the README says the image is built FROM scratch; the "+
			"Dockerfile's final stage is %q.\n"+
			"  Both cannot be true, and the README is the one somebody quotes "+
			"in a security review.", base)
	}

	// Name the actual base, so a reader can check it rather than take the
	// adjective on trust.
	if !strings.Contains(readme, base) {
		t.Errorf("the README never names the base image %q, so a reader "+
			"cannot verify what it says about it", base)
	}
}

// The properties the README claims about that image, checked against it rather
// than repeated. Distroless static is shell-less and has no package manager;
// saying so is fair. Saying it contains "nothing else" was not.
func TestTheReadmeDoesNotClaimTheImageIsEmpty(t *testing.T) {
	readme := read(t, "README.md")
	for _, overclaim := range []string{
		"the binary and nothing else",
		"contains the binary and nothing else",
	} {
		if strings.Contains(readme, overclaim) {
			t.Errorf("the README says %q. The distroless base carries CA "+
				"certificates and a passwd entry as well.", overclaim)
		}
	}
}

// The offline mode the manual and `quilzo site` promised does not exist
// while no page registers the worker.
//
// The manual called a published site "an installable app with an offline
// page and a network-first service worker", and the start banner said
// "offline: /sw.js". A service worker runs only once a page calls
// navigator.serviceWorker.register, nothing here ever did, and the site's
// policy (script-src 'none') would refuse the call if something tried: a
// visitor who lost the network got the browser's error, never the page they
// had read nor /offline. So, while no page of the site registers it, every
// paragraph of the manual that names the worker has to say so, and the banner
// may not offer it as the offline mode.
func TestNothingPromisesAnOfflineModeNoPageSwitchesOn(t *testing.T) {
	entries, err := os.ReadDir("internal/public")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if strings.Contains(read(t, "internal/public/"+name), "serviceWorker.register(") {
			t.Skip("a page registers the worker now; what is promised is for another test")
		}
	}
	for _, para := range strings.Split(read(t, "docs/cms.md"), "\n\n") {
		flat := strings.Join(strings.Fields(para), " ")
		if strings.Contains(strings.ToLower(flat), "service worker") &&
			!strings.Contains(flat, "no page registers") && !strings.Contains(flat, "no service worker in the path") {
			t.Errorf("docs/cms.md names the service worker and not that no page registers it: %.120q", flat)
		}
	}
	if strings.Contains(read(t, "cmd/quilzo/site.go"), "offline: /sw.js") {
		t.Error("`quilzo site` offers /sw.js as the offline mode, and no page registers it")
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The licence every document states is the licence in the file.
//
// A licence claim is the sentence somebody decides on whether they may use,
// embed or contribute to this, and a stale one is a person acting on terms
// that do not apply.
func TestTheReadmeClaimsTheLicenceThisRepositoryCarries(t *testing.T) {
	licence := read(t, "LICENSE")
	if !strings.Contains(licence, "Apache License") ||
		!strings.Contains(licence, "Version 2.0, January 2004") {
		t.Fatal("LICENSE is not the Apache License 2.0")
	}
	states := map[string]bool{"README.md": true, "NOTICE": true, "AUTHORS": true,
		"CONTRIBUTING.md": true, "GOVERNANCE.md": true, "INSTALL": true, "docs/cms.md": true}
	for _, name := range []string{"README.md", "NOTICE", "AUTHORS", "CONTRIBUTING.md",
		"GOVERNANCE.md", "INSTALL", "docs/cms.md", "NEWS", "SECURITY.md"} {
		body := read(t, name)
		if states[name] && !strings.Contains(body, "Apache") {
			t.Errorf("%s does not say the licence is Apache-2.0", name)
		}
		for _, stale := range []string{"AGPL", "Affero", "LicenseRef-Quilzo-Commercial",
			"LICENSING.md", "CLA.md"} {
			if strings.Contains(body, stale) {
				t.Errorf("%s still mentions %q, from a licence arrangement this "+
					"repository no longer has", name, stale)
			}
		}
	}

	// The badge is the version most people read, and the one most likely to
	// be left behind because it is a URL rather than a sentence.
	badge := regexp.MustCompile(`licence-([A-Za-z0-9.\-]+)-blue`).
		FindStringSubmatch(read(t, "README.md"))
	if badge == nil {
		t.Fatal("the README has no licence badge to check")
	}
	if got := strings.ReplaceAll(badge[1], "--", "-"); got != "Apache-2.0" {
		t.Errorf("the README badge says %q and LICENSE is Apache-2.0", got)
	}
}

// The proposal exists twice, and two copies of one document drift.
//
// ASF lists are plain text and strip HTML, so the Incubator proposal has a
// markdown source and a generated .txt. The .txt is what gets pasted into a
// mailing list that archives permanently and refuses removal requests.
//
// They drifted within a fortnight. The markdown was corrected to say the
// AgentDojo benchmark had been run; the text still said it never had. Nothing
// failed, because nothing was checking.
//
// So the text is generated by scripts/proposal/plaintext.py and this asserts
// the file in the tree is what that script produces. Same shape as the
// go-version check: one source, and a test on the pair rather than a habit.
func TestTheProposalPlainTextMatchesItsSource(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not available to run the generator")
	}
	out, err := exec.Command("python3",
		"scripts/proposal/plaintext.py", "--check").CombinedOutput()
	if err != nil {
		t.Errorf("docs/apache-incubator-proposal.txt is not what its source "+
			"renders to:\n%s\n"+
			"  Run: python3 scripts/proposal/plaintext.py", out)
	}

	// And the converter's own behaviour, on fixtures.
	//
	// Rendering the real proposal cannot catch a converter bug: it only shows
	// up when the source contains the shape that triggers it, and the source
	// stops containing that shape the moment somebody rewrites the paragraph.
	// "#33" rendered as a heading in the middle of a sentence, and became
	// untestable that way when the paragraph naming the issue was replaced.
	out, err = exec.Command("python3",
		"scripts/proposal/plaintext.py", "--self-test").CombinedOutput()
	if err != nil {
		t.Errorf("the plain-text converter fails its own checks:\n%s", out)
	}
}

// The two copies must not disagree about the benchmark, which is the highest-
// consequence sentence either of them contains and the one that already went
// stale once.
func TestBothCopiesOfTheProposalAgreeOnTheBenchmark(t *testing.T) {
	md := read(t, "docs/apache-incubator-proposal.md")
	txt := read(t, "docs/apache-incubator-proposal.txt")
	readme := read(t, "README.md")

	// The figure the README publishes has to be the figure the proposal sends.
	const figure = "26/26"
	for _, f := range []struct{ name, body string }{
		{"README.md", readme},
		{"docs/apache-incubator-proposal.md", md},
		{"docs/apache-incubator-proposal.txt", txt},
	} {
		if !strings.Contains(f.body, figure) {
			t.Errorf("%s does not carry the measured attack figure %q",
				f.name, figure)
		}
	}

	// And neither copy may still claim it was never run. The phrasing is
	// pinned because this exact sentence is the one that was left behind.
	stale := "this has never been run against AgentDojo"
	for _, f := range []struct{ name, body string }{
		{"docs/apache-incubator-proposal.md", md},
		{"docs/apache-incubator-proposal.txt", txt},
	} {
		if strings.Contains(f.body, stale) {
			t.Errorf("%s still says the benchmark was never run, and the "+
				"README publishes a measured figure", f.name)
		}
	}
}

// The proposal says what Quilzo is, in the README's words.
//
// A proposal that describes a different product from the repository it links
// to is wrong in its first paragraph.
func TestTheProposalSaysWhatQuilzoIs(t *testing.T) {
	m := regexp.MustCompile(`<strong>([^<]+)</strong>`).FindStringSubmatch(read(t, "README.md"))
	if m == nil {
		t.Fatal("README.md has no line in bold saying what Quilzo is")
	}
	want := flatText(strings.TrimSuffix(strings.TrimSpace(m[1]), "."))
	for _, name := range []string{"docs/apache-incubator-proposal.md", "docs/apache-incubator-proposal.txt"} {
		if !strings.Contains(flatText(read(t, name)), want) {
			t.Errorf("%s does not say what the README says Quilzo is: %q", name, m[1])
		}
	}
}

// The proposal's figures are true of the tree, and not far behind it.
//
// It said "roughly 65,600 lines of program with 34,500 lines of test across
// 1,229 test functions" and "65 packages" when the tree held some 320,000,
// 231,000, 5,800 and 176: an early tree's figures, left in a document
// offered as the project's case. So each figure the proposal gives is
// measured here, and must be no more than the tree holds, since the
// proposal says "more than", and at least half of it, so that it cannot
// fall four or five times behind again without failing.
func TestTheProposalsFiguresAreTrueOfTheTree(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "*.go").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	var program, tests, funcs int
	for _, name := range strings.Fields(string(out)) {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Count(string(body), "\n")
		if !strings.HasSuffix(name, "_test.go") {
			program += lines
			continue
		}
		tests += lines
		funcs += len(regexp.MustCompile(`(?m)^func Test`).FindAllIndex(body, -1))
	}
	pkgs, err := exec.Command("go", "list", "./...").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	measured := []struct {
		what string
		n    int
	}{
		{"lines of program", program},
		{"lines of test", tests},
		{"test functions", funcs},
		{"packages", len(strings.Fields(string(pkgs)))},
	}
	if program < 10000 || tests < 10000 || funcs < 100 {
		t.Fatalf("measured %v; this is counting the wrong tree", measured)
	}

	found := 0
	for _, name := range []string{"docs/apache-incubator-proposal.md", "docs/apache-incubator-proposal.txt"} {
		text := flatText(read(t, name))
		for _, figure := range measured {
			what, n := figure.what, figure.n
			// A figure is digits grouped in threes, so that the year in "June
			// 2026, packages carry evidence" is not read as a count.
			re := regexp.MustCompile(`\b([0-9]{1,3}(?:,[0-9]{3})+|[0-9]+) ` + regexp.QuoteMeta(what) + `\b`)
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				found++
				said, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
				if err != nil {
					t.Fatal(err)
				}
				if said > n || 2*said < n {
					t.Errorf("%s says %s %s, and the tree has %d. Give a figure no more "+
						"than that and at least half of it", name, m[1], what, n)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("the proposal gives no figure this test recognises; it has stopped looking")
	}
}

// AUTHORS lists every address the history has a commit authored by.
//
// It said every commit was by the maintainer or by Dependabot, "checkable
// rather than asserted" with `git log --format='%ae' | sort -u`, and the
// proposal said the same check "returns two addresses, one of which is a
// bot". On the branch a release is cut from, most commits had a third
// author: the AI coding assistant the maintainer works with, committing
// under its own address. The statement failed the check it named, so the
// check is made here.
//
// Merges are left out; writtenCommits says why.
func TestAUTHORSListsEveryAuthorInTheHistory(t *testing.T) {
	written, err := writtenCommits(".", "%ae")
	if err != nil {
		t.Skipf("git log: %v", err)
	}
	authors := read(t, "AUTHORS")
	seen := map[string]bool{}
	for _, addr := range written {
		if seen[addr] {
			continue
		}
		seen[addr] = true
		if !strings.Contains(authors, "<"+addr+">") {
			t.Errorf("%s authored commits here, and AUTHORS, which says every commit is "+
				"by somebody it lists, does not list it", addr)
		}
	}
	if len(seen) == 0 {
		t.Skip("this checkout has no commit that is not a merge, or that git can tell is not one")
	}
}

// writtenCommits is the commits in dir's history that somebody wrote, one
// line each, as format gives it: every commit but a merge.
//
// A merge is authored by whoever merged it, and the one a pull request's CI
// checks out is made by GitHub for the test; the commits under it are the
// ones somebody wrote.
//
// --no-merges alone does not leave that one out. CI checks it out one commit
// deep, and git cannot see the parents of a commit at the edge of a shallow
// history, so a merge there is a commit with none, which --no-merges keeps.
// A commit at that edge cannot be told from a merge, and is left out too:
// git lists those commits in the repository's shallow file.
func writtenCommits(dir, format string) ([]string, error) {
	out, err := exec.Command("git", "-C", dir, "log", "--no-merges", "--format=%H "+format).Output()
	if err != nil {
		return nil, err
	}
	edge := map[string]bool{}
	if p, err := exec.Command("git", "-C", dir, "rev-parse", "--git-path", "shallow").Output(); err == nil {
		path := strings.TrimSpace(string(p))
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		// No file is a history that is not shallow, with no edge.
		if b, err := os.ReadFile(path); err == nil {
			for _, hash := range strings.Fields(string(b)) {
				edge[hash] = true
			}
		}
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		hash, rest, _ := strings.Cut(line, " ")
		if hash == "" || edge[hash] {
			continue
		}
		lines = append(lines, rest)
	}
	return lines, nil
}

// The history checks leave out a merge that a shallow checkout has cut from
// its parents.
//
// They read the history with --no-merges, to leave out the merge GitHub
// makes for a pull request's CI. CI checks that merge out one commit deep,
// and git cannot see the parents of a commit at the edge of a shallow
// history: a merge whose parents were not fetched is a commit with none,
// which --no-merges keeps. So on a pull request the AUTHORS check read the
// one commit it meant to leave out, and nothing else, and held the address
// GitHub wrote it under to AUTHORS.
func TestTheHistoryChecksLeaveOutAMergeAShallowCheckoutCutOff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	dir := t.TempDir()
	src, clone := filepath.Join(dir, "src"), filepath.Join(dir, "clone")
	git := func(by string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=x", "GIT_AUTHOR_EMAIL="+by, "GIT_COMMITTER_NAME=x", "GIT_COMMITTER_EMAIL="+by)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	const wrote, merged = "wrote@example.com", "merged@example.com"
	git(wrote, "init", "-q", src)
	git(wrote, "-C", src, "commit", "-q", "--allow-empty", "-m", "one")
	git(wrote, "-C", src, "checkout", "-q", "-b", "side")
	git(wrote, "-C", src, "commit", "-q", "--allow-empty", "-m", "two")
	git(wrote, "-C", src, "checkout", "-q", "-")
	git(wrote, "-C", src, "commit", "-q", "--allow-empty", "-m", "three")
	git(merged, "-C", src, "merge", "-q", "--no-ff", "-m", "merge", "side")
	git(wrote, "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(src), clone)

	full, err := writtenCommits(src, "%ae")
	if err != nil {
		t.Fatal(err)
	}
	if len(full) != 3 || slices.Contains(full, merged) {
		t.Fatalf("the whole history's written commits are by %v; want three by %s", full, wrote)
	}
	shallow, err := writtenCommits(clone, "%ae")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(shallow, merged) {
		t.Errorf("a checkout one commit deep of a merge reads as a commit %s wrote: %v", merged, shallow)
	}
}

// The proposal says the history is signed off throughout only if it is.
//
// Its Initial Source said "Single copyright holder; DCO sign-off
// throughout", of a history in which one commit in more than a thousand
// carried a Signed-off-by line. The sign-off is what CONTRIBUTING.md asks of
// a contribution; it is not what the history so far has.
func TestTheProposalSaysTheHistoryIsSignedOffOnlyIfItIs(t *testing.T) {
	written, err := writtenCommits(".", "%(trailers:key=Signed-off-by,valueonly,separator=;)")
	if err != nil {
		t.Skipf("git log: %v", err)
	}
	unsigned := 0
	for _, signers := range written {
		if strings.TrimSpace(signers) == "" {
			unsigned++
		}
	}
	if unsigned == 0 {
		return
	}
	for _, name := range []string{"docs/apache-incubator-proposal.md", "docs/apache-incubator-proposal.txt"} {
		if strings.Contains(flatText(read(t, name)), "sign-off throughout") {
			t.Errorf("%s says the history carries a DCO sign-off throughout, and %d of "+
				"its commits carry no Signed-off-by line", name, unsigned)
		}
	}
}

// The documents count the controls the posture rules check as the rules
// do.
//
// The manual and the proposal said "35 controls have an automated check",
// and the manual's summary that the scan is "mapped to 35 NIST SP 800-53
// controls", beside the command they send a reader to for the map, `quilzo
// compliance controls`, which said 57: the figure was taken once, and the
// rules went on naming more controls. So the count is made here as that
// command makes it, from the rules, and every figure the documents give for
// it must be the count.
func TestTheDocumentsCountTheControlsTheRulesCheck(t *testing.T) {
	checked := map[string]bool{}
	for _, r := range posture.Rules() {
		for _, c := range r.Controls {
			checked[c] = true
		}
	}
	want := strconv.Itoa(len(checked))
	figures := []*regexp.Regexp{
		regexp.MustCompile(`\b([0-9]+) (?:nist sp 800-53 )?controls have an automated check`),
		regexp.MustCompile(`\bmapped to ([0-9]+) (?:nist sp 800-53 )?controls`),
	}
	docs, err := filepath.Glob(filepath.Join("docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	docs = append(docs, "README.md", "INSTALL", "docs/apache-incubator-proposal.txt")
	found := 0
	for _, name := range docs {
		// Bold is markup, not words: "**35 controls have an automated check.**"
		text := strings.ReplaceAll(flatText(read(t, name)), "**", "")
		for _, re := range figures {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				found++
				if m[1] != want {
					t.Errorf("%s gives %s as the number of controls the posture scan checks, "+
						"and its rules check %s, as quilzo compliance controls prints", name, m[1], want)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("no document gives a count of the controls checked; this test has stopped looking")
	}
}

// Every source file says its licence, and says the same one.
//
// A file vendored into another codebase carries only its header, so the
// header has to be there and has to be the identifier LICENSE states.
func TestEverySourceFileCarriesTheLicenceHeader(t *testing.T) {
	const want = "Apache-2.0"

	out, err := exec.Command("git", "ls-files",
		"*.go", "*.py", "*.mjs").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	files := strings.Fields(string(out))
	if len(files) < 100 {
		t.Fatalf("only %d source files found; this test is checking the "+
			"wrong tree", len(files))
	}

	id := regexp.MustCompile(`SPDX-License-Identifier:\s*(.+)`)
	for _, name := range files {
		body := read(t, name)
		m := id.FindStringSubmatch(body)
		if m == nil {
			t.Errorf("%s has no SPDX-License-Identifier", name)
			continue
		}
		if got := strings.TrimSpace(m[1]); got != want {
			t.Errorf("%s claims %q, every other file claims %q", name, got, want)
		}
	}
}

// The licence text is Apache's own, and the copy a REUSE scanner follows the
// identifier to is the same text, with no other licence beside it.
func TestTheLicenceTextIsOneText(t *testing.T) {
	if read(t, "LICENSES/Apache-2.0.txt") != read(t, "LICENSE") {
		t.Error("LICENSES/Apache-2.0.txt differs from LICENSE. The licence " +
			"text is not ours to edit, and two copies of it must be one copy")
	}
	entries, err := os.ReadDir("LICENSES")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "Apache-2.0.txt" {
			t.Errorf("LICENSES/%s is a licence no file in this repository is under", e.Name())
		}
	}
}

// Every copy carries the licence and the notices.
//
// A binary is a copy of the Go standard library, the Go vulnerability
// records, the FedRAMP indicators, the typeface and the icons as well as of Quilzo,
// and their licences ask for their notices to go with it. So NOTICE names each
// of them, and the release and the container image carry LICENSE and NOTICE.
func TestEveryCopyCarriesTheLicenceAndNotices(t *testing.T) {
	notice := read(t, "NOTICE")
	for _, embedded := range []string{"Go standard library", "internal/admin/assets/fonts",
		"internal/admin/assets/icons", "internal/icons",
		"internal/selfvuln", "internal/fedramp"} {
		if !strings.Contains(notice, embedded) {
			t.Errorf("NOTICE does not name %s, which the binary carries", embedded)
		}
	}
	release := read(t, ".github/workflows/release.yml")
	for _, f := range []string{"            LICENSE\n", "            NOTICE\n"} {
		if !strings.Contains(release, f) {
			t.Errorf("the release does not publish %s beside the binaries", strings.TrimSpace(f))
		}
	}
	if !strings.Contains(read(t, "Dockerfile"), "/src/LICENSE /src/NOTICE /usr/share/doc/quilzo/") {
		t.Error("the container image does not carry LICENSE and NOTICE")
	}
	// The image's binary is built from what .dockerignore lets in, and the
	// typeface's and icons' READMEs say what was changed.
	ignore := read(t, ".dockerignore")
	for _, f := range []string{"internal/admin/assets/fonts/README.md", "internal/admin/assets/icons/README.md"} {
		if !strings.Contains(ignore, "!"+f) {
			t.Errorf(".dockerignore leaves %s out of the image's binary", f)
		}
	}
}

// GOVERNANCE.md promises there is no open-core tier: no feature held back,
// no separate build, no code path that branches on which licence the operator
// holds. That promise is prose, and prose does not fail a build.
//
// This checks the part a test can reach — that nothing in the tree reads a
// licence tier and decides what to do about it. It cannot prove the commitment
// is kept, because a determined open-core tier would not use any of these
// names. What it does catch is the realistic failure: somebody adds a licence
// check for a reason that seemed fine, and nobody reviewing it remembers this
// file exists. That is how open core actually arrives — as drift, not as a
// decision.
func TestNothingBranchesOnWhichLicenceTheOperatorHolds(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "*.go").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}

	// Identifiers that would only exist to gate behaviour on a licence tier.
	// Deliberately narrow: each is a name somebody would reach for while
	// building the thing this project promised not to build.
	tiering := regexp.MustCompile(`(?i)\b(` +
		`licen[cs]eKey|licen[cs]e_key|` +
		`isEnterprise|enterpriseOnly|isPro\b|proOnly|` +
		`isLicen[cs]ed|hasLicen[cs]e|licen[cs]eTier|` +
		`checkLicen[cs]e|requireLicen[cs]e|` +
		`commercialOnly|paidOnly|premiumOnly)`)

	for _, name := range strings.Fields(string(out)) {
		if name == "docs_claims_test.go" {
			continue // the pattern above is in it
		}
		body := read(t, name)
		for _, m := range tiering.FindAllString(body, -1) {
			t.Errorf("%s contains %q. GOVERNANCE.md promises one program "+
				"with no code path branching on the operator's licence. If "+
				"this is that path, the promise is broken; if it is not, it "+
				"needs a different name", name, m)
		}
	}
}

// The documents state no count of the test suite.
//
// INSTALL said "sixty-six packages" from whenever that was true until
// September 2026, when the answer was seventy-nine. A test then made the
// count exact, which turned every new package into an edit of INSTALL: a
// figure in prose that has to be chased on each change is maintenance the
// reader gains nothing from, since "the whole test suite" says what `make
// check` runs. So no document states one, and this keeps it so.
func TestTheDocumentsStateNoCountThatGoesStale(t *testing.T) {
	count := regexp.MustCompile(`(?i)\b(\d{2,}|(one|two|three|four|five|six|seven|eight|nine) hundred( and [a-z-]+)?|` +
		`(twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety)(-[a-z]+)?) (test )?packages\b`)
	for _, name := range []string{"INSTALL", "README.md", "CONTRIBUTING.md", "docs/cms.md"} {
		if m := count.FindString(flatText(read(t, name))); m != "" {
			t.Errorf("%s says %q: a count of the suite goes stale with the next package; say what is run instead", name, m)
		}
	}
}

// A link from one document to another, to a picture, or to a heading in the
// same document, leads somewhere.
//
// A heading that is renamed leaves every link to it behind, and a page
// opened at a heading it does not have opens at its top without a word. So
// does a heading written twice: the second one's address is another, and
// every link meant for it opens the first.
func TestEveryLinkInTheDocumentsLeadsSomewhere(t *testing.T) {
	fenced := regexp.MustCompile("(?s)```.*?```")
	link := regexp.MustCompile(`\]\(([^)\s]+)\)|(?:src|srcset|href)="([^"\s]+)"`)
	heading := regexp.MustCompile(`(?m)^#+ (.*)$`)
	linked := regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	id := regexp.MustCompile(`(?:id|name)="([^"]+)"`)
	left := regexp.MustCompile(`[^\p{L}\p{N}_\- ]`)
	known := map[string]map[string]bool{}
	headings := func(name string) map[string]bool {
		if known[name] == nil {
			at := map[string]bool{}
			for _, m := range heading.FindAllStringSubmatch(fenced.ReplaceAllString(read(t, name), ""), -1) {
				h := strings.ToLower(strings.TrimSpace(linked.ReplaceAllString(m[1], "$1")))
				h = strings.ReplaceAll(left.ReplaceAllString(h, ""), " ", "-")
				if at[h] && name == "docs/cms.md" {
					t.Errorf("%s has two headings a link would call #%s; give one of them other words", name, h)
				}
				at[h] = true
			}
			for _, m := range id.FindAllStringSubmatch(read(t, name), -1) {
				at[m[1]] = true
			}
			known[name] = at
		}
		return known[name]
	}
	out, err := exec.Command("git", "ls-files", "*.md").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	headings("docs/cms.md")
	seen := 0
	for _, name := range strings.Fields(string(out)) {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			continue // removed, and not committed yet
		}
		for _, m := range link.FindAllStringSubmatch(fenced.ReplaceAllString(read(t, name), ""), -1) {
			to := m[1] + m[2]
			if strings.Contains(to, ":") || strings.HasPrefix(to, "/") {
				continue // elsewhere, or a path of a running install
			}
			file, at, _ := strings.Cut(to, "#")
			if file == "" {
				file = name
			} else {
				file = filepath.Join(filepath.Dir(name), file)
			}
			if strings.HasPrefix(file, "..") {
				continue // a page of the place the repository is read on
			}
			seen++
			if _, err := os.Stat(file); err != nil {
				t.Errorf("%s links to %s, and there is no such file", name, to)
			} else if at != "" && strings.HasSuffix(file, ".md") && !headings(file)[at] {
				t.Errorf("%s links to %s, and %s has no such heading", name, to, file)
			}
		}
	}
	if seen < 100 {
		t.Fatalf("%d links were read, so this did not look", seen)
	}
}

// The manual's contents list every chapter it has, in the order they come.
//
// It is five thousand lines, and the list at its top is how somebody finds
// their place in it. A section added to a chapter with one # too few is a
// chapter nobody is told of, in the middle of another.
func TestTheManualsContentsListItsChapters(t *testing.T) {
	manual := regexp.MustCompile("(?s)```.*?```").ReplaceAllString(read(t, "docs/cms.md"), "")
	top, _, found := strings.Cut(manual, "\n## ")
	if !found {
		t.Fatal("docs/cms.md has no chapters")
	}
	var listed, chapters []string
	for _, m := range regexp.MustCompile(`(?m)^- \[([^\]]+)\]\(#`).FindAllStringSubmatch(top, -1) {
		listed = append(listed, m[1])
	}
	for _, m := range regexp.MustCompile(`(?m)^## (.+)$`).FindAllStringSubmatch(manual, -1) {
		chapters = append(chapters, m[1])
	}
	for _, c := range chapters {
		if !slices.Contains(listed, c) {
			t.Errorf("docs/cms.md has the chapter %q, and its contents do not list it; a section of a chapter begins ###", c)
		}
	}
	if !t.Failed() && !slices.Equal(listed, chapters) {
		t.Errorf("docs/cms.md lists its chapters as %q, and they come as %q", listed, chapters)
	}
}

// No document asks for an image tag that begins with "v".
//
// The git tag is v0.1.0 and the image tags are 0.1.0, 0.1 and latest, because
// docker/metadata-action's semver patterns strip the prefix. So
// ghcr.io/quilzo/quilzo:v0.1.0 does not exist, and both INSTALL and the
// release workflow asked for it — the workflow in the very step written to
// prove the image is reachable, where a 404 for a tag that was never pushed
// is indistinguishable from a 404 for a private package.
//
// That is the expensive shape of this mistake. The check would have failed
// every release, for a reason that looked exactly like the reason it existed,
// until somebody decided the check was broken and removed it.
//
// Static, and deliberately narrow: it does not ask whether a tag exists, which
// would put the network in the test suite. It asks whether anything wrote the
// one form that cannot exist.
func TestNoDocumentAsksForAnImageTagWithAVeePrefix(t *testing.T) {
	files := []string{"README.md", "INSTALL", "NEWS",
		".github/workflows/release.yml", "docs/codeql-dismissals.md"}

	// ghcr.io/owner/name:vN..., in a command rather than in prose about it.
	bad := regexp.MustCompile(`ghcr\.io/[A-Za-z0-9._/-]+:v\d`)
	for _, name := range files {
		for _, line := range strings.Split(read(t, name), "\n") {
			m := bad.FindString(line)
			if m == "" {
				continue
			}
			t.Errorf("%s asks for %q. Image tags drop the v: the git tag "+
				"v0.1.0 publishes 0.1.0, 0.1 and latest, so this reference "+
				"404s and the 404 looks like the image being private",
				name, m)
		}
	}
}

// The one rule CONTRIBUTING.md says will surprise people, held by a test
// rather than by review: go.mod requires nothing and there is no go.sum. A
// dependency added by `go get` in a hurry would otherwise arrive in a
// pull request whose diff looks like one line.
func TestGoModRequiresNothing(t *testing.T) {
	for _, line := range strings.Split(read(t, "go.mod"), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && (f[0] == "require" || f[0] == "replace") {
			t.Errorf("go.mod has %q. Quilzo has no third-party dependencies; "+
				"CONTRIBUTING.md says what to do instead", strings.TrimSpace(line))
		}
	}
	if _, err := os.Stat("go.sum"); err == nil {
		t.Error("there is a go.sum, so something outside the standard library was fetched")
	}
}

// The manual's "Signing in" names every way in the program has, and offers
// nothing it has withdrawn.
//
// It said "Three ways" and listed OpenID Connect, API tokens and roles. SAML,
// SCIM provisioning and passkeys were not in it, so somebody deciding how
// their organisation would sign in read that SAML was not offered; and it
// said a role could be scoped "to a person's own content", which `quilzo
// auth grant --own-only` refuses, because it was never enforced.
func TestTheManualSaysHowPeopleSignIn(t *testing.T) {
	manual := read(t, "docs/cms.md")
	start := strings.Index(manual, "\n## Signing in\n")
	if start < 0 {
		t.Fatal("docs/cms.md has no \"## Signing in\" section")
	}
	section := manual[start+1:]
	if end := strings.Index(section, "\n---\n"); end > 0 {
		section = section[:end]
	}
	flat := strings.ToLower(strings.Join(strings.Fields(section), " "))

	for way, command := range map[string]string{
		"passkeys":          "quilzo auth enrol",
		"OpenID Connect":    "quilzo oidc",
		"SAML":              "quilzo saml",
		"SCIM provisioning": "quilzo scim",
		"API tokens":        "quilzo token",
		"roles on a path":   "quilzo auth explain",
	} {
		if !strings.Contains(flat, command) {
			t.Errorf("\"Signing in\" does not say how to use %s (%s)", way, command)
		}
	}

	if strings.Contains(read(t, "cmd/quilzo/auth.go"), "--own-only is withdrawn") {
		for _, offer := range []string{"own content", "content they created", "content you created"} {
			if strings.Contains(flat, offer) {
				t.Errorf("\"Signing in\" offers scoping to %q, and `quilzo auth grant "+
					"--own-only` refuses it as withdrawn", offer)
			}
		}
	}

	// A count of the ways is the bold paragraphs that are them.
	leads := len(regexp.MustCompile(`(?m)^\*\*`).FindAllString(section, -1))
	words := map[string]int{"two": 2, "three": 3, "four": 4, "five": 5, "six": 6,
		"seven": 7, "eight": 8, "nine": 9, "ten": 10}
	for _, m := range regexp.MustCompile(`\b([a-z]+) ways\b`).FindAllStringSubmatch(flat, -1) {
		if n, ok := words[m[1]]; ok && n != leads {
			t.Errorf("\"Signing in\" says %q and describes %d", m[0], leads)
		}
	}
}

// A claim about something no file in this repository holds, written down
// once with where it was checked, when, and when it must be checked again.
//
// The documents said there were released binaries and a release's image to
// run: "Released binaries trail `main`", "Or take a release binary", and a
// compose stack that pulled ghcr.io/quilzo/quilzo:latest unless told
// otherwise. The repository had no tag and no release, and the registry
// refused to hand anybody that image. No test could see it, because a release
// is not a file: every sentence was checked against nothing. So such a claim
// goes in docs/claims.json, with the words every document makes it in and the
// words that would contradict it, and it lapses: a claim nobody has looked at
// again by its date fails here, rather than staying true in the documents
// after it stopped being true in the world.
type claim struct {
	// Claim is what is asserted, as a sentence.
	Claim string `json:"claim"`
	// Source is where it was checked, so the next person can check it the
	// same way.
	Source string `json:"source"`
	// Date is the day it was checked, and RecheckBy the last day it may go
	// unchecked; both YYYY-MM-DD.
	Date      string `json:"date"`
	RecheckBy string `json:"recheck_by"`
	// Says are the words each document in In makes the claim with, and Never
	// the words none of them may say while it holds. Matched without regard
	// to case or to how the lines are wrapped.
	Says  string   `json:"says"`
	In    []string `json:"in"`
	Never []string `json:"never"`
}

const claimsFile = "docs/claims.json"

func loadClaims(t *testing.T) []claim {
	t.Helper()
	var doc struct {
		Claims []claim `json:"claims"`
	}
	dec := json.NewDecoder(strings.NewReader(read(t, claimsFile)))
	// A misspelt key would be a check silently not made.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%s: %v", claimsFile, err)
	}
	if len(doc.Claims) == 0 {
		t.Fatalf("%s holds no claims", claimsFile)
	}
	return doc.Claims
}

// flatText is s as a claim is matched in it: lower case, every run of
// spaces and line breaks one space, so a sentence wrapped at another column
// is the same sentence.
func flatText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// claimProblems is everything wrong with one claim on the day now: a field
// missing, a date that is not one, a check dated after now, a re-check date
// gone by, a document that no longer makes the claim, or one that says what
// contradicts it.
func claimProblems(c claim, now time.Time, readDoc func(string) (string, error)) []string {
	var out []string
	if strings.TrimSpace(c.Claim) == "" || strings.TrimSpace(c.Source) == "" {
		out = append(out, "it names no claim or no source to check it against")
	}
	// Compared as YYYY-MM-DD, which orders as the days do: a claim due
	// today still holds today.
	today := now.Format(time.DateOnly)
	if _, err := time.Parse(time.DateOnly, c.Date); err != nil {
		out = append(out, fmt.Sprintf("date %q is not a date (YYYY-MM-DD)", c.Date))
	} else if c.Date > today {
		out = append(out, fmt.Sprintf("it says it was checked on %s, which has not come yet", c.Date))
	}
	if _, err := time.Parse(time.DateOnly, c.RecheckBy); err != nil {
		out = append(out, fmt.Sprintf("recheck_by %q is not a date (YYYY-MM-DD)", c.RecheckBy))
	} else if c.RecheckBy < today {
		out = append(out, fmt.Sprintf("it was to be checked again by %s: check it as %q says, "+
			"then move date and recheck_by, or change every document that makes it", c.RecheckBy, c.Source))
	}
	if c.Says != "" && len(c.In) == 0 {
		out = append(out, "it names no document that makes it")
	}
	for _, name := range c.In {
		body, err := readDoc(name)
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		body = flatText(body)
		if c.Says != "" && !strings.Contains(body, flatText(c.Says)) {
			out = append(out, fmt.Sprintf("%s does not say %q", name, c.Says))
		}
		for _, never := range c.Never {
			if strings.Contains(body, flatText(never)) {
				out = append(out, fmt.Sprintf("%s says %q, which the claim contradicts", name, never))
			}
		}
	}
	return out
}

func mentions(problems []string, want string) bool {
	for _, p := range problems {
		if strings.Contains(p, want) {
			return true
		}
	}
	return false
}

// The mechanism, on claims made up for it: one checked today and due today
// holds, one whose date has gone by fails, and so do a document that stopped
// making the claim and one that contradicts it.
func TestAClaimPastItsRecheckDateFails(t *testing.T) {
	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	docs := map[string]string{
		"a.md": "Nothing is\npublished YET, so build it.",
		"b.md": "Build it, or take a release binary.",
		"c.md": "Something else entirely.",
	}
	readDoc := func(name string) (string, error) {
		if body, ok := docs[name]; ok {
			return body, nil
		}
		return "", os.ErrNotExist
	}
	base := claim{Claim: "Nothing is published.", Source: "the registry",
		Date: "2026-11-01", RecheckBy: "2026-11-11",
		Says: "nothing is published yet", In: []string{"a.md"}, Never: []string{"a release binary"}}

	if p := claimProblems(base, now, readDoc); len(p) != 0 {
		t.Errorf("a claim checked, made where it says and due today fails: %q", p)
	}

	lapsed := base
	lapsed.RecheckBy = "2026-11-10"
	if p := claimProblems(lapsed, now, readDoc); !mentions(p, "checked again by 2026-11-10") {
		t.Errorf("a claim past its re-check date passes: %q", p)
	}

	for _, c := range []struct {
		why, doc, want string
	}{
		{"a document that contradicts the claim", "b.md", `b.md says "a release binary"`},
		{"a document that stopped making the claim", "c.md", `c.md does not say`},
		{"a document that is not there", "gone.md", "gone.md"},
	} {
		bad := base
		bad.In = []string{"a.md", c.doc}
		if p := claimProblems(bad, now, readDoc); !mentions(p, c.want) {
			t.Errorf("%s passes: %q", c.why, p)
		}
	}

	for _, c := range []struct {
		why  string
		edit func(*claim)
		want string
	}{
		{"a check dated in the future", func(c *claim) { c.Date = "2026-11-12" }, "has not come yet"},
		{"a date that is not one", func(c *claim) { c.RecheckBy = "next spring" }, "not a date"},
		{"a claim with no source", func(c *claim) { c.Source = " " }, "no source"},
	} {
		bad := base
		c.edit(&bad)
		if p := claimProblems(bad, now, readDoc); !mentions(p, c.want) {
			t.Errorf("%s passes: %q", c.why, p)
		}
	}
}

// The register itself, today: every claim in docs/claims.json is checked,
// not past its date, made in every document it names, and contradicted by
// none of them.
func TestEveryClaimInTheRegisterHoldsToday(t *testing.T) {
	readDoc := func(name string) (string, error) {
		b, err := os.ReadFile(name)
		return string(b), err
	}
	for i, c := range loadClaims(t) {
		name := c.Says
		if name == "" {
			name = c.Claim
		}
		for _, p := range claimProblems(c, time.Now(), readDoc) {
			t.Errorf("%s, claim %d (%q): %s", claimsFile, i+1, name, p)
		}
	}
}

// The manual said a declared integration arrives "switched off", for a
// person to "pin and turn on", and never said how. There is no button for it
// and no command: the one way is the flag on its entry in integrations.json,
// and a manual that leaves that out sends people looking for a switch. The
// flag and the file are read from the code that reads them, so a rename
// makes the manual wrong here rather than in somebody's change ticket.
func TestTheManualSaysHowAnIntegrationIsTurnedOn(t *testing.T) {
	manual := strings.Join(strings.Fields(read(t, "docs/cms.md")), " ")
	tag := regexp.MustCompile("(?m)^\\s*Enabled\\s+bool\\s+`json:\"(\\w+)\"`").
		FindStringSubmatch(read(t, "internal/agent/integration.go"))
	if tag == nil {
		t.Fatal("agent.Integration has no Enabled field with a json tag; this test cannot check anything")
	}
	file := regexp.MustCompile(`func integrationsPath\(root string\) string \{\s*return filepath\.Join\(root, "([\w.-]+)"\)`).
		FindStringSubmatch(read(t, "cmd/quilzo/integrationscmd.go"))
	if file == nil {
		t.Fatal("integrationsPath no longer names its file; this test cannot check anything")
	}
	for _, want := range []string{`"` + tag[1] + `": true`, "`" + file[1] + "`"} {
		if !strings.Contains(manual, want) {
			t.Errorf("docs/cms.md never says %s, so it does not say how an integration is turned on", want)
		}
	}
}
