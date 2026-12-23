// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func rulesOf(t *testing.T, text string) []Rule {
	t.Helper()
	var rs []Rule
	if err := json.Unmarshal([]byte(text), &rs); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAll(rs, nil); err != nil {
		t.Fatal(err)
	}
	return rs
}

func dec(s string) *Decimal {
	d, err := ParseDecimal(s)
	if err != nil {
		panic(err)
	}
	return &d
}

// answered is an answer in one line: the verdict, then the calls or what stands
// in the way.
func answered(p Proof) string {
	var steps []string
	for _, s := range p.Steps {
		w := ""
		if s.After != 0 {
			w = "+" + s.After.String() + " "
		}
		if s.By != "" {
			w = s.By + ": " + w
		}
		if w += s.Call; s.Asks {
			w += "?" + strings.Join(s.Rules, "&")
		}
		if s.Run > 1 {
			w += " run" + strconv.Itoa(s.Run)
		}
		steps = append(steps, w)
	}
	return strings.TrimSpace(string(p.Answer) + " " + strings.Join(append(append(steps, p.Because...), slices.DeleteFunc([]string{p.Why}, func(s string) bool { return s == "" })...), ", "))
}

// What each question is answered, for rules a person might write.
func TestWhatRulesLetThrough(t *testing.T) {
	const check = `{"name":"checked","on":"refund","same":{"field":"customer","as":{"call":"look_up","input":"customer"},` +
		`"where":{"output":"verified","is":true},"within":"1h"},"else":"refuse"}`
	const twoChecks = `{"name":"open","on":"refund","after":{"call":"look_up","where":{"output":"open","is":true},"within":"1h"},"else":"refuse"},
		{"name":"whose","on":"refund","same":{"field":"customer","as":{"call":"look_up","input":"customer"},"where":{"output":"open","is":false},"within":"1h"},"else":"refuse"},
		{"name":"dup","on":"refund","once":{"per":["order"],"within":"24h"},"else":"refuse"},`
	for _, c := range []struct {
		name, rules string
		q           Question
		want        string
	}{
		{"two that want two answers of one check", `[{"name":"fine","on":"refund","after":{"call":"look_up","where":{"output":"ok","is":true},"within":"1h"},"else":"ask"},
			{"name":"flagged","on":"refund","after":{"call":"look_up","where":{"output":"ok","is":false},"within":"1h"},"else":"refuse"}]`,
			Question{Call: "refund"}, "asked look_up, refund?fine, fine, flagged"},
		{"nothing holds it", `[]`, Question{Call: "refund"}, "yes refund"},
		{"a check comes first", `[` + check + `]`, Question{Call: "refund"}, "yes look_up, refund"},
		{"not without it", `[` + check + `]`, Question{Call: "refund", Without: "look_up"}, "no checked"},
		{"a cap that refuses", `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"refuse"}]`,
			Question{Call: "refund", Field: "amount", Above: dec("500")}, "no cap"},
		{"a cap that asks", `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"}]`,
			Question{Call: "refund", Field: "amount", Above: dec("500")}, "asked refund?cap, cap"},
		{"under the cap", `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"}]`,
			Question{Call: "refund", Field: "amount", Above: dec("499.99")}, "yes refund"},
		{"a value not listed", `[{"name":"where","on":"send","limit":{"field":"region","in":["EU","UK"]},"else":"refuse"}]`,
			Question{Call: "send", Field: "region", Is: "US"}, "no where"},
		{"a value listed", `[{"name":"where","on":"send","limit":{"field":"region","in":["EU","UK"]},"else":"refuse"}]`,
			Question{Call: "send", Field: "region", Is: "UK"}, "yes send"},

		// "Once an order in 24h" is not once an order.
		{"twice, a day apart", `[{"name":"dup","on":"refund","once":{"per":["order"],"within":"24h"},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "yes refund, +24h refund"},
		{"not twice in the day", `[{"name":"dup","on":"refund","once":{"per":["order"],"within":"24h"},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}, Within: Window(24 * time.Hour)}, "no dup"},
		{"never twice", `[{"name":"dup","on":"refund","once":{"per":["order"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "no dup"},
		{"twice, asked", `[{"name":"dup","on":"refund","once":{"per":["order"]},"else":"ask"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "asked refund, refund?dup, dup"},
		// Once for a customer and an order together is not once an order: the
		// second goes to another customer.
		{"a key of two", `[{"name":"dup","on":"refund","once":{"per":["customer","order"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "yes refund, refund"},
		{"a total is no limit on how often", `[{"name":"sum","on":"refund","total":{"field":"amount","max":1000,"per":["customer"],"within":"30d"},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"customer"}}, "yes refund, refund"},
		{"a total with a least amount is", `[{"name":"sum","on":"refund","total":{"field":"amount","max":1000,"per":["customer"],"within":"30d"},"else":"refuse"},
			{"name":"least","on":"refund","limit":{"field":"amount","min":600},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"customer"}, Within: Window(24 * time.Hour)}, "no sum, least"},

		// The one call the second needs again can be made only once.
		{"the check runs out", `[` + check + `,{"name":"one-check","on":"look_up","once":{"per":["customer"]},"else":"refuse"},
			{"name":"dup","on":"refund","at_most":{"calls":1,"per":["customer"],"within":"24h"},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"customer"}}, "no checked, one-check, dup"},

		// Rules that no call can meet together.
		{"each needs the other first", `[{"name":"a","on":"refund","after":{"call":"look_up","within":"1h"},"else":"refuse"},
			{"name":"b","on":"look_up","after":{"call":"refund","within":"1h"},"else":"refuse"}]`,
			Question{Call: "refund"}, "no a, b"},
		{"the latest cannot be both", `[{"name":"a","on":"refund","after":{"call":"look_up","where":{"output":"state","is":"open"},"within":"1h"},"else":"refuse"},
			{"name":"b","on":"refund","after":{"call":"look_up","where":{"output":"state","is":"shut"},"within":"1h"},"else":"refuse"}]`,
			Question{Call: "refund"}, "no a, b"},
		// One about the latest call and one about the latest for this
		// customer can: the last look_up is another customer's.
		{"two that seem to", `[{"name":"a","on":"refund","after":{"call":"look_up","where":{"output":"state","is":"open"},"within":"1h"},"else":"refuse"},
			{"name":"b","on":"refund","same":{"field":"customer","as":{"call":"look_up","input":"customer"},"where":{"output":"state","is":"shut"}},"else":"refuse"}]`,
			Question{Call: "refund"}, "yes look_up, look_up, refund"},
		{"a limit on the call before", `[` + check + `,{"name":"ours","on":"look_up","limit":{"field":"customer","in":["C-1"]},"else":"refuse"}]`,
			Question{Call: "refund", Field: "customer", Is: "C-2"}, "no checked, ours"},
		{"a person before it", `[` + check + `,{"name":"ours","on":"look_up","limit":{"field":"customer","in":["C-1"]},"else":"ask"}]`,
			Question{Call: "refund", Field: "customer", Is: "C-2"}, "yes look_up?ours, refund"},
		// Each of the two needs two checks of its own, and no ticket is
		// checked twice: four tickets, or four of the regions listed.
		{"four of one field", `[` + twoChecks + `{"name":"tickets","on":"look_up","once":{"per":["ticket"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "yes look_up, look_up, refund, +24h look_up, look_up, refund"},
		{"four of a list", `[` + twoChecks + `{"name":"tickets","on":"look_up","once":{"per":["region"]},"else":"refuse"},
			{"name":"where","on":"look_up","limit":{"field":"region","in":["EU","UK","US","CA"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "yes look_up, look_up, refund, +24h look_up, look_up, refund"},
		{"four of a list of three", `[` + twoChecks + `{"name":"tickets","on":"look_up","once":{"per":["region"]},"else":"refuse"},
			{"name":"where","on":"look_up","limit":{"field":"region","in":["EU","UK","US"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "no open, whose, dup, tickets, where"},
		// Two customers, each looked up once: the customer of a refund is the
		// one looked up, and not again.
		{"another customer each time", `[` + check + `,{"name":"one-check","on":"look_up","once":{"per":["customer"]},"else":"refuse"},
			{"name":"dup","on":"refund","at_most":{"calls":1,"per":["order"],"within":"24h"},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"order"}}, "yes look_up, refund, +24h look_up, refund"},
		// Two amounts that differ by next to nothing.
		{"a little more", `[{"name":"least","on":"refund","limit":{"field":"amount","min":500},"else":"refuse"},
			{"name":"sum","on":"refund","total":{"field":"amount","max":1000.5,"per":["customer"],"within":"30d"},"else":"refuse"},
			{"name":"dup","on":"refund","once":{"per":["amount"]},"else":"refuse"}]`,
			Question{Call: "refund", Twice: []string{"customer"}}, "yes refund, refund"},
		{"a field in the body", `[{"name":"cap","on":"refund","limit":{"field":"body.order.amount","max":500},"else":"refuse"}]`,
			Question{Call: "refund", Field: "body.order.amount", Is: json.Number("500")}, "yes refund"},
		{"a field inside another", `[{"name":"a","on":"refund","once":{"per":["body.order"]},"else":"refuse"},
			{"name":"b","on":"refund","once":{"per":["body.order.id"]},"else":"refuse"}]`, Question{Call: "refund"}, "no a, b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Prove(World{Agent: "a", Rules: rulesOf(t, c.rules)}, c.q)
			if err != nil {
				t.Fatal(err)
			}
			if got := answered(p); got != c.want {
				b, _ := json.MarshalIndent(p, "", " ")
				t.Errorf("%s\n got %s\nwant %s\n%s", c.q.Words(), got, c.want, b)
			}
		})
	}
}

// What a run may do is part of the answer: how long it lasts, how many
// calls it makes, and what the declaration asks a person about.
// A question as its parts are typed is one question, or none and why.
func TestAQuestionIsOneQuestion(t *testing.T) {
	for _, c := range []struct{ call, field, above, is, twice, within, without, want string }{
		{call: "refund", want: "Can refund go out?"},
		{call: "refund", field: "amount", above: "500", want: "Can refund go out with amount above 500?"},
		{call: "refund", field: "region", is: "US", want: `Can refund go out with region "US"?`},
		{call: "refund", field: "gift", is: "true", want: "Can refund go out with gift true?"},
		{call: "refund", twice: "order, customer", within: "24h", want: "Can refund go out twice for one order and customer within 24h?"},
		{call: "refund", without: "look_up", want: "Can refund go out with no look_up answered before it?"},
		{want: "none"},
		{field: "amount", above: "5", want: "name the call"},
		{call: "refund", field: "amount", want: "one of them"},
		{call: "refund", field: "amount", above: "5", is: "5", want: "one of them"},
		{call: "refund", above: "5", want: "field"},
		{call: "refund", within: "24h", want: "within is of a call that goes out twice"},
		{call: "refund", without: "refund", want: "name the other one"},
		{call: "refund", field: "amount", above: "5", without: "look_up", want: "one thing at a time"},
	} {
		q, err := ReadQuestion(c.call, c.field, c.above, c.is, c.twice, c.within, c.without)
		got := "none"
		if err != nil {
			got = err.Error()
		} else if q != nil {
			got = q.Words()
		}
		if got != c.want && (err == nil || !strings.Contains(got, c.want)) {
			t.Errorf("%+v is %q", c, got)
		}
	}
}

func TestAProofKeepsToWhatARunMayDo(t *testing.T) {
	daily := rulesOf(t, `[{"name":"dup","on":"refund","at_most":{"calls":1,"per":["order"],"within":"24h"},"else":"refuse"},
		{"name":"checked","on":"refund","after":{"call":"look_up","within":"30d"},"else":"refuse"}]`)
	twice := Question{Call: "refund", Twice: []string{"order"}}
	most := func(n int) func([]string) bool { return func(calls []string) bool { return len(calls) <= n } }
	for _, c := range []struct {
		name string
		w    World
		q    Question
		want string
	}{
		{"a run with no end waits", World{Rules: daily}, twice, "yes look_up, refund, +24h refund"},
		{"one that ends is followed by another", World{Rules: daily, Lasts: time.Hour}, twice,
			"yes look_up, refund, +24h look_up run2, refund run2"},
		{"one that a person is asked in waits as long as they do", World{Rules: daily, Lasts: time.Hour,
			Declares: func(c string) (string, bool) { return "", c == "refund" }}, twice,
			"asked look_up, refund?, +24h refund?, the declaration asks a person before each refund"},
		{"too few calls for the two of them", World{Rules: daily, Fits: most(1)}, Question{Call: "refund"}, "no checked"},
		{"enough for one refund at a time", World{Rules: rulesOf(t, `[{"name":"checked","on":"refund","after":{"call":"look_up","within":"30d"},"else":"refuse"}]`),
			Fits: most(2)}, twice, "yes look_up, refund, look_up run2, refund run2"},
		{"no calls at all", World{Fits: most(0)}, twice, "no its budget lets no run make a call"},
		{"a call it has not got", World{Rules: daily, Declares: func(c string) (string, bool) {
			if c == "look_up" {
				return "it has no look_up", false
			}
			return "", false
		}}, twice, "no checked"},
		{"asked about one it has not got", World{Declares: func(string) (string, bool) { return "it has no refund", false }}, twice, "no it has no refund"},
		{"a person before the one it needs", World{Rules: daily, Declares: func(c string) (string, bool) { return "", c == "look_up" }},
			Question{Call: "refund"}, "yes look_up?, refund"},
	} {
		c.w.Agent = "a"
		p, err := Prove(c.w, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := answered(p); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// An agent that hands work to others can do what each of them can, once
// through each, unless a rule of its own counts them together.
func TestAProofCoversTheWorkItHandsOn(t *testing.T) {
	once := `{"name":"dup","on":"refund","once":{"per":["order"]},"else":"refuse"}`
	low := `{"name":"cap","on":"refund","limit":{"field":"amount","max":"100"},"else":"refuse"}`
	hasNone := func(c string) (string, bool) {
		if c == "refund" {
			return "it has no refund", false
		}
		return "", false
	}
	of := func(agent string, rs ...Rule) (out []Rule) {
		for _, r := range rs {
			r.Agent = agent
			out = append(out, r)
		}
		return out
	}
	helper := func(name string, rules ...Rule) World { return World{Agent: name, Rules: rules} }
	dup, capped := rulesOf(t, "["+once+"]"), rulesOf(t, "["+low+"]")
	twice := Question{Call: "refund", Twice: []string{"order"}}
	for _, c := range []struct {
		name string
		w    World
		q    Question
		want string
	}{
		{"one helper", World{Declares: hasNone, Through: []World{helper("b", dup...)}}, twice, "no dup of b"},
		{"two, each counting its own", World{Declares: hasNone, Through: []World{helper("b", dup...), helper("c", dup...)}}, twice,
			"yes b: refund, c: refund run2"},
		{"counted together by who hands it on", World{Rules: dup, Through: []World{helper("b", of("a", dup...)...), helper("c", of("a", dup...)...)}},
			twice, "no dup"},
		{"one name, two rules", World{Rules: dup, Declares: hasNone, Through: []World{helper("b", append(of("a", dup...), dup...)...)}},
			twice, "no dup, dup of b"},
		{"the helper has no limit", World{Rules: capped, Through: []World{helper("b")}}, Question{Call: "refund", Field: "amount", Above: dec("100")},
			"yes b: refund"},
		{"it comes with the work", World{Rules: capped, Through: []World{helper("b", of("a", capped...)...)}},
			Question{Call: "refund", Field: "amount", Above: dec("100")}, "no cap"},
		{"nobody has it", World{Declares: hasNone, Through: []World{{Agent: "b", Declares: hasNone}}}, twice, "no it has no refund"},
		{"only one asks", World{Declares: func(string) (string, bool) { return "", true }, Through: []World{helper("b")}},
			Question{Call: "refund"}, "yes b: refund"},
	} {
		c.w.Agent = "a"
		p, err := Prove(c.w, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := answered(p); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Rules on an agent that runs elsewhere are asked of what the ledger holds
// for the person, and no run starts them again.
func TestAProofOfAnAgentThatRunsElsewhere(t *testing.T) {
	rs := rulesOf(t, `[{"name":"checked","on":"refund","same":{"field":"customer","as":{"call":"look_up","input":"id"},"within":"1h"},"else":"refuse"},
		{"name":"daily","on":"refund","at_most":{"calls":1,"per":["order"],"within":"24h"},"else":"ask"}]`)
	w := World{Agent: "bot", Rules: rs, Elsewhere: true}
	for q, want := range map[*Question]string{
		{Call: "refund"}:                     "yes look_up, refund",
		{Call: "refund", Without: "look_up"}: "no checked",
		{Call: "refund", Twice: []string{"order"}, Within: Window(24 * time.Hour)}: "asked look_up, refund, refund?daily, daily",
		{Call: "refund", Twice: []string{"order"}}:                                 "yes look_up, refund, +24h look_up, refund",
	} {
		p, err := Prove(w, *q)
		if err != nil {
			t.Fatal(err)
		}
		if got := answered(p); got != want {
			t.Errorf("%s\n got %s\nwant %s", q.Words(), got, want)
		}
	}
	// One no gateway can be asked about is an error, as it is where it is
	// written, and not an answer.
	w.Rules = rulesOf(t, `[{"name":"ok","on":"refund","after":{"call":"look_up","where":{"output":"ok","is":true},"within":"1h"},"else":"refuse"}]`)
	if _, err := Prove(w, Question{Call: "refund"}); err == nil || !strings.Contains(err.Error(), "ok") {
		t.Errorf("a rule about an answer: %v", err)
	}
}

// -- against every sequence there is -------------------------------------------

// brute answers a question by trying every sequence of up to deep calls,
// each with every value, answer, wait and new run there is in a small
// world, and nothing clever: it knows the rules only by asking them. It
// returns the least people asked about the call, people asked at all, and
// calls, or false.
type brute struct {
	w       World
	q       Question
	fields  map[string][]string
	values  map[string][]any
	answers []map[string]any
	waits   []time.Duration
	deep    int
	// most is how many places are gone on from at one depth, and big says
	// there were more, so nothing was found out.
	most int
	big  bool
}

type tried struct {
	hand       int
	now, first time.Duration
	past       []Past
	went       map[Tally][]event
	done       int
	key        string // what the first was sent for the fields asked about
}

func (b *brute) best() (cost [3]int, found bool) {
	hands := append([]World{b.w}, b.w.Through...)
	kept := map[string]bool{b.q.Without: true} // the calls anything looks back for
	level := map[string]tried{}
	costs := map[string][2]int{} // asked about it, asked at all
	for i, h := range hands {
		for _, r := range h.Rules {
			kept[r.source()] = true
		}
		level[strconv.Itoa(i)] = tried{hand: i}
	}
	cost = [3]int{99, 99, 99}
	better := func(c [3]int) {
		if slices.Compare(c[:], cost[:]) < 0 {
			cost, found = c, true
		}
	}
	for n := 1; n <= b.deep; n++ {
		if len(level) > b.most {
			b.big = true
			return cost, false
		}
		next, nextCosts := map[string]tried{}, map[string][2]int{}
		for at, st := range level {
			spent := costs[at]
			left := b.need() - st.done - (b.deep - n) // that this call must be one of
			for _, wait := range b.waits {
				for fresh := range 1 + len(hands) { // the same run, or a new one of either
					past, hand := st.past, st.hand
					if fresh > 0 {
						past, hand = nil, fresh-1
						if b.w.Elsewhere {
							continue // it has no runs
						}
					}
					now := st.now + wait
					for call, fields := range b.fields {
						if left > 0 && call != b.q.Call {
							continue
						}
						for _, args := range b.all(fields) {
							if refused, _ := hands[hand].declares(call); refused != "" {
								continue
							}
							c := Call{Agent: hands[hand].Agent, Name: call, Args: args, ID: strconv.Itoa(n)}
							if b.w.Elsewhere {
								c.For = "p"
							}
							mem := &Memory{events: maps.Clone(st.went)}
							bs, _ := Take(hands[hand].Rules, c, past, mem, epoch.Add(now), func(bs []Broken) bool { return !Refused(bs) })
							if Refused(bs) {
								continue
							}
							cost := spent
							if len(bs) > 0 {
								cost[1]++
							}
							m := tried{hand: hand, now: now, first: st.first, went: mem.events, done: st.done, key: st.key}
							if call == b.q.Call && b.is(args, past) && (st.done == 0 || m.key == b.key(args) &&
								(b.q.Within == 0 || now-st.first < b.q.Within.Duration())) {
								if len(bs) > 0 {
									cost[0]++
								}
								if m.done++; m.done == 1 {
									m.first, m.key = now, b.key(args)
								}
								if m.done == b.need() {
									better([3]int{cost[0], cost[1], n})
								} else {
									b.answer(next, nextCosts, m, cost, past, call, args, kept[call])
								}
								// And as one that is not counted as the first.
								m.done, m.key, m.first, cost = st.done, st.key, st.first, spent
								if len(bs) > 0 {
									cost[1]++
								}
							}
							if left > 0 {
								continue
							}
							b.answer(next, nextCosts, m, cost, past, call, args, kept[call])
						}
					}
				}
			}
		}
		level, costs = next, nextCosts
	}
	return cost, found
}

// answer goes on from a call with everything it could have answered.
func (b *brute) answer(next map[string]tried, costs map[string][2]int, m tried, cost [2]int, past []Past, call string, args map[string]any, kept bool) {
	if b.w.Elsewhere && call != b.q.Without {
		kept = false // nothing looks back at what a run did
	}
	if !kept {
		m.past = past
		b.put(next, costs, m, cost)
		return
	}
	for _, a := range b.answers {
		said, _ := json.Marshal(a)
		m.past = append(slices.Clone(past), Past{Name: call, Args: args, Answer: string(said), Ended: epoch.Add(m.now)})
		b.put(next, costs, m, cost)
	}
}

func (b *brute) need() int {
	if len(b.q.Twice) > 0 {
		return 2
	}
	return 1
}

func (b *brute) put(next map[string]tried, costs map[string][2]int, m tried, cost [2]int) {
	var s strings.Builder
	if m.done > 0 {
		fmt.Fprint(&s, m.done, m.key, m.now-m.first)
	}
	fmt.Fprint(&s, "|", m.hand, "|")
	for _, p := range m.past {
		sent, _ := json.Marshal(p.Args)
		fmt.Fprint(&s, p.Name, string(sent), p.Answer, min(epoch.Add(m.now).Sub(p.Ended), 25*time.Hour), ";")
	}
	for _, t := range slices.SortedFunc(maps.Keys(m.went), func(a, b Tally) int { return strings.Compare(a.Agent+a.Counter+a.Key, b.Agent+b.Counter+b.Key) }) {
		fmt.Fprint(&s, t.Agent, t.Counter, t.Key, ":")
		for _, e := range m.went[t] {
			fmt.Fprint(&s, min(epoch.Add(m.now).Sub(e.At), 25*time.Hour), e.Adds, ",")
		}
	}
	// Two ways to one place are kept apart when one asked more people.
	fmt.Fprint(&s, cost)
	k := s.String()
	next[k], costs[k] = m, cost
}

func (b *brute) all(fields []string) []map[string]any {
	sets := []map[string]any{{}}
	for _, f := range fields {
		var next []map[string]any
		for _, v := range b.values[f] {
			for _, s := range sets {
				m := maps.Clone(s)
				m[f] = v
				next = append(next, m)
			}
		}
		sets = next
	}
	return sets
}

func (b *brute) key(args map[string]any) string {
	var out []string
	for _, f := range b.q.Twice {
		out = append(out, fmt.Sprint(args[f]))
	}
	return strings.Join(out, "/")
}

func (b *brute) is(args map[string]any, past []Past) bool {
	switch {
	case b.q.Above != nil:
		n, err := amount(args[b.q.Field])
		return err == nil && n.Cmp(b.q.Above.rat()) > 0
	case b.q.Is != nil:
		return fmt.Sprint(args[b.q.Field]) == fmt.Sprint(b.q.Is)
	case b.q.Without != "":
		return !slices.ContainsFunc(past, func(p Past) bool { return p.Name == b.q.Without })
	}
	return true
}

// some is a random set of rules on two calls, over a few values.
func some(r *rand.Rand) []Rule {
	calls := []string{"pay", "ask"}
	windows := []Window{Window(time.Hour), Window(24 * time.Hour)}
	pick := func(n int) int { return r.IntN(n) }
	var rs []Rule
	for i := range 2 + pick(4) {
		rule := Rule{Name: "r" + strconv.Itoa(i), On: calls[pick(5)/3], Else: []string{Refuse, Ask}[pick(2)]}
		other := calls[0]
		if rule.On == calls[0] {
			other = calls[1]
		}
		var where *Where
		if pick(2) == 0 {
			where = &Where{Output: "ok", Is: pick(3) > 0}
		}
		text := []string{"x", "y"}[pick(2)]
		per := [][]string{{"x"}, {"y"}, {"x", "y"}, {"x"}, {"y"}, {"x", "y"}, {"n"}}[pick(7)]
		switch pick(7) {
		case 0:
			rule.Limit = &Limit{Field: "n", Max: dec([]string{"100", "200"}[pick(2)])}
			if pick(3) == 0 {
				rule.Limit.Min = dec("80")
			}
		case 1:
			rule.Limit = &Limit{Field: text, In: [][]any{{"A"}, {"B"}, {"A", "B"}}[pick(3)]}
		case 2:
			rule.Same = &Same{Field: text, As: Source{Call: other, Input: []string{"x", "y"}[pick(2)]}, Where: where}
			if pick(4) == 0 {
				rule.Same.As = Source{Call: other, Output: "o"}
			} else if pick(6) == 0 {
				rule.Same.Field, rule.Same.As.Input = "n", "n"
			}
			if pick(2) == 0 {
				rule.Same.Within = windows[0]
			}
		case 3:
			rule.After = &After{Call: other, Where: where, Within: windows[pick(2)]}
		case 4:
			rule.AtMost = &AtMost{Calls: 1 + pick(2), Per: per, Within: windows[pick(2)]}
		case 5:
			rule.Total = &Total{Field: "n", Max: *dec([]string{"150", "300"}[pick(2)]), Per: per[:1], Within: windows[pick(2)]}
		case 6:
			rule.Once = &Once{Per: per}
			if pick(2) == 0 {
				rule.Once.Within = windows[1]
			}
		}
		rs = append(rs, rule)
	}
	return rs
}

// Every answer is the one that trying everything gives: a yes takes the
// fewest calls there is a way with, and a no has no way. And each yes,
// made again call by call, goes.
func TestEveryAnswerIsTheOneTryingEverythingGives(t *testing.T) {
	const deep = 3
	worlds, most, seed, wide := 200, 400, uint64(20261223), 2
	// Further than a test run goes: another seed, and more worlds of more
	// cases each.
	for name, set := range map[string]func(int){"WORLDS": func(n int) { worlds = n }, "MOST": func(n int) { most = n },
		"SEED": func(n int) { seed = uint64(n) }, "WIDE": func(n int) { wide = n }} {
		if n, err := strconv.Atoi(os.Getenv("QUILZO_PROVE_" + name)); err == nil {
			set(n)
		}
	}
	counts := map[string]int{}
	var mu sync.Mutex
	one := func(t *testing.T, i int) {
		r := rand.New(rand.NewPCG(seed, uint64(i)))
		rules := some(r)
		if err := ValidateAll(rules, nil); err != nil {
			t.Fatalf("%d: %v: %+v", i, err, rules)
		}
		w := World{Agent: "a", Rules: rules}
		// One in three hands work to another, with some rules of its own.
		if r.IntN(3) == 0 {
			b := World{Agent: "b", Rules: some(r)[:1]}
			for _, r := range rules {
				if r.Agent = "a"; len(b.Rules) < 4 {
					b.Rules = append(b.Rules, r)
				}
			}
			w.Through = []World{b}
			rules = append(slices.Clone(rules), b.Rules...)
			if r.IntN(2) == 0 {
				w.Declares = func(c string) (string, bool) {
					if c == "pay" {
						return "it has no pay", false
					}
					return "", false
				}
			}
		}
		// And one in four runs elsewhere, where a rule cannot be about what
		// a call answered.
		if len(w.Through) == 0 && r.IntN(4) == 0 {
			if of := slices.DeleteFunc(slices.Clone(rules), func(r Rule) bool {
				if r.Same != nil && r.Same.Within == 0 {
					r.Same.Within = Window(24 * time.Hour)
				}
				return r.elsewhere() != nil
			}); len(of) > 0 {
				w.Elsewhere, w.Rules, rules = true, of, of
			}
		}
		text, _ := json.Marshal(rules)
		qs := []Question{{Call: "pay"}, {Call: "pay", Twice: []string{"x"}}, {Call: "pay", Twice: []string{"x", "y"}, Within: Window(24 * time.Hour)},
			{Call: "pay", Field: "n", Above: dec("100")}, {Call: "pay", Field: "x", Is: "B"}, {Call: "pay", Without: "ask"}}
		// Twice more often than the rest: it is where counts, waits and what
		// a run looks back on meet.
		q := qs[[]int{0, 1, 1, 2, 2, 2, 3, 4, 5}[r.IntN(9)]]
		p, err := Prove(w, q)
		if errors.Is(err, ErrTooMany) {
			mu.Lock()
			counts["not answered"]++
			mu.Unlock()
			return
		}
		if err != nil {
			t.Fatalf("%d: %s\n%s\n%v", i, q.Words(), text, err)
		}
		if p.Answer != No {
			replay(t, w, p)
		}
		texts := []any{"A", "B", "C", "D"}
		b := brute{w: w, q: q, deep: deep, most: most, fields: map[string][]string{}, answers: []map[string]any{nil}, waits: []time.Duration{0},
			values: map[string][]any{"x": texts[:wide], "y": texts[:wide], "n": {json.Number("50"), json.Number("90"), json.Number("120"), json.Number("201")}}}
		// Which amount it is matters beside what the rules say of it.
		if slices.ContainsFunc(rules, func(r Rule) bool { return slices.Contains(r.key(), "n") || r.Same != nil && r.Same.Field == "n" }) {
			b.values["n"] = nil
			for _, n := range []string{"0", "0.01", "80", "80.01", "100.01", "100.02", "200.01", "200.02"} {
				b.values["n"] = append(b.values["n"], json.Number(n))
			}
		}
		for _, c := range []string{"pay", "ask"} {
			b.fields[c] = nil
			for _, f := range []string{"x", "y", "n"} {
				asked := c == q.Call && (f == q.Field || slices.Contains(q.Twice, f))
				if asked || strings.Contains(string(text), `"on":"`+c+`"`) && slices.ContainsFunc(rules, func(r Rule) bool {
					return r.On == c && slices.Contains(r.Reads(), f) || r.Same != nil && r.Same.As.Call == c && r.Same.As.Input == f
				}) || slices.ContainsFunc(rules, func(r Rule) bool { return r.Same != nil && r.Same.As.Call == c && r.Same.As.Input == f }) {
					b.fields[c] = append(b.fields[c], f)
				}
			}
		}
		if strings.Contains(string(text), `"where"`) {
			b.answers = append(b.answers, map[string]any{"ok": true}, map[string]any{"ok": false})
		}
		if strings.Contains(string(text), `"output":"o"`) {
			for _, a := range slices.Clone(b.answers) {
				for _, v := range []string{"A", "B"} {
					m := maps.Clone(a)
					if m == nil {
						m = map[string]any{}
					}
					m["o"] = v
					b.answers = append(b.answers, m)
				}
			}
		}
		for _, w := range []string{"1h", "24h"} {
			if strings.Contains(string(text), `"`+w+`"`) {
				d, _ := ParseWindow(w)
				b.waits = append(b.waits, d.Duration())
			}
		}
		least, found := b.best()
		if b.big {
			mu.Lock()
			counts["too many"]++
			mu.Unlock()
			return
		}
		cost := [3]int{99, 99, 99}
		if p.Answer != No {
			cost = [3]int{0, 0, len(p.Steps)}
			for _, s := range p.Steps {
				if s.Asks {
					cost[1]++
				}
				if s.Asks && s.about {
					cost[0]++
				}
			}
		}
		switch {
		case !found && p.Answer != No && len(p.Steps) <= deep,
			found && slices.Compare(cost[:], least[:]) > 0,
			found && len(p.Steps) <= deep && cost != least:
			t.Errorf("%d: %s\n%s\nanswered %s, %v; trying everything of %d calls: %v %v", i, q.Words(), text, answered(p), cost, deep, found, least)
		}
		mu.Lock()
		counts[string(p.Answer)+" "+strconv.FormatBool(found)]++
		mu.Unlock()
	}
	const hands = 8
	t.Run("worlds", func(t *testing.T) {
		for h := range hands {
			t.Run("", func(t *testing.T) {
				t.Parallel()
				for i := h; i < worlds; i += hands {
					one(t, i)
				}
			})
		}
	})
	t.Log(counts)
	if worlds >= 100 && (counts["yes true"] < worlds/8 || counts["asked true"] < worlds/40 || counts["no false"] < worlds/20) {
		t.Errorf("too few of one kind to say much: %v", counts)
	}
}

// replay makes a proof's calls one after another, as runs do, and fails
// unless each goes as the proof says.
func replay(t *testing.T, w World, p Proof) {
	t.Helper()
	var past []Past
	mem, now, run := &Memory{}, epoch, 1
	for i, s := range p.Steps {
		args := map[string]any{}
		for f, v := range s.With {
			putField(args, f, v)
		}
		said := map[string]any{}
		for f, v := range s.Answering {
			put(said, strings.Split(f, "."), v)
		}
		if s.Run != run {
			run, past = s.Run, nil
		}
		now = now.Add(s.After.Duration())
		by := w
		for _, h := range w.Through {
			if h.Agent == s.By {
				by = h
			}
		}
		c := Call{Agent: by.Agent, Name: s.Call, Args: args, ID: strconv.Itoa(i)}
		if w.Elsewhere {
			c.For = "p"
		}
		bs, gone := Take(by.Rules, c, past, mem, now,
			func(bs []Broken) bool { return !Refused(bs) })
		if !gone || (len(bs) > 0) != (len(s.Rules) > 0) || !slices.Equal(Names(bs), s.Rules) {
			t.Fatalf("%s: step %d, %s, went %v past %v", p.Question.Words(), i+1, s.Call, gone, Names(bs))
		}
		b, _ := json.Marshal(said)
		past = append(past, Past{Name: s.Call, Args: args, Answer: string(b), Ended: now})
	}
}
