// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"maps"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/brand"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/store"
)

func siteRule(t *testing.T, root string, r house.Rule) house.Rule {
	t.Helper()
	kept, err := houseStore(root).Add(r, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

func aDay(on string, times int) callrule.Rule {
	c, _ := house.Most{On: on, Times: times, Every: "day"}.Rule()
	return c
}

func noRules(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(houseStore(root).Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Whatever changes something here is a kind of work a rule can name, over
// every door: one that is not is one nobody can keep an agent from.
func TestEveryChangeIsAKindOfWork(t *testing.T) {
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	named := func(op string) bool {
		return slices.ContainsFunc(house.Kinds, func(k house.Kind) bool {
			return house.Rules{{Words: "x", Never: []string{k.Key}}}.Forbids(op, false, false) != ""
		})
	}
	changes := slices.Concat(agent.WebCapabilities, agent.BrowserCapabilities, agent.ShellCapabilities, agent.CellCapabilities[:])
	for _, o := range buildMCP(root, s, asAdmin("dana"), t.TempDir()).Operations() {
		if o.Writes {
			changes = append(changes, o.Name)
		}
	}
	for op, writes := range agentexec.Bridged {
		if writes {
			changes = append(changes, op)
		}
	}
	for op := range knownCapabilities(root) {
		if agent.IsWrite(op) {
			changes = append(changes, op)
		}
	}
	if len(changes) < 40 {
		t.Fatalf("%d operations: it is looking in the wrong place", len(changes))
	}
	for _, op := range changes {
		if !named(op) {
			t.Errorf("%s changes something, or goes out, and is in no kind of work (internal/house)", op)
		}
	}
}

// Another system's assistant is held to the rules on every operation, and
// what waits for a person is not done for it, because nobody is there to
// ask.
func TestAnAssistantFromOutsideIsHeldToTheRules(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	page := map[string]any{"title": "A page"}
	siteRule(t, root, house.Rule{Words: "Never touch the prices", Leave: []string{"prices"}})
	siteRule(t, root, house.Rule{Words: "Never propose a package", Never: []string{"features"}})
	siteRule(t, root, house.Rule{Words: "Ask me about records", Ask: []string{"records"}})

	if _, no := callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "about", "fields": page}); no != nil {
		t.Fatalf("a page no rule is about: %+v", no)
	}
	for says, call := range map[string]struct {
		op string
		in map[string]any
	}{
		"Never touch the prices":                              {"write_page", map[string]any{"page": "prices", "fields": page}},
		"Never propose a package":                             {"site_build", map[string]any{"description": "a bakery"}},
		"Ask me about records. Nobody can be asked from here": {"write_record", map[string]any{"collection": "orders", "id": strings.Repeat("1", 32), "fields": map[string]any{"item": "tea"}}},
	} {
		if said, no := callTool(t, srv, "quilzo_write", call.op, call.in); no == nil || !strings.Contains(no.Message, says) {
			t.Errorf("%s: %q %+v", call.op, said, no)
		}
	}
	if slices.Contains(draftNames(t, root), "prices") {
		t.Error("the page was written")
	}
	// It is told them.
	said, no := callTool(t, srv, "quilzo_read", "list_rules", nil)
	if no != nil || !strings.Contains(said, "Never touch the prices") || !strings.Contains(said, `"enforced":true`) || strings.Contains(said, "dana") {
		t.Errorf("%s %+v", said, no)
	}

	noRules(t, root)
	if _, no := callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "about", "fields": page}); no == nil || !strings.Contains(no.Message, "nothing goes ahead") {
		t.Errorf("a page was written with rules nobody can read: %+v", no)
	}
}

