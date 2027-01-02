// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/tmpl"
	"maps"
	"slices"
	"sort"
	"strings"
)

// The derived companions a template gets for free, and why they exist.
//
// # The problem
//
// The template language has no else. That is a deliberate property — an if with
// no else has one exit, so a template's structure can be read off its source —
// and it collides with the single most common shape in any real template:
//
//	a heading that is a link when there is somewhere to go, and text when there
//	is not.
//
// Written in the language directly, that needs the content to carry the
// negation: an author has to write "plain": true beside every item that has no
// href, and forget it once to get an empty heading. An empty <a> is also a
// blocking accessibility failure, so forgetting it fails the publish — the gate
// works, and the author is being asked to hand-maintain a boolean that is a
// function of the data next to it.
//
// # The answer this project already uses
//
// Compute it in Go. Prices are done this way: the language has no arithmetic,
// so a row's price_display is written from its price and currency where a
// record becomes a row (internal/listing), not kept by hand beside them. The
// same argument applies to negation, and to anything else a layout needs that
// is a pure function of the content.
//
// So a page body is decorated on its way into the render context, in one place,
// and every derived name is documented below. Because it happens inside
// Sources.For, the public server, the detail route, the accessibility gate, the
// preview and the static export all see identical data — which is the property
// this package exists to hold.
//
// # The names
//
// For every object anywhere in a page body:
//
//	unlinked   true when the object has no usable href
//	no_image   true when it has no image
//	no_slug    true when it has no slug
//	no_src     true when it has no media source
//	date_on    its date, when that is one; date_words, when it is words
//
// And for the page itself:
//
//	title_before_name   true when it has a title that is not the site's
//	                    name, for a <title> that would otherwise say the
//	                    name twice (see Sources.titled)
//
// And for every field naming an asset in this library — image, src, poster,
// share_image, or any other value that is a /media/ path:
//
//	<field>_srcset   the narrower copies of that picture, as a srcset value
//	<field>_tracks   the caption files of that video, for <track> elements
//
// And for an object holding a video under "src", additionally:
//
//	poster     a still taken from the recording, when it has one and the
//	           object does not already name a picture of its own
//
// That one is not a pure function of the content: it asks the library which
// renditions exist. It is here anyway, for the same reason as the rest — a
// template cannot call a function, and the alternative is every layout guessing
// at "this id, 480 wide" and emitting a candidate the browser may choose and
// then fail to fetch.
//
// For an object naming a backdrop — a picture or a recording from this
// library under "backdrop_url" — additionally (backdrop.go):
//
//	backdrop_image   true when it is a picture
//	backdrop_video   true when it is a recording
//	backdrop_poster  a still from the recording, when it has one
//	backdrop_on      true when the object is drawn over it: the hero always,
//	                 a section when its surface is "media"
//
// And for an object holding a video under "src" that is known to be silent:
//
//	src_alt    the recording's description, which is its text alternative
//
// For the hero, additionally:
//
//	title      the page's own title, when the hero did not set one
//	backdrop_on, as above
//
// For each item of a list, additionally:
//
//	first, last  position, so a template can treat the ends differently
//	n            one-based position, for "step 3 of 5" without arithmetic
//
// For a listing section, additionally — see place.go, which fills it:
//
//	rows, count, empty        the listing this section names, resolved here
//	view_cards, view_list     the chosen view, as booleans a template can test
//
// Nothing is overwritten. A page that already carries "unlinked" keeps its own
// value, because content an author wrote wins over content this inferred.

// asks are the questions the decorator puts to the asset library.
//
// A struct rather than a parameter each. There were two — a srcset and a
// caption list — and the next one would have been a third argument threaded
// through a recursive walk and every call site, which is how a signature
// becomes a place nobody wants to add anything.
type asks struct {
	srcSet func(string) string
	tracks func(string) []any
	poster func(string) string
	media  func(string) (MediaInfo, bool)
	// iconStyle draws every "icon" a page names; see deriveIcon.
	iconStyle string
}

// maxDeriveDepth bounds the walk. Content is nested by authors and by importers,
// and a decorator that recursed without a limit would be a way to spend the
// server's stack on a page somebody wrote.
const maxDeriveDepth = 10

