// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/ucp"
)

// Every pattern the site serves is one the leak check knows how to ask,
// and every one it knows is served: a route added to the site without an
// entry in leakAsks fails here, as it would refuse every publish, and an
// entry for a route that went is not left to pretend it is asked.
func TestEveryPatternTheSiteServesIsAskedByTheLeakCheck(t *testing.T) {
	// Every optional route on: the agentic commerce routes are the only
	// ones a site serves only when it has them.
	st := &public.Site{UCP: &ucp.Catalog{}}
	env := &leakEnv{canary: "c", owned: map[string][]string{"claims": {strings.Repeat("a", 32)}},
		apps:  []leakApp{{"board", public.AppOn{Collection: "claims", Key: "claims"}}},
		forms: []string{"contact"}, chatbots: []string{"help"}, boards: []string{"talk"}, pages: []string{"index"}}
	served := map[string]bool{}
	for _, p := range st.Patterns() {
		served[p.Pattern] = true
		asks, known := leakAsksFor(p.Pattern, env)
		if !known {
			t.Errorf("the site serves %s, which the leak check does not ask: say in leakAsks how to ask it", p.Pattern)
			continue
		}
		if len(asks) == 0 && p.Pattern != "/" {
			t.Errorf("the leak check asks %s nothing", p.Pattern)
		}
	}
	var stale []string
	for pattern := range leakAsks {
		if !served[pattern] {
			stale = append(stale, pattern)
		}
	}
	sort.Strings(stale)
	for _, p := range stale {
		t.Errorf("the leak check asks %s, which the site no longer serves", p)
	}
	if _, known := leakAsksFor("/a-route-added-tomorrow", env); known {
		t.Error("a pattern nobody wrote an entry for is known")
	}
}

// A proper site, keeping claims for its members, with forms, a chatbot,
// bookings, a newsletter, accounts and boards, answers nobody and no other
// member with a made-up member's claim at any address.
func TestTheLeakCheckPassesAProperSite(t *testing.T) {
	root, design := tryingSite(t)
	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Refused() || rep.Skipped != "" {
		t.Fatalf("a proper site: %+v", rep)
	}
	if rep.Asked < 100 || len(rep.Collections) != 1 {
		t.Errorf("asked %d addresses of %v, which checks too little", rep.Asked, rep.Collections)
	}
	// And the gate every publish runs agrees.
	s, _ := store.Open(root)
	found := false
	for _, c := range contentGates(root, s, "", design) {
		if c.Name != "member data" {
			continue
		}
		found = true
		blocking, _, err := c.Run()
		if err != nil || len(blocking) != 0 {
			t.Errorf("the member data gate on a proper site: %v %v", blocking, err)
		}
	}
	if !found {
		t.Fatal("contentGates has no member data gate, so no publish runs the leak check")
	}
}

