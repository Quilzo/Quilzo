// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// asked is a gateway's question about a call for a person.
func asked(t *testing.T, name, args, person, id string) Call {
	t.Helper()
	c := call(t, name, args)
	c.Agent, c.For, c.ID = "ai-system/helpdesk", person, id
	return c
}

// lets asks a rule set of one call as it goes, in either ledger, and says
// what it does not meet.
func lets(rs []Rule, c Call, l Ledger, at time.Time) string {
	bs, gone := Take(rs, c, nil, l, at, func(bs []Broken) bool { return len(bs) == 0 })
	if gone != (len(bs) == 0) {
		return fmt.Sprintf("gone %v with %s", gone, said(bs))
	}
	return said(bs)
}

// A rule that looks back holds for an agent that runs elsewhere by what was
// let through for the same person: the same customer, spelled the same,
// within the time, and one looked up for somebody else is not theirs.
func TestLookingBackForTheSamePerson(t *testing.T) {
	rs := rules(t, `[{"name":"whose","on":"refund","else":"refuse",
	  "same":{"field":"customer_id","as":{"call":"look_up","input":"id"},"within":"1h"}}]`)
	for name, l := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			refund := func(args, person, id string, at time.Time) string {
				return lets(rs, asked(t, "refund", args, person, id), l, at)
			}
			none := `refuse: the rule whose (refund: customer_id is what look_up was sent as id, within 1h, earlier for the same person, or it is refused) `
			if got := refund(`{"customer_id":"C-7"}`, "alice", "1", now); !strings.HasPrefix(got, none) ||
				!strings.HasSuffix(got, "no look_up was let through for this person, for this customer_id, within 1h") {
				t.Fatalf("nothing before it: %s", got)
			}
			if got := lets(rs, asked(t, "look_up", `{"id":"C-7"}`, "alice", "2"), l, now); got != "" {
				t.Fatalf("the look-up: %s", got)
			}
			for _, c := range []struct {
				args, person string
				after        time.Duration
				ok           bool
			}{
				{`{"customer_id":"C-7"}`, "alice", time.Minute, true},
				{`{"customer_id":"C-7"}`, "bob", time.Minute, false},
				{`{"customer_id":"C-8"}`, "alice", time.Minute, false},
				{`{"customer_id":"c-7"}`, "alice", time.Minute, false},
				{`{"customer_id":" C-7"}`, "alice", time.Minute, false},
				{`{"customer_id":7}`, "alice", time.Minute, false},
				{`{"customer_id":""}`, "alice", time.Minute, false},
				{`{}`, "alice", time.Minute, false},
				{`{"customer_id":"C-7"}`, "alice", 59 * time.Minute, true},
				{`{"customer_id":"C-7"}`, "alice", time.Hour, false},
			} {
				if got := refund(c.args, c.person, "3", now.Add(c.after)); (got == "") != c.ok {
					t.Errorf("%s for %s after %s: %q", c.args, c.person, c.after, got)
				}
			}
			// Nobody is nobody, looked up or not.
			if got := lets(rs, asked(t, "look_up", `{"id":""}`, "alice", "6"), l, now); got != "" {
				t.Fatal(got)
			}
			if got := refund(`{"customer_id":""}`, "alice", "7", now); !strings.HasSuffix(got, "cannot be read: customer_id is empty") {
				t.Errorf("no customer, after no customer was looked up: %q", got)
			}
			// A refund is not a look-up: asking twice is not looking up once.
			if got := refund(`{"customer_id":"C-9"}`, "alice", "4", now); got == "" {
				t.Error("a customer nobody looked up")
			}
			if got := refund(`{"customer_id":"C-9"}`, "alice", "5", now); got == "" {
				t.Error("a refused refund let the next one through")
			}
		})
	}
}