// decorate returns a copy of a page body carrying its derived companions.
//
// A copy, never a mutation. The body comes out of the decoded content tree,
// which is shared between every request that renders the same page; writing
// into it would leak one page's derived fields into another's and, worse, do it
// only after the first request — the class of bug that cannot be reproduced on
// a fresh process.
func decorate(v any, depth int, ask asks) any {
	if depth > maxDeriveDepth {
		return v
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t)+3)
		for k, vv := range t {
			if lines, ok := vv.([]any); ok {
				vv = withoutEmptyLines(k, lines)
			}
			out[k] = decorate(vv, depth+1, ask)
		}
		// What a part of an app asks for is by the names of its fields, and
		// a companion beside them reads as one more field it asks about.
		if app, ok := t["app_data"].(map[string]any); ok {
			// A copy: past maxDeriveDepth it is the page's own.
			own := maps.Clone(out["app_data"].(map[string]any))
			for _, k := range []string{"where", "figures"} {
				if v, ok := app[k]; ok {
					own[k] = v
				}
			}
			out["app_data"] = own
		}
		derive(out)
		// Before the srcsets, so a backdrop's poster gets its narrower copies
		// like any other picture on the page.
		deriveBackdrop(out, ask)
		deriveSrcSets(out, ask.srcSet)
		deriveTracks(out, ask.tracks)
		derivePoster(out, ask.poster)
		deriveSilentAlt(out, ask.media)
		deriveIcon(out, ask.iconStyle)
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = decorate(item, depth+1, ask)
		}
		// Position is a property of the list, so it is written after the items
		// are copied rather than inside each one's own walk.
		for i, item := range out {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			setIfAbsent(m, "first", i == 0)
			setIfAbsent(m, "last", i == len(out)-1)
			setIfAbsent(m, "n", float64(i+1))
		}
		return out
	default:
		return v
	}
}

// withoutEmptyLines is a list as it is drawn. A line that is there to be
// written on, and was not, was a bullet with nothing beside it. The boxes of a
// table keep their places, and its headings do unless none was written.
func withoutEmptyLines(key string, lines []any) []any {
	empty := func(v any) bool { s, text := v.(string); return text && strings.TrimSpace(s) == "" }
	if key == "cells" || key == "columns" && slices.ContainsFunc(lines, func(v any) bool { return !empty(v) }) || !slices.ContainsFunc(lines, empty) {
		return lines
	}
	return slices.DeleteFunc(slices.Clone(lines), empty)
}

// derive writes the negations onto one object.
func derive(m map[string]any) {
	// "Spring 1998" is when something happened as much as a date is. It is
	// shown as it was written, where asking for it as a date failed the page.
	if when, _ := m["date"].(string); strings.TrimSpace(when) != "" {
		if tmpl.IsDate(when) {
			setIfAbsent(m, "date_on", when)
		} else {
			setIfAbsent(m, "date_words", when)
		}
	}
	setIfAbsent(m, "unlinked", !hasText(m, "href"))
	setIfAbsent(m, "no_image", !hasText(m, "image"))
	// A record names its picture by the file, and some by its address.
	if hasText(m, "image") {
		at := strings.TrimSpace(m["image"].(string))
		if id := reAssetPath.FindStringSubmatch(at); id != nil {
			at = "/media/" + id[1]
		}
		setIfAbsent(m, "picture", at)
	}
	setIfAbsent(m, "no_slug", !hasText(m, "slug"))
	setIfAbsent(m, "no_src", !hasText(m, "src"))
}

// reAssetPath matches a value that addresses this library: /media/ and an id.
//
// Anchored and exact, so a field holding somebody else's URL — or a path that
// happens to contain the word media — is left alone. A bare id is matched too,
// because a record carries one without the prefix and the catalogue layout puts
// /media/ in front of it.
var reAssetPath = lazyre.New(`^(?:/media/)?([0-9a-f]{64})$`)

// deriveSrcSets adds a srcset companion for every asset field on an object.
func deriveSrcSets(m map[string]any, srcset func(string) string) {
	if srcset == nil {
		return
	}
	for key, v := range m {
		if strings.HasSuffix(key, "_srcset") {
			continue
		}
		text, ok := v.(string)
		if !ok {
			continue
		}
		if set := art.SrcSet(text); set != "" {
			setIfAbsent(m, key+"_srcset", set)
			continue
		}
		match := reAssetPath.FindStringSubmatch(strings.TrimSpace(text))
		if match == nil {
			continue
		}
		if set := srcset(match[1]); set != "" {
			setIfAbsent(m, key+"_srcset", set)
		}
	}
}