// A calendar and boards too large for a try to copy are no reason a site
// cannot publish: they start empty for the check.
func TestTheLeakCheckOfALargeCalendarCopiesNone(t *testing.T) {
	root, design := tryingSite(t)
	if err := os.MkdirAll(bookingsDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bookingsDir(root), "large"), []byte("more than a try copies"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := tryMaxCopy
	t.Cleanup(func() { tryMaxCopy = old })
	tryMaxCopy = 1
	rep, err := checkLeaks(root, "", design)
	if err != nil || rep.Refused() || rep.Asked < 100 {
		t.Errorf("a site with a large calendar: %+v %v", rep, err)
	}
}

// A site with nothing kept for members has nothing to plant, and passes
// at once, saying so.
func TestTheLeakCheckOfASiteWithoutMembersRecordsSaysSo(t *testing.T) {
	root, design := builtSite(t)
	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Refused() || !strings.Contains(rep.Skipped, "no collection is kept for members") || rep.Asked != 0 {
		t.Errorf("a site with no collection kept for members: %+v", rep)
	}
}

// An app shows its people each other's work, by its rules, and publishes:
// what is shown to them and to nobody else is looked for in what nobody is
// answered, and what is its writer's alone in what everybody is.
func TestTheLeakCheckKnowsWhoAnAppShowsWhat(t *testing.T) {
	root, design := tryingSite(t)
	was := leakWords
	leakWords = func() (string, string) { return "qzcanaryask", "qzsecretfixed0000000000whole" }
	t.Cleanup(func() { leakWords = was })
	app := appPackage(t, root, teamApp).AppData[0]
	app.Review, app.PerMember = true, 1
	// And its files: one the others are shown, and one its writer's alone.
	app.Fields = append(app.Fields, form.Field{Name: "photo", Label: "Picture", Kind: form.File},
		form.Field{Name: "receipt", Label: "Receipt", Kind: form.File})
	app.Rules = append(app.Rules, memberdata.Rule{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"photo", "receipt"}},
		memberdata.Rule{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"photo"}})
	open := app
	open.Name, open.Title = "ideas", "Ideas"
	open.Rules = append(slices.Clone(app.Rules), memberdata.Rule{Who: memberdata.Anyone, May: memberdata.Read, Fields: []string{"what"}})
	if err := memberdata.Update(root, func(s *memberdata.Set) error {
		s.Collections = append(s.Collections, app, open)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	shows := func(name, view string) map[string]any {
		return map[string]any{"app_data": map[string]any{"name": name, "view": view, "group": "status"}}
	}
	pages["work"] = map[string]any{"title": "Work", public.MembersOnlyField: true, "sections": []any{shows("tasks", "board"), shows("tasks", "table")}}
	pages["ideas"] = map[string]any{"title": "Ideas", "sections": []any{shows("ideas", "cards"), shows("tasks", "list")}}
	s, _ := store.Open(root)
	save := func() {
		t.Helper()
		if _, err := site.SaveDraft(s, pages, "an app", "dana"); err != nil {
			t.Fatal(err)
		}
	}
	save()
	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Refused() || len(rep.Collections) != 3 {
		t.Fatalf("an app that shows what its rules say: %+v", rep)
	}
	// A page that says to everybody what is for people with an account.
	pages["leaky"] = map[string]any{"title": "Lately", "body": leakShared("qzsecretfixed0000000000whole")}
	save()
	if rep, err = checkLeaks(root, "", design); err != nil {
		t.Fatal(err)
	}
	as := map[string]string{}
	for _, l := range rep.Leaks {
		as[l.Address+" as "+l.As] = l.Shows
	}
	if as["GET /leaky as nobody"] != leakMembers || as["GET /leaky as another member"] != "" {
		t.Errorf("what is for people with an account, shown to everybody: %v", rep.Leaks)
	}
}

// An address the site answers and the check does not know is named, and
// refuses the publish: one nobody asked is not one that shows nothing.
func TestAnAddressTheLeakCheckDoesNotKnowRefusesThePublish(t *testing.T) {
	root, design := tryingSite(t)
	was := leakAsks["/robots.txt"]
	t.Cleanup(func() { leakAsks["/robots.txt"] = was })
	delete(leakAsks, "/robots.txt")
	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Refused() || !slices.Equal(rep.Unasked, []string{"/robots.txt"}) || len(rep.Leaks) != 0 {
		t.Errorf("an address the check does not know: %+v", rep)
	}
}

// A site that shows the made-up member's words anywhere is refused, with
// the address named: a page, its Markdown copy, the search page and its
// JSON, the chatbot's knowledge, a listing's page and a record's page,
// each asked by nobody and by another member. The words are planted in
// the content to stand for the code that would have put a member's record
// there; the check cannot tell, and need not.
func TestTheLeakCheckRefusesALeakAndNamesTheAddress(t *testing.T) {
	root, design := tryingSite(t)
	was := leakWords
	leakWords = func() (string, string) { return "qzcanaryask", "qzsecretfixed0000000000whole" }
	t.Cleanup(func() { leakWords = was })

	// A listing of tickets, one of which is the leak, on a page, and a
	// page that leaks by itself.
	ls := &listing.Set{Listings: []listing.Listing{{Name: "open_tickets", Collection: "tickets", Fields: []string{"title"}}}}
	if err := saveJSON(listingPath(root), ls); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	pages["leaky"] = map[string]any{"title": "Claims qzsecretfixed0000000000whole", "body": "This week: qzcanaryask qzsecretfixed0000000000whole."}
	// A page for members only, which no list of the site's addresses has,
	// and one that shows only the start of what a claim says.
	pages["club"] = map[string]any{"title": "Club", public.MembersOnlyField: true, "body": "Claims: qzsecretfixed0000000000whole."}
	pages["clipped"] = map[string]any{"title": "Lately", "body": "Claims: qzsecretfixed0000000…"}
	pages["tickets"] = map[string]any{"title": "Tickets",
		"sections": []any{map[string]any{"listing": map[string]any{"name": "open_tickets"}}}}
	s, _ := store.Open(root)
	if _, err := site.SaveDraft(s, pages, "a leak", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := s.WithRefLock(func() error {
		tree, err := draftTree(s)
		if err != nil {
			return err
		}
		next, _, err := collection.Put(s, tree, "tickets", collection.Record{
			Fields: map[string]any{"title": "qzcanaryask qzsecretfixed0000000000whole"}}, time.Now(), nil)
		if err != nil {
			return err
		}
		return commitTreeNoLock(s, next, "a leaking ticket", "dana")
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := checkLeaks(root, "", design)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Refused() {
		t.Fatalf("a leaking site passed: %+v", rep)
	}
	got := map[string]bool{}
	for _, l := range rep.Leaks {
		got[l.Address+" as "+l.As] = true
	}
	for _, want := range []string{
		"GET /leaky as nobody", "GET /leaky as another member",
		"GET /leaky.md as nobody",
		"GET /search?q=qzcanaryask as nobody",
		"GET /search.json?q=qzcanaryask as another member",
		"GET /tickets as nobody",
		"GET /club as another member",
		"GET /clipped as nobody",
		"what the chatbot help answers from as anybody",
	} {
		if !got[want] {
			t.Errorf("the leak at %s is not named; named: %v", want, rep.Leaks)
		}
	}
	if got["GET /club as nobody"] {
		t.Error("a page for members was shown to nobody")
	}
	// The gate every publish runs refuses, naming them.
	for _, c := range contentGates(root, s, "", design) {
		if c.Name == "member data" {
			blocking, _, err := c.Run()
			if err != nil || len(blocking) < len(rep.Leaks) || !strings.Contains(c.Refusal(len(blocking)), "nothing was published") {
				t.Errorf("the member data gate on a leaking site: %d findings, %v", len(blocking), err)
			}
		}
	}
}

// Publishing refuses a site that leaks, and says so plainly, with the
// address; so does quilzo site check; and the draft is not published.
func TestPublishingRefusesASiteThatLeaksAMembersRecord(t *testing.T) {
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	was := leakWords
	leakWords = func() (string, string) { return "qzcanaryask", "qzsecretfixed" }
	t.Cleanup(func() { leakWords = was })
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{claimsDeclared()}}); err != nil {
		t.Fatal(err)
	}
	tpl := t.TempDir()
	if err := os.WriteFile(filepath.Join(tpl, "page.html"), []byte(`<!doctype html><html lang="en"><head>`+
		`<title>{{ page.title }}</title></head><body><main><h1>{{ page.title }}</h1><p>{{ page.body }}</p></main></body></html>`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := store.Open(root)
	if _, err := site.SaveDraft(s, map[string]any{
		"index": map[string]any{"title": "Home", "body": "Hello."},
		"leaky": map[string]any{"title": "This week", "body": "Claims: qzsecretfixed."},
	}, "first", "test"); err != nil {
		t.Fatal(err)
	}
	// In this process, so the words planted are the ones the check looks
	// for; marked as written by hand, which this fixture is.
	publish := func() error {
		return runPublish(t, root, "--templates", tpl, "--force-unmarked", "--reason", "written by hand")
	}
	err := publish()
	if err == nil || !strings.Contains(err.Error(), "member's record") || !strings.Contains(err.Error(), "nothing was published") {
		t.Errorf("publishing a leaking site: %v", err)
	}
	// What publishing prints above that sentence: the refusing gate's
	// findings, each an address.
	refused, _, gerr := contentGates(root, s, "", tpl).Run()
	if gerr != nil || refused == nil || refused.Check.Name != "member data" {
		t.Fatalf("the gates of a leaking site: %+v %v", refused, gerr)
	}
	named := ""
	for _, f := range refused.Findings {
		named += f.String() + "\n"
	}
	if !strings.Contains(named, "GET /leaky: answered another member") {
		t.Errorf("the refusal does not name the address: %s", named)
	}
	if s.GetRef(site.RefLive) != "" {
		t.Error("the leaking draft was published")
	}
	c, err := checkSiteTouching(root, tpl, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.MemberData == nil || !c.MemberData.Refused() || len(c.MemberData.Leaks) == 0 {
		t.Errorf("site check of a leaking site: %+v", c.MemberData)
	}

	// Mended, it publishes.
	if _, err := site.SaveDraft(s, map[string]any{
		"index": map[string]any{"title": "Home", "body": "Hello."},
	}, "mended", "test"); err != nil {
		t.Fatal(err)
	}
	if err := publish(); err != nil {
		t.Errorf("publishing the mended site: %v", err)
	}
}

// Each request of the check comes from an address of its own, by what the
// site counts a caller by, so a limit reached by the first does not answer
// for the rest.
func TestTheLeakCheckIsNotOneCallerToTheSite(t *testing.T) {
	seen := map[string]int{}
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		addr, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			t.Fatal(err)
		}
		net, _ := addr.Addr().Prefix(64)
		seen[net.String()]++
	})
	for _, n := range []int{0, 1, 2, 0xffff, 0x10000, 0x10001} {
		leakFetch(h, "site.test", n, leakGet("/")[0], "")
	}
	if len(seen) != 6 {
		t.Errorf("six requests came from %d networks: %v", len(seen), seen)
	}
}
