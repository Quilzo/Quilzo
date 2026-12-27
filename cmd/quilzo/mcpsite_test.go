// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/webimport"
)

// siteCrew is an agent at the machine interface, acting for dana.
func siteCrew(t *testing.T, root string) func(tool, op string, args map[string]any) map[string]any {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("dana"), "templates")
	return func(tool, op string, args map[string]any) map[string]any {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": tool, "arguments": map[string]any{"operation": op, "arguments": args}})
		resp := srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		b, _ := json.Marshal(resp)
		var out map[string]any
		if resp.Error != nil {
			return map[string]any{"error": resp.Error.Message}
		}
		var res struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		}
		rb, _ := json.Marshal(resp.Result)
		if err := json.Unmarshal(rb, &res); err != nil || len(res.Content) == 0 {
			t.Fatalf("%s answered %s", op, b)
		}
		if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &out) != nil {
			return map[string]any{"error": res.Content[0].Text}
		}
		return out
	}
}

// An agent builds a whole site. It waits as a proposal, installed by
// nobody; the person it acted for installs it as their own decision, and
// it leaves the list. The agent then fills in what the person told it, and
// those pages say an agent wrote them.
func TestAnAgentBuildsASiteAndAPersonInstallsIt(t *testing.T) {
	root, _ := siteStore(t)
	call := siteCrew(t, root)

	got := call("quilzo_write", "site_build", map[string]any{
		"description": "A plumber in Leeds: boilers, leaks and bathrooms", "name": "Leeds Plumbing"})
	id, _ := got["proposal"].(string)
	if id == "" || got["error"] != nil {
		t.Fatalf("the agent's build: %v", got)
	}
	if fill, _ := got["to_fill"].([]any); len(fill) == 0 {
		t.Fatalf("a site built from a sentence has nothing to fill in: %v", got)
	}
	if n, _ := siteSettings(t, root); n == "Leeds Plumbing" {
		t.Fatal("an agent's site was installed")
	}
	list, err := proposals(root)
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].For != "dana" || list[0].By != "mcp-client" {
		t.Fatalf("waiting: %+v, %v", list, err)
	}
	// Built again, the newer one replaces it rather than waiting beside it.
	again := call("quilzo_write", "site_build", map[string]any{
		"description": "A plumber in Leeds: boilers, leaks and bathrooms", "name": "Leeds Plumbing"})
	if list, _ := proposals(root); len(list) != 1 || list[0].ID != again["proposal"] {
		t.Fatalf("built twice, waiting: %+v", list)
	}
	id = again["proposal"].(string)

	// The agent cannot install it, however it asks.
	agent := asAdmin("dana")
	agent.Kind, agent.Model = audit.KindAI, "mcp-client"
	if err := installFeatureFile(root, proposalPath(root, id), "", "", agent); err == nil {
		t.Fatal("an agent installed what it proposed")
	}
	if err := dismissProposal(root, id, agent); err == nil {
		t.Fatal("an agent set a proposal aside")
	}

	// A person reads it and installs it: two approve a contact form.
	if err := installFeatureFile(root, proposalPath(root, id), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	approveWaiting(t, root, "sam")
	if n, _ := siteSettings(t, root); n != "Leeds Plumbing" {
		t.Fatalf("installed, the site is called %q", n)
	}
	if list, _ := proposals(root); len(list) != 0 {
		t.Fatalf("an installed proposal is still waiting: %+v", list)
	}
	if r := provenanceOf(t, root, "index"); r.SourceType != provenance.AlgorithmicMedia {
		t.Fatalf("the builder's page is marked %+v", r)
	}

	blanks := call("quilzo_read", "site_blanks", nil)
	whats, _ := blanks["blanks"].([]any)
	if len(whats) == 0 {
		t.Fatalf("no blanks: %v", blanks)
	}
	what := whats[0].(string)
	filled := call("quilzo_write", "site_fill", map[string]any{"values": map[string]any{what: "Something the person said"}})
	pages, _ := filled["pages"].([]any)
	if filled["error"] != nil || len(pages) == 0 {
		t.Fatalf("the agent's fill: %v", filled)
	}
	r := provenanceOf(t, root, pages[0].(string))
	if r.SourceType != provenance.CompositeWithTrainedAlgorithmicMedia || r.Model != "mcp-client" {
		t.Fatalf("a page an agent filled in is marked %+v", r)
	}
}

