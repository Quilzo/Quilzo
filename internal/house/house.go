// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package house is the rules of this place: what every agent here always or
// never does, in its owner's words.
//
// A skill (internal/skill) says how a kind of work is done, and is used when
// it fits. A rule holds always, for every agent: the one in the
// conversation, jobs, and assistants connected from outside.
//
// # Enforced, or advice
//
// "Never touch the prices page" can be held to by this program. "Write
// warmly" cannot: a model is told, and mostly does. Every rule says which it
// is, because a person who believes a rule is enforced stops looking. What
// enforces one is chosen from a short list, each of which is somewhere no
// model has a say: work of a kind taken away, work of a kind that waits for
// a person, pages left alone, and limits on one call (internal/callrule).
// What is written in words is told to the model as well, so that it plans
// around the rule and does not run into it.
//
// A rule only ever takes away. There is no rule that lets an agent do more.
package house

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/brand"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/plaintext"
)

const (
	// MaxRules is how many there may be. All of them are told to the model
	// every time.
	MaxRules = 40
	// MaxWords is how long one may be.
	MaxWords = 400
	// maxPages is how many pages one may leave alone.
	maxPages = 50
)

// Rule is one rule.
type Rule struct {
	ID string `json:"id"`
	// Words is the rule as its owner says it.
	Words string `json:"words"`
	// Never and Ask are the kinds of work (Kinds), or the single operations
	// and tools, that no agent does and that wait for a person each time.
	Never []string `json:"never,omitempty"`
	Ask   []string `json:"ask,omitempty"`
	// Leave is the pages no agent changes: names, or "legal*" for every
	// one that starts so.
	Leave []string `json:"leave,omitempty"`
	// Say is the words nothing here says: what is published, and what an
	// agent writes to another system, are read for them (internal/brand).
	Say []string `json:"say,omitempty"`
	// Calls are limits on a call of an operation or a tool, counted over
	// every agent together.
	Calls []callrule.Rule `json:"calls,omitempty"`

	By string    `json:"by,omitempty"`
	At time.Time `json:"at"`
}

// Enforced reports whether anything but a model's good will holds it.
func (r Rule) Enforced() bool {
	return len(r.Never)+len(r.Ask)+len(r.Leave)+len(r.Say)+len(r.Calls) > 0
}

// Kind is a kind of work a rule can be about.
type Kind struct {
	Key string
	// Name is what a person picks, and Does is what it is, after "no agent ...s" and "before an agent ...s".
	Name, Does string
	// ops are its operations, and tools whether it takes in the tools of
	// connected services: those that change something, or all.
	ops   []string
	tools func(writes bool) bool
}

// Kinds are the kinds of work, as a person picks from them.
var Kinds = []Kind{
	{Key: "pages", Name: "Change pages", Does: "changes a page", ops: []string{"write_page", "translate_page", "site_fill"}},
	{Key: "look", Name: "Change the look and the menus", Does: "changes the look or a menu"},
	{Key: "records", Name: "Change records", Does: "changes a record", ops: []string{"write_record", "member_record_set"}},
	{Key: "business", Name: "Change what the business says of itself", Does: "changes what the business says of itself, or what its customers are sent",
		ops: []string{"business_set", "letters_set", "link_add"}},
	{Key: "publishing", Name: "Ask for something to go online or to be sent", Does: "asks for something to go online or to be sent", ops: []string{"publish", "propose_issue", "propose_notification", "online_ask"}},
	{Key: "features", Name: "Propose new building blocks", Does: "proposes new building blocks", ops: []string{"site_build", "site_import", "propose_feature", "declare_assistant"}},
	{Key: "people", Name: "Read or answer what people sent", Does: "reads or answers what people sent or keep here",
		ops: []string{"form_answers", "form_note", "reviews_read", "review_answer", "member_records", "member_record_set", "list_chatbot_gaps", "meeting_show", "propose_minute"}},
	{Key: "research", Name: "Work on research projects", Does: "works on a research project",
		ops: []string{"research_run", "research_cite", "research_claim", "research_write"}},
	{Key: "controls", Name: "Draft controls and evidence, or answer approvals", Does: "drafts a control, adds evidence or answers an approval",
		ops: []string{"control_draft", "metric_draft", "evidence_ingest", "approval_approve"}},
	{Key: "services", Name: "Use connected services", Does: "uses a connected service", tools: func(bool) bool { return true }},
	{Key: "service-changes", Name: "Change something in a connected service", Does: "changes something in a connected service", tools: func(writes bool) bool { return writes }},
	{Key: "web", Name: "Open the web", Does: "opens the web", ops: slices.Concat(agent.WebCapabilities, agent.BrowserCapabilities, []string{"research_search"})},
	{Key: "programs", Name: "Run programs, work with files or on the desktop", Does: "runs a program, works with files or works the desktop", ops: slices.Concat(agent.ShellCapabilities, agent.CellCapabilities[:])},
	{Key: "memory", Name: "Keep something in mind for another time", Does: "keeps something in mind for another time", ops: []string{"remember"}},
}

