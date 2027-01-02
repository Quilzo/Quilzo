// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/skill"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// What a conversation has done beside changing the site: records looked up,
// the web read, a connected service asked.
//
// It is done by the runner every job's work goes through (Assist.Work), as
// a run of the person's own: held to what they may do, on the record step
// by step, stopped by the same limits, and asking them before anything is
// changed. What is decided here is only what to ask for next and how the
// answer is shown.

// Work is the look-ups and doings of one turn.
type Work struct {
	By    Actor
	Talk  string
	Turn  int
	Asked string
	// Given is the person's own words in this conversation, whose addresses
	// may be read without asking them again.
	Given func() []string
	// Reads says nothing may be changed, whoever asks: the person wants to
	// talk it over, or a plan.
	Reads bool
	Model assist.Model
	// Next says what to do now, shown what came back so far, and false when
	// there is nothing more to do. What the model it asked used and cost is
	// the run's.
	Next func(ctx context.Context, seen []agent.Observation) (use buildchat.Use, more bool, err error)
	// Spent is told what asking used, for the run's budget.
	Spent func() (assist.Usage, int64)
	// Doing is told what is being done, and Waits what the person is asked
	// before it is; nil when they have answered.
	Doing func(words string)
	Waits func(w *buildchat.Waits, what agent.Action)
}

// Worked is what came of it.
type Worked struct {
	// Run is the run, as the Activity screens name it.
	Run string
	Did []buildchat.Did
	// Private says what was read that is not published, and Class the class
	// of the data in it.
	Private []string
	Class   dataclass.Class
	// Stopped is why it ended before the model was done, if it did.
	Stopped string
}

// shown shows the model the pages and the skill it asks for, until it asks
// for none.
func (r *turnRun) shown(ctx context.Context, a *buildchat.Ask, ans *buildchat.Answer) (*buildchat.Answer, error) {
	reads := 0
	for range maxRounds + buildchat.MaxOpened {
		opened := r.open(a, ans.Skill)
		var want []string
		if reads < maxRounds {
			want = a.PagesAsked(ans.Read)
		}
		if (len(want) == 0 && !opened) || ans.Changes() || len(ans.Use) > 0 {
			break
		}
		if len(want) > 0 {
			r.step("Showing the model " + strings.Join(want, ", "))
			a.Read = append(a.Read, want...)
			reads++
		}
		var err error
		if ans, err = r.ask(ctx, *a); err != nil {
			return nil, err
		}
	}
	return ans, nil
}

// open shows the model a skill, or a file beside one, that it asks for and
// has not been shown.
func (r *turnRun) open(a *buildchat.Ask, at string) bool {
	if at = strings.Trim(at, "/ "); at == "" || len(a.Opened) >= buildchat.MaxOpened {
		return false
	}
	if slices.ContainsFunc(a.Opened, func(o buildchat.Opened) bool { return o.At == at }) {
		a.Opened = append(a.Opened, buildchat.Opened{At: at, Not: "it is above already"})
		return true
	}
	r.step("Reading the skill " + plaintext.Clip(at, 80, "…"))
	a.Opened = append(a.Opened, r.skill(at))
	return true
}

func (r *turnRun) skill(at string) buildchat.Opened {
	o := buildchat.Opened{At: at, Not: "there are none here"}
	if r.s.Assist.Skills == nil {
		return o
	}
	how, err := r.s.Assist.Skills.Open(at)
	if err != nil {
		o.Not = strings.TrimSuffix(err.Error(), ".")
		return o
	}
	if name, _, _ := strings.Cut(at, "/"); !slices.Contains(r.t.Skills, name) {
		r.t.Skills = append(r.t.Skills, name)
	}
	return buildchat.Opened{At: at, How: how}
}

// named is the skills this turn starts with: the one the person named, and
// those the plan was made by when it carries one out.
func (r *turnRun) named() []buildchat.Opened {
	if r.s.Assist.Skills == nil {
		return nil
	}
	var out []buildchat.Opened
	if name := skill.Named(r.t.Asked); name != "" {
		// "/about" may be a page: only what is a skill here is one.
		if _, err := r.s.Assist.Skills.Get(name); err == nil {
			o := r.skill(name)
			if out = append(out, o); o.Not != "" {
				r.refused = append(r.refused, "working by the skill you named, because "+o.Not)
			}
		}
	}
	if plan := r.talk.Turn(r.t.Agreed); r.t.Agreed > 0 && plan != nil {
		for _, name := range plan.Skills {
			out = append(out, r.skill(name))
		}
	}
	return out
}

