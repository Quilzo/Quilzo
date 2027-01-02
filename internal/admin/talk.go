// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/skill"
	"github.com/quilzo/quilzo/internal/theme"
)

// The assistant: a conversation that builds the site, beside the site.
//
// internal/buildchat holds what a conversation is and what an answer may
// ask for. This is what runs a turn: it asks the model, holds the answer to
// what the person may do, tries the site with the change in it, and writes
// the draft. Every write here is one a person could make from the screens,
// under the same checks, and none of them publishes.
//
// # The order, and why the trying comes first
//
// The change is made to a copy, the copy is checked as a publish would check
// it and its pages opened as a visitor would open them, and only then is the
// draft written. When the trying finds something, the model that caused it
// is shown what was found and answers once more. Once, and then once by the
// owner's stronger model when there is one (Stronger): a model that repairs
// its repairs is what people describe paying for.

// Picture is one part of a page as it is drawn.
type Picture struct {
	Image []byte
	// Part of Parts, from the top.
	Part, Parts int
}

// Assist is the assistant.
type Assist struct {
	// Model is the model a person writes with: the gateway's, charged to
	// them as well as to the assistant, when there is one. A nil model means
	// none is configured, which is a complete configuration, and the screen
	// says so rather than offering a box that cannot answer.
	Model func(person string) (assist.Model, error)
	// Stronger is another model the owner has connected, dearer than the
	// one given, for when that one is stuck: charged as Model is, so it is
	// within the same limits. Nil, or an answer of nil, is none.
	Stronger func(person string, than assist.Model) assist.Model
	// Talks keeps the conversations.
	Talks *buildchat.Store
	// Facts is what a model is told about the site beside its pages. The
	// menus, the look and what is published are filled in here.
	Facts func() buildchat.Facts
	// Save writes pages into the draft, merged with whatever landed since
	// the commit they were read from, and returns the draft's new commit.
	Save func(pages map[string]any, message, author, read string) (commit string, err error)
	// Record marks pages as model-generated, and returns what their records
	// said before; Unrecord puts those back.
	Record   func(pages []string, model, author string) (was map[string]provenance.Record, err error)
	Unrecord func(was map[string]provenance.Record) error
	// Check tries the pages as a site: every content check a publish makes,
	// and the named pages opened as a visitor would open them. It writes
	// nothing anybody can see.
	Check func(pages map[string]any, open []string) (Tried, error)
	// Try uses a page as a visitor would, on a site with these pages, in a
	// copy that is thrown away, and answers with what was on it after. See
	// takes a picture of one. Nil where there is nothing to do it with.
	Try func(pages map[string]any, page string, do []buildchat.Doing, by Actor, model string) (string, error)
	See func(ctx context.Context, pages map[string]any, page string, phone bool, part int) (Picture, error)
	// Prove uses the pages a change touched as their visitors will, before
	// it is called done: each opened at a computer's width and a phone's,
	// what is pressed and what is filled in on them tried, and the ones for
	// people with an account asked for by somebody without one.
	Prove func(ctx context.Context, pages map[string]any, open []string, by Actor, model string) (Tried, error)
	// Sees says whether a picture can be taken here now; nil is whenever
	// See is there.
	Sees func() bool
	// Abilities is what can be done for a person beside changing the site,
	// for the model to ask for, and Work does it: see talkuse.go. Answer
	// hands a person's yes or no to what a turn's work waits for, taken
	// for exactly what its hash is of.
	Abilities func(by Actor, reads bool) []buildchat.Ability
	Work      func(ctx context.Context, w Work) (Worked, error)
	Answer    func(run string, step int, shows string, yes bool, by Actor) error
	// Skills is how kinds of work are done here. Nil when the site keeps
	// none.
	Skills *skill.Store
	// Timeout bounds one call to a model. Zero means AssistTimeout.
	Timeout time.Duration

	mu      sync.Mutex
	running map[string]context.CancelFunc
	people  map[string]int
	waiting map[string]chan struct{}
	// asking are the turns that wait for their person's yes or no, by the
	// conversation, with whose they are.
	asking map[string]string
}

// Tried is what trying a site found.
type Tried struct {
	Found []Trouble
	// Opened is how many pages were opened, and Drawn says they were drawn
	// at the width of a computer and of a phone.
	Opened int
	Drawn  bool
}

// Trouble is one thing found wrong.
type Trouble struct {
	buildchat.Finding
	// Fix says a model can put it right. An address left blank for the
	// person is not one: a model asked to would have to make it up.
	Fix bool
}

func (t Trouble) words() string {
	if t.Page != "" {
		return t.Page + ": " + t.Detail
	}
	return t.Detail
}

const (
	// AssistTimeout is how long one call to a model may take. A bound rather
	// than none, because the model is on the other side of a network.
	AssistTimeout = assist.LengthTimeout + time.Minute
	// turnTimeout bounds a whole turn: the calls, the reading, the trying
	// and any time spent waiting for the person.
	turnTimeout = time.Hour
	// maxTalking bounds the turns one person has under way at once, and
	// maxAsking those with the ones that wait for that person.
	maxTalking, maxAsking = 2, 8
	// maxRounds bounds the times a model may ask to be shown more pages.
	maxRounds = 2
)

// errManyTalking is a person with too much under way.
var (
	errManyTalking = errors.New("two of your conversations are being answered already; wait for one of them")
	errManyAsking  = errors.New("eight of your conversations wait for you to say yes or no. Open one of them, and answer it first")
)

// begin takes a place for a turn.
func (a *Assist) begin(person, id string, cancel context.CancelFunc) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running == nil {
		a.running, a.people = map[string]context.CancelFunc{}, map[string]int{}
	}
	if _, busy := a.running[id]; busy {
		return buildchat.ErrBusy
	}
	// One that waits for an answer keeps no model busy. Two that somebody had
	// left unanswered kept them from asking anything else for an hour, and
	// told them to wait.
	asking := 0
	for _, whose := range a.asking {
		if whose == person {
			asking++
		}
	}
	switch {
	case a.people[person]-asking >= maxTalking:
		return errManyTalking
	case a.people[person] >= maxAsking:
		return errManyAsking
	}
	a.running[id] = cancel
	a.people[person]++
	return nil
}

// again keeps the place of a turn that is followed at once by another.
func (a *Assist) again(id string, cancel context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running[id] = cancel
}

func (a *Assist) end(person, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.running, id)
	delete(a.asking, id)
	if a.people[person]--; a.people[person] <= 0 {
		delete(a.people, person)
	}
}

// asks says that a turn waits for its person, or does no more.
func (a *Assist) asks(person, id string, waits bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !waits {
		delete(a.asking, id)
		return
	}
	if a.asking == nil {
		a.asking = map[string]string{}
	}
	a.asking[id] = person
}

// stop asks a turn to stop, and reports whether there was one to ask.
func (a *Assist) stop(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel, ok := a.running[id]
	if ok {
		cancel()
	}
	return ok
}

// StopAll asks every turn being answered to stop, and waits until each has
// written down that it did, or for as long as it is given: the program is
// ending, and a conversation left saying "answering" is answered by nobody.
func (a *Assist) StopAll(within time.Duration) {
	if a == nil {
		return
	}
	a.mu.Lock()
	for _, cancel := range a.running {
		cancel()
	}
	a.mu.Unlock()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		a.mu.Lock()
		left := len(a.running)
		a.mu.Unlock()
		if left == 0 {
			return
		}
	}
}

// changed is closed the next time a conversation changes, so that a page
// showing it is told at once instead of asking again and again.
func (a *Assist) changed(id string) <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.waiting == nil {
		a.waiting = map[string]chan struct{}{}
	}
	ch, ok := a.waiting[id]
	if !ok {
		ch = make(chan struct{})
		a.waiting[id] = ch
	}
	return ch
}

func (a *Assist) tell(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ch, ok := a.waiting[id]; ok {
		close(ch)
		delete(a.waiting, id)
	}
}

func (a *Assist) talking(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.running[id]
	return ok
}

