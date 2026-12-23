// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// What an agent holds and no run of it used is named from the log, and what
// is proposed without it declares as it is, widening nothing.
func TestWhatNoRunUsedIsTakenOut(t *testing.T) {
	root, s := refundStore(t)
	asOnly(t, root, "dana")
	m := refunder(ruleSet(t, shopRules)...)
	m.Capabilities = []string{"list_pages", "write_page", "web_fetch"}
	m.Web = &agent.Web{Fetch: []string{"docs.example.com"}}
	if err := declareAgent(root, m, false, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	narrow := func(args ...string) (string, error) {
		return quietly(t, func() error { return cmdAgent(root, append([]string{"narrow", "refunds"}, args...)) })
	}
	for i := range agent.UseRuns {
		if i == agent.UseRuns-1 {
			said, err := narrow()
			if err != nil || !strings.Contains(said, "refunds made 9 runs in the last 30 days") || strings.Contains(said, "no run used:") || !strings.Contains(said, "too few runs") {
				t.Errorf("nine runs: %v\n%s", err, said)
			}
		}
		if rec := s.run(t, root, refund(fmt.Sprint("o", i), fmt.Sprint("c", i), fmt.Sprint(20+i))); len(s.sent) != 1 {
			t.Fatalf("run %d: %+v", i, rec.Trace.Steps)
		}
	}

	file := filepath.Join(t.TempDir(), "narrower.json")
	said, err := narrow("--limits", "-o", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"refunds made 10 runs", "no run used:", "capability:list_pages", "capability:write_page", "capability:web_fetch",
		"web-host:docs.example.com", "may now read addresses at docs.example.com", "10 runs since it was given on",
		"refund amount: at most 29, in 10 calls; cap allows 500", "decided as it is now", "quilzo agent check refunds --against " + file} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in\n%s", want, said)
		}
	}
	if strings.Contains(said, "tool:refund") {
		t.Errorf("a tool every run called is said to be unused:\n%s", said)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out agent.Manifest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Capabilities) != 0 || out.Web != nil || len(out.Tools) != 1 || len(out.Rules) != 3 || out.Rules[0].Limit.Max.String() != "29" || out.Rules[1].Total.Max.String() != "1200" {
		t.Errorf("proposed: %s", b)
	}
	// Nothing changed by asking.
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	if !sameDeclaration(set.Agents["refunds"], m) {
		t.Error("asking changed what is declared")
	}
	if err := declareAgent(root, out, false, false, asAdmin("dana")); err != nil {
		t.Errorf("the narrower declaration is refused: %v", err)
	}
	if said, err := narrow(); err != nil || !strings.Contains(said, "nothing to take out") {
		t.Errorf("once it is declared: %v\n%s", err, said)
	}

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"two names", []string{"tidy"}, "usage"},
		{"no days", []string{"--days", "0"}, "from 1 to 366"},
		{"a keep it does not hold", []string{"--keep", "publish"}, `nothing refunds holds is called "publish"`},
	} {
		if _, err := narrow(c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := quietly(t, func() error { return cmdAgent(root, []string{"narrow", "nobody"}) }); err == nil || !strings.Contains(err.Error(), "no agent is declared") {
		t.Errorf("an agent nobody declared: %v", err)
	}
	ts, _ := loadTokens(root)
	author, _, err := ts.Issue("ed", "ed", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", author)
	if _, err := narrow(); err == nil {
		t.Error("somebody who may not manage agents was told what one uses")
	}
}

// Each call of a delegate is in the log, as its supervisor's are, and says
// whose work it was; and what it did for a supervisor is that one's use.
func TestADelegatesCallsAreInTheLog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	pricedGateway(t, root, &pricedModels{choose: writesPages()}, false)
	sup, del := boss("writer"), handedWriter()
	sup.Budget.Money, del.Budget.Money = "0.25", "0.25"
	declareBoss(t, root, sup, del)
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var run string
	for _, e := range events {
		if e.Action == "agent.delegate" {
			run = e.Detail["run"]
		}
	}
	wrote := 0
	for _, e := range events {
		if e.Action != "agent.action" || e.Detail["agent"] != "writer" {
			continue
		}
		if e.Detail["run"] != run || run == "" || e.Detail["delegated_by"] != "boss" || e.Kind != audit.KindAI {
			t.Errorf("a step of the delegate's run %q is in the log as %+v", run, e)
		}
		if e.Detail["op"] == "write_page" && e.Outcome == audit.Success {
			wrote++
		}
	}
	if n := pagesWritten(t, root); n == 0 || wrote != n {
		t.Errorf("the delegate wrote %d pages and the log has %d", n, wrote)
	}
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	uses, err := agentUses(root, set, []string{"boss", "writer"}, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	write := agent.Piece{Kind: agent.PieceCapability, Name: "write_page"}
	for _, name := range []string{"boss", "writer"} {
		if u := uses[name]; !u.Did[write] || len(u.Began) != 1 || u.Blind != "" {
			t.Errorf("%s's use is %+v", name, u)
		}
	}
	if !uses["boss"].Did[agent.Piece{Kind: agent.PieceDelegate, Name: "writer"}] {
		t.Error("handing work on is not a use of who it was handed to")
	}
}

// What each record says was used, and what it does not say.
func TestWhatTheLogSaysAnAgentUsed(t *testing.T) {
	day := func(n int) string { return time.Date(2026, 12, n, 9, 0, 0, 0, time.UTC).Format(time.RFC3339Nano) }
	at := func(n int, action string, kind audit.Kind, outcome audit.Outcome, detail ...string) audit.Event {
		e := audit.Event{At: day(n), Action: action, Kind: kind, Outcome: outcome, Detail: map[string]string{}}
		for i := 0; i < len(detail); i += 2 {
			e.Detail[detail[i]] = detail[i+1]
		}
		return e
	}
	did := func(n int, run, op string, more ...string) audit.Event {
		return at(n, "agent.action", audit.KindAI, audit.Success, append([]string{"agent", "clerk", "run", run, "op", op}, more...)...)
	}
	went := func(run, via, host string, outcome audit.Outcome) audit.Event {
		return at(3, "agent.egress", audit.KindAI, outcome, "agent", "clerk", "run", run, "via", via, "host", host)
	}
	set := &agentSet{Agents: map[string]agent.Manifest{
		"clerk": {Name: "clerk", Tools: []agent.Tool{{Name: "refund", Host: "Pay.example.com"}, {Name: "look_up", Host: "pay.example.com"}, {Name: "ship", Host: "ship.example.com"}}},
		"boss":  {Name: "boss", Kind: agent.KindSupervisor, Delegates: []string{"lead"}},
		"lead":  {Name: "lead", Kind: agent.KindSupervisor, Delegates: []string{"clerk", "boss"}},
		"other": {Name: "other", Kind: agent.KindSupervisor, Delegates: []string{"clerk"}}}}
	since := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	keys := func(u agent.Use) string {
		var out []string
		for p := range u.Did {
			out = append(out, p.Key())
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name   string
		events []audit.Event
		did    string
		runs   int
		blind  bool
		unsaid []agent.PieceKind
		grants int
	}{
		{"nothing", nil, "", 0, false, nil, 0},
		{"before the time asked about", []audit.Event{did(1, "a", "read_page")}, "", 0, false, nil, 0},
		{"a call, and its run", []audit.Event{did(3, "a", "read_page"), at(3, "agent.run", audit.KindAI, audit.Success, "agent", "clerk", "run", "a")}, "capability:read_page", 1, false, nil, 0},
		{"a tool", []audit.Event{did(3, "a", "", "tool", "refund")}, "tool:refund", 1, false, nil, 0},
		{"one that failed", []audit.Event{at(3, "agent.action", audit.KindAI, audit.Failure, "agent", "clerk", "run", "a", "op", "read_page")}, "capability:read_page", 1, false, nil, 0},
		{"one refused", []audit.Event{at(3, "agent.action", audit.KindAI, audit.Denied, "agent", "clerk", "run", "a", "op", "read_page")}, "", 1, false, nil, 0},
		{"finishing", []audit.Event{did(3, "a", "done")}, "", 1, false, nil, 0},
		{"a walk with no model", []audit.Event{at(3, "agent.action", audit.KindHuman, audit.Success, "agent", "clerk", "run", "a", "op", "read_page"),
			at(3, "agent.run", audit.KindHuman, audit.Success, "agent", "clerk", "run", "a")}, "", 0, false, nil, 0},
		{"another agent", []audit.Event{at(3, "agent.action", audit.KindAI, audit.Success, "agent", "tidy", "run", "a", "op", "read_page")}, "", 0, false, nil, 0},
		{"a command", []audit.Event{did(3, "a", "shell_run", "program", "git")}, "capability:shell_run program:git", 1, false, nil, 0},
		{"a command, not said which", []audit.Event{did(3, "a", "shell_run")}, "capability:shell_run", 1, false, []agent.PieceKind{agent.PieceProgram}, 0},
		{"hosts", []audit.Event{went("a", "browser", "Docs.example.com", audit.Success), went("a", "shell", "code.example.com", audit.Success),
			went("a", "shell", "no.example.com", audit.Denied), went("a", "web", "news.example.com", audit.Success), did(3, "a", "web_fetch")},
			"browser-host:docs.example.com capability:web_fetch command-host:code.example.com web-host:news.example.com", 1, false, nil, 0},
		{"an address, not said where", []audit.Event{went("a", "web", "news.example.com", audit.Success), did(3, "a", "web_fetch"), did(3, "b", "web_fetch")},
			"capability:web_fetch web-host:news.example.com", 2, false, []agent.PieceKind{agent.PieceWebHost}, 0},
		{"its own program at a tool's host", []audit.Event{went("a", "", "pay.example.com", audit.Success)}, "tool:look_up tool:refund", 0, false, nil, 0},
		{"work handed on without its calls", []audit.Event{at(3, "agent.delegate", audit.KindAI, audit.Success, "agent", "clerk", "delegated_by", "lead")}, "", 0, true, nil, 0},
		{"what it was given", []audit.Event{at(3, "agent.changed", audit.KindHuman, audit.Success, "agent", "clerk", "widened", "may now publish"),
			at(4, "agent.changed", audit.KindHuman, audit.Success, "agent", "clerk"), at(5, "agent.declare", audit.KindHuman, audit.Success, "agent", "clerk"),
			at(5, "agent.changed", audit.KindHuman, audit.Success, "agent", "tidy", "widened", "may now publish")}, "", 0, false, nil, 2},
	} {
		u := usedIn(c.events, set, "clerk", since)
		var unsaid []agent.PieceKind
		for k := range u.Unsaid {
			unsaid = append(unsaid, k)
		}
		if keys(u) != c.did || len(u.Began) != c.runs || (u.Blind != "") != c.blind || !slices.Equal(unsaid, c.unsaid) || len(u.Grants) != c.grants {
			t.Errorf("%s: used %q in %d runs, blind %q, unsaid %v, grants %+v", c.name, keys(u), len(u.Began), u.Blind, u.Unsaid, u.Grants)
		}
	}

	// What a delegate did is the use of whoever it did it for, and of nobody
	// else who might hand it work.
	handed := []audit.Event{did(3, "d1", "read_page", "delegated_by", "lead"), did(4, "own", "write_page")}
	for name, want := range map[string]string{"clerk": "capability:read_page capability:write_page", "lead": "capability:read_page", "boss": "capability:read_page", "other": ""} {
		if u := usedIn(handed, set, name, since); keys(u) != want {
			t.Errorf("%s used %q, want %q", name, keys(u), want)
		}
	}
	// Every interpreter a run of code may have been in.
	if u := usedIn([]audit.Event{did(3, "a", "code_run")}, set, "clerk", since); !u.Did[agent.Piece{Kind: agent.PieceProgram, Name: "python3"}] {
		t.Errorf("code was run in nothing: %s", keys(u))
	}
	cut := usedIn([]audit.Event{at(3, "agent.changed", audit.KindHuman, audit.Success, "agent", "clerk", "widened", "may now pub…")}, set, "clerk", since)
	if len(cut.Grants) != 1 || !cut.Grants[0].All {
		t.Errorf("a list the log cut short: %+v", cut.Grants)
	}
}

// What an agent has held for a while and never used is a posture finding,
// once it has run long enough to show what it needs.
func TestWhatAnAgentNeverUsesIsAFinding(t *testing.T) {
	root, _ := refundStore(t)
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	log := func(first int) []audit.Event {
		var out []audit.Event
		for i := range agent.UseRuns {
			out = append(out, audit.Event{At: now.AddDate(0, 0, -first+i).Format(time.RFC3339Nano), Action: "agent.action", Kind: audit.KindAI, Outcome: audit.Success,
				Detail: map[string]string{"agent": "refunds", "run": fmt.Sprint("r", i), "tool": "refund"}})
		}
		return append(out, audit.Event{At: now.Format(time.RFC3339Nano), Action: "content.save", Detail: map[string]string{"agent": "refunds", "op": "list_pages"}})
	}
	got := unusedFacts(root, log(40), set, now)
	if len(got) != 1 || got[0].Agent != "refunds" || got[0].Runs != agent.UseRuns || got[0].Days != 90 || !slices.Equal(got[0].Pieces, []string{"capability:list_pages"}) {
		t.Errorf("40 days of runs: %+v", got)
	}
	if got := unusedFacts(root, log(20), set, now); len(got) != 0 {
		t.Errorf("20 days of runs are enough: %+v", got)
	}
	if got := unusedFacts(root, log(40)[:agent.UseRuns-1], set, now); len(got) != 0 {
		t.Errorf("nine runs are enough: %+v", got)
	}
}
