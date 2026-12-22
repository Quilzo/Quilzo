// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package translate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/i18n"
)

// The translation memory: sentences a person approved, in each language.
//
// # What is kept, and when
//
// A pair is kept when a person reviews a translation and approves it as it
// is: each sentence of the source, beside the sentence at the same place in
// the translation. Never from a draft alone. A model's sentence nobody has
// read is not a translation anybody stands behind, and a memory of those
// would reuse a mistake on every page it appears in.
//
// # How it is used
//
// Before a model is asked for anything, every sentence of the page is
// looked up, and one somebody approved is used as they approved it and is
// not sent at all. Only the rest go to a model. So a page edited after it
// was translated costs a model call for the sentences that changed, and a
// page whose every sentence is known costs nothing and is not a model's
// work.
//
// # How a sentence is matched
//
// Exactly, with its runs of whitespace made one space and its ends
// trimmed. No fuzzy matching: a sentence one word away from an approved
// one can mean the opposite ("is" and "is not"), and a near match used as
// it is would publish an approved sentence that says something else.

// MaxMemory bounds how many pairs the memory holds. A large site in a
// dozen languages is a few hundred thousand sentences; past this a person
// forgets some before more are kept.
const MaxMemory = 500000

// Entry is one approved pair.
type Entry struct {
	// ID names the pair: its language and its source sentence, hashed.
	ID     string      `json:"id"`
	Locale i18n.Locale `json:"locale"`
	Source string      `json:"source"`
	Target string      `json:"target"`
	// ApprovedBy is the person who reviewed the page it came from, and
	// ApprovedAt when.
	ApprovedBy string `json:"approved_by"`
	ApprovedAt int64  `json:"approved_at"`
	// Page is the translated page it was approved in.
	Page string `json:"page,omitempty"`
	// DraftedBy is the model a draft of that page named, if a model drafted
	// any of it: a person approved the sentence, and this says where its
	// first version came from.
	DraftedBy string `json:"drafted_by,omitempty"`
}

// Memory is every approved pair, in every language.
type Memory struct {
	Entries []Entry `json:"entries"`

	index map[string]int
}

// Normal is a sentence as the memory matches it: whitespace made single
// spaces, and trimmed.
func Normal(s string) string { return strings.Join(strings.Fields(s), " ") }

// EntryID is the name of the pair for a sentence in a language.
func EntryID(l i18n.Locale, source string) string {
	sum := sha256.Sum256([]byte(string(l) + "\x00" + Normal(source)))
	return hex.EncodeToString(sum[:8])
}

func (m *Memory) reindex() {
	m.index = make(map[string]int, len(m.Entries))
	for i, e := range m.Entries {
		m.index[e.ID] = i
	}
}

// Lookup is the approved translation of a sentence into a language.
func (m *Memory) Lookup(l i18n.Locale, source string) (Entry, bool) {
	if m == nil {
		return Entry{}, false
	}
	if m.index == nil || len(m.index) != len(m.Entries) {
		m.reindex()
	}
	i, ok := m.index[EntryID(l, source)]
	if !ok || m.Entries[i].Locale != l || Normal(m.Entries[i].Source) != Normal(source) {
		return Entry{}, false
	}
	return m.Entries[i], true
}

// Keep records an approved pair, replacing the one there was for the same
// sentence in the same language: the latest person to approve one is the
// one who answers for it. It says whether the memory changed.
func (m *Memory) Keep(e Entry) (bool, error) {
	e.Source, e.Target = Normal(e.Source), strings.TrimSpace(e.Target)
	if e.Source == "" || e.Target == "" || strings.TrimSpace(e.ApprovedBy) == "" {
		return false, fmt.Errorf("an approved pair has a sentence, its translation and who approved it")
	}
	e.ID = EntryID(e.Locale, e.Source)
	if m.index == nil || len(m.index) != len(m.Entries) {
		m.reindex()
	}
	if i, ok := m.index[e.ID]; ok {
		same := m.Entries[i].Target == e.Target && m.Entries[i].ApprovedBy == e.ApprovedBy
		m.Entries[i] = e
		return !same, nil
	}
	if len(m.Entries) >= MaxMemory {
		return false, fmt.Errorf("the translation memory holds %d sentences, its most; "+
			"forget some first (quilzo lang memory forget)", MaxMemory)
	}
	m.index[e.ID] = len(m.Entries)
	m.Entries = append(m.Entries, e)
	return true, nil
}

// Forget takes out every pair match says to, and returns them.
func (m *Memory) Forget(match func(Entry) bool) []Entry {
	var gone []Entry
	kept := m.Entries[:0]
	for _, e := range m.Entries {
		if match(e) {
			gone = append(gone, e)
			continue
		}
		kept = append(kept, e)
	}
	m.Entries = kept
	m.reindex()
	return gone
}

// Sorted is the pairs by language and then source sentence, for a person
// to read.
func (m *Memory) Sorted() []Entry {
	out := append([]Entry(nil), m.Entries...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Locale != out[j].Locale {
			return out[i].Locale < out[j].Locale
		}
		return out[i].Source < out[j].Source
	})
	return out
}

// Pair is a source sentence and its translation.
type Pair struct {
	Source, Target string
}

// Pairs lines a source page up with its translation, sentence by
// sentence, for the memory: each string of the source a reader reads with
// the string at the same place in the translation, a line at a time where
// both have as many lines, and each line where both have as many
// sentences. A sentence the translation leaves as it was is not a pair:
// nothing was translated. unaligned counts the source's sentences that did
// not line up, because a translation that joined two sentences into one,
// or a person who rewrote a paragraph, gives no sentence-for-sentence
// answer there, and a guess at one would be kept as approved. By the line,
// so one paragraph rewritten does not lose the rest of the page's.
func Pairs(source, translation any, typed Typed) (pairs []Pair, unaligned int) {
	for _, leaf := range Leaves(source, typed) {
		from := sentencesByLine(leaf.Text)
		said, ok := At(translation, leaf.Path)
		to := sentencesByLine(said)
		if len(from) != len(to) {
			from, to = [][]string{slices.Concat(from...)}, [][]string{slices.Concat(to...)}
		}
		for i := range from {
			if !ok || len(from[i]) != len(to[i]) {
				unaligned += len(from[i])
				continue
			}
			for j := range from[i] {
				if Normal(from[i][j]) != Normal(to[i][j]) {
					pairs = append(pairs, Pair{Source: from[i][j], Target: to[i][j]})
				}
			}
		}
	}
	return pairs, unaligned
}