// A page a rule leaves alone is one no model writes, whichever way it comes.
func TestAPageLeftAloneIsWrittenByNoModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	siteRule(t, root, house.Rule{Words: "Never touch the legal pages", Leave: []string{"legal*", "index"}})
	robot := &Caller{Name: "dana", Kind: audit.KindAI, Actor: "helper", Model: "helper", Verified: true, Role: auth.RoleAdmin, Scope: "/"}
	body := map[string]any{"title": "T", "sections": []any{map[string]any{"hero": map[string]any{"title": "T"}}}}
	held := map[string]string{}
	say := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	held["a run"] = say(pageGate(root)("legal/terms", body))
	held["an agent's token"] = writeLimits(root, robot, "legal", body)
	held["a proposal accepted"] = refusedToModel(root, "legal-notice", nil, body)
	if err := cmdLang(root, []string{"init", "en"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdLang(root, []string{"add", "fr"}); err != nil {
		t.Fatal(err)
	}
	_, err = translatePage(context.Background(), root, s, robot, "index", "fr", false)
	held["a translation of it"] = say(err)
	held["the page in another language"] = refusedToModel(root, "fr/legal", nil, body)
	_, _, err = proposeFeature(root, []byte(`{"format":1,"name":"legal","version":"1.0.0","title":"Legal","purpose":"The legal pages.",
		"pages":[{"name":"legal","body":{"title":"Legal","sections":[{"prose":{"body":"Words."}}]}}]}`), "a package", nil, robot)
	held["a package"] = say(err)
	for door, why := range held {
		if !strings.Contains(why, "Never touch the legal pages") {
			t.Errorf("%s: %q", door, why)
		}
	}
	if err := pageGate(root)("about", body); err != nil {
		t.Errorf("a page no rule is about: %v", err)
	}
	if why := writeLimits(root, human("dana"), "legal", body); why != "" {
		t.Errorf("a person writing it: %s", why)
	}
}

// Words nothing here says stop a publication and hold what an agent sends,
// with the rule that says so.
func TestWordsNeverSaidAreNotPublished(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	before, err := loadBrand(root)
	if err != nil {
		t.Fatal(err)
	}
	siteRule(t, root, house.Rule{Words: "Never call us cheap", Say: []string{"cheapest", "à bas prix"}})
	r, err := loadBrand(root)
	if err != nil || len(r.Terms) != len(before.Terms)+2 {
		t.Fatalf("%d terms, %d before: %v", len(r.Terms), len(before.Terms), err)
	}
	for _, text := range []string{"The CHEAPEST tea.", "Du thé à bas prix"} {
		if f := r.Check("index", map[string]any{"title": text}); len(f) != 1 || !strings.Contains(f[0].Why, "Never call us cheap") {
			t.Errorf("%s: %+v", text, f)
		}
		if why := outwardClaims(root, "mail_send", map[string]any{"body": text}); !strings.Contains(why, "Never call us cheap") {
			t.Errorf("sent out: %q", why)
		}
	}
	if len(before.Terms) > 0 {
		// Named by both, the rule's word is not made good by a field.
		siteRule(t, root, house.Rule{Words: "Not that one either", Say: []string{strings.ToUpper(before.Terms[0].Match)}})
		if r, err = loadBrand(root); err != nil || len(r.Terms) != len(before.Terms)+2 || slices.ContainsFunc(r.Terms, func(t2 brand.Term) bool {
			return strings.EqualFold(t2.Match, before.Terms[0].Match) && t2.Needs != ""
		}) {
			t.Errorf("%v %+v", err, r)
		}
	}
	noRules(t, root)
	if _, err := loadBrand(root); err == nil {
		t.Error("a publication is checked without the rules that cannot be read")
	}
}

// A run is held to the rules: one the declaration allows is refused with the
// rule, work handed on as well, and rules that cannot be read stop it.
func TestARunIsHeldToTheRules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := demoStore(t)
	declaredAutonomy(t, root)
	pricedGateway(t, root, &pricedModels{choose: writesPages()}, false)
	declareBoss(t, root, boss("writer"), handedWriter())
	run := func() (agent.Record, error) {
		id, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana"))
		if id == "" {
			return agent.Record{}, err
		}
		rec, _ := loadAgentRun(root, id)
		return rec, err
	}
	two := siteRule(t, root, house.Rule{Words: "Two pages a day", Calls: []callrule.Rule{aDay("write_page", 2)}})
	if _, err := run(); err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n != 2 {
		t.Fatalf("a rule of two pages a day let %d be written", n)
	}
	// Counted over every agent and every run.
	set, _ := loadAgents(root)
	m, trail, err := boundManifest(root, set, "writer", false, false, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if st, err := callCounts(root).Standing("every agent here", m.Rules, time.Now()); err != nil || len(st) != 1 {
		t.Errorf("%+v %v", st, err)
	}
	if len(trail) > 0 && trail[0].By == "rules" {
		t.Errorf("a limit took something away: %+v", trail)
	}

	siteRule(t, root, house.Rule{Words: "Never touch the pages", Never: []string{"pages"}})
	m, trail, err = boundManifest(root, set, "writer", false, false, asAdmin("dana"))
	if err != nil || m.Holds("write_page") || !strings.Contains(m.Withheld["write_page"], "Never touch the pages") || len(trail) == 0 || trail[0].By != "rules" || !slices.Equal(trail[0].Lost, []string{"write_page"}) {
		t.Errorf("%+v %+v %v", m.Capabilities, trail, err)
	}
	if d, err := manifestLoader(root)("writer"); err != nil || d.Holds("write_page") || !strings.Contains(d.Instructions, "Never touch the pages") {
		t.Errorf("handed on: %+v %v", d.Capabilities, err)
	}
	if held, err := asHeld(root, set.Agents); err != nil || held["writer"].Holds("write_page") {
		t.Errorf("what it can do is said without the rules: %v", err)
	}
	if _, err := houseStore(root).Remove(two.ID); err != nil {
		t.Fatal(err)
	}
	siteRule(t, root, house.Rule{Words: "Nor look at them", Never: []string{"list_pages"}})
	if _, err := manifestLoader(root)("writer"); err == nil || !strings.Contains(err.Error(), "leave writer nothing it may do") {
		t.Errorf("%v", err)
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "leave boss nothing it may do") {
		t.Errorf("%v", err)
	}
	noRules(t, root)
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "nothing goes ahead") {
		t.Errorf("a run went ahead with rules nobody can read: %v", err)
	}
	if n := pagesWritten(t, root); n != 2 {
		t.Errorf("%d pages", n)
	}
}

