// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/decide"
)

// pipelineStages is what this program gives a pipeline's model steps
// (agent.Stages): each step's model, charged to the run as the writer's
// choices are, and the store's deciders, asked as an agent's run asks them. With no model deciding the run,
// it gives none, and every model step hands its work to a person.
//
// A step written for a model asks the route serving it, unless the run is
// held to the route its evaluation measured (measuredRoute): then every
// step asks that one, since what the agent may do rests on its model.
func pipelineStages(root, name string, sess *agent.Session, model assist.Model, held string,
	pages []string, done int, payers []string) agent.Stages {

	st := agent.Stages{Pages: pages, Done: done}
	if model == nil {
		return st
	}
	gw, _, _ := modelGateway(root)
	modelFor := func(step agent.PipelineStep) assist.Model {
		if step.Model != "" && held == "" && gw != nil {
			return gw.ForModel(step.Model, "agent:"+name, payers...)
		}
		return model
	}
	st.Model = func(step agent.PipelineStep) (agent.Complete, func() string) {
		m := modelFor(step)
		return stageCharged(sess, m), func() string { return servedName(m) }
	}
	// A decider step asks as a decider is always asked (askDecider):
	// through its own route, charged to whoever the run is for, under its
	// own threshold and what it has earned. Charged to the run as well, as
	// an agent's decide is: the step's asks, up to five, were spent outside
	// the run's money and token budgets.
	st.Decide = func(ctx context.Context, step agent.PipelineStep, state string) (agent.Decided, error) {
		d, err := loadDecider(root, step.Decider)
		if err != nil {
			return agent.Decided{}, err
		}
		res, err := askDecider(ctx, root, d, state, func(m decide.Model) decide.Model {
			return agentexec.ChargedTo(sess, m)
		}, payers...)
		if err != nil {
			return agent.Decided{}, err
		}
		return decidedOf(res), nil
	}
	return st
}

// decidedOf is a decider's result as a step hands it on: each answer on a
// line, the least sure answer's confidence as the step's, and a question
// any answer handed to a person as the reason the run stops.
func decidedOf(res decide.Result) agent.Decided {
	var out agent.Decided
	var lines []string
	least := 1.0
	for _, a := range res.Answers {
		switch {
		case out.Escalate != "" || !a.Escalate:
		case res.Held != "":
			out.Escalate = fmt.Sprintf("the decider %s has not earned deciding alone (%s), so a person answers %q",
				res.Decider, res.Held, a.Question)
		default:
			out.Escalate = fmt.Sprintf("the decider %s was not sure enough of %q: %s", res.Decider, a.Question, a.Why)
		}
		v := a.Value
		if v == "" {
			v = strconv.FormatFloat(a.Score, 'f', -1, 64)
		}
		lines = append(lines, a.Question+": "+v)
		least = min(least, a.Confidence)
	}
	if res.Escalate && out.Escalate == "" {
		out.Escalate = "the decider " + res.Decider + " handed it to a person"
		if res.Note != "" {
			out.Escalate += ": " + res.Note
		}
	}
	if len(res.Answers) == 0 {
		least = 0
	}
	out.Answer, out.Confidence = strings.Join(lines, "\n"), least
	return out
}

// stageCharged is a model's Complete, with what each call used and cost
// counted against the run's budget, as the writer's choices and a decider
// step's asks are (agentexec.ChargedTo).
func stageCharged(sess *agent.Session, m assist.Model) agent.Complete {
	c := agentexec.ChargedTo(sess, m)
	return func(ctx context.Context, system, user string) (string, error) {
		return c.Complete(ctx, system, user)
	}
}

// servedName names what serves a model: the route and its model when a
// gateway does.
func servedName(m assist.Model) string {
	s := servedBy(m)
	if s.Route != "" && s.Model != "" && s.Route != s.Model {
		return s.Route + " (" + s.Model + ")"
	}
	return strings.TrimSpace(s.Route + s.Model)
}

// writerInstructions are what the model deciding a run is told: a
// pipeline's writer step's own instructions first, then the agent's.
func writerInstructions(m agent.Manifest) string {
	w := m.Writer()
	if w == nil || strings.TrimSpace(w.Instructions) == "" {
		return m.Instructions
	}
	if strings.TrimSpace(m.Instructions) == "" {
		return w.Instructions
	}
	return w.Instructions + "\n\n" + m.Instructions
}

// pipelineDecidersHere refuses a pipeline whose decider step names a
// decider this store does not have: a step that could only ever hand its
// question to a person reads as a decision and is none.
func pipelineDecidersHere(root string, m agent.Manifest) error {
	var set *decide.Set
	for _, st := range m.Steps {
		if st.Role != agent.RoleDecider {
			continue
		}
		if set == nil {
			var err error
			if set, err = decide.Load(decidersPath(root)); err != nil {
				return err
			}
		}
		if _, ok := set.Get(st.Decider); !ok {
			return fmt.Errorf("%s's step %s asks the decider %q, which this store does not have (quilzo decide list)",
				m.Name, st.Name, st.Decider)
		}
	}
	return nil
}
