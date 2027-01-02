// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
)

// A page says a thing once and shows it in several places.
//
// The address stands on the first page and under Visit, the sentence at the top
// is what a search engine shows, and the sentence on the opening hours says
// again what the table under Visit says. Whoever wrote such a thing once has
// said it. So what is only a copy follows what it was copied from for as long
// as nobody wrote anything else there, and one answer goes to every place that
// asks the same.

// asksHours is the sentence on the opening hours the site builder asks for, and
// hourRows the rows of the table it says again, by what each asks for and the
// days it is for (internal/feature/sitebuild.go).
const asksHours = "your opening hours, in a sentence"

var hourRows = []struct{ asks, days string }{
	{"weekday hours", "Monday to Friday"}, {"Saturday hours", "Saturday"}, {"Sunday hours", "Sunday"},
}

// hourAsk is one of them, and the days it is for.
type hourAsk struct {
	Asks string `json:"asks"`
	Days string `json:"days"`
}

// hoursAsked are the questions on the opening hours that wait anywhere in the
// site, to be asked as one.
func hoursAsked(pages map[string]any) []hourAsk {
	open := map[string]bool{}
	for _, body := range pages {
		for _, b := range section.Unfilled(body) {
			open[b.What] = true
		}
	}
	var out []hourAsk
	for _, r := range hourRows {
		if open[r.asks] {
			out = append(out, hourAsk{r.asks, r.days})
		}
	}
	return out
}

// oneAsk is a question by what it is asked as: the sentence and the days of the
// opening hours are one for one person, who fills them in together.
func (s *Server) oneAsk(what string) string {
	if s.Desk != nil {
		for _, r := range hourRows {
			if what == r.asks {
				return asksHours
			}
		}
	}
	return what
}

// shutWords are how people write that they are closed.
var shutWords = []string{"closed", "shut", "no", "-", "–", "—", "not open", "we are closed"}

// shutSaid are the answers with a day that is shut said as a table says it.
func shutSaid(answers map[string]string) map[string]string {
	out := maps.Clone(answers)
	for _, r := range hourRows {
		if slices.Contains(shutWords, strings.ToLower(strings.TrimRight(out[r.asks], "."))) {
			out[r.asks] = "Closed"
		}
	}
	return out
}

// hoursTable is the table the opening hours stand in: on which page, where in it
// each of the days is, and what it says as a sentence, "" while a day is still
// to be written.
type hoursTable struct {
	page, says string
	cells      map[string]string
}

// hoursIn is the first table of hours there is.
func hoursIn(pages map[string]any) hoursTable {
	for _, page := range slices.Sorted(maps.Keys(pages)) {
		m, _ := pages[page].(map[string]any)
		parts, _ := m[section.Field].([]any)
		for at, p := range parts {
			part, _ := p.(map[string]any)
			table, _ := part["table"].(map[string]any)
			rows, _ := table["rows"].([]any)
			hours, where := map[string]string{}, map[string]string{}
			for i, r := range rows {
				if cells := cellsOf(r); len(cells) == 2 {
					hours[cells[0]] = strings.TrimRight(strings.TrimSpace(cells[1]), ".")
					where[cells[0]] = fmt.Sprintf("%s.%d.table.rows.%d.cells.1", section.Field, at, i)
				}
			}
			var open, shut []string
			for _, r := range hourRows {
				says := hours[r.days]
				switch {
				case says == "" || len(section.Unfilled(says)) > 0:
				case isShut(says):
					shut = append(shut, r.days)
				default:
					open = append(open, r.days+" "+says)
				}
			}
			if len(open)+len(shut) != len(hourRows) {
				continue
			}
			var out []string
			if len(open) > 0 {
				out = append(out, "Open "+strings.Join(open, ", ")+".")
			}
			if len(shut) > 0 {
				out = append(out, "Closed on "+strings.Join(shut, " and ")+".")
			}
			return hoursTable{page, strings.Join(out, " "), where}
		}
	}
	return hoursTable{}
}

func isShut(says string) bool { return slices.Contains(shutWords, strings.ToLower(says)) }

// hoursSaid is the sentence on the opening hours that the table makes.
func hoursSaid(pages map[string]any) string { return hoursIn(pages).says }

// hoursRead is that sentence read again, as what it says of each of the days.
func hoursRead(says string) map[string]string {
	out := map[string]string{}
	open, shut, _ := strings.Cut(says, ". Closed on ")
	if only, all := strings.CutPrefix(says, "Closed on "); all {
		open, shut = "", only
	}
	for _, days := range strings.Split(strings.TrimSuffix(shut, "."), " and ") {
		if days != "" {
			out[days] = "Closed"
		}
	}
	open = strings.TrimSuffix(open, ".")
	for _, r := range slices.Backward(hourRows) {
		if at := strings.LastIndex(open, r.days+" "); at >= 0 {
			out[r.days] = strings.Trim(open[at+len(r.days):], " ,")
			open = open[:at]
		}
	}
	return out
}