// What a conversation may ask for is what the rules leave, and what waits
// for a person because of one says which.
func TestAConversationIsHeldToTheRules(t *testing.T) {
	root := orderStore(t)
	offered := func(op string) (buildchat.Ability, bool) {
		for _, a := range talkOffers(root, talkCaller(root, staff("dana", auth.RoleAdmin), false)) {
			if a.Do == op {
				return a, true
			}
		}
		return buildchat.Ability{}, false
	}
	if a, ok := offered("list_records"); !ok || a.Asks {
		t.Fatalf("%+v %v", a, ok)
	}
	siteRule(t, root, house.Rule{Words: "Never change a record", Never: []string{"records"}})
	siteRule(t, root, house.Rule{Words: "Ask me before you look at orders", Ask: []string{"list_records"}})
	if _, ok := offered("write_record"); ok {
		t.Error("what a rule forbids is offered")
	}
	if a, ok := offered("list_records"); !ok || !a.Asks {
		t.Errorf("%+v %v", a, ok)
	}
	turn := &talkTurn{root: root, who: staff("dana", auth.RoleAdmin),
		uses:  []buildchat.Use{use("write_record", map[string]any{"collection": "orders", "id": strings.Repeat("2", 32), "fields": map[string]any{"item": "tea"}}), use("list_records", map[string]any{"collection": "orders"})},
		asked: nil}
	var why string
	turn.asked = func(w buildchat.Waits, _ agent.Action) {
		why = w.Why
		if err := answerTalk(root, w.Run, w.Step, w.Shows, true, staff("dana", auth.RoleAdmin)); err != nil {
			t.Error(err)
		}
	}
	did := turn.run(t)
	if !strings.Contains(why, "Ask me before you look at orders") {
		t.Errorf("asked because: %q", why)
	}
	if len(did.Did) != 2 || did.Did[0].Not != "a rule of this site says: Never change a record" || did.Did[1].Not != "" {
		t.Errorf("%+v", did.Did)
	}
	noRules(t, root)
	if _, ok := offered("list_records"); ok {
		t.Error("something is offered with rules nobody can read")
	}
}

