// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"maps"
	"slices"
	"strconv"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// What people will see differently, in a line for each thing that changed.
//
// "Menu: changed" asks somebody to remember what they did yesterday. Here it
// says "On “Menu”, “4.50” is now “5.00”", so that one look is enough to press.

// said is one text of a page that a reader reads, or a picture on it.
type saidOnce struct {
	words   string
	picture bool
}

// readOn is what a reader reads on a page, in order.
func readOn(body any) []saidOnce {
	var out []saidOnce
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch t := v.(type) {
		case string:
			switch {
			case t == "" || section.IsLook(path):
			case kindOf(section.Editable{Path: path, Value: t}) == "picture":
				out = append(out, saidOnce{t, true})
			case isSaid(path):
				out = append(out, saidOnce{t, false})
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(t)) {
				walk(joined(path, k), t[k])
			}
		case []any:
			for i, e := range t {
				walk(joined(path, strconv.Itoa(i)), e)
			}
		}
	}
	page, _ := body.(map[string]any)
	for _, k := range []string{"title", "hero", "lead", "body", section.Field} {
		walk(k, page[k])
	}
	return out
}

func joined(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

// textsNotIn are the texts of a that b has not, each counted as often as it stands.
func textsNotIn(a, b []saidOnce) []saidOnce {
	has := map[saidOnce]int{}
	for _, s := range b {
		has[s]++
	}
	var out []saidOnce
	for _, s := range a {
		if has[s]--; has[s] < 0 {
			out = append(out, s)
		}
	}
	return out
}

// pageDiffers says of one page what is different on it.
func pageDiffers(called string, was, now any) []string {
	gone, came := readOn(was), readOn(now)
	gone, came = textsNotIn(gone, came), textsNotIn(came, gone)
	on := "On " + called + ", "
	quote := func(s saidOnce) string { return "“" + plaintext.Clip(oneLine(s.words), 60, "…") + "”" }
	var out []string
	if len(gone) == len(came) {
		for i := range gone {
			switch {
			case came[i].picture:
				out = append(out, on+"another picture")
			default:
				out = append(out, on+quote(gone[i])+" is now "+quote(came[i]))
			}
		}
		if len(out) == 0 {
			out = append(out, on+"how it is put together")
		}
		return out
	}
	for _, s := range came {
		if s.picture {
			out = append(out, on+"a new picture")
			continue
		}
		out = append(out, on+"new: "+quote(s))
	}
	for _, s := range gone {
		if s.picture {
			out = append(out, on+"a picture is gone")
			continue
		}
		out = append(out, on+"gone: "+quote(s))
	}
	return out
}

// differs is that for everything between what people see and what they will,
// at most a few lines, and how many more there are.
func (s *Server) differs(theirs string) (lines []string, more int) {
	live := s.Store.GetRef(site.RefLive)
	if live == "" || theirs == "" || theirs == live {
		return nil, 0
	}
	lines = cardDiffers(s.cardWith(live), s.cardWith(theirs))
	changes, err := site.Diff(s.Store, live, theirs)
	if err != nil {
		return lines, 0
	}
	was, now := site.PagesOf(s.Store, live), site.PagesOf(s.Store, theirs)
	sold, listed := "", false
	if s.Shop != nil && s.Shop.Look != nil {
		if kept, err := s.Shop.Look(); err == nil && kept.Collection != "" {
			sold = kept.Collection
			before, err := s.goodsAt(live, sold)
			after, err2 := s.goodsAt(theirs, sold)
			if err == nil && err2 == nil {
				lines = append(lines, goods.Differs(before, after)...)
			}
		}
	}
	for _, c := range changes {
		switch {
		case was[c.Path] == nil && now[c.Path] == nil: // a list, and not a page
			if coll, _, ok := collection.IsCollectionPath(c.Path); ok && coll == sold || listed {
				continue
			}
			lines, listed = append(lines, "What is in your lists"), true
		case now[c.Path] == nil:
			lines = append(lines, "The page "+pageInWords(s, c.Path)+" is taken away")
		case was[c.Path] == nil:
			lines = append(lines, "A new page: "+pageInWords(s, c.Path))
		default:
			lines = append(lines, pageDiffers(pageInWords(s, c.Path), was[c.Path], now[c.Path])...)
		}
	}
	if len(lines) > mostDiffers {
		return lines[:mostDiffers], len(lines) - mostDiffers
	}
	return lines, 0
}

// mostDiffers is how many lines somebody reads before they press.
const mostDiffers = 8

// cardWith is the card as visitors get it with a version.
func (s *Server) cardWith(commit string) business.Details {
	said, err := site.Note(s.Store, commit, "business")
	if err != nil || said == "" {
		return business.Details{}
	}
	d, err := business.Parse([]byte(said))
	if err != nil {
		return business.Details{}
	}
	return d
}

// cardDiffers says what is different on the card.
func cardDiffers(was, now business.Details) []string {
	before, after := was.Texts(), now.Texts()
	var out []string
	for _, f := range business.Fields {
		switch a, b := before[f.Key], after[f.Key]; {
		case a == b || f.Key == "kind" || f.Key == "reach":
		case b == "":
			out = append(out, cardCalled(f.Key)+": gone")
		default:
			out = append(out, cardCalled(f.Key)+": “"+plaintext.Clip(oneLine(b), 80, "…")+"”")
		}
	}
	return out
}
