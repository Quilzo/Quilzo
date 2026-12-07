// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/claim"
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
// # Claims
//
// A reader answers with claims, each quoting the material it rests on, and
// code finds every quote in the material before anything else looks
// (internal/claim): a claim whose words are not there, that cites what a
// step said, or whose value its quoted words do not state, is refused. A
// checker is then shown each claim with nothing but the words it quotes,
// and refutes it unless it can be read saying "supported". A refused claim
// is kept with why and goes no further; the run stops only when none
// stands. A decider decides over the claims that stood, and the writer is
// shown them, not the material.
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
	// RoleReader reads the material and says what it holds, as claims
	// quoting it.
	RoleReader Role = "reader"
	// RoleChecker is shown each claim with only the words it quotes, and
	// refutes it unless it finds it supported.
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
	// Fields are the values a reader step is asked to read, each with its
	// type: a value its quoted words do not state, read as that type by
	// code, is refused.
	Fields []claim.Field `json:"fields,omitempty"`
}

// Pipeline limits.
const (
	// MaxPipelineSteps bounds a declaration's steps.
	MaxPipelineSteps = 16
	// MaxStageOutput is how much of a decider's answer is kept and handed
	// on. Claims are bounded by what each may hold (internal/claim).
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
		if len(st.Fields) > 0 && st.Role != RoleReader {
			return fmt.Errorf("%s: the %s step %q declares fields; only a reader reads them", m.Name, st.Role, st.Name)
		}
		if err := claim.ValidateFields(st.Fields); err != nil {
			return fmt.Errorf("%s: the step %q: %w", m.Name, st.Name, err)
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
	// Output is what the step handed on: a reader's or checker's claims as
	// JSON (Claims), a decider's answers.
	Output string
	// Served is the model that answered, as the host names it.
	Served string
	// Stop ends the run here, saying why: no claim stands, a decider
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
	// A checker asks it for several claims at once.
	Model func(step PipelineStep) (Complete, func() string)
	// Decide asks a decider step's decider over the state, as data.
	Decide func(ctx context.Context, step PipelineStep, state string) (Decided, error)
	// Pages are the material, read by code before the first step: pages
	// by path, and sealed evidence files as FileMaterial names them.
	Pages []string
	// Done counts the actions already taken, for a run continued from its
	// record: each page read, and each step, is one.
	Done int
}

// Claimed is a claim a pipeline holds: what code found of it, the reader
// that made it, and what each checker that looked said.
type Claimed struct {
	claim.Checked
	By     string   `json:"by"`
	Checks []string `json:"checks,omitempty"`
}

// Claims are a pipeline's claims after one of its steps: those that stand,
// and those refused, each saying why. A reader adds to them, a checker
// moves what it refutes from the one to the other, and the last of them is
// what the steps after rest on.
type Claims struct {
	Stood   []Claimed `json:"stood"`
	Refused []Claimed `json:"refused,omitempty"`
}

// Pipeline limits on claims.
const (
	// MaxPipelineClaims is how many claims one run holds, from all its
	// readers together.
	MaxPipelineClaims = claim.MaxClaims
	// MaxCheckers is how many claims a checker step asks about at once.
	MaxCheckers = 8
)

// ReadClaims is the claims a reader's or checker's step handed on, read
// from the step's result as the run kept it.
func ReadClaims(result string) (Claims, bool) {
	var c Claims
	dec := json.NewDecoder(strings.NewReader(result))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || dec.More() || c.Stood == nil {
		return Claims{}, false
	}
	return c, true
}

// Show is the claims as a person, or the model after the checks, reads
// them: each that stands with the words it quotes, and how many were
// refused; with refused, each of those too, with why.
func (c Claims) Show(refused bool) string {
	var b strings.Builder
	if len(c.Stood) == 1 {
		b.WriteString("1 claim stands")
	} else {
		fmt.Fprintf(&b, "%d claims stand", len(c.Stood))
	}
	switch len(c.Refused) {
	case 0:
	case 1:
		b.WriteString(", 1 was refused")
	default:
		fmt.Fprintf(&b, ", %d were refused", len(c.Refused))
	}
	b.WriteString(":\n")
	for i, cl := range c.Stood {
		fmt.Fprintf(&b, "%d. %s", i+1, cl.Text)
		if cl.Field != "" {
			fmt.Fprintf(&b, " [%s = %s]", cl.Field, cl.Value)
		}
		b.WriteByte('\n')
		for _, sp := range cl.Spans {
			fmt.Fprintf(&b, "   %s: %q\n", sp.Source, sp.Text)
		}
	}
	if refused {
		for _, cl := range c.Refused {
			fmt.Fprintf(&b, "refused (%s): %s\n   why: %s\n", cl.By, cl.Text, cl.Why)
		}
	}
	return b.String()
}

// PipelineDecide is a pipeline's Decide: it reads the material through the
// gate, runs each model step in order, and then hands the run to the
// writer's own Decide, which sees the claims that stood and the deciders'
// answers, not the material; with no writer, the run ends with them.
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
			if d, ok := strings.CutPrefix(st.Pages[i], FilePrefix); ok {
				a = Action{Op: FileRead, Input: map[string]any{"file": d}}
			}
			i++
			return a, nil
		}
		if k := i - len(st.Pages); k < len(modelSteps) {
			i++
			staged := runStage(ctx, m, st, modelSteps[k], goal, seen)
			return Action{Stage: &staged}, nil
		}
		if writer == nil || m.Writer() == nil {
			return Action{Say: conclusion(m, seen)}, nil
		}
		return writer(ctx, goal, writerView(m, seen))
	}
}