// derivePoster fills in a still for a video that has one and no poster set.
//
// Not a <field>_poster companion, and that is the point. The video section
// already reads s.video.poster, and this sets that key when it is empty — so
// the shipped layout started showing posters with no change to the markup at
// all, and a poster somebody chose by hand still wins, because setIfAbsent
// never overwrites. The same thing the hero's title does with the page's.
//
// Guarded on the field being called src, which is the video section's shape.
// A record that happens to hold a video id under some other name does not
// grow a poster key it never had.
func derivePoster(m map[string]any, poster func(string) string) {
	if poster == nil {
		return
	}
	text, ok := m["src"].(string)
	if !ok {
		return
	}
	match := reAssetPath.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return
	}
	if at := poster(match[1]); at != "" {
		setIfAbsent(m, "poster", at)
	}
}

// deriveTracks adds the caption tracks of any field naming a stored video.
//
// The same shape as the srcset companion, and for the same reason: the
// template language cannot ask the library a question, and a layout that
// guessed at "this id, English captions" would emit a <track> pointing at
// nothing. So the answer is computed here, once, and every renderer sees it.
//
// <field>_tracks, so a video section's src gets src_tracks. A list of maps,
// because that is what the language can walk.
func deriveTracks(m map[string]any, tracks func(string) []any) {
	if tracks == nil {
		return
	}
	for key, v := range m {
		if strings.HasSuffix(key, "_tracks") {
			continue
		}
		text, ok := v.(string)
		if !ok {
			continue
		}
		match := reAssetPath.FindStringSubmatch(strings.TrimSpace(text))
		if match == nil {
			continue
		}
		if list := tracks(match[1]); len(list) > 0 {
			setIfAbsent(m, key+"_tracks", list)
		}
	}
}

func setIfAbsent(m map[string]any, key string, value any) {
	if _, exists := m[key]; exists {
		return
	}
	m[key] = value
}

func hasText(m map[string]any, key string) bool {
	s, ok := m[key].(string)
	return ok && strings.TrimSpace(s) != ""
}

// WithRecord puts one record into a render context, decorated.
//
// Two places assigned ctx["record"] directly — the bundle and the detail route
// — and both handed the layout the raw row, so a record was the one object in a
// page that got none of the derived companions. Nothing needed them until a
// picture wanted its narrower copies, and then it needed them on the page where
// the picture is largest.
func (s Sources) WithRecord(ctx map[string]any, row map[string]any) {
	rec := decorate(row, 0, s.asks())
	if m, ok := rec.(map[string]any); ok {
		listing.Stock(m)
		s.deriveBuy(m)
		// Somebody who reads of a thing has one way on, and no more than one.
		if _, said := m["ask_href"]; !said && s.Next != nil && !hasText(m, "buy_href") && hasText(m, listing.PriceDisplay) {
			if href, label := s.Next(m); href != "" {
				m["ask_href"], m["ask_label"] = href, label
			}
		}
	}
	ctx["record"] = rec
	// The record's name is this page's main heading, not the title of the
	// page that shows every record.
	page, _ := ctx["page"].(map[string]any)
	if page != nil && page[titleIsHead] == true {
		delete(page, "head_title")
	}
	if m, ok := rec.(map[string]any); ok && page != nil && page["hero"] == nil && !hasText(page, "head_title") {
		// Where nothing else heads the page. It said what the thing cost and
		// not what it is.
		setIfAbsent(m, "heading", m["name"])
	}
}

// buyOn puts Buy links on every row of resolved listings.
func (s Sources) buyOn(data map[string]any) {
	if s.Buy == nil {
		return
	}
	for _, v := range data {
		resolved, ok := v.(map[string]any)
		if !ok {
			continue
		}
		rows, _ := resolved["rows"].([]any)
		for _, row := range rows {
			switch m := row.(type) {
			case map[string]any:
				s.deriveBuy(m)
			case listing.Row:
				s.deriveBuy(m)
			}
		}
	}
}

