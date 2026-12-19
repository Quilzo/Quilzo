// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/claim"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/register"
)

// A pipeline reads sealed evidence files as it reads pages (agent run
// --file), through the gate: the agent holds the operation that reads a
// file's text (agent.FileRead), whoever runs it may read evidence, and the
// run is labelled with the class of what it read before any model sees
// it. What its readers read out of a file with a declared field is kept
// as a reading (evidence.KeepReadings), found again in the sealed bytes by
// code first: never evidence by itself, and counted by a control test only
// once code and a checker on another model verified it, or a person
// confirmed it (quilzo evidence confirm).

// pipelineMaterial is what a pipeline's run is about: the pages named, and
// the sealed files named, each by its digest as material names one
// (agent.FileMaterial). Pages or files for an agent that is not a
// pipeline are refused, as a file is for a pipeline that does not hold
// the operation reading one or for a caller who may not read evidence.
func pipelineMaterial(root string, caller *Caller, name string, pages, files []string) ([]string, error) {
	if len(pages) == 0 && len(files) == 0 {
		return nil, nil
	}
	set, err := loadAgents(root)
	if err != nil {
		return nil, err
	}
	m, ok := set.Agents[name]
	if !ok {
		// The run says there is no such agent, as it does with nothing to
		// read.
		return pages, nil
	}
	if m.Kind != agent.KindPipeline {
		return nil, errMisused{fmt.Errorf("%s is a %s, and only a pipeline reads the pages and files it is pointed at", name, m.Kind)}
	}
	out := slices.Clone(pages)
	if len(files) == 0 {
		return out, nil
	}
	if !slices.Contains(m.Capabilities, agent.FileRead) {
		return nil, fmt.Errorf("%s does not hold %s, the operation that reads a sealed file's text: add it to the "+
			"capabilities its declaration lists", name, agent.FileRead)
	}
	if err := authorise(root, caller, auth.ActReadEvidence, register.Area); err != nil {
		return nil, err
	}
	g, err := evidenceReader(root)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		file, err := g.FileNamed(f)
		if err != nil {
			return nil, evidenceError(err)
		}
		out = append(out, agent.FileMaterial(string(file.Record.Digest)))
	}
	return out, nil
}

// keepReadings keeps what a pipeline's run read out of sealed files, as
// the evidence clerk acting for whoever ran it.
func keepReadings(root string, caller *Caller, m agent.Manifest, runID string, t agent.Trace) (evidence.Kept, error) {
	rs, notes := pipelineReadings(m, t)
	if len(rs) == 0 || caller == nil {
		return evidence.Kept{Notes: notes}, nil
	}
	s, err := open(root)
	if err != nil {
		return evidence.Kept{Notes: notes}, err
	}
	r := register.Open(s)
	r.Audit = func(rec audit.Record) error { return recordE(root, rec) }
	r.Ready = func() error { return auditReady(root) }
	by := register.Actor{Name: caller.Name, Kind: caller.Kind,
		May: func(act auth.Action, resource string) error { return authorise(root, caller, act, resource) }}
	kept, err := evidence.New(r).KeepReadings(by, "readings of sealed files by the run "+runID, rs)
	kept.Notes = append(notes, kept.Notes...)
	return kept, err
}

// pipelineReadings are the readings a pipeline's run made of sealed files,
// from its claims after its last reader or checker, as the steps after
// them were shown them: each claim with a declared field that stood, or
// that a checker refuted, resting on a file's words that state its value.
// A field one run read two ways in one file is kept neither way, and said.
//
// A check counts as a second opinion when the checker is on another model
// than the reader (agent.Manifest.OneModel): one that is the reader's own
// model is a second look, and leaves the reading unchecked.
func pipelineReadings(m agent.Manifest, t agent.Trace) ([]evidence.Reading, []string) {
	types := map[string]map[string]claim.Type{}
	for _, st := range m.Steps {
		if st.Role == agent.RoleReader {
			types[st.Name] = map[string]claim.Type{}
			for _, f := range st.Fields {
				types[st.Name][f.Name] = f.Type
			}
		}
	}
	served := map[string]string{}
	for _, st := range t.Steps {
		if st.Stage != "" && st.Role == agent.RoleReader {
			served[st.Stage] = st.Served
		}
	}
	var held agent.Claims
	for j := len(t.Steps) - 1; j >= 0; j-- {
		st := t.Steps[j]
		if st.Stage == "" || st.Role != agent.RoleReader && st.Role != agent.RoleChecker {
			continue
		}
		if c, ok := agent.ReadClaims(st.Result); ok {
			held = c
			break
		}
	}
	oneModel := map[string]bool{}
	for _, name := range m.OneModel() {
		oneModel[name] = true
	}
	type key struct {
		file  register.Digest
		field string
	}
	picked := map[key]evidence.Reading{}
	stood := map[key]bool{}
	twice := map[key]bool{}
	var order []key
	add := func(cl agent.Claimed, checker register.Verdict) {
		typ, ok := types[cl.By][cl.Field]
		if cl.Field == "" || cl.Value == "" || !ok {
			return
		}
		for _, sp := range cl.Spans {
			d, isFile := strings.CutPrefix(sp.Source, agent.FilePrefix)
			if !isFile || !claim.Reproduces(typ, sp.Text, cl.Value) {
				continue
			}
			k := key{register.Digest(d), cl.Field}
			r := evidence.Reading{File: k.file, Field: cl.Field, Type: typ, Value: cl.Value, Quote: sp.Text,
				Start: sp.Start, Route: served[cl.By], Checker: checker}
			prev, seen := picked[k]
			isStood := checker != evidence.Refuted
			switch {
			case !seen:
				picked[k], stood[k] = r, isStood
				order = append(order, k)
			case isStood && !stood[k]:
				picked[k], stood[k] = r, true
			case isStood && prev.Value != r.Value:
				twice[k] = true
			}
			return
		}
	}
	for _, cl := range held.Stood {
		v := evidence.Unchecked
		for _, c := range cl.Checks {
			if name, _, _ := strings.Cut(c, ":"); !oneModel[name] {
				v = evidence.Verified
			}
		}
		add(cl, v)
	}
	// Refused by a checker, a claim keeps the spans code found; refused by
	// code, it has none, and there is no reading.
	for _, cl := range held.Refused {
		if len(cl.Spans) > 0 {
			add(cl, evidence.Refuted)
		}
	}
	var out []evidence.Reading
	var notes []string
	for _, k := range order {
		if twice[k] {
			notes = append(notes, fmt.Sprintf("%s was read two ways in the same file, so neither was kept", k.field))
			continue
		}
		out = append(out, picked[k])
	}
	return out, notes
}

// sayReadings is what a run kept of its readings, as the command line
// says it.
func sayReadings(k evidence.Kept, problem string) {
	if n := len(k.Written); n > 0 {
		fmt.Printf("  %skept %d %s of sealed files, which a test counts only once code and a checker on another "+
			"model verified %s, or a person confirmed %s (quilzo evidence readings)%s\n",
			dim, n, plural(n, "reading", "readings"), plural(n, "it", "them"), plural(n, "it", "them"), reset)
	}
	for _, n := range k.Notes {
		fmt.Printf("  %s%s%s\n", yellow, n, reset)
	}
	if problem != "" {
		fmt.Printf("  %sits readings were not kept: %s%s\n", yellow, problem, reset)
	}
}

// plural is one of two words by a count.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
