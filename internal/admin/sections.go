// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// The page builder, without a canvas.
//
// # What this is instead of drag and drop
//
// A page's shape is a list of typed sections, and until now the browser could
// not touch it: the terminal could edit the JSON and somebody who only ever
// opens the admin had no way to move a block down. That is the gap this screen
// closes, and the reason it is buttons rather than a canvas is not taste.
//
// The admin serves script-src 'none' and a test asserts it. A drag-and-drop
// editor is a JavaScript application, so building one means an exception for the
// most attacker-interesting surface in the system. So the operation is a form
// post per move: less fluid than dragging a box, and it works without a mouse,
// reads correctly to a screen reader, survives the back button, and cannot be
// turned into a payload by anybody who gets one string into the page.
//
// # Why every move is a commit
//
// Each button writes a draft commit with a message naming what happened. That
// is not extra machinery — it is the only way this store writes anything — and
// it means an accidental reorder is undone by rolling the draft back rather than
// by remembering what the order used to be.

func (s *Server) handleSections(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// The whole screen is for editing, including the list of pages you could
	// edit — so the authority is checked before that branch rather than only on
	// a named page. A reader who could open the index would be able to reach a
	// screen the navigation never offers them, which is the mismatch the roles
	// test exists to catch.
	//
	// Anywhere rather than "/", because an author scoped to part of the site
	// is an author: asking whether they may edit the whole store refused them
	// the list of the pages they were scoped to. The named page is still
	// checked by name, below.
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("page"))
	if name == "" {
		rows := s.pagesWithSections(p)
		// Whether any page is built from sections yet. When none is, the
		// list is one line of guidance and the page names, rather than a
		// column saying "none yet" on every row.
		built := false
		for _, row := range rows {
			if n, _ := row["Count"].(int); n > 0 {
				built = true
				break
			}
		}
		s.render(w, r, "sections.html", map[string]any{
			"Title": "Sections", "Principal": p, "Nav": "sections",
			"Pages": rows, "AnyBuilt": built,
		})
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/"+name) {
		return
	}

	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	body, exists := pages[name]
	if !exists {
		http.NotFound(w, r)
		return
	}

	// Grouped in catalogue order, because "what a page opens with, what carries
	// data, what carries media, what closes it" is how somebody building a page
	// thinks — and an alphabetical list puts bars next to carousel.
	type kindRow struct {
		Name    string
		Summary string
	}
	type kindGroup struct {
		Name  string
		Items []kindRow
	}
	var groups []kindGroup
	index := map[string]int{}
	for _, k := range section.Kinds() {
		i, seen := index[k.Group]
		if !seen {
			groups = append(groups, kindGroup{Name: k.Group})
			i = len(groups) - 1
			index[k.Group] = i
		}
		groups[i].Items = append(groups[i].Items, kindRow{k.Name, k.Summary})
	}

	// First and last are computed here rather than in the template, so the
	// screen offers Move up on everything except the top and Move down on
	// everything except the bottom. A button that is present and refuses is
	// worse than one that is not offered.
	type row struct {
		section.Placed
		First bool
		Last  bool
	}
	placed := section.On(body)
	rows := make([]row, 0, len(placed))
	for i, pl := range placed {
		rows = append(rows, row{Placed: pl, First: i == 0, Last: i == len(placed)-1})
	}

	// What the hero is drawn over, by the file's name where the library knows
	// it, since the hero has no screen of its own and this is where a page's
	// shape is arranged.
	heroBackdrop, hasHero := section.HeroBackdrop(body)
	uses := site.BlockUses(pages)
	data := map[string]any{
		"Title": "Sections", "Principal": p, "Nav": "sections",
		"IsBlock":  site.IsBlock(body),
		"UsedOn":   uses[name],
		"Blocks":   slices.DeleteFunc(site.Blocks(pages), func(b string) bool { return !s.allows(p, auth.ActView, pageResource(b)) }),
		"Page":     name,
		"Sections": rows,
		"Count":    len(placed),
		"Groups":   groups,
		"Base":     s.Store.GetRef(site.RefDraft),
		"Message":  r.URL.Query().Get("m"),
		"Error":    r.URL.Query().Get("e"),
		"Layout":   layoutOf(body),
	}
	data["Hero"], data["HeroBackdrop"], data["HeroBackdropName"] = hasHero, heroBackdrop, s.mediaName(heroBackdrop)
	s.render(w, r, "sections.html", data)
}

