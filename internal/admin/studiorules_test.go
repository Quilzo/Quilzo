// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/callrule"
)

// refunding is an agent with two tools of its own, held to these rules.
func refunding(rules ...callrule.Rule) agent.Manifest {
	return agent.Manifest{Name: "refunds", Kind: agent.KindTask, Purpose: "Refund what customers send back",
		Capabilities: []string{"search", "read_page"}, Autonomy: agent.AutonomyPropose, Rules: rules,
		Retrieval: agent.Retrieval{Ref: "live"},
		Tools: []agent.Tool{{Name: "refund", Host: "shop.example", Purpose: "refund an order", Writes: true},
			{Name: "verify", Host: "shop.example", Purpose: "check who is asking"}},
		Budget: agent.Budget{Steps: 8, Tools: 4, Duration: agent.Duration(2 * time.Minute), Tokens: 40000, Money: "0.50"}}
}

func addRule(name, shape, or string, more ...string) url.Values {
	v := url.Values{"do": {"rule-add"}, "name": {"refunds"}, "rule": {name}, "on": {"refund"}, "shape": {shape}, "else": {or}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v
}

// Each of the six kinds of rule is added on the agent's page, says there in
// words what it does and where its count stands, and is taken off again.
func TestRulesAreAddedAndRemovedOnAnAgentsPage(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	st.declared["refunds"] = refunding()
	body := get(t, srv, "/agents/edit/refunds", token).Body.String()
	whole(t, body)
	for _, want := range []string{`id="rules"`, "It may send what it likes in the calls it holds", `<option>refund</option>`, `<option>search</option>`,
		`value="rule-add"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of an agent with no rules is missing %q", want)
		}
	}
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{addRule("cap", "limit", "ask", "limit_field", "amount", "limit_max", "500"), "refund: amount is at most 500, or a person decides"},
		{addRule("range", "limit", "refuse", "limit_field", "amount", "limit_min", "0.01", "limit_max", " 900.5 "), "refund: amount is from 0.01 to 900.5, or it is refused"},
		{addRule("money", "limit", "refuse", "limit_field", "body.currency", "limit_in", `EUR, "42", 42, true`),
			`refund: body.currency is "EUR", "42", 42 or true, or it is refused`},
		{addRule("whose", "same", "refuse", "same_field", "customer_id", "same_call", "verify", "same_from", "input", "same_as", "customer_id",
			"same_where", "verified", "same_is", "true", "same_within", "24h"),
			"refund: customer_id is what verify was sent as customer_id, when it answered verified as true, within 24h, earlier in the run, or it is refused"},
		{addRule("theirs", "same", "ask", "same_field", "customer_id", "same_call", "verify", "same_from", "output", "same_as", "customer.id"),
			"refund: customer_id is what verify answered as customer.id, earlier in the run, or a person decides"},
		{addRule("checked", "after", "refuse", "after_call", "verify", "after_within", "2h"), "refund: only after verify, within 2h, earlier in the run, or it is refused"},
		{addRule("few", "at_most", "refuse", "at_most_calls", "5", "at_most_per", "customer_id", "at_most_within", "24h"),
			"refund: at most 5 calls per customer_id in 24h, or it is refused"},
		{addRule("sum", "total", "ask", "total_field", "amount", "total_max", "1000", "total_per", "customer_id, region", "total_within", "30d"),
			"refund: amount comes to at most 1000 per customer_id and region in 30d, or a person decides"},
		{addRule("once", "once", "refuse", "once_per", "order_id"), "refund: once per order_id, or it is refused"},
	} {
		before := len(st.declared["refunds"].Rules)
		code, loc := studioAct(t, srv, token, c.form)
		at, _ := url.Parse(loc)
		rs := st.declared["refunds"].Rules
		if code != http.StatusSeeOther || at.Fragment != "rules" || len(rs) != before+1 {
			t.Fatalf("%s: %d %s, %d rules", c.form.Get("rule"), code, loc, len(rs))
		}
		if got := rs[before].Words(); got != c.want {
			t.Errorf("%s reads %q, want %q", c.form.Get("rule"), got, c.want)
		}
		if said := at.Query().Get("m"); !strings.Contains(said, c.want) {
			t.Errorf("%s: adding it says %q", c.form.Get("rule"), said)
		}
	}

	srv.Agents.Rules = func(name string) ([]RuleView, error) {
		var out []RuleView
		for _, r := range st.declared[name].Rules {
			v := RuleView{Name: r.Name, Words: r.Words()}
			if r.Counts() {
				v.Stands = "3 counted for " + r.Name
			}
			out = append(out, v)
		}
		return out, nil
	}
	body = get(t, srv, "/agents/edit/refunds", token).Body.String()
	whole(t, body)
	for _, want := range []string{"refund: amount is at most 500, or a person decides", "3 counted for sum", "counts nothing",
		`Remove<span class="visually-hidden"> the rule cap</span>`,
		// The map marks the call, and says how many are held.
		"9 rules, writes to shop.example", "1 of them is held to rules on what is sent, and when."} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(body, "3 counted for cap") {
		t.Error("a rule that counts nothing is given a count")
	}

	// Counts that cannot be read: the rules, and that they refuse.
	srv.Agents.Rules = func(string) ([]RuleView, error) { return nil, errors.New("the secret is gone") }
	body = get(t, srv, "/agents/edit/refunds", token).Body.String()
	if !strings.Contains(body, "every call a rule counts is refused: the secret is gone") || !strings.Contains(body, "refund: once per order_id") {
		t.Error("with counts it cannot read, the page does not list the rules and say so")
	}

	if code, loc := studioAct(t, srv, token, url.Values{"do": {"rule-remove"}, "name": {"refunds"}, "rule": {"cap"}}); code != http.StatusSeeOther ||
		!strings.Contains(loc, "no+longer+held+to+cap") {
		t.Fatalf("removing: %d %s", code, loc)
	}
	if rs := st.declared["refunds"].Rules; len(rs) != 8 || rs[0].Name != "range" {
		t.Errorf("removing cap left %d, the first %s", len(rs), rs[0].Name)
	}
}

// The map does not say that nothing waits for a person when a rule asks
// one, nor that the rest goes ahead without.
func TestTheMapCountsARuleThatAsksAPerson(t *testing.T) {
	cap := callrule.Rule{Name: "cap", On: "refund", Else: "ask", Limit: &callrule.Limit{Field: "amount", In: []any{"5"}}}
	refuses := cap
	refuses.Else = "refuse"
	for name, c := range map[string]struct {
		rule callrule.Rule
		ask  []string
		want string
	}{
		"asks":               {cap, nil, "a person decides only where a rule on its calls asks for one."},
		"refuses":            {refuses, nil, "nothing it does waits for a person."},
		"asks beside others": {cap, []string{"search"}, "the rest goes ahead without one, unless a rule asks for one."},
		"refuses beside":     {refuses, []string{"search"}, "the rest goes ahead without one."},
	} {
		m := refunding(c.rule)
		m.Autonomy, m.AskFirst = agent.AutonomyDraft, c.ask
		if says := drawAgent(m).Says; !strings.Contains(says, c.want) {
			t.Errorf("%s: the map says %q", name, says)
		}
	}
}

// A rule the form gets wrong says why, and nothing changes.
func TestARuleTheFormGetsWrongChangesNothing(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	st.declared["refunds"] = refunding(callrule.Rule{Name: "cap", On: "refund", Else: "ask",
		Limit: &callrule.Limit{Field: "amount", In: []any{"5"}}})
	for name, c := range map[string]struct {
		form url.Values
		want string
	}{
		"no shape":           {addRule("x", "", "refuse"), "choose what the rule says"},
		"a shape of its own": {addRule("x", "regex", "refuse"), "choose what the rule says"},
		"half a where":       {addRule("x", "after", "refuse", "after_call", "verify", "after_within", "2h", "after_where", "verified"), "both the field and what it must be"},
		"no number":          {addRule("x", "limit", "refuse", "limit_field", "amount", "limit_max", "5e2"), "not a number written in full"},
		"no count":           {addRule("x", "at_most", "refuse", "at_most_calls", "few", "at_most_within", "24h"), "a whole number"},
		"no window":          {addRule("x", "at_most", "refuse", "at_most_calls", "2"), "within says how far back"},
		"a wrong window":     {addRule("x", "once", "refuse", "once_per", "order", "once_within", "soon"), "not a length of time"},
		"no sum":             {addRule("x", "total", "refuse", "total_field", "amount", "total_within", "30d"), "more than nothing"},
		"no else":            {addRule("x", "once", "", "once_per", "order"), "refuse or ask"},
		"the name is taken":  {addRule("cap", "once", "refuse", "once_per", "order"), "two rules are called cap"},
		"another shape's":    {addRule("x", "limit", "refuse", "once_per", "order"), "is not a field"},
		"no such rule":       {url.Values{"do": {"rule-remove"}, "name": {"refunds"}, "rule": {"other"}}, "not one of its rules"},
	} {
		code, loc := studioAct(t, srv, token, c.form)
		at, _ := url.Parse(loc)
		if code != http.StatusSeeOther || at.Fragment != "rules" || !strings.Contains(at.Query().Get("e"), c.want) {
			t.Errorf("%s: %d %s, want %q", name, code, loc, c.want)
		}
		if rs := st.declared["refunds"].Rules; len(rs) != 1 || rs[0].Name != "cap" {
			t.Fatalf("%s changed the rules: %+v", name, rs)
		}
	}
	if code, _ := studioAct(t, srv, token, url.Values{"do": {"rule-remove"}, "name": {"nobody"}, "rule": {"cap"}}); code != http.StatusNotFound {
		t.Errorf("a rule of an agent nobody declared: %d", code)
	}
}

// Saving the form keeps what it does not show: the rules, and what a run
// may spend in tokens and money, which every save took away. Unticking an
// operation a rule is on is refused, and says which rule.
func TestSavingTheFormKeepsTheRulesAndWhatARunMaySpend(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	st.declared["refunds"] = refunding(
		callrule.Rule{Name: "cap", On: "refund", Else: "ask", Limit: &callrule.Limit{Field: "amount", In: []any{"5"}}},
		callrule.Rule{Name: "searches", On: "search", Else: "refuse", AtMost: &callrule.AtMost{Calls: 2, Within: callrule.Window(time.Hour)}})
	form := declareForm("refunds")
	form.Del("new")
	form.Set("steps", "9")
	form.Set("tool_calls", "5")
	form.Set("duration", "3m")
	if _, loc := studioAct(t, srv, token, form); !strings.Contains(loc, "m=Saved") {
		t.Fatalf("saving went to %s", loc)
	}
	m := st.declared["refunds"]
	if want := (agent.Budget{Steps: 9, Tools: 5, Duration: agent.Duration(3 * time.Minute), Tokens: 40000, Money: "0.50"}); m.Budget != want {
		t.Errorf("the budget is now %+v, want %+v", m.Budget, want)
	}
	if len(m.Rules) != 2 {
		t.Errorf("saving the form left %d rules of 2", len(m.Rules))
	}
	form["cap"] = []string{"read_page"}
	if _, loc := studioAct(t, srv, token, form); !strings.Contains(loc, "searches") || !strings.Contains(loc, "e=") {
		t.Errorf("unticking what a rule is on went to %s", loc)
	}
	if m := st.declared["refunds"]; len(m.Capabilities) != 2 || len(m.Rules) != 2 {
		t.Errorf("a refused save changed it: %+v", m)
	}
}

// ruledRun is a run of refunds that went past a cap with a person's word,
// was refused once, failed once, and waits on another exception.
func ruledRun(st *studio) string {
	const id = "run-20261222-000000aa"
	pay := func(order string) agent.Action {
		return agent.Action{Op: "tool:refund", Tool: "refund", Input: map[string]any{"order": order, "amount": 900}}
	}
	why := "refund: amount is at most 500, or a person decides"
	st.runs[id] = agent.Keep(id, "editor", "a-model", time.Now(), agent.Trace{Agent: "refunds", Goal: "refund them",
		Steps: []agent.Step{
			{N: 1, Action: pay("o1"), Allowed: true, Rules: []string{"cap"}, DecidedBy: "sam", Result: "done"},
			{N: 2, Action: pay("o1"), Why: "once per order", Rules: []string{"once"}},
			{N: 3, Action: pay("o2"), Allowed: true, Err: agent.ErrToolFailed.Error(), Reported: true, Result: "no such order"},
			{N: 4, Action: agent.Action{Op: "search"}, Allowed: true, Err: "the index is not there"},
		},
		Waiting: &agent.Pending{N: 5, Since: time.Now(), Action: pay("o3"), Kind: agent.WaitAsk, Why: "amount is 900. The rule cap: " + why,
			Rules: []callrule.Broken{{Rule: "cap", Says: why, Ask: true}}}}, agent.Receipt{Did: 2})
	return id
}

// A run's page names the rules: on the question, on what a person let past,
// and on what was refused; and a step that failed may be taken out of the
// counts there by somebody who says how they know, and nobody else's.
func TestARunsPageNamesTheRulesAndReleasesAFailedStep(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	wireDurable(srv, st)
	st.declared["refunds"] = refunding(
		callrule.Rule{Name: "cap", On: "refund", Else: "ask", Limit: &callrule.Limit{Field: "amount", In: []any{"5"}}},
		callrule.Rule{Name: "once", On: "refund", Else: "refuse", Once: &callrule.Once{Per: []string{"order"}}})
	id := ruledRun(st)
	page := func() string {
		t.Helper()
		body := get(t, srv, "/agents/run/"+id, token).Body.String()
		whole(t, body)
		return body
	}
	body := page()
	for _, want := range []string{"The rule cap: refund: amount is at most 500", "a person let it past cap", "once per order"} {
		if !strings.Contains(body, want) {
			t.Errorf("the run's page is missing %q", want)
		}
	}
	if n := strings.Count(body, "a person let it past"); n != 1 {
		t.Errorf("%d steps say a person let them past a rule, want the one a person did", n)
	}
	if strings.Contains(body, `value="release"`) {
		t.Error("a release is offered where nothing performs one")
	}
	if _, loc := studioAct(t, srv, token, url.Values{"do": {"release"}, "run": {id}, "step": {"3"}, "why": {"x"}}); strings.Contains(loc, "m=") {
		t.Errorf("released where nothing performs it: %s", loc)
	}
	var got []string
	srv.Agents.Release = func(run string, step int, why string, by Actor) error {
		if why == "no" {
			return errors.New("nothing counts it")
		}
		got = append(got, fmt.Sprint(run, " ", step, " ", why, " ", by.Name))
		return nil
	}
	body = page()
	if n := strings.Count(body, `value="release"`); n != 1 || !strings.Contains(body, `id="why-3"`) {
		t.Errorf("a release is offered on %d steps, want the failed refund alone", n)
	}
	if _, loc := studioAct(t, srv, token, url.Values{"do": {"release"}, "run": {id}, "step": {"3"}, "why": {"the shop has none"}}); !strings.Contains(loc, "m=Step+3") {
		t.Errorf("released to %s", loc)
	}
	if len(got) != 1 || got[0] != id+" 3 the shop has none editor" {
		t.Errorf("released as %q", got)
	}
	for _, bad := range []url.Values{{"step": {"3"}, "why": {"no"}}, {"why": {"x"}}, {"step": {"three"}, "why": {"x"}}} {
		bad.Set("do", "release")
		bad.Set("run", id)
		if _, loc := studioAct(t, srv, token, bad); !strings.Contains(loc, "e=") || strings.Contains(loc, "m=") {
			t.Errorf("%v went to %s", bad, loc)
		}
	}
	// Under rules that count nothing there is nothing to take it out of.
	m := st.declared["refunds"]
	m.Rules = m.Rules[:1]
	st.declared["refunds"] = m
	if strings.Contains(page(), `value="release"`) {
		t.Error("a release is offered on a call no rule counts")
	}
}
