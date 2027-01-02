// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/render"
)

// A Markdown copy of every published page, at /NAME.md: what a language
// model or a reader's agent wants from a page, its words in order, without
// the markup around them. llms.txt links these.
//
// Made from the content, not from the rendered HTML: titles become
// headings, a section's items become a list, links keep their address. It
// is never indexed, and names the page it copies as canonical, so it does
// not compete with the page in search results.
//
// The content as the page is drawn with it (Sources.For), not as it is
// stored. A listing's rows, a blog's posts and the events still to come are
// not in the page's own fields: they are read when the page is asked for.
// Made from the stored page, /shop.md was the shop's heading and intro and
// not one product, /blog.md not one post and /events.md not one event, and
// an agent that llms.txt sent there was told the shop sold nothing. A record
// that has a page of its own has a copy too (recordMarkdown).

// mdKeys are the fields read as a section's words, in order.
var mdKeys = []string{"eyebrow", "lead", "subtitle", "intro", "summary", "description", "text", "body", "quote", "caption"}

// mdSkip are fields that are never words. Not "listing": drawn, a listing
// section carries its rows. columns are how many stand side by side, or the
// heads of a table, which each of its rows says (mdCells).
var mdSkip = map[string]bool{"id": true, "icon": true, "image": true, "images": true, "video": true, "layout": true, "columns": true,
	"form": true, "style": true, "variant": true, "slug": true, "block": true,
	"noindex": true, "canonical": true, "members_only": true, "expires": true, "starts": true}

var reMediaID = lazyre.New(`^[0-9a-f]{64}$`)

const mdMaxDepth = 6

// markdownOf is a page's content as Markdown: the page as it is drawn, and
// the listings it names by its page field, which a layout draws after it.
func markdownOf(body any, feeds []any) string {
	m, ok := body.(map[string]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	if t, _ := m["title"].(string); strings.TrimSpace(t) != "" {
		fmt.Fprintf(&b, "# %s\n\n", oneLine(t))
	}
	// What the page opens with. Its own title is most often the page's.
	if hero, ok := m["hero"].(map[string]any); ok {
		if hero["title"] == m["title"] {
			hero = maps.Clone(hero)
			delete(hero, "title")
		}
		mdSection(&b, hero, 0)
	}
	mdWords(&b, m, 0)
	mdParagraphs(&b, m["body_paragraphs"])
	if sections, ok := m["sections"].([]any); ok {
		for _, s := range sections {
			sec, ok := s.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(sec)) {
				inner, ok := sec[k].(map[string]any)
				if !ok || mdSkip[k] && k != "video" {
					continue
				}
				if plain, _ := inner["plain"].(string); k == "business" || k == "reviews" {
					// Its lines as they are said, each day with its hours.
					mdSection(&b, map[string]any{"title": inner["title"], "intro": inner["intro"]}, 0)
					for _, line := range strings.Split(strings.TrimSpace(plain), "\n") {
						if line != "" {
							b.WriteString("- " + line + "\n")
						}
					}
					b.WriteString("\n")
					continue
				}
				mdSection(&b, inner, 0)
			}
		}
	}
	for _, f := range feeds {
		if feed, ok := f.(map[string]any); ok {
			mdSection(&b, feed, 0)
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// mdSection writes one section: its heading, its words, its items.
func mdSection(b *strings.Builder, m map[string]any, depth int) {
	if depth > mdMaxDepth {
		return
	}
	if t, _ := m["title"].(string); strings.TrimSpace(t) != "" {
		fmt.Fprintf(b, "%s %s\n\n", strings.Repeat("#", min(2+depth, 6)), oneLine(t))
	}
	mdWords(b, m, depth)
	if by := mdBy(m); by != "" {
		b.WriteString("— " + by + "\n\n")
	}
	mdParagraphs(b, m["paragraphs"])
	for _, k := range slices.Sorted(maps.Keys(m)) {
		// A video's caption tracks are a list the drawing adds, and are
		// files, not words.
		items, ok := m[k].([]any)
		if !ok || mdSkip[k] || k == "body_paragraphs" || k == "paragraphs" || strings.HasSuffix(k, "_tracks") {
			continue
		}
		wrote := false
		for _, it := range items {
			switch v := it.(type) {
			case string:
				if s := oneLine(v); s != "" && !reMediaID.MatchString(s) {
					fmt.Fprintf(b, "- %s\n", s)
					wrote = true
				}
			case map[string]any:
				line := mdCells(m["columns"], v["cells"])
				if line == "" {
					line = mdItem(v)
				}
				if line != "" {
					fmt.Fprintf(b, "- %s\n", line)
					wrote = true
				}
			}
		}
		if wrote {
			b.WriteString("\n")
		}
	}
	if to := mdButtons(m); to != "" {
		b.WriteString(to + "\n\n")
	}
	// The way to the rows this page of them leaves out, as the page offers
	// it (postsData). A blog's page shows ten posts and a link to the older
	// ones; the copy had the ten and no word of the rest, so an agent took
	// the newest ten for the whole blog. Only where the drawing says there
	// is a pager: a section's own field called older is not one.
	if pager, _ := m["pager"].(bool); pager {
		for _, way := range [][2]string{{"newer", "Newer posts"}, {"older", "Older posts"}} {
			if href, _ := m[way[0]].(string); safeHref(strings.TrimSpace(href)) {
				fmt.Fprintf(b, "[%s](%s)\n\n", way[1], strings.TrimSpace(href))
			}
		}
	}
}

// mdWords writes the prose fields of a map, in a fixed order.
func mdWords(b *strings.Builder, m map[string]any, depth int) {
	for _, k := range mdKeys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" && !reMediaID.MatchString(strings.TrimSpace(s)) {
			b.WriteString(strings.TrimSpace(s) + "\n\n")
		}
	}
	if cta, ok := m["cta"].(map[string]any); ok && depth < mdMaxDepth {
		if line := mdItem(cta); line != "" {
			b.WriteString(line + "\n\n")
		}
	}
}

// mdParagraphs writes a part's paragraphs, each on its own.
func mdParagraphs(b *strings.Builder, v any) {
	paras, _ := v.([]any)
	for _, p := range paras {
		if s, ok := p.(string); ok && strings.TrimSpace(s) != "" {
			b.WriteString(strings.TrimSpace(s) + "\n\n")
		}
	}
}

// mdFirst is the first of these fields that says something.
func mdFirst(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" && !reMediaID.MatchString(strings.TrimSpace(s)) {
			return oneLine(s)
		}
	}
	return ""
}