// draftFor is the draft as a person may read it, with the commit it is and
// every page there is. mine has an id on every section.
func (s *Server) draftFor(p principal) (base string, all, mine map[string]any, err error) {
	base = s.Store.GetRef(site.RefDraft)
	if base == "" {
		base = s.Store.GetRef(site.RefLive)
	}
	all = map[string]any{}
	if base != "" {
		if all, err = site.PagesAt(s.Store, base); err != nil {
			return "", nil, nil, err
		}
	}
	return base, all, buildchat.WithIDs(s.readable(p, all)), nil
}

// readable is the pages this person may read. What a model is sent is what
// the person could have copied out themselves.
func (s *Server) readable(p principal, pages map[string]any) map[string]any {
	out := make(map[string]any, len(pages))
	for name, body := range pages {
		if s.allows(p, auth.ActView, pageResource(name)) {
			out[name] = body
		}
	}
	return out
}

// mayEdit is why a person may not write a page as it would be, "" when
// they may.
func (s *Server) mayEdit(p principal, name string, body any) string {
	if !s.allows(p, auth.ActEditDraft, pageResource(name)) {
		return "you may not edit that page"
	}
	if body == nil {
		return ""
	}
	return cmp.Or(s.fieldsLimit(p, auth.ActEditDraft, name, body), s.hiddenReuse(p, name, body))
}

// startTurn answers a turn in the background. The page that asked is
// answered at once and shows the answer when it comes.
func (s *Server) startTurn(p principal, talk *buildchat.Talk, n int, m assist.Model) error {
	ctx, cancel := context.WithTimeout(assist.AtLength(context.Background()), turnTimeout)
	if err := s.Assist.begin(p.Name, talk.ID, cancel); err != nil {
		cancel()
		return err
	}
	go func() {
		// Told last, once the answer is kept and the place is free.
		defer s.Assist.tell(talk.ID)
		defer s.Assist.end(p.Name, talk.ID)
		for {
			next := s.answerTurn(ctx, p, talk, n, m)
			cancel()
			if next == nil {
				return
			}
			// What the person said too late for one answer is the next thing
			// to answer, in the same place.
			talk, n = next, len(next.Turns)
			ctx, cancel = context.WithTimeout(assist.AtLength(context.Background()), turnTimeout)
			s.Assist.again(talk.ID, cancel)
			s.Assist.tell(talk.ID)
		}
	}()
	return nil
}

// TalkOnce puts one thing to the assistant and gives the turn as it ended: the
// conversation the Assistant screen has, for somebody with no screen to wait
// at (quilzo eval jobs).
func (s *Server) TalkOnce(ctx context.Context, by Actor, mode buildchat.Mode, asked string) (buildchat.Turn, error) {
	p := principal{Name: by.Name, Role: by.Role, Scope: by.Scope, Limits: by.Limits}
	m, err := s.assistModelFor(p)
	if err == nil && m == nil {
		err = errors.New("no model is set up, so there is nothing to ask")
	}
	if err != nil {
		return buildchat.Turn{}, err
	}
	talk, err := buildchat.NewTalk(p.Name, time.Now().UTC())
	if err != nil {
		return buildchat.Turn{}, err
	}
	if _, err := talk.Say(mode, asked, "", nil, 0, talk.Started); err != nil {
		return buildchat.Turn{}, err
	}
	if err := s.Assist.Talks.Create(talk); err != nil {
		return buildchat.Turn{}, err
	}
	ctx, cancel := context.WithTimeout(assist.AtLength(ctx), turnTimeout)
	defer cancel()
	if err := s.Assist.begin(p.Name, talk.ID, cancel); err != nil {
		return buildchat.Turn{}, err
	}
	defer s.Assist.end(p.Name, talk.ID)
	s.answerTurn(ctx, p, talk, 1, m)
	if talk, err = s.Assist.Talks.Get(p.Name, talk.ID); err != nil {
		return buildchat.Turn{}, err
	}
	return *talk.Turn(1), nil
}

// answerTurn answers turn n and keeps the answer. It returns the
// conversation with another turn in it when the person has said something
// the answer did not take in.
func (s *Server) answerTurn(ctx context.Context, p principal, talk *buildchat.Talk, n int, m assist.Model) *buildchat.Talk {
	run := &turnRun{s: s, p: p, talk: talk, t: *talk.Turn(n), m: m}
	run.answer(ctx)
	run.t.Step, run.t.Cost = "", run.cost
	run.t.Ended = time.Now().UTC()
	more := false
	next, err := s.Assist.Talks.Update(p.Name, talk.ID, func(k *buildchat.Talk) error {
		at := k.Turn(n)
		if at == nil {
			return nil
		}
		// What was added is what the store has: some may have come since.
		later := at.Later
		// What was taken for the model and never given to it is not read.
		for i, left := len(later)-1, len(run.unread); i >= 0 && left > 0; i-- {
			if later[i].Read {
				later[i].Read = false
				left--
			}
		}
		*at = run.t
		at.Later = later
		k.Changed = run.t.Ended
		if at.State == buildchat.Stopped || at.State == buildchat.Failed || run.partly != "" {
			return nil
		}
		at.Later = slices.DeleteFunc(slices.Clone(later), func(l buildchat.Later) bool { return !l.Read })
		var rest []string
		for _, l := range later {
			if !l.Read {
				rest = append(rest, l.Words)
			}
		}
		if len(rest) == 0 {
			return nil
		}
		if _, err := k.Say(at.Mode, plaintext.Clip(strings.Join(rest, "\n\n"), buildchat.MaxAsked, ""), at.Page, nil, 0, run.t.Ended); err != nil {
			at.Later = later
			return nil
		}
		more = true
		return nil
	})
	// A conversation removed while it was being answered has nowhere to
	// keep the answer. What the answer did to the draft is in the draft's
	// history, as every change is.
	if err != nil {
		if !errors.Is(err, buildchat.ErrNotFound) {
			s.auditPub(p, "assist.unsaved", "/", map[string]string{"conversation": talk.ID})
		}
		return nil
	}
	if !more {
		return nil
	}
	return next
}

// turnRun is one turn being answered.
type turnRun struct {
	s    *Server
	p    principal
	talk *buildchat.Talk
	t    buildchat.Turn
	m    assist.Model

	base      string
	all, mine map[string]any
	live      map[string]any
	facts     buildchat.Facts
	// rules is what always and never happens here.
	rules house.Rules

	// next is mine with the answer's edits made. menus is the changes to the
	// menus, look the look asked for, and pkg the package.
	next  map[string]any
	menus []buildchat.MenuEdit
	// design is the whole new look decided in this turn, and designFor what
	// was asked of it.
	design    *feature.Design
	designFor string
	look      buildchat.Look
	pkg       json.RawMessage
	// refused is what may not be done, wrong what did not fit the page, and
	// missed all that was asked for and not made, for the person.
	refused, missed []string
	wrong           []buildchat.Miss
	made, on        map[string]bool
	count           int // the edits made
	tried           Tried
	// was is what was found wrong before the turn changed anything, by the
	// pages opened to find it.
	was map[string]map[buildchat.Finding]bool
	// private is what was read for the turn that is not published, and
	// cost what its model calls came to, in millionths of the currency.
	private []string
	cost    int64
	// read is what tools brought back in this turn, as the model was shown it.
	read []string

	// tools is the turn while it is answered with tools (talkloop.go), doing
	// what it is at, and unread what the person has added that the model has
	// not been given. partly is why it ended before it was done.
	tools  *toolTurn
	doing  string
	unread []string
	partly string
}

// writingDraft is what a turn is doing from when it may have changed it.
const writingDraft = "Writing the draft"

// step says what the turn is doing, to whoever has the page open. A turn
// worked on with tools is given what the person has added since, here,
// where the conversation is read and written anyway.
func (r *turnRun) step(words string) {
	r.doing = words
	_, _ = r.s.Assist.Talks.Update(r.p.Name, r.talk.ID, func(k *buildchat.Talk) error {
		if at := k.Turn(r.t.N); at != nil && at.State == buildchat.Working {
			at.Step = words
			if r.tools != nil {
				at.Say, at.Steps = r.t.Say, r.t.Steps
				r.unread = append(r.unread, at.Unread()...)
				r.t.Later = slices.Clone(at.Later)
			}
		}
		return nil
	})
	r.s.Assist.tell(r.talk.ID)
}

