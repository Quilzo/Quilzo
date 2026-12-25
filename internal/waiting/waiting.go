// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package waiting is the one list of what waits for a person to decide:
// what agents are waiting on, tool calls held for a second person, an
// install or a feature an agent drafted, the change to the site waiting
// for approvals, a newsletter issue an agent proposed, memories held
// until somebody confirms them, records proposed for the security
// register, and what the security programme's record says has to be decided
// again: an exception that lapsed, a risk that got worse than it was when
// it was accepted.
//
// It was written twice, once for `quilzo approvals` and once for the
// admin's Approvals and Today, and the two drifted. A question asked too
// long ago to agree to was dropped from the command line and shown on the
// screen. The screen asked whether the person might decide what waited
// outside agent runs, and not whether the session might, so a read-only
// credential, or one confined to /blog or capped at reader, was offered a
// held call, an install, a newsletter issue and the review, and was
// refused each when it tried. The command line offered the review to
// anybody who could edit the draft, though approving it takes the publish
// permission. The same thing had a different name on each, and the review
// said it had waited since the moment the screen was opened.
//
// So the rules are here, once: which permission each source takes, asked
// of the session through Sources.May; that a read-only credential decides
// nothing; what each item is called and why it waits; when it is too old to
// agree to; and which runs may be let go ahead together. A surface says
// only where the records are and how to ask about the session in front of
// it. The command line is one such surface, and the admin, as `quilzo
// serve` builds it, reads the command line's list through a hook, so the
// two are the same list and not two that agree.
package waiting

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/memory"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Item is one thing waiting for a person to decide.
//
// The JSON is what `quilzo approvals --json` has always printed (source,
// agent, what, why, commits, since, decide); the keys added with the one
// list are left out when empty, so a script reading the old keys reads
// the same thing.
type Item struct {
	// Source is where it waits: run, gateway, feature, review, newsletter,
	// memory, register, programme, meeting or records.
	Source string `json:"source"`
	// Kind is what sort of wait a run's item is (agent.WaitAsk and the
	// rest), and review for what one person approved alone; empty for the
	// rest.
	Kind string `json:"kind,omitempty"`
	// ID is the waiting thing's own identifier where it has one: the held
	// call, the install request, the proposal, the memory.
	ID    string `json:"id,omitempty"`
	Agent string `json:"agent,omitempty"`
	What  string `json:"what"`
	Why   string `json:"why,omitempty"`
	// Commits is what deciding commits to, in CommitsOrder's words.
	Commits string    `json:"commits"`
	Since   time.Time `json:"since"`
	// Decide is the command that decides it, and Href the admin page that
	// does.
	Decide string `json:"decide"`
	Href   string `json:"href,omitempty"`
	// Surface is, for an action a run waits to have approved or a call
	// held at the gateway, the hash of what approving it lets happen
	// (StepDecision, HeldDecision), which the approval signs or types
	// back.
	Surface string `json:"surface,omitempty"`
	// For a run: which run and step, whether it waits in its own process,
	// whether it was asked too long ago to agree to, and how sure the
	// agent was of a question it asked.
	RunID      string `json:"run,omitempty"`
	Step       int    `json:"step,omitempty"`
	Live       bool   `json:"live,omitempty"`
	Expired    bool   `json:"expired,omitempty"`
	Confidence string `json:"confidence,omitempty"`
	// Batch is what makes two waiting actions the same, for letting
	// several go ahead together on the screen: what approving one lets
	// happen, which approval.Together puts under one signature. Empty for
	// anything that is decided one at a time.
	Batch string `json:"-"`
}

// CommitsOrder is what deciding commits to, most urgent first: a question
// holds a run up, and paying, deleting and publishing cannot be taken back.
var CommitsOrder = []string{"answers", "installs", "pays", "deletes", "publishes", "sends", "writes", "acts", "reads"}

// Held is a tool call held at the gateway until a second person decides.
type Held struct {
	ID, Integration, Tool string
	// System is the AI system that made it, when the register names it.
	// One held for a rule on its calls at another gateway has no
	// Integration.
	System string
	// For is whose call it is, and App the app that made it, when one did.
	For, App string
	Asked    time.Time
	// Args are the call's whole arguments, as JSON, and Why what the brand
	// rules found in them when that is why it was held: what approving it
	// lets happen (HeldDecision).
	Args json.RawMessage
	Why  string
	// Rules are the rules on the system's calls it does not meet, and how,
	// in words: what approving it lets it past.
	Rules []string
}