// A fill touches each page by its own path, so a deny on a page holds
// against filling it as it does against editing it.
func TestAFillRespectsADenyOnThePage(t *testing.T) {
	root, _ := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds", Name: "Leeds Plumbing"}, false)
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	known, _ := builderBlanks(root)
	whats, on := siteBlanks(pages, known)
	if len(whats) == 0 {
		t.Fatal("nothing to fill")
	}
	page := on[whats[0]][0]
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		if err := p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
			return err
		}
		return p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/" + page, Deny: true})
	}); err != nil {
		t.Fatal(err)
	}
	rae := human("rae")
	rae.Role = auth.RoleAuthor
	if _, _, err := fillSite(root, map[string]string{whats[0]: "x"}, rae); err == nil || !strings.Contains(err.Error(), "not yours") {
		t.Fatalf("rae filled a page denied to her: %v", err)
	}
}

// A blank on a page the caller may not read is not named to them, nor is
// the page. site_blanks named every page each blank is on, and site_fill
// refused a fill by naming the page it could not change, so somebody denied
// a page learned its name from both, where list_pages leaves it out.
func TestABlankOnAPageOutOfReachIsNotNamed(t *testing.T) {
	root, _ := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds", Name: "Leeds Plumbing"}, false)
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	known, _ := builderBlanks(root)
	whats, on := siteBlanks(pages, known)
	what, page := "", ""
	for _, w := range whats {
		if len(on[w]) > 1 {
			what, page = w, on[w][len(on[w])-1]
			break
		}
	}
	if what == "" {
		t.Fatalf("no blank is on two pages: %v", on)
	}
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		if err := p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
			return err
		}
		return p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/" + page, Deny: true})
	}); err != nil {
		t.Fatal(err)
	}
	call := mcpAs(t, root, withRole("rae", auth.RoleAuthor))
	if got := call("quilzo_read", "list_pages", nil); strings.Contains(got, page) {
		t.Fatalf("list_pages named the page out of reach: %s", got)
	}
	got := call("quilzo_read", "site_blanks", nil)
	if strings.Contains(got, `\"`+page+`\"`) || !strings.Contains(got, what) {
		t.Errorf("site_blanks: %s", got)
	}
	got = call("quilzo_write", "site_fill", map[string]any{"values": map[string]any{what: "x"}})
	if !refused(got) || strings.Contains(got, "/"+page) || strings.Contains(got, " "+page+" ") ||
		!strings.Contains(got, "not yours to change") {
		t.Errorf("site_fill: %s", got)
	}
}

