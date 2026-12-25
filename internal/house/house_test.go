// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package house

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/i18n"
)

func most(on string, times int) callrule.Rule {
	c, err := Most{On: on, Times: times, Every: "day"}.Rule()
	if err != nil {
		panic(err)
	}
	return c
}

func kept(t *testing.T, r Rule) Rule {
	t.Helper()
	r.ID = "r1"
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	return r
}

func clerk() agent.Manifest {
	return agent.Manifest{Name: "clerk", Purpose: "p", Instructions: "Be brief.",
		Capabilities: []string{"list_pages", "write_page", "write_record", "web_fetch"},
		Tools:        []agent.Tool{{Name: "mail_send", Host: "mail.example", Writes: true}, {Name: "mail_find", Host: "mail.example"}},
		AskFirst:     []string{"mail_send"}, Withheld: map[string]string{"publish": "you may not publish"}, EarnAfter: 5}
}

// A rule takes a kind of work away, or has a person agree to it, whatever
// the declaration says, and says which rule it was.
func TestARuleBoundsADeclaration(t *testing.T) {
	rs := Rules{kept(t, Rule{Words: "Never touch the pages.", Never: []string{"pages", "service-changes"}}),
		kept(t, Rule{Words: "Ask me about records", Ask: []string{"records", "mail_find"}, Calls: []callrule.Rule{most("write_record", 3), most("nothing_here", 1)}})}
	was := clerk()
	m, lost := rs.Bound(was)
	if !slices.Equal(m.Capabilities, []string{"list_pages", "write_record", "web_fetch"}) || !slices.Equal(lost, []string{"write_page", "tool:mail_send"}) {
		t.Fatalf("%v, lost %v", m.Capabilities, lost)
	}
	if len(m.Tools) != 1 || m.Tools[0].Name != "mail_find" || len(m.AskFirst) != 0 {
		t.Errorf("%+v %v", m.Tools, m.AskFirst)
	}
	if m.Withheld["write_page"] != "a rule of this site says: Never touch the pages" || m.Withheld["mail_send"] == "" || m.Withheld["publish"] != "you may not publish" {
		t.Errorf("%v", m.Withheld)
	}
	if m.Always["write_record"] != "a rule of this site says: Ask me about records" || m.Always["mail_find"] == "" || len(m.Always) != 2 {
		t.Errorf("%v", m.Always)
	}
	if len(m.Rules) != 1 || m.Rules[0].On != "write_record" || m.Rules[0].Agent != counts || !strings.HasPrefix(m.Rules[0].Name, "r1-") {
		t.Errorf("%+v", m.Rules)
	}
	if !strings.HasPrefix(m.Instructions, "The rules of this site.") || !strings.Contains(m.Instructions, "- Ask me about records\n") || !strings.HasSuffix(m.Instructions, "Be brief.") {
		t.Errorf("%s", m.Instructions)
	}
	// What was handed in is as it was: it is the declaration, and is kept.
	if len(was.Capabilities) != 4 || len(was.Tools) != 2 || len(was.Withheld) != 1 || was.Always != nil || len(was.AskFirst) != 1 {
		t.Errorf("the declaration was changed: %+v", was)
	}

	s := agent.NewSession(m, nil)
	if err := s.Check("write_page"); err == nil || !strings.Contains(err.Error(), "Never touch the pages") {
		t.Errorf("%v", err)
	}
	if !s.AsksFirst(agent.Action{Op: "write_record"}) || !s.AsksFirst(agent.Action{Tool: "mail_find"}) || s.AsksFirst(agent.Action{Op: "web_fetch"}) {
		t.Error("what a rule asks about is not asked about")
	}
	// Work handed on is asked about as well.
	if n := m.Narrow(clerk()); n.Always["write_record"] == "" || n.Holds("write_page") {
		t.Errorf("handed on: %+v", n)
	}
	if m, lost := (Rules)(nil).Bound(clerk()); len(lost) > 0 || m.Instructions != "Be brief." || m.Always != nil {
		t.Errorf("no rules changed something: %+v", m)
	}
}

