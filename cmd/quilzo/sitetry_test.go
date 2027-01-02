// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// tryingSite is a built site, published, that also takes bookings and
// newsletter sign-ups, with mail set up so the newsletter is open.
func tryingSite(t *testing.T) (root, design string) {
	t.Helper()
	root, design = builtSite(t)
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"site.base_url": "https://leeds-plumbing.example", "site.members": "open"} {
		if err := cfg.Set(k, v, "", "dana"); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mailConfigPath(root), []byte(`{"host":"relay.example:587","from":"news@leeds-plumbing.example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveBookingSetup(root, bookingExample(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{claimsDeclared()}}); err != nil {
		t.Fatal(err)
	}
	menus, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	foot, ok := menus.Get("foot")
	if !ok {
		t.Fatal("the built site has no foot menu")
	}
	foot.Items = append(foot.Items, menu.Item{ID: "gas", Label: "Gas Safe", Kind: menu.External, Target: "https://gas-safe.example/"})
	if err := saveMenus(root, menus); err != nil {
		t.Fatal(err)
	}
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	pages["visit"] = map[string]any{"title": "Book a visit",
		"sections": []any{map[string]any{"booking": map[string]any{"service": "consultation"}}}}
	pages["news"] = map[string]any{"title": "News",
		"sections": []any{map[string]any{"newsletter": map[string]any{}}}}
	pages["search"] = map[string]any{"title": "Search"}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, pages, "bookings and news", "dana"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	return root, design
}

// kept is every file of a store and what is in it, but the log and the
// locks, which a try is allowed to touch.
func kept(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".lock") || filepath.Base(p) == "audit.jsonl" {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changed(before, after map[string]string) []string {
	var out []string
	for k, v := range after {
		if before[k] != v {
			out = append(out, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out = append(out, k+" (gone)")
		}
	}
	sort.Strings(out)
	return out
}

// stepsAre is a try's steps, as a test writes them: "fill NAME=VALUE" or
// "press NAME".
func stepsAre(lines ...string) []tryStep {
	var out []tryStep
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, "fill "); ok {
			name, value, _ := strings.Cut(rest, "=")
			out = append(out, tryStep{Fill: name, Value: value})
		} else {
			out = append(out, tryStep{Press: strings.TrimPrefix(l, "press ")})
		}
	}
	return out
}

// A site's forms are used as a visitor would use them, and what they take
// in goes to a copy thrown away after: the contact form sends, a time is
// booked, the newsletter mails to confirm, and the store is as it was,
// with one line in its log for each try.
func TestATryUsesTheFormsAndKeepsNothing(t *testing.T) {
	root, design := tryingSite(t)
	// The site's own keys are made the first time it is built, by a try
	// as by serving it; what a try must not change is everything after.
	if _, err := viewSite(root, design, "/", false); err != nil {
		t.Fatal(err)
	}
	before := kept(t, root)
	logged := func() []audit.Event {
		evs, err := audit.Read(auditPath(root))
		if err != nil {
			t.Fatal(err)
		}
		return evs
	}
	lines := len(logged())
	by := tryBy{Principal: "dana", Kind: audit.KindHuman}
	try := func(path string, steps ...string) *tryResult {
		t.Helper()
		res, err := trySiteSteps(root, design, path, false, stepsAre(steps...), by)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// The contact form.
	res := try("/contact", "fill Your name=Ada Test", "fill Your email address=ada@example.org",
		"fill Your message=The kitchen tap drips.", "press Send")
	if len(res.Steps) != 4 || res.Steps[3].Page == nil || !strings.HasPrefix(res.Steps[3].Page.Title, "Thank you — ") ||
		!strings.Contains(res.Steps[3].Page.Outline, "Your message has been received") {
		t.Fatalf("%+v", res.Steps)
	}
	if strings.Join(res.WouldHaveSent, "|") != "the webhooks for a submission to the contact form" ||
		strings.Join(res.Kept, "|") != "the contact form: taken" {
		t.Errorf("sent %q, kept %q", res.WouldHaveSent, res.Kept)
	}

	// A time, booked; and booked again by the next try, since the first
	// was taken by a copy that is gone.
	for range 2 {
		start := try("/visit").Start
		// Not the first: that one goes off the page two hours before it is,
		// which can be while this test runs.
		var times []string
		for _, e := range start.Elements {
			if e.Role == "radio" {
				times = append(times, e.Ref)
			}
		}
		if len(times) < 6 {
			t.Fatalf("only %d times are offered", len(times))
		}
		slot := times[5]
		res = try("/visit", "fill "+slot+"=on", "fill Your name=Ada Test", "fill Your email=ada@example.org", "press Book")
		last := res.Steps[len(res.Steps)-1]
		if last.Refused != "" || last.Page == nil || last.Page.Status != 200 || !strings.HasPrefix(last.Page.Path, "/visit?booking=") {
			t.Fatalf("%+v %+v", last, last.Page)
		}
		if len(res.WouldHaveSent) != 1 || !strings.Contains(res.WouldHaveSent[0], "consultation") ||
			len(res.Kept) != 1 || !strings.HasSuffix(res.Kept[0], ": taken") {
			t.Errorf("sent %q, kept %q", res.WouldHaveSent, res.Kept)
		}
	}
	book, err := openBookings(root)
	if err != nil {
		t.Fatal(err)
	}
	if all, err := book.List(time.Now().AddDate(0, 0, -1), time.Now().AddDate(1, 0, 0)); err != nil || len(all) != 0 {
		t.Errorf("the calendar has %d bookings (%v)", len(all), err)
	}

	// The newsletter mails to confirm, and the mail goes nowhere.
	res = try("/news", "fill Your email=ada@example.org", "press Subscribe")
	if len(res.WouldHaveSent) != 1 || !strings.HasPrefix(res.WouldHaveSent[0], "mail to ada@example.org: ") {
		t.Errorf("sent %q, kept %q", res.WouldHaveSent, res.Kept)
	}

	if c := changed(before, kept(t, root)); len(c) != 0 {
		t.Errorf("a try changed %v", c)
	}
	recs := logged()[lines:]
	if len(recs) != 6 {
		var said []string
		for _, r := range recs {
			said = append(said, r.Action+" "+r.Resource)
		}
		t.Fatalf("%d lines in the log for 6 tries: %q", len(recs), said)
	}
	for _, r := range recs {
		if r.Action != "site.try" || r.Principal == "" || r.Kind != audit.KindHuman {
			t.Errorf("%+v", r)
		}
	}
	if r := recs[0]; r.Resource != "/contact" || r.Detail["steps"] != "4" || r.Detail["draft"] != "false" {
		t.Errorf("%+v", r)
	}
}

// Every part of the public site is one a try reads, swaps for its copy or
// its list of what would have been sent, or leaves off. A part added to
// the site is none of these until it is named here: a writer a try would
// have used on the real store, or a sender it would have used for real.
func TestEveryPartOfTheSiteIsReadOrSwappedForATry(t *testing.T) {
	const (
		reads   = "reads"
		swapped = "swapped by tryable"
		off     = "off, by tryable"
		door    = "refused at the door, by notTried"
		unset   = "set only by serving"
		tried   = "set by trySiteAt on its copy: figures are of made-up numbers"
	)
	site := map[string]string{
		"Store": reads, "Shared": reads, "Layouts": reads, "Name": reads, "Description": reads,
		"LoadProvenance": reads, "CSP": reads, "CSPValue": reads, "Speculate": reads, "HSTS": reads,
		"Ref": reads, "Commit": reads, "Index": reads, "Search": reads, "Licence": reads, "Marking": reads,
		"Security": reads, "Crawl": reads, "Goods": reads, "Fonts": reads, "ArtColours": reads, "Background": reads, "BackgroundDark": reads, "ThemeColour": reads,
		"Stylesheet": reads, "BaseURL": reads, "Redirects": reads, "Locales": reads, "Listings": reads,
		"Feed": reads, "Catalogue": reads, "Events": reads, "Blog": reads, "Buy": reads, "BuyTag": reads, "Business": reads, "Zone": reads, "Links": reads, "Till": reads, "SellsTo": reads, "OpenAIProof": reads, "Reviews": reads,
		"UCP": reads, "AgentCard": reads, "StampKey": reads, "ToolsOff": reads, "ToolsTrial": reads,
		"IconStyle": reads, "Scheme": reads, "Share": reads, "Offline": reads, "OfflineForms": reads, "Media": reads,
		"Icon": reads, "IconMaskable": reads, "IconInitial": reads, "Screenshots": reads,
		"MediaStat": reads, "MediaOpen": reads, "Menus": reads, "Scripts": reads, "ScriptApproved": reads,
		"Android": reads, "Analytics": off, "Push": off,
		"Forms": swapped, "Bookings": swapped, "Newsletter": swapped, "Members": swapped, "Boards": swapped,
		"MemberData": swapped,
		"OnTrouble":  swapped,
		"Signals":    off, "OnSignal": off, "OnViolation": off, "Federation": off, "Review": off,
		"Assistants":  door,
		"Personalise": unset, "Experiments": unset, "Shield": unset, "IndexLive": unset,
		"RedirectsAt": unset, "IndexNowKey": unset, "LastChanged": unset,
		"Letterbox": "set by serving on the owner's own computer, and for the finished copy",
		"FilesOnly": "set for the finished copy that goes online, which has nothing to try",
	}
	// Within what is swapped, what each part is.
	parts := map[string]map[string]string{
		"Forms":      {"Set": reads, "Store": swapped, "Limit": swapped, "Audit": swapped, "Notify": swapped, "Now": swapped},
		"Bookings":   {"Setup": reads, "Deposit": reads, "Book": swapped, "Limit": swapped, "Audit": swapped, "Notify": swapped, "Now": swapped},
		"Newsletter": {"List": swapped, "Ready": reads, "Mail": swapped, "Later": swapped, "Limit": swapped, "Audit": swapped, "Notify": swapped, "Now": swapped},
		"Members":    {"Store": swapped, "Mode": reads, "Party": reads, "Limit": swapped, "Lockout": swapped, "Audit": swapped},
		"Boards":     {"Set": reads, "Store": swapped, "Limit": swapped, "Audit": swapped},
		"MemberData": {"Set": reads, "SentOn": reads, "Store": swapped, "Limit": swapped, "Audit": swapped, "Notify": swapped, "Tried": tried},
	}
	check := func(what string, typ reflect.Type, known map[string]string) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.IsExported() && known[f.Name] == "" {
				t.Errorf("%s.%s is new: say whether a try reads it, swaps it or leaves it off", what, f.Name)
			}
		}
	}
	check("public.Site", reflect.TypeOf(public.Site{}), site)
	for name, known := range parts {
		f, ok := reflect.TypeOf(public.Site{}).FieldByName(name)
		if !ok {
			t.Fatalf("public.Site has no %s", name)
		}
		check("public."+name, f.Type.Elem(), known)
	}

	// And what is said to be swapped is: on a site that takes forms,
	// bookings, sign-ups and posts, each is a new one after tryable, and
	// what is off is nil.
	root, designDir := tryingSite(t)
	design, err := loadDesign(designDir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := siteFor(root, design, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	pointer := func(v reflect.Value) uintptr {
		if v.IsNil() {
			return 0
		}
		return v.Pointer()
	}
	was := map[string]uintptr{}
	on := 0
	for name, known := range parts {
		v := reflect.ValueOf(st).Elem().FieldByName(name)
		if v.IsNil() {
			continue
		}
		on++
		for part, what := range known {
			if what == swapped {
				was[name+"."+part] = pointer(v.Elem().FieldByName(part))
			}
		}
	}
	if on < 4 {
		t.Fatalf("only %d of the writers are on, which checks too little", on)
	}
	if err := tryable(root, st, t.TempDir(), &tryLog{}, time.Now); err != nil {
		t.Fatal(err)
	}
	for key, before := range was {
		name, part, _ := strings.Cut(key, ".")
		after := pointer(reflect.ValueOf(st).Elem().FieldByName(name).Elem().FieldByName(part))
		if after == 0 || after == before {
			t.Errorf("%s is not swapped for the try's own", key)
		}
	}
	for name, what := range site {
		if v := reflect.ValueOf(st).Elem().FieldByName(name); what == off && !v.IsNil() {
			t.Errorf("%s is left on for a try", name)
		}
	}
}

// What a try cannot do is said, and the try stops there: a field that is
// not on the page, a name two things have, a required field left empty,
// a link off the site, the assistant, and what only a script does.
func TestATryStopsAtWhatItCannotDo(t *testing.T) {
	root, design := tryingSite(t)
	start, err := trySiteSteps(root, design, "/contact", false, nil, tryBy{Principal: "dana", Kind: audit.KindHuman})
	if err != nil {
		t.Fatal(err)
	}
	askButton := ""
	for _, e := range start.Start.Elements {
		if e.Role == "button" && e.Name == "Ask" {
			askButton = e.Ref
		}
	}
	try := func(path string, steps ...string) triedStep {
		t.Helper()
		res, err := trySiteSteps(root, design, path, false, stepsAre(steps...), tryBy{Principal: "dana", Kind: audit.KindHuman})
		if err != nil {
			t.Fatal(err)
		}
		last := res.Steps[len(res.Steps)-1]
		if len(res.Steps) != len(steps) && last.Refused == "" {
			t.Fatalf("%d steps of %d were taken: %+v", len(res.Steps), len(steps), res.Steps)
		}
		return last
	}
	for _, c := range []struct {
		path  string
		steps []string
		says  string
	}{
		{"/contact", []string{"press Send"}, `a browser would not send it: "Your name" is required and empty`},
		{"/contact", []string{"fill Your shoe size=9", "press Send"}, `no field on the page is called "Your shoe size"`},
		{"/contact", []string{"press Pay now"}, `no button or link on the page is called "Pay now"`},
		{"/contact", []string{"fill Contact=x"}, `no field on the page is called "Contact"`},
		{"/contact", []string{"press Ask"}, `2 things are called "Ask" (`},
		{"/contact", []string{"fill Your question=Do you fix boilers?", "press " + askButton}, "it asks the site's assistant"},
		{"/contact", []string{"press e999"}, "no button or link on the page is called \"e999\""},
		{"/contact", []string{"press Gas Safe"}, "it leads off the site, to gas-safe.example, which a try does not follow"},
		{"/visit", []string{"fill Your name=Ada", "fill Your email=ada@example.org", "press Book"}, "one of"},
	} {
		got := try(c.path, c.steps...)
		if !strings.Contains(got.Refused, c.says) {
			t.Errorf("%s %q: %q, want %q", c.path, c.steps, got.Refused, c.says)
		}
	}
	// Two links to one place are one place: the menu's and the footer's.
	res0, err := trySiteSteps(root, design, "/", false, stepsAre("press Contact"), tryBy{Principal: "dana", Kind: audit.KindHuman})
	if err != nil || res0.Steps[0].Refused != "" || res0.Steps[0].Page.Path != "/contact" || !strings.HasPrefix(res0.Steps[0].Did, "press Contact (e") {
		t.Errorf("%+v %v", res0.Steps, err)
	}

	// Steps after the one refused are not taken.
	res, err := trySiteSteps(root, design, "/contact", false, stepsAre("press Pay now", "fill Your name=Ada"), tryBy{Principal: "dana", Kind: audit.KindHuman})
	if err != nil || len(res.Steps) != 1 {
		t.Errorf("%+v %v", res.Steps, err)
	}
	for _, c := range []struct{ method, path, says string }{
		{"POST", "/ask/help", "assistant"}, {"GET", "/ask", "assistant"}, {"POST", "/mcp", "assistant"},
		{"GET", "/ask/help?q=boilers", "assistant"}, {"GET", "/ask/help/rate", "assistant"},
		{"POST", "/ask/help/act", "assistant"}, {"GET", "/ask/help/handoff", "assistant"}, {"GET", "/ask/", "assistant"},
		{"GET", "/live/board/x", "stream"}, {"POST", "/@/inbox", "nothing the try copied takes POST /@/inbox"},
		{"POST", "/reports", "nothing the try copied"},
		{"GET", "/ask/help", ""}, {"GET", "/contact", ""}, {"POST", "/form/contact", ""},
		{"POST", "/book/consultation", ""}, {"POST", "/newsletter/subscribe", ""}, {"POST", "/share", ""},
		{"POST", "/app/tasks", ""}, {"POST", "/my/claims", ""},
	} {
		u, _ := url.Parse(c.path)
		if got := notTried(c.method, u); (c.says == "") != (got == "") || !strings.Contains(got, c.says) {
			t.Errorf("%s %s: %q, want %q", c.method, c.path, got, c.says)
		}
	}

	// Steps are each one thing, and no more than a try takes.
	tooMany := make([]tryStep, tryMaxSteps+1)
	for i := range tooMany {
		tooMany[i] = tryStep{Press: "Contact"}
	}
	for _, steps := range [][]tryStep{{{}}, {{Fill: "a", Press: "b"}}, tooMany} {
		if _, err := trySiteSteps(root, design, "/", false, steps, tryBy{}); err == nil {
			t.Errorf("%d steps like %+v were tried", len(steps), steps[0])
		}
	}
	if _, err := trySiteSteps(root, design, "//elsewhere.example/", false, nil, tryBy{}); err == nil {
		t.Error("another site was tried")
	}
}

// An agent tries the site over MCP as a reader may, with the steps as a
// list; a step that is not one is refused before anything is tried, and
// the draft is tried only by whoever may read all of it.
func TestAnAgentTriesTheSiteOverMCP(t *testing.T) {
	root, design := tryingSite(t)
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		return p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	}); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	rae := human("rae")
	rae.Role = auth.RoleReader
	srv := buildMCP(root, s, rae, design)
	if _, err := viewSite(root, design, "/", false); err != nil {
		t.Fatal(err)
	}
	call := func(args map[string]any) (string, *mcp.Error) {
		params, _ := json.Marshal(map[string]any{"name": "quilzo_read",
			"arguments": map[string]any{"operation": "site_try", "arguments": args}})
		resp := srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		b, _ := json.Marshal(resp.Result)
		return string(b), resp.Error
	}
	before := kept(t, root)
	got, rpcErr := call(map[string]any{"path": "/contact", "steps": []any{
		map[string]any{"fill": "Your name", "value": "Ada Test"},
		map[string]any{"fill": "Your email address", "value": "ada@example.org"},
		map[string]any{"fill": "Your message", "value": "The kitchen tap drips."},
		map[string]any{"press": "Send"},
	}})
	if rpcErr != nil || !strings.Contains(got, `Your message has been received`) ||
		!strings.Contains(got, `the webhooks for a submission to the contact form`) {
		t.Fatalf("%s %v", got, rpcErr)
	}
	if c := changed(before, kept(t, root)); len(c) != 0 {
		t.Errorf("a try changed %v", c)
	}
	evs, _ := audit.Read(auditPath(root))
	if last := evs[len(evs)-1]; last.Action != "site.try" || last.Kind != audit.KindAI || last.Detail["steps"] != "4" {
		t.Errorf("%+v", last)
	}

	for _, bad := range []any{
		[]any{map[string]any{"fill": "Your name", "press": "Send"}},
		[]any{map[string]any{"press": "Send", "value": "x"}},
		[]any{map[string]any{"click": "Send"}},
		[]any{"Send"},
		[]any{map[string]any{"fill": 3}},
	} {
		if got, rpcErr := call(map[string]any{"path": "/contact", "steps": bad}); rpcErr == nil && !strings.Contains(got, "isError\":true") {
			t.Errorf("%v was taken: %s", bad, got)
		}
	}
	if got, rpcErr := call(map[string]any{"path": "/contact", "steps": "press Send"}); rpcErr == nil || !strings.Contains(rpcErr.Message, "steps") {
		t.Errorf("steps as text was taken: %s %v", got, rpcErr)
	}
	if got, rpcErr := call(map[string]any{"path": "//elsewhere.example/"}); rpcErr == nil && !strings.Contains(got, "isError\":true") {
		t.Errorf("another site was tried: %s", got)
	}
}

// The command takes its steps in the order given, says each and what came
// of it, and what would have been sent; with --json, all of it.
func TestTheCommandTriesTheStepsInTheOrderGiven(t *testing.T) {
	root, design := tryingSite(t)
	var b bytes.Buffer
	old := w
	t.Cleanup(func() { w = old })
	w = out.New(false)
	w.Out = &b
	if err := siteTryCmd(root, []string{"/contact", "--templates", design, "--fill", "Your name=Ada Test",
		"--fill", "Your email address=ada@example.org", "--fill", "Your message=a=b, and it drips", "--press", "Send"}); err != nil {
		t.Fatal(err)
	}
	said := b.String()
	order := []string{"tried on the published site, in a copy thrown away after", "/contact  200",
		`1. fill Your name with "Ada Test" (e`, `3. fill Your message with "a=b, and it drips" (e`,
		"4. press Send (e", "/form/contact  200 · Thank you", "Your message has been received",
		"would have sent", "the webhooks for a submission to the contact form", "the copy took", "the contact form: taken"}
	at := 0
	for _, want := range order {
		i := strings.Index(said[at:], want)
		if i < 0 {
			t.Fatalf("%q is not after %d in:\n%s", want, at, said)
		}
		at += i + len(want)
	}

	// A press before a fill is that order, and the try stops at it.
	b.Reset()
	if err := siteTryCmd(root, []string{"/contact", "--templates", design, "--press", "Send", "--fill", "Your name=Ada"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `1. press Send`) || !strings.Contains(b.String(), `not done: a browser would not send it`) ||
		strings.Contains(b.String(), "2. fill") {
		t.Errorf("%s", b.String())
	}

	for _, args := range [][]string{{"/a", "/b"}, {"--fill", "no value"}, {"--fill", "=x"}, {"//elsewhere.example/"}} {
		if err := siteTryCmd(root, append(args, "--templates", design)); err == nil {
			t.Errorf("%q was taken", args)
		}
	}

	b.Reset()
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: &bytes.Buffer{}}
	if err := siteTryCmd(root, []string{"/news", "--templates", design, "--fill", "Your email=ada@example.org", "--press", "Subscribe"}); err != nil {
		t.Fatal(err)
	}
	var j tryResult
	if err := json.Unmarshal(b.Bytes(), &j); err != nil || j.Start == nil || len(j.Steps) != 2 || j.Steps[1].Page == nil ||
		len(j.WouldHaveSent) != 1 || j.Kept == nil {
		t.Fatalf("%s %v", b.String(), err)
	}
}

// A member signs in and up with a passkey, which only the browser's
// script makes: a try says so, and names the script. What works without
// one, a recovery code, goes to the try's own members, so a code is
// refused there whatever the site holds.
func TestAPasskeyIsNotTriedAndTheTrySaysSo(t *testing.T) {
	root, design := tryingSite(t)
	by := tryBy{Principal: "dana", Kind: audit.KindHuman}
	res, err := trySiteSteps(root, design, "/account", false, stepsAre("press Sign in with a passkey"), by)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Steps[0].Refused, "only a script does that, and scripts are not run") || len(res.Start.Scripts) == 0 {
		t.Errorf("%+v, scripts %+v", res.Steps, res.Start.Scripts)
	}
	res, err = trySiteSteps(root, design, "/account", false, stepsAre("fill A recovery code=abcd-efgh", "press Sign in with it"), by)
	if err != nil {
		t.Fatal(err)
	}
	if last := res.Steps[1]; last.Refused != "" || last.Page == nil || last.Page.Status != 401 ||
		strings.Join(res.Kept, "|") != "member.recover: refused" {
		t.Errorf("%+v, kept %q", last, res.Kept)
	}
}

// The draft is tried as it would publish, and the published site as it
// is; the search a visitor uses is the pages of the one tried.
func TestTheDraftIsTriedAsItWouldPublish(t *testing.T) {
	root, design := tryingSite(t)
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	pages["visit"] = map[string]any{"title": "Book a boiler service",
		"sections": []any{map[string]any{"booking": map[string]any{"service": "visit"}}}}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, pages, "a new title", "dana"); err != nil {
		t.Fatal(err)
	}
	by := tryBy{Principal: "dana", Kind: audit.KindHuman}
	for _, c := range []struct {
		draft      bool
		title, svc string
	}{{false, "Book a visit", "Consultation"}, {true, "Book a boiler service", "Home visit"}} {
		res, err := trySiteSteps(root, design, "/visit", c.draft, nil, by)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(res.Start.Title, c.title) || !strings.Contains(res.Start.Outline, c.svc) || res.Draft != c.draft {
			t.Errorf("draft %v: %q\n%s", c.draft, res.Start.Title, res.Start.Outline)
		}
		res, err = trySiteSteps(root, design, "/search?q=boiler+service", c.draft, nil, by)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(res.Start.Outline, "Book a boiler service"); got != c.draft || res.Start.Status != 200 {
			t.Errorf("draft %v: the search found the draft's page: %v (%d)\n%s", c.draft, got, res.Start.Status, res.Start.Outline)
		}
	}
}

// The calendar a try books in is a copy of the site's: a time somebody
// has booked is not offered in a try either.
func TestATimeTakenOnTheSiteIsTakenInATry(t *testing.T) {
	root, design := tryingSite(t)
	setup, err := loadBookingSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := setup.Services[0]
	days, err := booking.Free(setup, svc, nil, time.Now())
	if err != nil || len(days) == 0 || len(days[0].Slots) == 0 {
		t.Fatalf("no free times: %v", err)
	}
	day, slot := days[0], days[0].Slots[0]
	offered := func() bool {
		t.Helper()
		res, err := trySiteSteps(root, design, "/visit", false, nil, tryBy{Principal: "dana", Kind: audit.KindHuman})
		if err != nil {
			t.Fatal(err)
		}
		// A day whose only time is taken is not on the page at all: late
		// in the day, the first free time is the last one of its day.
		_, rest, ok := strings.Cut(res.Start.Outline, day.Label)
		if !ok {
			return false
		}
		if len(days) > 1 {
			rest, _, _ = strings.Cut(rest, days[1].Label)
		}
		zone, _ := time.LoadLocation(setup.Zone)
		return strings.Contains(rest, `radio "`+day.Label+", "+slot.Start.In(zone).Format("15:04")+`"`)
	}
	if !offered() {
		t.Fatalf("the first free time, %s %s, is not offered to begin with", day.Label, slot.Label)
	}
	book, err := openBookings(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := book.Reserve(setup, svc, slot.Start, time.Now(), booking.Details{Name: "Bea", Email: "bea@example.org"}); err != nil {
		t.Fatal(err)
	}
	if offered() {
		t.Error("a time booked on the site is offered in a try")
	}
}

// The door holds the site to what a try may do for a request no step
// asked for, where a redirect leads; and a calendar too large to copy is
// not copied.
func TestTheDoorAndTheCopyAreBounded(t *testing.T) {
	reached := 0
	h := tryDoor(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++ }))
	for _, c := range []struct {
		method, path string
		through      bool
	}{{"GET", "/contact", true}, {"POST", "/form/contact", true}, {"GET", "/ask/help?q=x", false},
		{"POST", "/reports", false}, {"GET", "/live/board/x", false}} {
		rec := httptest.NewRecorder()
		before := reached
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if (reached > before) != c.through || (!c.through && rec.Code != http.StatusForbidden) {
			t.Errorf("%s %s: through %v, %d", c.method, c.path, reached > before, rec.Code)
		}
	}

	root, design := tryingSite(t)
	// Both are counted: the boards hold something too.
	if err := os.MkdirAll(postsDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(postsDir(root), "notes"), []byte("kept beside the boards"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := tryMaxCopy
	t.Cleanup(func() { tryMaxCopy = old })
	tryMaxCopy = treeSize(bookingsDir(root)) + treeSize(postsDir(root))
	if _, err := trySiteSteps(root, design, "/", false, nil, tryBy{Principal: "dana", Kind: audit.KindHuman}); err != nil {
		t.Fatalf("a store at the bound was refused: %v", err)
	}
	tryMaxCopy--
	if _, err := trySiteSteps(root, design, "/", false, nil, tryBy{Principal: "dana", Kind: audit.KindHuman}); err == nil ||
		!strings.Contains(err.Error(), "more than a try copies") {
		t.Errorf("a store over the bound was copied: %v", err)
	}
}

// A name is what a step names a thing by: the thing with it, a field for a
// fill and a button or link for a press; where two have it, the one place
// both lead, or else a reference is asked for.
func TestAStepFindsWhatItNames(t *testing.T) {
	at, _ := url.Parse("http://site.test/")
	d := browser.ParseDocument(`<nav><a href="/contact">Contact</a></nav>
<form action="/contact"><button>Contact</button></form>
<footer><a href="/contact#top">Contact</a><a href="/about">About</a><a href="/about-us">About</a></footer>
<form method="post" action="/send"><label>Send <input name="send"></label><button>Send</button></form>
<a href="/send">Send</a>`, at)
	for _, c := range []struct {
		name  string
		fill  bool
		ref   string
		error string
	}{
		{"Contact", false, "e1", ""},
		{"contact", false, "e1", ""},
		{"About", false, "", `2 things are called "About" (e4, e5)`},
		{"Send", false, "", `2 things are called "Send" (e7, e8)`},
		{"Send", true, "e6", ""},
		{"e5", false, "e5", ""},
		{"Nowhere", false, "", `no button or link on the page is called "Nowhere"`},
		{"About", true, "", `no field on the page is called "About"`},
	} {
		ref, err := targetOf(d, c.name, c.fill)
		if ref != c.ref || (err == nil) != (c.error == "") || (err != nil && !strings.Contains(err.Error(), c.error)) {
			t.Errorf("%q (fill %v): %q %v, want %q %q\n%s", c.name, c.fill, ref, err, c.ref, c.error, d.Outline.Text)
		}
	}
}
