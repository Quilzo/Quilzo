// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// The deciders, for an agent: the bounded-question pattern this program
// offers over MCP, performed inside a run — because the point of a typed
// answer with a confidence is that the agent asking it keeps control of
// what happens, and until now an agent that held the capability was told
// at runtime that nobody had connected it.
//
// An escalated answer is not an answer, and the observation says so in the
// same words the MCP operation does: where escalate is true a person
// decides, and the agent does not act on it. The state it asked about is
// somebody's words — a ticket, a comment, a log line — so the run is
// marked as having read them, and the breaker holds any later attempt to
// carry them to another host.

// Deciders performs the typed questions an agent may ask.
type Deciders struct {
	// Load reads the declared deciders; the same load the CLI and the
	// admin screen make.
	Load func() (*decide.Set, error)
	// Ask asks a decider as everything that asks one does, wrapping the
	// model it asks with by wrap, which charges the run. Nil asks with no
	// model, and every question escalates, which is the package's own
	// failure mode and the right one.
	Ask func(ctx context.Context, d decide.Decider, state any, wrap func(decide.Model) decide.Model) (decide.Result, error)
}

// Perform carries out the decider operations.
func (dd Deciders) Perform(s *agent.Session) func(context.Context, agent.Action) (string, error) {
	return func(ctx context.Context, a agent.Action) (string, error) {
		switch a.Op {
		case "list_deciders":
			return dd.list()
		case "decide":
			return dd.ask(ctx, s, a)
		}
		return "", fmt.Errorf("%q is not one of the deciders' operations", a.Op)
	}
}

func (dd Deciders) list() (string, error) {
	set, err := dd.Load()
	if err != nil {
		return "", err
	}
	var lines []string
	for _, d := range set.Deciders {
		what := ""
		for _, q := range d.Questions {
			if what != "" {
				what += ", "
			}
			what += q.Name + " (" + string(q.Kind) + ")"
		}
		lines = append(lines, fmt.Sprintf("%s — %s: %s", d.Name, d.Title, what))
	}
	if len(lines) == 0 {
		return "no deciders are declared on this store", nil
	}
	return strings.Join(lines, "\n"), nil
}

func (dd Deciders) ask(ctx context.Context, s *agent.Session, a agent.Action) (string, error) {
	name, _ := a.Input["name"].(string)
	if strings.TrimSpace(name) == "" {
		return "", errors.New("decide needs the name of a decider")
	}
	state, has := a.Input["state"]
	if !has {
		return "", errors.New("decide needs the state to ask about")
	}
	set, err := dd.Load()
	if err != nil {
		return "", err
	}
	d, ok := set.Get(name)
	if !ok {
		return "", fmt.Errorf("there is no decider called %q on this store", name)
	}
	var res decide.Result
	if dd.Ask != nil {
		// Charged to the run, as the agent's own calls are: a decide step
		// is a call for each sample, up to five, and the run's money and
		// token budgets did not see one of them.
		res, err = dd.Ask(ctx, d, state, func(m decide.Model) decide.Model { return ChargedTo(s, m) })
	} else {
		res, err = decide.Decide(ctx, d, nil, state)
	}
	if err != nil {
		return "", err
	}
	// Somebody's words reached a model, and this run will act on what came
	// back: the breaker should know that from here on.
	s.ReadFiles("the state given to the decider " + name)

	// An escalation is the run's question for a person, with every answer
	// the decider was not sure of, in the shape it was asked: the run goes
	// on with what the person says, never with the unsure answer.
	threshold := d.MinConfidence
	if threshold == 0 {
		threshold = 0.8
	}
	var questions []agent.Question
	var settled []agent.Settled
	var out strings.Builder
	for _, ans := range res.Answers {
		s.NoteConfidence(ans.Confidence)
		if ans.Escalate {
			q := agent.Question{Decider: d.Name, Name: ans.Question, Guess: ans.Value,
				Confidence: ans.Confidence, Threshold: threshold, Held: res.Held}
			for _, dq := range d.Questions {
				if dq.Name == ans.Question {
					q.Ask, q.Kind, q.Options = dq.Ask, string(dq.Kind), dq.Options
				}
			}
			questions = append(questions, q)
			continue
		}
		fmt.Fprintf(&out, "%s: %v (confidence %.2f)\n", ans.Question, ans.Value, ans.Confidence)
		settled = append(settled, agent.Settled{Name: ans.Question, Value: ans.Value, Confidence: ans.Confidence})
		if ans.Why != "" {
			fmt.Fprintf(&out, "  %s\n", clip(ans.Why, 300))
		}
	}
	if len(questions) > 0 {
		var low []string
		for _, q := range questions {
			low = append(low, fmt.Sprintf("%s %.2f", q.Name, q.Confidence))
		}
		why := fmt.Sprintf("%s was not sure enough (%s, under %.2f); a person answers",
			d.Name, strings.Join(low, ", "), threshold)
		if res.Held != "" {
			// However sure it was: saying it was not sure enough of an
			// answer it was 0.95 sure of sends a person looking at the
			// wrong thing.
			why = fmt.Sprintf("%s has not earned deciding alone (%s); a person answers", d.Name, res.Held)
		}
		// What it was sure of goes with the question, so the run goes on
		// with every answer once a person has given theirs.
		return "", &agent.Escalation{Questions: questions, Settled: settled, Why: why}
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// ChargedTo is a model whose every call is charged to a run: the tokens the
// provider reported and what the gateway priced the call at, against the
// run's own budgets, as agentmodel.Decider charges the agent's own calls.
//
// For the other models a run asks, a decider's and the reviewer's, which
// were charged to nothing: a step that asked a decider sampled five times
// spent five calls the run's money budget never saw, and its receipt priced
// the agent's calls alone. Nil stays nil, so a decider with no
// model still escalates everything rather than failing on a call.
func ChargedTo(s *agent.Session, m assist.Model) assist.Model {
	if m == nil || s == nil {
		return m
	}
	return charged{m: m, s: s}
}

type charged struct {
	m assist.Model
	s *agent.Session
}

func (c charged) Name() string { return c.m.Name() }

func (c charged) Complete(ctx context.Context, system, user string) (string, error) {
	type costed interface {
		CompleteCosted(ctx context.Context, system, user string) (string, assist.Usage, int64, error)
	}
	switch m := c.m.(type) {
	case costed:
		out, u, cost, err := m.CompleteCosted(ctx, system, user)
		c.s.Tokens(u.In + u.Out)
		c.s.Charge(cost)
		return out, err
	case assist.Metered:
		out, u, err := m.CompleteMetered(ctx, system, user)
		c.s.Tokens(u.In + u.Out)
		return out, err
	}
	return c.m.Complete(ctx, system, user)
}

func clip(s string, n int) string { return plaintext.Clip(s, n, "…") }