func (r *turnRun) fail(err error) {
	if r.s.Desk != nil {
		err = errors.New(assistantSaid(err))
	}
	r.t.State, r.t.Problem = buildchat.Failed, plaintext.Clip(err.Error(), 1000, "…")
}

func (r *turnRun) answer(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			what := "nothing was changed"
			if r.t.After != "" {
				what = "the draft may have been changed already: look at the draft's history"
			}
			r.fail(errors.New("something went wrong inside Quilzo, and " + what))
			r.s.auditPub(r.p, "assist.crash", "/", map[string]string{"conversation": r.talk.ID})
		}
	}()
	err := r.work(ctx)
	switch {
	case err == nil:
	case r.keepPart(ctx, err):
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		r.t.State = buildchat.Stopped
	case errors.Is(err, context.DeadlineExceeded):
		r.fail(errors.New("the model took too long to answer; ask again, or ask for less at once"))
	default:
		r.fail(err)
	}
	if r.t.State == buildchat.Working {
		r.t.State = buildchat.Said
	}
}

func (r *turnRun) work(ctx context.Context) (err error) {
	s := r.s
	r.step("Reading the site")
	if r.base, r.all, r.mine, err = s.draftFor(r.p); err != nil {
		return err
	}
	if r.live, err = s.liveNow(); err != nil {
		return err
	}
	r.next = r.mine
	ctx = dataclass.WithFloor(ctx, dataclass.Fixed(r.floor()))

	var gone []string
	pointed := len(r.t.Marks)
	r.t.Marks, gone = buildchat.Place(r.t.Marks, r.mine)
	if len(r.t.Marks) == 0 && pointed > 0 {
		return errors.New("what you pointed at is not there any more: " + strings.Join(gone, "; "))
	}
	r.facts = s.factsFor(r.p, r.live)
	if r.rules, err = s.houseRules(); err != nil {
		return err
	}
	r.facts.Rules = r.rules.Told()
	if s.Assist.Work != nil && s.Assist.Abilities != nil {
		r.facts.Abilities = s.Assist.Abilities(r.p.actor(), r.t.Mode != buildchat.Change)
	}
	if s.Assist.Skills != nil {
		on, _, err := s.Assist.Skills.Ready()
		if err != nil {
			r.refused = append(r.refused, "choosing a skill, because "+err.Error())
		}
		for _, k := range on {
			r.facts.Skills = append(r.facts.Skills, buildchat.SkillLine{Name: k.Name, For: k.Description})
		}
	}

	// A site with nothing in it is built whole, by what builds whole sites:
	// its pages, menu, contact form and look are one package, read and
	// agreed to as one.
	if len(r.all) == 0 && r.t.Mode == buildchat.Change && s.Features != nil && s.Features.Site != nil && r.facts.MayInstall &&
		r.rules.ForbidsKind("features") == "" {
		return r.newSite(ctx)
	}

	if took, err := r.loop(ctx); took {
		return err
	}
	// A model that takes no tools answers in one JSON object.
	ask := buildchat.Ask{Facts: r.facts, Pages: r.mine, Talk: r.talk, Turn: &r.t}
	ask.Opened = r.named()
	r.step("Asking the model")
	ans, err := r.ask(ctx, ask)
	if err != nil {
		return err
	}
	if ans, err = r.shown(ctx, &ask, ans); err != nil {
		return err
	}
	if ans, ctx, err = r.use(ctx, &ask, ans); err != nil {
		return err
	}
	r.t.Say, r.t.Plan = ans.Say, ans.Plan
	r.refused = append(r.refused, ans.Left...)
	r.wants(ans.Connect)
	r.t.Keep, r.t.Rule = ans.Keep, ans.Rule
	if ans.Rule != nil {
		if err := r.s.ruleKnown(r.p, ans.Rule.Rule, house.Rule{}); err != nil {
			r.t.Rule = nil
			r.refused = append(r.refused, "the rule it wrote: "+err.Error())
		}
	}

	switch {
	case r.t.Mode == buildchat.Discuss, r.t.Mode == buildchat.Plan:
		if ans.Changes() {
			r.t.LeftOut = append(r.t.LeftOut, "the changes it also sent, because you asked it to change nothing yet")
		}
		r.t.State = buildchat.Said
		if r.t.Mode == buildchat.Plan && len(ans.Plan) > 0 {
			r.t.State = buildchat.Planned
		}
		return nil
	case !ans.Changes():
		r.t.LeftOut = r.refused
		r.answered()
		return nil
	}

	r.take(ans)
	trouble, err := r.check(ctx)
	if err != nil {
		return err
	}
	for n := 0; len(trouble) > 0 && (n == 0 || n == 1 && r.help()); n++ {
		r.step("Putting right what the check found")
		ask.Pages, ask.Trouble = r.next, trouble
		keep := *r
		again, aerr := r.ask(ctx, ask)
		if aerr != nil && n == 1 {
			r.noHelp(aerr)
		}
		if aerr == nil && again.Changes() {
			r.wrong = nil
			r.take(again)
			// What the first answer could not do and the second did not do
			// either is still not done. Forgotten, it read as put right.
			for _, m := range keep.wrong {
				if !r.made[m.What] {
					r.wrong = append(r.wrong, m)
				}
			}
			// The second answer is used only when it leaves less wrong than
			// the first did.
			left, terr := r.check(ctx)
			if terr != nil || len(left) >= len(trouble) {
				r.back(keep)
			} else {
				trouble, r.t.Mended = left, true
				if again.Say != "" {
					r.t.Say = again.Say
				}
			}
		} else if errors.Is(aerr, context.Canceled) {
			return aerr
		}
	}
	return r.finish(ctx)
}

// back makes the change what it was, for when what was made after it is no
// better. What it cost stays spent.
func (r *turnRun) back(to turnRun) {
	r.next, r.menus, r.look, r.pkg, r.tried = to.next, to.menus, to.look, to.pkg, to.tried
	r.refused, r.wrong, r.missed, r.made, r.on, r.count = to.refused, to.wrong, to.missed, to.made, to.on, to.count
	r.t.Look, r.t.Menus, r.t.Offer, r.t.Say, r.t.Model = to.t.Look, to.t.Menus, to.t.Offer, to.t.Say, to.t.Model
	r.t.Mended, r.t.Drawn = to.t.Mended, to.t.Drawn
}

// check tries the change and then uses it as its visitors will, and returns
// what a model could put right.
func (r *turnRun) check(ctx context.Context) ([]string, error) {
	trouble, err := r.try(ctx)
	if err != nil {
		return nil, err
	}
	known := len(r.tried.toFix())
	all, err := r.prove(ctx)
	if err != nil {
		return nil, err
	}
	return append(trouble, all[known:]...), nil
}

// help puts the owner's stronger model in the place of the one that could
// not put it right, once in a turn, and reports whether there is one.
func (r *turnRun) help() bool {
	if r.s.Assist.Stronger == nil || r.t.Helper != "" {
		return false
	}
	m := r.s.Assist.Stronger(r.p.Name, r.m)
	if m == nil {
		return false
	}
	r.m, r.t.Helper = m, assist.ServedBy(m)
	r.step("That did not come right. Asking your other model, " + r.t.Helper)
	return true
}

// noHelp says the other model could not be asked: over a budget, or down.
func (r *turnRun) noHelp(err error) {
	r.refused = append(r.refused, "putting the rest right with your other model, "+r.t.Helper+": "+
		plaintext.Clip(strings.TrimSuffix(err.Error(), "."), 400, "…"))
	r.t.Helper = ""
}

// answered ends a turn that changed nothing: with what was said, or with a
// plan for the person to agree to.
func (r *turnRun) answered() {
	r.t.State = buildchat.Said
	if len(r.t.Plan) > 0 {
		r.t.State = buildchat.Planned
	}
	switch {
	case r.t.Say != "":
	case len(r.t.Connect) > 0:
		r.t.Say = "This works with a service that is not connected yet. Connect it, and I carry on from there."
	case r.t.Keep != nil:
		r.t.Say = "I wrote down how that is done. Read it, and turn it on if it is right."
	case r.t.Rule != nil:
		r.t.Say = "I wrote that down as a rule. Read what holds it, and keep it if it is right."
	case len(r.t.Plan) == 0 && len(r.refused) > 0:
		r.t.Say = "I did not get that done."
	case len(r.t.Plan) == 0:
		r.t.Say = "I have nothing to change for that. Tell me a little more about what you want."
	}
}

