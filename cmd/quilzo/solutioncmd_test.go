// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/profile"
)

// openStore is a store nobody has said the purpose of, with an
// administrator whose token the command line uses.
func openStore(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := connectStore(t)
	t.Cleanup(func(old string) func() { return func() { flagToken = old } }(flagToken))
	if err := cmdAuth(root, []string{"grant", "dana", "admin"}); err != nil {
		t.Fatal(err)
	}
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	return root
}

func runs(t *testing.T, root string) string {
	t.Helper()
	st, err := profile.Load(profilePath(root))
	if err != nil {
		t.Fatal(err)
	}
	return st.InForce()
}

func recorded(t *testing.T, root, action string) int {
	t.Helper()
	n := 0
	for _, e := range events(t, root) {
		if e.Action == action {
			n++
		}
	}
	return n
}

// The question a first setup asks takes numbers, names or nothing, asks
// again when it is given something else, and never guesses.
func TestAFirstSetupAsksWhatItIsFor(t *testing.T) {
	was := w
	w = &out.Writer{Out: io.Discard, Err: io.Discard}
	defer func() { w = was }()
	for in, want := range map[string]string{
		"\n": "", "": "", "1\n": "websites", "1,3\n": "security websites", "agents websites\n": "agents websites",
		" 2 , agents\r\n": "agents", "7\n2\n": "agents", "shop\nwebsites": "websites", "shop": "", "0\n": "", "all of them\n\n": "",
	} {
		got, err := askWhatFor(strings.NewReader(in))
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q is answered as %v (%v), and says %q", in, got, err, want)
		}
	}
}

// Only a person at a terminal is asked. A script's init makes a store that
// runs everything, as it always has, and says what the line says.
func TestInitIsToldWhatItIsFor(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	o, e, code := cliRun(t, root, "", "init")
	if code != 0 || strings.Contains(o+e, "What is this installation for") || fileExists(profilePath(root)) {
		t.Fatalf("a script's init answered %d: %s%s", code, o, e)
	}
	// Nobody has used it yet, so init may still be told.
	if o, e, code = cliRun(t, root, "", "init", "--solution", "websites, agents"); code != 0 || !strings.Contains(o, "the websites and agents solutions") {
		t.Fatalf("init with two solutions answered %d: %s%s", code, o, e)
	}
	if got := runs(t, root); got != "the websites and agents solutions" {
		t.Errorf("it runs %s", got)
	}
	// What a solution comes with is installed then as it is later, and an
	// administrator named afterwards answers for it.
	if !strings.Contains(o, "installed first-agents 1.0") {
		t.Errorf("init does not say what it installed: %s", o)
	}
	if ev := lastEvent(t, root, "profile.applied"); ev == nil || ev.Detail["packages"] != "first-agents 1.0" || ev.Detail["solutions"] != "websites agents" {
		t.Errorf("recorded as %+v", ev)
	}
	if _, m, err := storedManifest(root); err != nil || len(m.Solutions) != 2 || len(m.Solutions[1].Packages) != 1 {
		t.Errorf("the manifest names %+v (%v)", m.Solutions, err)
	}
	if o, _, code = cliRun(t, root, "", "init", "--solution", "agents,websites"); code != 0 || !strings.Contains(o, "in force already") {
		t.Errorf("the same again answered %d: %s", code, o)
	}
	for _, args := range [][]string{{"--solution", "shop"}, {"--solution", "agents,agents"}, {"--solution", "agents", "--profile", "security"},
		{"--solution", "agents", "--profile", "public"}} {
		if _, e, code := cliRun(t, filepath.Join(t.TempDir(), "st"), "", append([]string{"init"}, args...)...); code != 2 {
			t.Errorf("init %v answered %d: %s", args, code, e)
		}
	}
	// The security install is the security solution alone.
	sec := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, sec, "", "init", "--profile", "security"); code != 0 {
		t.Fatal(e)
	}
	if got := runs(t, sec); got != "the security profile" {
		t.Errorf("it runs %s", got)
	}
	if _, _, code := cliRun(t, sec, "", "init", "--profile", "standard"); code != 0 || runs(t, sec) != "the standard profile" {
		t.Errorf("before anybody has used it, init --profile standard answered %d and it runs %s", code, runs(t, sec))
	}
	// Once somebody has, what it is for is theirs to change.
	if o, e, code := cliRun(t, root, "", "init", "--admin", "dana"); code != 0 || !strings.Contains(o, "answered for by dana from now on: checked-drafts, site-answers") {
		t.Fatalf("init --admin answered %d: %s%s", code, o, e)
	}
	if _, e, code := cliRun(t, root, "", "init", "--solution", "security"); code != 3 || !strings.Contains(e, "quilzo solution on") {
		t.Errorf("init changed what a store in use is for: %d %s", code, e)
	}
}

