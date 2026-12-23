// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/memory"
	"github.com/quilzo/quilzo/internal/newsletter"
)

// everything is one of each thing that waits, for dana to look at, with
// May answering whatever allowed says.
func everything(now time.Time, allowed map[auth.Action]bool) Sources {
	asked := agent.Pending{N: 2, Since: now.Add(-time.Hour), Action: agent.Action{Op: "read_page"}, Why: "it asks first"}
	old := agent.Pending{N: 3, Kind: agent.WaitQuestion, Since: now.Add(-agent.PendingTTL - time.Hour),
		Action: agent.Action{Op: "decide"}, Questions: []agent.Question{{Name: "city", Ask: "Which city?", Confidence: 0.5}}}
	return Sources{Name: "dana",
		May: func(act auth.Action, _ string) bool { return allowed[act] },
		Runs: func() ([]agent.Record, error) {
			return []agent.Record{
				agent.Keep("run-20261104-000000a1", "sam", "m", now, agent.Trace{Agent: "tidy", Goal: "g", Waiting: &asked}, agent.Receipt{}),
				agent.Keep("run-20261104-000000a2", "sam", "m", now, agent.Trace{Agent: "tidy", Goal: "g", Waiting: &old}, agent.Receipt{}),
			}, nil
		},
		MayDecide: func(agent.Record) bool { return allowed[auth.ActApprove] },
		Held: func() ([]Held, error) {
			return []Held{{ID: "h1", Integration: "crm", Tool: "create_contact", For: "rae", Asked: now}}, nil
		},
		Pending: func() ([]feature.Pending, error) {
			return []feature.Pending{{ID: "f1", Name: "lab", Version: "1.0.0", RequestedBy: "sam", At: now}}, nil
		},
		Review: func() (*Review, error) {
			return &Review{Policy: collab.Policy{Required: 1},
				Proposal: collab.Proposal{Content: "c1", Author: "sam", CreatedAt: now.Add(-3 * time.Hour).Unix()}}, nil
		},
		Issues: func() ([]newsletter.Issue, error) {
			return []newsletter.Issue{{Page: "index", Subject: "Autumn", State: newsletter.Proposed, Proposed: now}}, nil
		},
		Memories: func(f memory.Filter) ([]memory.Entry, error) {
			return []memory.Entry{{ID: "m1", Agent: "tidy", About: "dana", Held: true, Created: now}}, nil
		},
	}
}

func sourcesOf(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Source)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// A read-only credential decides nothing, so it is offered nothing, even
// when the person holding it may decide everything.
func TestAReadOnlySessionIsOfferedNothingToDecide(t *testing.T) {
	now := time.Now()
	all := map[auth.Action]bool{auth.ActApprove: true, auth.ActInstall: true, auth.ActPublish: true, auth.ActGrant: true}
	src := everything(now, all)
	if items, _ := List(src, now); len(sourcesOf(items)) != 6 {
		t.Fatalf("control: an administrator is offered %v", sourcesOf(items))
	}
	src.ReadOnly = true
	if items, _ := List(src, now); len(items) != 0 {
		t.Errorf("a read-only session is offered %+v", items)
	}
}

// Each source is offered on the permission deciding it takes, asked of the
// session: the review and a newsletter issue on publish, an install on
// install, a held call on approve, and a person's own memories always.
func TestEachSourceIsOfferedOnThePermissionDecidingItTakes(t *testing.T) {
	now := time.Now()
	for act, want := range map[auth.Action][]string{
		auth.ActPublish: {"memory", "newsletter", "review"},
		auth.ActInstall: {"feature", "memory"},
		auth.ActApprove: {"gateway", "memory", "run"},
		auth.ActView:    {"memory"},
	} {
		items, err := List(everything(now, map[auth.Action]bool{act: true}), now)
		if err != nil {
			t.Fatal(err)
		}
		if got := sourcesOf(items); !slices.Equal(got, want) {
			t.Errorf("a session that may %s is offered %v, not %v", act, got, want)
		}
	}
}