// layoutOf is shown so somebody reordering sections on a page that renders
// through a layout with no section loop finds out here rather than by looking at
// the published page and seeing nothing change.
func layoutOf(body any) string {
	m, ok := body.(map[string]any)
	if !ok {
		return ""
	}
	name, _ := m["layout"].(string)
	return name
}

// pagesWithSections lists the pages that have any, so the screen reached with no
// page argument is a way in rather than a dead end.
func (s *Server) pagesWithSections(p principal) []map[string]any {
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(pages))
	for name := range pages {
		// A page somebody may not read is not named to them here either.
		if s.allows(p, auth.ActView, pageResource(name)) {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	uses := site.BlockUses(pages)
	out := []map[string]any{}
	for _, name := range names {
		placed := section.On(pages[name])
		out = append(out, map[string]any{
			"Name": name, "Count": len(placed),
			"IsBlock": site.IsBlock(pages[name]), "Uses": len(uses[name]),
		})
	}
	return out
}

// handleSectionEdit is add, move and remove, which are one handler because they
// are one operation with a different verb: read the draft, change the list, save
// a commit that says what happened.
func (s *Server) handleSectionEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("page"))
	if name == "" {
		http.Error(w, "no page", http.StatusBadRequest)
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/"+name) {
		return
	}

	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		s.sectionsRedirect(w, r, name, "", err.Error())
		return
	}
	body, exists := pages[name]
	if !exists {
		http.NotFound(w, r)
		return
	}

	// The section this is about, named rather than counted.
	//
	// It was `at=3`, and the handler acted on whatever was third at the moment
	// the form arrived. Somebody with the Sections screen open decides to
	// remove the fifth section; a colleague adds a banner at the top; the
	// first person presses Remove and the fourth goes instead — the one they
	// were keeping. Nothing failed, and the page they meant to tidy is now
	// missing something else.
	//
	// The id resolves against the page as it is now. A section that has gone
	// since the screen was drawn is refused by name, which is the only case
	// that is actually wrong — the editor's whole-page compare-and-swap would
	// refuse every arrangement whenever anybody touched anything, and this is
	// a screen for small repeated edits.
	//
	// `at` is still accepted, for the add (which places a section rather than
	// naming one) and for a page written before ids existed.
	at, _ := strconv.Atoi(r.FormValue("at"))
	if id := strings.TrimSpace(r.FormValue("id")); id != "" {
		found, ok := section.IndexOf(body, id)
		if !ok {
			s.sectionsRedirect(w, r, name, "",
				"that section is not there any more — somebody else has "+
					"changed this page. Nothing was altered; the list below "+
					"is how it stands now.")
			return
		}
		at = found
	}

	var next map[string]any
	var msg string

	switch strings.TrimSpace(r.FormValue("do")) {
	case "add":
		kind := strings.TrimSpace(r.FormValue("kind"))
		if next, err = section.InsertWith(body, kind, at, s.siteOwn(body, kind, r.FormValue("service"))); err == nil {
			next = leadTo(next, min(at, len(section.On(next))-1), pages)
		}
		msg = fmt.Sprintf("“%s” added to %s", section.PlainOf(kind).Name, name)
	case "remove":
		removed := "part"
		if placed := section.On(body); at >= 0 && at < len(placed) {
			removed = placed[at].Kind
		}
		next, err = section.Remove(body, at)
		msg = fmt.Sprintf("“%s” taken off %s", section.PlainOf(removed).Name, name)
	case "up":
		next, err = section.Move(body, at, -1)
		msg = fmt.Sprintf("“%s” moved up on %s", partName(body, at), name)
	case "down":
		next, err = section.Move(body, at, 1)
		msg = fmt.Sprintf("“%s” moved down on %s", partName(body, at), name)
	case "reuse":
		block := strings.TrimSpace(r.FormValue("block"))
		if err = s.mayReuse(p, name, block, pages); err == nil {
			next, err = section.InsertBlock(body, block, at)
		}
		msg = fmt.Sprintf("reuse the block %s on %s", block, name)
	case "backdrop":
		// The field is left empty, so the fields screen shows it with the
		// picker beside it; choosing the file is the next step there.
		next, err = section.SetBackdrop(body, at, "")
		msg = fmt.Sprintf("a backdrop goes behind part %d of %s; choose its picture or video under Edit", at+1, name)
	case "nobackdrop":
		next, err = section.ClearBackdrop(body, at)
		msg = fmt.Sprintf("the backdrop behind part %d of %s is taken away", at+1, name)
	case "herobackdrop":
		// From the picker, with the file chosen; choosing nothing there is
		// taking the backdrop away. The hero has no fields screen to leave an
		// empty field on, so the file comes with the request, and
		// section.SetBackdrop takes only an address in this library.
		if media := strings.TrimSpace(r.FormValue("media")); media != "" {
			next, err = section.SetBackdrop(body, section.HeroAt, media)
			msg = fmt.Sprintf("put a backdrop behind the hero of %s", name)
		} else {
			next, err = section.ClearBackdrop(body, section.HeroAt)
			msg = fmt.Sprintf("take the backdrop away from the hero of %s", name)
		}
	case "noherobackdrop":
		next, err = section.ClearBackdrop(body, section.HeroAt)
		msg = fmt.Sprintf("take the backdrop away from the hero of %s", name)
	case "block", "unblock":
		on := r.FormValue("do") == "block"
		if err = site.BlockChange(name, pages, on); err == nil {
			next = withBlockFlag(body, on)
		}
		msg = fmt.Sprintf("make %s a reusable block", name)
		if !on {
			msg = fmt.Sprintf("make %s a page of its own again", name)
		}
	default:
		s.sectionsRedirect(w, r, name, "", "that is not something to do to a section")
		return
	}
	if err != nil {
		s.sectionsRedirect(w, r, name, "", err.Error())
		return
	}

	pages[name] = next
	// The type gate, because sections are content and content is typed. This
	// project has twice shipped a rule the terminal honoured and the browser
	// did not, and the browser is where most editing happens.
	if s.CheckTypes != nil {
		if failures := s.CheckTypes(map[string]any{name: next}); len(failures) > 0 {
			s.renderTypeFailures(w, r, p, name, failures)
			return
		}
	}
	was := s.Store.GetRef(site.RefDraft)
	now, err := s.saveBeside(pages, msg, p.Name, r.FormValue("base"), name)
	if err != nil {

		var c *site.Conflict
		if errors.As(err, &c) {
			s.renderConflict(w, r, p, name, c)
			return
		}
		s.sectionsRedirect(w, r, name, "", err.Error())
		return
	}
	s.byHand(p, was, now)
	s.auditPub(p, "section.edit", "/"+name, map[string]string{
		"did": strings.TrimSpace(r.FormValue("do")),
	})
	if r.FormValue("then") == "change" {
		// From another screen: on to the page itself, where it is seen.
		http.Redirect(w, r, "/change?"+url.Values{"page": {name}, "m": {s.says("It is at the end of this page. Visitors see it once you publish.", "It is at the end of this page.")}}.Encode(), http.StatusSeeOther)
		return
	}
	s.sectionsRedirect(w, r, name, msg, "")
}