// A number is the one it is, and one a gateway sent as text is text.
func TestLookingBackForANumber(t *testing.T) {
	rs := rules(t, `[{"name":"whose","on":"refund","else":"refuse",
	  "same":{"field":"account","as":{"call":"look_up","input":"account"},"within":"1h"}}]`)
	l := &Memory{}
	exact := func(name, account, id string) Call {
		c := asked(t, name, `{}`, "alice", id)
		c.Args["account"] = json.Number(account)
		return c
	}
	if got := lets(rs, exact("look_up", "123456789012345678", "1"), l, now); got != "" {
		t.Fatal(got)
	}
	if got := lets(rs, exact("refund", "123456789012345678", "2"), l, now); got != "" {
		t.Errorf("the account looked up: %s", got)
	}
	if got := lets(rs, exact("refund", "123456789012345679", "3"), l, now); got == "" {
		t.Error("the account next to it")
	}
	if got := lets(rs, asked(t, "refund", `{"account":"123456789012345678"}`, "alice", "4"), l, now); got == "" {
		t.Error("its digits as text")
	}
}

// After another call, for the same person and within the time, whatever it
// was sent.
func TestAfterAnotherForTheSamePerson(t *testing.T) {
	rs := rules(t, `[{"name":"first","on":"refund","else":"ask","after":{"call":"find_invoice","within":"30m"}}]`)
	for name, l := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			refund := func(person, id string, at time.Time) string {
				return lets(rs, asked(t, "refund", `{}`, person, id), l, at)
			}
			if got := refund("alice", "1", now); !strings.HasPrefix(got, "ask: the rule first (refund: only after find_invoice, within 30m, earlier for the same person, or a person decides) ") ||
				!strings.HasSuffix(got, "no find_invoice was let through for this person within 30m") {
				t.Fatalf("nothing before it: %s", got)
			}
			if got := lets(rs, asked(t, "find_invoice", `{"number":[1,2]}`, "alice", "2"), l, now); got != "" {
				t.Fatal(got)
			}
			if got := refund("alice", "3", now.Add(29*time.Minute)); got != "" {
				t.Errorf("after it: %s", got)
			}
			if got := refund("bob", "4", now.Add(time.Minute)); got == "" {
				t.Error("after somebody else's")
			}
			if got := refund("alice", "5", now.Add(30*time.Minute)); got == "" {
				t.Error("too long after it")
			}
		})
	}
}

// Asking what would be said writes nothing, a call that is refused is not
// one that was let through, and in a run here nothing is written for a rule
// that looks back, which has the run to look in.
func TestWhatIsWrittenForLookingBack(t *testing.T) {
	rs := rules(t, `[
	  {"name":"cap","on":"look_up","else":"refuse","limit":{"field":"n","max":5}},
	  {"name":"whose","on":"refund","else":"refuse","same":{"field":"id","as":{"call":"look_up","input":"id"},"within":"1h"}}]`)
	for name, l := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			refund := asked(t, "refund", `{"id":"C-7"}`, "alice", "9")
			look := asked(t, "look_up", `{"id":"C-7","n":1}`, "alice", "1")
			if bs := Check(rs, look, nil, l, now); len(bs) != 0 {
				t.Fatal(bs)
			}
			if got := lets(rs, refund, l, now); got == "" {
				t.Error("after a question about a look-up")
			}
			if got := lets(rs, asked(t, "look_up", `{"id":"C-7","n":6}`, "alice", "2"), l, now); got == "" {
				t.Fatal("a look-up past its limit")
			}
			if got := lets(rs, refund, l, now); got == "" {
				t.Error("after a look-up that was refused")
			}
			here := look
			here.For = ""
			if got := lets(rs, here, l, now); got != "" {
				t.Fatal(got)
			}
			if got := lets(rs, refund, l, now); got == "" {
				t.Error("after a look-up in a run here")
			}
			if got := lets(rs, look, l, now); got != "" {
				t.Fatal(got)
			}
			if got := lets(rs, refund, l, now); got != "" {
				t.Errorf("after the look-up: %s", got)
			}
		})
	}
	if Kept(rs, call(t, "look_up", `{"id":"C-7"}`)) {
		t.Error("a call in a run here is kept for looking back")
	}
	if !Kept(rs, asked(t, "look_up", `{"id":"C-7"}`, "alice", "1")) || Kept(rs, asked(t, "look_up", `{"n":1}`, "alice", "1")) ||
		Kept(rs, asked(t, "refund", `{"id":"C-7"}`, "alice", "1")) {
		t.Error("which calls are kept")
	}
}