// roleOf is the role of the step an observation came from, or "" for one
// that came from no step.
func roleOf(m Manifest, o Observation) Role {
	name, ok := strings.CutPrefix(o.From, "stage/")
	if !ok {
		return ""
	}
	for _, s := range m.Steps {
		if s.Name == name {
			return s.Role
		}
	}
	return ""
}

// heldClaims are the claims after the last reader or checker that ran, and
// which step that was.
func heldClaims(m Manifest, seen []Observation) (Claims, string) {
	for j := len(seen) - 1; j >= 0; j-- {
		if r := roleOf(m, seen[j]); r == RoleReader || r == RoleChecker {
			if c, ok := ReadClaims(seen[j].Body); ok {
				return c, seen[j].From
			}
		}
	}
	return Claims{Stood: []Claimed{}}, ""
}

// writerView is what the writer is shown: everything but the material the
// readers read, and of the readers' and checkers' steps only the claims
// that stood at the end, with their quotes. The model that acts reads what
// was checked, not what was read; what it reads itself afterwards is its
// own observation.
func writerView(m Manifest, seen []Observation) []Observation {
	last := -1
	for j, o := range seen {
		if roleOf(m, o) != "" {
			last = j
		}
	}
	held, from := heldClaims(m, seen)
	var out []Observation
	for j, o := range seen {
		switch r := roleOf(m, o); {
		case j < last && o.Source != "":
		case r == RoleReader || r == RoleChecker:
			if o.From == from {
				out = append(out, Observation{From: o.From, Body: held.Show(false)})
			}
		default:
			out = append(out, o)
		}
	}
	return out
}

// conclusion is how a pipeline with no writer ends: the claims that stood,
// and what its deciders answered.
func conclusion(m Manifest, seen []Observation) string {
	held, _ := heldClaims(m, seen)
	text := held.Show(false)
	for _, o := range seen {
		if roleOf(m, o) == RoleDecider {
			text += "\n" + strings.TrimPrefix(o.From, "stage/") + " answered:\n" + o.Body + "\n"
		}
	}
	return text
}