// A question asked too long ago to agree to is listed and marked, and is
// never let go ahead with others; the review has waited since it was
// proposed.
func TestWhatWaitsIsMarkedAndDatedByWhatItIs(t *testing.T) {
	now := time.Now()
	items, err := List(everything(now, map[auth.Action]bool{auth.ActApprove: true, auth.ActPublish: true}), now)
	if err != nil {
		t.Fatal(err)
	}
	var question, ask, review *Item
	for i, it := range items {
		switch {
		case it.Source == "run" && it.Kind == agent.WaitQuestion:
			question = &items[i]
		case it.Source == "run":
			ask = &items[i]
		case it.Source == "review":
			review = &items[i]
		}
	}
	if question == nil || !question.Expired || question.Batch != "" || question.What != "Answer: Which city?" ||
		!strings.HasPrefix(question.Decide, "quilzo agent answer run-20261104-000000a2 3 city=") {
		t.Errorf("the expired question is listed as %+v", question)
	}
	if ask == nil || ask.Expired || ask.Batch == "" {
		t.Errorf("the fresh read is listed as %+v", ask)
	}
	if review == nil || now.Sub(review.Since) < 3*time.Hour-time.Minute || review.Why != "0 of 1 approvals; " {
		t.Errorf("the review is listed as %+v", review)
	}
}

// `quilzo approvals --json` keeps every key it printed, and an item with
// only those set prints no others.
func TestTheApprovalsJSONKeepsEveryKeyItHad(t *testing.T) {
	b, err := json.Marshal(Item{Source: "run", Agent: "tidy", What: "write_page", Why: "it asks first",
		Commits: "writes", Since: time.Now(), Decide: "quilzo agent approve r 1"})
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range keys {
		got = append(got, k)
	}
	slices.Sort(got)
	if want := []string{"agent", "commits", "decide", "since", "source", "what", "why"}; !slices.Equal(got, want) {
		t.Errorf("the JSON has the keys %v, not %v", got, want)
	}
}

// The change waiting for review is offered to the people whose approval
// counts. Asked only who may publish, the list offered it, with approvers
// named, to somebody they leave out, whose approval counted for nothing.
func TestTheReviewIsOfferedOnlyToWhoeverTheApproversNamed(t *testing.T) {
	now := time.Now()
	src := everything(now, map[auth.Action]bool{auth.ActPublish: true})
	src.Review = func() (*Review, error) {
		return &Review{Policy: collab.Policy{Required: 1, Approvers: []string{"lee"}},
			Proposal: collab.Proposal{Content: "c1", Author: "sam", CreatedAt: now.Unix()}}, nil
	}
	items, err := List(src, now)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sourcesOf(items), "review") {
		t.Error("dana, whom the approvers do not name, is offered the review")
	}
	src.Name = "lee"
	if items, _ := List(src, now); !slices.Contains(sourcesOf(items), "review") {
		t.Error("lee, whom the approvers name, is not offered the review")
	}
}

// What was held for a person, or asked for by them, is not offered to that
// person to decide under another spelling of their name: another case,
// spaces around it or a mailto: in front (auth.SamePerson). Somebody else
// is still offered it.
//
// A held call compared the names exactly, so "dana" was offered the call
// held for "Dana" to approve, and an install compared them without case
// alone, so the install "mailto:dana" asked for was offered to dana.
func TestWhatWaitsIsNotOfferedToItsOwnPersonUnderAnotherSpelling(t *testing.T) {
	now := time.Now()
	src := func(name string) Sources {
		return Sources{Name: name,
			May: func(auth.Action, string) bool { return true },
			Held: func() ([]Held, error) {
				return []Held{{ID: "h1", Integration: "crm", Tool: "create_contact", For: "Dana", Asked: now}}, nil
			},
			Pending: func() ([]feature.Pending, error) {
				return []feature.Pending{{ID: "f1", Name: "lab", Version: "1.0.0", RequestedBy: "mailto:dana", At: now}}, nil
			},
		}
	}
	for _, name := range []string{"dana", " DANA "} {
		items, err := List(src(name), now)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 0 {
			t.Errorf("%q is offered their own: %+v", name, items)
		}
	}
	if items, _ := List(src("sam"), now); !slices.Equal(sourcesOf(items), []string{"feature", "gateway"}) {
		t.Errorf("somebody else is offered %v", sourcesOf(items))
	}
}

// An install waiting for a second person links to where Make lists it, its
// "Waiting for a second person", not to the top of a page that lists it far
// below what it is for.
func TestAWaitingInstallLinksToWhereMakeListsIt(t *testing.T) {
	now := time.Now()
	items, err := List(everything(now, map[auth.Action]bool{auth.ActInstall: true}), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Source == "feature" && it.Href != "/make#make-waiting" {
			t.Errorf("the install waiting for a second person links to %q", it.Href)
		}
	}
}