// On is what the call is on, in words: the integration it goes to, or the
// AI system that makes it elsewhere.
func (h Held) On() string {
	if h.Integration != "" {
		return "on " + h.Integration
	}
	return "by the AI system " + h.System
}

// Because is why it was held, in one sentence, or nothing when its tool is
// one a person approves call by call.
func (h Held) Because() string {
	why := h.Rules
	if h.Why != "" {
		why = append([]string{h.Why}, why...)
	}
	return strings.Join(why, "; and ")
}

// Proposal is a feature an agent drafted for a person to read and install.
type Proposal struct {
	ID, By, Title, Version, What, For string
	At                                time.Time
}

// Review is the change to the site waiting for approvals: the proposal for
// the draft as it stands, under the policy that says how many must agree
// and who counts as a person.
type Review struct {
	Policy   collab.Policy
	Proposal collab.Proposal
	KindOf   collab.KindOf
}

// Sources is where a surface keeps what waits, and how it asks about the
// session in front of it. A nil source has nothing waiting.
type Sources struct {
	// Name is who is looking.
	Name string
	// ReadOnly is a credential issued read-only. It decides nothing, so it
	// is offered nothing to decide: every decision here changes something.
	ReadOnly bool
	// May asks whether this session, with its own role cap, path and
	// limits, may take the action. Not whether the person may: the person
	// holding a right somewhere is not the credential in hand holding it.
	May func(act auth.Action, resource string) bool
	// Runs are the agent runs; MayDecide says whether this session may
	// decide what one waits for, which turns on more than a role (its
	// sponsor, approve on the agent or on what it would change); Writes
	// says whether a tool's step writes, as the manifest and the
	// integration offering it say.
	Runs      func() ([]agent.Record, error)
	MayDecide func(agent.Record) bool
	Writes    func(rec agent.Record, tool string) bool
	Held      func() ([]Held, error)
	Pending   func() ([]feature.Pending, error)
	Proposals func() ([]Proposal, error)
	// Review is nil, with no error, when nothing waits for review: the
	// draft is what is live, or there is no proposal for it.
	Review   func() (*Review, error)
	Issues   func() ([]newsletter.Issue, error)
	Memories func(memory.Filter) ([]memory.Entry, error)
	// Register is what waits on the security register's proposals ref
	// (internal/register): records a crew, a model or a person proposed,
	// which no figure reads until a person accepts them.
	Register func() ([]Proposed, error)
	// Due is what the security programme's record says somebody has to
	// decide again (internal/programme), apart from what waits for its
	// approval, which Register lists.
	Due func() ([]Due, error)
	// Commitments are the actions meetings' minutes say somebody agreed to,
	// each waiting for the person who did (internal/meeting).
	Commitments func() ([]Owed, error)
	// Minutes are the meetings with lines a note-taker proposed, waiting for
	// a keeper of the minutes to accept or strike them.
	Minutes func() ([]Drafted, error)
	// Kept are the collections an app's people keep records in, with some
	// that wait for a person before anybody else sees them.
	Kept func() ([]Kept, error)
	// Dual are the privileged changes waiting for a second administrator
	// (internal/dual), and Alone says the person looking is the only
	// administrator, who approves their own (dual.MayApprove).
	Dual  func() ([]dual.Request, error)
	Alone bool
}

// Kept is a collection with records nobody but their writer and the staff
// sees until a person has looked at them (internal/memberdata), and since
// when the first of them waits.
type Kept struct {
	Collection, Title string
	Count             int
	Since             time.Time
}

// Drafted is a meeting whose minutes a note-taker proposed, by its title,
// which a person typed, and how many lines wait.
type Drafted struct {
	Meeting, Title string
	Lines          int
	Since          time.Time
}

// Owed is a commitment from a meeting's minutes, waiting for the person who
// made it.
//
// It carries the meeting's title, which a person typed, and not what the
// commitment says, which a note-taker may have written: the list is a
// security surface, and a model's words do not become a line on it. What
// was agreed, and the words it came from, are read where it is answered.
type Owed struct {
	// Meeting is the meeting's id, Title its title and N the commitment's
	// number in it.
	Meeting, Title string
	N              int
	// Is is the principal it waits for.
	Is   string
	Made time.Time
}

