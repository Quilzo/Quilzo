// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// What the conversation can have done beside changing the site: records
// looked up, figures read, the web searched, a connected service asked.
//
// An answer asks for it by name (Use), and it is done by the same runner,
// under the same limits and on the same record, as any job's work is
// (Assist.Work in internal/admin). A turn that asks for nothing costs what
// it did: the model is told what there is, and most answers need none of it.

const (
	// MaxUse is how many things one answer may ask to have done.
	MaxUse = 6
	// MaxUseRounds is how many times a model may ask, look at what came
	// back and ask again before it has to answer.
	MaxUseRounds = 5
	// MaxDid bounds the lines kept of what was done in a turn.
	MaxDid = MaxUse * MaxUseRounds
	// maxSeen bounds what a model is shown of what came back, in bytes, and
	// MaxOneSeen of one thing. The newest is shown first when not all fits.
	maxSeen    = 60 << 10
	MaxOneSeen = 14 << 10
	minOneSeen = 600
)

// Ability is one thing a model may ask to have done.
type Ability struct {
	// Do is what it asks for it by, What a line on it and Takes its input.
	Do, What, Takes string
	// Asks says the person is asked before it is done.
	Asks bool
}

// abilities is what a model is told it may ask for.
func abilities(list []Ability) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Abilities you may ask for with use:\n")
	for _, a := range list {
		b.WriteString("- " + a.Do + ": " + strings.TrimSuffix(a.What, "."))
		if a.Takes != "" {
			b.WriteString(". Takes " + strings.TrimSuffix(a.Takes, "."))
		}
		if a.Asks {
			b.WriteString(". The person is shown it and asked first")
		}
		b.WriteString(".\n")
	}
	b.WriteString("\n")
	return b.String()
}

// SeenShare is how much of each of n things that came back is shown,
// oldest first: whole while there is room, the newest first.
func SeenShare(sizes []int) []int {
	out := make([]int, len(sizes))
	room := maxSeen
	for i := len(sizes) - 1; i >= 0; i-- {
		out[i] = max(min(sizes[i], MaxOneSeen, room), minOneSeen)
		room = max(room-out[i], 0)
	}
	return out
}

// Did is one thing done for a turn, for the person: what it was, and what
// stopped it, when something did.
type Did struct {
	What string `json:"what"`
	Not  string `json:"not,omitempty"`
}

// NewDid is a line on something done, within what a line may hold.
func NewDid(what, not string) Did {
	one := func(s string, n int) string {
		return plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(s)), " "), n, "…")
	}
	return Did{What: one(what, 200), Not: one(not, 400)}
}

// Waits is something the person is asked before it is done. The answer is
// taken for exactly this and nothing else: Shows is the hash of it, as the
// one who does it holds it.
type Waits struct {
	Run  string `json:"run"`
	Step int    `json:"step"`
	// What is what would be done, Why what the person should know first,
	// Fields what would be written or sent, name by name, and Exact the same
	// as it is held, for what is too large to lay out.
	What   string    `json:"what"`
	Why    string    `json:"why,omitempty"`
	Fields []Field   `json:"fields,omitempty"`
	Exact  string    `json:"exact,omitempty"`
	Shows  string    `json:"shows"`
	Since  time.Time `json:"since"`
	// Press says pressing a button is enough, as it is on the screen where
	// the person would do the same by hand. What leaves this site takes
	// their passkey, as it does for any job.
	Press bool `json:"press,omitempty"`
	// Other says who has to let it go ahead when the person may not, being
	// the one who asked for it.
	Other string `json:"other,omitempty"`
}

// Field is one name and value of what would be written or sent.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// did is what a turn had done, in a line, for the turns after it.
func (t Turn) did() string {
	if len(t.Did) == 0 {
		return ""
	}
	var parts []string
	for _, d := range t.Did {
		s := d.What
		if d.Not != "" {
			s += " (not done)"
		}
		parts = append(parts, s)
	}
	return plaintext.Clip(strings.Join(parts, "; "), 400, "…")
}

// useRules is what a model is told about asking for things to be done.
var useRules = fmt.Sprintf(`- use: things to look up or do before you can answer: [{"do": NAME, "input": {...}}], from the abilities listed in the request, at most %d at a time. Send it with a say of a few words on what you are doing, and nothing else: you are shown what came back and asked again. Use it when the answer is in the site's records, figures, messages or connected services, or on the web. You have the site's pages already.
`, MaxUse)