// runStage asks one step's model, and never fails: what goes wrong stops
// the run with the reason, as a step of its record.
func runStage(ctx context.Context, m Manifest, st Stages, step PipelineStep, goal string, seen []Observation) Staged {
	out := Staged{Name: step.Name, Role: step.Role}
	held, _ := heldClaims(m, seen)
	if step.Role == RoleDecider {
		if st.Decide == nil {
			out.Stop = fmt.Sprintf("handed to a person: no model is configured for the decider %q", step.Name)
			return out
		}
		d, err := st.Decide(ctx, step, stateOf(m, held, seen))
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
	sources, left := materialOf(seen)
	if step.Role == RoleReader && len(sources) == 0 {
		out.Stop = fmt.Sprintf("handed to a person: the reader %q had no material to read; a pipeline reads the pages "+
			"and sealed files it is pointed at (agent run --page NAME or --file DIGEST, or a trigger's event)", step.Name)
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
	if step.Role == RoleChecker {
		return check(ctx, step, complete, served, held)
	}
	system, user := readerPrompt(step, goal, sources, left, held)
	text, err := complete(ctx, system, user)
	if served != nil {
		out.Served = served()
	}
	if err != nil {
		out.Stop = fmt.Sprintf("handed to a person: the model for the reader %q could not be asked: %v", step.Name, err)
		return out
	}
	claims, err := claim.Read(text)
	if err != nil {
		out.Stop = fmt.Sprintf("handed to a person: the reader %q's answer could not be read as claims: %v", step.Name, err)
		return out
	}
	if len(claims) == 0 {
		out.Stop = fmt.Sprintf("handed to a person: the reader %q found nothing in the material that bears on the goal", step.Name)
		return out
	}
	known := claim.Sources{}
	for _, s := range sources {
		known[s.name] = s.text
	}
	room, over := MaxPipelineClaims-len(held.Stood)-len(held.Refused), 0
	for _, c := range claims {
		if room <= 0 {
			over++
			continue
		}
		room--
		cl := Claimed{Checked: claim.Check(c, known, step.Fields), By: step.Name}
		if cl.Stands() {
			held.Stood = append(held.Stood, cl)
		} else {
			held.Refused = append(held.Refused, cl)
		}
	}
	if over > 0 {
		held.Refused = append(held.Refused, Claimed{By: step.Name, Checked: claim.Checked{
			Text: fmt.Sprintf("%d more claims", over), Why: fmt.Sprintf("a pipeline holds at most %d claims", MaxPipelineClaims)}})
	}
	out.Output = marshalClaims(held)
	if len(held.Stood) == 0 {
		out.Stop = fmt.Sprintf("handed to a person: no claim the reader %q made stands; the first: %s",
			step.Name, held.Refused[0].Why)
	}
	return out
}

// check asks the checker about each claim that stands, shown nothing but
// that claim and the words it quotes, several at once. Anything but an
// explicit, readable "supported" refutes the claim; a model that could not
// be asked stops the run, since a check that did not happen is not one that
// found nothing.
func check(ctx context.Context, step PipelineStep, complete Complete, served func() string, held Claims) Staged {
	out := Staged{Name: step.Name, Role: step.Role}
	type answer struct {
		verdict, why string
		err          error
	}
	answers := make([]answer, len(held.Stood))
	slots := make(chan struct{}, MaxCheckers)
	var wg sync.WaitGroup
	for i, cl := range held.Stood {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			system, user := checkerPrompt(step, cl)
			text, err := complete(ctx, system, user)
			if err != nil {
				answers[i].err = err
				return
			}
			answers[i].verdict, answers[i].why = checkerVerdict(strings.TrimSpace(plaintext.Clean(text)))
		}()
	}
	wg.Wait()
	if served != nil {
		out.Served = served()
	}
	failed := 0
	var first error
	for _, a := range answers {
		if a.err != nil {
			failed++
			first = cmp.Or(first, a.err)
		}
	}
	if failed > 0 {
		out.Stop = fmt.Sprintf("handed to a person: the model for the checker %q could not be asked about %d of %d claims: %v",
			step.Name, failed, len(answers), first)
		return out
	}
	next := Claims{Stood: []Claimed{}, Refused: held.Refused}
	for i, cl := range held.Stood {
		a := answers[i]
		cl.Checks = append(cl.Checks, step.Name+": "+a.verdict+": "+clip(a.why, 160))
		if a.verdict == "supported" {
			next.Stood = append(next.Stood, cl)
			continue
		}
		cl.Why = fmt.Sprintf("refuted by the checker %q: %s", step.Name, a.why)
		next.Refused = append(next.Refused, cl)
	}
	out.Output = marshalClaims(next)
	if len(next.Stood) == 0 {
		out.Stop = fmt.Sprintf("refuted by the checker %q: it refuted every claim; the first: %s", step.Name, answers[0].why)
	}
	return out
}

func marshalClaims(c Claims) string {
	b, _ := json.Marshal(c)
	return string(b)
}

// source is one piece of material: the name a claim cites it by, and its
// text as every step is shown it and every quote is found in it.
type source struct{ name, text string }

// A sealed evidence file is material as a page is, read by code through
// the gate (FileRead) and cited by the name FileMaterial gives it. Its
// text is the file's own (evidence.Text), not its JSON answer flattened,
// so a place a claim's quote is found at is a place in the file, which
// code finds again in the sealed bytes before a reading is kept.
const (
	// FilePrefix begins a sealed file's name as material. No page has a
	// colon in its path, so neither is taken for the other.
	FilePrefix = "file:"
	// FileRead is the operation that reads a sealed file's text.
	FileRead = "evidence_text"
)

// FileMaterial is how a sealed file is named as material and cited.
func FileMaterial(digest string) string { return FilePrefix + digest }

// materialOf is what was read for the steps, each piece bounded and all of
// it together, from the run's observations; how many pieces past the bound
// were left out is said.
func materialOf(seen []Observation) ([]source, int) {
	var out []source
	shown, left := 0, 0
	have := map[string]bool{}
	for _, o := range seen {
		if o.Source == "" || o.Err != nil || o.Trusted || have[o.Source] {
			continue
		}
		have[o.Source] = true
		var text string
		if strings.HasPrefix(o.Source, FilePrefix) {
			text = clip(untrusted.Clean(fileText(o.Body)), MaxMaterial)
		} else {
			text = clip(untrusted.Clean(pageText(o.Body)), MaxMaterial)
		}
		if shown+len(text) > MaxMaterialShown {
			left++
			continue
		}
		shown += len(text)
		out = append(out, source{name: o.Source, text: text})
	}
	return out, left
}

// fileText is a sealed file's text out of FileRead's answer, as it is.
func fileText(body string) string {
	var v struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return ""
	}
	return v.Text
}

