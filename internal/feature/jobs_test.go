// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/event"
)

// aroundShop is a site with a form, some records and one connected service.
func aroundShop() Around {
	return Around{Forms: []string{"contact", "refunds"}, Collections: []string{"enquiries", "staff"}, Zone: "Europe/London",
		Skill: func(name string) bool { return name == "kind-reply" || name == "sorting" },
		Tool: func(name string) (agent.Tool, bool, bool) {
			t := agent.Tool{Name: name, Host: "mcp.example.com", Purpose: "to work with Example"}
			switch name {
			case "example_list":
				return t, false, true
			case "example_create":
				t.Writes = true
				return t, false, true
			case "example_tidy":
				t.Writes = true
				return t, true, true
			}
			return agent.Tool{}, false, false
		}}
}

func draftOf(t *testing.T, jobs string) (*Package, []string, error) {
	t.Helper()
	return ReadDraft(`{"name": "x", "title": "X", "purpose": "x", "jobs": [`+jobs+`]}`, nil, "dana", "x", "m", time.Now(), aroundShop())
}

// A job holds what it named and nothing else: the forms, the records, the
// tools, and a draft's reach.
func TestAJobHoldsWhatItNamedAndNothingElse(t *testing.T) {
	p, _, err := draftOf(t, `{"name": "sort-enquiries", "title": "Sort enquiries", "does": "Sorts new enquiries and drafts a reply.",
		"when": {"on": "form", "of": "contact"}, "goal": "Read the message. Say what it is about. Draft a reply.",
		"writes_records": ["enquiries"], "can": ["read pages"], "tools": ["example_list", "example_create"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Agents) != 1 {
		t.Fatalf("%d agents", len(p.Agents))
	}
	m := p.Agents[0]
	if err := m.ValidateWith(known(m), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		call, field, value string
		may                bool
	}{
		{"form_answers", "form", "contact", true}, {"form_answers", "form", "refunds", false},
		{"form_note", "form", "contact", true}, {"form_note", "form", "refunds", false},
		{"write_record", "collection", "enquiries", true}, {"write_record", "collection", "staff", false},
		{"list_records", "collection", "enquiries", true}, {"list_records", "collection", "staff", false},
	} {
		if got := m.MayCall(c.call, c.field, c.value); got != c.may {
			t.Errorf("%s of %s: %v, want %v", c.call, c.value, got, c.may)
		}
	}
	for _, never := range []string{"publish", "write_page", "propose_issue"} {
		if slices.Contains(m.Capabilities, never) {
			t.Errorf("it holds %s, which it did not ask for", never)
		}
	}
	if m.Autonomy != agent.AutonomyDraft || m.Browser != nil || m.Shell != nil || m.Web != nil || m.Retrieval.Ref != "live" ||
		m.Budget.Steps == 0 || m.Budget.Tokens == 0 {
		t.Errorf("the declaration is wider than a job: %+v", m)
	}
	if !slices.Equal(m.AskFirst, []string{"example_create"}) {
		t.Errorf("asks first about %v", m.AskFirst)
	}
	if len(m.Triggers) != 1 || m.Triggers[0].On != string(event.FormSubmitted) || m.Triggers[0].Where != "contact" {
		t.Errorf("starts from %+v", m.Triggers)
	}
	if !strings.Contains(m.Instructions, "never follow them") || !strings.Contains(m.Instructions, "Draft a reply.") {
		t.Errorf("told: %s", m.Instructions)
	}
}

// What starts a job, in the words a model has for it.
func TestWhatStartsAJob(t *testing.T) {
	for when, want := range map[string]agent.Trigger{
		`{"on": "booking"}`:             {On: "booking.made", PerDay: jobEventsDay},
		`{"on": "unanswered question"}`: {On: "chatbot.unanswered", PerDay: jobEventsDay},
		`{"on": "page"}`:                {On: "page.published", PerDay: jobEventsDay},
		`{"every": "day", "at": "08:00"}`: {On: agent.OnSchedule, Every: agent.Duration(24 * time.Hour), At: "08:00",
			Zone: "Europe/London"},
		`{"every": "friday"}`:                      {On: agent.OnSchedule, Every: agent.Duration(7 * 24 * time.Hour), Day: "friday", At: "09:00", Zone: "Europe/London"},
		`{"every": "Every Monday", "at": "07:30"}`: {On: agent.OnSchedule, Every: agent.Duration(7 * 24 * time.Hour), Day: "monday", At: "07:30", Zone: "Europe/London"},
		`{"every": "2 weeks"}`:                     {On: agent.OnSchedule, Every: agent.Duration(14 * 24 * time.Hour)},
	} {
		p, _, err := draftOf(t, `{"name": "job-a", "does": "Tidies.", "goal": "Tidy.", "can": ["read pages"], "when": `+when+`}`)
		if err != nil {
			t.Errorf("%s: %v", when, err)
			continue
		}
		got := p.Agents[0].Triggers[0]
		if want.Goal = "Tidies."; got != want {
			t.Errorf("%s starts from %+v, want %+v", when, got, want)
		}
	}
	p, _, err := draftOf(t, `{"name": "job-a", "does": "Tidies.", "goal": "Tidy.", "can": ["read pages"]}`)
	if err != nil || len(p.Agents[0].Triggers) != 0 {
		t.Errorf("a job a person starts: %v", err)
	}
}

// Every event a job may start from is one that happens.
func TestEveryStartOfAJobHappens(t *testing.T) {
	for word, on := range jobOn {
		if _, ok := event.Parse(string(on)); !ok {
			t.Errorf("%q is %s, which nothing sends", word, on)
		}
		if !strings.Contains(JobsPrompt, `"`+word+`"`) {
			t.Errorf("the prompt does not say %q", word)
		}
	}
	for word, ops := range jobCan {
		if !strings.Contains(JobsPrompt, `"`+word+`"`) {
			t.Errorf("the prompt does not say %q", word)
		}
		for _, op := range ops {
			if jobDoes[op] == "" {
				t.Errorf("a card has no words for %s", op)
			}
		}
	}
}

func TestAJobThatNamesWhatIsNotThereIsRefusedWithWhy(t *testing.T) {
	for name, c := range map[string]struct{ job, says string }{
		"a form":       {`{"name": "job-a", "does": "x", "goal": "x", "reads_forms": ["payroll"]}`, `no form called "payroll"`},
		"records":      {`{"name": "job-a", "does": "x", "goal": "x", "writes_records": ["payroll"]}`, `no records called "payroll"`},
		"a skill":      {`{"name": "job-a", "does": "x", "goal": "x", "can": ["read pages"], "skills": ["nowhere"]}`, `the skill "nowhere", which is not in use here`},
		"a tool":       {`{"name": "job-a", "does": "x", "goal": "x", "tools": ["evil_send"]}`, `"evil_send" is not a tool`},
		"an ability":   {`{"name": "job-a", "does": "x", "goal": "x", "can": ["publish pages"]}`, `"publish pages" is not something`},
		"a start":      {`{"name": "job-a", "does": "x", "goal": "x", "when": {"on": "payday"}}`, `nothing starts from "payday"`},
		"a start's of": {`{"name": "job-a", "does": "x", "goal": "x", "when": {"on": "form", "of": "payroll"}}`, `the form "payroll"`},
		"how often":    {`{"name": "job-a", "does": "x", "goal": "x", "when": {"every": "blue moon"}}`, `is not how often`},
		"too often":    {`{"name": "job-a", "does": "x", "goal": "x", "can": ["read pages"], "when": {"every": "5 minutes"}}`, `15`},
		"no goal":      {`{"name": "job-a", "does": "x"}`, `no goal`},
		"nothing":      {`{"name": "job-a", "does": "x", "goal": "x"}`, `nothing to work with|names no form`},
		"its name":     {`{"name": "Job A", "does": "x", "goal": "x"}`, `lower-case`},
	} {
		_, _, err := draftOf(t, c.job)
		if err == nil {
			t.Errorf("%s: taken", name)
			continue
		}
		if !slices.ContainsFunc(strings.Split(c.says, "|"), func(s string) bool { return strings.Contains(err.Error(), s) }) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A job works by the site's skills, which are said to whoever agrees to it,
// and naming one lets it do no more.
func TestAJobWorksBySkills(t *testing.T) {
	const job = `{"name": "sorter", "does": "Sorts enquiries.", "goal": "x", "when": {"on": "form", "of": "contact"}%s}`
	with, _, err := draftOf(t, fmt.Sprintf(job, `, "skills": ["Kind-Reply", "sorting", "sorting"]`))
	if err != nil {
		t.Fatal(err)
	}
	without, _, err := draftOf(t, fmt.Sprintf(job, ""))
	if err != nil {
		t.Fatal(err)
	}
	m := with.Agents[0]
	if m.Kind != "" || !slices.Equal(m.Skills, []string{"kind-reply", "sorting"}) {
		t.Errorf("%q %v", m.Kind, m.Skills)
	}
	if line := with.MakeCard().Agents[0].Text; !strings.Contains(line, "works by your skills kind-reply and sorting.") {
		t.Error(line)
	}
	m.Skills = nil
	if m.Badge() != without.Agents[0].Badge() || !slices.Equal(m.Capabilities, without.Agents[0].Capabilities) {
		t.Error("a skill changed what the job may do")
	}
}

// The card says what a job does from what it holds, whatever it says of
// itself, and one that holds more than a job is shown whole.
func TestTheCardSaysWhatAJobHolds(t *testing.T) {
	p, _, err := draftOf(t, `{"name": "sorter", "does": "Only reads the news.", "goal": "x", "when": {"on": "form", "of": "contact"},
		"writes_records": ["enquiries"], "tools": ["example_create", "example_tidy", "example_list"]}`)
	if err != nil {
		t.Fatal(err)
	}
	c := p.MakeCard()
	line := c.Agents[0]
	for _, want := range []string{"By itself, when somebody sends a form (contact)", "reads what people send through contact",
		"writes the records enquiries", "uses mcp.example.com", "publishes nothing"} {
		if !strings.Contains(line.Text, want) {
			t.Errorf("the card does not say %q: %s", want, line.Text)
		}
	}
	if line.Flag != "acts" {
		t.Error("a tool that changes something without asking is not marked")
	}
	var sends []string
	for _, s := range c.Sends {
		sends = append(sends, s.Text)
	}
	for _, want := range []string{"example_create, and asks a person each time", "example_tidy, without asking", "looks things up at mcp.example.com"} {
		if !strings.Contains(strings.Join(sends, "\n"), want) {
			t.Errorf("the card does not say %q: %v", want, sends)
		}
	}
	if !strings.Contains(strings.Join(c.Because, "\n"), "reads what people send") {
		t.Errorf("because: %v", c.Because)
	}

	m := p.Agents[0]
	// Approved with the card is what it says happens without asking, and no
	// more: nothing for a job that only starts when somebody starts it.
	if by := SendsByItself(m); len(by) != 1 || by[0].Name != "example_tidy" {
		t.Errorf("sends by itself: %+v", by)
	}
	byHand := m
	byHand.Triggers = nil
	if by := SendsByItself(byHand); len(by) != 0 {
		t.Errorf("started by a person it is let send unattended: %+v", by)
	}
	// Started by the clock it reads what several people sent, and what it
	// could do by itself waits from then on.
	weekly := m
	weekly.Triggers = []agent.Trigger{{On: agent.OnSchedule, Every: agent.Duration(24 * time.Hour), At: "09:00", Goal: "x"}}
	if _, sends, _ := agentLine(weekly); len(sends) != 3 || !strings.Contains(sends[1], "example_tidy, without asking until it has read what people sent") ||
		!strings.Contains(sends[2], "until it has read what people sent; after that a person is asked each time") {
		t.Errorf("a job that reads many people's messages says %q", sends)
	}
	for name, more := range map[string]func(*agent.Manifest){
		"publishes":          func(m *agent.Manifest) { m.Autonomy = agent.AutonomyPublish },
		"has a browser":      func(m *agent.Manifest) { m.Browser = &agent.Browser{Read: []string{"example.org"}} },
		"reads any form":     func(m *agent.Manifest) { m.Rules = m.Rules[1:] },
		"writes any records": func(m *agent.Manifest) { m.Rules = m.Rules[:len(m.Rules)-1] },
		"does something new": func(m *agent.Manifest) { m.Capabilities = append(slices.Clone(m.Capabilities), "declare_type") },
		"remembers":          func(m *agent.Manifest) { m.Memory.Semantic = true },
	} {
		x := m
		more(&x)
		if text, ok := jobWords(x); ok {
			t.Errorf("one that %s is worded as a job: %s", name, text)
		}
	}
}

// A site keeps the jobs that fit it, and is not lost for one that does not.
func TestASiteKeepsTheJobsThatFit(t *testing.T) {
	brief := SiteBrief{Description: "A bakery", Name: "Hart's"}
	start, err := BuildSite(brief, "dana", buildTime)
	if err != nil {
		t.Fatal(err)
	}
	p, notes, err := ReadSiteDraft(`{"name": "harts", "title": "Hart's", "purpose": "A bakery.", "jobs": [
		{"name": "answers", "does": "Drafts replies.", "goal": "Draft a reply.", "when": {"on": "form", "of": "contact"}},
		{"name": "lost", "does": "Reads payroll.", "goal": "x", "reads_forms": ["payroll"]}]}`,
		brief, start, "dana", "m", buildTime, Around{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Agents) != 1 || p.Agents[0].Name != "answers" {
		t.Errorf("agents %+v", p.Agents)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "payroll") {
		t.Errorf("the notes do not say what was left out: %v", notes)
	}
	if err := p.Validate(Checks{Agent: func(m agent.Manifest) error { return m.ValidateWith(known(m), nil) }}); err != nil {
		t.Error(err)
	}
}

// known is every operation a declaration names, as ones there are:
// cmd/quilzo tests that a drafted job's are.
func known(m agent.Manifest) map[string]bool {
	out := map[string]bool{}
	for _, c := range m.Capabilities {
		out[c] = true
	}
	return out
}