// deriveBuy puts a row's Buy link beside it, as buy_href, and the price it
// charges, as buy_price, when something sells exactly what the row says.
// A row with a buy_href of its own keeps it, and gets no price this did not
// check: content an author wrote wins over content this inferred, as
// everywhere here.
func (s Sources) deriveBuy(row map[string]any) {
	if s.Buy == nil || hasText(row, "buy_href") {
		return
	}
	if href, price := s.Buy(row); href != "" {
		row["buy_href"], row["buy_price"] = href, price
	}
}

// decoratePage decorates a page body and fills in the hero's inherited title.
//
// The hero inherits the page title because writing the same string twice is how
// the two drift apart: somebody renames the page, the hero still says the old
// name, and nothing catches it because both fields are populated.
func decoratePage(body any, ask asks) any {
	out := decorate(body, 0, ask)
	m, ok := out.(map[string]any)
	if !ok {
		return out
	}
	title, _ := m["title"].(string)
	if hero, isMap := m["hero"].(map[string]any); isMap && title != "" {
		setIfAbsent(hero, "title", title)
	}
	// A page with no opening of its own opens with what it is called.
	// Without this it began at its first part and had no main heading, which
	// is what somebody who hears a page lands on to know where they are.
	if m["hero"] == nil && m["head_title"] == nil && title != "" && hasParts(m) {
		m["head_title"], m[titleIsHead] = title, true
	}
	headOnce(m)
	// The hero is drawn over its backdrop without being asked twice: a hero
	// is one surface, and backdrop_url is the whole of saying so. A section
	// says "surface": "media" as well, because a section has other surfaces.
	if hero, isMap := m["hero"].(map[string]any); isMap && (hero["backdrop_image"] == true || hero["backdrop_video"] == true) {
		setIfAbsent(hero, "backdrop_on", true)
	}
	return out
}

// titleIsHead marks a page whose main heading is its title because it had no
// other. A record's own page has one, the record's name (WithRecord).
const titleIsHead = "title_is_head"

// hasParts reports whether a page has anything under its heading.
func hasParts(m map[string]any) bool {
	list, _ := m["sections"].([]any)
	return len(list) > 0 || hasText(m, "body") || m["body_paragraphs"] != nil || m["form"] != nil || m["listings"] != nil
}

// headOnce keeps the same words from being read twice, one above the other: a
// part of an app right under the page's title and headed the same is headed
// for a screen reader only, and above any other part headed the same it is
// the page's title that is. A part further down keeps its heading in sight:
// it is what sets it apart from the part above it.
func headOnce(m map[string]any) {
	list, _ := m["sections"].([]any)
	if len(list) == 0 {
		return
	}
	first, _ := list[0].(map[string]any)
	app, _ := first["app_data"].(map[string]any)
	if app == nil {
		title, _ := m["head_title"].(string)
		for _, part := range first {
			p, _ := part.(map[string]any)
			says, _ := p["title"].(string)
			if m[titleIsHead] == true && strings.EqualFold(strings.TrimSpace(says), strings.TrimSpace(title)) {
				m["head_unseen"] = true
			}
		}
		return
	}
	says, _ := app["title"].(string)
	above, _ := m["head_title"].(string)
	if hero, _ := m["hero"].(map[string]any); hero != nil {
		above, _ = hero["title"].(string)
	}
	if says = strings.TrimSpace(says); says != "" && strings.EqualFold(says, strings.TrimSpace(above)) {
		app["titled"] = true
	}
}