// mdBy is who said something, and what they do.
func mdBy(m map[string]any) string {
	by, role := mdFirst(m, "by"), mdFirst(m, "role")
	if by == "" || role == "" {
		return by
	}
	return by + ", " + role
}

// mdButtons are the one or two buttons under something, as links.
func mdButtons(m map[string]any) string {
	var out []string
	for _, k := range []string{"cta", "secondary"} {
		href, _ := m[k+"_href"].(string)
		if words := mdFirst(m, k+"_label"); words != "" && safeHref(strings.TrimSpace(href)) {
			out = append(out, "["+words+"]("+strings.TrimSpace(href)+")")
		}
	}
	return strings.Join(out, " ")
}

// mdCells is one row of a table, each cell with the head of its column. A
// table drawn in lines is one that only a program can read.
func mdCells(heads, cells any) string {
	row, _ := cells.([]any)
	top, _ := heads.([]any)
	var out []string
	for i, c := range row {
		said, _ := c.(string)
		if said = oneLine(said); said == "" {
			continue
		}
		if i < len(top) {
			if head, _ := top[i].(string); oneLine(head) != "" {
				said = oneLine(head) + ": " + said
			}
		}
		out = append(out, said)
	}
	return strings.Join(out, " · ")
}

// mdItem is one list item: its title or label, a link when it has one, when
// and where it is and what it costs, and its text, with who said it, what it
// holds and where its button leads.
func mdItem(m map[string]any) string {
	label := mdFirst(m, "title", "label", "name", "question", "q", "value", "caption", "alt")
	href, _ := m["href"].(string)
	if href = strings.TrimSpace(href); label != "" && safeHref(href) {
		label = "[" + label + "](" + href + ")"
	}
	// A figure beside what it counts.
	if n := mdFirst(m, "value", "amount"); n != "" && label != "" && n != label {
		label += ": " + n
	}
	if d := mdDetails(m); d != "" && label != "" {
		label += " (" + d + ")"
	}
	text := mdFirst(m, "text", "answer", "a", "summary", "description", "body")
	if by := mdBy(m); by != "" {
		text = strings.TrimSpace(text + " — " + by)
	}
	has, _ := m["features"].([]any)
	var all []string
	for _, f := range has {
		if f, ok := f.(string); ok && oneLine(f) != "" {
			all = append(all, oneLine(f))
		}
	}
	for _, more := range []string{strings.Join(all, ", "), mdButtons(m)} {
		if more != "" {
			text = strings.TrimSpace(text + " " + more)
		}
	}
	switch {
	case label != "" && text != "":
		return label + ": " + text
	case label != "":
		return label
	}
	return text
}