// withBlockFlag is a copy of a page marked a block, or not.
func withBlockFlag(body any, on bool) map[string]any {
	m, _ := body.(map[string]any)
	next := make(map[string]any, len(m)+1)
	for k, v := range m {
		next[k] = v
	}
	if on {
		next[site.BlockField] = true
	} else {
		delete(next, site.BlockField)
	}
	return next
}

func (s *Server) sectionsRedirect(w http.ResponseWriter, r *http.Request,
	page, msg, errMsg string) {

	u := "/sections?page=" + url.QueryEscape(page)
	switch {
	case errMsg != "":
		u += "&e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "&m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// handleSectionFields shows one section's values as a form, and saves them.
//
// # Why not a JSON textarea
//
// Because that makes changing a card's title a task that can produce a parse
// error, so the people this screen exists for are exactly the people it fails.
// Every value gets its own labelled input instead, which is also the only
// version a screen reader can announce.
//
// The paths are computed from the section that is already there, and the save
// writes only where a leaf already exists — see internal/section/fields.go for
// why a form whose names an attacker chooses may not create structure.
func (s *Server) handleSectionFields(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("page"))
	if name == "" {
		name = strings.TrimSpace(r.URL.Query().Get("page"))
	}
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	// Reached with no page, or on a store with nothing in it. Both are the
	// state a new installation is in, and a screen that answers a new
	// installation with an error is the first thing somebody sees.
	unavailable := func(why string) {
		s.render(w, r, "sectionfields.html", map[string]any{
			"Title": "Edit section", "Principal": p, "Nav": "sections",
			"Unavailable": why,
		})
	}
	if name == "" {
		unavailable("no section was named. Sections are reached from a page — " +
			"start at the sections screen and choose one.")
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/"+name) {
		return
	}

	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		unavailable("there is no draft yet, so there is nothing to arrange. " +
			"Write a page first.")
		return
	}
	body, exists := pages[name]
	if !exists {
		unavailable("there is no page called " + name + " in the draft.")
		return
	}
	at, _ := strconv.Atoi(firstNonEmpty(r.FormValue("at"), r.URL.Query().Get("at")))

	if r.Method == http.MethodPost {
		s.saveSectionFields(w, r, p, pages, name, at)
		return
	}

	fields, ferr := section.Fields(body, at)
	if ferr != nil {
		unavailable(ferr.Error())
		return
	}
	kind, _ := section.KindAt(body, at)

	// One block per list entry, so a features section reads as three cards
	// rather than as nine inputs with dotted names.
	type block struct {
		Group  string
		Label  string
		List   string
		Index  int
		Fields []fieldView
	}
	var own []fieldView
	var blocks []block
	index := map[string]int{}
	for _, f := range viewsOf(fields, name, at, s.listingNames(kind) != nil) {
		f.Label = section.FieldWords(kind, f.Path)
		if f.Group == "" {
			f.Choices = s.choicesFor(kind, f.Path, f.Value)
			f.NoService = kind == "booking" && f.Path == "service" && f.Choices == nil && s.Bookings != nil
			own = append(own, f)
			continue
		}
		i, seen := index[f.Group]
		if !seen {
			list, idx := splitGroup(f.Group)
			blocks = append(blocks, block{
				Group: f.Group, Label: section.FieldWords(kind, f.Group),
				List: list, Index: idx,
			})
			i = len(blocks) - 1
			index[f.Group] = i
		}
		blocks[i].Fields = append(blocks[i].Fields, f)
	}

	// The remarks about this block, beside it.
	//
	// internal/note anchored to a page and a field name, and said why a
	// position would not do: "a position moves when a paragraph is added
	// above it". That was right and it left a note unable to attach to a
	// block at all, because a block had no name. It has one now.
	id := section.IDOf(sectionEntry(body, at))
	var notes []noteRow
	for _, n := range s.noteRows(name, false) {
		if n.Section == id && id != "" {
			notes = append(notes, n)
		}
	}

	s.render(w, r, "sectionfields.html", map[string]any{
		"Title": "Edit section", "Principal": p, "Nav": "sections",
		"Page":    name,
		"At":      at,
		"ID":      id,
		"NotesOn": s.Notes != nil && s.Notes.Store != nil,
		"Notes":   notes,
		"Kind":    kind,
		// The listings this site has, for the one field whose value must name
		// one of them. Typing it blind is how a page gets a listing name with
		// a typo in it, and that page then refuses to publish — which is the
		// right refusal arriving at the wrong moment, after the editing is
		// done. A datalist is plain HTML and needs no script.
		"ListingNames": s.listingNames(kind),
		"Own":          own,
		"Blocks":       blocks,
		"Lists":        section.Lists(body, at),
		"Base":         s.Store.GetRef(site.RefDraft),
		"Message":      r.URL.Query().Get("m"),
		"Error":        r.URL.Query().Get("e"),
	})
}