func TestAPageIsLeftAlone(t *testing.T) {
	rs := Rules{kept(t, Rule{Words: "Leave the legal pages", Leave: []string{" /prices/ ", "legal*", "prices", ""}})}
	if got := rs[0].Leave; !slices.Equal(got, []string{"prices", "legal*"}) {
		t.Fatalf("%q", got)
	}
	for page, left := range map[string]bool{"prices": true, "/prices": true, "legal": true, "legal/terms": true, "legal-notice": true, "price": false, "about": false, "prices/2026": false} {
		if (rs.LeavesAlone(page, nil) != "") != left {
			t.Errorf("%s left alone: %v", page, !left)
		}
	}
	in := &i18n.Config{Default: "en", Locales: []i18n.Locale{"en", "fr"}}
	for page, left := range map[string]bool{"fr/prices": true, "fr/legal/terms": true, "fr/about": false, "de/prices": false, "prices": true} {
		if (rs.LeavesAlone(page, in) != "") != left {
			t.Errorf("%s left alone, of a site in English and French: %v", page, !left)
		}
	}
	if (Rules{kept(t, Rule{Words: "No pages", Never: []string{"pages"}})}).LeavesAlone("about", nil) == "" {
		t.Error("a rule against changing pages lets one be changed")
	}
	if (Rules{kept(t, Rule{Words: "Hands off", Leave: []string{"*"}})}).LeavesAlone("about", nil) == "" {
		t.Error("every page is not every page")
	}
}

// What holds a rule is said from the rule and not from its words, so words
// that promise more than is held are seen to.
func TestWhatHoldsARuleIsSaid(t *testing.T) {
	r := kept(t, Rule{Words: "Be careful with money", Never: []string{"web", "mail_send"}, Ask: []string{"services"}, Leave: []string{"prices", "legal*"},
		Say: []string{"cheapest", "world's  best"}, Calls: []callrule.Rule{most("refund", 2)}})
	want := []string{"No agent opens the web or uses mail_send.", "A person agrees each time before an agent uses a connected service.",
		`No agent changes the page "prices" or a page whose name starts with "legal".`,
		`Nothing that says "cheapest" or "world's best" is published, whoever wrote it, and an agent's message with it waits for a person.`,
		"At most 2 times a day, all agents together: refund."}
	if got := r.Holds(); !slices.Equal(got, want) {
		t.Errorf("\n%s", strings.Join(got, "\n"))
	}
	if !r.Enforced() || (Rule{Words: "Write warmly"}).Enforced() || len((Rule{Words: "Write warmly"}).Holds()) != 0 {
		t.Error("advice is said to be enforced, or the other way about")
	}
	for _, k := range Kinds {
		one := Rule{Words: "x", Never: []string{k.Key}}
		if !one.Enforced() || k.Name == "" || k.Does == "" || len(k.ops) == 0 && k.tools == nil && k.Key != "look" {
			t.Errorf("the kind %s holds nothing, or is not said", k.Key)
		}
	}
	if d := r.Digest(); d == "" || d != (Rule{ID: "r2", By: "sam", At: time.Now(), Words: r.Words, Never: r.Never, Ask: r.Ask, Leave: r.Leave, Say: r.Say, Calls: r.Calls}).Digest() || d == (Rule{Words: r.Words}).Digest() {
		t.Error("a rule's digest is not of what it says and what holds it")
	}
}

func TestWhatIsNoRuleIsRefused(t *testing.T) {
	many := make([]string, maxPages+1)
	for i := range many {
		many[i] = strings.Repeat("a", i+1)
	}
	for says, r := range map[string]Rule{
		"your own words":      {Words: " \n "},
		"at most 400":         {Words: strings.Repeat("a", MaxWords+1)},
		"draw nothing":        {Words: "Never\u200b publish"},
		"no kind of work":     {Words: "x", Never: []string{"every page"}},
		"is not a page":       {Words: "x", Leave: []string{"a*b"}},
		"not a page":          {Words: "x", Leave: []string{"../x"}},
		"it names 51 pages":   {Words: "x", Leave: many},
		"it names 51 wording": {Words: "x", Say: many},
		"too long for words":  {Words: "x", Say: []string{strings.Repeat("a", 81)}},
		"no operation or":     {Words: "x", Calls: []callrule.Rule{most("a b", 1)}},
	} {
		if err := r.Check(); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", says, err)
		}
	}
	for _, m := range []Most{{On: "x", Times: 1, Every: "year"}, {On: "x", Times: 0, Every: "day"}, {On: "", Times: 1, Every: "day"}} {
		c, err := m.Rule()
		if err == nil {
			r := Rule{Words: "x", Calls: []callrule.Rule{c}}
			err = r.Check()
		}
		if err == nil {
			t.Errorf("%+v is a limit", m)
		}
	}
}

