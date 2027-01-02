// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package markup

import (
	"html"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

var (
	anID = lazyre.New(`(?i)\sid\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// points are the attributes that name another part of the page by its id,
	// or by several.
	points = lazyre.New(`(?i)(\s(?:for|list|headers|form|popovertarget|commandfor|aria-(?:labelledby|describedby|controls|owns|details|errormessage|activedescendant)|href)\s*=\s*)(?:"([^"]*)"|'([^']*)')`)
)

// place is a form, or a section outside the others: what has its own names.
type place struct {
	parent *place
	name   string // of its element
	depth  int
	ids    map[string]string // what each id in it becomes
}

// Distinct is a page on which the same form, or the same section, stands more
// than once, with each one's names its own: the second's are numbered, and
// what in it points at them follows. A page with nothing twice is as it was.
//
// Two on a page is an ordinary thing to want, an order form at the top and
// again at the foot. An id that repeats inside one form is left for the
// accessibility check to report: which of the two a label is for is not
// known here.
func Distinct(page string) string {
	first := map[string]*place{}
	type at struct {
		Piece
		in *place
	}
	var tags []at
	var in *place
	again := false
	for p := range Pieces(page) {
		if p.Kind != Open && p.Kind != Close {
			continue
		}
		if p.Kind == Close {
			if in != nil && p.Name == in.name {
				if in.depth--; in.depth == 0 {
					in = in.parent
				}
			}
			continue
		}
		switch {
		case in != nil && p.Name == in.name:
			in.depth++
		case p.Name == "form" || p.Name == "section" && in == nil:
			in = &place{parent: in, name: p.Name, depth: 1, ids: map[string]string{}}
		}
		raw := page[p.From:p.To]
		if !strings.ContainsRune(raw, '=') {
			continue
		}
		tags = append(tags, at{p, in})
		id := valueOf(anID.FindStringSubmatch(raw))
		if id == "" {
			continue
		}
		was, seen := first[id]
		switch {
		case !seen:
			first[id] = in
		case was != in && in != nil:
			in.ids[id] = ""
			again = true
		}
	}
	if !again {
		return page
	}
	taken := map[string]bool{}
	for id := range first {
		taken[id] = true
	}
	var b strings.Builder
	done := 0
	for _, t := range tags {
		if t.in == nil || len(t.in.ids) == 0 {
			continue
		}
		raw := page[t.From:t.To]
		own := func(id string) string {
			is, twice := t.in.ids[id]
			if !twice {
				return id
			}
			if is == "" {
				for n := 2; ; n++ {
					if is = id + "-" + strconv.Itoa(n); !taken[is] {
						break
					}
				}
				taken[is], t.in.ids[id] = true, is
			}
			return is
		}
		is := anID.ReplaceAllStringFunc(raw, func(m string) string {
			id := valueOf(anID.FindStringSubmatch(m))
			if to := own(id); to != id {
				return ` id="` + html.EscapeString(to) + `"`
			}
			return m
		})
		is = points.ReplaceAllStringFunc(is, func(m string) string {
			sub := points.FindStringSubmatch(m)
			v := valueOf(sub[1:])
			if strings.HasSuffix(strings.ToLower(strings.TrimRight(sub[1], "= \t\r\n")), "href") {
				if to, ok := strings.CutPrefix(v, "#"); ok && own(to) != to {
					return sub[1] + `"#` + html.EscapeString(own(to)) + `"`
				}
				return m
			}
			ids, changed := strings.Fields(v), false
			for i, id := range ids {
				if to := own(id); to != id {
					ids[i], changed = to, true
				}
			}
			if !changed {
				return m
			}
			return sub[1] + `"` + html.EscapeString(strings.Join(ids, " ")) + `"`
		})
		if is != raw {
			b.WriteString(page[done:t.From] + is)
			done = t.To
		}
	}
	return b.String() + page[done:]
}

// valueOf is the value an attribute's pattern found, in either quotes.
func valueOf(m []string) string {
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1] + m[2])
}