// Two rules that look back for one call, ten minutes and a day, do not
// lose each other's: what the shorter is done with the longer still needs.
func TestTwoRulesLookingBackForOneCall(t *testing.T) {
	rs := rules(t, `[
	  {"name":"soon","on":"refund","else":"refuse","after":{"call":"look_up","within":"10m"}},
	  {"name":"today","on":"reply","else":"refuse","after":{"call":"look_up","within":"24h"}}]`)
	for name, l := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			ask := func(name, person, id string, at time.Time) string {
				return lets(rs, asked(t, name, `{}`, person, id), l, at)
			}
			for i, who := range []string{"alice", "bob"} {
				if got := ask("look_up", who, fmt.Sprint(i), now); got != "" {
					t.Fatal(got)
				}
			}
			if got := ask("refund", "alice", "3", now.Add(time.Hour)); got == "" {
				t.Error("an hour after, by the ten minutes")
			}
			if got := ask("reply", "alice", "4", now.Add(time.Hour)); got != "" {
				t.Errorf("an hour after, by the day: %s", got)
			}
			// And swept only when the longer is past.
			if f, ok := l.(*Files); ok {
				if n, err := f.Sweep(now.Add(time.Hour)); err != nil || n != 0 {
					t.Errorf("swept %d: %v", n, err)
				}
				if n, err := f.Sweep(now.Add(25 * time.Hour)); err != nil || n != 2 {
					t.Errorf("swept %d after a day: %v", n, err)
				}
			}
		})
	}
}

// Counts are kept for an agent elsewhere as for one here, and a call that
// was let through and not made comes out of all of them, and of what was
// looked back for, by its ID; one of another agent's does not.
func TestReleasingACallElsewhere(t *testing.T) {
	rs := rules(t, `[
	  {"name":"once","on":"look_up","else":"refuse","once":{"per":["id"]}},
	  {"name":"whose","on":"refund","else":"refuse","after":{"call":"look_up","within":"1h"}}]`)
	l := &Files{Dir: filepath.Join(t.TempDir(), "counts")}
	look := asked(t, "look_up", `{"id":"C-7"}`, "alice", "ac_1")
	if got := lets(rs, look, l, now); got != "" {
		t.Fatal(got)
	}
	other := look
	other.Agent, other.ID = "helpdesk", "ac_1"
	if got := lets(rs, other, l, now); got != "" {
		t.Fatalf("another agent's: %s", got)
	}
	look.ID = "ac_2"
	if got := lets(rs, look, l, now); got == "" {
		t.Fatal("looked up twice")
	}
	if n, err := l.ReleaseOf("ai-system/none", "ac_1"); err != nil || n != 0 {
		t.Errorf("released %d from a system with no counts: %v", n, err)
	}
	if n, err := l.ReleaseOf("ai-system/helpdesk", "ac_1"); err != nil || n != 2 {
		t.Fatalf("released from %d: %v", n, err)
	}
	if got := lets(rs, asked(t, "refund", `{}`, "alice", "ac_3"), l, now); got == "" {
		t.Error("after a look-up that was not made")
	}
	if got := lets(rs, look, l, now); got != "" {
		t.Errorf("looked up once: %s", got)
	}
	other.ID = "2"
	if got := lets(rs, other, l, now); got == "" {
		t.Error("the other agent's count went with it")
	}
}

// With nowhere to keep it, or a count that does not read, a call another
// rule would look back for is refused with the rest.
func TestLookingBackWithNoLedger(t *testing.T) {
	rs := rules(t, `[{"name":"first","on":"refund","else":"ask","after":{"call":"look_up","within":"30m"}}]`)
	all := func([]Broken) bool { return true }
	for _, name := range []string{"refund", "look_up"} {
		c := asked(t, name, `{}`, "alice", "1")
		if bs, gone := Take(rs, c, nil, nil, now, all); gone || !Refused(bs) {
			t.Errorf("%s with nothing to keep it in: %v %v", name, bs, gone)
		}
		l := &Files{Dir: filepath.Join(t.TempDir(), "counts")}
		if got := lets(rs, asked(t, "look_up", `{}`, "alice", "0"), l, now); got != "" {
			t.Fatal(got)
		}
		if err := each(l.Dir, func(p string, _ counterFile) error { return os.WriteFile(p, []byte("{"), 0o600) }); err != nil {
			t.Fatal(err)
		}
		if bs, gone := Take(rs, c, nil, l, now, all); gone || !Refused(bs) {
			t.Errorf("%s with one that does not read: %v %v", name, bs, gone)
		}
	}
}

