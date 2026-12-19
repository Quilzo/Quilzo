// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/memory"
)

// Memory performs remember and recall for a run. See internal/memory: what
// is kept is about the person who started the run, what was learnt after
// somebody else's words is held until a person confirms it, and what is
// recalled is private to that person.
type Memory struct {
	// Remember keeps an entry; the host knows whose run this is. tier is
	// how far it can be trusted (memory.TierPerson and the others); key,
	// for a fact, names what it is about, so a newer one replaces it; class
	// is the highest class of data the run has read (internal/dataclass).
	Remember func(kind, text string, held bool, sources, tier, key string, class dataclass.Class) (memory.Entry, error)
	// Recall is what the run's person's memory holds for a query.
	Recall func(query string, kinds map[string]bool) ([]memory.Entry, error)
	// About names the person, for what the run now holds in private.
	About string
	// Accepts is the highest class of data a model the run may use
	// accepts: what was learnt above it is not recalled, since it could be
	// sent to none of them. Nil is internal, the least any model is sent.
	Accepts func() dataclass.Class
}

// MaxRecalled is how much one recall returns.
const MaxRecalled = 20

// WithMemory routes remember and recall to the run's memory and everything
// else to perform.
func WithMemory(m Memory, s *agent.Session,
	perform func(context.Context, agent.Action) (string, error)) func(context.Context, agent.Action) (string, error) {
	return func(ctx context.Context, a agent.Action) (string, error) {
		if a.Op != "remember" && a.Op != "recall" {
			return perform(ctx, a)
		}
		if err := s.Check(a.Op); err != nil {
			return "", err
		}
		if m.Remember == nil || m.Recall == nil {
			return "", fmt.Errorf("%s is permitted and this host keeps no memory", a.Op)
		}
		decl := s.Manifest().Memory
		kinds := map[string]bool{memory.Episodic: decl.Episodic, memory.Semantic: decl.Semantic,
			memory.Procedural: decl.Procedural}
		if a.Op == "recall" {
			query, _ := a.Input["query"].(string)
			found, err := m.Recall(query, kinds)
			if err != nil {
				return "", err
			}
			// What was learnt from data no model this run may use accepts
			// stays where it is; what is recalled labels the run.
			found, withheld, top := m.Recallable(found)
			if len(found) == 0 {
				if withheld > 0 {
					return fmt.Sprintf("nothing is remembered that a model this run may use may be sent: %d "+
						"matching were learnt from data above %s", withheld, top), nil
				}
				return "nothing is remembered that matches", nil
			}
			for _, e := range found {
				if e.Class != "" {
					s.ReadClass(e.Class, "what "+s.Manifest().Name+" remembers")
				}
			}
			// What an agent remembers about somebody is theirs: the run now
			// holds it, and the exfiltration breaker knows. Which memory it
			// used goes on the receipt, by id. A run's memory is always of
			// the person it acts for, whom the receipt names as a person;
			// naming them here too put them in clear in the audit log.
			s.HoldsPrivate("what " + s.Manifest().Name + " remembers about the person it acts for")
			for _, e := range found {
				s.UsedMemory(true, e.ID)
				// A procedure is recalled into everybody's runs, so one
				// that somebody else's run kept is their words in this
				// one. It was recalled as the person's own, untainted, so
				// anybody who may run the agent could plant one that
				// drove everybody else's runs past the breaker.
				if othersWords(e, m.About) {
					s.ReadMemory(e.ID)
				}
			}
			out := Recalled(found, m.About)
			if withheld > 0 {
				out += fmt.Sprintf("(%d more matching were learnt from data above %s, which no model this run "+
					"may use accepts, and are not recalled)\n", withheld, top)
			}
			return out, nil
		}
		kind, _ := a.Input["kind"].(string)
		if kind == "" {
			kind = memory.Semantic
		}
		if !kinds[kind] {
			return "", fmt.Errorf("%s does not keep %s memory", s.Manifest().Name, kind)
		}
		text, _ := a.Input["text"].(string)
		key, _ := a.Input["key"].(string)
		held := s.Tainted()
		sources := ""
		if held {
			sources = agent.Provenance(s.Sources(), s.Omitted())
		}
		e, err := m.Remember(kind, text, held, sources, tierOf(s), key, s.Class())
		if err != nil {
			return "", err
		}
		s.UsedMemory(false, e.ID)
		if e.Replaces != "" {
			return fmt.Sprintf("remembered as %s, replacing %s, which is no longer true", e.ID, e.Replaces), nil
		}
		if e.Held {
			return fmt.Sprintf("remembered as %s, and held: it was learnt after reading content somebody "+
				"else may have written, so it is not recalled until a person confirms it", e.ID), nil
		}
		return "remembered as " + e.ID, nil
	}
}

// Recallable is what of found a model the run may use may be sent: the
// entries learnt from data above what Accepts says are left out, and
// counted, with that class.
func (m Memory) Recallable(found []memory.Entry) (kept []memory.Entry, withheld int, top dataclass.Class) {
	top = dataclass.Default
	if m.Accepts != nil {
		top = m.Accepts()
	}
	for _, e := range found {
		if e.Class.Above(top) {
			withheld++
			continue
		}
		kept = append(kept, e)
	}
	return kept, withheld, top
}

// ClassOf is the highest class of data the entries were learnt from.
func ClassOf(found []memory.Entry) dataclass.Class {
	var c dataclass.Class
	for _, e := range found {
		c = dataclass.Max(c, e.Class)
	}
	return c
}

// ownWords reports whether a recalled entry is the words of who, the
// person the run is for: kept by one of their runs, or about them.
func ownWords(e memory.Entry, who string) bool {
	return who != "" && (e.By == who || e.About == who)
}

// othersWords reports whether a recalled entry is somebody else's words
// that no person here has looked at since: neither confirmed nor
// rewritten, the two ways a person vouches for what is remembered.
func othersWords(e memory.Entry, who string) bool {
	return !ownWords(e, who) && e.Confirmed.IsZero() && e.Edited.IsZero()
}

// Recalled is what was recalled as a model reads it: each entry with its
// kind, since when it is true, and how far it can be trusted. who is the
// person the run is for: an entry somebody else's run kept is labelled as
// theirs, where it used to read "from what the person said".
func Recalled(found []memory.Entry, who string) string {
	var b strings.Builder
	for _, e := range found {
		if e.Key != "" {
			fmt.Fprintf(&b, "- (%s %s, true since %s", e.Kind, e.Key, e.Created.Format("2 Jan 2006"))
		} else {
			fmt.Fprintf(&b, "- (%s, %s", e.Kind, e.Created.Format("2 Jan 2006"))
		}
		w := memory.TierWords[e.Tier]
		if !ownWords(e, who) {
			if e.Tier == memory.TierPerson || w == "" {
				w = "from what somebody else said"
			} else {
				w = "from somebody else's run, " + w
			}
		}
		if w != "" {
			b.WriteString(", " + w)
		}
		fmt.Fprintf(&b, ") %s\n", e.Text)
	}
	return b.String()
}

// tierOf is how far what a run learns now can be trusted, from what it has
// read: nothing, only what is published, or something nobody here
// reviewed.
func tierOf(s *agent.Session) string {
	switch {
	case !s.Tainted():
		return memory.TierPerson
	case s.OnlyPublished():
		return memory.TierPublished
	}
	return memory.TierUnreviewed
}