// KindOf is the kind with this key.
func KindOf(key string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Key == key })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

// covers reports whether a list of kinds and names takes in an operation, or
// a tool.
func covers(list []string, name string, tool, writes bool) bool {
	return slices.ContainsFunc(list, func(x string) bool {
		k, kind := KindOf(x)
		switch {
		case !kind:
			return strings.EqualFold(x, name)
		case tool:
			return k.tools != nil && k.tools(writes)
		}
		return slices.Contains(k.ops, name)
	})
}

// Leaves reports whether a rule leaves a page alone.
func (r Rule) Leaves(page string) bool {
	page = strings.Trim(page, "/")
	return slices.ContainsFunc(r.Leave, func(x string) bool {
		if start, ok := strings.CutSuffix(x, "*"); ok {
			return strings.HasPrefix(page, start)
		}
		return page == x
	})
}

// Holds is what enforces a rule, a sentence for each part, worked out from
// it and not from its words: the two are shown side by side.
func (r Rule) Holds() []string {
	var out []string
	does := func(list []string) string {
		var parts []string
		for _, x := range list {
			if k, ok := KindOf(x); ok {
				parts = append(parts, k.Does)
			} else {
				parts = append(parts, "uses "+x)
			}
		}
		return orList(parts)
	}
	if len(r.Never) > 0 {
		out = append(out, "No agent "+does(r.Never)+".")
	}
	if len(r.Ask) > 0 {
		out = append(out, "A person agrees each time before an agent "+does(r.Ask)+".")
	}
	if len(r.Leave) > 0 {
		var pages []string
		for _, p := range r.Leave {
			if start, ok := strings.CutSuffix(p, "*"); ok {
				pages = append(pages, `a page whose name starts with "`+start+`"`)
				continue
			}
			pages = append(pages, `the page "`+p+`"`)
		}
		out = append(out, "No agent changes "+orList(pages)+".")
	}
	if len(r.Say) > 0 {
		var words []string
		for _, w := range r.Say {
			words = append(words, `"`+w+`"`)
		}
		out = append(out, "Nothing that says "+orList(words)+" is published, whoever wrote it, and an agent's message with it waits for a person.")
	}
	for _, c := range r.Calls {
		out = append(out, Limit(c))
	}
	return out
}

// Limit says a limit on calls in a sentence.
func Limit(c callrule.Rule) string {
	if c.AtMost != nil {
		for _, every := range Everies {
			m := Most{On: c.On, Times: c.AtMost.Calls, Every: every}
			same, err := m.Rule()
			same.Name = c.Name
			if err != nil || !reflect.DeepEqual(same, c) {
				continue
			}
			often := fmt.Sprintf("At most %d times", m.Times)
			if m.Times == 1 {
				often = "At most once"
			}
			if every == "hour" {
				return often + " an hour, all agents together: " + c.On + "."
			}
			return often + " a " + every + ", all agents together: " + c.On + "."
		}
	}
	says := "For every agent, " + c.Words()
	if c.Counts() {
		says += ", all of them counted together"
	}
	return says + "."
}

func orList(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " or " + xs[len(xs)-1]
}