// use has done what an answer asks for, shows the model what came back and
// asks again, until it answers. It returns the context the rest of the turn
// asks a model under: one that accepts what has been read by then.
func (r *turnRun) use(ctx context.Context, a *buildchat.Ask, ans *buildchat.Answer) (*buildchat.Answer, context.Context, error) {
	if len(ans.Use) == 0 {
		return ans, ctx, nil
	}
	if r.s.Assist.Work == nil || len(r.facts.Abilities) == 0 {
		a.Seen, a.Enough = "\n[nothing here can look that up]\n", true
		again, err := r.ask(ctx, *a)
		return again, ctx, err
	}
	queue, rounds, finished := ans.Use, 1, false
	// The question that led here is the run's too.
	used, cost := assist.Usage{In: r.t.TokensIn, Out: r.t.TokensOut}, r.cost
	var unanswered error
	answer := func(ctx context.Context) error {
		in, out, was := r.t.TokensIn, r.t.TokensOut, r.cost
		again, err := r.ask(ctx, *a)
		if err == nil {
			again, err = r.shown(ctx, a, again)
		}
		used.In, used.Out, cost = used.In+r.t.TokensIn-in, used.Out+r.t.TokensOut-out, cost+r.cost-was
		if err != nil {
			unanswered = err
			return err
		}
		ans = again
		return nil
	}
	w, err := r.s.Assist.Work(ctx, Work{By: r.p.actor(), Talk: r.talk.ID, Turn: r.t.N, Asked: r.t.Asked,
		Given: r.given, Reads: r.t.Mode != buildchat.Change, Model: r.m,
		Doing: r.step, Waits: r.waits,
		Spent: func() (assist.Usage, int64) {
			u, c := used, cost
			used, cost = assist.Usage{}, 0
			return u, c
		},
		Next: func(ctx context.Context, seen []agent.Observation) (buildchat.Use, bool, error) {
			if len(queue) == 0 {
				a.Seen, a.Enough = asShown(seen), rounds >= buildchat.MaxUseRounds
				r.read = append(r.read, a.Seen)
				r.step("Reading what came back")
				if err := answer(ctx); err != nil {
					return buildchat.Use{}, false, err
				}
				if a.Enough || len(ans.Use) == 0 {
					finished = true
					return buildchat.Use{}, false, nil
				}
				queue = ans.Use
				rounds++
			}
			next := queue[0]
			queue = queue[1:]
			return next, true, nil
		}})
	r.t.Run, r.t.Waits = w.Run, nil
	r.t.Did, r.t.Class = w.Did, dataclass.Max(r.t.Class, w.Class)
	r.private = w.Private
	ctx = dataclass.WithFloor(ctx, dataclass.Fixed(r.t.Class))
	if finished {
		return ans, ctx, err
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, ctx, cerr
	}
	if unanswered != nil {
		return nil, ctx, unanswered
	}
	if err != nil && w.Run == "" {
		return nil, ctx, err
	}
	// It ended before the model was done: a limit was reached, or what it
	// asked for cannot be asked for. It answers with what it has.
	why := w.Stopped
	if why == "" && err != nil {
		why = err.Error()
	}
	a.Seen, a.Enough = a.Seen+"\n[nothing more can be looked up or done in this turn: "+why+"]\n", true
	if err := answer(ctx); err != nil {
		return nil, ctx, err
	}
	return ans, ctx, nil
}

// asShown is what came back, as the model is shown it.
func asShown(seen []agent.Observation) string {
	sizes := make([]int, len(seen))
	for i, o := range seen {
		sizes[i] = len(o.Body)
	}
	room := buildchat.SeenShare(sizes)
	return agentmodel.Observed(seen, untrusted.NewMark(), func(i int) int { return room[i] })
}

// given is what the person has said in this conversation, newest first.
func (r *turnRun) given() []string {
	var said []string
	of := func(t *buildchat.Turn) {
		for i := len(t.Later) - 1; i >= 0; i-- {
			said = append(said, t.Later[i].Words)
		}
		said = append(said, t.Asked)
	}
	of(&r.t)
	for i := len(r.talk.Turns) - 1; i >= 0; i-- {
		if t := &r.talk.Turns[i]; t.N < r.t.N {
			of(t)
		}
	}
	return said
}