// withHours are changes with the table of hours changed too, when somebody
// wrote other hours into the sentence that says them again. They are one fact,
// whichever of the two it is written in, and moved is whether the table went with
// it. What cannot be read as hours leaves the table as it is, and stays says so.
func withHours(before map[string]any, changes map[string]map[string]any) (out map[string]map[string]any, moved, stays bool) {
	table := hoursIn(before)
	if table.says == "" {
		return changes, false, false
	}
	now, wrote := maps.Clone(before), ""
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		now[name] = changes[name]
		for _, path := range whereSaid(before[name], table.says) {
			if says, _ := section.Get(changes[name], path); says != "" && says != table.says {
				wrote = says
			}
		}
	}
	// Somebody who wrote in both said what each is to be.
	if wrote == "" || hoursIn(now).says != table.says {
		return changes, false, false
	}
	page, hours := now[table.page], hoursRead(wrote)
	for days, path := range table.cells {
		had, _ := section.Get(page, path)
		says, told := hours[days]
		if had = strings.TrimRight(strings.TrimSpace(had), "."); !told || had == says || isShut(had) && isShut(says) {
			continue
		}
		next, err := section.Set(page, path, says)
		if err != nil {
			return changes, false, true
		}
		page = next
	}
	now[table.page] = page
	if hoursIn(now).says != wrote {
		return changes, false, true
	}
	out = maps.Clone(changes)
	out[table.page], _ = page.(map[string]any)
	return out, true, false
}

func cellsOf(row any) []string {
	m, _ := row.(map[string]any)
	list, _ := m["cells"].([]any)
	out := make([]string, len(list))
	for i, c := range list {
		out[i], _ = c.(string)
	}
	return out
}

// followed are a change and what goes with it: the description a search engine
// shows is the sentence at the top of the page until somebody writes another,
// and for one person the sentence on the opening hours is what the table says.
// more is whether anything went with it.
func (s *Server) followed(p principal, before map[string]any, changes map[string]map[string]any) (out map[string]map[string]any, more bool) {
	out = maps.Clone(changes)
	for name, next := range changes {
		if with := describedAnew(before[name], next); with != nil {
			out[name], more = with, true
		}
	}
	if s.Desk == nil {
		return out, more
	}
	now := maps.Clone(before)
	for name, next := range out {
		now[name] = next
	}
	was, says := hoursSaid(before), hoursSaid(now)
	if says == "" || says == was {
		return out, more
	}
	if was == "" {
		was = section.Mark(asksHours)
	}
	for name := range now {
		if s.mayEdit(p, name, now[name]) != "" {
			continue
		}
		if next, n := saidElsewhere(now[name], was, says); n > 0 {
			out[name], more = next, true
		}
	}
	return out, more
}

// describedAnew is a page whose description goes with the sentence it was
// copied from, nil for one that has nothing to follow.
func describedAnew(before any, next map[string]any) map[string]any {
	was, _ := section.Get(before, "description")
	now, has := section.Get(next, "description")
	if !has || now != was || was == "" {
		return nil
	}
	lead, _ := section.Get(before, "hero.lead")
	says, _ := section.Get(next, "hero.lead")
	// One that still asks for what the page says by now was written by nobody.
	waits := len(section.Unfilled(now)) > 0 && says != "" && len(section.Unfilled(says)) == 0
	if says == now || now != lead && !waits {
		return nil
	}
	with, err := section.Set(next, "description", says)
	if err != nil {
		return nil
	}
	return with
}

// isSaid is whether a value is something a reader reads, as an address is, and
// not where a button goes or how a part looks.
func isSaid(path string) bool {
	kind := kindOf(section.Editable{Path: path})
	return (kind == "words" || kind == "long") && !section.IsLook(path)
}

// saidElsewhere is a page with other words in every place that says exactly
// these, and in how many that was.
func saidElsewhere(body any, was, now string) (map[string]any, int) {
	n := 0
	page, _ := body.(map[string]any)
	for _, path := range whereSaid(body, was) {
		if next, err := section.Set(page, path, now); err == nil {
			page, n = next, n+1
		}
	}
	return page, n
}

// whereSaid are the places of a page that say exactly this.
func whereSaid(body any, says string) []string {
	var out []string
	add := func(path, value string) {
		if value == says && isSaid(path) {
			out = append(out, path)
		}
	}
	page, _ := body.(map[string]any)
	for _, k := range []string{"title", "description", "lead", "body"} {
		v, _ := page[k].(string)
		add(k, v)
	}
	hero, _ := page["hero"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(hero)) {
		v, _ := hero[k].(string)
		add("hero."+k, v)
	}
	parts, _ := page[section.Field].([]any)
	for i := range parts {
		kind, _ := section.KindAt(body, i)
		fields, _ := section.Fields(body, i)
		for _, f := range fields {
			add(fmt.Sprintf("%s.%d.%s.%s", section.Field, i, kind, f.Path), f.Value)
		}
	}
	return out
}

