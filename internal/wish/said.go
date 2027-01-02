// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// What a sentence comes to, as it goes from the program that has the web app
// to whoever shows it: the box on its own screens, and Quilzo's first window,
// which is another program.

// Done is the answer after a yes, and Again the one where the web app is not as
// it was when the person was asked: it is read once more, and they are asked
// once more.
const (
	Done  Kind = "done"
	Again Kind = "again"
)

// Said is that answer.
type Said struct {
	Kind Kind `json:"kind"`
	// You is the sentence, and Say the answer.
	You     string       `json:"you,omitempty"`
	Say     string       `json:"say"`
	Changes []Difference `json:"changes,omitempty"`
	Or      []Choice     `json:"or,omitempty"`
	// Places are where to press, each with its address on the person's screens.
	Places []Door `json:"places,omitempty"`
	Missed bool   `json:"missed,omitempty"`
	// Mark is of what the person was shown. A yes says it back.
	Mark string `json:"mark,omitempty"`
	// See is where what was done can be seen.
	See string `json:"see,omitempty"`
}

// Door is a place to press, and its address.
type Door struct {
	Label string `json:"label"`
	Says  string `json:"says,omitempty"`
	Path  string `json:"path"`
	// Outside is for what opens in the browser.
	Outside bool `json:"outside,omitempty"`
}

// Asks is whether it waits for a yes.
func (s Said) Asks() bool { return s.Mark != "" }

// MarkOf is the mark of what somebody is shown.
func MarkOf(r Reply) string {
	b, err := json.Marshal([]any{r.Kind, r.Say, r.Changes})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:18])
}

// beside1 is how many letters stand before and after what is different.
const beside1 = 48

// Short is a difference with what is the same at both ends of a long text cut
// off: somebody looks for the word that changed, and not for the paragraph.
func (d Difference) Short() Difference {
	a, b := []rune(d.Before), []rune(d.After)
	if len(a) <= 3*beside1 && len(b) <= 3*beside1 || len(a) == 0 || len(b) == 0 {
		return d
	}
	from := 0
	for from < len(a) && from < len(b) && a[from] == b[from] {
		from++
	}
	to := 0
	for to < len(a)-from && to < len(b)-from && a[len(a)-1-to] == b[len(b)-1-to] {
		to++
	}
	cut := func(s []rune) string {
		lo, hi := max(0, from-beside1), min(len(s), len(s)-to+beside1)
		out := string(s[lo:hi])
		if lo > 0 {
			out = "…" + out
		}
		if hi < len(s) {
			out += "…"
		}
		return out
	}
	return Difference{d.What, cut(a), cut(b)}
}

// sounds are the rules that say by themselves what they are about.
var sounds = [][]*lazyre.Regexp{rePrice, reAdds, reDrops, reShutWeek, reShutDates, reOpenWeek, reOpenDates, reEnds, rePhone, reMail, reWhere, reCalled, rePage, reHeadline, reWrites, {reNoReach}}

// Sounds is whether a sentence has the form of a wish, whatever is on the
// pages: for whoever has to tell one from something else they do, before the
// web app is at hand. It says yes too often rather than too rarely.
func Sounds(said string) bool {
	if said == "" || len(said) > mostSaid || !utf8.ValidString(said) {
		return false
	}
	if formed(said) {
		return true
	}
	for _, cut := range cuts {
		if parts := strings.Split(said, cut); len(parts) > 1 && len(parts) <= mostWishes && formed(parts[0]) {
			return true
		}
	}
	return false
}

// formed is that for a sentence that says one thing.
func formed(said string) bool {
	t := Site{}.words(said)
	switch {
	case len(t.toks) == 0:
		return false
	case t.asks:
		_, much := t.first(false, reHowMuch...)
		return much || reHours.MatchString(t.words())
	case reLong.MatchString(t.words()) && len(t.toks) < 4: // "photos 2024" is a file
		return false
	}
	if m, ok := t.first(false, reColour...); ok {
		first, _, _ := strings.Cut(m["colour"].low, " ")
		return shades[m["colour"].low] != "" || shades[first] != ""
	}
	return slices.ContainsFunc(sounds, func(rules []*lazyre.Regexp) bool {
		_, with := t.first(true, rules...)
		_, without := t.first(false, rules...)
		return with || without
	})
}