// ask asks the model once, and once more when its answer cannot be read.
func (r *turnRun) ask(ctx context.Context, a buildchat.Ask) (*buildchat.Answer, error) {
	limit := r.s.Assist.Timeout
	if limit <= 0 {
		limit = AssistTimeout
	}
	system, user := buildchat.SystemPrompt(section.Kinds()), a.Request()
	r.t.Model = assist.ServedBy(r.m)
	var bad error
	for range 2 {
		if bad != nil {
			user += "\nYour last answer could not be used (" + bad.Error() + "). Answer with one complete JSON object. If it was too long, make fewer changes and say what is left to do.\n"
		}
		raw, by, used, cost, err := func() (string, string, assist.Usage, int64, error) {
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			return assist.Answered(assist.Patient(ctx), r.m, system, user)
		}()
		r.t.TokensIn += used.In
		r.t.TokensOut += used.Out
		r.cost += cost
		if err != nil && !assist.Halted(err) {
			return nil, err
		}
		r.t.Model = by
		r.t.Asks++
		var ans *buildchat.Answer
		if err == nil {
			ans, err = buildchat.ReadAnswer(raw)
		}
		if err == nil {
			return ans, nil
		}
		bad = err
	}
	return nil, bad
}

// take makes an answer's changes to the copy.
func (r *turnRun) take(ans *buildchat.Answer) {
	kinds := map[string]bool{}
	for _, k := range section.Kinds() {
		kinds[k.Name] = true
	}
	lim := buildchat.Limits{Kinds: kinds, May: func(page string) string {
		if why := r.s.leftAlone(r.rules, page); why != "" {
			return why
		}
		return r.s.mayEdit(r.p, page, nil)
	}, Heard: r.heard()}
	if !r.t.Anywhere {
		for _, m := range r.t.Marks {
			lim.Only = append(lim.Only, buildchat.Spot{Page: m.Page, Section: m.Section})
		}
	}
	did := buildchat.Apply(r.next, ans.Edits, lim)
	next := did.Pages
	r.refused, r.wrong, r.made, r.on = append(r.refused, did.Refused...), append(r.wrong, did.Wrong...), did.Made, did.On
	r.count = did.Count
	// As the page would be, since a credential may be limited to a kind of
	// page or a language, and an edit can change which one a page is.
	for _, c := range buildchat.Diff(r.next, next) {
		if why := r.s.mayEdit(r.p, c.Page, next[c.Page]); why != "" {
			r.refused = append(r.refused, c.Page+": "+why)
			if was, had := r.next[c.Page]; had {
				next[c.Page] = was
			} else {
				delete(next, c.Page)
			}
		}
	}
	r.next = next

	pointed := len(lim.Only) > 0
	if !ans.Look.Empty() {
		if why := r.rules.ForbidsKind("look"); why != "" {
			r.refused = append(r.refused, "a change to the look: "+why)
		} else if pointed {
			r.refused = append(r.refused, "a change to the look of the whole site: you pointed at one part of it")
		} else {
			r.look = mergeLook(r.look, ans.Look)
		}
	}
	if len(ans.Menus) > 0 {
		if why := r.rules.ForbidsKind("look"); why != "" {
			r.refused = append(r.refused, "a change to the menus: "+why)
		} else if pointed {
			r.refused = append(r.refused, "a change to the menus: you pointed at one part of a page")
		} else {
			r.menus = append(r.menus, ans.Menus...)
		}
	}
	if len(ans.Package) > 0 {
		why := r.rules.ForbidsKind("features")
		switch {
		case why != "":
			r.refused = append(r.refused, "new building blocks for the site: "+why)
		case !r.facts.MayInstall:
			r.refused = append(r.refused, "new building blocks for the site, which only somebody who may install features can add")
		case pointed:
			r.refused = append(r.refused, "new building blocks for the site: you pointed at one part of a page")
		default:
			r.pkg = ans.Package
		}
	}
}

func mergeLook(a, b buildchat.Look) buildchat.Look {
	for _, f := range []struct{ to, from *string }{{&a.Style, &b.Style}, {&a.Colour, &b.Colour},
		{&a.Motion, &b.Motion}, {&a.Scheme, &b.Scheme}, {&a.Corner, &b.Corner}, {&a.Redesign, &b.Redesign}} {
		if *f.from != "" {
			*f.to = *f.from
		}
	}
	return a
}

// whole is every page as the copy has it: the ones this person cannot read
// as they are, and only the changed ones taken from the copy, so that no
// page is written for having been given ids to talk about.
func (r *turnRun) whole() (pages map[string]any, changed map[string]any) {
	pages, changed = maps.Clone(r.all), map[string]any{}
	for _, c := range buildchat.Diff(r.mine, r.next) {
		body, ok := r.next[c.Page]
		if !ok {
			delete(pages, c.Page)
			changed[c.Page] = nil
			continue
		}
		pages[c.Page], changed[c.Page] = body, body
	}
	return pages, changed
}

// try works out the look, the menus and the package, tries the site with
// the change in it, and returns what a model could put right.
func (r *turnRun) try(ctx context.Context) (trouble []string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.step("Trying the change")
	s := r.s
	for _, m := range r.wrong {
		trouble = append(trouble, m.String())
	}
	pages, changed := r.whole()

	r.t.Look, r.t.Menus, r.t.Offer = nil, nil, nil
	if !r.look.Empty() {
		design, left, err := r.redesigned(ctx)
		if err != nil {
			return nil, err
		}
		trouble = append(trouble, left...)
		look, why := s.newLook(r.p, r.look, design)
		if why != "" {
			trouble = append(trouble, "changing the look: "+why)
		} else {
			r.t.Look = look
		}
	}
	if len(r.menus) > 0 {
		m, left := r.newMenus(pages)
		trouble = append(trouble, left...)
		r.t.Menus = m
	}
	r.missed = slices.Clone(trouble)
	if len(r.pkg) > 0 {
		offer := r.offer(r.pkg)
		if offer.Invalid != "" {
			trouble = append(trouble, "the package cannot be added: "+offer.Invalid)
		}
		r.t.Offer = offer
	}

	r.tried = Tried{}
	if len(changed) == 0 || s.Assist.Check == nil {
		return trouble, nil
	}
	after, err := r.fresh("", pages, changed, s.Assist.Check)
	if err != nil {
		return nil, fmt.Errorf("the change could not be tried, so it was not made: %w", err)
	}
	if r.t.Menus != nil {
		after.Found = beyondMenus(after.Found, r.t.Menus, pages)
	}
	r.tried = after
	return append(trouble, r.tried.toFix()...), nil
}

// beyondMenus is what was found but for the menu entries that go nowhere
// only until this turn's menus are saved: a page taken away and its entry
// with it. The site was tried with the menus there are.
func beyondMenus(found []Trouble, m *buildchat.MenusChange, pages map[string]any) []Trouble {
	was, err := buildchat.MenusFrom(m.Before)
	next, nerr := buildchat.MenusFrom(m.After)
	if err != nil || nerr != nil {
		return found
	}
	still := next.Broken(pages)
	return slices.DeleteFunc(found, func(f Trouble) bool {
		return slices.ContainsFunc(was.Broken(pages), func(p menu.Problem) bool {
			return p.String() == f.Detail && !slices.Contains(still, p)
		})
	})
}

