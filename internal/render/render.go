// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package render builds the one context a template is rendered with.
//
// # Why this exists
//
// There were seven places in this program that called tmpl.Render, and they
// built six different contexts. The public server passed the page, the site
// name, the menus and the listings. The accessibility gate — the thing that
// refuses a publish — passed the page and nothing else. So did the preview, the
// IPFS export and the decentralised bundle.
//
// Each of those is a document nobody serves, and the consequences run in both
// directions. A site whose navigation is perfectly accessible failed the gate,
// because in the gate's version of the page the navigation was not there: a
// link wrapping the site name became an empty link, thirteen times over, and
// the only way to publish was to override the gate. The reverse is worse and
// quieter — a genuine failure inside a menu or a listing is invisible to a
// check that renders neither.
//
// The export paths had a plainer version of the same bug: a static bundle
// pinned to IPFS, or handed to somebody as the durable copy of their site, came
// out with no navigation on any page.
//
// So there is one builder, and everything that renders a page uses it. It is
// the same argument as the single pages() accessor in internal/public: two
// callers that must agree cannot be trusted to agree unless they are one
// caller.
package render

import (
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/tmpl"
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Sources is everything a template can be shown.
//
// Every field is optional, and a zero Sources produces the context the callers
// used to build by hand — so a caller that genuinely has nothing to add is not
// forced to invent it.
type Sources struct {
	// Name is the site's name.
	Name string
	// IconStyle is how the icons a page names are drawn: one of
	// internal/icons' styles, from the theme.
	IconStyle string
	// Scheme is the colour scheme the theme draws the site in: both, dark
	// or light, from the theme. Empty is both.
	Scheme string
	// Icon is the address of the site's icon, for a layout that shows it
	// beside the name. Empty when the site has none.
	Icon string
	// IconInitial says the icon is the first letter of the name, so a
	// layout sets it in that letter's place rather than beside the whole
	// name, which would spell the letter twice.
	IconInitial bool
	// Members says the site has accounts, so a layout can offer the way to
	// sign in. The same for everybody: nothing here is about who is asking.
	Members bool
	// Menus is the navigation. Nil means the template sees an empty map rather
	// than a missing key, so {% for item in menus.main %} renders nothing
	// instead of failing.
	Menus *menu.Set
	// Pages is the set menu targets are checked against: what a reader can
	// actually reach. Entries pointing outside it are dropped, because a
	// reader cannot fix a broken link.
	//
	// For the public site this is the published set already filtered by
	// expiry, so navigation loses an entry at the same moment the page behind
	// it stops being served. For a preview it is the draft, because a preview
	// that hid unpublished pages would not be a preview.
	Pages map[string]any
	// Theirs are pages a menu may name besides Pages: those for members, on
	// an answer that is one member's own.
	Theirs map[string]any
	// Blocks are the pages a page's reusable blocks are read from
	// (site.ExpandBlocks): the whole set at the same commit, blocks
	// included. Nil means Pages, which for a preview is that set already.
	Blocks map[string]any
	// Listings resolves the queries a page embeds. Nil means a page naming one
	// gets an error rather than a silent gap.
	Listings *listing.Resolver
	// Now is the clock the stamp comes from. Nil means time.Now.
	Now func() time.Time
	// Stamp writes a form's timing stamp for a page rendered at a time,
	// signed by whoever answers the form (form.Stamp): a time alone is one a
	// script writes as easily, and no form takes it. Nil writes the time
	// alone, for a render nobody answers, as a static copy is.
	Stamp func(at time.Time) string
	// Form resolves a declared form into what a template renders. Nil means a
	// page naming one gets no form data and its layout renders nothing, which
	// is what every deployment did before the declaration was the only list.
	Form func(name string) map[string]any
	// Thread is what members wrote under a page on a board: its visible
	// posts, its title, and whether it takes new ones. Nil means no posts
	// are shown and no form is offered. See comments.go.
	Thread func(board, page string) map[string]any
	// Booking is a service's free times on a page, or what a visitor
	// booked there, from the page's own query. Nil means a booking section
	// says the site takes no bookings. See bookings.go.
	Booking func(part BookingPart, args map[string]string) map[string]any
	// Newsletter is what a newsletter section shows: whether sign-ups are
	// taken, and what to say after one. Nil means it says they are not.
	// See newsletter.go.
	Newsletter func(page string, args map[string]string) map[string]any
	// Events is the site's events an events section shows, up to rows of
	// them. Nil means the section says there are none. See events.go.
	Events func(rows int) map[string]any
	// Posts is the site's blog a posts section shows on a page: rows posts,
	// at the page of them the request's own query asks for. Nil means the
	// section says there are none. See posts.go.
	Posts func(page string, rows int, args map[string]string) map[string]any
	// Business is what the business says of itself once, for a business
	// section. Nil, or nothing in it, draws no such section. See business.go.
	Business func() map[string]any
	// BusinessWaits has a section that has nothing to show say what comes
	// there, for somebody who makes the page. A reader is never told.
	BusinessWaits bool
	// Reviews is what customers said, up to most of them, about one service
	// or product or about all of it. See rated.go.
	Reviews func(of string, most int) map[string]any
	// Tracks answers what caption files a video has, in the shape a template
	// walks. Nil means no captions anywhere, which is what every deployment
	// had before they could be attached — and is why a video with none is a
	// refusal at publication rather than a silent omission here.
	Tracks func(id string) []any
	// Poster answers where a still from a recording is served, or "" when
	// there is none — which is what a store with no ffmpeg has for every
	// video it holds.
	Poster func(id string) string
	// SrcSet answers what narrower copies an asset has, as a srcset value, or
	// "" when it has none.
	//
	// A function rather than the library itself, because this package must not
	// know what a media library is: it is handed the one question a layout
	// needs answered. Nil means no srcset companions, which is what every
	// deployment had before renditions existed and is still correct for a site
	// whose pictures are all small.
	SrcSet func(id string) string
	// Media answers what a stored file is, beyond its address: a picture or a
	// recording, whether a recording has sound, and its description. A
	// backdrop needs the first to know whether it is drawn as a picture or
	// played as a video, and a silent video needs the other two for the text
	// alternative it is owed instead of captions. Nil means neither is
	// derived, and a page naming a backdrop renders without one.
	Media func(id string) (MediaInfo, bool)
	// Component answers where a component section's frame is served: the
	// boxed script it names, placed by the index-th section of page; or the
	// consent it waits for; or nothing when that script does not run here.
	// Nil means none runs, and every component section says its fallback.
	// See component.go.
	Component func(page string, index int, script string) Frame
	// AppData draws an app_data section: what the app's people keep, for
	// whoever is asking (internal/public/appdata.go).
	AppData func(section map[string]any, index int, page string, args map[string]string) tmpl.Markup
	// Buy answers where a Buy button for a catalogue row goes and the price
	// it charges, or nothing when nothing sells exactly what the row says
	// (internal/pay). Nil means nothing is for sale here, which is every
	// site that does not take payments.
	Buy func(row map[string]any) (href, price string)
	// Next answers what somebody does who wants a thing that has no Buy
	// button, and what that is called. Nil means the page of it says nothing.
	Next func(row map[string]any) (href, label string)
	// Examples are what a listing that has nothing in it yet shows to
	// whoever is making the page, so that they see what comes there. Nil for
	// everybody else: no reader is shown a thing that is not for sale.
	Examples func(listing string) []any
}

// For builds the context for one page.
//
// name is the page being rendered, used to mark the current entry in the
// navigation. args are the request's parameters, which listings declare and
// nothing else can read.
func (s Sources) For(name string, body any, args map[string]string) (map[string]any, error) {
	// A block's sections where a page reuses it, before anything else
	// reads the page: to every layout, gate and listing it is the page.
	blocks := s.Blocks
	if blocks == nil {
		blocks = s.Pages
	}
	body, _ = site.ExpandBlocks(body, blocks)
	ctx := map[string]any{
		// Decorated, not raw. The derived companions — the negations a language
		// with no else cannot express — are added here so that every renderer
		// sees the same page. See derive.go for what they are and why.
		"page":  s.titled(decoratePage(body, s.asks())),
		"site":  s.site(name),
		"menus": s.menus(name),
		// When this page was rendered, for a form's timing check.
		//
		// internal/form refuses a submission with no timestamp and one older
		// than a day, both deliberately. The shipped layouts took the value
		// from the page — from content, published once — so a form either
		// carried no stamp and refused everything, or carried one that expired
		// twenty-four hours later and refused everything after that. The whole
		// forms feature was unusable from a published page in both directions.
		//
		// It belongs here because it is a fact about this render, not about the
		// content. Pages are rendered per request, so it is fresh every time.
		//
		// A string, because the template language renders what decoded JSON
		// holds — text, numbers as float64, booleans — and an int64 came out
		// as nothing at all: value="" in the markup and every submission
		// refused, which is the same failure by a different route. The form
		// parses this field as text anyway.
		"stamp": s.stamp(),
	}
	// The form this page carries, from the declaration rather than from a copy
	// of the questions in the page. See formdata.go.
	if f := s.form(body); f != nil {
		ctx["form"] = f
	}
	var arranged []any
	if s.Listings != nil || s.Examples != nil {
		var data map[string]any
		if s.Listings != nil {
			var err error
			if data, err = s.Listings.For(body, args); err != nil {
				return nil, err
			}
		}
		data = s.orExamples(body, data)
		if data != nil {
			// Buy links on the rows a layout reads by name, as well as on the
			// arranged copies below: a layout that knows its listings reads
			// listings.NAME.rows, and a shop's layout is exactly that kind.
			// The rows are this request's own, projected afresh, so adding to
			// them changes nothing anybody else reads.
			s.buyOn(data)
			ctx[listing.Data] = data
			// The same rows, arranged as a list, so a layout that does not know
			// what this site called its listings can still render them.
			arranged = s.feeds(data)
		}
	}
	// A listing the page positioned is filled in where it sits and leaves the
	// trailing block, so it is not rendered twice. Outside the branch above
	// because a section naming nothing still has to arrive as an empty
	// listing rather than as a section with no rows key at all. See place.go.
	if rest := placeListings(ctx["page"], arranged); len(rest) > 0 {
		ctx[Feeds] = rest
	}
	placeComments(ctx["page"], name, s.Thread)
	placeBookings(ctx["page"], name, args, s.Booking)
	placeAppData(ctx["page"], name, args, s.AppData)
	placeNewsletters(ctx["page"], name, args, s.Newsletter)
	placeEvents(ctx["page"], s.Events)
	placeBusiness(ctx["page"], s.Business, s.BusinessWaits)
	placePictures(ctx["page"])
	placeReviews(ctx["page"], s.Reviews)
	placePosts(ctx["page"], name, args, s.Posts, s.asks())
	placeComponents(ctx["page"], name, s.Component)
	return ctx, nil
}

// orExamples puts the examples in place of what is not there yet.
func (s Sources) orExamples(body any, data map[string]any) map[string]any {
	if s.Examples == nil {
		return data
	}
	for _, name := range listing.On(body) {
		if had, _ := data[name].(map[string]any); had != nil && had["shown"] != 0 {
			continue
		}
		if rows := s.Examples(name); len(rows) > 0 {
			if data == nil {
				data = map[string]any{}
			}
			data[name] = map[string]any{"rows": rows, "total": len(rows), "shown": len(rows), "truncated": false}
		}
	}
	return data
}

// asks bundles what the decorator may ask the library.
func (s Sources) asks() asks {
	return asks{srcSet: s.SrcSet, tracks: s.Tracks, poster: s.Poster, media: s.Media, iconStyle: s.IconStyle}
}

// MediaInfo is what a layout's companions need to know about a stored file
// beyond its address.
type MediaInfo struct {
	// Kind is "image", "video", "audio" and so on, as the library holds it.
	Kind string
	// Sound and SoundKnown are what the probe at upload found: whether a
	// recording has an audio stream, and whether anything could tell.
	Sound, SoundKnown bool
	// Alt is the file's description.
	Alt string
}

func (s Sources) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// stamp is the form's timing stamp for this render (Stamp).
func (s Sources) stamp() string {
	if s.Stamp != nil {
		return s.Stamp(s.now())
	}
	return strconv.FormatInt(s.now().Unix(), 10)
}

// menuItem is one navigation entry, in the shape the template language walks:
// plain values, no Go types, no methods.
type menuItem = map[string]any

// menus arranges every menu as a flat list.
//
// Flat because the template language has no recursion, which is what makes
// rendering terminate for every input. Depth is carried so a template can
// indent, and the renderer caps it.
func (s Sources) menus(current string) map[string]any {
	out := map[string]any{}
	if s.Menus == nil {
		return out
	}
	reach := s.Pages
	if len(s.Theirs) > 0 {
		reach = maps.Clone(s.Pages)
		maps.Copy(reach, s.Theirs)
	}
	for _, name := range s.Menus.Names() {
		m, ok := s.Menus.Get(name)
		if !ok {
			continue
		}
		items := make([]any, 0, len(m.Items))
		for _, r := range m.Render(reach, reach) {
			// A broken entry is kept on the screens, where somebody can fix
			// it, and dropped here, where nobody can. menu.Rendered carries
			// the flag rather than deciding for both audiences.
			if reach != nil && !r.Live {
				continue
			}
			href := Href(r)
			items = append(items, menuItem{
				"label":   r.Label,
				"href":    href,
				"depth":   r.Depth,
				"current": r.Kind == menu.Page && r.Target == current,
				// A heading is a label for the entries under it, so it has
				// nothing to point at. The companion is here because the
				// template language has no else and every layout has to
				// choose between an anchor and plain text — the same reason
				// gallery items and breadcrumbs carry one.
				"heading":  r.Kind == menu.Heading,
				"unlinked": href == "",
				"external": r.Kind == menu.External,
			})
		}
		out[name] = items
	}
	return out
}

// Href is where a navigation entry points.
//
// An external target is used as written: it was restricted to http and https
// when it was saved, and repeating the rule here would give it two copies to
// drift apart.
func Href(r menu.Rendered) string {
	if r.Kind == menu.Heading {
		// Nothing. A heading has no target, and this used to fall through to
		// "/" + "" — so every group title in a nested menu rendered as a link
		// to the home page. Seen in a footer where "By dyestuff" and "Reading"
		// were both underlined and both went home.
		return ""
	}
	if r.Kind == menu.External {
		return r.Target
	}
	if r.Target == "index" {
		return "/"
	}
	return "/" + r.Target
}

// titled says whether a page's title goes before the site's name in a
// <title>, as title_before_name: when it has one, and it is not the name.
//
// Every layout wrote the page's title and then the site's name, and every
// site the builder makes titles its home page with the site's name, so each
// one read "Crumb & Co — Crumb & Co" in a tab and a search result. The
// template language cannot compare two values, so the comparison is made
// here, ignoring case and the spaces around either.
func (s Sources) titled(page any) any {
	m, ok := page.(map[string]any)
	if !ok {
		return page
	}
	title, _ := m["title"].(string)
	if t := strings.TrimSpace(title); t != "" && !strings.EqualFold(t, strings.TrimSpace(s.Name)) {
		setIfAbsent(m, "title_before_name", true)
	}
	return m
}

// colorScheme is what a page's color-scheme declaration says for a scheme.
//
// A layout said "light dark" whatever the theme drew, so a site drawn dark
// for every reader told a browser it could be drawn light, and a reader whose
// system asked for light had a light canvas until the stylesheet arrived.
func colorScheme(scheme string) string {
	switch scheme {
	case "dark", "light":
		return scheme
	}
	return "light dark"
}

// site is what a template knows about the site as a whole.
func (s Sources) site(page string) map[string]any {
	out := map[string]any{"name": s.Name, "page": page, "color_scheme": colorScheme(s.Scheme)}
	if s.Members {
		out["members"] = true
	}
	// As booleans and a remainder, because the template language has
	// neither else nor string slicing: name_rest is the name without its
	// first letter, and name_whole says to print the name as it is.
	initial := s.IconInitial && s.Icon != "" && utf8.RuneCountInString(s.Name) > 1
	out["name_whole"] = !initial
	if initial {
		_, size := utf8.DecodeRuneInString(s.Name)
		out["icon_initial"] = true
		out["name_rest"] = s.Name[size:]
	}
	if s.Icon != "" {
		out["icon"] = s.Icon
		// The narrower copies, as every other picture gets: an icon drawn
		// at 28 pixels should not cost a reader the 512-pixel file.
		if s.SrcSet != nil {
			if m := reAssetPath.FindStringSubmatch(s.Icon); m != nil {
				if set := s.SrcSet(m[1]); set != "" {
					out["icon_srcset"] = set
				}
			}
		}
	}
	return out
}