// Due is something the security programme's record says has to be decided
// again: an exception past its day, a risk worse than it was when it was
// accepted, a number outside the appetite, an approval that lapsed or one
// given alone that nobody else has looked at.
type Due struct {
	// ID is the record, What says what to do about it and Why what is
	// wrong, both in code's words and the record's own reference.
	ID, What, Why string
	// Kind is review for something one person approved alone.
	Kind string
	// Act is what doing it takes, over Resource.
	Act      auth.Action
	Resource string
	// Not are the names of who may not, whatever they hold: whoever
	// approved something alone does not review their own approval.
	Not          []string
	Href, Decide string
	Since        time.Time
}

// Proposed is a record proposed for the security register, waiting for a
// person to accept or reject it.
//
// It carries what the list says and nothing the proposal holds: not its
// title or its values, which a model may have written, because the list is
// a security surface and a model's words do not become a name on one. The
// record itself is read where it is decided.
type Proposed struct {
	// ID is the record's identifier, and Kind its kind: Control, Risk.
	ID, Kind string
	// By is the agent that proposed it, by its machine name, or the
	// pseudonym of the person who did; Why is the line the proposing code
	// gave, which code writes and a person reads.
	By, Why string
	// Resource is what deciding it is asked about: the kind's place in the
	// register's area, where the permission to approve records of that
	// kind is held.
	Resource string
	At       time.Time
}

func (src Sources) may(act auth.Action, resource string) bool {
	return src.May != nil && src.May(act, resource)
}

