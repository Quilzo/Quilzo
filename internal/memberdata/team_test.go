// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
)

var (
	asker   = Reader{ID: strings.Repeat("a", 32)}
	manager = Reader{ID: strings.Repeat("b", 32), Roles: []string{"manager"}}
	payer   = Reader{ID: strings.Repeat("c", 32), Roles: []string{"accounts"}}
	other   = Reader{ID: strings.Repeat("d", 32), Roles: []string{"cook"}}
)

// expenses is what a team claims back: somebody asks, a manager decides, and
// the accounts pay.
func expenses() Collection {
	return Collection{Name: "expenses", Title: "Expenses", Purpose: "to pay people back", Basis: "contract",
		Notice: "We keep what you claim.",
		Fields: []form.Field{
			{Name: "what", Label: "What for", Kind: form.Line, Required: true},
			{Name: "amount", Label: "Amount", Kind: form.Number, Unit: "£", Required: true},
			{Name: "decision", Label: "Decision", Kind: form.Choice, Choices: []string{"Approved", "Declined"}},
			{Name: "why", Label: "Why", Kind: form.Line},
			{Name: "paid", Label: "Paid on", Kind: form.Date},
		},
		Rules: []Rule{
			{Who: Owner, May: Read, Fields: []string{"what", "amount", "decision", "why", "paid"}},
			{Who: Owner, May: Create, Fields: []string{"what", "amount"}},
			{Who: Owner, May: Change, Fields: []string{"what", "amount"}},
			{Who: "role:manager", May: Read, Fields: []string{"what", "amount", "decision", "why"}},
			{Who: "role:manager", May: Approve, Fields: []string{"decision", "why"}},
			{Who: "role:accounts", May: Read, Fields: []string{"what", "amount", "decision", "paid"}},
			{Who: "role:accounts", May: Change, Fields: []string{"paid"}},
			{Who: "agent:sorter", May: Read, Fields: []string{"what", "amount"}},
			{Who: "agent:sorter", May: Change, Fields: []string{"what"}},
		}}
}