// also is where else the words stand that somebody changed in one place.
type also struct {
	Was string `json:"was"`
	Now string `json:"now"`
	// N is in how many places, and On the pages, as they are called.
	N  int      `json:"n"`
	On []string `json:"on"`
	// Table is the page with the table of hours, when it says other hours than
	// the sentence that was written, and Called what that page is called.
	Table  string `json:"table,omitempty"`
	Called string `json:"called,omitempty"`
}

// alsoSaid is what is offered after other words were written: to write them
// where the old ones stand too. Words of a letter or two stand in many places
// and mean something else in each.
func (s *Server) alsoSaid(p principal, here string, pages map[string]any, was, now string) *also {
	if s.Desk == nil || utf8.RuneCountInString(was) < 4 || now == "" || was == now || len(section.Unfilled(was)) > 0 {
		return nil
	}
	out := &also{Was: was, Now: now}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if n := len(whereSaid(pages[name], was)); n > 0 && s.mayEdit(p, name, pages[name]) == "" {
			out.N += n
			called := pageInWords(s, name)
			if name == here {
				called = "this page"
			}
			out.On = append(out.On, called)
		}
	}
	if out.N == 0 {
		return nil
	}
	return out
}

// pageInWords is what one person calls a page in a sentence.
func pageInWords(s *Server, name string) string {
	if name == "index" {
		return "the first page"
	}
	return "“" + s.called(name) + "”"
}

// writeAlike writes other words in every place that says exactly the old ones.
func (s *Server) writeAlike(p principal, pages map[string]any, was, now string, out changed) (map[string]map[string]any, changed, error) {
	if was == "" || now == "" || utf8.RuneCountInString(now) > maxTouched {
		return nil, out, errors.New("there is nothing to write there")
	}
	changes, n := map[string]map[string]any{}, 0
	for name, body := range pages {
		if s.mayEdit(p, name, body) != "" {
			continue
		}
		if next, k := saidElsewhere(body, was, now); k > 0 {
			changes[name], n = next, n+k
		}
	}
	if n == 0 {
		return nil, out, errors.New("the old words stand nowhere else any more")
	}
	out.Say, out.Redraw = "It says so everywhere now.", true
	out.called = calledChange("title", was, now) + " everywhere"
	return changes, out, nil
}

// inTwoWindows is what one person is told who changed a thing in two places at
// once: there is nobody else it could have been.
func inTwoWindows(err error, said string) string {
	var clash clashed
	switch {
	case errors.As(err, &clash):
		return "you changed this in another window too. Nothing is lost: choose which of the two stays"
	case errors.Is(err, errChangedMeanwhile):
		return "you changed this in another window too, and that was kept. Look at the page as it is now, and change it again if you still want to"
	}
	return said
}

// ---- What a part, a card and a box are called ------------------------------

// headingOf is what a part says over itself, "" for one that says nothing or
// waits to be told.
func headingOf(body any, at int, kind string) string {
	says, _ := section.Get(body, fmt.Sprintf("%s.%d.%s.title", section.Field, at, kind))
	if says = oneLine(says); says == "" || len(section.Unfilled(says)) > 0 {
		return ""
	}
	return plaintext.Clip(says, 60, "…")
}