// A record proposed for the security register is offered to whoever may
// approve records of its kind in the register's area, and to nobody else:
// not to somebody who may approve elsewhere, and not to its proposer. The
// item names the kind and the proposer and none of the record's own words.
func TestARegisterProposalIsOfferedToWhoeverMayApproveItsKind(t *testing.T) {
	now := time.Now()
	const resource = "/@compliance/register/sec_control"
	src := Sources{Name: "dana",
		Register: func() ([]Proposed, error) {
			return []Proposed{
				{ID: "0123456789abcdef0123456789abcdef", Kind: "Control", By: "control-tester",
					Why: "drafted from the access review", Resource: resource, At: now.Add(-time.Hour)},
				{ID: "fedcba9876543210fedcba9876543210", Kind: "Risk", By: "Dana",
					Resource: "/@compliance/register/sec_risk", At: now},
			}, nil
		}}
	src.May = func(act auth.Action, res string) bool {
		return act == auth.ActApprove && strings.HasPrefix(res, "/@compliance/register")
	}
	items, err := List(src, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("offered %+v; the proposer's own risk is not theirs to decide", items)
	}
	it := items[0]
	if it.Source != "register" || it.Commits != "writes" || it.Decide != "quilzo register proposals" ||
		!strings.Contains(it.What, "Control") || !strings.Contains(it.Why, "control-tester") ||
		it.Href != "/register/proposals#p-0123456789abcdef0123456789abcdef" {
		t.Errorf("the proposal is listed as %+v", it)
	}
	src.May = func(act auth.Action, res string) bool { return act == auth.ActApprove && res == "/" }
	if items, _ := List(src, now); len(items) != 0 {
		t.Errorf("approving on the site offered a register proposal: %+v", items)
	}
}

// A held call kept whole is listed with the hash that approves it and a
// link to where it is read, and the hash is of the whole call: its
// arguments, whom it is for and what the brand rules found.
func TestAHeldCallIsListedWithTheHashThatApprovesIt(t *testing.T) {
	now := time.Now()
	call := Held{ID: "gq_0123456789ab", Integration: "crm", Tool: "create_contact", For: "rae", Asked: now,
		Args: []byte(`{"name":"Ada"}`)}
	src := Sources{Name: "dana", May: func(auth.Action, string) bool { return true },
		Held: func() ([]Held, error) {
			return []Held{call, {ID: "gq_ba9876543210", Integration: "crm", Tool: "x", For: "sam", Asked: now}}, nil
		}}
	items, err := List(src, now)
	if err != nil || len(items) != 2 {
		t.Fatalf("%v %+v", err, items)
	}
	d, err := HeldDecision(call)
	if err != nil {
		t.Fatal(err)
	}
	it := items[0]
	if it.ID != call.ID {
		it = items[1]
	}
	if it.Surface != string(d.Digest()) || it.Decide != "quilzo integrations approve gq_0123456789ab --surface "+it.Surface ||
		it.Href != "/integrations/held#gq_0123456789ab" {
		t.Errorf("the held call is listed as %+v", it)
	}
	for _, other := range items {
		if other.ID == "gq_ba9876543210" && (other.Surface != "" || strings.Contains(other.Decide, "--surface")) {
			t.Errorf("a call not kept whole was given a hash: %+v", other)
		}
	}
	for _, changed := range []Held{
		{ID: call.ID, Integration: "crm", Tool: "create_contact", For: "rae", Args: []byte(`{"name":"Eve"}`)},
		{ID: call.ID, Integration: "crm", Tool: "create_contact", For: "sam", Args: call.Args},
		{ID: call.ID, Integration: "crm", Tool: "create_contact", For: "rae", Args: call.Args, Why: "it promises"},
		{ID: call.ID, Integration: "crm", Tool: "create_contact", For: "rae", App: "another", Args: call.Args},
		{ID: call.ID, Integration: "crm", System: "helpdesk", Tool: "create_contact", For: "rae", Args: call.Args},
		{ID: call.ID, Integration: "crm", Tool: "create_contact", For: "rae", Args: call.Args, Rules: []string{"the rule cap"}},
	} {
		if c, _ := HeldDecision(changed); c.Digest() == d.Digest() {
			t.Errorf("%+v hashes the same as the call shown", changed)
		}
	}
}

