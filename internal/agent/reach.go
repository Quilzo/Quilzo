// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/callrule"
)

// RuleAtom is a rule as an atom of a reach: its words, where those are a
// line the register keeps. A set of addresses is not (a record that cannot
// be erased names nobody), and nor is one of two hundred values: those are
// the rule's name, its call and a digest, so a change is still a change,
// and what it says is read where the rules are.
func RuleAtom(r callrule.Rule, words string) string {
	w := "rule:" + words
	if len(w) > 200 || strings.Contains(w, "@") {
		return "rule:" + r.Name + " on " + r.On + ", " + short(w)
	}
	return w
}

// Reach is what an agent may reach, as a sorted list of plain atoms: its
// model, kind and purpose, each capability and tool, its autonomy, what it
// asks first about, whom it may delegate to, the browser, shell, web, cell,
// program, memory, retrieval and triggers it is given, and the classes of
// data it is declared to handle.
//
// A decision that an agent may go live is a decision about this list
// (register.AISystem's Reach), and the gate compares the list the agent
// has now with the one approved: anything added, removed or changed stops
// the agent until a person approves the new one. The atoms are words a
// person reads in the approval and in the refusal ("tool:api.github.com/
// create_issue was added"), not a digest they have to take on trust; parts
// of the declaration that are structures (a browser's allowed sites, a
// program's steps) are atoms of their own carrying a short digest, so a
// change to them is still a change of reach.
//
// What is not reach is left out: the budget, which only narrows; the
// instructions, which say how and never what is possible; the dialect.
func Reach(m Manifest, classes []string) []string {
	var out []string
	add := func(s string) { out = append(out, s) }
	add("kind:" + string(m.Kind))
	if m.Purpose != "" {
		add("purpose:" + short(m.Purpose))
	}
	if m.Model != "" {
		add("model:" + m.Model)
	}
	add("autonomy:" + string(m.Autonomy))
	if m.HumanApproval {
		add("human-approval")
	}
	for _, c := range m.Capabilities {
		add("cap:" + c)
	}
	for _, t := range m.Tools {
		w := ""
		if t.Writes {
			w = " (writes)"
		}
		add("tool:" + t.Host + "/" + t.Name + w)
	}
	for _, a := range m.AskFirst {
		add("ask-first:" + a)
	}
	for _, r := range m.Rules {
		add(RuleAtom(r, r.Words()))
	}
	for _, d := range m.Delegates {
		add("delegate:" + d)
	}
	for name, part := range map[string]any{"browser": m.Browser, "shell": m.Shell, "web": m.Web, "cell": m.Cell, "program": m.Program} {
		if b, _ := json.Marshal(part); string(b) != "null" {
			add(name + ":" + short(string(b)))
		}
	}
	if len(m.Triggers) > 0 {
		b, _ := json.Marshal(m.Triggers)
		add("triggers:" + short(string(b)))
	}
	if b, _ := json.Marshal(m.Memory); string(b) != "{}" {
		add("memory:" + short(string(b)))
	}
	if b, _ := json.Marshal(m.Retrieval); string(b) != "{}" {
		add("retrieval:" + short(string(b)))
	}
	for _, c := range classes {
		add("class:" + c)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// short is the first twelve hexadecimal characters of s's SHA-256: enough
// to say that something changed, which is all an atom of it is for.
func short(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

// ReachChange says what changed between an approved reach and the reach
// now: what was added, then what was removed.
func ReachChange(approved, now []string) (added, removed []string) {
	for _, a := range now {
		if !slices.Contains(approved, a) {
			added = append(added, a)
		}
	}
	for _, a := range approved {
		if !slices.Contains(now, a) {
			removed = append(removed, a)
		}
	}
	return added, removed
}