// A kind misspelt reads as a tool's name, and holds nothing.
func TestARuleOnNothingIsRefused(t *testing.T) {
	r := kept(t, Rule{Words: "x", Never: []string{"pages", "page"}, Ask: []string{"web", "mail_find"}, Calls: []callrule.Rule{most("refund", 1), most("refund", 2)}})
	if got := r.Names(); !slices.Equal(got, []string{"page", "mail_find", "refund"}) {
		t.Fatalf("%q", got)
	}
	known := func(name string) bool { return name == "mail_find" || name == "refund" }
	if err := r.Known(Rule{}, known); err == nil || !strings.Contains(err.Error(), `no "page" here`) || !strings.Contains(err.Error(), "service-changes") {
		t.Errorf("%v", err)
	}
	if err := r.Known(Rule{Never: []string{"page"}}, known); err != nil {
		t.Errorf("what it was on before: %v", err)
	}
}

func TestALimitIsSaidPlainly(t *testing.T) {
	for want, m := range map[string]Most{
		"At most once an hour, all agents together: refund.":     {"refund", 1, "hour"},
		"At most 12 times a month, all agents together: refund.": {"refund", 12, "month"},
	} {
		c, err := m.Rule()
		if err != nil || Limit(c) != want {
			t.Errorf("%q %v", Limit(c), err)
		}
	}
	// One that says more than that is said in full.
	c, _ := Most{"refund", 1, "day"}.Rule()
	c.Else = callrule.Ask
	if got := Limit(c); !strings.HasPrefix(got, "For every agent, refund: ") || !strings.HasSuffix(got, ", all of them counted together.") {
		t.Error(got)
	}
}

func TestRulesAreKept(t *testing.T) {
	st := Store{Path: filepath.Join(t.TempDir(), "house.json")}
	if rs, err := st.Load(); err != nil || len(rs) != 0 {
		t.Fatalf("%v %v", rs, err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	a, err := st.Add(Rule{Words: "  Never touch\nthe prices page ", Leave: []string{"prices"}}, "dana", now)
	if err != nil || a.ID == "" || a.Words != "Never touch the prices page" || a.By != "dana" || !a.At.Equal(now) {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := st.Add(Rule{Words: "never touch the PRICES page"}, "sam", now); err == nil {
		t.Error("the same rule twice")
	}
	if _, err := st.Add(Rule{ID: "rnone", Words: "x"}, "sam", now); !errors.Is(err, ErrNone) {
		t.Errorf("%v", err)
	}
	b, err := st.Add(Rule{Words: "Write warmly"}, "sam", now)
	if err != nil {
		t.Fatal(err)
	}
	a.Leave = []string{"prices", "legal*"}
	if _, err := st.Add(a, "sam", now); err != nil {
		t.Fatal(err)
	}
	rs, err := st.Load()
	if err != nil || len(rs) != 2 || rs[0].ID != a.ID || len(rs[0].Leave) != 2 || rs[0].By != "sam" || rs[1].ID != b.ID {
		t.Fatalf("%+v %v", rs, err)
	}
	if gone, err := st.Remove(a.ID); err != nil || gone.ID != a.ID {
		t.Errorf("%+v %v", gone, err)
	}
	if _, err := st.Remove(a.ID); !errors.Is(err, ErrNone) {
		t.Errorf("%v", err)
	}
	for i := len(rs) - 1; i < MaxRules; i++ {
		if _, err := st.Add(Rule{Words: strings.Repeat("a", i+1)}, "sam", now); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := st.Add(Rule{Words: "one more"}, "sam", now); err == nil {
		t.Error("there is no end to them")
	}

	// A file that cannot be read, or a rule that cannot be held to, is not
	// a place with no rules.
	for _, b := range []string{"{", `{"rules":[{"id":"r1","words":"x","nevr":["pages"]}]}`, `{"rules":[{"id":"r1","words":"x","never":["every page"]}]}`, `{"rules":[{"id":"r1","words":"x","calls":[{"name":"a","on":"b","else":"refuse","wher":{}}]}]}`} {
		if err := os.WriteFile(st.Path, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Load(); err == nil || !strings.Contains(err.Error(), "nothing goes ahead") {
			t.Errorf("%s: %v", b, err)
		}
		if _, err := st.Add(Rule{Words: "y"}, "sam", now); err == nil && b == "{" {
			t.Error("a rule was written over a file that cannot be read")
		}
	}
}