// prove uses the changed pages as their visitors will (Assist.Prove), adds
// what is wrong to what trying found, and returns what a model could put
// right of all of it.
func (r *turnRun) prove(ctx context.Context) ([]string, error) {
	pages, changed := r.whole()
	if r.s.Assist.Prove == nil || len(changed) == 0 {
		return r.tried.toFix(), nil
	}
	r.step("Checking it the way a visitor would, on a computer and on a phone")
	after, err := r.fresh("as visitors", pages, changed, func(pages map[string]any, open []string) (Tried, error) {
		return r.s.Assist.Prove(ctx, pages, open, r.p.actor(), r.t.Model)
	})
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		// What could not be checked is said, and is nobody's mistake to mend.
		after.Found = append(after.Found, Trouble{Finding: buildchat.Finding{Detail: "It could not be checked the way a visitor would use it: " +
			plaintext.Clip(err.Error(), 300, "…")}})
	}
	r.t.Drawn = after.Drawn
	for _, f := range after.Found {
		if !slices.Contains(r.tried.Found, f) {
			r.tried.Found = append(r.tried.Found, f)
		}
	}
	return r.tried.toFix(), nil
}

// fresh is what a check finds wrong with the changed pages that was not as
// wrong before the change. What was there before is looked for only when
// something was found, since it costs as much, and once for the same pages.
// A page that was not there before is compared with the front page: what is
// wrong with both is in what every page has, its head, menu and foot.
func (r *turnRun) fresh(kind string, pages, changed map[string]any, check func(map[string]any, []string) (Tried, error)) (Tried, error) {
	var open, were []string
	for _, name := range slices.Sorted(maps.Keys(changed)) {
		if changed[name] == nil {
			continue
		}
		open = append(open, name)
		if _, ok := r.all[name]; ok {
			were = append(were, name)
		}
	}
	out, err := check(pages, open)
	if err != nil || len(out.Found) == 0 {
		return out, err
	}
	const front = "index"
	if _, ok := r.all[front]; ok && len(were) < len(open) && !slices.Contains(were, front) {
		were = append(were, front)
	}
	key := kind + "\n" + strings.Join(were, "\n")
	had, asked := r.was[key]
	if !asked {
		had = map[buildchat.Finding]bool{}
		if before, err := check(r.all, were); err == nil {
			for _, f := range before.Found {
				had[f.Finding] = true
			}
		}
		if r.was == nil {
			r.was = map[string]map[buildchat.Finding]bool{}
		}
		r.was[key] = had
	}
	out.Found = slices.DeleteFunc(out.Found, func(f Trouble) bool {
		was := f.Finding
		if _, there := r.all[f.Page]; !there && f.Page != "" {
			was.Page = front
		}
		return had[was] || had[f.Finding]
	})
	return out, nil
}

// toFix is what of it a model can put right, in words.
func (t Tried) toFix() []string {
	var out []string
	for _, f := range t.Found {
		if f.Fix {
			out = append(out, f.words())
		}
	}
	return out
}

// maxFound bounds the findings kept with a turn.
const maxFound = 20

// finish writes the change, or holds it for the person to look at.
func (r *turnRun) finish(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, changed := r.whole()
	r.t.Changes = buildchat.Diff(r.mine, r.next)
	r.t.LeftOut = append(slices.Clone(r.refused), r.missed...)
	r.t.Checked = r.tried.Opened
	for i, f := range r.tried.Found {
		if i == maxFound {
			break
		}
		f.Left = f.Fix
		r.t.Found = append(r.t.Found, f.Finding)
	}
	if f, ok := r.readFirst(); ok && len(changed) > 0 {
		r.t.Found = append(r.t.Found, f)
	}
	if hosts := buildchat.NewHosts(r.mine, r.next); len(hosts) > 0 {
		r.t.Found = append(r.t.Found, buildchat.Finding{Detail: "It adds links to " +
			plaintext.Clip(strings.Join(hosts, ", "), 400, "…") + ". Check that you know them."})
	}
	r.t.Base = r.base
	if len(changed) > 0 {
		r.t.Pages = changed
	}
	if len(changed) == 0 && r.t.Look == nil && r.t.Menus == nil {
		r.t.State = buildchat.Said
		if r.t.Offer == nil && len(r.t.LeftOut) > 0 {
			// What the model said it did is not so.
			r.t.Say = "I could not make that change, so nothing is different."
		}
		return nil
	}

	r.t.Why = buildchat.Hold(r.mine, r.next, r.t.Agreed > 0)
	if why := r.s.ended(r.p); why != "" {
		r.t.Why = append(r.t.Why, why)
	}
	if r.talk.ShowFirst {
		r.t.Why = append([]string{"you asked to see each change first"}, r.t.Why...)
	}
	if r.partly != "" {
		r.t.Why = append([]string{r.partly}, r.t.Why...)
	}
	for _, held := range []struct {
		kind string
		any  bool
	}{{"pages", len(changed) > 0}, {"look", r.t.Look != nil || r.t.Menus != nil}} {
		if why := r.rules.AsksKind(held.kind); why != "" && held.any && !slices.Contains(r.t.Why, why) {
			r.t.Why = append(r.t.Why, why)
		}
	}
	if len(r.t.Why) > 0 {
		r.t.State = buildchat.Held
		return nil
	}
	r.step(writingDraft)
	return r.s.writeTurn(r.p, r.talk.ID, &r.t)
}

// writeTurn writes a turn's change into the draft: at once, or when the
// person has looked at it.
func (s *Server) writeTurn(p principal, id string, t *buildchat.Turn) error {
	// Asked again, as their access is below: it may have waited a week, and
	// a rule been made since.
	rules, err := s.houseRules()
	if err != nil {
		return err
	}
	for name := range t.Pages {
		if why := s.leftAlone(rules, name); why != "" {
			return fmt.Errorf("%s: %s, so nothing was changed", name, why)
		}
	}
	if why := rules.ForbidsKind("look"); why != "" && (t.Look != nil || t.Menus != nil) {
		t.LeftOut = append(t.LeftOut, "the look and the menus: "+why)
		t.Look, t.Menus = nil, nil
	}
	if len(t.Pages) > 0 {
		pages := map[string]any{}
		if t.Base != "" {
			got, err := site.PagesAt(s.Store, t.Base)
			if err != nil {
				return err
			}
			pages = got
		}
		var kept []string
		for name, body := range t.Pages {
			// Asked again: a held change can wait a week, and a person's
			// access can change in one.
			if why := s.mayEdit(p, name, body); why != "" {
				return fmt.Errorf("%s: %s, so nothing was changed", name, why)
			}
			if body == nil {
				delete(pages, name)
				continue
			}
			pages[name] = body
			kept = append(kept, name)
		}
		sort.Strings(kept)
		commit, err := s.Assist.Save(pages, turnMessage(t), p.Name, t.Base)
		if err != nil {
			return clash(err)
		}
		t.After, t.Before, t.Pages = commit, s.parentOf(commit), nil
		if len(kept) > 0 && s.Assist.Record != nil {
			was, err := s.Assist.Record(kept, t.Model, p.Name)
			if err != nil {
				t.Found = append(t.Found, buildchat.Finding{Blocks: true, Detail: "The pages were written and the record that a model " +
					"wrote them was not: " + err.Error() + ". Record it under Provenance before publishing."})
			}
			t.Marked = was
		}
		s.auditPub(p, "assist.change", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N),
			"model": t.Model, "pages": strings.Join(pagesOf(t.Changes), ",")})
	}
	if t.Look != nil {
		look, why := s.newLook(p, t.Look.Look, t.Look.Design)
		if why != "" {
			t.LeftOut = append(t.LeftOut, "the look: "+why)
			t.Look = nil
		} else if err := s.saveLook(look); err != nil {
			t.LeftOut = append(t.LeftOut, "the look: "+err.Error())
			t.Look = nil
		} else {
			t.Look = look
			s.auditPub(p, "assist.look", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N), "model": t.Model})
		}
	}
	if t.Menus != nil && !t.Menus.Waits && !t.Menus.Done {
		if err := s.writeMenus(p, id, t); err != nil {
			t.LeftOut = append(t.LeftOut, "the menus: "+err.Error())
			t.Menus = nil
		}
	}
	t.State, t.Why = buildchat.Done, nil
	return nil
}

// turnMessage is the draft's history line. It names the pages and not what
// was asked: the history is for ever, and a conversation can be deleted.
func turnMessage(t *buildchat.Turn) string {
	return plaintext.Clip("with the assistant: "+strings.Join(pagesOf(t.Changes), ", "), 200, "…")
}

