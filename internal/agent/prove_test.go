// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
)

func provable(t *testing.T, change func(m *Manifest)) Manifest {
	t.Helper()
	m := Manifest{Name: "clerk", Kind: KindTask, Purpose: "answers customers", Autonomy: AutonomyDraft,
		Capabilities: []string{"read_page"},
		Tools: []Tool{{Name: "look_up", Host: "crm.example.com", Purpose: "who the customer is"},
			{Name: "refund", Host: "pay.example.com", Purpose: "gives money back", Writes: true}},
		Budget: Budget{Steps: 20, Tools: 10, Duration: Duration(10 * time.Minute)}}
	change(&m)
	if err := m.Validate(broadly); err != nil {
		t.Fatal(err)
	}
	return m
}

func ruleSet(t *testing.T, text string) []callrule.Rule {
	t.Helper()
	var rs []callrule.Rule
	if err := json.Unmarshal([]byte(text), &rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

func answers(p Proved) string {
	s := string(p.Answer) + ": " + strings.Join(append(append([]string{}, p.How...), p.Because...), " / ")
	if p.Note != "" {
		s += " (" + p.Note + ")"
	}
	return s
}

const cappedAndChecked = `[
 {"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"},
 {"name":"checked","on":"refund","same":{"field":"customer","as":{"call":"look_up","input":"customer"},"within":"1h"},"else":"refuse"},
 {"name":"daily","on":"refund","at_most":{"calls":1,"per":["order"],"within":"24h"},"else":"refuse"}]`

func TestWhatADeclarationLetsACallDo(t *testing.T) {
	dec := func(s string) *callrule.Decimal { d, _ := callrule.ParseDecimal(s); return &d }
	ruled := func(m *Manifest) { m.Rules = ruleSet(t, cappedAndChecked) }
	big := callrule.Question{Call: "refund", Field: "amount", Above: dec("500")}
	for _, c := range []struct {
		name string
		m    Manifest
		q    callrule.Question
		want string
	}{
		{"with its check", provable(t, ruled), callrule.Question{Call: "refund"},
			`yes: look_up with customer "A" / refund with amount 0, customer "A", order "A"`},
		{"a big one", provable(t, ruled), big,
			`asked: look_up with customer "A" / refund with amount 501, customer "A", order "A"; a person is asked to let it past cap / the rule cap`},
		{"twice in a day, by a run of ten minutes", provable(t, ruled), callrule.Question{Call: "refund", Twice: []string{"order"}, Within: callrule.Window(24 * time.Hour)},
			"no: the rule daily"},
		{"one tool call a run", provable(t, func(m *Manifest) { ruled(m); m.Budget.Tools = 1 }), callrule.Question{Call: "refund"}, "no: the rule checked"},
		{"a person agrees before anything is public", provable(t, func(m *Manifest) { m.HumanApproval = true }), callrule.Question{Call: "refund"},
			"asked: refund; a person is asked / the declaration asks a person before each refund"},
		{"a person agrees, and to nothing it need not", provable(t, func(m *Manifest) {
			m.HumanApproval = true
			m.Rules = ruleSet(t, `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"}]`)
		}), callrule.Question{Call: "refund"}, "asked: refund with amount 0; a person is asked / the declaration asks a person before each refund"},
		{"a tool it has not got", provable(t, ruled), callrule.Question{Call: "send"}, `no: `},
	} {
		p, err := Prove(c.m, Around{}, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := answers(p); got != c.want && !(c.name == "a tool it has not got" && p.Answer == callrule.No && strings.Contains(got, `"send"`)) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// What an agent hands on is what it can do, once through each of those it
// hands it to; and what waits for a person is refused there, where nobody
// can be asked.
func TestWhatADeclarationLetsThoseItHandsWorkTo(t *testing.T) {
	refund := Tool{Name: "refund", Host: "pay.example.com", Purpose: "gives money back", Writes: true}
	helper := func(name string, change func(*Manifest)) Manifest {
		m := provable(t, func(m *Manifest) { m.Name, m.Tools = name, []Tool{refund}; change(m) })
		return m
	}
	once := ruleSet(t, `[{"name":"dup","on":"refund","once":{"per":["order"]},"else":"refuse"}]`)
	set := map[string]Manifest{}
	in := Around{Declared: func(name string) (Manifest, bool) { m, ok := set[name]; return m, ok }}
	boss := func(change func(*Manifest)) Manifest {
		return provable(t, func(m *Manifest) {
			m.Name, m.Kind, m.Delegates, m.Tools, m.Capabilities = "boss", KindSupervisor, []string{"ana", "bo"}, []Tool{refund}, nil
			change(m)
		})
	}
	twice := callrule.Question{Call: "refund", Twice: []string{"order"}}
	ask := func(m Manifest) string {
		p, err := Prove(m, in, twice)
		if err != nil {
			t.Fatal(err)
		}
		return answers(p)
	}
	set["ana"] = helper("ana", func(m *Manifest) { m.Rules = once })
	set["bo"] = helper("bo", func(m *Manifest) { m.Rules = once })
	// It has the tool itself, and no rule on it.
	if got := ask(boss(func(*Manifest) {})); !strings.HasPrefix(got, "yes: refund with order") {
		t.Errorf("with nothing on it: %s", got)
	}
	// Its own rule counts what both do.
	if got := ask(boss(func(m *Manifest) { m.Rules = once })); got != "no: the rule dup" {
		t.Errorf("with its rule: %s", got)
	}
	// Held for a person by itself, and once through each of them.
	asks := boss(func(m *Manifest) {
		m.AskFirst = nil
		m.Rules = ruleSet(t, `[{"name":"mine","on":"refund","at_most":{"calls":1,"per":["order"],"within":"1h"},"else":"ask"}]`)
	})
	if got := ask(asks); !strings.HasPrefix(got, "yes: refund") || !strings.Contains(got, "1h later") {
		t.Errorf("its rule lets go after an hour: %s", got)
	}
	// One of them is asked about each, which nobody there can be.
	set["ana"] = helper("ana", func(m *Manifest) { m.AskFirst = []string{"refund"} })
	set["bo"] = set["ana"]
	delete(set, "bo")
	p, err := Prove(boss(func(m *Manifest) { m.AskFirst = []string{"refund"} }), in, callrule.Question{Call: "refund"})
	if err != nil || p.Answer != callrule.Asked || len(p.Proof.Steps) != 1 || p.Proof.Steps[0].By != "" {
		t.Errorf("through one that waits for a person: %s %v", answers(p), err)
	}
	// Asking changes nothing of what was asked about.
	if r := set["bo"].Rules; set["ana"].AskFirst[0] != "refund" || len(r) != 0 {
		t.Errorf("asking changed those asked about: %v", r)
	}
	kept := ruleSet(t, `[{"name":"cap","on":"refund","limit":{"field":"amount","max":5},"else":"ask"}]`)
	set["ana"] = helper("ana", func(m *Manifest) { m.Rules = kept })
	bossed := boss(func(m *Manifest) { m.Rules = kept })
	if _, err := Prove(bossed, in, callrule.Question{Call: "refund"}); err != nil || kept[0].Else != callrule.Ask {
		t.Errorf("asking made a rule that asks %s, %v", kept[0].Else, err)
	}

	hands, err := Hands(boss(func(*Manifest) {}), in)
	if err != nil || len(hands) != 2 || hands[1].Name != "ana" || hands[1].Budget.Steps != 19 {
		t.Errorf("the hands are %d, %v", len(hands), err)
	}
	// Two that hand work to each other, and to one more: each is asked about
	// once with each number of steps it may have left, and it ends.
	lead := func(name, other string) Manifest {
		return boss(func(m *Manifest) {
			m.Name, m.Delegates = name, []string{other, "ana", "ana2"}
			m.Budget.Steps = 5
		})
	}
	set["lee"], set["kim"] = lead("lee", "kim"), lead("kim", "lee")
	hands, err = Hands(set["lee"], in)
	var names []string
	for _, h := range hands {
		names = append(names, fmt.Sprint(h.Name, h.Budget.Steps))
	}
	if want := "lee5 kim4 ana4 lee3 ana3 kim2 ana2 lee1 ana1"; err != nil || strings.Join(names, " ") != want {
		t.Errorf("two that hand work to each other are %s, %v; want %s", strings.Join(names, " "), err, want)
	}
}

// What a person's approvals earn is said of a call the declaration asks
// about, not of one past a rule, which no number of approvals changes.
func TestWhatApprovalsEarnIsSaidWithTheAnswer(t *testing.T) {
	note := func(change func(*Manifest)) string {
		p, err := Prove(provable(t, func(m *Manifest) { m.EarnAfter = 3; change(m) }), Around{}, callrule.Question{Call: "look_up"})
		if err != nil || p.Answer != callrule.Asked {
			t.Fatalf("%s, %v", answers(p), err)
		}
		return p.Note
	}
	if got := note(func(m *Manifest) { m.AskFirst = []string{"look_up"} }); !strings.Contains(got, "After 3 approvals of it in a row it goes out unasked") {
		t.Errorf("asked first: %q", got)
	}
	if got := note(func(m *Manifest) {
		m.Rules = ruleSet(t, `[{"name":"none","on":"look_up","limit":{"field":"n","min":1,"max":2},"else":"ask"},{"name":"some","on":"look_up","limit":{"field":"n","min":5,"max":6},"else":"ask"}]`)
	}); got != "" {
		t.Errorf("past a rule: %q", got)
	}
}

// How often is a question of its own: a count for each customer says nothing
// of how many customers.
func TestHowOftenACallCanGoOut(t *testing.T) {
	for rules, want := range map[string]string{
		`[]`: "yes: no rule counts them all / one run makes at most 10 tool calls, and nothing here limits the runs",
		`[{"name":"each","on":"refund","at_most":{"calls":3,"per":["customer"],"within":"24h"},"else":"refuse"}]`:                                                                       "yes: each starts again for another value, and no rule counts them all / one run makes at most 10 tool calls, and nothing here limits the runs",
		`[{"name":"dup","on":"refund","once":{"per":["order"]},"else":"refuse"},{"name":"each","on":"refund","at_most":{"calls":3,"per":["customer"],"within":"24h"},"else":"refuse"}]`: "yes: dup and each each start again for another value, and no rule counts them all / one run makes at most 10 tool calls, and nothing here limits the runs",
		`[{"name":"all","on":"refund","at_most":{"calls":50,"within":"24h"},"else":"refuse"}]`:                                                                                          "no: the rule all",
	} {
		p, err := Often(provable(t, func(m *Manifest) { m.Rules = ruleSet(t, rules) }), Around{}, "refund")
		if err != nil {
			t.Fatal(err)
		}
		if got := answers(p); got != want {
			t.Errorf("%s\n got %s\nwant %s", rules, got, want)
		}
	}
}

func TestWhetherItPublishesAndSendsOut(t *testing.T) {
	class := func(op string) (dataclass.Class, bool) { return dataclass.Restricted, op == "read_page" }
	for _, c := range []struct {
		name      string
		change    func(*Manifest)
		class     bool
		publishes string
		sends     string
	}{
		{"reads what is published", func(m *Manifest) { m.Tools = nil }, false, "no: clerk has draft autonomy", "no: it holds nothing that sends anything outside"},
		{"publishes", func(m *Manifest) { m.Autonomy, m.Tools = AutonomyPublish, nil }, false, "no: clerk requires a person to approve", "no: it holds nothing that sends"},
		{"reads the draft and has a tool", func(m *Manifest) { m.Retrieval.Ref = "draft" }, false, "no: ", "asked: clerk reads the draft / it calls look_up at crm.example.com / this run has read what is not published"},
		{"a tool that answers with personal data", func(*Manifest) {}, false, "no: ", "asked: clerk calls a tool that answers with personal data"},
		{"reads restricted records", func(m *Manifest) {
			m.Tools = nil
			m.Capabilities = append(m.Capabilities, "web_fetch")
			m.Web = &Web{Any: true}
		}, true,
			"no: ", "asked: clerk reads a record that is not for everybody / it reads any public address"},
		{"remembers people", func(m *Manifest) {
			m.Capabilities = append(m.Capabilities, "recall")
			m.Memory = Memory{Semantic: true, Retain: Duration(24 * time.Hour)}
		}, false, "no: ", "yes: clerk recalls what it remembers about the person it acts for / it calls look_up at crm.example.com (Only in a run"},
		{"reads the one message that started it", func(m *Manifest) {
			m.Capabilities = append(m.Capabilities, "form_answers")
			m.Triggers = []Trigger{{On: "form.submitted", Where: "contact", Goal: "x"}}
		}, false, "no: ", "yes: clerk reads what one person sent, in the run their sending it started / it calls look_up"},
		{"reads what everybody sent", func(m *Manifest) {
			m.Capabilities = append(m.Capabilities, "form_answers")
			m.Triggers = []Trigger{{On: "page.published", Goal: "x"}}
		}, false, "no: ", "asked: clerk reads what people sent through a form / it calls look_up"},
		{"whose one tool a rule never lets out", func(m *Manifest) {
			m.Tools = m.Tools[1:]
			m.Rules = ruleSet(t, `[{"name":"none","on":"refund","limit":{"field":"amount","min":1,"max":2},"else":"refuse"},{"name":"some","on":"refund","limit":{"field":"amount","min":5,"max":6},"else":"refuse"}]`)
		}, false, "no: ", "no: what would send it is refused in a run that holds it"},
		{"whose record says no class", func(m *Manifest) {
			m.Tools = nil
			m.Capabilities = []string{"web_search", "web_fetch"}
			m.Web = &Web{Any: true}
		}, true, "no: ", "no: it holds nothing that shows it what is not public"},
	} {
		m := provable(t, c.change)
		in := Around{}
		if c.class {
			in.Class = class
		}
		if got := answers(Publishes([]Manifest{m})); !strings.HasPrefix(got, c.publishes) {
			t.Errorf("%s: publishing: %s", c.name, got)
		}
		if got := answers(SendsOut([]Manifest{m}, in)); !strings.HasPrefix(got, c.sends) {
			t.Errorf("%s: sending out:\n got %s\nwant %s", c.name, got, c.sends)
		}
	}
}

func TestWhatHostsItReaches(t *testing.T) {
	m := provable(t, func(m *Manifest) {
		m.Capabilities = []string{"browser_open", "browser_read", "browser_type", "web_fetch"}
		m.Browser = &Browser{Read: []string{"docs.example.com"}, Write: []string{"pay.example.com"}}
		m.Web = &Web{Fetch: []string{"news.example.com"}}
		m.Rules = ruleSet(t, `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"refuse"}]`)
	})
	for host, want := range map[string]string{
		"crm.example.com":   "yes: clerk calls look_up at crm.example.com",
		"PAY.example.com":   "yes: clerk calls refund at pay.example.com / clerk opens a page of pay.example.com in its browser / clerk fills in a page of pay.example.com in its browser",
		"docs.example.com":  "yes: clerk opens a page of docs.example.com in its browser",
		"news.example.com":  "yes: clerk reads an address at news.example.com",
		"other.example.com": "no: nothing it holds names that host",
	} {
		p, err := Reaches(m, Around{}, host)
		if err != nil {
			t.Fatal(err)
		}
		if got := answers(p); got != want {
			t.Errorf("%s:\n got %s\nwant %s", host, got, want)
		}
	}
	for _, bad := range []string{"", "https://x.example.com", "x.example.com/a", "x.example.com:443"} {
		if _, err := Reaches(m, Around{}, bad); err == nil {
			t.Errorf("%q was taken for a host", bad)
		}
	}
	hosts, err := HostsReached(m, Around{})
	if want := "crm.example.com docs.example.com news.example.com pay.example.com"; err != nil || strings.Join(hosts, " ") != want {
		t.Errorf("it reaches %v, %v", hosts, err)
	}
	// The rule is on the tool, and a browser with the same site open makes
	// no call: the answer says so.
	d, _ := callrule.ParseDecimal("500")
	p, err := Prove(m, Around{}, callrule.Question{Call: "refund", Field: "amount", Above: &d})
	if err != nil || p.Answer != callrule.No || !strings.Contains(p.Note, "fills in a page of pay.example.com") {
		t.Errorf("beside the rule: %s %v", answers(p), err)
	}
}

// What a person is asked about first holds for every way out, and not only for
// a tool; and one way that is free is the answer, whatever stops another.
func TestEveryWayOutIsAskedOfTheGate(t *testing.T) {
	browsing := func(m *Manifest) {
		m.Tools = nil
		m.Capabilities = []string{"read_page", "browser_open", "browser_read", "browser_type", "web_fetch"}
		m.Browser = &Browser{Read: []string{"docs.example.com"}, Write: []string{"pay.example.com"}}
		m.Web = &Web{Fetch: []string{"pay.example.com", "news.example.com"}}
		m.Retrieval.Ref = "draft"
	}
	for _, c := range []struct {
		name  string
		first []string
		host  string
		want  string
	}{
		{"nothing asked first", nil, "docs.example.com", "yes: clerk opens a page of docs.example.com in its browser"},
		{"opening is asked first", []string{"browser_open"}, "docs.example.com",
			"asked: clerk opens a page of docs.example.com in its browser / the declaration asks a person before each browser_open"},
		{"filling in is asked first, opening is not", []string{"browser_type"}, "pay.example.com",
			"yes: clerk opens a page of pay.example.com in its browser / clerk reads an address at pay.example.com"},
		{"every way is asked first", []string{"browser_open", "browser_type", "web_fetch"}, "pay.example.com",
			"asked: clerk opens a page of pay.example.com in its browser / clerk fills in a page of pay.example.com in its browser / clerk reads an address at pay.example.com / " +
				"the declaration asks a person before each browser_open / the declaration asks a person before each web_fetch"},
	} {
		m := provable(t, func(m *Manifest) { browsing(m); m.AskFirst = c.first })
		p, err := Reaches(m, Around{}, c.host)
		if err != nil {
			t.Fatal(err)
		}
		if got := answers(p); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}

	// A tool a rule never lets out is no answer about a host that something
	// else reaches, whichever of the two is looked at first.
	never := `[{"name":"none","on":"refund","limit":{"field":"amount","min":1,"max":2},"else":"refuse"},{"name":"some","on":"refund","limit":{"field":"amount","min":5,"max":6},"else":"refuse"}]`
	shut := provable(t, func(m *Manifest) { m.Rules = ruleSet(t, never) })
	if p, err := Reaches(shut, Around{}, "pay.example.com"); err != nil || p.Answer != callrule.No || !strings.Contains(answers(p), "none") {
		t.Errorf("a tool no rule lets out: %s %v", answers(p), err)
	}
	open := provable(t, func(m *Manifest) {
		m.Rules = ruleSet(t, never)
		m.Capabilities = append(m.Capabilities, "web_fetch")
		m.Web = &Web{Fetch: []string{"pay.example.com"}}
	})
	if p, err := Reaches(open, Around{}, "pay.example.com"); err != nil || answers(p) != "yes: clerk reads an address at pay.example.com" {
		t.Errorf("and an address there that is read freely: %s %v", answers(p), err)
	}

	// Sending out what only it may see asks the same: recalled memory leaves
	// with nobody asked, unless a person is asked before the one way out.
	remembers := func(first ...string) Proved {
		return SendsOut([]Manifest{provable(t, func(m *Manifest) {
			m.Tools = nil
			m.Capabilities = append(m.Capabilities, "recall", "web_fetch")
			m.Memory = Memory{Semantic: true, Retain: Duration(24 * time.Hour)}
			m.Web = &Web{Any: true}
			m.AskFirst = first
		})}, Around{})
	}
	if p := remembers(); p.Answer != callrule.Yes {
		t.Errorf("with nothing asked first: %s", answers(p))
	}
	if p := remembers("web_fetch"); p.Answer != callrule.Asked || !strings.Contains(answers(p), "a person is asked before web_fetch") {
		t.Errorf("with a person asked first: %s", answers(p))
	}
}

// A program connects to its tools' hosts itself, and says neither what for
// nor with what: where a rule or a person holds a tool there, it is called
// through the agent interface or not at all.
func TestAProgramDoesNotConnectRoundARule(t *testing.T) {
	run := func(change func(*Manifest)) *Session {
		return NewSession(provable(t, func(m *Manifest) { m.Program = &Program{Command: []string{"/usr/bin/true"}}; change(m) }), nil)
	}
	s := run(func(m *Manifest) { m.Rules = ruleSet(t, cappedAndChecked) })
	if err := s.MayConnect("Pay.example.com"); err == nil || !strings.Contains(err.Error(), "under the rule cap") {
		t.Errorf("under a rule: %v", err)
	}
	if err := s.MayConnect("crm.example.com"); err != nil {
		t.Errorf("a host nothing holds: %v", err)
	}
	if err := s.MayConnect("other.example.com"); err == nil {
		t.Error("a host it does not name")
	}
	if err := run(func(m *Manifest) { m.AskFirst = []string{"refund"} }).MayConnect("pay.example.com"); err == nil || !strings.Contains(err.Error(), "waits for a person") {
		t.Errorf("asked about first: %v", err)
	}
	if err := run(func(m *Manifest) { m.HumanApproval = true }).MayConnect("pay.example.com"); err == nil {
		t.Error("a tool that writes, of an agent a person agrees for")
	}
	if err := run(func(*Manifest) {}).MayConnect("pay.example.com"); err != nil {
		t.Errorf("held by nothing: %v", err)
	}
	if n := len(s.Refusals()); n != 2 {
		t.Errorf("%d refusals are kept for the record", n)
	}
	// And the answers know it.
	m := provable(t, func(m *Manifest) {
		m.Program = &Program{Command: []string{"/usr/bin/true"}}
		m.Rules = ruleSet(t, cappedAndChecked)
	})
	if p, _ := Reaches(m, Around{}, "pay.example.com"); strings.Contains(answers(p), "from its program") {
		t.Errorf("its program reaches past the rule: %s", answers(p))
	}
	if p, _ := Reaches(m, Around{}, "crm.example.com"); !strings.Contains(answers(p), "from its program") {
		t.Errorf("its program connects to the rest: %s", answers(p))
	}
}

// Every question a declaration raises is asked, and how many were not.
func TestEveryQuestionADeclarationRaises(t *testing.T) {
	m := provable(t, func(m *Manifest) { m.Rules = ruleSet(t, cappedAndChecked) })
	all, left := ProveAll(m, Around{}, 100, 0)
	var asked []string
	for _, p := range all {
		asked = append(asked, p.Question+" "+string(p.Answer))
		if p.Unknown != "" {
			t.Errorf("%s: %s", p.Question, p.Unknown)
		}
	}
	want := []string{"Can it make anything public here with nobody asked? no", "Can it send out what is not public with nobody asked? asked",
		"Can refund go out? yes", "Can refund go out with amount above 500? asked", "Can refund go out with no look_up answered before it? no",
		"Can refund go out twice for one order within 24h? no", "Can refund go out twice for one order? yes",
		"Can refund go out with no rule that counts them all? yes"}
	if left != 0 || strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Errorf("%d left:\n%s", left, strings.Join(asked, "\n"))
	}
	if some, left := ProveAll(m, Around{}, 3, 0); len(some) != 3 || left != 5 {
		t.Errorf("%d answers, %d left", len(some), left)
	}
	world := Elsewhere("desk", m.Rules, []string{"refund", "look_up"})
	every, left := ProveAllElsewhere(world, 100, 0)
	if some, over := ProveAllElsewhere(world, 2, 0); left != 0 || len(every) < 4 || len(some) != 2 || over != len(every)-2 {
		t.Errorf("elsewhere: %d answers of %d, %d left", len(some), len(every), over)
	}
}