// A service's tool, called through the gateway by another system's agent,
// is held to the rules: refused, waiting for a person, or counted.
func TestTheGatewayIsHeldToTheRules(t *testing.T) {
	root, _ := gatewayRig(t, &agent.GatewayPolicy{Role: "author"})
	rae := appToken("rae", auth.RoleAuthor)
	siteRule(t, root, house.Rule{Words: "Two issues a day", Calls: []callrule.Rule{aDay("create_issue", 2)}})
	for i := range 2 {
		if out, err := gatewayCallAs(t, root, rae); err != nil || !strings.Contains(out, "filed") {
			t.Fatalf("%d: %q %v", i, out, err)
		}
	}
	if _, err := gatewayCallAs(t, root, appToken("sam", auth.RoleAuthor)); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Errorf("a third issue, by somebody else: %v", err)
	}
	rs, _ := houseStore(root).Load()
	if _, err := houseStore(root).Remove(rs[0].ID); err != nil {
		t.Fatal(err)
	}

	ask := siteRule(t, root, house.Rule{Words: "Ask me before a service is changed", Ask: []string{"service-changes"}})
	if _, err := gatewayCallAs(t, root, rae); err == nil || !strings.Contains(err.Error(), "held as gq_") {
		t.Fatalf("%v", err)
	}
	held := mustHeld(t, root)
	if len(held) != 1 || !strings.Contains(held[0].Why, "Ask me before a service is changed") {
		t.Fatalf("%+v", held)
	}
	if err := approveHeldAtConsole(root, held[0].ID, asAdmin("dana"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := gatewayCallAs(t, root, rae); err != nil || !strings.Contains(out, "filed") {
		t.Fatalf("after somebody agreed: %q %v", out, err)
	}
	if _, err := houseStore(root).Remove(ask.ID); err != nil {
		t.Fatal(err)
	}

	siteRule(t, root, house.Rule{Words: "Never use a service", Never: []string{"services"}})
	if _, err := gatewayCallAs(t, root, rae); err == nil || !strings.Contains(err.Error(), "Never use a service") {
		t.Errorf("%v", err)
	}
	noRules(t, root)
	srv, err := gatewayServer(httptest.NewRequest("POST", "/mcp/gateway/tracker", nil), root, "tracker", rae)
	if err == nil {
		_, err = srv.Direct.Call("create_issue", map[string]any{"title": "x"})
	}
	if err == nil || !strings.Contains(err.Error(), "nothing goes ahead") {
		t.Errorf("a call went with rules nobody can read: %v", err)
	}
}

func TestARuleIsMadeByAPerson(t *testing.T) {
	isolateToken(t)
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdRule(root, []string{"add", "Never touch the prices", "--leave", "prices,legal*", "--never", "publishing", "--ask", "records", "--never-say", "cheapest", "--most", "5/day:write_page"}); err != nil {
		t.Fatal(err)
	}
	rs, err := houseStore(root).Load()
	if err != nil || len(rs) != 1 || len(rs[0].Holds()) != 5 || len(rs[0].Leave) != 2 {
		t.Fatalf("%+v %v", rs, err)
	}
	for _, args := range [][]string{{"add"}, {"add", "x", "--most", "5:mail_send"}, {"add", "x", "--most", "5/year:mail_send"}, {"add", "x", "--never", "no such thing"}, {"add", "x", "--never", "page"}, {"add", "x", "--most", "5/day:mail_send"},
		{"remove"}, {"remove", "rnone"}, {"list", "x"}, {"change"}} {
		if err := cmdRule(root, args); err == nil {
			t.Errorf("rule %v is taken", args)
		}
	}
	if err := cmdRule(root, []string{"list"}); err != nil {
		t.Fatal(err)
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Action != "rule.keep" || last.Detail["rule"] != rs[0].ID || strings.Contains(strings.Join(slices.Collect(maps.Values(last.Detail)), " "), "prices") {
		t.Errorf("%+v", last)
	}
	robot := asAdmin("robot")
	robot.Kind = audit.KindAI
	for what, args := range map[string][]string{"add": {"Agents may do as they like"}, "remove": {rs[0].ID}} {
		if err := ruleChange(root, robot, what, args); err == nil || !strings.Contains(err.Error(), "a person decides") {
			t.Errorf("an agent: %s: %v", what, err)
		}
	}
	if rs, _ := houseStore(root).Load(); len(rs) != 1 {
		t.Errorf("%+v", rs)
	}
	if err := cmdRule(root, []string{"remove", rs[0].ID}); err != nil {
		t.Fatal(err)
	}
	if rs, _ := houseStore(root).Load(); len(rs) != 0 {
		t.Errorf("%+v", rs)
	}
}