func pagesOf(changes []buildchat.PageChange) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Page)
	}
	return out
}

// clash says a write that lost to somebody else's in words.
func clash(err error) error {
	var mc *site.MergeConflict
	if errors.As(err, &mc) {
		return errors.New("somebody changed the same words while this was being worked out, so nothing was written; ask again and it will start from what is there now")
	}
	return err
}

func (s *Server) parentOf(commit string) string {
	c, err := s.Store.GetCommit(commit)
	if err != nil || len(c.Parents) == 0 {
		return ""
	}
	return c.Parents[0]
}

func (s *Server) liveNow() (map[string]any, error) {
	if s.Store.GetRef(site.RefLive) == "" {
		return map[string]any{}, nil
	}
	return site.PagesAt(s.Store, site.RefLive)
}

// factsFor is what a model is told about the site beside its pages.
func (s *Server) factsFor(p principal, live map[string]any) buildchat.Facts {
	var f buildchat.Facts
	// The names of the site's forms and records are its shape, which
	// somebody confined to a part of it is not shown.
	if s.allows(p, auth.ActView, "/") {
		if s.Assist.Facts != nil {
			f = s.Assist.Facts()
		}
		if s.Structure != nil && s.Structure.Menus != nil {
			f.Menus, _ = s.Structure.Menus()
		}
	}
	f.Live = map[string]bool{}
	for name := range live {
		f.Live[name] = true
	}
	f.MayInstall = s.Features != nil && s.Features.Check != nil && s.allows(p, auth.ActInstall, "/")
	if s.DesignSet != nil && s.DesignSet.Tokens != nil {
		if tokens, err := s.DesignSet.Tokens(); err == nil {
			f.Look = buildchat.Look{Style: tokens["style"], Motion: tokens["motion"], Scheme: tokens["scheme"],
				Corner: tokens["corner"], Colour: firstNonEmpty(tokens["primary.light"], tokens["primary"])}
		}
	}
	return f
}

// newLook is the site's look with a choice of it changed, held to what the
// Design screen holds one to: a choice that makes words unreadable is
// refused, and a colour is where a palette is made from.
func (s *Server) newLook(p principal, want buildchat.Look, design *feature.Design) (*buildchat.LookChange, string) {
	if s.DesignSet == nil || s.DesignSet.Tokens == nil || s.DesignSet.Save == nil {
		return nil, "this site's look is not kept here"
	}
	if !s.allows(p, auth.ActEditDraft, "/") {
		return nil, "the look is the whole site's, and you may edit a part of it"
	}
	if s.DesignSet.OwnStylesheet != nil && s.DesignSet.OwnStylesheet() {
		return nil, "this site has a stylesheet somebody wrote, which a choice of look would not change"
	}
	have, err := s.DesignSet.Tokens()
	if err != nil {
		return nil, err.Error()
	}
	for _, c := range []struct {
		name, value string
		one         []string
	}{{"style", want.Style, theme.Styles}, {"motion", want.Motion, theme.Motions},
		{"scheme", want.Scheme, theme.SchemeChoices}, {"corner", want.Corner, theme.Corners}} {
		if c.value != "" && !slices.Contains(c.one, c.value) {
			return nil, fmt.Sprintf("the %s is one of %s", c.name, strings.Join(c.one, ", "))
		}
	}
	if want.Redesign != "" && design == nil {
		return nil, "no design could be decided for it"
	}
	site := &feature.Site{Name: "x", Style: want.Style, Colour: want.Colour, Motion: want.Motion, Scheme: want.Scheme, Corner: want.Corner}
	if design != nil {
		design.On(site, feature.SiteBrief{Style: want.Style, Colour: want.Colour, Scheme: want.Scheme})
	}
	over, err := site.Look()
	if err != nil {
		return nil, err.Error()
	}
	next := map[string]string{}
	for k, v := range have {
		// A new colour replaces the palette whole, as the Design screen does:
		// one with last month's link colour left in it was not chosen.
		tok, ok := theme.Lookup(baseToken(k))
		if ok && tok.Kind == theme.Colour && site.Colour != "" {
			continue
		}
		// A whole new look starts from nothing of the last one but its icons.
		if design != nil && ok && tok.Kind != theme.Colour && k != "icons" {
			continue
		}
		next[k] = v
	}
	for k, v := range over {
		if k == "scrim-strength" {
			v = theme.StrongerVeil(have[k], v)
		}
		next[k] = v
	}
	th, problems := theme.New(next, s.siteFamilies())
	was, _ := theme.New(have, s.siteFamilies())
	had := map[string]bool{}
	for _, f := range was.Check() {
		had[f.Detail] = true
	}
	for _, f := range append(problems, th.Check()...) {
		if f.Blocking && !had[f.Detail] {
			return nil, f.Detail
		}
	}
	look := &buildchat.LookChange{Look: want, Before: maps.Clone(have), After: next}
	for _, c := range []struct{ words, value string }{{"the style is now ", want.Style}, {"the main colour is now ", want.Colour},
		{"the movement is now ", want.Motion}, {"the site is drawn in ", schemeWords(want.Scheme)}, {"the corners are now ", want.Corner}} {
		if c.value != "" {
			look.Words = append(look.Words, c.words+c.value)
		}
	}
	if design != nil {
		look.Design, look.LayerAfter = design, site.Layer
		if s.DesignSet.Layer != nil {
			if look.LayerBefore, err = s.DesignSet.Layer(); err != nil {
				return nil, err.Error()
			}
		}
		if s.DesignSet.SaveLayer == nil {
			look.LayerAfter = look.LayerBefore
		}
		look.Words = append(look.Words, designWords(design, look)...)
	}
	return look, ""
}

// designWords is a whole new look as the person is told it.
func designWords(d *feature.Design, l *buildchat.LookChange) (out []string) {
	if d.Idea != "" {
		out = append(out, d.Idea)
	}
	if d.Style != "" && l.Look.Style == "" {
		out = append(out, "it starts from the style "+d.Style)
	}
	if d.Colour != "" && l.Look.Colour == "" {
		out = append(out, "the main colour is now "+d.Colour)
	}
	if f := d.Tokens["font-display"]; f != "" {
		out = append(out, "headings are set in "+f)
	}
	if l.LayerAfter != l.LayerBefore {
		switch {
		case l.LayerAfter == "":
			out = append(out, "the style rules the site had of its own are taken away")
		case l.LayerBefore == "":
			out = append(out, "it has style rules of its own")
		default:
			out = append(out, "the style rules the site had of its own are replaced")
		}
	}
	return out
}

// saveLook writes a change of look into the draft's design.
func (s *Server) saveLook(l *buildchat.LookChange) error {
	if err := s.DesignSet.Save(l.After); err != nil {
		return err
	}
	if l.LayerAfter == l.LayerBefore || s.DesignSet.SaveLayer == nil {
		return nil
	}
	if err := s.DesignSet.SaveLayer(l.LayerAfter); err != nil {
		// Half a look is neither one.
		return errors.Join(err, s.DesignSet.Save(l.Before))
	}
	return nil
}

// redesigned is the whole new look the person asked for, decided once a turn
// for what they said. What was left out of it is said.
func (r *turnRun) redesigned(ctx context.Context) (*feature.Design, []string, error) {
	wish := strings.TrimSpace(r.look.Redesign)
	if wish == "" {
		return nil, nil, nil
	}
	if r.design != nil && r.designFor == wish {
		return r.design, nil, nil
	}
	r.step("Designing")
	defer r.step("Trying the change")
	own := feature.OwnDesign{}
	if b := r.t.Brought; b != nil {
		own = *b
	} else if b := r.talk.Shown(); b != nil {
		own = *b
	}
	own.Words = plaintext.Clip(strings.TrimSpace(own.Words+"\n"+wish), feature.MaxDesignWords, "…")
	brief := feature.SiteBrief{Description: r.siteInWords(), Name: r.s.SiteName, Own: &own}
	start := &feature.Package{Site: &feature.Site{Name: brief.Name}, Pages: []feature.Page{{Name: "contact"}}}
	if len(r.facts.AppData) > 0 && r.mine["contact"] == nil {
		start.Pages = nil // an app, which is designed as one
	}
	var how []string
	for _, f := range designer.Files {
		if o := r.skill(f); o.How != "" {
			how = append(how, o.How)
		}
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, designTime)
	defer cancel()
	got, err := designer.Decide(ctx, r.m, how, brief, start)
	r.t.TokensIn += got.Used.In
	r.t.TokensOut += got.Used.Out
	r.cost += got.Cost
	if err != nil {
		if over := parent.Err(); over != nil {
			return nil, nil, over // stopped, and not a look that failed
		}
		return nil, []string{"the new look: " + err.Error()}, nil
	}
	r.design, r.designFor = got.Design, wish
	return got.Design, got.Notes, nil
}

