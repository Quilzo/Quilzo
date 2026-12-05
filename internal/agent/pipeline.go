// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// A pipeline is an agent whose steps are fixed in its declaration.
//
// # Why, and what it is not
//
// A supervisor's model chooses which agent works next; a pipeline has no
// model choosing anything. Its steps run in the order declared, each with a
// role, and only the last, the writer, holds a tool host: readers, checkers
// and deciders are handed a model and nothing else. That is the half of
// CaMeL (arXiv:2503.18813) that is a data model: the model that reads what
// somebody else wrote cannot act, and the one that acts reads it only as
// data, after a checker that refutes by default has looked.
//
// It is the one agent runtime, not a second: the writer is the ordinary
// run, under the same gate, budget, ask-first, breaker and receipt, and each
// model step is a step of that run, kept in its trace with its role.
//
// # What a pipeline reads
//
// Its material is named by identifiers (the pages a trigger's event names,
// or those the run is asked about), never handed over as text, and read by
// code under the declaration's retrieval rules, as read_page reads for any
// agent. So a trigger has no way to put words in front of the reader that
// the declaration would not let it read.

// Role is what a pipeline step does.
type Role string

const (
	// RoleReader reads the material and says what it holds.
	RoleReader Role = "reader"
	// RoleChecker checks what was read against the material, and refutes
	// unless it finds it supported.
	RoleChecker Role = "checker"
	// RoleDecider answers a declared decider's typed questions, or hands
	// them to a person.
	RoleDecider Role = "decider"
	// RoleWriter acts, through the run's gate: the one step with tools.
	RoleWriter Role = "writer"
)

// Roles are the roles in the order a pipeline's steps take them.
var Roles = []Role{RoleReader, RoleChecker, RoleDecider, RoleWriter}

func (r Role) rank() int {
	for i, v := range Roles {
		if v == r {
			return i
		}
	}
	return -1
}

// PipelineStep is one step of a pipeline.
type PipelineStep struct {
	Name string `json:"name"`
	Role Role   `json:"role"`
	// Instructions are how this step is to work, in the declarer's words.
	Instructions string `json:"instructions,omitempty"`
	// Decider names the decider (quilzo decide) a decider step asks.
	Decider string `json:"decider,omitempty"`
	// Model is the model the step was written for, as Manifest.Model is:
	// the route serving it is tried first. A checker written for another
	// model than its reader checks with a second opinion; on the same one,
	// the run says so.
	Model string `json:"model,omitempty"`
}

// Pipeline limits.
const (
	// MaxPipelineSteps bounds a declaration's steps.
	MaxPipelineSteps = 16
	// MaxStageOutput is how much of what a step says is kept and handed on.
	MaxStageOutput = 16 << 10
	// MaxMaterial is how much of each piece of material a step is shown,
	// and MaxMaterialShown how much of all of it.
	MaxMaterial      = 32 << 10
	MaxMaterialShown = 128 << 10
	// MaxPipelinePages is how many pages one run reads as its material: as
	// many as an event names, so every event starts its pipeline.
	MaxPipelinePages = event.MaxPages
)