// What cannot be known of an agent that runs elsewhere is refused when the
// rule is written, with what to write instead; and is not taken to hold if
// it got past that.
func TestWhatARuleElsewhereMayNotAsk(t *testing.T) {
	tools := []string{"refund", "look_up"}
	for _, c := range []struct{ rule, says string }{
		{`{"name":"a","on":"refund","else":"refuse","same":{"field":"id","as":{"call":"look_up","output":"id"},"within":"1h"}}`, "never says what came back; as names an input"},
		{`{"name":"a","on":"refund","else":"refuse","same":{"field":"id","as":{"call":"look_up","input":"id"},"where":{"output":"ok","is":true},"within":"1h"}}`, "where is what an earlier call answered"},
		{`{"name":"a","on":"refund","else":"refuse","after":{"call":"look_up","where":{"output":"ok","is":true},"within":"1h"}}`, "where is what an earlier call answered"},
		{`{"name":"a","on":"refund","else":"refuse","same":{"field":"id","as":{"call":"look_up","input":"id"}}}`, "within says how far back"},
	} {
		var r Rule
		if err := json.Unmarshal([]byte(c.rule), &r); err != nil {
			t.Fatal(err)
		}
		if err := ValidateAll([]Rule{r}, nil); err != nil {
			t.Fatalf("not a rule here either: %v", err)
		}
		if err := ValidateElsewhere([]Rule{r}, tools); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.rule, err)
		}
		l := &Memory{}
		for i, name := range []string{"look_up", "refund"} {
			got := lets([]Rule{r}, asked(t, name, `{"id":"C-7"}`, "alice", fmt.Sprint(i)), l, now)
			if name == "refund" && !strings.HasPrefix(got, "refuse: ") {
				t.Errorf("%s let one through: %q", c.rule, got)
			}
		}
	}
	good := rules(t, `[
	  {"name":"cap","on":"refund","else":"ask","limit":{"field":"amount","max":500}},
	  {"name":"whose","on":"refund","else":"refuse","same":{"field":"id","as":{"call":"look_up","input":"id"},"within":"1h"}},
	  {"name":"first","on":"refund","else":"refuse","after":{"call":"look_up","within":"1h"}},
	  {"name":"few","on":"refund","else":"ask","at_most":{"calls":5,"per":["id"],"within":"24h"}},
	  {"name":"sum","on":"refund","else":"refuse","total":{"field":"amount","max":1000,"per":["id"],"within":"30d"}},
	  {"name":"once","on":"refund","else":"refuse","once":{"per":["order"]}}]`)
	if err := ValidateElsewhere(good, tools); err != nil {
		t.Error(err)
	}
	for _, only := range [][]string{{"refund"}, {"look_up"}, nil} {
		if err := ValidateElsewhere(good, only); err == nil || !strings.Contains(err.Error(), "not a tool it may call") {
			t.Errorf("for one that may call %v: %v", only, err)
		}
	}
}

// A part of a rule that is not one is refused where the rule is read, and
// not read as a rule that asks less.
func TestAMisspeltPartOfARule(t *testing.T) {
	for _, s := range []string{
		`{"name":"a","on":"refund","else":"refuse","after":{"call":"look_up","witin":"1h"}}`,
		`{"name":"a","on":"refund","else":"refuse","limt":{"field":"amount","max":5},"once":{"per":["id"]}}`,
	} {
		var r Rule
		if err := json.Unmarshal([]byte(s), &r); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Errorf("%s: %v", s, err)
		}
	}
}
