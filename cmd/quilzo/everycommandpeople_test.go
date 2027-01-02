// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/oauthas"
	"github.com/quilzo/quilzo/internal/rated"
)

// The commands the shop of the table (everycommand.txt) cannot show going well:
// they are about what members, visitors and other programs leave there, which a
// line of the table does not make. Here it is put there first, and then the
// words are typed.

// What a member wrote, and their account, are looked after as the help says.
func TestWhatMembersLeaveIsLookedAfterFromTheCommandLine(t *testing.T) {
	root, token, account := withAna(t)
	says := func(want string, line ...string) {
		t.Helper()
		o, e, code := cliRun(t, root, token, line...)
		if code != 0 || !strings.Contains(o, want) {
			t.Errorf("quilzo %s: %d, %q is not in %s%s", strings.Join(line, " "), code, want, o, e)
		}
	}

	says(anaName, "member", "show", account)
	says("disabled "+account, "member", "disable", account)
	says("cannot sign in", "member", "show", account)
	says("enabled "+account, "member", "enable", account)
	if o, _, _ := cliRun(t, root, token, "member", "show", account); strings.Contains(o, "cannot sign in") {
		t.Errorf("enabled, and still: %s", o)
	}

	// Two posts that wait: one is let be seen, one goes.
	posts, err := openPosts(root)
	if err != nil {
		t.Fatal(err)
	}
	letters := board.Board{Name: "letters", Title: "Letters", Moderation: "pre"}
	var wait []string
	for _, words := range []string{"the blue cups are lovely", "buy my watches"} {
		p, err := posts.Add(letters, "index", account, anaName, words)
		if err != nil {
			t.Fatal(err)
		}
		wait = append(wait, p.ID)
	}
	says(wait[1], "board", "held")
	says("approved "+wait[0], "board", "approve", wait[0])
	says("deleted "+wait[1], "board", "delete", wait[1])
	says("nothing waiting", "board", "held")

	// A record others may read once staff have looked at it.
	jobs := memberdata.Collection{Name: "jobs", Title: "Jobs", Notice: "Everybody here reads them.", Purpose: "to share work",
		Basis: "contract", RetentionDays: 30, Review: true, Fields: claimsDeclared().Fields,
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"subject"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"subject"}},
			{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"subject"}},
			{Who: memberdata.Staff, May: memberdata.Read, Fields: []string{"subject"}},
		}}
	set, err := memberdata.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	set.Collections = append(set.Collections, jobs)
	if err := memberdata.Save(root, set); err != nil {
		t.Fatal(err)
	}
	md, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	job, err := md.Create(&jobs, account, map[string]string{"subject": "mend the gate"})
	if err != nil {
		t.Fatal(err)
	}
	says(job.ID, "memberdata", "records", "jobs", "--waiting")
	says("is shown to the people", "memberdata", "let", "jobs", job.ID)
	if o, _, _ := cliRun(t, root, token, "memberdata", "records", "jobs", "--waiting"); strings.Contains(o, job.ID) {
		t.Errorf("let be seen, and still waiting: %s", o)
	}
	says("is shown to nobody but", "memberdata", "hide", "jobs", job.ID)
	says(job.ID, "memberdata", "records", "jobs", "--waiting")

	// What a customer said of a visit.
	st, now := saidStore(root), time.Now()
	who, err := reviewWho(root, anaTyped)
	if err != nil {
		t.Fatal(err)
	}
	end, err := st.Ask("booking-1", "Haircut", "service:cut", who, now, now)
	if err != nil {
		t.Fatal(err)
	}
	id, key, _ := strings.Cut(end, "/")
	if _, _, err := st.Say(id, key, rated.Said{Stars: 2, Words: "The chair wobbled.", Name: anaName}, now); err != nil {
		t.Fatal(err)
	}
	says("on the site under it", "reviews", "answer", id, "We mended it.")
	says("We mended it.", "reviews", "list")
	says("", "reviews", "hide", id, "--because", "private")
	says("are not shown: private", "reviews", "list")
	says("", "reviews", "unhide", id)
	if o, _, _ := cliRun(t, root, token, "reviews", "list"); strings.Contains(o, "not shown") {
		t.Errorf("shown again, and the list says: %s", o)
	}
}