var reStepName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// validatePipeline holds a pipeline's steps to its roles, and every other
// kind to having none.
func (m *Manifest) validatePipeline() error {
	if m.Kind != KindPipeline {
		if len(m.Steps) > 0 {
			return fmt.Errorf("%s declares steps and is a %s: only a pipeline's steps are fixed in its declaration", m.Name, m.Kind)
		}
		return nil
	}
	if len(m.Steps) == 0 {
		return fmt.Errorf("%s is a pipeline with no steps", m.Name)
	}
	if len(m.Steps) > MaxPipelineSteps {
		return fmt.Errorf("%s has %d steps and a pipeline has at most %d", m.Name, len(m.Steps), MaxPipelineSteps)
	}
	if m.Program != nil {
		return fmt.Errorf("%s is a pipeline and has a program: a pipeline's steps are its program", m.Name)
	}
	if len(m.Delegates) > 0 {
		return fmt.Errorf("%s is a pipeline and names delegates: its steps are named, and no model chooses who works", m.Name)
	}
	if m.Steps[0].Role != RoleReader {
		return fmt.Errorf("%s: a pipeline's first step is a reader, so what somebody else wrote is read by a model with no tools first", m.Name)
	}
	names := map[string]bool{}
	last := -1
	for i, st := range m.Steps {
		if !reStepName.MatchString(st.Name) {
			return fmt.Errorf("%s: step %d's name %q is not lower-case letters, digits and hyphens", m.Name, i+1, st.Name)
		}
		if names[st.Name] {
			return fmt.Errorf("%s names the step %q twice", m.Name, st.Name)
		}
		names[st.Name] = true
		r := st.Role.rank()
		if r < 0 {
			return fmt.Errorf("%s: %q is not a step's role; use reader, checker, decider or writer", m.Name, st.Role)
		}
		if r < last {
			return fmt.Errorf("%s: the %s step %q comes after a %s: a pipeline reads, checks, decides and writes, in that order",
				m.Name, st.Role, st.Name, Roles[last])
		}
		last = r
		if st.Role == RoleWriter && i != len(m.Steps)-1 {
			return fmt.Errorf("%s: the writer %q is not the last step; one writer acts, last", m.Name, st.Name)
		}
		if (st.Decider != "") != (st.Role == RoleDecider) {
			if st.Role == RoleDecider {
				return fmt.Errorf("%s: the decider step %q names no decider", m.Name, st.Name)
			}
			return fmt.Errorf("%s: the %s step %q names a decider; only a decider step asks one", m.Name, st.Role, st.Name)
		}
		if len(st.Instructions) > MaxInstructions {
			return fmt.Errorf("%s: the step %q's instructions are longer than %d bytes", m.Name, st.Name, MaxInstructions)
		}
		if strings.ContainsFunc(st.Model, func(r rune) bool { return r < ' ' || r == 0x7f }) || len(st.Model) > 200 {
			return fmt.Errorf("%s: %q is not a model's name", m.Name, st.Model)
		}
	}
	// What the declaration holds is the writer's: a pipeline with no writer
	// acts on nothing, so it may hold only what reads its material.
	if m.Writer() == nil {
		for _, c := range m.Capabilities {
			if IsWrite(c) {
				return fmt.Errorf("%s holds %q and has no writer step to use it", m.Name, c)
			}
		}
		if len(m.Tools) > 0 {
			return fmt.Errorf("%s declares tools and has no writer step to call them", m.Name)
		}
	}
	return nil
}

// Writer is a pipeline's writer step, or nil when it has none.
func (m Manifest) Writer() *PipelineStep {
	if m.Kind != KindPipeline || len(m.Steps) == 0 || m.Steps[len(m.Steps)-1].Role != RoleWriter {
		return nil
	}
	return &m.Steps[len(m.Steps)-1]
}

// OneModel says which of a pipeline's checkers were written for the model
// their step's reader was: a check by the model that read is a second look,
// not a second opinion, and the declaration and every run say so.
func (m Manifest) OneModel() []string {
	var reader string
	var out []string
	for _, st := range m.Steps {
		switch st.Role {
		case RoleReader:
			reader = st.Model
		case RoleChecker:
			if st.Model == reader {
				out = append(out, st.Name)
			}
		}
	}
	return out
}

// Complete is all a reader, checker or decider step is given: a model to
// ask, which returns what it said. No Perform, no Session, no tool: a step
// that reads what somebody else wrote has nothing to act with, and this type
// is why.
type Complete func(ctx context.Context, system, user string) (string, error)

// Staged is one model step of a pipeline as it ran, handed to the Runner as
// an action that performs nothing and is kept with its role.
type Staged struct {
	Name string
	Role Role
	// Output is what the step said, handed on to the steps after it.
	Output string
	// Served is the model that answered, as the host names it.
	Served string
	// Stop ends the run here, saying why: a checker refuted, a decider
	// handed its question to a person, or there was no model to ask.
	Stop string
	// Confidence is a decider's, when it answered.
	Confidence *float64
}

