// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/handoff"
)

// withAnaTalking is withAna's store, where she also asked the chatbot for a
// person and wrote her address there, and dana looks after it with the owner.
func withAnaTalking(t *testing.T) (root, token string) {
	t.Helper()
	root, token, _ = withAna(t)
	_, id, err := handoff.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handoffStore(root).Open("help", id, "do you open late?", "Write to me at "+anaTyped+". Ana", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, id, _ = handoff.NewSecret()
	if _, err := handoffStore(root).Open("help", id, "", "I am "+joanaAddr, time.Now()); err != nil {
		t.Fatal(err)
	}
	pol, err := loadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	for who, role := range map[string]auth.Role{"dana": auth.RoleAdmin, "ed": auth.RolePublisher} {
		if err := pol.Grant(auth.Binding{Principal: who, Role: role, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	return root, token
}

// The admin's screen does what `quilzo person` does, over the same store:
// for a Quilzo that is online it is the only way there is.
func TestAPersonIsFoundTakenAndErasedInTheAdmin(t *testing.T) {
	root, _ := withAnaTalking(t)
	srv, tok := screenFor(t, root, func(srv *admin.Server) { srv.OnePerson = onePersonHooks(root, sessionCaller) })
	h := srv.Handler()
	ask := func(want int, form url.Values) string {
		t.Helper()
		res := adminPost(t, h, "/person", tok, form)
		if res.Code != want {
			t.Fatalf("%v answered %d, not %d: %s", form, res.Code, want, firstLines(res.Body.String(), 40))
		}
		return res.Body.String()
	}

	// By her name without its marks, and by her telephone as she would say it.
	for _, typed := range []string{"ana PEREIRA", "020 7946 0123"} {
		body := ask(200, url.Values{"do": {"look"}, "who": {typed}})
		if !strings.Contains(body, anaAddr) || strings.Contains(body, joanaAddr) {
			t.Errorf("looking for %q does not answer with her and her alone", typed)
		}
	}
	// By her address: what each thing says, hers and nobody else's.
	body := ask(200, url.Values{"do": {"look"}, "who": {anaTyped}})
	accessible(t, "/person", body)
	for _, want := range []string{"Sent through a form", "Conversations", "Bookings", "Newsletter", "Account on the site", "Kept in your app",
		"the side door, please", "Is the shop open on Sunday?", anaClaim, "Download it all", "Erase it all"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
	for _, no := range []string{joanaAddr, "A gate that sticks", "0001"} {
		if strings.Contains(body, no) {
			t.Errorf("the screen shows %q", no)
		}
	}

	// What she is handed: a page to read, and the same as data.
	res := adminPost(t, h, "/person", tok, url.Values{"do": {"take"}, "who": {anaAddr}})
	page := res.Body.String()
	if res.Code != 200 || !strings.HasPrefix(res.Header().Get("Content-Disposition"), "attachment;") ||
		!strings.Contains(page, "Is the shop open on Sunday?") || !strings.Contains(page, "</html>") || strings.Contains(page, joanaAddr) {
		t.Errorf("the page she is handed: %d %s", res.Code, firstLines(page, 10))
	}
	accessible(t, "the page she is handed", page)
	var doc personExported
	if err := json.Unmarshal([]byte(ask(200, url.Values{"do": {"take-data"}, "who": {anaAddr}})), &doc); err != nil || len(doc.Held) < 7 {
		t.Errorf("the same as data: %d things (%v)", len(doc.Held), err)
	}

	// The question first, and nothing is erased by asking, nor with no reason.
	body = ask(200, url.Values{"do": {"ask"}, "who": {anaAddr}})
	if !strings.Contains(body, "Erase everything about "+anaAddr+"?") || !strings.Contains(body, "No, keep it") {
		t.Errorf("there is no question: %s", firstLines(body, 40))
	}
	ask(http.StatusUnprocessableEntity, url.Values{"do": {"erase"}, "who": {anaAddr}})
	ask(http.StatusUnprocessableEntity, url.Values{"do": {"erase"}, "who": {anaAddr}, "basis": {"because"}})
	if kept, err := personGather(root, anaAddr, false); err != nil {
		t.Fatal(err)
	} else if _, all := personTotals(kept); all != len(doc.Held) {
		t.Errorf("without a reason %d of %d things are left", all, len(doc.Held))
	}

	body = ask(200, url.Values{"do": {"erase"}, "who": {anaAddr}, "basis": {"request"}})
	accessible(t, "/person", body)
	if !strings.Contains(body, "Conversations: 1 erased") || !strings.Contains(body, "/register/approvals/item/") {
		t.Errorf("the answer to the erasure: %s", firstLines(body, 80))
	}
	kept, err := personGather(root, anaAddr, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kept {
		if len(k.held) > 0 && k.store != "register" {
			t.Errorf("%s still keeps %+v", k.store, k.held)
		}
	}
	if left, _ := handoffStore(root).List(); len(left) != 1 {
		t.Errorf("%d conversations are left, and one was somebody else's", len(left))
	}

	// The log has each act, by whom and why, and nothing of hers: not what was
	// typed to look for her either.
	raw, err := os.ReadFile(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, no := range []string{anaAddr, anaTyped, "Pereira", "PEREIRA", "7946"} {
		if strings.Contains(string(raw), no) {
			t.Errorf("the log holds %q", no)
		}
	}
	events, _ := audit.Read(auditPath(root))
	seen := map[string]int{}
	for _, e := range events {
		seen[e.Action]++
		if e.Action == "person.erase" && (e.Detail["basis"] != "request" || !strings.HasPrefix(e.Detail["person"], "p_")) {
			t.Errorf("the erasure is written as %v", e.Detail)
		}
	}
	if seen["person.find"] < 3 || seen["person.export"] != 2 || seen["person.erase"] != 1 || seen["handoff.erase"] != 1 {
		t.Errorf("the log has %v", seen)
	}
}

// Whoever may not grant does not get to see that the screen would answer.
func TestOnlyWhoMayGrantOpensEverythingAboutOnePerson(t *testing.T) {
	root, _ := withAnaTalking(t)
	srv, _ := screenFor(t, root, func(srv *admin.Server) { srv.OnePerson = onePersonHooks(root, sessionCaller) })
	toks, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	ed := tokenFor(t, toks, waitingSession{name: "ed", actor: admin.Actor{Name: "ed", Role: auth.RolePublisher, Scope: "/"}})
	if err := saveJSON(tokensPath(root), toks); err != nil {
		t.Fatal(err)
	}
	srv.Tokens = toks
	for _, form := range []url.Values{{"do": {"look"}, "who": {anaAddr}}, {"do": {"take"}, "who": {anaAddr}}, {"do": {"erase"}, "who": {anaAddr}, "basis": {"request"}}} {
		if res := adminPost(t, srv.Handler(), "/person", ed, form); res.Code < 400 || strings.Contains(res.Body.String(), anaName) {
			t.Errorf("a publisher asking %v was answered %d", form, res.Code)
		}
	}
	// And the hooks ask for themselves, whatever a screen lets through.
	hooks := onePersonHooks(root, sessionCaller)
	by := admin.Actor{Name: "ed", Role: auth.RolePublisher, Scope: "/"}
	if _, err := hooks.Kept(anaAddr, by); err == nil {
		t.Error("the hook showed a publisher what is kept")
	}
	if _, err := hooks.Named(anaName, by); err == nil {
		t.Error("the hook looked a name up for a publisher")
	}
	if _, err := hooks.Erase(anaAddr, "request", by); err == nil {
		t.Error("the hook erased somebody for a publisher")
	}
	if _, err := hooks.Take(anaAddr, false, by); err == nil {
		t.Error("the hook handed a publisher the file")
	}
}

// Two people press Erase at once: what one found gone is not a failure.
func TestTwoErasuresOfOnePersonAtOnceBothSayItIsDone(t *testing.T) {
	root, _ := withAnaTalking(t)
	kept, err := personGather(root, joanaAddr, false)
	if err != nil {
		t.Fatal(err)
	}
	c := sessionCaller(admin.Actor{Name: "dana", Role: auth.RoleAdmin, Scope: "/"})
	for range 2 {
		if g := eraseKept(root, joanaAddr, kept, "request", c); !g.complete() {
			t.Errorf("not complete: %v, failed %v", g.err, g.Failed)
		}
	}
}

// The command finds by a name too, and writes the page to read.
func TestAPersonIsFoundByNameAndHandedAPageAtTheConsole(t *testing.T) {
	root, token := withAnaTalking(t)
	o, e, code := cliRun(t, root, token, "--json", "person", "find", "ana pereira")
	var got struct {
		People []personNamed
	}
	if err := json.Unmarshal([]byte(o), &got); code != 0 || err != nil || len(got.People) != 1 || got.People[0].Address != anaAddr {
		t.Fatalf("person find by name: %d %s %s", code, firstLines(o, 20), e)
	}
	if _, _, code := cliRun(t, root, token, "person", "find", "a"); code != 2 {
		t.Errorf("one letter is taken for a name: %d", code)
	}
	file := filepath.Join(t.TempDir(), "ana.html")
	if _, e, code := cliRun(t, root, token, "person", "export", anaAddr, "-o", file); code != 0 {
		t.Fatalf("person export: %d %s", code, e)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "<h1>What is kept about "+anaAddr+"</h1>") || !strings.Contains(string(b), anaClaim) {
		t.Errorf("the page: %s", firstLines(string(b), 20))
	}
}

func TestANameIsMatchedAsPeopleWriteIt(t *testing.T) {
	for _, c := range []struct {
		typed, text string
		want        bool
	}{
		{"Zoe", "Zoë Müller", true}, {"muller zoe", "Zoë Müller", true}, {"Мария", "мария иванова", true},
		{"सीता", "सीता राई", true}, {"Zoe Mill", "Zoë Müller", false}, {"+44 20 7946 0123", "020-7946-0123", true},
		{"020 7946 0123", "+44 (20) 7946 0123", true}, {"7946 0124", "020 7946 0123", false}, {"ana", "", false},
	} {
		is, err := namedBy(c.typed)
		if err != nil || is(c.text) != c.want {
			t.Errorf("%q in %q: %v (%v)", c.typed, c.text, !c.want, err)
		}
	}
	if _, err := namedBy(" a "); err == nil {
		t.Error("one letter is a name")
	}
}
