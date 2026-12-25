// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/skill"
)

// Whoever agrees to an agent reads its badge, so there is no ability one can
// hold that the badge has no words for.
func TestEveryAbilityHasWordsInABadge(t *testing.T) {
	root := demoStore(t)
	for _, op := range slices.Sorted(maps.Keys(knownCapabilities(root))) {
		if !agent.InBadge(op) {
			t.Errorf("a badge has no words for %s: give it some in opSays (internal/agent/badge.go)", op)
		}
	}
}

// keepSkill keeps a skill in use at root.
func keepSkill(t *testing.T, root, name, how string) skill.Held {
	t.Helper()
	st := skillStore(root)
	h, err := st.Put(skill.Folder{skill.File: []byte("---\nname: " + name + "\ndescription: How " + name + " is done.\n---\n\n" + how + "\n")}, "dana", "a file", time.Now())
	if err == nil {
		err = st.Set(name, skill.Asked, h.Digest, "dana", time.Now())
	}
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// An agent is declared by what it is for, what it may do and the skills it
// works by, with no kind chosen, and the terminal says in words what that
// lets it do.
func TestAnAgentIsDeclaredWithNoKind(t *testing.T) {
	root, owner := accessStore(t)
	h := keepSkill(t, root, "price-list", "Change the table, then the date under it.")
	o, e, code := cliRun(t, root, owner, "agent", "new", "prices", "--does", "Keeps the price list right", "--skill", "price-list", "--can", "list_records")
	if code != 0 || !strings.Contains(o, "Reads pages and records. Changes pages.") || !strings.Contains(o, "price-list") {
		t.Fatalf("%d %s%s", code, o, e)
	}
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	m := set.Agents["prices"]
	if m.Kind != "" || m.Purpose != "Keeps the price list right" || !slices.Equal(m.Skills, []string{"price-list"}) || !m.Holds("list_records") || m.Holds("publish") {
		t.Fatalf("%+v", m)
	}
	for _, args := range [][]string{{"agent", "list"}, {"agent", "check"}} {
		if o, e, code := cliRun(t, root, owner, args...); code != 0 || !strings.Contains(o, "prices") {
			t.Errorf("%v: %d %s%s", args, code, o, e)
		}
	}
	if _, e, code := cliRun(t, root, owner, "agent", "new", "other", "--does", "x", "--skill", "no-such"); code == 0 || !strings.Contains(e, "no skill called no-such") {
		t.Errorf("declared to work by a skill there is not: %d %s", code, e)
	}
	if o, _, code := cliRun(t, root, owner, "skill", "off", "price-list"); code != 0 || !strings.Contains(o, "prices works by it") {
		t.Errorf("who stops is not said: %d %s", code, o)
	}
	if o, _, code := cliRun(t, root, owner, "agent", "check"); code == 0 || !strings.Contains(o, "works by the skill price-list") {
		t.Errorf("an agent that cannot run is passed: %d %s", code, o)
	}
	if err := skillStore(root).Set("price-list", skill.On, h.Digest, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, owner, "agent", "check"); code != 0 {
		t.Error(e)
	}
}

// A run is told its skills as they are when it starts, its record says which
// they were, and one that cannot be used stops it.
func TestARunWorksByItsSkills(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := demoStore(t)
	declaredAutonomy(t, root)
	var told []string
	pages := writesPages()
	pricedGateway(t, root, &pricedModels{choose: func(prompt string) string { told = append(told, prompt); return pages(prompt) }}, false)
	h := keepSkill(t, root, "price-list", "Change the table, then the date under it.")
	sup, wr := boss("writer"), handedWriter()
	sup.Kind, wr.Kind = "", ""
	sup.Skills, wr.Skills = []string{"price-list"}, []string{"price-list"}
	declareBoss(t, root, sup, wr)
	run := func() error {
		_, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana"))
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n == 0 {
		t.Error("an agent of no kind handed on nothing")
	}
	n := 0
	for _, p := range told {
		if strings.Contains(p, "Change the table, then the date under it.") {
			n++
		}
	}
	if n == 0 || n != len(told) {
		t.Errorf("%d of %d questions said how it is done here", n, len(told))
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e audit.Event) bool {
		return e.Action == "agent.run" && strings.HasPrefix(e.Detail["skill"], "price-list ") && strings.Contains(h.Digest, strings.TrimPrefix(e.Detail["skill"], "price-list "))
	}) {
		t.Error("the record of the run does not say what it worked by")
	}

	if err := skillStore(root).Set("price-list", skill.Off, h.Digest, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "price-list") {
		t.Errorf("it ran without the skill it works by: %v", err)
	}
	if _, err := manifestLoader(root)("writer"); err == nil || !strings.Contains(err.Error(), "price-list") {
		t.Errorf("work was handed to one without its skill: %v", err)
	}
	if err := skillStore(root).Remove("price-list"); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "no skill called price-list") {
		t.Errorf("%v", err)
	}

	for _, name := range []string{"one", "two", "three"} {
		keepSkill(t, root, name, strings.Repeat(name+" and so on. ", 1900))
	}
	m := handedWriter()
	m.Skills = []string{"one", "two", "three"}
	if _, err := withSkills(root, m); err == nil || !strings.Contains(err.Error(), "the most is 64 KB") {
		t.Errorf("every decision would carry it all: %v", err)
	}
}