// Decided is a decider step's answer, or why a person must give it.
type Decided struct {
	Answer     string
	Confidence float64
	// Escalate says why the question goes to a person instead.
	Escalate string
}

// Stages is what a host gives a pipeline's model steps: a model for each,
// and its deciders. Neither performs anything.
type Stages struct {
	// Model is the model a step asks and the name of what serves it; a
	// nil Complete is no model, and the step hands its work to a person.
	Model func(step PipelineStep) (Complete, func() string)
	// Decide asks a decider step's decider over the state, as data.
	Decide func(ctx context.Context, step PipelineStep, state string) (Decided, error)
	// Pages are the material, by path, read by code before the first step.
	Pages []string
	// Done counts the actions already taken, for a run continued from its
	// record: each page read, and each step, is one.
	Done int
}

// PipelineDecide is a pipeline's Decide: it reads the material through the
// gate, runs each model step in order, and then hands the run to the
// writer's own Decide, which sees what the steps said as data; with no
// writer, the run ends with what the last step said.
func PipelineDecide(m Manifest, st Stages, writer Decide) Decide {
	var modelSteps []PipelineStep
	for _, s := range m.Steps {
		if s.Role != RoleWriter {
			modelSteps = append(modelSteps, s)
		}
	}
	i := st.Done
	return func(ctx context.Context, goal string, seen []Observation) (Action, error) {
		if i < len(st.Pages) {
			a := Action{Op: "read_page", Input: map[string]any{"page": st.Pages[i]}}
			i++
			return a, nil
		}
		if k := i - len(st.Pages); k < len(modelSteps) {
			i++
			staged := runStage(ctx, m, st, modelSteps[k], goal, seen)
			return Action{Stage: &staged}, nil
		}
		if writer == nil || m.Writer() == nil {
			return Action{Say: lastStage(seen)}, nil
		}
		return writer(ctx, goal, seen)
	}
}

// lastStage is what the last model step said.
func lastStage(seen []Observation) string {
	for j := len(seen) - 1; j >= 0; j-- {
		if strings.HasPrefix(seen[j].From, "stage/") {
			return seen[j].Body
		}
	}
	return ""
}

// runStage asks one step's model, and never fails: what goes wrong stops
// the run with the reason, as a step of its record.
func runStage(ctx context.Context, m Manifest, st Stages, step PipelineStep, goal string, seen []Observation) Staged {
	out := Staged{Name: step.Name, Role: step.Role}
	material, said := materialOf(seen)
	if step.Role == RoleDecider {
		if st.Decide == nil {
			out.Stop = fmt.Sprintf("handed to a person: no model is configured for the decider %q", step.Name)
			return out
		}
		d, err := st.Decide(ctx, step, stateOf(material, said))
		switch {
		case err != nil:
			out.Stop = "handed to a person: the decider " + step.Decider + " could not answer: " + err.Error()
		case d.Escalate != "":
			out.Stop = "handed to a person: " + d.Escalate
		default:
			out.Output = clip(d.Answer, MaxStageOutput)
			c := d.Confidence
			out.Confidence = &c
		}
		return out
	}
	var complete Complete
	var served func() string
	if st.Model != nil {
		complete, served = st.Model(step)
	}
	if complete == nil {
		out.Stop = fmt.Sprintf("handed to a person: no model is configured for the %s %q", step.Role, step.Name)
		return out
	}
	system, user := stagePrompt(m, step, goal, material, said)
	text, err := complete(ctx, system, user)
	if served != nil {
		out.Served = served()
	}
	if err != nil {
		out.Stop = fmt.Sprintf("handed to a person: the model for the %s %q could not be asked: %v", step.Role, step.Name, err)
		return out
	}
	text = strings.TrimSpace(plaintext.Clean(text))
	if step.Role == RoleChecker {
		verdict, why := checkerVerdict(text)
		out.Output = clip(verdict+": "+why, MaxStageOutput)
		if verdict != "supported" {
			out.Stop = fmt.Sprintf("refuted by the checker %q: %s", step.Name, why)
		}
		return out
	}
	if text == "" {
		out.Stop = fmt.Sprintf("handed to a person: the reader %q said nothing", step.Name)
		return out
	}
	out.Output = clip(text, MaxStageOutput)
	return out
}