// feeds arranges a page's listings as an ordered list.
//
// # Why this exists beside listings
//
// A template reads one listing as listings.recent.rows, which needs the name
// "recent" written into the template. That is exactly right for a layout built
// for one site and exactly wrong for a layout meant to be reusable: a shared
// template cannot know what anybody called their listings, and the language has
// no dynamic key lookup — deliberately, because a path that could be computed
// is a path an attacker could aim.
//
// So the same data is offered a second way, as a list. A generic layout walks
// feeds and renders whatever the page embedded, under whatever it was called:
//
//	{% for feed in feeds %}{% for row in feed.rows %}…{% end %}{% end %}
//
// Both views are the same rows. Neither is a copy of the other's data — they
// are two arrangements of one resolved result, so they cannot disagree.
//
// # Row links
//
// A row's href is the other thing a reusable layout cannot work out. A record's
// page exists only if some page declared itself the detail route for that
// listing, and which page that is lives in the content, not the template. It is
// resolved here, once, from the same page set the navigation is checked against
// — so a feed links to a record page when there is one and renders plain text
// when there is not, instead of linking every row at a URL that 404s.
func (s Sources) feeds(data map[string]any) []any {
	if len(data) == 0 {
		return nil
	}
	names := make([]string, 0, len(data))
	for name := range data {
		names = append(names, name)
	}
	sort.Strings(names)

	detailFor := s.detailRoutes()

	out := make([]any, 0, len(names))
	for _, name := range names {
		resolved, ok := data[name].(map[string]any)
		if !ok {
			continue
		}
		rows, _ := resolved["rows"].([]any)
		base, key := "", ""
		if route, found := detailFor[name]; found {
			base, key = route.base, route.key
		}
		decorated := make([]any, 0, len(rows))
		for _, row := range rows {
			m, isMap := row.(map[string]any)
			if !isMap {
				decorated = append(decorated, row)
				continue
			}
			copied := make(map[string]any, len(m)+4)
			for k, v := range m {
				copied[k] = v
			}
			if base != "" && key != "" {
				if slug, isText := copied[key].(string); isText && slug != "" {
					setIfAbsent(copied, "href", base+slug)
				}
			}
			derive(copied)
			deriveSrcSets(copied, s.SrcSet)
			deriveTracks(copied, s.Tracks)
			s.deriveBuy(copied)
			decorated = append(decorated, copied)
		}
		for i, item := range decorated {
			if m, isMap := item.(map[string]any); isMap {
				setIfAbsent(m, "first", i == 0)
				setIfAbsent(m, "last", i == len(decorated)-1)
				setIfAbsent(m, "n", float64(i+1))
			}
		}
		feed := map[string]any{
			"name":  name,
			"title": title(resolved, name),
			"rows":  decorated,
			"count": float64(len(decorated)),
			"empty": len(decorated) == 0,
		}
		out = append(out, feed)
	}
	return out
}

// title is the heading a feed renders under.
//
// A listing's human name is its label — that is the field the declaration has
// and the field the resolver puts in the map. This looked for "title", found
// nothing, and fell back to the listing's machine name, so a generic layout
// printed "new_in" as a heading on a published page. Found by reading one.
//
// "title" is still accepted, because a page may set one on the resolved data
// and the more specific answer should win. When there is neither, the answer is
// empty rather than the machine name: every layout guards with
// {% if feed.title %}, so no heading is the better failure than a heading that
// reads like a variable.
func title(resolved map[string]any, name string) string {
	for _, key := range []string{"title", "label"} {
		if t, ok := resolved[key].(string); ok && strings.TrimSpace(t) != "" {
			return t
		}
	}
	return ""
}

type detailRoute struct {
	base string
	key  string
}

// detailRoutes maps a listing name to the page that serves its records.
//
// Built from the same Pages the navigation is filtered against, so a feed links
// to a detail page exactly when a reader could reach it. Two pages claiming the
// same listing is not an error here: the first by name wins, deterministically,
// rather than whichever the map iterated to first.
func (s Sources) detailRoutes() map[string]detailRoute {
	if len(s.Pages) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.Pages))
	for name := range s.Pages {
		names = append(names, name)
	}
	sort.Strings(names)

	out := map[string]detailRoute{}
	for _, name := range names {
		d, declared := DetailOf(s.Pages[name])
		if !declared || !d.Declared() {
			continue
		}
		if _, taken := out[d.Listing]; taken {
			continue
		}
		base := "/" + name + "/"
		if name == "index" {
			base = "/"
		}
		out[d.Listing] = detailRoute{base: base, key: d.Key}
	}
	return out
}

// Feeds is the context key the ordered arrangement lands under.
const Feeds = "feeds"

// deriveIcon draws an item's icon. Content names one — "icon": "bolt" — and
// the item gains icon_svg, the drawing in the style the site's theme chose.
// A name outside the set draws nothing. The drawing is Markup, made by
// internal/icons from path data alone, so a layout writes it where markup
// belongs and nowhere else.
func deriveIcon(m map[string]any, style string) {
	name, ok := m["icon"].(string)
	if !ok || !icons.Has(name) {
		return
	}
	setIfAbsent(m, "icon_svg", tmpl.Markup(icons.SVG(name, style)))
}