// List is everything waiting that the session may decide, oldest first.
//
// A source that cannot be read leaves its items out and does not hide the
// rest. The error says which of runs or held calls could not be read, the
// two the command line has always refused to list without; whatever else
// fails to read has nothing listed from it, as before.
func List(src Sources, now time.Time) ([]Item, error) {
	if src.ReadOnly {
		return nil, nil
	}
	var out []Item
	var errs []error
	if src.Runs != nil {
		items, err := runItems(src, now)
		out = append(out, items...)
		errs = append(errs, err)
	}
	// A held tool call through the gateway is decided by whoever holds
	// approve over the store, but never by whoever it was held for, under
	// any spelling of their name (auth.SamePerson): compared exactly, the
	// call held for "Dana" was offered to dana.
	if src.Held != nil && src.may(auth.ActApprove, "/") {
		held, err := src.Held()
		errs = append(errs, err)
		for _, h := range held {
			if auth.SamePerson(h.For, src.Name) {
				continue
			}
			it := Item{Source: "gateway", ID: h.ID, Agent: firstNonEmpty(h.App, h.Integration),
				What: h.Tool + " " + h.On(), Why: "for " + h.For + ", held until a second person decides",
				Commits: "acts", Since: h.Asked, Href: "/integrations/held#" + h.ID,
				Decide: "quilzo integrations approve " + h.ID}
			if d, err := HeldDecision(h); err == nil {
				it.Surface = string(d.Digest())
				it.Decide += " --surface " + it.Surface
			}
			out = append(out, it)
		}
	}
	// An install waiting for a second person, and what agents drafted for
	// a person to read and install, for whoever may install one. The
	// person who asked for an install is not its second person, by the
	// rule `quilzo feature approve` refuses them by (auth.SamePerson).
	if src.may(auth.ActInstall, "/") {
		if src.Pending != nil {
			if pend, err := src.Pending(); err == nil {
				for _, p := range pend {
					if auth.SamePerson(p.RequestedBy, src.Name) {
						continue
					}
					title := firstNonEmpty(p.Card.Title, p.Name)
					what := "Install " + title + " " + p.Version
					if p.Rollback {
						what = "Roll " + title + " back to " + p.Version
					}
					// Linked to Make's "Waiting for a second person",
					// where it is decided: the top of Make is the site
					// builder, and the install was listed far below it.
					out = append(out, Item{Source: "feature", ID: p.ID, Agent: "feature " + p.Name, What: what,
						Why:     "risk " + p.Card.Risk + ": " + strings.Join(p.Card.Because, "; ") + "; asked by " + p.RequestedBy,
						Commits: "installs", Since: p.At, Href: "/make#make-waiting", Decide: "quilzo feature approve " + p.ID})
				}
			}
		}
		if src.Proposals != nil {
			if list, err := src.Proposals(); err == nil {
				for _, pr := range list {
					out = append(out, Item{Source: "feature", ID: pr.ID, Agent: pr.By, What: "Read " + pr.Title + " " + pr.Version,
						Why:     pr.What + ", proposed by an agent for " + pr.For + "; nothing is installed until you install it",
						Commits: "installs", Since: pr.At, Href: "/make/proposal?id=" + pr.ID, Decide: "quilzo feature proposals"})
				}
			}
		}
	}
	// A privileged change waiting for a second administrator, for whoever
	// may grant, and not for whoever asked for it unless they are the only
	// administrator: `config --accept-risk`, making somebody an
	// administrator, an administrator's token. It was listed by `quilzo
	// pending` and on People, and on neither Approvals nor `quilzo
	// approvals`, the list of what waits for a person.
	if src.Dual != nil && src.may(auth.ActGrant, "/") {
		if pend, err := src.Dual(); err == nil {
			for _, r := range pend {
				if dual.MayApprove(r, src.Name, src.Alone, now) != nil {
					continue
				}
				why := "asked by " + r.By + "; waits for a second administrator"
				if r.Kind == dual.Elevate {
					why = "asked by " + r.By + " for themselves; waits for another administrator, and ends by itself"
				}
				if r.Why != "" {
					why = clip(r.Why, 160) + "; " + why
				}
				it := Item{Source: SourceDual, Kind: r.Kind, ID: r.ID, Agent: r.By, What: r.What, Why: why,
					Commits: "grants", Since: r.At, Href: "/people#pending-" + r.ID, Decide: "quilzo pending approve " + r.ID}
				if sh, err := DualShows(r); err == nil {
					it.Surface = string(sh)
					it.Decide += " --surface " + it.Surface
				}
				out = append(out, it)
			}
		}
	}
	// The change to the site waiting for approvals, for whoever may give
	// one. An approval counts towards publishing, so it takes what
	// publishing takes: offering it to anybody who could edit the draft
	// offered it to people `quilzo review approve` then refused.
	if src.Review != nil && src.may(auth.ActPublish, "/") {
		if r, err := src.Review(); err == nil && r != nil {
			if it, ok := reviewItem(*r, src.Name, now); ok {
				out = append(out, it)
			}
		}
	}
	// A newsletter issue an agent proposed, for whoever may send it. It
	// was on the Newsletter screen and nowhere a person looks for what is
	// waiting on them.
	if src.Issues != nil && src.may(auth.ActPublish, "/") {
		if issues, err := src.Issues(); err == nil {
			for _, is := range issues {
				if is.State != newsletter.Proposed {
					continue
				}
				out = append(out, Item{Source: "newsletter", ID: is.Page, Agent: firstNonEmpty(is.By, "newsletter"),
					What:    "Send the issue “" + is.Subject + "”",
					Why:     firstNonEmpty(is.Note, "proposed from the page "+is.Page) + "; nothing is sent until a person sends it",
					Commits: "sends", Since: is.Proposed, Href: "/newsletter",
					Decide: "quilzo newsletter send " + is.Page + " --yes"})
			}
		}
	}
	// A memory held until somebody confirms it: one about the person
	// looking, or anybody's for an administrator, one item each. The
	// screen gathers them into one row (internal/admin); the command line
	// gives each its own line, because each is confirmed by its own ID.
	if src.Memories != nil {
		admin := src.may(auth.ActGrant, "/")
		f := memory.Filter{}
		if !admin {
			f.About = src.Name
		}
		if all, err := src.Memories(f); err == nil {
			for _, e := range all {
				if e.Held && (admin || e.About == src.Name) {
					out = append(out, Item{Source: "memory", ID: e.ID, Agent: e.Agent,
						What:    "Confirm or forget the memory " + e.ID,
						Why:     "learnt after reading somebody else's words, and not recalled until a person confirms it",
						Commits: "writes", Since: e.Created, Href: "/memory", Decide: "quilzo memory confirm " + e.ID})
				}
			}
		}
	}
	// A record proposed for the security register, for whoever may approve
	// records of its kind there, and not for the agent or the principal
	// that proposed it under their own name. A person's proposal names them
	// by their pseudonym, which this list cannot yet tell is the person
	// looking: until the map from pseudonym to person exists it is offered
	// to them, and the register refuses their decision (register.Accept).
	if src.Register != nil {
		list, _ := src.Register()
		for _, p := range list {
			if !src.may(auth.ActApprove, p.Resource) || auth.SamePerson(p.By, src.Name) {
				continue
			}
			why := "proposed by " + firstNonEmpty(p.By, "somebody unnamed")
			if p.Why != "" {
				why += ": " + clip(p.Why, 160)
			}
			out = append(out, Item{Source: "register", ID: p.ID, Agent: p.By,
				What:    "Accept or reject a proposed " + p.Kind + " record",
				Why:     why + "; nothing reaches the register until a person accepts it",
				Commits: "writes", Since: p.At, Href: "/register/proposals#p-" + p.ID,
				Decide: "quilzo register proposals"})
		}
	}
	// What the security programme's record says has to be decided again, for
	// whoever may raise the decision, or review the one there is.
	if src.Due != nil {
		list, _ := src.Due()
		for _, d := range list {
			if !src.may(d.Act, d.Resource) || slices.ContainsFunc(d.Not, func(name string) bool { return auth.SamePerson(name, src.Name) }) {
				continue
			}
			out = append(out, Item{Source: "programme", Kind: d.Kind, ID: d.ID, Agent: "programme", What: clip(d.What, 200), Why: clip(d.Why, 240),
				Commits: "writes", Since: d.Since, Href: d.Href, Decide: d.Decide})
		}
	}
	// A commitment, for the person the minutes say made it and nobody else:
	// not the organiser, not an administrator. Answering it is answering
	// for oneself, which no role grants (meeting.Meeting.AnswerCommitment).
	if src.Commitments != nil {
		owed, _ := src.Commitments()
		for _, o := range owed {
			if !auth.SamePerson(o.Is, src.Name) {
				continue
			}
			id := fmt.Sprintf("%s/%d", o.Meeting, o.N)
			out = append(out, Item{Source: "meeting", ID: id, Agent: "meeting",
				What:    fmt.Sprintf("Confirm or decline what the minutes of “%s” say you agreed to do", clip(o.Title, 120)),
				Why:     "commitment " + strconv.Itoa(o.N) + "; nothing is yours to do until you say it is",
				Commits: "answers", Since: o.Made, Href: fmt.Sprintf("/meetings/item/%s#c-%d", o.Meeting, o.N),
				Decide: fmt.Sprintf("quilzo meeting confirm %s %d", o.Meeting, o.N)})
		}
	}
	// Minutes a note-taker proposed, for whoever keeps the minutes: what a
	// model wrote about what people meant is not the minutes until a person
	// has read it.
	if src.Minutes != nil && src.may(auth.ActEditDraft, auth.AreaMeetings) {
		drafted, _ := src.Minutes()
		for _, d := range drafted {
			out = append(out, Item{Source: "meeting", ID: d.Meeting, Agent: "meeting",
				What: fmt.Sprintf("Accept or strike the minutes proposed for “%s”", clip(d.Title, 120)),
				Why: map[bool]string{true: "a line proposed by a note-taker; it is not in the minutes, and no action in it waits for anybody, until a person accepts it",
					false: fmt.Sprintf("%d lines proposed by a note-taker; none is in the minutes, and no action in them waits for anybody, until a person accepts it", d.Lines)}[d.Lines == 1],
				Commits: "writes", Since: d.Since, Href: "/meetings/item/" + d.Meeting + "#meeting-minutes",
				Decide: "quilzo meeting accept " + d.Meeting})
		}
	}
	// What an app's people wrote, or a job wrote for them, that others see
	// once a person has looked: one item for each collection, for whoever
	// works on what is kept in it.
	if src.Kept != nil {
		kept, err := src.Kept()
		if err != nil {
			errs = append(errs, err)
		}
		for _, k := range kept {
			if k.Count == 0 || !src.may(auth.ActEditDraft, auth.DataResource(k.Collection)) {
				continue
			}
			what, why := fmt.Sprintf("Look at %d records in “%s”", k.Count, clip(k.Title, 80)), "nobody but their writers and your staff sees them until a person lets them be seen"
			if k.Count == 1 {
				what, why = fmt.Sprintf("Look at a record in “%s”", clip(k.Title, 80)), "nobody but its writer and your staff sees it until a person lets it be seen"
			}
			out = append(out, Item{Source: "records", ID: k.Collection, Agent: "app data", What: what, Why: why,
				Commits: "publishes", Since: k.Since, Href: "/member-records/in/" + k.Collection + "?waiting=yes",
				Decide: "quilzo memberdata records " + k.Collection + " --waiting"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out, errors.Join(errs...)
}

// runItems is what runs wait for that the session may decide.
//
// A question asked too long ago to agree to is listed, and marked: it still
// holds its run up, and the command line used to leave it out, so a run
// waited unseen there while the screen showed it.
func runItems(src Sources, now time.Time) ([]Item, error) {
	runs, err := src.Runs()
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, rec := range runs {
		w := rec.Trace.Waiting
		if w == nil || rec.Eval != "" {
			continue
		}
		// One waiting in its own process is listed while that process is
		// alive to take the answer.
		if w.Live && rec.Ended(now) {
			continue
		}
		if src.MayDecide == nil || !src.MayDecide(rec) {
			continue
		}
		writes := src.Writes != nil && src.Writes(rec, w.Action.Tool)
		it := Item{Source: "run", Kind: w.Kind, Agent: rec.Agent, RunID: rec.ID, Step: w.N,
			Since: w.Since, Live: w.Live, Href: "/agents/run/" + rec.ID,
			Expired: now.Sub(w.Since) > agent.PendingTTL,
			Commits: agent.CommitOf(w.Action, w.Why, w.Kind, writes),
			Why:     clip(firstNonEmpty(w.Why, rec.Goal), 240),
			Decide:  fmt.Sprintf("quilzo agent approve %s %d", rec.ID, w.N)}
		what := w.Action.Name()
		switch w.Kind {
		case agent.WaitQuestion:
			var asks, names []string
			low := 1.0
			for _, q := range w.Questions {
				asks = append(asks, q.Ask)
				names = append(names, q.Name+"=…")
				low = min(low, q.Confidence)
			}
			it.What = "Answer: " + strings.Join(asks, "; ")
			it.Confidence = fmt.Sprintf("%.2f", low)
			it.Decide = fmt.Sprintf("quilzo agent answer %s %d %s", rec.ID, w.N, strings.Join(names, " "))
		case agent.WaitReview:
			it.What = what + ", which the reviewer refused"
		default:
			it.What = what
		}
		// An action is approved over the hash of what it is, so the
		// command carries it, and the same thing waiting in several runs
		// is the same surface. Several runs may be let go ahead together
		// only on the same action that merely reads or acts, asked first
		// and still fresh. A step that cannot be written down keeps the
		// command without a hash, which says why.
		if d, ok, derr := StepDecision(rec); derr == nil && ok {
			it.Surface = string(d.Digest())
			it.Decide = fmt.Sprintf("quilzo agent approve %s %d --surface %s", rec.ID, w.N, it.Surface)
			// Nor an exception to a rule, which is decided on its own.
			if agent.Batchable(it.Commits) && w.Kind == agent.WaitAsk && !it.Expired && len(w.Rules) == 0 {
				it.Batch = string(d.What)
			}
		}
		out = append(out, it)
	}
	return out, nil
}

// reviewItem is the change waiting for approvals, when name may still give
// one: never its author or whoever else asked for it (collab.Policy.
// Requested), nor somebody who already has, nor somebody the approvers
// named leave out (collab.Policy.Counts), and only while the policy is not
// yet met.
func reviewItem(r Review, name string, now time.Time) (Item, bool) {
	prop := r.Proposal
	if r.Policy.Requested(prop, name) || !r.Policy.Counts(name) {
		return Item{}, false
	}
	for _, a := range prop.Approvals {
		if a.Content == prop.Content && a.Holds && auth.SamePerson(a.By, name) {
			return Item{}, false
		}
	}
	d := r.Policy.Evaluate(prop, r.KindOf, now)
	if d.Allowed {
		return Item{}, false
	}
	// Said as a number of approvals even when only the rule about a model's
	// work applies, so it does not read "0 of 0 approvals" beside a
	// refusal.
	need := max(r.Policy.Required, r.Policy.RequiredHumans, 1)
	// Since it was proposed, not since somebody looked.
	since := now
	if prop.CreatedAt > 0 {
		since = time.Unix(prop.CreatedAt, 0).UTC()
	}
	it := Item{Source: SourceReview, Agent: firstNonEmpty(prop.Author, "content"),
		What:    "Approve the change to the site",
		Why:     fmt.Sprintf("%d of %d approvals; %s", d.Have, need, clip(prop.Message, 160)),
		Commits: "publishes", Since: since, Href: "/review", Decide: "quilzo review approve"}
	if rd, err := ReviewDecision(prop); err == nil {
		it.Surface = string(rd.Digest())
		it.Decide += " --surface " + it.Surface
	}
	return it, true
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// clip shortens s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return plaintext.Clip(s, n-len("…"), "…")
}