// designTime bounds the deciding of a look: two answers of a slow model.
const designTime = 12 * time.Minute

// siteInWords is what the site is, for somebody who has not seen it: the
// titles and first lines of its pages.
func (r *turnRun) siteInWords() string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(r.mine)) {
		page, _ := r.mine[name].(map[string]any)
		title, _ := page["title"].(string)
		hero, _ := page["hero"].(map[string]any)
		lead, _ := hero["lead"].(string)
		if title != "" || lead != "" {
			fmt.Fprintf(&b, "Page %s: %s. %s\n", name, title, lead)
		}
		if b.Len() > feature.MaxBrief {
			break
		}
	}
	return plaintext.Clip(b.String(), feature.MaxBrief, "…")
}

func schemeWords(scheme string) string {
	switch scheme {
	case "both":
		return "light or dark, as each reader's system asks"
	case "dark", "light":
		return scheme + " for every reader"
	}
	return ""
}

// newMenus is the menus with the changes made, and whether that waits for
// the person because visitors would see it at once.
func (r *turnRun) newMenus(pages map[string]any) (*buildchat.MenusChange, []string) {
	s := r.s
	if s.Structure == nil || s.Structure.Menus == nil || s.Structure.SaveMenus == nil {
		return nil, []string{"the menus: this site's menus are not kept here"}
	}
	if !s.allows(r.p, auth.ActEditDraft, "/") {
		r.refused = append(r.refused, "a change to the menus, which are the whole site's")
		r.menus = nil
		return nil, nil
	}
	set, err := s.Structure.Menus()
	if err != nil {
		return nil, []string{"the menus could not be read: " + err.Error()}
	}
	next, words, left := buildchat.ApplyMenus(set, r.menus, pages)
	for i := range left {
		left[i] = "not done: " + left[i]
	}
	if len(words) == 0 {
		return nil, left
	}
	return &buildchat.MenusChange{Edits: r.menus, Words: words, Before: buildchat.MenusText(set),
		After: buildchat.MenusText(next), Waits: buildchat.VisitorsNotice(set, next, r.live)}, left
}

// writeMenus saves a turn's menus over the ones it was worked out from.
func (s *Server) writeMenus(p principal, id string, t *buildchat.Turn) error {
	if !s.allows(p, auth.ActEditDraft, "/") {
		return errors.New("the menus are the whole site's, and you may edit a part of it")
	}
	rules, err := s.houseRules()
	if err != nil {
		return err
	}
	if why := rules.ForbidsKind("look"); why != "" {
		return errors.New("the menus were left as they are: " + why)
	}
	if err := s.swapMenus(t.Menus.Before, t.Menus.After); err != nil {
		return err
	}
	t.Menus.Waits, t.Menus.Done = false, true
	s.auditPub(p, "assist.menus", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N), "model": t.Model})
	return nil
}

// swapMenus puts one version of the menus in place of another, and refuses
// when what is there is neither.
func (s *Server) swapMenus(from, to string) error {
	set, err := s.Structure.Menus()
	if err != nil {
		return err
	}
	if buildchat.MenusText(set) != from {
		return errors.New("the menus have changed since; ask again")
	}
	next, err := buildchat.MenusFrom(to)
	if err != nil {
		return err
	}
	set.Menus = append([]menu.Menu(nil), next.Menus...)
	return s.Structure.SaveMenus(set)
}

// canWrite is what somebody says of a web app that people should be able to
// write to them in. The first screen asks it once (build.html), and a yes
// stands in the conversation in these words, where they can read it.
const canWrite = "People should be able to write to me there."

// newSite has the site builder write a whole site from what was asked, for
// the person to read and put in.
func (r *turnRun) newSite(ctx context.Context) error {
	r.step("Writing the first version")
	asked := r.t.Asked
	if r.t.Agreed > 0 {
		if plan := r.talk.Turn(r.t.Agreed); plan != nil {
			asked = plan.Asked + "\n" + strings.Join(plan.Plan, "\n")
		}
	}
	brief := feature.SiteBrief{Description: plaintext.Clip(asked, feature.MaxBrief, ""), PagesOnly: r.s.Desk != nil, Writes: strings.Contains(asked, canWrite)}
	for _, o := range r.named() {
		brief.How = append(brief.How, o.How)
	}
	built, err := r.s.Features.Site(assist.Patient(ctx), brief, true, r.p.actor())
	if err != nil {
		return err
	}
	o := r.s.describeOffer(r.p, built.Body)
	o.Notes, o.Site = built.Notes, true
	r.t.Offer = o
	if built.Asked != "" {
		r.t.Asks++
		r.t.Model, r.t.TokensIn, r.t.TokensOut = built.Asked, built.Used.In, built.Used.Out
	}
	switch {
	case o.Invalid != "":
		r.t.Say = "I wrote a first version and it does not pass the checks yet. Say a little more about what you want and I will write it again."
	case built.Model == "":
		r.t.Say = "The model's answer could not be used, so this is a plain start and not yet what you asked for. Put it in and we make it yours from there, or ask again."
	default:
		r.t.Say = "Here is a first version. Read what it has, then put it in: it goes into the draft beside this conversation, and we change it from there."
	}
	if brief.PagesOnly && !brief.Writes && o.Invalid == "" {
		r.t.Say += " Nobody can write to you on it yet. If people should, say so, and it gets a form."
	}
	r.t.State, r.t.LeftOut = buildchat.Said, r.refused
	return nil
}

// offer reads a package a model wrote in the conversation.
func (r *turnRun) offer(raw json.RawMessage) *buildchat.Offer {
	kinds := map[string]bool{}
	for _, k := range section.Kinds() {
		kinds[k.Name] = true
	}
	pkg, notes, err := feature.ReadDraft(string(raw), kinds, r.p.Name, r.t.Asked, r.m.Name(), time.Now(), r.s.draftAround())
	if err != nil {
		return &buildchat.Offer{Title: "New building blocks", Notes: notes, Invalid: plaintext.Clip(err.Error(), 1000, "…")}
	}
	notes = append(notes, pkg.LeaveOutUnsaid(*r.heard())...)
	body, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return &buildchat.Offer{Title: pkg.Title, Invalid: err.Error()}
	}
	o := r.s.describeOffer(r.p, body)
	o.Notes = notes
	return o
}

// describeOffer is a package as its permission card puts it.
func (s *Server) describeOffer(p principal, body []byte) *buildchat.Offer {
	o := &buildchat.Offer{Title: "New building blocks", Body: string(body)}
	pkg, card, plan, err := s.Features.Check(body, false)
	if err != nil {
		o.Invalid = plaintext.Clip(err.Error(), 1000, "…")
		return o
	}
	rules, err := s.houseRules()
	if err != nil {
		o.Invalid = err.Error()
		return o
	}
	if s.Desk != nil && needsMore(pkg) {
		o.Invalid = "it has something that does not work online yet, so nobody would get an answer there. Pages, lists, forms and bookings do work"
		return o
	}
	for _, page := range pkg.Pages {
		if why := s.leftAlone(rules, page.Name); why != "" {
			o.Invalid = "it writes the page " + page.Name + ", and " + why
			return o
		}
	}
	o.Digest, err = pkg.Digest()
	if err != nil {
		o.Invalid = err.Error()
		return o
	}
	o.Title, o.Purpose, o.Risk, o.Conflict = card.Title, card.Purpose, card.Risk, plan.Conflicts
	o.Reader, o.Whole = s.readerFor(pkg)
	o.Invites = pkg.Accounts == feature.AccountsInvite && s.Members != nil
	for _, a := range pkg.Chatbots {
		if !a.Public {
			o.Unseen = append(o.Unseen, a.Name)
		}
	}
	for _, m := range pkg.Agents {
		if m.Instructions != "" {
			o.Told = append(o.Told, buildchat.Told{Name: m.Name, Text: m.Instructions})
		}
	}
	o.Two = card.Approvers >= 2 && (s.Features.OnlyAdmin == nil || !s.Features.OnlyAdmin(p.Name))
	if s.Desk != nil {
		o.Lines = pkg.PlainLines()
		return o
	}
	// Every heading of the card the Make screen shows, in its order, with
	// what works by itself and who could be given what among them.
	for _, lines := range [][]feature.Line{card.Stores, card.Collects, card.Shows, card.Sends, card.Chatbots, card.Agents, card.Roles} {
		for _, l := range lines {
			o.Lines = append(o.Lines, l.Text)
		}
	}
	return o
}