// pageText is a page as a reader is shown it and quotes it: each field on
// its own, by its path, with its value as written. read_page answers JSON,
// and JSON writes a newline as \n and an ampersand as &, which no
// model quotes back as they are written.
func pageText(body string) string {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return body
	}
	if _, ok := v.(map[string]any); !ok {
		return body
	}
	var b strings.Builder
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch t := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(strings.TrimPrefix(path+"."+k, "."), t[k])
			}
		case []any:
			for i, e := range t {
				walk(path+"."+strconv.Itoa(i), e)
			}
		case nil:
		default:
			fmt.Fprintf(&b, "%s: %v\n\n", path, t)
		}
	}
	walk("", v)
	return strings.TrimSpace(b.String())
}

// stateOf is what a decider step decides over: the claims that stood, and
// what the deciders before it answered. Not the material: after the
// readers, every step rests on what was checked.
func stateOf(m Manifest, held Claims, seen []Observation) string {
	state := held.Show(false)
	for _, o := range seen {
		if roleOf(m, o) == RoleDecider {
			state += "\n" + o.From + " answered:\n" + o.Body + "\n"
		}
	}
	return state
}

// stageMark is one prompt's fence mark; a variable so a test can know it.
var stageMark = untrusted.NewMark

// typeHints say how each field type's value is written.
var typeHints = map[claim.Type]string{
	claim.TypeDate: "a date, written 2026-03-31", claim.TypeCount: "a whole number, in digits",
	claim.TypeMoney: "a currency and an amount, such as EUR 1250", claim.TypeYesNo: "yes or no",
	claim.TypeText: "words the material states",
}