func claimed(t *testing.T, c *Collection, st *Store, who Reader) Record {
	t.Helper()
	r, err := st.Add(c, who.ID, Taken{Values: map[string]string{"what": "Train to York", "amount": "48.20"}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestARoleReadsAndWritesWhatItsRuleSays(t *testing.T) {
	c := expenses()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	st := openTeam(t)
	r := claimed(t, &c, st, asker)
	for _, x := range []struct {
		who          Reader
		reads, edits string
	}{
		{asker, "what amount decision why paid", "what amount"},
		{manager, "what amount decision why", "decision why"},
		{payer, "what amount decision paid", "paid"},
		{other, "", ""},
		{Reader{ID: other.ID, Roles: []string{"Manager", "manager ", ""}}, "", ""},
		{Reader{Roles: []string{"manager"}}, "", ""}, // nobody signed in has a role
	} {
		if got := strings.Join(c.Reads(r, x.who), " "); got != x.reads {
			t.Errorf("%v reads %q, not %q", x.who, got, x.reads)
		}
		if got := strings.Join(c.Changes(r, x.who), " "); got != x.edits {
			t.Errorf("%v changes %q, not %q", x.who, got, x.edits)
		}
	}
	both := Reader{ID: manager.ID, Roles: []string{"manager", "accounts"}}
	if got := strings.Join(c.Changes(r, both), " "); got != "decision why paid" {
		t.Errorf("with both roles: %q", got)
	}
	says := c.SeenBy()
	for _, want := range []string{"People with the role manager can see “What for”, “Amount”, “Decision” and “Why”, and decide “Decision” and “Why”, never on their own.",
		"People with the role accounts can see", "What it said before is kept with it"} {
		if !strings.Contains(says, want) {
			t.Errorf("its owner is not told %q: %s", want, says)
		}
	}
}

// A decision is a role's, on somebody else's record, about what it says now.
func TestADecision(t *testing.T) {
	c, st := expenses(), openTeam(t)
	r := claimed(t, &c, st, asker)
	yes := takes([]string{"decision"}, map[string]string{"decision": "Approved"})
	if !c.Waits(r, manager) || c.Waits(r, payer) || c.Waits(r, asker) {
		t.Error("it waits for somebody other than the manager, or not for them")
	}
	mark := c.MarkFor(r, manager, yes.Asked)
	if _, err := st.Put(&c, r, manager, yes, ""); !errors.Is(err, ErrChanged) {
		t.Errorf("a decision on a record nobody was shown: %v", err)
	}
	for _, who := range []Reader{asker, payer, other} {
		if _, err := st.Put(&c, r, who, yes, c.MarkFor(r, who, yes.Asked)); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v decided: %v", who, err)
		}
	}
	// The amount goes up between the manager reading it and saying yes.
	more, err := st.Put(&c, r, asker, takes([]string{"amount"}, map[string]string{"amount": "480.20"}), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(&c, r, manager, yes, mark); !errors.Is(err, ErrChanged) {
		t.Errorf("a decision about another amount was taken: %v", err)
	}
	r, err = st.Put(&c, more, manager, yes, c.MarkFor(more, manager, yes.Asked))
	if err != nil || r.Values["decision"] != "Approved" || c.Waits(r, manager) {
		t.Fatalf("%v, %v", r.Values, err)
	}
	// Paying is not what was decided about, and leaves it.
	r, err = st.Put(&c, r, payer, takes([]string{"paid"}, map[string]string{"paid": "2026-12-01"}), "")
	if err != nil || r.Values["decision"] != "Approved" {
		t.Fatalf("%v, %v", r.Values, err)
	}
	// Saving it again as it is, too.
	if r, err = st.Put(&c, r, asker, takes([]string{"what", "amount"}, map[string]string{"what": "Train to York", "amount": "480.20"}), ""); err != nil || r.Values["decision"] != "Approved" {
		t.Fatalf("%v, %v", r.Values, err)
	}
	// Whoever changes what was decided about, the decision goes: its owner,
	// a job, or staff who do not decide in the same breath.
	for name, change := range map[string]func(Record) (Record, error){
		"its owner": func(r Record) (Record, error) {
			return st.Put(&c, r, asker, takes([]string{"amount"}, map[string]string{"amount": "4800"}), "")
		},
		"a job": func(r Record) (Record, error) {
			return st.Fill(&c, r.ID, []string{"what"}, map[string]string{"what": "Taxi"}, Agent+":sorter")
		},
		"staff": func(r Record) (Record, error) {
			return st.Set(&c, r.ID, takes([]string{"amount"}, map[string]string{"amount": "1"}), "dana")
		},
	} {
		r := claimed(t, &c, st, asker)
		if r, err = st.Put(&c, r, manager, yes, c.MarkFor(r, manager, yes.Asked)); err != nil {
			t.Fatal(err)
		}
		if r, err = change(r); err != nil || r.Values["decision"] != "" || !c.Waits(r, manager) {
			t.Errorf("%s changed it, and it says %q: %v", name, r.Values["decision"], err)
		}
	}
	// Nobody decides on their own, whatever role they have.
	own := claimed(t, &c, st, manager)
	if c.Waits(own, manager) || slices.Contains(c.Changes(own, manager), "decision") {
		t.Error("somebody may decide on their own record")
	}
	if _, err := st.Put(&c, own, manager, yes, c.MarkFor(own, manager, yes.Asked)); !errors.Is(err, ErrNotFound) {
		t.Errorf("somebody decided on their own: %v", err)
	}
}

func TestRulesForATeamThatCannotWork(t *testing.T) {
	for name, x := range map[string]struct {
		change func(*Collection)
		says   string
	}{
		"an owner who decides":      {func(c *Collection) { c.Rules[2].Fields = append(c.Rules[2].Fields, "decision") }, "nobody else writes a decision"},
		"a job that decides":        {func(c *Collection) { c.Rules[8].Fields, c.Rules[7].Fields = []string{"decision"}, []string{"decision"} }, "nobody else writes a decision"},
		"a member who decides":      {func(c *Collection) { c.Rules[4].Who = Member }, "a decision is a role's"},
		"one the owner never sees":  {func(c *Collection) { c.Rules[0].Fields = []string{"what", "amount", "paid"} }, "let the owner read"},
		"one its role never sees":   {func(c *Collection) { c.Rules[3].Fields = []string{"what"} }, "is not shown it"},
		"a role with a bad name":    {func(c *Collection) { c.Rules[3].Who = "role:The Boss" }, "nobody a rule may name"},
		"a role that changes blind": {func(c *Collection) { c.Rules[6].Fields = []string{"why"} }, "change why and not read it"},
	} {
		c := expenses()
		x.change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), x.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Staff may, who are the site's own people.
	c := expenses()
	c.Rules = append(c.Rules, Rule{Who: Staff, May: Read, Fields: []string{"decision"}}, Rule{Who: Staff, May: Change, Fields: []string{"decision"}})
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	// A record may be a role's to add where it is not everybody's.
	c = expenses()
	c.Rules[1].Who = "role:manager"
	if err := c.Validate(); err != nil || len(c.Creates(asker)) != 0 || len(c.Creates(manager)) != 2 || len(c.Creates(Visitor)) != 0 {
		t.Errorf("%v: %v %v", err, c.Creates(asker), c.Creates(manager))
	}
}

func TestWhatARecordSaidBefore(t *testing.T) {
	c, st := expenses(), openTeam(t)
	r := claimed(t, &c, st, asker)
	r, _ = st.Put(&c, r, asker, takes([]string{"amount"}, map[string]string{"amount": "50"}), "")
	r, _ = st.Put(&c, r, payer, takes([]string{"paid"}, map[string]string{"paid": "2026-12-01"}), "")
	yes := takes([]string{"decision", "why"}, map[string]string{"decision": "Declined", "why": "No receipt"})
	r, err := st.Put(&c, r, manager, yes, c.MarkFor(r, manager, yes.Asked))
	if err != nil {
		t.Fatal(err)
	}
	says := func(who Reader) string {
		var out []string
		for _, s := range c.Past(r, who) {
			_, by := s.Who()
			for _, x := range s.Said {
				out = append(out, fmt.Sprintf("%s %s:%s>%s", by[:1], x.Field, x.Was, x.Now))
			}
		}
		return strings.Join(out, " ")
	}
	for who, want := range map[*Reader]string{
		&asker:   "b decision:>Declined b why:>No receipt c paid:>2026-12-01 a amount:48.20>50",
		&manager: "b decision:>Declined b why:>No receipt a amount:48.20>50",
		&payer:   "b decision:>Declined c paid:>2026-12-01 a amount:48.20>50",
		&other:   "",
	} {
		if got := says(*who); got != want {
			t.Errorf("%v is shown %q, not %q", *who, got, want)
		}
	}
	// The rules open it to everybody here. What was written before stays
	// between those who were told.
	c.Rules = append(c.Rules, Rule{Who: Member, May: Read, Fields: []string{"amount"}})
	if says(other) != "" {
		t.Error("a wider rule showed what was written before it")
	}
	r, _ = st.Put(&c, r, asker, takes([]string{"amount"}, map[string]string{"amount": "51"}), "")
	if got := says(other); got != "a amount:50>51" && got != "" {
		t.Errorf("somebody let in later is shown %q", got)
	}
	if strings.Contains(says(other), "48.20") || !strings.Contains(says(asker), "48.20") {
		t.Error("what was written before the rule was opened, or its owner lost it")
	}
	// It has an end, and none where nothing asks for it.
	for i := range MaxSteps + 5 {
		r, _ = st.Put(&c, r, payer, takes([]string{"paid"}, map[string]string{"paid": fmt.Sprintf("2026-01-%02d", 1+i%28)}), "")
	}
	if len(r.Log) != MaxSteps {
		t.Errorf("%d steps are kept", len(r.Log))
	}
	plain := expenses()
	plain.Rules = slices.DeleteFunc(plain.Rules, func(r Rule) bool { return r.May == Approve })
	x := claimed(t, &plain, st, asker)
	if x, _ = st.Put(&plain, x, asker, takes([]string{"amount"}, map[string]string{"amount": "2"}), ""); len(x.Log) != 0 {
		t.Error("history is kept where nobody was told")
	}
}

func TestARecordThatBelongsToAnother(t *testing.T) {
	st := openTeam(t)
	projects := expenses()
	projects.Name = "projects"
	tasks := expenses()
	tasks.Name = "tasks"
	tasks.Fields = append(tasks.Fields, form.Field{Name: "project", Label: "Project", Kind: form.Record, In: "projects"})
	for _, i := range []int{0, 1, 2} {
		tasks.Rules[i].Fields = append(slices.Clone(tasks.Rules[i].Fields), "project")
	}
	if err := tasks.Validate(); err != nil {
		t.Fatal(err)
	}
	p := claimed(t, &projects, st, asker)
	add := func(id string) (Record, error) {
		taken, err := tasks.Take([]string{"what", "amount", "project"}, Sent{Values: map[string]string{"what": "x", "amount": "1", "project": id}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return st.Add(&tasks, asker.ID, taken)
	}
	r, err := add(p.ID)
	if err != nil || r.Values["project"] != p.ID {
		t.Fatalf("%v, %v", r.Values, err)
	}
	for _, id := range []string{strings.Repeat("0", 32), "../../x", r.ID, asker.ID} {
		if _, err := add(id); !errors.Is(err, ErrNoLink) {
			t.Errorf("a task of %q: %v", id, err)
		}
	}
	// The project goes, and the task stays and can still be changed.
	if _, err := st.Erase([]Record{p}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(&tasks, r, asker, takes([]string{"what", "project"}, map[string]string{"what": "y", "project": p.ID}), ""); err != nil {
		t.Errorf("a task whose project went cannot be changed: %v", err)
	}
	if _, err := add(p.ID); !errors.Is(err, ErrNoLink) {
		t.Errorf("a new task of a project that went: %v", err)
	}
	for _, bad := range []form.Field{{Name: "of", Label: "Of", Kind: form.Record}, {Name: "of", Label: "Of", Kind: form.Line, In: "projects"},
		{Name: "of", Label: "Of", Kind: form.Record, In: "../x"}} {
		c := expenses()
		c.Fields = append(c.Fields, bad)
		if c.Validate() == nil {
			t.Errorf("%+v is taken", bad)
		}
	}
}

// A whole team changes one record at once: every change is kept or its
// writer told, and none is written over unseen.
func TestATeamWritesAtOnce(t *testing.T) {
	c, st := expenses(), openTeam(t)
	r := claimed(t, &c, st, asker)
	var wg sync.WaitGroup
	var mu sync.Mutex
	kept := 0
	for i := range 40 {
		wg.Go(func() {
			for {
				now, err := st.Get(c.Name, r.ID)
				if err != nil {
					t.Error(err)
					return
				}
				taken := takes([]string{"amount"}, map[string]string{"amount": fmt.Sprint(100 + i)})
				_, err = st.Put(&c, now, asker, taken, now.Mark(taken.Asked))
				if errors.Is(err, ErrChanged) {
					continue
				}
				if err != nil {
					t.Error(err)
				}
				mu.Lock()
				kept++
				mu.Unlock()
				return
			}
		})
	}
	wg.Wait()
	r, err := st.Get(c.Name, r.ID)
	if err != nil || kept != 40 || len(r.Log) != 40 {
		t.Fatalf("%d were kept and %d are in the history: %v", kept, len(r.Log), err)
	}
	for i := 1; i < len(r.Log); i++ {
		if r.Log[i].Said[0].Was != r.Log[i-1].Said[0].Now {
			t.Fatalf("step %d began from %s, and the one before left %s", i, r.Log[i].Said[0].Was, r.Log[i-1].Said[0].Now)
		}
	}
}

func openTeam(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}