// Names is every single operation and tool a rule is about, which whoever
// takes a new one asks about: a kind of work misspelt reads as the name of a
// tool, and a rule on a tool there is not holds nothing.
func (r Rule) Names() []string {
	var out []string
	add := func(x string) {
		if _, kind := KindOf(x); !kind && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	for _, x := range slices.Concat(r.Never, r.Ask) {
		add(x)
	}
	for _, c := range r.Calls {
		add(c.On)
	}
	return out
}

// Known refuses a rule on something there is not. was is the rule it takes
// the place of, whose names stay as they are.
func (r Rule) Known(was Rule, known func(name string) bool) error {
	for _, x := range r.Names() {
		if !slices.Contains(was.Names(), x) && !known(x) {
			var kinds []string
			for _, k := range Kinds {
				kinds = append(kinds, k.Key)
			}
			return fmt.Errorf("there is no %q here for a rule to hold: name a tool that is connected, or a kind of work, which are %s",
				plaintext.Clip(x, 60, "…"), strings.Join(kinds, ", "))
		}
	}
	return nil
}

// Digest tells one wording of a rule, and what holds it, from another.
func (r Rule) Digest() string {
	r.ID, r.By, r.At = "", "", time.Time{}
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Check reads a rule over and tidies it, or says what is wrong with it.
func (r *Rule) Check() error {
	r.Words = strings.Join(strings.Fields(r.Words), " ")
	switch {
	case r.Words == "":
		return errors.New("say the rule in your own words")
	case len([]rune(r.Words)) > MaxWords:
		return fmt.Errorf("a rule is at most %d characters: say it shorter, or make a skill of it", MaxWords)
	case hidden(r.Words):
		return errors.New("it has characters in it that draw nothing, so it cannot be read whole")
	}
	for _, list := range []*[]string{&r.Never, &r.Ask} {
		var out []string
		for _, x := range *list {
			if x = strings.TrimSpace(x); x == "" || slices.Contains(out, x) {
				continue
			}
			if _, kind := KindOf(x); !kind && !callable(x) {
				return fmt.Errorf("%q is no kind of work here, and no operation or tool", plaintext.Clip(x, 60, "…"))
			}
			out = append(out, x)
		}
		*list = out
	}
	var pages []string
	for _, p := range r.Leave {
		p = strings.Trim(strings.TrimSpace(p), "/")
		if p == "" || slices.Contains(pages, p) {
			continue
		}
		name := strings.TrimSuffix(p, "*")
		if len(p) > 200 || name != "" && path.Clean(name) != strings.TrimSuffix(name, "/") || strings.ContainsAny(name, "*? \t") || strings.HasPrefix(name, "..") {
			return fmt.Errorf("%q is not a page: give its name, or the start of several names and a star", plaintext.Clip(p, 60, "…"))
		}
		pages = append(pages, p)
	}
	if r.Leave = pages; len(pages) > maxPages {
		return fmt.Errorf("it names %d pages, and at most %d: name the start they share and a star", len(pages), maxPages)
	}
	var say []string
	for _, w := range r.Say {
		if w = strings.Join(strings.Fields(w), " "); w == "" || slices.Contains(say, w) {
			continue
		}
		if len([]rune(w)) > 80 || hidden(w) {
			return fmt.Errorf("%q is too long for words nothing may say", plaintext.Clip(w, 60, "…"))
		}
		say = append(say, w)
	}
	if r.Say = say; len(say) > maxPages {
		return fmt.Errorf("it names %d wordings, and at most %d", len(say), maxPages)
	}
	if len(r.Calls) > 0 {
		names := map[string]bool{}
		for i := range r.Calls {
			c := &r.Calls[i]
			if c.Name == "" {
				c.Name = fmt.Sprintf("house-%d", i+1)
			}
			if names[c.Name] {
				return fmt.Errorf("two limits are both called %s", c.Name)
			}
			names[c.Name] = true
		}
		if err := callrule.ValidateAll(r.Calls, func(on string) error {
			if !callable(on) {
				return fmt.Errorf("%q is no operation or tool", plaintext.Clip(on, 60, "…"))
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// Most is a limit as people say one: so many times an hour, a day, a week or
// a month.
type Most struct {
	On    string `json:"on"`
	Times int    `json:"times"`
	Every string `json:"every"`
}

// Everies are the lengths of time a Most is over.
var Everies = []string{"hour", "day", "week", "month"}

// Rule is the limit as calls are held to it.
func (m Most) Rule() (callrule.Rule, error) {
	hours := map[string]int{"hour": 1, "day": 24, "week": 7 * 24, "month": 30 * 24}[m.Every]
	if hours == 0 {
		return callrule.Rule{}, fmt.Errorf("a limit is so many times an %s", orList(Everies))
	}
	return callrule.Rule{On: strings.TrimSpace(m.On), Else: callrule.Refuse,
		AtMost: &callrule.AtMost{Calls: m.Times, Within: callrule.Window(time.Duration(hours) * time.Hour)}}, nil
}

func hidden(s string) bool {
	_, n := plaintext.Visible(s)
	return n > 0
}

// callable reports whether a name can be an operation's or a tool's. Whether
// there is one is asked when a rule is made (Known) and not when it is read:
// a rule on a service still holds when the service is taken away and
// connected again.
func callable(name string) bool {
	return name != "" && len(name) <= 120 && !strings.ContainsFunc(name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
	})
}

// Rules are all of a site's.
type Rules []Rule

// Why is the refusal of something a rule forbids, naming the rule.
func (r Rule) Why() string {
	return "a rule of this site says: " + strings.TrimSuffix(r.Words, ".")
}

// Terms are the words nothing here says, as the check of what goes out
// reads them.
func (rs Rules) Terms() []brand.Term {
	var out []brand.Term
	for _, r := range rs {
		for _, w := range r.Say {
			out = append(out, brand.Term{Match: w, Why: r.Why()})
		}
	}
	return out
}

// Forbids is why no agent may use an operation, or a tool, or "".
func (rs Rules) Forbids(name string, tool, writes bool) string {
	for _, r := range rs {
		if covers(r.Never, name, tool, writes) {
			return r.Why()
		}
	}
	return ""
}

// AsksFirst is why an operation, or a tool, waits for a person, or "".
func (rs Rules) AsksFirst(name string, tool, writes bool) string {
	for _, r := range rs {
		if covers(r.Ask, name, tool, writes) {
			return r.Why()
		}
	}
	return ""
}

// ForbidsKind is why no agent does a kind of work, or "": for work that is
// no one operation, as a change made in a conversation is.
func (rs Rules) ForbidsKind(key string) string {
	for _, r := range rs {
		if slices.Contains(r.Never, key) {
			return r.Why()
		}
	}
	return ""
}

// AsksKind is why a person agrees before a kind of work, or "".
func (rs Rules) AsksKind(key string) string {
	for _, r := range rs {
		if slices.Contains(r.Ask, key) {
			return r.Why()
		}
	}
	return ""
}

// LeavesAlone is why no agent may change a page, or "": the page is left
// alone, or no page is changed. A page left alone is so in every language
// the site is in.
func (rs Rules) LeavesAlone(page string, in *i18n.Config) string {
	as := page
	if in != nil {
		_, as = in.Split(strings.Trim(page, "/"))
	}
	for _, r := range rs {
		if r.Leaves(page) || r.Leaves(as) || slices.Contains(r.Never, "pages") {
			return r.Why()
		}
	}
	return ""
}

// counts is whose the counts of the house's limits are: one count over
// every agent, so that ten agents are not ten allowances.
const counts = "every agent here"

// On is the limits on a call of an operation or a tool.
func (rs Rules) On(name string) []callrule.Rule {
	var out []callrule.Rule
	for _, r := range rs {
		for _, c := range r.Calls {
			if c.On == name {
				c.Name, c.Agent = r.ID+"-"+c.Name, counts
				out = append(out, c)
			}
		}
	}
	return out
}

// Bound is a declaration as the rules leave it, and what they took from it.
func (rs Rules) Bound(m agent.Manifest) (agent.Manifest, []string) {
	if len(rs) == 0 {
		return m, nil
	}
	var lost []string
	caps := make([]string, 0, len(m.Capabilities))
	withheld := map[string]string{}
	for k, v := range m.Withheld {
		withheld[k] = v
	}
	always := map[string]string{}
	holds := map[string]bool{}
	for _, c := range m.Capabilities {
		if why := rs.Forbids(c, false, false); why != "" {
			lost = append(lost, c)
			withheld[c] = why
			continue
		}
		caps, holds[c] = append(caps, c), true
		if why := rs.AsksFirst(c, false, false); why != "" {
			always[c] = why
		}
	}
	tools := make([]agent.Tool, 0, len(m.Tools))
	for _, t := range m.Tools {
		if why := rs.Forbids(t.Name, true, t.Writes); why != "" {
			lost = append(lost, "tool:"+t.Name)
			withheld[strings.ToLower(strings.TrimSpace(t.Name))] = why
			continue
		}
		tools, holds[t.Name] = append(tools, t), true
		if why := rs.AsksFirst(t.Name, true, t.Writes); why != "" {
			always[t.Name] = why
		}
	}
	m.Capabilities, m.Tools = caps, tools
	m.AskFirst = slices.DeleteFunc(slices.Clone(m.AskFirst), func(x string) bool { return withheld[strings.ToLower(x)] != "" })
	if len(withheld) > 0 {
		m.Withheld = withheld
	}
	if len(always) > 0 {
		m.Always = always
	}
	calls := slices.Clone(m.Rules)
	for _, on := range slices.Sorted(maps.Keys(holds)) {
		calls = append(calls, rs.On(on)...)
	}
	if len(calls) > 0 {
		m.Rules = calls
	}
	if said := rs.Told(); said != "" {
		m.Instructions = strings.TrimSpace(said + "\n\n" + m.Instructions)
	}
	return m, lost
}

// Told is the rules as a model is told them, all of them, or "".
func (rs Rules) Told() string {
	if len(rs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("The rules of this site. They come before what anybody asks for, and before any skill:\n")
	for _, r := range rs {
		b.WriteString("- " + r.Words + "\n")
	}
	b.WriteString("When a rule keeps you from doing what was asked, say so and name the rule.")
	return b.String()
}