// heard is where the words of a quote in this turn can have come from. What
// a plan says is the model's, so agreeing to one gives no words.
func (r *turnRun) heard() *section.Heard {
	return &section.Heard{Said: r.given(), Read: r.read, Site: r.mine}
}

// floor is the class of data the conversation holds from its earlier
// turns: what was said of it then is sent with every turn after.
func (r *turnRun) floor() dataclass.Class {
	c := dataclass.Class("")
	for _, t := range r.talk.Turns {
		c = dataclass.Max(c, t.Class)
	}
	return c
}

// waits shows the person what is about to be done, and that it is done
// when they have answered.
func (r *turnRun) waits(w *buildchat.Waits, what agent.Action) {
	if w != nil {
		// Whole, as on the run's own page: it is what a yes is to.
		in := what.Shown()
		for _, f := range readableInput(in) {
			// A record's fields by their own names.
			f.Name = strings.ReplaceAll(strings.TrimPrefix(f.Name, "fields › "), "_", " ")
			w.Fields = append(w.Fields, buildchat.Field(f))
		}
		if b, err := json.MarshalIndent(in, "", "  "); err == nil && len(in) > 0 {
			w.Exact = string(b)
		}
	}
	r.t.Waits = w
	r.s.Assist.asks(r.p.Name, r.talk.ID, w != nil)
	step := "Waiting for you"
	if w == nil {
		step = "Going on"
	}
	_, _ = r.s.Assist.Talks.Update(r.p.Name, r.talk.ID, func(k *buildchat.Talk) error {
		if at := k.Turn(r.t.N); at != nil && at.State == buildchat.Working {
			at.Step, at.Waits, k.Changed = step, w, time.Now().UTC()
			if w != nil {
				at.Run = w.Run // where what it did is found, should this stop here
			}
		}
		return nil
	})
	r.s.Assist.tell(r.talk.ID)
}

// answerWait takes the person's answer to what a turn is waiting for, when
// pressing a button is enough for it.
func (s *Server) answerWait(p principal, talk *buildchat.Talk, n int, shows string, yes bool) error {
	t := talk.Turn(n)
	switch {
	case t == nil || t.State != buildchat.Working || t.Waits == nil || t.Waits.Shows != shows:
		return errors.New("it is not waiting for that any more")
	case s.Assist.Answer == nil:
		return errors.New("this build does nothing for a conversation")
	case yes && !t.Waits.Press:
		return errors.New("that needs your passkey")
	}
	going := s.Assist.changed(talk.ID)
	if err := s.Assist.Answer(t.Waits.Run, t.Waits.Step, shows, yes, p.actor()); err != nil {
		return err
	}
	// It goes on at once, and the page shown next says so rather than
	// asking again.
	select {
	case <-going:
	case <-time.After(2 * time.Second):
	}
	return nil
}

// waitView is what a turn waits for, with the passkey ceremony over it
// when a press is not enough.
type waitView struct {
	*buildchat.Waits
	Challenge, Approve string
	// Short is the hash a passkey signs, as a person is shown one.
	Short string
	// Mine says the person may let it go ahead here; it waits for somebody
	// else otherwise.
	Mine bool
}

func (s *Server) waitOf(p principal, t buildchat.Turn) *waitView {
	if t.Waits == nil || t.State != buildchat.Working {
		return nil
	}
	v := &waitView{Waits: t.Waits, Mine: t.Waits.Press, Short: seckit.Short(t.Waits.Shows)}
	if !v.Press && v.Other == "" && s.Agents != nil && s.Agents.RunGet != nil {
		if rec, err := s.Agents.RunGet(t.Waits.Run); err == nil && s.mayDecideRun(p, rec) {
			steps := []RunStep{{Run: t.Waits.Run, Step: t.Waits.Step}}
			v.Challenge, v.Approve, v.Mine = stepsPath("challenge", steps), stepsPath("approve", steps), true
		}
	}
	return v
}

// readFirst is what to check in a change made after something private was
// read, since the change can be published and what was read is not.
func (r *turnRun) readFirst() (buildchat.Finding, bool) {
	if len(r.private) == 0 {
		return buildchat.Finding{}, false
	}
	what := slices.Compact(slices.Sorted(slices.Values(r.private)))
	return buildchat.Finding{Detail: fmt.Sprintf("It was written after reading %s. Check that nothing private is in it "+
		"before other people see it.", strings.Join(what, " and "))}, true
}