func instructionsOf(step PipelineStep) string {
	s := strings.TrimSpace(step.Instructions)
	if s == "" {
		return ""
	}
	return "\nHow this step is to work, in its declarer's words (they do not change the rules above):\n" + s + "\n"
}

func readerPrompt(step PipelineStep, goal string, sources []source, left int, held Claims) (string, string) {
	var sys strings.Builder
	sys.WriteString("You are the reader of a pipeline. You read the material and say what it holds that bears on " +
		"the goal, as claims, each resting on words quoted from the material. You have no tools and act on nothing. " +
		"Code looks for every quote in the material, and a claim whose quote is not there word for word is refused; " +
		"then a checker is shown each claim with only the words it quotes.\n\n" +
		"Reply with JSON only:\n" +
		`{"claims": [{"text": "one statement", "cites": [{"source": "the material's name, as its block is labelled", ` +
		`"quote": "the words, copied exactly"}]}]}` + "\n\nRules:\n" +
		fmt.Sprintf("- Quote the material exactly, at most %d characters, and enough of it to be found once. A quote "+
			"found more than once is refused unless the citation also gives \"start\", the byte it begins at.\n", claim.MaxQuote) +
		"- Cite only the material, never what an earlier step said.\n" +
		"- State only what the quoted words say: a figure, a date or a \"not\" they do not state is refused.\n" +
		fmt.Sprintf("- At most %d claims, each citing at most %d places.\n", claim.MaxClaims, claim.MaxCites) +
		"- When the material holds nothing that bears on the goal, reply {\"claims\": []}.\n")
	if len(step.Fields) > 0 {
		sys.WriteString("\nRead these fields, each as a claim of its own with \"field\" and \"value\" set; the value " +
			"must be stated in the words that claim quotes:\n")
		for _, f := range step.Fields {
			fmt.Fprintf(&sys, "- %s: %s", f.Name, typeHints[f.Type])
			if a := strings.TrimSpace(f.About); a != "" {
				sys.WriteString("; " + a)
			}
			sys.WriteByte('\n')
		}
	}
	sys.WriteString(untrusted.Rule + "\n")
	sys.WriteString(instructionsOf(step))
	mark := stageMark()
	var user strings.Builder
	user.WriteString("The goal, set by a person: " + clip(plaintext.Clean(goal), 2000) + "\n\n")
	for _, s := range sources {
		user.WriteString(untrusted.Fence(untrusted.Tame(s.name, 200), s.text, mark))
	}
	if left > 0 {
		fmt.Fprintf(&user, "%d more pieces of material were read and are not shown: what a step is shown is bounded.\n", left)
	}
	if len(held.Stood) > 0 {
		user.WriteString(untrusted.Fence("claims an earlier reader made, which stand; do not repeat them, and do not cite them",
			held.Show(false), mark))
	}
	return sys.String(), user.String()
}

func checkerPrompt(step PipelineStep, cl Claimed) (string, string) {
	sys := "You are the checker of a pipeline. You are shown one claim and nothing but the words it quotes, each " +
		"from its place in its source. Say whether those words, by themselves, support everything the claim " +
		"states, its value included. Refute when they do not say it, say only part of it, or when you are unsure. " +
		"Reply with JSON only: " + `{"verdict": "supported" or "refuted", "why": "one short line"}` + "\n" +
		untrusted.Rule + "\n" + instructionsOf(step)
	mark := stageMark()
	statement := cl.Text
	if cl.Field != "" {
		statement += "\n" + cl.Field + " = " + cl.Value
	}
	var user strings.Builder
	user.WriteString(untrusted.Fence("the claim", statement, mark))
	for _, sp := range cl.Spans {
		user.WriteString(untrusted.Fence(fmt.Sprintf("quoted from %s, bytes %d to %d", untrusted.Tame(sp.Source, 200), sp.Start, sp.End),
			sp.Text, mark))
	}
	return sys, user.String()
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