// Switching a solution is one decision: one record naming what it changed
// and asked for, one signed manifest that says the same, and the packages
// it brings installed as any package is.
func TestSwitchingASolutionIsOneDecision(t *testing.T) {
	root := openStore(t)
	if err := cmdSolution(root, []string{"on", "agents"}); err != nil {
		t.Fatal(err)
	}
	ev := lastEvent(t, root, "profile.solution.on")
	if ev == nil || ev.Detail["solution"] != "agents" || ev.Detail["features_off"] != "commerce social experiments personalisation boards scripts" ||
		ev.Detail["features_on"] != "" || ev.Detail["packages"] != "first-agents 1.0" || ev.Detail["solutions"] != "agents" || ev.Kind != audit.KindHuman {
		t.Fatalf("recorded as %+v", ev)
	}
	declared, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site-answers", "checked-drafts"} {
		if _, ok := declared.Agents[name]; !ok {
			t.Errorf("%s is not declared", name)
		}
	}
	sm, m, err := storedManifest(root)
	if err != nil || sm.Digest != ev.Detail["manifest"] {
		t.Fatalf("the manifest is %v (%v), and the record names %s", sm, err, ev.Detail["manifest"])
	}
	in, err := loadInstalledFeatures(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Solutions) != 1 || len(m.Solutions[0].Packages) != 1 || in["first-agents"] == nil || m.Solutions[0].Packages[0].Digest != in["first-agents"].Digest {
		t.Errorf("the manifest names %+v, and what is installed is %+v", m.Solutions, in["first-agents"])
	}
	if err := profileRefuses(root, "pay"); err == nil || !strings.Contains(err.Error(), "the agents solution") || !strings.Contains(err.Error(), "The websites solution does") {
		t.Errorf("payments are refused with %v", err)
	}

	// A second one, with packages of its own choosing, and a reason.
	if err := cmdSolution(root, []string{"on", "websites"}); err == nil || !strings.Contains(err.Error(), "a reason is required") {
		t.Errorf("a change with no reason: %v", err)
	}
	if err := cmdSolution(root, []string{"on", "websites", "--packages", "events", "--reason", "the conference needs a site"}); err != nil {
		t.Fatal(err)
	}
	if in, _ = loadInstalledFeatures(root); in["events"] == nil || in["blog"] != nil {
		t.Errorf("installed: %v", in)
	}
	if runs(t, root) != "the websites and agents solutions" || profileRefuses(root, "pay") != nil {
		t.Errorf("it runs %s", runs(t, root))
	}

	// Switched off, its features stop and what it brought stays.
	if err := cmdSolution(root, []string{"off", "websites", "--reason", "the conference is over"}); err != nil {
		t.Fatal(err)
	}
	if in, _ = loadInstalledFeatures(root); in["events"] == nil || profileRefuses(root, "pay") == nil {
		t.Error("switching websites off took its events out, or left payments running")
	}
	if on, off := recorded(t, root, "profile.solution.on"), recorded(t, root, "profile.solution.off"); on != 2 || off != 1 {
		t.Errorf("three decisions are recorded as %d on and %d off", on, off)
	}
	var blocked errMisused
	if err := cmdSolution(root, []string{"off", "agents", "--reason", "no longer"}); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "profile apply standard") {
		t.Errorf("switching the last one off: %v", err)
	}
}