// mdDetails is what a row says beside its name, as the page shows it: an
// event's or a post's date in words, an event's place, what somebody does, by
// how much a figure changed, and a price as written out. A price stored as a
// number (pence) is not one a reader can read, and the page shows the written
// one.
func mdDetails(m map[string]any) string {
	var out []string
	for _, keys := range [][]string{{"when", "date"}, {"place"}, {"delta"}} {
		if s := mdFirst(m, keys...); s != "" {
			out = append(out, s)
		}
	}
	if role := mdFirst(m, "role"); role != "" && mdFirst(m, "by") == "" {
		out = append(out, role)
	}
	if price := mdFirst(m, "price_display", "buy_price", "price"); price != "" {
		// "£24 /month" and "£24 a month" both stand as they were written.
		if per := mdFirst(m, "period"); strings.HasPrefix(per, "/") {
			price += per
		} else if per != "" {
			price += " " + per
		}
		out = append(out, price)
	}
	return strings.Join(out, " · ")
}

// PageWords is a page's words in order as Markdown, without its title: what a
// person takes along who moves to another program.
func PageWords(body any) string {
	md := markdownOf(body, nil)
	if strings.HasPrefix(md, "# ") {
		_, md, _ = strings.Cut(md, "\n")
	}
	return strings.TrimSpace(md)
}

// safeHref is a link worth keeping in Markdown: a path on this site or an
// http(s) address, with nothing that ends the link early.
func safeHref(h string) bool {
	if h == "" || strings.ContainsAny(h, " ()<>\n") {
		return false
	}
	return strings.HasPrefix(h, "/") || strings.HasPrefix(h, "https://") || strings.HasPrefix(h, "http://")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// pageMarkdown serves /NAME.md, when NAME is a published page anybody may
// read and NAME.md is not a page itself. False when it is not one.
func (st *Site) pageMarkdown(w http.ResponseWriter, r *http.Request, pages map[string]any, name string) bool {
	base, ok := strings.CutSuffix(name, ".md")
	if !ok {
		return false
	}
	if base == "index" || base == "" {
		base = st.Index
	}
	body, ok := pages[base]
	if !ok {
		return false
	}
	markdownHeaders(w, st.canonicalIn(base, body, st.variants(pages)))
	// Drawn with no request arguments: the copy is one document for every
	// reader, as its cache header says, and a booking's or a sign-up's
	// arguments are one visitor's. A page that cannot be drawn (a listing
	// that does not resolve) still has its own words.
	page, feeds := body, []any(nil)
	if ctx, err := st.sources().For(base, body, nil); err == nil {
		page = ctx["page"]
		feeds, _ = ctx[render.Feeds].([]any)
	}
	_, _ = w.Write([]byte(markdownOf(page, feeds)))
	return true
}

// markdownHeaders are a copy's headers: never indexed, and naming the
// address it copies.
func markdownHeaders(w http.ResponseWriter, canonical string) {
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	if canonical != "" {
		h.Set("Link", "<"+canonical+`>; rel="canonical"`)
	}
}

// recordMarkdown serves the copy of one record's page, at /PAGE/KEY.md:
// its name, when and where it is, what it costs and who wrote it, as its
// page says them, then its words. Only the fields the listing exposes,
// because the row is the listing's (findRecord).
func (st *Site) recordMarkdown(w http.ResponseWriter, name, key string, d Detail, row listing.Row) {
	rec := map[string]any(row)
	var view map[string]any
	switch {
	case st.Events != "" && d.Listing == st.Events:
		view = st.eventView(row)
	case st.Blog != "" && d.Listing == st.Blog:
		view = postView(row, st.linksFor(st.Blog))
	}
	var b strings.Builder
	for _, k := range []string{"title", "name"} {
		if t, ok := rec[k].(string); ok && oneLine(t) != "" {
			fmt.Fprintf(&b, "# %s\n\n", oneLine(t))
			break
		}
	}
	about := map[string]any{}
	for k, v := range rec {
		about[k] = v
	}
	for k, v := range view {
		about[k] = v
	}
	var said []string
	if d := mdDetails(about); d != "" {
		said = append(said, d)
	}
	for _, k := range []string{"address", "byline"} {
		if s, ok := about[k].(string); ok && oneLine(s) != "" {
			said = append(said, oneLine(s))
		}
	}
	if len(said) > 0 {
		b.WriteString(strings.Join(said, " · ") + "\n\n")
	}
	mdWords(&b, rec, 0)
	markdownHeaders(w, st.recordURL(name, key))
	_, _ = w.Write([]byte(strings.TrimSpace(b.String()) + "\n"))
}