// filledByAnAgent is a site a person built and published, whose blanks an
// agent at the machine interface then filled in for dana, with dana's
// token where a command asks for one. It answers the store, its
// templates and the draft the agent's fill made.
func filledByAnAgent(t *testing.T) (root, tpl string, s *store.Store, agents string) {
	t.Helper()
	root, tpl = siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds", Name: "Leeds Plumbing"}, false)
	t.Cleanup(func() { finishBackground(10 * time.Second) })
	ts, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := ts.Issue("dana", "dana", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	if s, err = store.Open(root); err != nil {
		t.Fatal(err)
	}
	// What a person installed is live, so the agent's fill is all a
	// publish would be asked about.
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	known, _ := builderBlanks(root)
	whats, _ := siteBlanks(pages, known)
	if len(whats) == 0 {
		t.Fatal("a built site has nothing to fill in")
	}
	values := map[string]any{}
	for _, what := range whats {
		values[what] = "what dana said"
	}
	if got := siteCrew(t, root)("quilzo_write", "site_fill", map[string]any{"values": values}); got["error"] != nil {
		t.Fatalf("the agent's fill: %v", got)
	}
	return root, tpl, s, s.GetRef(site.RefDraft)
}

// A fill an agent makes over the machine interface waits for a person's
// approval on every surface that publishes, as its write_page does, and a
// person's own fill is theirs and asks nobody.
//
// Its commit said "fill in N blanks" under the name of the person the agent
// acted for, as a person's own fill does, and the approval gate reads who
// wrote a commit from its message. So the agent's facts in the address, the
// prices and the hours were taken for a person's, and published from the
// command line, the machine interface and the browser with no person having
// read them, though the pages themselves said an agent wrote them.
func TestAFillAnAgentMakesWaitsForAPerson(t *testing.T) {
	for _, surface := range publishSurfaces {
		t.Run(surface.name, func(t *testing.T) {
			root, tpl, s, agents := filledByAnAgent(t)
			c, err := s.GetCommit(agents)
			if err != nil {
				t.Fatal(err)
			}
			if !collab.MachineWrote(c.Message) {
				t.Errorf("the agent's fill is committed as %q, which says nothing of a machine", c.Message)
			}
			refusal := surface.publish(t, root, tpl, s)
			if s.GetRef(site.RefLive) == agents {
				t.Fatalf("%s put an agent's fill live that no person approved", surface.name)
			}
			if !strings.Contains(refusal, "needs approval from a person") {
				t.Fatalf("%s refused an agent's fill, but not for want of a person's approval:\n%s",
					surface.name, refusal)
			}
		})
	}

	t.Run("a person's own fill", func(t *testing.T) {
		root, _ := siteStore(t)
		builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds", Name: "Leeds Plumbing"}, false)
		s, err := store.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := site.Publish(s, ""); err != nil {
			t.Fatal(err)
		}
		pages, err := draftPages(root)
		if err != nil {
			t.Fatal(err)
		}
		known, _ := builderBlanks(root)
		whats, _ := siteBlanks(pages, known)
		if len(whats) == 0 {
			t.Fatal("a built site has nothing to fill in")
		}
		if _, _, err := fillSite(root, map[string]string{whats[0]: "Monday to Friday"}, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
		prop, _, err := proposalFor(root, s, s.GetRef(site.RefDraft))
		if err != nil {
			t.Fatal(err)
		}
		pol, err := loadApprovalPolicy(root)
		if err != nil {
			t.Fatal(err)
		}
		if prop.AuthorKind != "human" {
			t.Fatalf("a person's own fill is proposed as %q", prop.AuthorKind)
		}
		if d := pol.Evaluate(*prop, kindOfPrincipal(root), time.Now()); !d.Allowed {
			t.Fatalf("a person's own fill waits for an approval: %+v", d)
		}
	})
}

// An agent brings a site in by its address, and it waits like any other
// proposal, with what was left behind.
func TestAnAgentBringsASiteInAsAProposal(t *testing.T) {
	root, _ := siteStore(t)
	siteImportGetSeam = func(_ context.Context, raw string) (*webimport.Fetched, error) {
		if u, _ := url.Parse(raw); u.Path == "/" {
			return &webimport.Fetched{FinalURL: raw, Status: 200, ContentType: "text/html",
				Body: []byte(`<html><head><title>Hart's</title></head><body><main><h1>Hart's</h1><p>Bread.</p>` +
					`<img src="/loaf.png" alt="A loaf"><form><input name="q"></form></main></body></html>`)}, nil
		}
		if u, _ := url.Parse(raw); u.Path == "/loaf.png" {
			return &webimport.Fetched{FinalURL: raw, Status: 200, ContentType: "image/png", Body: tinyPNG(t)}, nil
		}
		return nil, errors.New("404")
	}
	t.Cleanup(func() { siteImportGetSeam = nil })
	got := siteCrew(t, root)("quilzo_write", "site_import", map[string]any{"address": "https://hartsbakery.example/"})
	notes, _ := got["notes"].([]any)
	if got["proposal"] == nil || len(notes) == 0 || got["read"] != float64(1) {
		t.Fatalf("the agent's import: %v", got)
	}
	// Nothing it brought is kept before a person decides: no pictures in
	// the library, and the notes say how a person keeps them.
	if lib, err := openMedia(root); err != nil {
		t.Fatal(err)
	} else if files, _ := lib.List(); len(files) != 0 {
		t.Fatalf("an agent's import kept %d file(s) in the media library", len(files))
	}
	if !strings.Contains(strings.Join(func() []string {
		var out []string
		for _, n := range notes {
			out = append(out, n.(string))
		}
		return out
	}(), "\n"), "Bring your site") {
		t.Fatalf("the notes do not say how to keep the pictures: %v", notes)
	}
	list, _ := proposals(root)
	if len(list) != 1 || !strings.Contains(list[0].What, "hartsbakery.example") {
		t.Fatalf("waiting: %+v", list)
	}
}

// A package an agent wrote is a model's: installed, its pages say so.
func TestAPackageAnAgentWroteIsMarkedAsAModels(t *testing.T) {
	root, _ := siteStore(t)
	var pkg map[string]any
	if err := json.Unmarshal(feature.Example(), &pkg); err != nil {
		t.Fatal(err)
	}
	pages, _ := pkg["pages"].([]any)
	pkg["pages"] = append(pages, map[string]any{"name": "opening", "body": map[string]any{"title": "Opening hours"}})
	got := siteCrew(t, root)("quilzo_write", "propose_feature", map[string]any{"package": pkg})
	id, _ := got["proposal"].(string)
	if id == "" {
		t.Fatalf("the agent's package: %v", got)
	}
	if err := installFeatureFile(root, proposalPath(root, id), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	approveWaiting(t, root, "sam")
	if r := provenanceOf(t, root, "opening"); r.SourceType != provenance.TrainedAlgorithmicMedia {
		t.Fatalf("an agent's page is marked %+v", r)
	}

	// Something that would not install is refused, not kept.
	if bad := siteCrew(t, root)("quilzo_write", "propose_feature", map[string]any{"package": map[string]any{"name": "x"}}); bad["error"] == nil {
		t.Fatalf("an unusable package was proposed: %v", bad)
	}
}

// What agents can leave waiting is bounded, and a person sets one aside.
func TestProposalsAreBoundedAndSetAsideByAPerson(t *testing.T) {
	root, _ := siteStore(t)
	for i := 0; i < maxProposals; i++ {
		path := sitePackage(t, "site"+string(rune('a'+i)), "1.0", "#c2410c")
		body, _ := os.ReadFile(path)
		if _, _, err := proposeFeature(root, body, "a test", nil, asAdmin("dana")); err != nil {
			t.Fatalf("proposal %d: %v", i, err)
		}
	}
	body, _ := os.ReadFile(sitePackage(t, "onemore", "1.0", "#c2410c"))
	if _, _, err := proposeFeature(root, body, "a test", nil, asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), "already waiting") {
		t.Fatalf("past the bound: %v", err)
	}
	list, _ := proposals(root)
	if err := dismissProposal(root, list[0].ID, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	if after, _ := proposals(root); len(after) != maxProposals-1 {
		t.Fatalf("set aside, %d wait", len(after))
	}
	if _, _, err := proposalBody(root, "../../etc"); err == nil {
		t.Fatal("a path was read as a proposal")
	}
}

// approveWaiting approves every install waiting for a second person.
func approveWaiting(t *testing.T, root, by string) {
	t.Helper()
	pend, err := pendingFeatures(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pend {
		if err := approveInstallAtConsole(root, p.ID, asAdmin(by)); err != nil {
			t.Fatal(err)
		}
	}
}

// An agent told a site has more pages than were read is told what its own
// call can do about it: ask for more with pages, up to the 30 an import
// over the agent interface reads, and past that, that a person reads more.
//
// The note was the importer's one note for every door, and named the most
// any door reads, 400: an agent that had read the 30 it may was told to
// ask for up to 400, asked, was given the same 30 without a word, and the
// same note again. Before that the note named a flag, --pages.
func TestAnAgentIsToldHowManyPagesItsOwnImportReads(t *testing.T) {
	root, _ := siteStore(t)
	siteImportGetSeam = func(_ context.Context, raw string) (*webimport.Fetched, error) {
		u, _ := url.Parse(raw)
		if u.Path == "/robots.txt" || strings.HasSuffix(u.Path, ".xml") {
			return nil, errors.New("404")
		}
		var links strings.Builder
		for i := 1; i <= 45; i++ {
			links.WriteString(`<a href="/p` + strconv.Itoa(i) + `">Page ` + strconv.Itoa(i) + `</a> `)
		}
		return &webimport.Fetched{FinalURL: raw, Status: 200, ContentType: "text/html",
			Body: []byte(`<html><head><title>Hart's ` + u.Path + `</title></head><body><main><h1>Hart's ` + u.Path +
				`</h1><p>Bread, baked before dawn.</p>` + links.String() + `</main></body></html>`)}, nil
	}
	t.Cleanup(func() { siteImportGetSeam = nil })
	said := func(args map[string]any) string {
		t.Helper()
		got := siteCrew(t, root)("quilzo_write", "site_import", args)
		notes, _ := got["notes"].([]any)
		for _, n := range notes {
			if s, _ := n.(string); strings.Contains(s, "more pages") {
				return s
			}
		}
		t.Fatalf("no note about the pages left unread: %v", got)
		return ""
	}
	few := said(map[string]any{"address": "https://hartsbakery.example/", "pages": 3})
	if !strings.Contains(few, "pages") || !strings.Contains(few, "30") || strings.Contains(few, "400") || strings.Contains(few, "--") {
		t.Errorf("after reading 3: %s", few)
	}
	for _, args := range []map[string]any{
		{"address": "https://hartsbakery.example/"},
		{"address": "https://hartsbakery.example/", "pages": 400},
	} {
		most := said(args)
		if !strings.Contains(most, "30") || strings.Contains(most, "400") || strings.Contains(most, "--") ||
			!strings.Contains(most, "a person") {
			t.Errorf("after reading all it may, asked with %v: %s", args["pages"], most)
		}
	}
}

// An agent that asks for more days than an operation gives is given the
// most it gives, as a search asked for too many works is, and not the few
// it gives when asked for none in particular.
//
// site_analytics says "1 to 90" and booking_times "at most 31", and each
// read a number over that as no number: a year of traffic asked for was
// answered with thirty days of it, with nothing in the answer to say so,
// and two months of free times with a week's, so an agent told a visitor
// there was nothing free after it.
func TestAnAgentAskingForMoreDaysThanAreGivenIsGivenTheMost(t *testing.T) {
	root, _ := siteStore(t)
	call := siteCrew(t, root)
	now := time.Now().UTC()

	// A day of traffic sixty days ago: inside the ninety, outside the thirty.
	if err := os.MkdirAll(analyticsDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	date := now.AddDate(0, 0, -60).Format("2006-01-02")
	if err := os.WriteFile(analyticsDir(root)+"/"+date+".json", []byte(`{"date":"`+date+`","views":7,"visitors":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := call("quilzo_read", "site_analytics", nil); got["views"] != float64(0) {
		t.Fatalf("thirty days by default: %v", got)
	}
	for _, days := range []int{90, 365} {
		if got := call("quilzo_read", "site_analytics", map[string]any{"days": days}); got["views"] != float64(7) {
			t.Errorf("asked for %d days of traffic: %v", days, got)
		}
	}

	// Free times: the example takes bookings sixty days ahead.
	if err := saveBookingSetup(root, bookingExample(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	last := func(args map[string]any) string {
		t.Helper()
		got := call("quilzo_read", "booking_times", args)
		services, _ := got["services"].([]any)
		if len(services) == 0 {
			t.Fatalf("no services: %v", got)
		}
		free, _ := services[0].(map[string]any)["free"].([]any)
		if len(free) == 0 {
			t.Fatalf("no free days: %v", got)
		}
		d, _ := free[len(free)-1].(map[string]any)["date"].(string)
		return d
	}
	week, month := now.AddDate(0, 0, 9).Format("2006-01-02"), now.AddDate(0, 0, 33).Format("2006-01-02")
	if d := last(nil); d > week {
		t.Fatalf("a week by default, and the last free day is %s", d)
	}
	for _, days := range []int{31, 60} {
		if d := last(map[string]any{"days": days}); d <= week || d > month {
			t.Errorf("asked for %d days of free times, and the last free day is %s", days, d)
		}
	}
}

// An agent that proposes a signed package is told what can be done about
// it in words its call can follow: the signature is checked when a person
// installs the package with its publisher's keys.
//
// It was told to "give the publisher's keys with --keys head.pub.json",
// the command line's words: a flag a call to propose_feature does not
// have, for a file the agent cannot give.
func TestAnAgentProposingASignedPackageIsNotToldOfAFlag(t *testing.T) {
	root, _ := siteStore(t)
	var pkg map[string]any
	if err := json.Unmarshal(feature.Example(), &pkg); err != nil {
		t.Fatal(err)
	}
	pkg["signature"] = map[string]any{"key_id": "k1", "ed25519": "AAAA", "algorithms": []any{"ed25519"}}
	got := siteCrew(t, root)("quilzo_write", "propose_feature", map[string]any{"package": pkg})
	said, _ := got["error"].(string)
	if !strings.Contains(said, "signed") || !strings.Contains(said, "a person") {
		t.Fatalf("a signed package proposed: %v", got)
	}
	if strings.Contains(said, "--") || strings.Contains(said, ".json") {
		t.Errorf("an agent is told of a flag or a file: %s", said)
	}
	if list, _ := proposals(root); len(list) != 0 {
		t.Errorf("a package whose signature nobody checked is waiting: %+v", list)
	}
	// The command line still says which flag gives the keys.
	body, _ := json.Marshal(pkg)
	if _, _, err := readFeatureBytes(root, body, ""); err == nil || !strings.Contains(err.Error(), "--keys") {
		t.Errorf("the command line's own words: %v", err)
	}
}

// What another assistant leaves for a person to fill in holds the page back,
// as what this one leaves does; and where people would read it at once it is
// not written at all.
func TestABlankOverTheInterfaceIsNotPublished(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := storeFolder(t)
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := putCheckedRecords(root, "samples", []map[string]any{{"name": "first"}}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	do := siteCrew(t, root)
	if got := do("quilzo_write", "write_page", map[string]any{"page": "visit",
		"fields": map[string]any{"title": "Visit", "body": "We open at [[your opening time]]."}}); !strings.Contains(fmt.Sprint(got), "wrote visit") {
		t.Fatal(got)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var set gate.Set
	for _, g := range contentGates(root, s, "", "") {
		if g.Name == gate.Blanks {
			set = append(set, g)
		}
	}
	if refused, _, err := set.Run(); err != nil || refused == nil || !strings.Contains(refused.Findings[0].Detail, "your opening time") {
		t.Errorf("the page may be published: %+v, %v", refused, err)
	}
	for op, args := range map[string]map[string]any{
		"write_record":         {"collection": "samples", "fields": map[string]any{"name": "[[its name]]"}},
		"declare_assistant":    {"name": "help", "title": "Help", "greeting": "Call [[your number]]"},
		"propose_notification": {"title": "Open", "body": "At [[your opening time]]"},
	} {
		if got := do("quilzo_write", op, args); !strings.Contains(fmt.Sprint(got), "which is for a page") {
			t.Errorf("%s was taken: %v", op, got)
		}
	}
}