// What would stop a package is found before anything is written, and a
// package that is there already is not asked for again.
func TestAPackageThatCannotGoInStopsTheDecision(t *testing.T) {
	root := openStore(t)
	if err := cmdAgent(root, []string{"new", "site-answers", "--kind", "retrieval"}); err != nil {
		t.Fatal(err)
	}
	head := recorded(t, root, "profile.solution.on")
	err := cmdSolution(root, []string{"on", "agents"})
	if err == nil || !strings.Contains(err.Error(), "site-answers") || !strings.Contains(err.Error(), "--packages none") {
		t.Fatalf("a package whose agent is there already: %v", err)
	}
	if fileExists(profilePath(root)) || recorded(t, root, "profile.solution.on") != head {
		t.Error("a decision that was refused was made")
	}
	if err := cmdSolution(root, []string{"on", "agents", "--packages", "none"}); err != nil {
		t.Fatal(err)
	}
	if in, _ := loadInstalledFeatures(root); len(in) != 0 {
		t.Errorf("--packages none installed %v", in)
	}
	var missing errNotFound
	if err := cmdSolution(root, []string{"on", "websites", "--packages", "first-agents", "--reason", "a site"}); !errors.As(err, &missing) {
		t.Errorf("a package that suits another solution: %v", err)
	}
	if err := cmdBlog(root, []string{"setup"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdSolution(root, []string{"on", "websites", "--packages", "blog", "--reason", "a site"}); err != nil {
		t.Errorf("a package that is installed already: %v", err)
	}
	if ev := lastEvent(t, root, "profile.solution.on"); ev == nil || ev.Detail["packages"] != "" {
		t.Errorf("the record says it asked for what was there: %+v", ev)
	}
}

// A package that asks for two approvals waits for the second, whoever
// switched the solution on; the solution is on, and the request is the
// package's own. Asked again, it is not asked for twice.
func TestAPackageWaitsForItsSecondPerson(t *testing.T) {
	root := openStore(t)
	if err := cmdAuth(root, []string{"grant", "sam", "admin"}); err != nil {
		t.Fatal(err)
	}
	sending := feature.BlogPackage()
	sending.Webhooks = []feature.Webhook{{URL: "https://hooks.example.com/posts", Note: "tells the newsroom"}}
	defer func(was func() []ready) { readyMade = was }(readyMade)
	readyMade = func() []ready {
		return []ready{{sending, "posts"}, {eventsPackage(), "events"}, {feature.FirstAgentsPackage(), "agents"}}
	}
	did, err := switchSolutions(root, resolveCaller(root, ""), solutionSwitch{Names: []string{profile.Websites}, On: true, Packages: []string{"blog"}})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := pendingFeatures(root)
	if err != nil || len(waiting) != 1 || len(did.Packages) != 1 || did.Packages[0].State != "waiting" || did.Packages[0].Request != waiting[0].ID ||
		did.Packages[0].Digest != waiting[0].Digest || !strings.Contains(did.packagesInWords(), "Blog waits for a second person") {
		t.Fatalf("%+v, and waiting are %+v (%v)", did.Packages, waiting, err)
	}
	v, err := viewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	if web := v.Solutions[0]; !web.On || web.Offers[0].State != "waiting" || web.Offers[1].State != "" || web.Refused == "" {
		t.Errorf("websites reads %+v", web)
	}
	if _, err := switchSolutions(root, resolveCaller(root, ""), solutionSwitch{Names: []string{profile.Agents}, On: true, Reason: "and agents"}); err != nil {
		t.Fatal(err)
	}
	if did, err = switchSolutions(root, resolveCaller(root, ""), solutionSwitch{Names: []string{profile.Websites}, Reason: "not after all"}); err != nil || len(did.Stay) != 0 {
		t.Errorf("a package nobody approved is said to stay: %+v %v", did, err)
	}
	if did, err = switchSolutions(root, resolveCaller(root, ""), solutionSwitch{Names: []string{profile.Websites}, On: true, Packages: []string{"blog"},
		Reason: "yes after all"}); err != nil || len(did.Packages) != 0 {
		t.Errorf("a package that waits already was asked for again: %+v %v", did, err)
	}
}

// What an installation is for is a person's to say: an administrator's, and
// never a model's.
func TestOnlyAnAdministratorSaysWhatItIsFor(t *testing.T) {
	root := openStore(t)
	if err := cmdAuth(root, []string{"grant", "kit", "publisher"}); err != nil {
		t.Fatal(err)
	}
	ask := solutionSwitch{Names: []string{profile.Agents}, On: true}
	flagToken = personToken(t, root, "kit", auth.RolePublisher)
	if _, err := switchSolutions(root, resolveCaller(root, ""), ask); err == nil {
		t.Error("a publisher said what the installation is for")
	}
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	model := resolveCaller(root, "")
	model.Kind = audit.KindAI
	var blocked errBlocked
	if _, err := switchSolutions(root, model, ask); !errors.As(err, &blocked) {
		t.Errorf("a model said what the installation is for: %v", err)
	}
	if fileExists(profilePath(root)) {
		t.Error("something was written")
	}
}

// The solutions are on every surface: the screen shows each with exactly
// what switching it would change before the form that does it, the starting
// screen asks and then follows, the API makes the same decision, and the
// agent interface reads it.
func TestTheSolutionsAreOnEverySurface(t *testing.T) {
	root := openStore(t)
	srv, tok := screenFor(t, root, func(srv *admin.Server) {
		wireProfile(srv, root, sessionCaller)
		srv.Features = featureHooks(root, sessionCaller)
	})
	start := adminGet(t, srv, "/start", tok)
	if !strings.Contains(start, "What is this installation for?") || !strings.Contains(start, `href="/security/profile/solution?name=agents"`) ||
		strings.Contains(start, "Give the agents a model") {
		t.Errorf("the starting screen does not ask what it is for, or answers for the person")
	}
	accessible(t, "/start (asking)", start)
	page := adminGet(t, srv, "/security/profile", tok)
	if !strings.Contains(page, "Nobody has said what this installation is for") || !strings.Contains(page, `href="/security/profile/solution?name=websites"`) {
		t.Error("the screen does not say nobody has chosen, or offers no solution")
	}
	accessible(t, "/security/profile (nothing chosen)", page)

	preview := adminGet(t, srv, "/security/profile/solution?name=agents", tok)
	for _, want := range []string{"<strong>Payments and commerce</strong> is switched off", `name="solution" value="agents"`,
		`value="first-agents" checked`, "(optional the first time)"} {
		if !strings.Contains(preview, want) {
			t.Errorf("what switching agents on would change does not say %q:\n%s", want, preview)
		}
	}
	if fileExists(profilePath(root)) {
		t.Error("looking at what it would change changed it")
	}
	accessible(t, "/security/profile/solution", preview)
	act := func(form url.Values) string {
		t.Helper()
		loc, _, _ := strings.Cut(adminPost(t, srv.Handler(), "/security/profile/act", tok, form).Header().Get("Location"), "#")
		return adminGet(t, srv, loc, tok)
	}
	// Every box unticked is no package, and not the ones it comes with.
	said := act(url.Values{"solution": {"agents"}, "to": {"on"}})
	if !strings.Contains(said, "Agents is switched on.") || !strings.Contains(said, "the agents solution") {
		t.Errorf("switching it on from the screen says\n%s", said)
	}
	if in, _ := loadInstalledFeatures(root); len(in) != 0 {
		t.Errorf("with every box unticked it installed %v", in)
	}
	if ev := lastEvent(t, root, "profile.solution.on"); ev == nil || ev.Detail["surface"] != "admin" || !ev.Verified {
		t.Errorf("recorded as %+v", ev)
	}
	accessible(t, "/security/profile (agents)", said)
	if start = adminGet(t, srv, "/start", tok); strings.Contains(start, "What is this installation for?") || !strings.Contains(start, "Give the agents a model") ||
		strings.Contains(start, "Give it a shape") || !strings.Contains(start, "For what this installation runs: Agents") {
		t.Error("the starting screen does not follow what was chosen")
	}
	said = act(url.Values{"solution": {"websites"}, "to": {"on"}, "package": {"blog", "events"}})
	if !strings.Contains(said, `id="err-reason"`) || !strings.Contains(said, `href="#reason"`) || strings.Contains(runs(t, root), "websites") {
		t.Errorf("a second solution with no reason is not named beside its field:\n%s", said)
	}
	accessible(t, "/security/profile/solution (with an error)", said)
	said = act(url.Values{"solution": {"websites"}, "to": {"on"}, "package": {"blog", "events"}, "reason": {"the newsroom"}})
	if !strings.Contains(said, "Blog is installed. Events is installed.") {
		t.Errorf("the screen does not say what became of the packages:\n%s", said)
	}
	if !strings.Contains(adminGet(t, srv, "/security/profile/solution?name=websites", tok), "<strong>Payments and commerce</strong> is switched off") {
		t.Error("the screen does not say what switching websites off would change")
	}
	if rec := adminPost(t, srv.Handler(), "/security/profile/act", tok, url.Values{"solution": {"shop"}, "to": {"on"}}); !strings.Contains(rec.Header().Get("Location"), "e=") {
		t.Errorf("a solution there is none of answered %s", rec.Header().Get("Location"))
	}

	// The HTTP API: an administrator's, and a reader's refused.
	if err := cmdAuth(root, []string{"grant", "kit", "reader"}); err != nil {
		t.Fatal(err)
	}
	kit := personToken(t, root, "kit", auth.RoleReader)
	pol, _ := loadPolicy(root)
	toks, _ := loadTokens(root)
	h := securityAPIFor(root, pol, toks)
	call := func(token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/profile/solutions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for body, want := range map[string]int{
		`{"solutions": ["security"], "reason": "a programme"}`:                                      http.StatusBadRequest,
		`{"solutions": ["shop"], "on": true, "reason": "a programme"}`:                              http.StatusNotFound,
		`{"solutions": ["websites"], "on": true, "reason": "again"}`:                                http.StatusBadRequest,
		`{"solutions": ["websites"], "on": false, "reason": "moved", "packages": ["blog"]}`:         http.StatusBadRequest,
		`{"solutions": ["security"], "on": true, "reason": "a programme", "packages": ["nothing"]}`: http.StatusNotFound,
	} {
		if rec := call(flagToken, body); rec.Code != want {
			t.Errorf("%s answered %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := call(kit, `{"solutions": ["security"], "on": true, "reason": "mine"}`); rec.Code != http.StatusForbidden {
		t.Errorf("a reader said what the installation is for: %d", rec.Code)
	}
	rec := call(flagToken, `{"solutions": ["websites"], "on": false, "reason": "the site moved"}`)
	var did solutionSwitched
	if err := json.Unmarshal(rec.Body.Bytes(), &did); err != nil || rec.Code != http.StatusOK || did.Runs != "the agents solution" ||
		!slices.Equal(did.Stay, []string{"blog", "events"}) || len(did.Off) != 6 || did.Manifest == "" {
		t.Errorf("the API answered %d %s", rec.Code, rec.Body.String())
	}
	if ev := lastEvent(t, root, "profile.solution.off"); ev == nil || ev.Detail["surface"] != "api" {
		t.Errorf("recorded as %+v", ev)
	}

	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	text, mErr := callTool(t, buildMCP(root, s, human("dana"), "templates"), "quilzo_read", "profile_status", nil)
	if mErr != nil || !strings.Contains(text, "the agents solution") || !strings.Contains(text, "first-agents") {
		t.Errorf("profile_status answered %v %s", mErr, text)
	}
}

// Every ready-made package is one its own checks take, printed as the file
// quilzo feature install reads, and a solution offers only those there are.
func TestReadyMadePackagesInstallAsTheyAre(t *testing.T) {
	root := openStore(t)
	seen := map[string]bool{}
	for _, r := range readyMade() {
		seen[r.p.Name] = true
		if r.about == "" || r.p.Title == "" {
			t.Errorf("%s says nothing of itself", r.p.Name)
		}
		body, code := "", 0
		if body, _, code = cliRun(t, root, flagToken, "feature", "ready", r.p.Name); code != 0 {
			t.Fatalf("feature ready %s answered %d", r.p.Name, code)
		}
		file := filepath.Join(t.TempDir(), r.p.Name+".json")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := cmdFeature(root, []string{"install", file}); err != nil {
			t.Errorf("%s: %v", r.p.Name, err)
		}
	}
	for _, sol := range profile.Solutions() {
		for _, name := range sol.Packages {
			if !seen[name] {
				t.Errorf("%s offers %s, which is not shipped", sol.Name, name)
			}
		}
	}
	list, _, code := cliRun(t, root, flagToken, "--json", "feature", "ready")
	var got []map[string]string
	if err := json.Unmarshal([]byte(list), &got); err != nil || code != 0 || len(got) != len(seen) {
		t.Errorf("feature ready --json answered %d %s", code, list)
	}
	if _, _, code := cliRun(t, root, flagToken, "feature", "ready", "nothing"); code != 4 {
		t.Errorf("a package there is none of answered %d", code)
	}
}