// sectionEntry is the raw entry at a position, for reading its id.
func sectionEntry(body any, at int) any {
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	list, ok := m[section.Field].([]any)
	if !ok || at < 0 || at >= len(list) {
		return nil
	}
	return list[at]
}

// saveSectionFields is the write half: values, or a list entry added or removed.
func (s *Server) saveSectionFields(w http.ResponseWriter, r *http.Request,
	p principal, pages map[string]any, name string, at int) {

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	body := pages[name]

	var next map[string]any
	var err error
	var msg string
	kind, _ := section.KindAt(body, at)

	switch strings.TrimSpace(r.FormValue("do")) {
	case "additem":
		list := strings.TrimSpace(r.FormValue("list"))
		next, err = section.AddItem(body, at, list)
		msg = fmt.Sprintf("add an entry to %s on the %s section of %s", list, kind, name)
	case "removeitem":
		list := strings.TrimSpace(r.FormValue("list"))
		i, _ := strconv.Atoi(r.FormValue("index"))
		next, err = section.RemoveItem(body, at, list, i)
		msg = fmt.Sprintf("remove an entry from %s on the %s section of %s", list, kind, name)
	default:
		values := map[string]string{}
		for key, submitted := range r.Form {
			// The form carries its own controls as well as the section's
			// values. They are prefixed so that a section can have a field
			// called "page" without the two colliding.
			path, isValue := strings.CutPrefix(key, "v.")
			if !isValue || len(submitted) == 0 {
				continue
			}
			// With the line endings a page stores, not the browser's CRLF:
			// see formText.
			values[path] = formText(submitted[0])
		}
		s.describe(body, at, values)
		next, err = section.Apply(body, at, values)
		msg = fmt.Sprintf("“%s” changed on %s", section.PlainOf(kind).Name, name)
	}
	if err != nil {
		s.sectionsRedirect(w, r, name, "", err.Error())
		return
	}

	pages[name] = next
	if s.CheckTypes != nil {
		if failures := s.CheckTypes(map[string]any{name: next}); len(failures) > 0 {
			s.renderTypeFailures(w, r, p, name, failures)
			return
		}
	}
	was := s.Store.GetRef(site.RefDraft)
	now, serr := s.saveBeside(pages, msg, p.Name, r.FormValue("base"), name)
	if serr != nil {

		var c *site.Conflict
		if errors.As(serr, &c) {
			s.renderConflict(w, r, p, name, c)
			return
		}
		s.sectionsRedirect(w, r, name, "", serr.Error())
		return
	}
	s.byHand(p, was, now)
	s.auditPub(p, "section.edit", "/"+name, map[string]string{
		"did": strings.TrimSpace(r.FormValue("do")),
	})
	// On to the library when the button beside a picture was pressed: it saves
	// what was typed first, which a link there threw away.
	if to := strings.TrimSpace(r.FormValue("pick")); to != "" {
		http.Redirect(w, r, fmt.Sprintf("/media/pick?page=%s&at=%d&path=%s", url.QueryEscape(name), at, url.QueryEscape(to)), http.StatusSeeOther)
		return
	}
	// Back to the same section rather than to the list, because somebody
	// editing a card's text is usually about to edit the next one.
	http.Redirect(w, r, fmt.Sprintf("/sections/fields?page=%s&at=%d&m=%s",
		url.QueryEscape(name), at, url.QueryEscape(msg)), http.StatusSeeOther)
}