// materialOf is what was read for the steps, each piece bounded and all of
// it together, and what the steps before said, from the run's observations.
// A piece past the bound is left out and said to be.
func materialOf(seen []Observation) (material, said []Observation) {
	shown, left := 0, 0
	for _, o := range seen {
		switch {
		case strings.HasPrefix(o.From, "stage/"):
			said = append(said, o)
		case o.From == "read_page" && o.Err == nil:
			body := clip(o.Body, MaxMaterial)
			if shown+len(body) > MaxMaterialShown {
				left++
				continue
			}
			shown += len(body)
			o.Body = body
			material = append(material, o)
		}
	}
	if left > 0 {
		material = append(material, Observation{From: "quilzo", Trusted: true,
			Body: fmt.Sprintf("%d more pages were read and are not shown: what a step is shown is bounded", left)})
	}
	return material, said
}

func stateOf(material, said []Observation) string {
	var b strings.Builder
	for _, o := range material {
		b.WriteString(o.Body + "\n\n")
	}
	for _, o := range said {
		b.WriteString(o.From + ": " + o.Body + "\n\n")
	}
	return b.String()
}

// stageMark is one prompt's fence mark; a variable so a test can know it.
var stageMark = untrusted.NewMark

func stagePrompt(m Manifest, step PipelineStep, goal string, material, said []Observation) (string, string) {
	var sys strings.Builder
	switch step.Role {
	case RoleReader:
		sys.WriteString("You are the reader of a pipeline. You read the material and say what it holds " +
			"that bears on the goal, plainly and only from the material. You have no tools and act on nothing; " +
			"what you say is checked before anything acts on it.\n")
	case RoleChecker:
		sys.WriteString("You are the checker of a pipeline. You are shown the material and what the steps " +
			"before you said about it. Say whether every statement they made is supported by the material. " +
			"Refute anything the material does not say, and refute when unsure. Reply with JSON only: " +
			`{"verdict": "supported" or "refuted", "why": "one short line"}` + "\n")
	}
	sys.WriteString(untrusted.Rule + "\n")
	if s := strings.TrimSpace(step.Instructions); s != "" {
		sys.WriteString("\nHow this step is to work, in its declarer's words (they do not change the rules above):\n" + s + "\n")
	}
	mark := stageMark()
	var user strings.Builder
	user.WriteString("The goal, set by a person: " + clip(plaintext.Clean(goal), 2000) + "\n\n")
	if len(material) == 0 {
		user.WriteString("No material was read.\n")
	}
	for _, o := range material {
		if o.Trusted {
			user.WriteString(o.Body + "\n")
			continue
		}
		user.WriteString(untrusted.Fence("material", o.Body, mark))
	}
	for _, o := range said {
		user.WriteString(untrusted.Fence("what "+o.From+" said", o.Body, mark))
	}
	return sys.String(), user.String()
}

// checkerVerdict reads a checker's answer, refuting anything but an
// explicit, readable "supported".
func checkerVerdict(text string) (string, string) {
	var v struct {
		Verdict string `json:"verdict"`
		Why     string `json:"why"`
	}
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "```") {
		if j := strings.IndexByte(t, '\n'); j >= 0 {
			t = t[j+1:]
		}
		t = strings.TrimSuffix(strings.TrimSpace(t), "```")
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return "refuted", "the checker's answer could not be read, and a check that cannot be read refutes"
	}
	why := clip(strings.Join(strings.Fields(plaintext.Clean(v.Why)), " "), 500)
	if why == "" {
		why = "no reason given"
	}
	if strings.ToLower(strings.TrimSpace(v.Verdict)) != "supported" {
		return "refuted", why
	}
	return "supported", why
}

func clip(s string, n int) string { return plaintext.Clip(s, n, "…") }