// A privileged change waiting for a second administrator is offered to
// whoever may grant, with its hash, and not to whoever asked for it unless
// they are the only administrator. It was on People and in `quilzo
// pending`, and not on the list of what waits for a person.
func TestAChangeWaitingForASecondAdministratorIsListed(t *testing.T) {
	now := time.Now()
	r := dual.Request{ID: "0a1b2c3d", Kind: dual.Setting, What: "allow inline script", By: "dana", At: now.Add(-time.Minute),
		State: dual.Waiting, Payload: []byte(`{"key":"site.js","value":"on"}`)}
	src := func(name string, grants, alone bool) Sources {
		return Sources{Name: name, Alone: alone,
			May:  func(act auth.Action, _ string) bool { return grants && act == auth.ActGrant },
			Dual: func() ([]dual.Request, error) { return []dual.Request{r}, nil }}
	}
	d, err := DualDecision(r)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := List(src("lee", true, false), now)
	if len(items) != 1 || items[0].Source != SourceDual || items[0].Surface != string(d.Digest()) ||
		items[0].Decide != "quilzo pending approve 0a1b2c3d --surface "+string(d.Digest()) || items[0].Commits != "grants" {
		t.Fatalf("listed for another administrator: %+v", items)
	}
	if items, _ := List(src("Dana", true, false), now); len(items) != 0 {
		t.Errorf("offered to whoever asked for it: %+v", items)
	}
	if items, _ := List(src("dana", true, true), now); len(items) != 1 {
		t.Errorf("not offered to the only administrator, who approves their own: %+v", items)
	}
	if items, _ := List(src("kim", false, false), now); len(items) != 0 {
		t.Errorf("offered to somebody who may not grant: %+v", items)
	}
	late := src("lee", true, false)
	if items, _ := List(late, now.Add(dual.Wait+time.Minute)); len(items) != 0 {
		t.Errorf("offered after it expired: %+v", items)
	}
	// Raised access is somebody else's to decide, even for the only
	// administrator, and says so.
	r = dual.Request{ID: "1b2c3d4e", Kind: dual.Elevate, What: "raise dana to publisher on /blog for 1 hour", By: "dana",
		At: now.Add(-time.Minute), State: dual.Waiting,
		Payload: []byte(`{"principal":"dana","role":"publisher","resource":"/blog","for":3600000000000}`)}
	if items, _ := List(src("dana", true, true), now); len(items) != 0 {
		t.Errorf("offered to whoever asked for their own access raised: %+v", items)
	}
	items, _ = List(src("lee", true, false), now)
	if len(items) != 1 || !strings.Contains(items[0].Why, "for themselves") || !strings.Contains(items[0].Why, "ends by itself") {
		t.Errorf("raised access listed as %+v", items)
	}
}

// A call held for a rule on an AI system that runs elsewhere is of that
// system, and of no integration, in the list and in what approving it
// signs; one held for more than one reason says each.
func TestAHeldCallOfASystemElsewhere(t *testing.T) {
	now := time.Now()
	call := Held{ID: "gq_0123456789ab", System: "helpdesk", Tool: "refund", For: "alice", App: "hd-agent", Asked: now,
		Args: []byte(`{"amount":900}`), Rules: []string{"the rule cap does not hold: amount is 900"}}
	items, err := List(Sources{Name: "dana", May: func(auth.Action, string) bool { return true },
		Held: func() ([]Held, error) { return []Held{call}, nil }}, now)
	if err != nil || len(items) != 1 || items[0].What != "refund by the AI system helpdesk" || items[0].Agent != "hd-agent" {
		t.Fatalf("%v %+v", err, items)
	}
	d, err := HeldDecision(call)
	if err != nil || d.Resource != "ai-system/helpdesk" || !strings.Contains(string(d.What), "amount is 900") {
		t.Errorf("%v %+v", err, d)
	}
	if got := call.Because(); got != call.Rules[0] {
		t.Errorf("because %q", got)
	}
	call.Integration, call.Why, call.Rules = "crm", "it promises", append(call.Rules, "the rule few")
	if got := call.Because(); got != "it promises; and the rule cap does not hold: amount is 900; and the rule few" {
		t.Errorf("because %q", got)
	}
	if call.On() != "on crm" || (Held{}).Because() != "" {
		t.Errorf("%q %q", call.On(), (Held{}).Because())
	}
}