// Letters and the newsletter, with a server that takes what it is given.
func TestLettersGoFromTheCommandLine(t *testing.T) {
	root, sent := newsletterStore(t)
	flagToken = personToken(t, root, "dana", "admin")
	t.Cleanup(func() { flagToken = "" })
	does := func(run func(string, []string) error, line ...string) string {
		t.Helper()
		said, err := humanOutput(t, func() error { return run(root, line) })
		if err != nil {
			t.Errorf("%s: %v", strings.Join(line, " "), err)
		}
		return said
	}

	does(cmdMail, "test", "ann@example.com")
	finishBackground(10 * time.Second)
	if len(*sent) != 1 || (*sent)[0].To != "ann@example.com" {
		t.Fatalf("a test letter: %+v", *sent)
	}
	does(cmdLetters, "on")
	if said := does(cmdLetters, "test", "ann@example.com"); !strings.Contains(said, "sent to ann@example.com") || len(*sent) < 3 {
		t.Errorf("trying the letters: %d, %s", len(*sent), said)
	}
	does(cmdLetters, "off")

	*sent = nil
	does(cmdNewsletter, "add", "ann@example.com")
	if len(*sent) != 1 || !strings.Contains((*sent)[0].Body, "https://crumb.example/newsletter/confirm?") {
		t.Fatalf("whoever is added is asked first: %+v", *sent)
	}
	confirmed(t, root, "ann@example.com")
	*sent = nil
	does(cmdNewsletter, "test", "october", "--to", "dana@example.com")
	if len(*sent) != 1 || (*sent)[0].To != "dana@example.com" {
		t.Errorf("a test of an issue: %+v", *sent)
	}
	*sent = nil
	does(cmdNewsletter, "send", "october", "--yes")
	if len(*sent) != 1 || (*sent)[0].To != "ann@example.com" {
		t.Errorf("an issue: %+v", *sent)
	}

	is, err := proposeIssue(root, "index", "News", "a note", asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if said := does(cmdNewsletter, "dismiss", is.ID); !strings.Contains(said, "nobody gets it") {
		t.Errorf("setting an issue aside says %q", said)
	}
	list, err := openNewsletter(root)
	if err != nil {
		t.Fatal(err)
	}
	if now, err := list.Issue(is.ID); err != nil || now.State != newsletter.Dismissed {
		t.Errorf("set aside, and it is %+v, %v", now, err)
	}
}

// An app somebody connected is asked about and ended.
func TestAConnectedAppIsEndedFromTheCommandLine(t *testing.T) {
	root, _ := identityStore(t)
	flagToken = personToken(t, root, "dana", "admin")
	t.Cleanup(func() { flagToken = "" })
	now := time.Now()
	g := oauthas.Grant{ID: "gr_00000000000000a1", Principal: "dana", Client: "https://app.example.com/meta", ClientName: "Notes app",
		Scopes: []string{"mcp:read"}, Resource: "https://admin.example.org/mcp", Created: now, Expires: now.Add(24 * time.Hour)}
	writeGrants(t, root, g)
	said, err := humanOutput(t, func() error { return cmdApps(root, []string{"could", g.ID, "list_pages"}) })
	if err != nil || said == "" {
		t.Errorf("could it: %v, %q", err, said)
	}
	if said, err := humanOutput(t, func() error { return cmdApps(root, []string{"disconnect", g.ID}) }); err != nil || !strings.Contains(said, "ended") {
		t.Errorf("ended: %v, %q", err, said)
	}
	if err := cmdApps(root, []string{"disconnect", g.ID}); exitCode(err) != 4 {
		t.Errorf("ended twice: %v", err)
	}
}

// A newer database of flaws is taken in, and an older one is not.
func TestANewerDatabaseOfFlawsIsTakenIn(t *testing.T) {
	root := mailStore(t)
	database := func(of time.Time) string {
		file := filepath.Join(t.TempDir(), "vulndb.zip")
		f, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		for name, v := range map[string]any{
			"index/db.json": map[string]any{"modified": of},
			"ID/GO-2026-0001.json": map[string]any{"schema_version": "1.3.1", "id": "GO-2026-0001", "modified": of, "summary": "a flaw",
				"affected": []any{map[string]any{"package": map[string]any{"name": "stdlib", "ecosystem": "Go"},
					"ranges": []any{map[string]any{"type": "SEMVER", "events": []any{map[string]any{"introduced": "0"}, map[string]any{"fixed": "1.0.1"}}}}}}},
		} {
			w, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return file
	}
	soon := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	said, err := humanOutput(t, func() error { return cmdSelf(root, []string{"update", database(soon)}) })
	if err != nil || !strings.Contains(said, "kept 1 ") {
		t.Errorf("a newer one: %v, %s", err, said)
	}
	if err := cmdSelf(root, []string{"update", database(soon.Add(-48 * time.Hour))}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("an older one: %v", err)
	}
}

// What somebody asked to install is turned down, and it is gone.
func TestAnInstallIsTurnedDownFromTheCommandLine(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, nil), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	wait, err := pendingFeatures(root)
	if err != nil || len(wait) != 1 {
		t.Fatalf("waiting: %v %v", wait, err)
	}
	flagToken = personToken(t, root, "sam", "admin")
	t.Cleanup(func() { flagToken = "" })
	if said, err := humanOutput(t, func() error { return cmdFeature(root, []string{"decline", wait[0].ID}) }); err != nil || said == "" {
		t.Errorf("turned down: %v, %q", err, said)
	}
	if wait, err := pendingFeatures(root); err != nil || len(wait) != 0 {
		t.Errorf("and still there: %v %v", wait, err)
	}
}

// A work is cited only where the index has it, and a passage of it is quoted.
func TestAWorkIsCitedAndQuotedFromTheCommandLine(t *testing.T) {
	root, _ := identityStore(t)
	standInIndex(t)
	flagToken = personToken(t, root, "dana", "admin")
	t.Cleanup(func() { flagToken = "" })
	does := func(line ...string) string {
		t.Helper()
		said, err := humanOutput(t, func() error { return cmdResearch(root, line) })
		if err != nil || strings.TrimSpace(said) == "" {
			t.Errorf("research %s: %v, %q", strings.Join(line, " "), err, said)
		}
		return said
	}
	does("new", "fever", "--question", "Does aspirin lower fever?")
	if said := does("search", "aspirin"); !strings.Contains(said, "10.1000/aspirin") {
		t.Errorf("searching says %s", said)
	}
	does("cite", "fever", "doi:10.1000/aspirin")
	p, err := researchStore(root).Load("fever")
	if err != nil || len(p.Sources) != 1 {
		t.Fatalf("cited: %+v, %v", p, err)
	}
	does("quote", "fever", p.Sources[0].Key, "Aspirin lowers fever.")
	if p, err := researchStore(root).Load("fever"); err != nil || len(p.Sources[0].Passages) != 1 {
		t.Errorf("quoted: %+v, %v", p, err)
	}
}

// A group of companies is named as the answer about none says to, and then
// each is shown, measured, and may lean on the one above it.
func TestAGroupOfCompaniesFromTheCommandLine(t *testing.T) {
	root := mailStore(t)
	flagToken = ""
	does := func(run func(string, []string) error, line ...string) string {
		t.Helper()
		said, err := humanOutput(t, func() error { return run(root, line) })
		if err != nil {
			t.Errorf("%s: %v", strings.Join(line, " "), err)
		}
		return said
	}
	var lines []string
	for _, l := range strings.Split(does(cmdEntity, "tree"), "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "{") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("the answer about none shows %q", lines)
	}
	if err := os.MkdirAll(filepath.Dir(entitiesPath(root)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entitiesPath(root), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if said := does(cmdEntity, "tree"); !strings.Contains(said, "Ink Press") || !strings.Contains(said, "2 companies") {
		t.Errorf("the tree: %s", said)
	}
	if said := does(cmdEntity, "report"); !strings.Contains(said, "the 2 companies under group") || strings.Contains(said, "(ies)") {
		t.Errorf("the report: %s", firstLines(said, 6))
	}
	if said := does(cmdEntity, "relies", "ink", "group", "quilzo/AC-2", "--because", "one place does it for both"); !strings.Contains(said, "ink relies on group") {
		t.Errorf("relying: %s", said)
	}
	if said := does(cmdEntity, "report", "ink"); !strings.Contains(said, "1 company") {
		t.Errorf("one company's report: %s", firstLines(said, 6))
	}
}