// partName is what a part of a page is called, by its place.
func partName(body any, at int) string {
	if placed := section.On(body); at >= 0 && at < len(placed) {
		return section.PlainOf(placed[at].Kind).Name
	}
	return "part"
}

// describe gives a picture chosen for a section the words the library has for
// it, when the section has none of its own: a picture described once was asked
// about again on every page, and went out with the example's words, or none.
func (s *Server) describe(body any, at int, values map[string]string) {
	if s.Media == nil || s.Media.Library == nil {
		return
	}
	fields, err := section.Fields(body, at)
	if err != nil {
		return
	}
	now := map[string]string{}
	for _, f := range fields {
		now[f.Path] = f.Value
	}
	for path, value := range values {
		kind, isFile := section.FileKind(path)
		if !isFile || kind != string(media.Image) || value == "" || value == now[path] {
			continue
		}
		words := path[:strings.LastIndexByte(path, '.')+1] + "alt"
		has, there := now[words]
		if typed, ok := values[words]; ok {
			has = typed
		}
		if !there || strings.TrimSpace(has) != "" && has != section.SampleAlt {
			continue
		}
		lib, err := s.Media.Library()
		if err != nil {
			return
		}
		files, err := lib.List()
		if err != nil {
			return
		}
		for _, f := range files {
			if f.Alt != "" && sameAsset(value, f.ID) {
				values[words] = f.Alt
			}
		}
	}
}