// needsMore is whether a package has something that does not work yet once a
// web app is online. Forms and bookings do.
func needsMore(pkg *feature.Package) bool {
	rest := *pkg
	rest.Forms, rest.Bookings = nil, nil
	return rest.NeedsAnswers()
}

// undoTurn takes a turn's change back out of the draft, leaving what
// happened since. It is the change in reverse, merged: a later change to
// the same words is a disagreement only a person can settle, and it is
// refused rather than guessed at.
func (s *Server) undoTurn(p principal, id string, t *buildchat.Turn) error {
	if t.State != buildchat.Done {
		return errors.New("that change is not in the draft")
	}
	if t.Offer != nil && t.Offer.Taken && t.After == "" {
		return errors.New("what was added is taken out on the Make screen")
	}
	if t.After != "" {
		commit, err := s.revert(p, t, t.After, t.Before, "take back a change made with the assistant")
		if err != nil {
			return err
		}
		t.Back = commit
		if s.Assist.Unrecord != nil && len(t.Marked) > 0 {
			if err := s.Assist.Unrecord(t.Marked); err != nil {
				t.Found = append(t.Found, buildchat.Finding{Blocks: true,
					Detail: "The pages are as they were, and the record of who wrote them could not be put back: " + err.Error()})
			}
		}
	}
	if t.Look != nil {
		if err := s.revertLook(p, t.Look, true); err != nil {
			if t.After == "" {
				return err
			}
			t.LeftOut = append(t.LeftOut, "the look was left as it is: "+err.Error())
		}
	}
	if t.Menus != nil && t.Menus.Done {
		if err := s.swapMenus(t.Menus.After, t.Menus.Before); err != nil {
			t.LeftOut = append(t.LeftOut, "the menus were left as they are: "+err.Error())
		} else {
			t.Menus.Done = false
		}
	}
	t.State = buildchat.Undone
	s.auditPub(p, "assist.undo", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N)})
	return nil
}

// redoTurn puts back a change that was taken out.
func (s *Server) redoTurn(p principal, id string, t *buildchat.Turn) error {
	if t.State != buildchat.Undone {
		return errors.New("that change was not taken back")
	}
	// Taking a change back is the person's own doing. Putting it in again is
	// the agent's change once more.
	rules, err := s.houseRules()
	if err != nil {
		return err
	}
	for _, c := range t.Changes {
		if why := s.leftAlone(rules, c.Page); why != "" {
			return fmt.Errorf("%s: %s", c.Page, why)
		}
	}
	if why := rules.ForbidsKind("look"); why != "" && (t.Look != nil || t.Menus != nil) {
		return errors.New("the look and the menus: " + why)
	}
	if t.After != "" {
		commit, err := s.revert(p, t, t.Back, t.After, "put back a change made with the assistant")
		if err != nil {
			return err
		}
		t.After, t.Before, t.Back = commit, s.parentOf(commit), ""
		kept, _ := buildchat.Touched(t.Changes)
		if len(kept) > 0 && s.Assist.Record != nil {
			was, err := s.Assist.Record(kept, t.Model, p.Name)
			if err != nil {
				t.Found = append(t.Found, buildchat.Finding{Blocks: true,
					Detail: "The record that a model wrote these pages was not made: " + err.Error()})
			}
			t.Marked = was
		}
	}
	if t.Look != nil {
		if err := s.revertLook(p, t.Look, false); err != nil {
			if t.After == "" {
				return err
			}
			t.LeftOut = append(t.LeftOut, "the look was left as it is: "+err.Error())
		}
	}
	if t.Menus != nil && !t.Menus.Waits && !t.Menus.Done {
		if err := s.swapMenus(t.Menus.Before, t.Menus.After); err != nil {
			t.LeftOut = append(t.LeftOut, "the menus were left as they are: "+err.Error())
		} else {
			t.Menus.Done = true
		}
	}
	t.State = buildchat.Done
	s.auditPub(p, "assist.redo", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N)})
	return nil
}

// revert writes the draft with what changed between two commits undone.
func (s *Server) revert(p principal, t *buildchat.Turn, from, to, message string) (string, error) {
	now, err := pagesAtOrNone(s, from)
	if err != nil {
		return "", err
	}
	was, err := pagesAtOrNone(s, to)
	if err != nil {
		return "", err
	}
	// Only the pages the turn was about.
	want := maps.Clone(now)
	for _, c := range t.Changes {
		body, had := was[c.Page]
		if why := s.mayEdit(p, c.Page, body); why != "" {
			return "", fmt.Errorf("%s: %s", c.Page, why)
		}
		if had {
			want[c.Page] = body
		} else {
			delete(want, c.Page)
		}
	}
	commit, err := s.Assist.Save(want, plaintext.Clip(message+": "+strings.Join(pagesOf(t.Changes), ", "), 200, "…"), p.Name, from)
	var mc *site.MergeConflict
	if errors.As(err, &mc) {
		return "", errors.New("the same words were changed again after this; take the later change back first, or edit the page")
	}
	return commit, err
}

func pagesAtOrNone(s *Server, commit string) (map[string]any, error) {
	if commit == "" {
		return map[string]any{}, nil
	}
	return site.PagesAt(s.Store, commit)
}

// revertLook puts back the tokens a change of look changed, except those
// somebody has changed since.
func (s *Server) revertLook(p principal, l *buildchat.LookChange, back bool) error {
	from, to, layerFrom, layerTo := l.Before, l.After, l.LayerBefore, l.LayerAfter
	if back {
		from, to, layerFrom, layerTo = to, from, layerTo, layerFrom
	}
	if s.DesignSet == nil || s.DesignSet.Tokens == nil || s.DesignSet.Save == nil {
		return errors.New("this site's look is not kept here")
	}
	if !s.allows(p, auth.ActEditDraft, "/") {
		return errors.New("the look is the whole site's, and you may edit a part of it")
	}
	have, err := s.DesignSet.Tokens()
	if err != nil {
		return err
	}
	next := maps.Clone(have)
	if next == nil {
		next = map[string]string{}
	}
	keys := map[string]bool{}
	for k := range from {
		keys[k] = true
	}
	for k := range to {
		keys[k] = true
	}
	for k := range keys {
		a, inA := from[k]
		b, inB := to[k]
		now, inNow := have[k]
		if (a == b && inA == inB) || now != a || inNow != inA {
			continue
		}
		if inB {
			next[k] = b
		} else {
			delete(next, k)
		}
	}
	if err := s.DesignSet.Save(next); err != nil {
		return err
	}
	if layerFrom == layerTo || s.DesignSet.Layer == nil || s.DesignSet.SaveLayer == nil {
		return nil
	}
	if now, err := s.DesignSet.Layer(); err != nil || now != layerFrom {
		return err // somebody has written it since, and it is theirs
	}
	return s.DesignSet.SaveLayer(layerTo)
}

// markSections writes a comment either side of each section the preview
// draws, with its place on the page. Its place and not its id: a page's
// stored ids are content, and this is written into the page unescaped.
func markSections(path string, i int, _ any) (before, after string) {
	if path != "page.sections" {
		return "", ""
	}
	return fmt.Sprintf("<!--qz-section %d-->", i+1), "<!--/qz-section-->"
}
