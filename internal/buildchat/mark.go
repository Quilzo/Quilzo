// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/store"
)

// Pointing at a place.
//
// "Make that bigger" needs a that. A person points at the page beside the
// conversation, and what they pointed at goes with their words: which
// section, what sort of thing in it, and the words that were there.
//
// The page in the browser says where the pointer was. It does not get to
// say what is there: the browser sends a position and a few words, and the
// section, its kind and its name are read here from the draft (Place). A
// mark whose section is gone is dropped and said, because a mark left on
// whatever moved into its place is confidently wrong, which is the failure
// internal/annotate is built around.

// Mark is one place pointed at.
type Mark struct {
	N    int    `json:"n"`
	Page string `json:"page"`
	// At is the section's place on the page counting from one, 0 for the
	// parts of a page that are not sections: its header, its opening, its
	// footer.
	At int `json:"at"`
	// Section, Kind and Label are the section's id, its kind and a line of
	// it, read from the draft.
	Section string `json:"section,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Label   string `json:"label,omitempty"`
	// What is the sort of thing pointed at (heading, button, picture), and
	// Quote the words in it.
	What  string `json:"what,omitempty"`
	Quote string `json:"quote,omitempty"`
	// Field is where in the page's content those words are, when they are
	// found there: hero.lead, items.2.title.
	Field string `json:"field,omitempty"`
	// Shape is how it was marked, and Line the line drawn, each point in
	// thousandths of the width and height of what it was drawn on. So it is
	// still around the same thing on a phone.
	Shape string  `json:"shape,omitempty"`
	Line  []Point `json:"line,omitempty"`
}

// Point is a place in thousandths of the marked thing's width and height.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

const (
	// MaxQuote bounds the words kept of what was pointed at.
	MaxQuote = 240
	// maxMarksJSON bounds what a browser may send for all of a turn's marks.
	maxMarksJSON = 64 << 10
)

var shapes = map[string]bool{"point": true, "box": true, "pen": true, "arrow": true}

var whats = map[string]bool{"heading": true, "text": true, "button": true, "link": true, "picture": true,
	"video": true, "list": true, "form": true, "field": true, "table": true, "menu": true, "section": true}

// ReadMarks reads the marks a browser sent, holding each to its bounds.
func ReadMarks(raw string) ([]Mark, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if len(raw) > maxMarksJSON {
		return nil, errors.New("there is more marked than one message can carry")
	}
	var in []Mark
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, errors.New("what was pointed at could not be read; point at it again")
	}
	if len(in) > MaxMarks {
		return nil, fmt.Errorf("point at up to %d places in one message", MaxMarks)
	}
	out := make([]Mark, 0, len(in))
	for _, m := range in {
		if !store.ValidPageName(m.Page) || m.At < 0 || m.At > section.MaxSections {
			return nil, errors.New("what was pointed at is not on a page of this site; point at it again")
		}
		// Only what a browser may say. The rest is read from the draft.
		k := Mark{Page: m.Page, At: m.At, Quote: quote(m.Quote), Shape: "point"}
		if whats[m.What] {
			k.What = m.What
		}
		if shapes[m.Shape] {
			k.Shape = m.Shape
		}
		for _, p := range m.Line {
			if len(k.Line) == MaxStroke {
				break
			}
			// A line may run a little outside what it is around.
			k.Line = append(k.Line, Point{X: clamp(p.X), Y: clamp(p.Y)})
		}
		out = append(out, k)
	}
	return out, nil
}

func clamp(n int) int { return min(max(n, -500), 1500) }

// quote is words from a page as one line, without what a reader cannot see.
func quote(s string) string {
	return plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(s)), " "), MaxQuote, "…")
}

// Place reads what each mark is on from the draft, and says which are no
// longer on anything.
func Place(marks []Mark, pages map[string]any) (placed []Mark, gone []string) {
	for _, m := range marks {
		body, ok := pages[m.Page]
		if !ok {
			gone = append(gone, fmt.Sprintf("the page %s is not in the draft any more", m.Page))
			continue
		}
		m.Section, m.Kind, m.Label, m.Field = "", "", "", ""
		if m.At > 0 {
			on := section.On(body)
			if m.At > len(on) {
				gone = append(gone, fmt.Sprintf("section %d of %s is not there any more", m.At, m.Page))
				continue
			}
			sec := on[m.At-1]
			m.Section, m.Kind, m.Label = sec.ID, sec.Kind, quote(sec.Label)
			m.Field = findWords(innerOf(body, m.At-1), m.Quote)
		} else {
			page, _ := body.(map[string]any)
			top := map[string]any{}
			for k, v := range page {
				if k != section.Field {
					top[k] = v
				}
			}
			m.Field = findWords(top, m.Quote)
		}
		placed = append(placed, m)
	}
	return placed, gone
}

// Words is a mark as a person reads it.
func (m Mark) Words() string {
	var b strings.Builder
	switch {
	case m.At > 0 && m.Kind != "":
		fmt.Fprintf(&b, "%s, section %d (%s)", m.Page, m.At, m.Kind)
	case m.At > 0:
		fmt.Fprintf(&b, "%s, section %d", m.Page, m.At)
	default:
		b.WriteString(m.Page + ", outside its sections")
	}
	if m.What != "" && m.What != "section" {
		b.WriteString(", the " + m.What)
	}
	if m.Quote != "" {
		b.WriteString(" “" + plaintext.Clip(m.Quote, 80, "…") + "”")
	}
	return b.String()
}

// innerOf is the fields of the section at a position.
func innerOf(body any, at int) map[string]any {
	list := sectionsOf(body)
	if at < 0 || at >= len(list) {
		return nil
	}
	_, inner := kindOf(list[at])
	return inner
}

// findWords is the path of the text field holding the words, the closest
// fit first: the field that is those words, then the shortest one that
// contains them. Empty when none does.
func findWords(v any, words string) string {
	words = strings.TrimSuffix(words, "…")
	if len(words) < 2 {
		return ""
	}
	best, size := "", 0
	eachText(v, "", 0, func(path, text string) {
		t := strings.Join(strings.Fields(text), " ")
		if !strings.Contains(strings.ToLower(t), strings.ToLower(words)) {
			return
		}
		if best == "" || len(t) < size {
			best, size = path, len(t)
		}
	})
	return best
}