// splitGroup reads a group path — "items.2" — into its list and index.
func splitGroup(group string) (string, int) {
	list, idx, found := strings.Cut(group, ".")
	if !found {
		return group, 0
	}
	n, err := strconv.Atoi(idx)
	if err != nil {
		return list, 0
	}
	return list, n
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// listingNames is what a listing section's name field may be set to.
//
// Empty for every other kind, so the markup asks once and the screen carries
// nothing it does not use. Empty too when the listings are unwired or
// unreadable: a suggestion list that cannot be built is not an error, it is a
// field without suggestions, which is what this screen has always been.
func (s *Server) listingNames(kind string) []string {
	if kind != listing.SectionKind || s.Listings == nil || s.Listings.Load == nil {
		return nil
	}
	set, err := s.Listings.Load()
	if err != nil || set == nil {
		return nil
	}
	return set.Names()
}

// siteOwn is what a new section of a kind says of this site instead of the
// sample: a booking section books a service there is, the one asked for or the
// first that the page has no times for yet.
func (s *Server) siteOwn(body any, kind, service string) map[string]string {
	setup := s.bookable()
	if kind != "booking" || setup == nil {
		return nil
	}
	svc, ok := setup.Service(service)
	if !ok {
		if svc, ok = setup.NextFor(public.BookedOn(body)); !ok {
			return nil
		}
	}
	return map[string]string{"service": svc.Name}
}

// bookable is how the site takes bookings, nil when it takes none.
func (s *Server) bookable() *booking.Setup {
	if s.Bookings == nil || s.Bookings.Setup == nil {
		return nil
	}
	setup, err := s.Bookings.Setup()
	if err != nil {
		return nil
	}
	return setup
}

// fieldChoice is one thing a field can say, and what it is called.
type fieldChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// choicesFor is what a field of a section can say, when it is one of the
// site's own few: the services there are to book. What it says now is among
// them whatever it is, so that opening a page changes nothing on it.
func (s *Server) choicesFor(kind, field, now string) []fieldChoice {
	if kind == "listing" && field == "name" && s.Desk != nil {
		return s.listsToShow(now)
	}
	setup := s.bookable()
	if kind != "booking" || field != "service" || setup == nil || len(setup.Services) == 0 {
		return nil
	}
	var out []fieldChoice
	if _, ok := setup.Service(now); !ok {
		says := "Choose a service"
		if now != "" {
			says = now + " (cannot be booked)"
		}
		out = append(out, fieldChoice{now, says})
	}
	for _, sv := range setup.Services {
		out = append(out, fieldChoice{sv.Name, sv.Title})
	}
	return out
}

// fieldView is one editable value plus what the screen needs to draw it.
//
// A thin wrapper rather than fields added to section.Editable, because "this
// value is the id of a picture and here is where to look at it" is a fact
// about this interface — the command line prints the id and is right to.
type fieldView struct {
	section.Editable
	// Media is the kind of stored file this field names: image, video, audio,
	// or empty for an ordinary value. See section.FileKind.
	Media string
	// Noun is Media with its article, because "choose a image" is what a
	// template produces when it puts a constant article beside a kind name.
	Noun string
	// Asset is the id the field currently holds, when it holds one, so the
	// form can show the picture instead of the hash of it.
	Asset string
	// Page and At say which section this field belongs to, because the picker
	// is a link and a link has to carry where it came from. Repeated on every
	// field rather than reached through $: inside a defined template $ is the
	// template's own argument, so a partial that reads it would see the field
	// and not the screen.
	Page string
	At   int
	// Suggest says this field offers the screen's datalist of listing names.
	Suggest bool
	// Icon says this field names an icon, and offers the set's names.
	Icon bool
	// Choices are all that the field can say, for one that is chosen.
	Choices []fieldChoice
	// NoService says the choice would be a service, and there is none yet.
	NoService bool
}

// viewsOf decorates the editable fields for the screen.
func viewsOf(fields []section.Editable, page string, at int, suggest bool) []fieldView {
	out := make([]fieldView, 0, len(fields))
	for _, f := range fields {
		v := fieldView{Editable: f, Page: page, At: at}
		if kind, isFile := section.FileKind(f.Path); isFile {
			v.Media = kind
			v.Noun = nounFor(kind)
			v.Asset = assetIDOf(f.Value)
		}
		// The listing section's name field is the one value on any section
		// that has to match something declared elsewhere. See listingNames.
		v.Suggest = suggest && f.Path == "name"
		v.Icon = f.Path == "icon" || strings.HasSuffix(f.Path, ".icon")
		out = append(out, v)
	}
	return out
}

// assetIDOf pulls the library id out of whatever a field holds.
//
// One answer, shared with the gates: a reader here that disagreed with the one
// deciding whether a licence has expired would show a preview for a picture
// nothing was checking, or check a picture this screen said was not there.
func assetIDOf(value string) string {
	id, ok := media.IDIn(value)
	if !ok {
		return ""
	}
	return id
}

// mediaName is the name the library knows a /media/ address by, or "" when
// it is not one of the library's or the library cannot be asked. A screen
// says "loop.webm" where it would otherwise print sixty-four hex digits.
func (s *Server) mediaName(addr string) string {
	id, isMedia := strings.CutPrefix(strings.TrimSpace(addr), "/media/")
	if !isMedia || s.Media == nil || s.Media.Library == nil {
		return ""
	}
	lib, err := s.Media.Library()
	if err != nil {
		return ""
	}
	f, err := lib.Stat(id) // Stat refuses anything that is not an id
	if err != nil {
		return ""
	}
	return f.Name
}