// partCalled is what a part is called where something is said of it: for one
// person by its heading, which they wrote, and else by its kind.
func (s *Server) partCalled(body any, at int, kind string) string {
	if s.Desk != nil {
		if called := headingOf(body, at, kind); called != "" {
			return called
		}
	}
	return section.PlainOf(kind).Name
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// nameCells calls the boxes of a table by their row and their column: "The
// price of Country loaf" is found, and "Row 1, box 2" is counted out.
func (part *changePart) nameCells() {
	if part.Kind != "table" {
		return
	}
	var heads, rows []string
	put := func(list *[]string, n int, says string) {
		for len(*list) <= n {
			*list = append(*list, "")
		}
		(*list)[n] = says
	}
	at := func(f changeField) (what string, row, col int) {
		segs := strings.Split(f.Path, ".")
		if len(segs) < 5 {
			return "", 0, 0
		}
		row, _ = strconv.Atoi(segs[4])
		if len(segs) == 7 && segs[5] == "cells" {
			col, _ = strconv.Atoi(segs[6])
		}
		return segs[3], row, col
	}
	says := func(f changeField) string {
		return plaintext.Clip(oneLine(cmp.Or(blankOf(f.Value), f.Value)), 40, "…")
	}
	for _, f := range part.Fields {
		switch what, row, col := at(f); {
		case what == "columns":
			put(&heads, row, says(f))
		case what == "rows" && col == 0:
			put(&rows, row, says(f))
		}
	}
	for i := range part.Fields {
		f := &part.Fields[i]
		what, row, col := at(*f)
		if what != "rows" || f.Look || col >= len(heads) || row >= len(rows) || heads[col] == "" {
			continue
		}
		switch {
		case col == 0:
			f.Label, f.Named = fmt.Sprintf("%s in row %d", heads[0], row+1), true
		case rows[row] != "" && strings.Count(heads[col], " ") < 3:
			f.Label, f.Named = "The "+lowerFirst(heads[col])+" of "+rows[row], true
		case rows[row] != "":
			f.Label, f.Named = heads[col]+": "+rows[row], true
		}
	}
}

// lowerFirst is a heading within a sentence. VAT stays VAT.
func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if next, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsUpper(next) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

// ---- Pictures that were dropped ---------------------------------------------

// mostDropped is how many pictures go on a page in one go.
const mostDropped = 24

// asksPicture is how what is asked of a picture begins that came without a
// sentence on what is in it. It waits like everything else only the owner
// knows, and is asked before the page goes online.
const asksPicture = "what is in the picture “"

func askPicture(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune("[]“”\r\n", r) {
			return -1
		}
		return r
	}, name)
	return asksPicture + plaintext.Clip(oneLine(name), 40, "…") + "”"
}

// pictureSays are the words for a picture: what the library has, or for one
// person the question, when nobody has said yet.
func (s *Server) pictureSays(addr, alt string) string {
	if s.Desk == nil || alt != "" || addr == "" {
		return alt
	}
	lib, err := s.Media.Library()
	if err != nil {
		return alt
	}
	f, err := lib.Stat(assetIDOf(addr))
	if err != nil || f.Kind != media.Image {
		return alt
	}
	return section.Mark(askPicture(f.Name))
}

// withDropped is a page with a part that was added turned into the pictures
// somebody dropped there.
func (s *Server) withDropped(page map[string]any, at int, ids []string) (map[string]any, error) {
	if len(ids) > mostDropped {
		return nil, fmt.Errorf("that is more than %d pictures in one go. Drop fewer", mostDropped)
	}
	var items []any
	for _, id := range ids {
		addr, alt, err := s.libraryFile("/media/"+id, string(media.Image))
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"image": addr, "alt": s.pictureSays(addr, alt), "caption": ""})
	}
	list, _ := page[section.Field].([]any)
	part, _ := list[at].(map[string]any)
	part = maps.Clone(part)
	part["gallery"] = map[string]any{"title": "", "shape": "", "items": items}
	page, list = maps.Clone(page), slices.Clone(list)
	list[at] = part
	page[section.Field] = list
	return page, nil
}

// altOfFirst are the words for the first picture of a part.
func altOfFirst(page map[string]any, at int) string {
	says, _ := section.Get(page, fmt.Sprintf("%s.%d.gallery.items.0.alt", section.Field, at))
	return says
}

// ---- What is about the page and not on it ------------------------------------

// aboutPage is what one person says of a page that is not seen on it: whether
// search engines show it, and which form is at its foot.
type aboutPage struct {
	Hidden bool         `json:"hidden"`
	Form   string       `json:"form"`
	Forms  []formChoice `json:"forms,omitempty"`
}

func (s *Server) aboutPage(body any) *aboutPage {
	if s.Desk == nil {
		return nil
	}
	m, _ := body.(map[string]any)
	form, _ := m["form"].(string)
	return &aboutPage{Hidden: seo.NoIndex(body), Form: form, Forms: s.formChoices(body)}
}

// setAbout changes one of them.
func (s *Server) setAbout(body any, what, value string, out changed) (map[string]any, changed, error) {
	m, _ := body.(map[string]any)
	next := maps.Clone(m)
	out.Redraw = true
	switch what {
	case "hidden":
		if delete(next, seo.NoIndexField); value != "" {
			next[seo.NoIndexField] = true
			out.Say, out.called = "Search engines leave this page out.", "leave the page out of searches"
			return next, out, nil
		}
		out.Say, out.called = "Search engines may show this page.", "let searches show the page"
		return next, out, nil
	case "form":
		if delete(next, "form"); value == "" {
			out.Say, out.called = "The page has no form now.", "take the form away"
			return next, out, nil
		}
		for _, f := range s.formChoices(body) {
			if f.Name == value {
				next["form"] = value
				out.Say, out.called = "“"+f.Title+"” is at the foot of the page.", "add the form “"+f.Title+"”"
				return next, out, nil
			}
		}
		return nil, out, errors.New("that form is not there any more")
	}
	return nil, out, errors.New("that is not something to say of a page")
}
