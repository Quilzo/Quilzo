// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// Changing a page by touching it.
//
// Somebody who wants other words on their page knows one thing: which words.
// Every other way in here asks them to find those words again, in a form that
// describes the page. This screen shows the page, and what is touched is what
// is changed.
//
// It is one screen with two ways of looking at the same page. "On the page" is
// the page itself, drawn by the renderer readers get, with where each word came
// from (tmpl.RenderTraced). "As a list" is every word in a labelled box and
// every part with its buttons, in reading order: plain HTML, whole without a
// script, and the way that suits a screen reader, a switch, a voice or a very
// small window. Both send the same requests to the same handler, so neither can
// do less than the other. Whoever chose the list is given the list next time.
//
// Nothing here needs a model, and nothing is dragged that cannot be pressed.
// Every change is a save of the draft, made on the version of the page the
// person was looking at and joined with what others saved meanwhile, and Undo
// takes back the person's own last one whenever they come back (site/undo.go).

// changePart is a part of the page as this screen speaks of it.
type changePart struct {
	// N is its place on the page as drawn.
	N    int    `json:"n"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Called is its own heading, for one person, who knows it as that: "Come
	// and see us", and not "Picture and words". "" for one without.
	Called string `json:"called,omitempty"`
	// ID is its own name on the page that keeps it, "" while it has none.
	ID string `json:"id,omitempty"`
	// Shared is the reusable block it is kept in, and Uses on how many pages
	// that is shown.
	Shared string `json:"shared,omitempty"`
	Uses   int    `json:"uses,omitempty"`
	// From is the screen its content is kept on, when it is not the page's own.
	From string `json:"from,omitempty"`
	// Screen is what that one is called in the menu.
	Screen string `json:"screen,omitempty"`
	First  bool   `json:"first,omitempty"`
	Last   bool   `json:"last,omitempty"`
	// Entry is what one of its cards is called, List what they are kept under
	// and Cards how many there are.
	Entry string `json:"entry,omitempty"`
	List  string `json:"list,omitempty"`
	Cards int    `json:"cards,omitempty"`
	// Lines is the list of words each card of this kind has, and Columns how
	// many a table has.
	Lines   string `json:"lines,omitempty"`
	Columns int    `json:"columns,omitempty"`
	// CardNames and ColumnNames are what the list calls them: a number alone
	// says nothing of which one is meant. OnCard and OnColumn are the ones that
	// are chosen, counted from 0.
	CardNames []string `json:"-"`
	// Titles are the same without the number, "" for one that says nothing.
	Titles      []string `json:"titles,omitempty"`
	ColumnNames []string `json:"-"`
	OnCard      int      `json:"-"`
	// Turned is whether anything in the part changed place since the version
	// the screen had: a place in it is another card or line then.
	Turned bool `json:"turned,omitempty"`
	// Cut is whether the part has more boxes than are listed here.
	Cut      bool          `json:"cut,omitempty"`
	OnColumn int           `json:"-"`
	Fields   []changeField `json:"fields"`
}

// EntryLower is what one of its cards is called within a sentence.
func (p changePart) EntryLower() string { return strings.ToLower(p.Entry) }

// changeField is one value somebody can change.
type changeField struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	// Kind is how it is filled in: words, long, picture, file, icon, link, day
	// or number.
	Kind  string `json:"kind"`
	Value string `json:"value"`
	// Now is what the page shows while it is empty: a headline nobody wrote
	// is the page's name.
	Now string `json:"now,omitempty"`
	// Blank is what a value left to be filled in asks for. Only the owner knows
	// it, and it is asked for and never taken for words somebody wrote.
	Blank string `json:"-"`
	// Asks are the blanks inside words: the rest is written already.
	Asks []string `json:"-"`
	// Takes is what sort of file goes there, for a picture or another file.
	Takes string `json:"-"`
	// Look is one about how the part looks.
	Look bool `json:"look,omitempty"`
	// Card is which entry it is in, counted from 1, 0 for the part itself.
	Card int `json:"card,omitempty"`
	// Choices are all that it can say, for one that is chosen.
	Choices []fieldChoice `json:"choices,omitempty"`
	// AltPath is where the words this page has for a picture are.
	AltPath string `json:"alt,omitempty"`
	// Changed is a box that was refused because the page says something else
	// there by now, and Theirs what it says.
	Changed bool   `json:"-"`
	Theirs  string `json:"-"`
	// Wrong is why what is in the box could not be saved.
	Wrong string `json:"-"`
	// Named is whether the label says by itself which one it is.
	Named bool `json:"named,omitempty"`
	// Kept is one the page holds and does not show (keptboxes.go).
	Kept bool `json:"kept,omitempty"`
}

// Before and After are the label in two: which card it is in, which stands
// above its boxes already, and what it is.
func (f changeField) Before() string {
	if f.Card == 0 || f.Named {
		return ""
	}
	before, _, cut := strings.Cut(f.Label, ", ")
	if !cut {
		return ""
	}
	return before + ", "
}

func (f changeField) After() string { return sentenceCase(strings.TrimPrefix(f.Label, f.Before())) }

// ID is what the field's box is called on the list.
func (f changeField) ID() string { return "c-" + strings.ReplaceAll(f.Path, ".", "-") }

// Asset is the library's name for the picture the field holds.
func (f changeField) Asset() string { return assetIDOf(f.Value) }

// changeState is everything the screen says about a page.
type changeState struct {
	Page string `json:"page"`
	Base string `json:"base"`
	// Undo and Redo are what each would do, "" when there is nothing.
	Undo string        `json:"undo"`
	Redo string        `json:"redo"`
	Top  []changeField `json:"top"`
	// Parts are the page's parts as they are drawn.
	Parts []changePart `json:"parts"`
	// ReadOnly is for somebody who may look at the page and not change it.
	ReadOnly bool `json:"readonly,omitempty"`
	// Moved is where some places of the version the screen had are by now, for
	// those that are still there.
	Moved map[string]string `json:"moved,omitempty"`
	// Waits are the other pages that ask for what only the owner knows.
	Waits []waits `json:"waits,omitempty"`
	// Hours are the questions on the opening hours that wait, for one person,
	// who is asked them as one.
	Hours []hourAsk `json:"hours,omitempty"`
	// About is what one person says of the page that is not seen on it.
	About *aboutPage `json:"about,omitempty"`
	// Each is where a list is kept, on a page that stands for every thing in
	// it and says nothing of its own.
	Each *keptUnder `json:"each,omitempty"`
	// Lists is the same for what a page shows of a list beside its parts.
	Lists *keptUnder `json:"lists,omitempty"`
}

// keptUnder is the screen something is changed on, and what it is called.
type keptUnder struct {
	From   string `json:"from"`
	Screen string `json:"screen"`
}

// keptWords are words somebody typed in a part that is gone by now.
type keptWords struct{ Label, Value string }

// kindOf is how a value is filled in.
func kindOf(f section.Editable) string {
	last := f.Path[strings.LastIndexByte(f.Path, '.')+1:]
	if kind, isFile := section.FileKind(f.Path); isFile {
		if kind == string(media.Image) || kind == section.Backdrop {
			return "picture"
		}
		return "file"
	}
	switch {
	case last == "href" || strings.HasSuffix(last, "_href") || last == "link":
		return "link"
	case last == "icon":
		return "icon"
	case f.Number:
		return "number"
	case last == "date" || last == "published":
		// A box for a day shows nothing of a day written another way, and
		// would save that nothing over it.
		if f.Value == "" || reDay.MatchString(f.Value) {
			return "day"
		}
	// A box of one line drops the ends of lines, and would save it so.
	case f.Long || strings.ContainsAny(f.Value, "\r\n") || last == "body" || last == "lead" || last == "intro" || last == "a" || strings.Contains(f.Path, "paragraphs"):
		return "long"
	}
	return "words"
}

// reDay is a day as the box for one holds it.
var reDay = lazyre.New(`^\d{4}-\d\d-\d\d$`)

// reBlank is a value that is nothing but a blank: "[[your address]]".
var reBlank = lazyre.New(`^\s*\[\[([^\[\]]+)\]\]\s*$`)

func blankOf(value string) string {
	if m := reBlank.FindStringSubmatch(value); m != nil {
		return m[1]
	}
	return ""
}

// changeStateOf reads a page for the screen. pages is the whole draft at base.
func (s *Server) changeStateOf(p principal, name, base string, pages map[string]any) changeState {
	st := changeState{Page: name, Base: base, ReadOnly: s.mayEdit(p, name, pages[name]) != "", Parts: []changePart{}, Top: []changeField{}}
	body, _ := pages[name].(map[string]any)
	title, named := body["title"].(string)
	if hero, ok := body["hero"].(map[string]any); ok {
		if own, _ := hero["title"].(string); own == "" {
			st.Top = append(st.Top, changeField{Path: "hero.title", Label: "Headline", Kind: "words", Now: title})
		}
		var fields []section.Editable
		for k, v := range hero {
			if text, ok := v.(string); ok {
				fields = append(fields, section.Editable{Path: k, Value: text})
			}
		}
		slices.SortFunc(fields, func(a, b section.Editable) int { return strings.Compare(a.Path, b.Path) })
		section.ReadingOrder(fields)
		for _, f := range fields {
			label := section.FieldWords("hero", f.Path)
			if f.Path == "title" {
				if label = "Headline"; f.Value == "" {
					continue
				}
			}
			st.Top = append(st.Top, changeField{Path: "hero." + f.Path, Label: label, Kind: kindOf(f), Value: f.Value, Look: section.IsLook(f.Path)})
		}
	}
	// A page with no name is given one here, but for the one that shows the
	// entries of a list, which are called by their own.
	if named || s.Desk != nil && body["detail"] == nil {
		st.Top = append(st.Top, changeField{Path: "title", Label: "Name of the page, in its tab and in searches", Kind: "words", Value: title})
	}
	// A page brought in from elsewhere is one text.
	for _, k := range []string{"lead", "body", "description"} {
		if v, ok := body[k].(string); ok {
			st.Top = append(st.Top, changeField{Path: k, Label: section.FieldWords("page", k), Kind: "long", Value: v})
		}
	}
	if s.Desk != nil {
		st.Top = append(st.Top, s.keptBoxes(name, body, st.Top)...)
		if d, each := render.DetailOf(body); each {
			st.Each = s.listedUnder(d.Listing)
		}
		if name, _ := body["listings"].(string); name != "" {
			st.Lists = s.listedUnder(name)
		}
	}
	uses := site.BlockUses(pages)
	drawn := site.PartsOf(name, body, pages)
	for n, at := range drawn {
		kept := pages[at.Page]
		kind, _ := section.KindAt(kept, at.At)
		plain := section.PlainOf(kind)
		from, screen := s.shownFrom(kept, at.At, plain)
		part := changePart{N: n, Kind: kind, Name: plain.Name, From: from, Screen: screen, First: at.On == 0,
			Last: at.On == drawn[len(drawn)-1].On, Lines: section.LinesOf(kind), Fields: []changeField{}}
		if list, _ := kept.(map[string]any)[section.Field].([]any); at.At < len(list) {
			part.ID = section.IDOf(list[at.At])
		}
		if at.Page != name {
			part.Shared, part.Uses = at.Page, len(uses[at.Page])
		}
		for _, l := range section.Lists(kept, at.At) {
			if l != "columns" && (l == "items" || part.List == "") {
				part.List = l
			}
		}
		part.Entry = section.ListWords(kind, part.List)
		fields, _ := section.Fields(kept, at.At)
		part.Cut = section.FieldsCut(kept, at.At)
		section.ReadingOrder(fields)
		for _, f := range fields {
			c := changeField{Path: fmt.Sprintf("sections.%d.%s.%s", n, kind, f.Path), Label: section.FieldWords(kind, f.Path),
				Kind: kindOf(f), Value: f.Value, Look: section.IsLook(f.Path)}
			if segs := strings.Split(f.Path, "."); len(segs) > 1 && segs[0] == part.List {
				if i, err := strconv.Atoi(segs[1]); err == nil {
					c.Card = i + 1
					part.Cards = max(part.Cards, i+1)
				}
			}
			if strings.HasPrefix(f.Path, "columns.") {
				part.Columns = max(part.Columns, section.ColumnOf(f.Path)+1)
			}
			if sort, _ := section.FileKind(c.Path); sort == string(media.Image) {
				c.AltPath = c.Path[:strings.LastIndexByte(c.Path, '.')+1] + "alt"
			}
			if c.Choices = s.choicesFor(kind, f.Path, f.Value); kind == "listing" && len(c.Choices) > 0 {
				c.Label = "Which list it shows"
			}
			part.Fields = append(part.Fields, c)
			part.name(c, f.Path)
		}
		part.nameCells()
		if s.Desk != nil {
			part.Called = headingOf(kept, at.At, kind)
		}
		st.Parts = append(st.Parts, part)
	}
	asks := func(fields []changeField) {
		for i := range fields {
			f := &fields[i]
			if f.Blank = blankOf(f.Value); f.Blank == "" && !f.Look {
				for _, b := range section.Unfilled(f.Value) {
					f.Asks = append(f.Asks, b.What)
				}
			}
		}
	}
	asks(st.Top)
	for _, part := range st.Parts {
		asks(part.Fields)
	}
	back := s.whatCanGoBack(p, name, pages, changed{})
	st.Undo, st.Redo = back.Undo, back.Redo
	st.Waits = s.waitingElsewhere(p, name, pages)
	if s.Desk != nil {
		st.Hours, st.About = hoursAsked(pages), s.aboutPage(body)
	}
	return st
}

// name takes what a card or a column says for what it is called.
func (p *changePart) name(c changeField, path string) {
	called := func(list *[]string, n int, what string) {
		for len(*list) < n {
			*list = append(*list, fmt.Sprintf("%s %d", what, len(*list)+1))
		}
		says := strings.Join(strings.Fields(cmp.Or(blankOf(c.Value), c.Value)), " ")
		if on := &(*list)[n-1]; !strings.Contains(*on, ":") && says != "" {
			*on += ": " + plaintext.Clip(says, 40, "…")
			if what != "Column" {
				p.title(n, plaintext.Clip(says, 40, "…"))
			}
		}
	}
	switch {
	case c.Look:
	case strings.HasPrefix(path, "columns."):
		called(&p.ColumnNames, p.Columns, "Column")
	case c.Card > 0 && (c.Kind == "words" || c.Kind == "long"):
		called(&p.CardNames, c.Card, p.Entry)
	}
	for len(p.CardNames) < p.Cards {
		p.CardNames = append(p.CardNames, fmt.Sprintf("%s %d", p.Entry, len(p.CardNames)+1))
	}
}

func (p *changePart) title(n int, says string) {
	for len(p.Titles) < n {
		p.Titles = append(p.Titles, "")
	}
	p.Titles[n-1] = says
}

// waits is a page that asks for things only the owner knows, and how many.
type waits struct {
	Page string `json:"page"`
	N    int    `json:"n"`
	// Called is the page in words, for one person.
	Called string `json:"called,omitempty"`
}

// waitingElsewhere are the other pages the site still waits for: it is
// published as a whole. Those somebody may not change are not told of.
func (s *Server) waitingElsewhere(p principal, name string, pages map[string]any) []waits {
	here := shownOn(name, pages)
	var out []waits
	// One answer goes to every page for one person, so what this page asks for
	// is not counted again.
	asked, called := map[string]bool{}, func(string) string { return "" }
	if s.Desk != nil {
		called = s.called
		for _, page := range here {
			for _, b := range section.Unfilled(pages[page]) {
				asked[s.oneAsk(b.What)] = true
			}
		}
	}
	names := slices.Sorted(maps.Keys(pages))
	if s.Desk != nil && pages["index"] != nil {
		// The first page first, and each thing counted where it comes first.
		names = append([]string{"index"}, slices.DeleteFunc(names, func(n string) bool { return n == "index" })...)
	}
	for _, page := range names {
		if slices.Contains(here, page) {
			continue
		}
		asks := map[string]bool{}
		for _, b := range section.Unfilled(pages[page]) {
			if what := s.oneAsk(b.What); !asked[what] {
				asks[what] = true
			}
		}
		if len(asks) > 0 && s.allows(p, auth.ActEditDraft, pageResource(page)) {
			out = append(out, waits{page, len(asks), called(page)})
			if s.Desk != nil {
				maps.Copy(asked, asks)
			}
		}
	}
	return out
}

// sinceDrawn says of a page drawn again what is in another place than on the
// version the screen had, then: parts that were rearranged within, and where
// the places it asks about are. Read through each version between, as
// placeSince does.
func (s *Server) sinceDrawn(st *changeState, then string, pages map[string]any, ask []string) {
	if then == "" || then == st.Base {
		return
	}
	was, err := site.PagesAt(s.Store, then)
	versions := site.Since(s.Store, then, st.Base)
	listOf := func(pages map[string]any, page string) []any {
		m, _ := pages[page].(map[string]any)
		list, _ := m[section.Field].([]any)
		return list
	}
	// kept is, by the page that keeps it, where each part was.
	kept, first := map[string][]int{}, was
	on := shownOn(st.Page, pages)
	if err == nil && versions != nil {
		for _, page := range on {
			for i := range listOf(was, page) {
				kept[page] = append(kept[page], i)
			}
		}
		for i, v := range versions {
			now := pages
			if i < len(versions)-1 {
				if now, err = site.PagesAt(s.Store, v); err != nil {
					break
				}
			}
			for _, page := range on {
				at := collab.Kept(listOf(was, page), listOf(now, page))
				for n, j := range at {
					if j >= 0 {
						at[n] = kept[page][j]
					}
				}
				kept[page] = at
			}
			was = now
		}
	}
	had := site.PartsOf(st.Page, first[st.Page], first)
	for n, at := range site.PartsOf(st.Page, pages[st.Page], pages) {
		if n >= len(st.Parts) {
			break
		}
		part := &st.Parts[n]
		j := -1
		if k := kept[at.Page]; err == nil && at.At < len(k) {
			j = k[at.At]
		}
		part.Turned = j < 0 || part.ID == "" && (n >= len(had) || had[n].Page != at.Page || had[n].At != j)
	}
	for i, path := range ask {
		if now, _, err := s.placeSince(st.Page, then, st.Base, path, pages); err == nil && i < 20 {
			if st.Moved == nil {
				st.Moved = map[string]string{}
			}
			st.Moved[path] = now
		}
	}
}

// changeMeta is the state as the page drawn for touching carries it, so what
// the screen knows and what it shows are of one version and arrive together.
func changeMeta(st changeState) string {
	b, err := json.Marshal(st)
	if err != nil {
		return ""
	}
	var meta strings.Builder
	meta.WriteString(`<meta name="quilzo-change" content="`)
	template.HTMLEscape(&meta, b)
	meta.WriteString(`">`)
	return meta.String()
}

// changeViewCookie remembers whether somebody uses the list. It says nothing
// about them and is for this screen alone.
const changeViewCookie = "quilzo_change"

func (s *Server) handleChange(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		s.changeAct(w, r, p)
		return
	}
	// For somebody who may change some page: the menu offers it to nobody else.
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	base, pages, mine, err := s.draftFor(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	if q.Has("pictures") {
		s.changePictures(w, r, p)
		return
	}
	if q.Has("icons") {
		s.changeIcons(w)
		return
	}
	names := slices.Sorted(maps.Keys(mine))
	name := q.Get("page")
	if name == "" {
		name = "index"
		if _, ok := mine[name]; !ok && len(names) > 0 {
			name = names[0]
		}
	}
	if _, ok := mine[name]; !ok && len(names) > 0 {
		http.NotFound(w, r)
		return
	}
	list := false
	if c, err := r.Cookie(changeViewCookie); err == nil {
		list = c.Value == "list"
	}
	if v := q.Get("view"); v == "list" || v == "page" {
		list = v == "list"
		http.SetCookie(w, &http.Cookie{Name: changeViewCookie, Value: v, Path: "/change", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || s.behindTLSProxy()})
	}
	s.renderChange(w, r, p, name, base, names, pages, list, nil, q.Get("e"), nil)
}

// renderChange draws the screen. typed is a form that was refused: what
// somebody wrote in it is in its boxes again, and beside each what the page
// says there by now when that is something else.
//
// why is what was refused, nil for nothing: the box it is about says so too.
func (s *Server) renderChange(w http.ResponseWriter, r *http.Request, p principal, name, base string, names []string, pages map[string]any, list bool, typed url.Values, problem string, why error) {
	data := map[string]any{"Title": "Change a page", "Principal": p, "Nav": "change", "Pages": names, "Page": name, "List": list, "Stands": standForEach(pages),
		"Message": r.URL.Query().Get("m"), "Error": problem, "Script": "/change.js", "Assist": s.Assist != nil, "Blocks": s.reusable(p, name, pages), "Press": rand.Text()}
	if len(names) > 0 {
		st := s.changeStateOf(p, name, base, pages)
		wrote, left := s.wroteIn(name, pages, typed)
		var bad refusedBox
		errors.As(why, &bad)
		put := func(fields []changeField) {
			for i := range fields {
				if v, ok := wrote[fields[i].Path]; ok {
					fields[i].Value, fields[i].Blank, fields[i].Changed, fields[i].Theirs = v.Value, "", v.Changed, v.Theirs
					if bad.path != "" && v.Path == bad.path {
						fields[i].Wrong = sentenceCase(bad.err.Error()) + "."
						data["WrongID"] = fields[i].ID()
					}
				}
			}
		}
		put(st.Top)
		for _, part := range st.Parts {
			put(part.Fields)
		}
		data["Left"] = left
		chosenBeside(st.Parts, r.URL.Query().Get("on"))
		files, more := map[string][]changePicture{}, map[string]int{}
		take := func(fields []changeField) {
			for i, f := range fields {
				if f.Kind != "picture" && f.Kind != "file" {
					continue
				}
				kind, _ := section.FileKind(f.Path)
				if kind == section.Backdrop {
					kind = string(media.Image)
				}
				// Chosen by what is in them, which is also what somebody hears.
				if fields[i].Takes = kind; list && files[kind] == nil {
					files[kind], more[kind], _ = s.filesFor(kind, "", 200)
				}
			}
		}
		take(st.Top)
		for _, part := range st.Parts {
			take(part.Fields)
		}
		data["Files"], data["More"] = files, more
		data["State"], data["Kinds"] = st, s.partKinds()
		if list {
			data["Icons"] = drawings()
		}
	}
	if len(names) > 0 && s.allows(p, auth.ActPublish, "/") {
		staged, _ := s.stagedFirst(base)
		data["MayPublish"], data["PublishNow"] = true, staged == "" && !s.approvalFor(p, base).Configured
	}
	if problem != "" && typed != nil {
		// Given to render and not written here: what is written before it has no
		// policy for the scripts this page needs, and leaving it asked nobody.
		data["Status"] = http.StatusConflict
	}
	s.render(w, r, "change.html", data)
}

// chosenBeside is the card or the column that was moved, so that the same
// button pressed again moves the same one: "2.card.1" is the second card of the
// third part.
func chosenBeside(parts []changePart, on string) {
	var n, i int
	var what string
	if _, err := fmt.Sscanf(strings.ReplaceAll(on, ".", " "), "%d %s %d", &n, &what, &i); err != nil || n < 0 || n >= len(parts) || i < 0 {
		return
	}
	if p := &parts[n]; what == "card" {
		p.OnCard = max(0, min(i, p.Cards-1))
	} else {
		p.OnColumn = max(0, min(i, p.Columns-1))
	}
}

// refusedBox is a box of the list that could not be saved as it is, by its path
// on the page as it was drawn.
type refusedBox struct {
	path, label string
	err         error
}

func (b refusedBox) Error() string { return fmt.Sprintf("“%s”: %v", b.label, b.err) }
func (b refusedBox) Unwrap() error { return b.err }

// wroteIn are the boxes of a refused form that say something else than the
// page did when the form was drawn, by where each is on the page now, and the
// words whose place is gone.
func (s *Server) wroteIn(name string, pages map[string]any, typed url.Values) (map[string]changeField, []keptWords) {
	wrote, left := map[string]changeField{}, []keptWords(nil)
	if typed == nil {
		return wrote, nil
	}
	then := pages
	if at := typed.Get("base"); at != "" {
		if had, err := site.PagesAt(s.Store, at); err == nil {
			then = had
		}
	}
	for _, key := range slices.Sorted(maps.Keys(typed)) {
		path, isBox := strings.CutPrefix(key, "v.")
		if !isBox {
			continue
		}
		value := formText(typed.Get(key))
		at, err := spotAt(name, then, path)
		if err != nil {
			continue
		}
		was, had := s.valueOn(at.part.Page, then[at.part.Page], at.path)
		if value == formText(was) || value == "" && (!had || blankOf(was) != "") {
			continue
		}
		now, err := movedTo(name, then, pages, path)
		if err == nil {
			at, err = spotAt(name, pages, now)
		}
		if err != nil {
			left = append(left, keptWords{section.FieldWords(at.where.Kind, at.where.Field), value})
			continue
		}
		says, _ := s.valueOn(at.part.Page, pages[at.part.Page], at.path)
		wrote[now] = changeField{Path: path, Value: value, Changed: says != was && says != value, Theirs: says}
	}
	return wrote, left
}

// reusable are the blocks somebody can put on a page: those they may read.
func (s *Server) reusable(p principal, name string, pages map[string]any) []string {
	var out []string
	for b := range site.BlockUses(pages) {
		if s.mayReuse(p, name, b, pages) == nil {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return out
}

// mayReuse is why a part kept on another page cannot be put on this one. It
// would show there, so somebody who may not read it may not put it there.
func (s *Server) mayReuse(p principal, name, block string, pages map[string]any) error {
	if !s.allows(p, auth.ActView, pageResource(block)) {
		return fmt.Errorf("you may not read “%s”, so you cannot put it on a page", block)
	}
	return site.CanReuse(name, block, pages)
}

// hiddenReuse is why a page may not be saved as it would be: it shows a part
// kept on a page this person may not read, and did not before.
func (s *Server) hiddenReuse(p principal, name string, body any) string {
	was, _ := s.pageFieldsAt(site.RefDraft, name)
	b := site.NewlyShown(was, body, func(b string) bool { return s.allows(p, auth.ActView, pageResource(b)) })
	if b == "" {
		return ""
	}
	return fmt.Sprintf("it would show “%s”, which you may not read", b)
}

// changed is what a change answers the screen with.
type changed struct {
	Say string `json:"say,omitempty"`
	// Error is why nothing was changed, in words for the person, and Kept what
	// they had typed, so it is not lost with the refusal.
	Error string `json:"error,omitempty"`
	Kept  string `json:"kept,omitempty"`
	// Clash is "changed" when the page says something else by now in the place
	// that was written in, which Theirs has, and "gone" when the place is.
	Clash  string `json:"clash,omitempty"`
	Theirs string `json:"theirs,omitempty"`
	// Gone is whether the line that was written in went with its last word.
	Gone bool `json:"gone,omitempty"`
	// From is the version this was made on, and Path where the words went on it.
	From string `json:"from,omitempty"`
	Path string `json:"path,omitempty"`
	// Now is the value as it was saved, which can be written otherwise than it
	// was sent.
	Now  string `json:"now,omitempty"`
	Base string `json:"base,omitempty"`
	// Redraw is whether the page has to be drawn again: anything but other
	// words where words were, or somebody else's change joined to this one.
	Redraw bool   `json:"redraw"`
	Undo   string `json:"undo"`
	Redo   string `json:"redo"`
	// At is the part to go to afterwards, -1 for none.
	At   int    `json:"at"`
	Page string `json:"page,omitempty"`
	// Loose are sentences that lost a part of themselves to what was left out,
	// for somebody to look at.
	Loose []looseEnd `json:"loose,omitempty"`
	// Also is where else the old words stand, and Asks the question to go to.
	Also *also  `json:"also,omitempty"`
	Asks string `json:"asks,omitempty"`
	// Filled is for an answer that came when it was given already.
	Filled bool `json:"filled,omitempty"`
	// called is what the change is called on Undo and in the history, when
	// that is more than what was done, and on the card or column that was moved,
	// as chosenBeside reads it.
	called, on string
}

// looseEnd is section.Loose on a page as it is drawn.
type looseEnd struct {
	Path string `json:"path"`
	Says string `json:"says"`
	More bool   `json:"more,omitempty"`
}

// errPageGone is for a page that is not there to change.
var errPageGone = errors.New("that page was taken away while it was open here")

// clashed is a change to words that are not what the person saw any more.
type clashed struct{ theirs string }

func (clashed) Error() string {
	return "somebody changed this while you had it open. Nothing of yours or theirs is lost: choose which of the two stays"
}

// maxTouched is the longest a value typed on the page may be. A page is read
// by people: a book goes in as one, through Import.
const maxTouched = 20000

// changeAct does one thing to a page and saves it.
func (s *Server) changeAct(w http.ResponseWriter, r *http.Request, p principal) {
	asked := r.Header.Get("X-Quilzo-Change") != ""
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("page"))
	if !s.can(w, r, p, auth.ActEditDraft, pageResource(name)) {
		return
	}
	out, err := s.change(p, name, r.PostForm)
	if err != nil {
		said := s.fault(err)
		if s.Desk != nil {
			said = inTwoWindows(err, said)
		}
		out = changed{Error: strings.TrimSuffix(sentenceCase(said), ".") + ".", At: -1}
		out.Filled = errors.Is(err, errFilled)
		// The page is not as it was drawn, or the change would have been made:
		// it is drawn again, from the version that says so.
		if head := s.Store.GetRef(site.RefDraft); head != "" && head != r.PostForm.Get("base") {
			out.Base, out.Redraw = head, true
		}
		var clash clashed
		switch words := r.PostForm.Get("do") == "words"; {
		case !words:
		case errors.As(err, &clash):
			out.Clash, out.Theirs, out.Kept = "changed", clash.theirs, r.PostForm.Get("value")
		case errors.Is(err, errPartGone), errors.Is(err, errPageGone):
			out.Clash, out.Kept = "gone", r.PostForm.Get("value")
		default:
			out.Kept = r.PostForm.Get("value")
		}
	}
	gone, elsewhere := errors.Is(err, errPageGone), " Choose another one, or make it again under Pages."
	if gone {
		// There is no page to draw again, and what was written stays beside
		// the one that is still to be seen.
		out.Redraw, out.Undo = false, s.whatCanGoBack(p, name, nil, changed{}).Undo
		if out.Undo != "" {
			out.Error += " Undo puts it back."
		} else {
			out.Error += elsewhere
		}
	}
	if !asked && err != nil {
		if base, pages, mine, derr := s.draftFor(p); derr == nil {
			if gone && wroteAny(r.PostForm) {
				// What was written is nowhere else, so the page is drawn once
				// more as it was, with it.
				if then, terr := site.PagesAt(s.Store, r.PostForm.Get("base")); terr == nil && then[name] != nil {
					pages, mine = maps.Clone(pages), maps.Clone(mine)
					pages[name], mine[name] = then[name], then[name]
				}
			}
			if mine[name] != nil {
				s.renderChange(w, r, p, name, base, slices.Sorted(maps.Keys(mine)), pages, true, r.PostForm, out.Error, err)
				return
			}
		}
	}
	if err == nil && s.Desk != nil && r.PostForm.Get("do") == "undo" && r.PostForm.Get("menu") != "" {
		// It was in one before it was taken away (putBackOffers). One press
		// after another: two that came at once put it in twice.
		s.Desk.making.Lock()
		pages := site.PagesOf(s.Store, site.RefDraft)
		if s.isInMenu(name) || s.inMenu(p, name, cmp.Or(titleOf(pages[name]), wordsOf(name)), pages) == nil {
			out.Say += " It is in the menu again."
		} else {
			out.Say += " It is in no menu. Put it in yourself, under Links at the top."
		}
		s.Desk.making.Unlock()
	}
	if !asked {
		to := url.Values{"page": {firstNonEmpty(out.Page, name)}}
		if gone {
			// On the first page, whose Undo is about that one.
			to.Del("page")
			out.Error = sentenceCase(errPageGone.Error()) + "." + elsewhere
		}
		if out.Error != "" {
			to.Set("e", out.Error)
		} else {
			to.Set("m", out.Say)
			if out.on != "" {
				to.Set("on", out.on)
			}
		}
		u := "/change?" + to.Encode()
		if out.At >= 0 {
			u += "#part-" + strconv.Itoa(out.At+1)
		}
		http.Redirect(w, r, u, http.StatusSeeOther)
		return
	}
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	writeJSON(w, out)
}

// wroteAny is whether a form has any of the boxes of the list.
func wroteAny(form url.Values) bool {
	for k := range form {
		if strings.HasPrefix(k, "v.") {
			return true
		}
	}
	return false
}

// touched is where on the draft something touched is kept.
type touched struct {
	part  site.Part
	n     int    // its place as drawn, -1 above the parts
	path  string // the path on the page that keeps it
	where section.Spot
}

// spotAt reads where something is, from its path on the page as drawn.
func spotAt(name string, pages map[string]any, path string) (touched, error) {
	at := touched{part: site.Part{Page: name}, n: -1, path: path}
	if rest, ok := strings.CutPrefix(path, section.Field+"."); ok {
		num, tail, _ := strings.Cut(rest, ".")
		n, err := strconv.Atoi(num)
		drawn := site.PartsOf(name, pages[name], pages)
		if err != nil || n < 0 || n >= len(drawn) {
			return at, errPartGone
		}
		at.n, at.part = n, drawn[n]
		at.path = fmt.Sprintf("%s.%d", section.Field, at.part.At)
		if tail == "" {
			return at, nil
		}
		at.path += "." + tail
	}
	var err error
	at.where, err = section.Find(pages[at.part.Page], at.path)
	return at, err
}

// errFilled is for an answer to what is asked nowhere any more.
var errFilled = errors.New("that is filled in already. This is how the page stands now")

var errPartGone = errors.New("that part of the page is not there any more. This is how the page stands now")

// placeSince is where something on the page as it was drawn at one version is
// at a later one, through each version between: one thing was done from one to
// the next, and what became of a place is plain. was is what stood there.
func (s *Server) placeSince(name, drawn, read, path string, pages map[string]any) (now string, was string, _ error) {
	then, err := site.PagesAt(s.Store, drawn)
	if err != nil {
		return "", "", errPartGone
	}
	if at, err := spotAt(name, then, path); err == nil {
		was, _ = section.Get(then[at.part.Page], at.path)
	}
	between := site.Since(s.Store, drawn, read)
	ids, err := site.PageIDsAt(s.Store, drawn)
	if err != nil {
		return "", "", errPartGone
	}
	for i, v := range between {
		next, err := site.PageIDsAt(s.Store, v)
		if err != nil {
			return "", "", errPartGone
		}
		if maps.Equal(ids, next) || i == len(between)-1 {
			continue
		}
		step, err := site.PagesAt(s.Store, v)
		if err != nil {
			return "", "", errPartGone
		}
		if path, err = movedTo(name, then, step, path); err != nil {
			return "", "", err
		}
		then, ids = step, next
	}
	path, err = movedTo(name, then, pages, path)
	return path, was, err
}

// movedTo is where something on the page as it was drawn is on a later version
// of it: somebody else may have put a part above it, or moved the card it is in.
func movedTo(name string, then, pages map[string]any, path string) (string, error) {
	if !strings.HasPrefix(path, section.Field+".") {
		return path, nil
	}
	at, err := spotAt(name, then, path)
	if err != nil {
		return "", errPartGone
	}
	in, ok := collab.Where(then[at.part.Page], pages[at.part.Page], strings.Split(at.path, "."))
	if !ok {
		return "", errPartGone
	}
	on := in[1]
	if at.part.Page != name {
		reuse, ok := collab.Where(then[name], pages[name], []string{section.Field, strconv.Itoa(at.part.On)})
		if !ok {
			return "", errPartGone
		}
		on = reuse[1]
	}
	n := slices.IndexFunc(site.PartsOf(name, pages[name], pages), func(p site.Part) bool {
		return p.Page == at.part.Page && strconv.Itoa(p.At) == in[1] && strconv.Itoa(p.On) == on
	})
	if n < 0 {
		return "", errPartGone
	}
	in[1] = strconv.Itoa(n)
	return strings.Join(in, "."), nil
}

// rePress is the mark a press carries, so that one sent twice is done once.
var rePress = lazyre.New(`^[A-Za-z0-9-]{8,64}$`)

// pressOf is a request's mark, "" for one without. It stands for the request
// as a whole: the same form filled in otherwise is another change.
func pressOf(form url.Values) string {
	if !rePress.MatchString(form.Get("press")) {
		return ""
	}
	sum := sha256.Sum256([]byte(form.Encode()))
	return hex.EncodeToString(sum[:16])
}

// pressed reads a button of the list. The list is one form, so that whichever
// button is pressed everything typed goes with it, and each button says in its
// own value what it is to be done to: "up@sections.2", "card-up@sections.2",
// "line@sections.2.pricing.items.0.features" for one more line,
// "add@sections.2@quote" or "add@@=hours" (above every part) for a part kept to use again.
func pressed(form url.Values) url.Values {
	do, rest, ofList := strings.Cut(form.Get("do"), "@")
	if !ofList {
		return form
	}
	out := maps.Clone(form)
	path, what, _ := strings.Cut(rest, "@")
	out.Set("do", do)
	out.Set("path", path)
	switch {
	case do == "add":
		if block, kept := strings.CutPrefix(what, "="); kept {
			out.Set("block", block)
		} else {
			out.Set("kind", what)
		}
	case strings.HasPrefix(do, "card-"):
		out.Set("card", form.Get("card."+strings.TrimPrefix(path, section.Field+".")))
	case strings.HasPrefix(do, "column-"):
		out.Set("do", strings.TrimPrefix(do, "column-"))
		out.Set("of", "column")
		out.Set("path", form.Get("column."+strings.TrimPrefix(path, section.Field+".")))
	case do == "line":
		// About a card, which is on the page that keeps it.
	default:
		out.Set("whole", "1")
	}
	return out
}

// change does what a request asks to a page and saves the draft.
func (s *Server) change(p principal, name string, form url.Values) (changed, error) {
	out := changed{At: -1, Page: name}
	once := pressOf(form)
	form = pressed(form)
	do := form.Get("do")
	typed := wroteAny(form)
	if do == "undo" || do == "redo" || do == "go" {
		// Words typed and not saved are the last thing somebody did, so they
		// are saved, and are what Undo takes back.
		if typed {
			first := maps.Clone(form)
			first.Set("do", "fields")
			first.Del("path")
			saved, err := s.change(p, name, first)
			if do == "undo" && errors.Is(err, errPageGone) {
				// That the page was taken away is the last thing that was done.
				// It is there again, with what was typed on it.
				back, berr := s.changeBack(p, name, once, false)
				if berr != nil {
					return out, err
				}
				if saved, err = s.change(p, name, first); err == nil {
					saved.Say = back.Say
				}
				return saved, err
			}
			if err != nil {
				return out, err
			}
			if out = saved; do == "redo" && saved.Say == savedWords {
				out.Say = "What you typed is saved. After that there is nothing to put back."
				return out, nil
			}
		}
		if do == "go" {
			out.Page, out.At = form.Get("go"), -1
			if out.Say != savedWords {
				out.Say = ""
			}
			return out, nil
		}
		return s.changeBack(p, name, once, do == "redo")
	}
	// Made on the version the person was looking at: a place on it is a place
	// on no other. What was saved since is joined when this is saved.
	read := form.Get("base")
	if read == "" {
		read = s.Store.GetRef(site.RefDraft)
		if read == "" {
			read = s.Store.GetRef(site.RefLive)
		}
	}
	pages, err := site.PagesAt(s.Store, read)
	if err != nil {
		return out, errPartGone
	}
	if _, ok := pages[name]; !ok {
		return out, errPageGone
	}
	at := touched{part: site.Part{Page: name}, n: -1}
	path := form.Get("path")
	if card, of := strings.CutPrefix(do, "card-"); of {
		// The list has one form for a part and its cards: which card is chosen
		// beside the button.
		do, path = card, form.Get("card")
	}
	whole := form.Get("whole") != "" && path == form.Get("path")
	out.From = read
	// The page may have been drawn before the version this is made on: the
	// screen saves again before the page it shows has come back.
	if drawn := form.Get("drawn"); drawn != "" && drawn != read {
		var stood string
		if path, stood, err = s.placeSince(name, drawn, read, path, pages); err != nil {
			return out, err
		}
		// A box the screen did not list says nothing of what it showed: that is
		// read from the page it was drawn as.
		if _, says := form["was"]; !says && do == "words" {
			form = maps.Clone(form)
			form.Set("was", formText(stood))
		}
		if do == "to" && strings.Count(path, ".") == 1 {
			to, _, err := s.placeSince(name, drawn, read, section.Field+"."+form.Get("to"), pages)
			if err != nil {
				return out, err
			}
			form = maps.Clone(form)
			form.Set("to", strings.TrimPrefix(to, section.Field+"."))
		}
	}
	if path != "" {
		if at, err = spotAt(name, pages, path); err != nil {
			return out, err
		}
	}
	// A box says what it showed when somebody began to write in it. When that
	// is not what is there, they would write over words they never saw.
	if seen, says := form["was"]; says && (do == "words" || do == "picture") {
		if now, _ := s.valueOn(at.part.Page, pages[at.part.Page], at.path); formText(seen[0]) != formText(now) {
			return out, clashed{now}
		}
	}
	// A card is moved on the page that keeps it, and a whole part on the page
	// it is seen on: a shared part taken off this page stays on the others.
	whole = whole || at.where.List == ""
	target := at.part.Page
	if whole && do != "words" && do != "picture" {
		target = name
	}
	// What was typed in the boxes goes with whatever button is pressed.
	changes, was, emptied := map[string]map[string]any{}, pages, map[string][]string{}
	if typed {
		if changes, emptied, out.called, err = s.setFields(name, pages, form); err != nil {
			return out, err
		}
		if len(changes) > 0 {
			pages = maps.Clone(pages)
			for kept, with := range changes {
				pages[kept] = with
			}
		}
		// The words are a step of their own, so that Undo takes back what was
		// pressed last and leaves what was written before it.
		if len(changes) > 0 && do != "fields" {
			first := once
			if first != "" {
				first += "-words"
			}
			words, err := s.saveChange(p, name, "", read, "fields", first, was, changes, changed{At: -1, Page: name, called: out.called})
			if err != nil {
				return out, err
			}
			now, err := site.PagesAt(s.Store, words.Base)
			if err != nil {
				return out, errPartGone
			}
			// What the button is about is found among the lines that are left.
			if path != "" && at.path != "" {
				if path, err = pastEmptied(path, at, emptied); err != nil {
					words.Say, words.Redraw, words.At = err.Error(), true, at.n
					return words, nil
				}
				if at, err = spotAt(name, now, path); err != nil {
					return out, err
				}
			}
			read, pages, was = words.Base, now, now
			changes, out.called = map[string]map[string]any{}, ""
		}
	}
	body := pages[target]
	var next map[string]any
	title := func(n int) string {
		if n < 0 || at.n < 0 {
			return "part"
		}
		kind, _ := section.KindAt(pages[at.part.Page], at.part.At)
		return s.partCalled(pages[at.part.Page], at.part.At, kind)
	}
	// What it is done to, when that is less than a part: a card, a line in one,
	// or a column of a table.
	of, entry := form.Get("of"), strings.ToLower(section.ListWords(at.where.Kind, at.where.List))
	if of == "line" || of == "column" {
		entry = of
	}
	smaller := func() (map[string]any, error) {
		switch {
		case of == "line":
			return section.EditLine(body, at.path, do)
		case of == "column":
			return section.EditColumn(body, at.path, do)
		case do == "copy":
			return section.CopyItem(body, at.part.At, at.where.List, at.where.Item)
		case do == "remove":
			return section.RemoveItem(body, at.part.At, at.where.List, at.where.Item)
		}
		return section.MoveItem(body, at.part.At, at.where.List, at.where.Item, map[bool]int{true: -1, false: 1}[do == "up"])
	}
	// Left and right are the reader's, and a page can be written from either.
	way := " " + do
	if of == "column" {
		way = ""
	}
	on := -1 // where the part is in the page's list afterwards, when it moved
	out.Redraw, out.At = true, at.n
	switch do {
	case "fields":
		// Every box of the list: what differs is changed.
		if len(changes) == 0 {
			out.Say, out.Base = "Nothing was different, so nothing was saved.", read
			return s.whatCanGoBack(p, name, pages, out), nil
		}
		out.Say = savedWords
		return s.saveChange(p, name, "", read, do, once, was, changes, out)
	case "fill":
		if site.Pressed(s.Store, p.Name, once) == "" && !s.stillAsked(name, read, answersOf(form)) {
			return out, errFilled
		}
		if changes, out, err = s.fillIn(p, name, pages, answersOf(form), out); err != nil {
			return out, err
		}
		return s.saveChange(p, name, "", read, do, once, was, changes, out)
	case "alike":
		if s.Desk == nil {
			return out, errors.New("that is not something to do to a page")
		}
		if changes, out, err = s.writeAlike(p, pages, formText(form.Get("was")), formText(form.Get("value")), out); err != nil {
			return out, err
		}
		return s.saveChange(p, name, "", read, do, once, was, changes, out)
	case "about":
		if s.Desk == nil {
			return out, errors.New("that is not something to do to a page")
		}
		if next, out, err = s.setAbout(pages[name], form.Get("what"), form.Get("value"), out); err != nil {
			return out, err
		}
		changes[name] = next
		return s.saveChange(p, name, name, read, do, once, was, changes, out)
	case "words":
		value := formText(form.Get("value"))
		if n := utf8.RuneCountInString(value); n > maxTouched {
			return out, fmt.Errorf("that is %d letters, and the most that fits in one place is %d. Put the rest in another part", n, maxTouched)
		}
		if at.where.Kind == "" {
			return out, errPartGone
		}
		if kind, isFile := section.FileKind(at.path); isFile && value != "" {
			if value, _, err = s.libraryFile(value, kind); err != nil {
				return out, err
			}
		}
		if value, err = s.valueFor(at, value, pages); err != nil {
			return out, err
		}
		old, _ := s.valueOn(target, body, at.path)
		out.called = calledChange(at.path, old, value)
		if value == "" {
			next = withoutLine(body, at.path)
		}
		if out.Gone = next != nil; out.Gone {
			out.Say = fmt.Sprintf("The %s is taken away. Undo puts it back.", wordForLine(at.path))
			break
		}
		if next, err = s.setOn(target, body, at.path, value); err != nil {
			return out, err
		}
		out.Now, _ = s.valueOn(target, next, at.path)
		out.Path = path
		out.Say = savedWords
		if kindOf(section.Editable{Path: at.path}) == "link" {
			out.Say += leadsTo(formText(form.Get("value")), value)
		}
		if n := len(site.BlockUses(pages)[target]); target != name && n > 1 {
			out.Say = fmt.Sprintf("Saved. It changed on the %d pages that show this part.", n)
		}
		out.Redraw = form.Get("redraw") != ""
		if isSaid(at.path) {
			now := maps.Clone(pages)
			now[target] = next
			out.Also = s.alsoSaid(p, name, now, old, out.Now)
			if s.Desk != nil {
				switch _, moved, stays := withHours(pages, map[string]map[string]any{target: next}); {
				case moved:
					out.Say, out.Also, out.Redraw = "Saved. The table of hours says so too.", nil, true
				case stays:
					out.Also = cmp.Or(out.Also, &also{Was: old, Now: out.Now})
					out.Also.Table = hoursIn(pages).page
					out.Also.Called = pageInWords(s, out.Also.Table)
				}
			}
		}
	case "picture":
		var alt string
		kind, isFile := section.FileKind(at.path)
		if !isFile {
			return out, errors.New("there is no picture in that place")
		}
		value := form.Get("value")
		if value != "" {
			if value, alt, err = s.libraryFile(value, kind); err != nil {
				return out, err
			}
		}
		if next, err = section.Set(body, at.path, value); err != nil {
			return out, err
		}
		// The words for people who cannot see it change with the picture: the
		// old ones describe another. One behind a part has none, and what
		// stands beside it is about the picture in front.
		if said := strings.TrimSpace(form.Get("alt")); said != "" {
			alt = said
		}
		if kind == string(media.Image) {
			if alt = s.pictureSays(value, alt); blankOf(alt) != "" {
				out.Asks = blankOf(alt)
			}
		}
		if with, werr := section.Set(next, besidePicture(at.path), alt); kind == string(media.Image) && werr == nil {
			next = with
		}
		out.Say = "The picture is changed."
		if value == "" {
			out.Say, out.called = "The picture is taken away.", "take away a picture"
		}
	case "up", "down":
		by := 1
		if do == "up" {
			by = -1
		}
		if at.n < 0 {
			return out, errPartGone
		}
		if !whole {
			next, err = smaller()
			out.Say, out.called = fmt.Sprintf("The %s moved%s.", entry, way), fmt.Sprintf("move %s%s", oneMore(entry), way)
			out.on = beside(at, of, by)
			break
		}
		if next, err = section.Move(body, at.part.On, by); err != nil {
			err = fmt.Errorf("it is already the %s part", map[bool]string{true: "first", false: "last"}[by < 0])
		}
		out.Say, out.called = fmt.Sprintf("“%s” moved %s.", title(at.n), do), fmt.Sprintf("move “%s” %s", title(at.n), do)
		on = at.part.On + by
	case "to":
		drawn := site.PartsOf(name, pages[name], pages)
		to, terr := strconv.Atoi(form.Get("to"))
		if !whole && terr == nil && at.n >= 0 {
			next, err = section.MoveItemTo(body, at.part.At, at.where.List, at.where.Item, to)
			out.Say, out.called = fmt.Sprintf("The %s is moved.", entry), "move "+oneMore(entry)
			break
		}
		if terr != nil || to < 0 || to >= len(drawn) || at.n < 0 {
			return out, errPartGone
		}
		next, err = section.MoveTo(body, at.part.On, drawn[to].On)
		out.Say, out.called = fmt.Sprintf("“%s” is moved.", title(at.n)), fmt.Sprintf("move “%s”", title(at.n))
		on = drawn[to].On
	case "copy":
		if at.n < 0 {
			return out, errPartGone
		}
		if !whole {
			if next, err = smaller(); err == nil && of == "" {
				next = s.copiedAnew(pages, name, next, at, false)
			}
			out.Say, out.called = fmt.Sprintf("There are two of that %s now. Change the second one.", entry), "copy "+oneMore(entry)
			out.on = beside(at, of, 1)
			break
		}
		if next, err = section.Copy(body, at.part.On); err == nil {
			next = s.copiedAnew(pages, name, next, at, true)
		}
		out.Say, out.called = fmt.Sprintf("There are two of “%s” now. Change the second one.", title(at.n)), fmt.Sprintf("copy “%s”", title(at.n))
		out.At = at.n + 1
	case "remove":
		if at.n < 0 {
			return out, errPartGone
		}
		if !whole {
			next, err = smaller()
			out.Say, out.called = fmt.Sprintf("The %s is taken away. Undo puts it back.", entry), "take away "+oneMore(entry)
			out.on = beside(at, of, 0)
			break
		}
		next, err = section.Remove(body, at.part.On)
		out.Say, out.called = fmt.Sprintf("“%s” is taken away. Undo puts it back.", title(at.n)), fmt.Sprintf("take away “%s”", title(at.n))
		out.At = max(0, at.n-1)
	case "line":
		next, err = section.AddLine(body, at.path)
		out.Say, out.called = "There is one more line. Write what it says.", "add a line"
	case "add":
		// After the part named, or before all of them.
		place := 0
		if at.n >= 0 {
			place = at.part.On + 1
		}
		if block := form.Get("block"); block != "" {
			if err = s.mayReuse(p, name, block, pages); err == nil {
				next, err = section.InsertBlock(pages[name], block, place)
			}
			out.Say, out.called = "“"+block+"” is on the page.", "add “"+block+"”"
		} else if pictures := strings.Fields(form.Get("pictures")); len(pictures) > 0 {
			if next, err = section.InsertWith(pages[name], "gallery", place, nil); err == nil {
				next, err = s.withDropped(next, place, pictures)
			}
			if out.Say, out.called = "The picture is on the page.", "add a picture"; len(pictures) > 1 {
				out.Say, out.called = fmt.Sprintf("%d pictures are on the page.", len(pictures)), fmt.Sprintf("add %d pictures", len(pictures))
			}
			out.Asks = blankOf(altOfFirst(next, place))
		} else {
			kind := form.Get("kind")
			if next, err = section.InsertWith(pages[name], kind, place, s.siteOwn(pages[name], kind, "")); err == nil {
				next = leadTo(s.withOwnWords(pages, next, place, kind), place, pages)
			}
			out.Say, out.called = fmt.Sprintf("“%s” is on the page. Change its words to yours.", section.PlainOf(kind).Name), fmt.Sprintf("add “%s”", section.PlainOf(kind).Name)
			if s.Desk != nil && ownWords(kind) != nil {
				out.Say = fmt.Sprintf("“%s” is on the page. Press a dashed box to write in it.", section.PlainOf(kind).Name)
			}
		}
		out.At = at.n + 1
	default:
		return out, errors.New("that is not something to do to a page")
	}
	if err != nil {
		return out, err
	}
	if (do == "add" || do == "copy" && whole) && len(site.PartsOf(name, next, pages)) > section.MaxSections {
		return out, fmt.Errorf("a page has %d parts at the most. Make another page for the rest", section.MaxSections)
	}
	if on >= 0 {
		out.At = slices.IndexFunc(site.PartsOf(name, next, pages), func(p site.Part) bool { return p.On == on })
	}
	changes[target] = next
	out, err = s.saveChange(p, name, target, read, do, once, was, changes, out)
	if do != "words" || !errors.Is(err, errChangedMeanwhile) {
		return out, err
	}
	// Whose words stay is for the person who wrote these, who sees both.
	now, derr := site.PagesAt(s.Store, s.Store.GetRef(site.RefDraft))
	if derr != nil {
		return out, err
	}
	if path, err = movedTo(name, was, now, path); err == nil {
		at, err = spotAt(name, now, path)
	}
	if err != nil {
		return out, errPartGone
	}
	theirs, _ := section.Get(now[at.part.Page], at.path)
	return out, clashed{theirs}
}

// beside is what chosenBeside reads: the card or column something was done to,
// or the one so many places from it.
func beside(at touched, of string, by int) string {
	switch of {
	case "":
		return fmt.Sprintf("%d.card.%d", at.n, at.where.Item+by)
	case "column":
		return fmt.Sprintf("%d.column.%d", at.n, section.ColumnOf(at.where.Field)+by)
	}
	return ""
}

// savedWords is what is said of words that were saved.
const savedWords = "Saved."

// besidePicture is where the words for a picture are kept.
func besidePicture(path string) string { return path[:strings.LastIndexByte(path, '.')+1] + "alt" }

// setFields sets the boxes whose words are not what the page has, and answers
// the pages that are different by it: this one, and those that keep a part of it.
// called is what the change is, when it was to one box.
// went are the lines that were emptied and are gone, by the page that kept
// them and where they were on it.
func (s *Server) setFields(name string, pages map[string]any, form url.Values) (_ map[string]map[string]any, went map[string][]string, called string, _ error) {
	next := map[string]map[string]any{}
	n, emptied, wrote := 0, map[string][]string{}, map[string]string{}
	went = map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(form)) {
		path, isBox := strings.CutPrefix(key, "v.")
		if !isBox {
			continue
		}
		at, err := spotAt(name, pages, path)
		if err != nil {
			return nil, nil, "", err
		}
		kept := at.part.Page
		value := formText(form.Get(key))
		was, had := s.valueOn(kept, pages[kept], at.path)
		// The box of a blank is empty until somebody fills it in, and of a
		// headline nobody wrote too.
		if had && formText(was) == value || value == "" && (!had || blankOf(was) != "") {
			continue
		}
		label := section.FieldWords(at.where.Kind, at.where.Field)
		if utf8.RuneCountInString(value) > maxTouched {
			return nil, nil, "", refusedBox{path, label, errors.New("that is longer than fits in one place")}
		}
		// A part that stands on the page twice has two boxes for one place.
		if other, twice := wrote[kept+"\n"+at.path]; twice && other == value {
			continue
		} else if twice {
			return nil, nil, "", refusedBox{path, label, errors.New("this stands on the page twice, and two different things were written in it. Write the same in both, or leave one as it was")}
		}
		wrote[kept+"\n"+at.path] = value
		if next[kept] == nil {
			next[kept], _ = pages[kept].(map[string]any)
		}
		if kind, isFile := section.FileKind(at.path); isFile && value != "" {
			var alt string
			if value, alt, err = s.libraryFile(value, kind); err != nil {
				return nil, nil, "", refusedBox{path, label, err}
			}
			// The words for people who cannot see it change with it, unless
			// others were typed beside it.
			said, _ := section.Get(pages[kept], besidePicture(at.path))
			if typed, there := form["v."+besidePicture(path)]; kind == string(media.Image) && (!there || typed[0] == "" || formText(typed[0]) == said) {
				if with, werr := section.Set(next[kept], besidePicture(at.path), alt); werr == nil {
					next[kept] = with
				}
			}
		}
		if value, err = s.valueFor(at, value, pages); err != nil {
			return nil, nil, "", refusedBox{path, label, err}
		}
		if n++; n == 1 {
			called = calledChange(at.path, was, value)
		}
		if next[kept], err = s.setOn(kept, next[kept], at.path, value); err != nil {
			return nil, nil, "", fmt.Errorf("“%s”: %w", label, err)
		}
		if value == "" {
			emptied[kept] = append(emptied[kept], at.path)
		}
	}
	// A line somebody emptied goes, the last first, so that the others are
	// where they were read.
	for kept, lines := range emptied {
		slices.SortFunc(lines, func(a, b string) int { return cmp.Or(cmp.Compare(lineNumber(b), lineNumber(a)), strings.Compare(a, b)) })
		for _, path := range lines {
			if without := withoutLine(next[kept], path); without != nil {
				next[kept] = without
				went[kept] = append(went[kept], path)
			}
		}
	}
	if n != 1 {
		called = ""
	}
	return next, went, called, nil
}

// pastEmptied is where a line is once those that were emptied before it are
// gone. An error says so when it was one of them itself.
func pastEmptied(path string, at touched, emptied map[string][]string) (string, error) {
	segs := strings.Split(path, ".")
	for _, gone := range emptied[at.part.Page] {
		dot := strings.LastIndexByte(gone, '.')
		rest, in := strings.CutPrefix(at.path+".", gone[:dot+1])
		if !in {
			continue
		}
		num, _, _ := strings.Cut(rest, ".")
		was, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		switch n, k := lineNumber(gone), strings.Count(gone, "."); {
		case n == was:
			return "", fmt.Errorf("The %s was empty, so it is taken away. Undo puts it back.", wordForLine(gone))
		case n < was:
			now, _ := strconv.Atoi(segs[k])
			segs[k] = strconv.Itoa(now - 1)
		}
	}
	return strings.Join(segs, "."), nil
}

// libraryFile is a file of the library as a page names it, with its
// description, or why it cannot go there. The address arrives from a browser,
// and a page shows nothing that is not in its own library.
func (s *Server) libraryFile(value, kind string) (addr, alt string, err error) {
	id := assetIDOf(value)
	if id == "" || s.Media == nil || s.Media.Library == nil {
		return "", "", errors.New("choose a picture from your own, or bring one in first")
	}
	lib, err := s.Media.Library()
	if err != nil {
		return "", "", err
	}
	f, err := lib.Stat(id)
	if err != nil {
		return "", "", errors.New("that file is not in your library any more")
	}
	if string(f.Kind) != kind && !(kind == section.Backdrop && f.Kind == media.Image) {
		return "", "", fmt.Errorf("that is %s, and this place takes %s", nounFor(string(f.Kind)), nounFor(kind))
	}
	return "/media/" + id, f.Alt, nil
}

// newFault is what a page would be refused for by its type and was not before,
// "" for nothing. What was wrong before is not this change's doing, and whoever
// touches a word is not made to mend the rest first.
func (s *Server) newFault(page string, before, next any) string {
	if s.CheckTypes == nil {
		return ""
	}
	had := map[string]bool{}
	for _, f := range s.CheckTypes(map[string]any{page: before}) {
		for _, problem := range f.Problems {
			had[problem.String()] = true
		}
	}
	for _, f := range s.CheckTypes(map[string]any{page: next}) {
		for _, problem := range f.Problems {
			if !had[problem.String()] {
				return problem.String()
			}
		}
	}
	return ""
}

// saveChange writes a changed page into the draft and says what stands now.
// before is the draft it was made on, changes the pages that are different, and
// target the one the button was about, "" for words alone.
func (s *Server) saveChange(p principal, name, target, read, do, once string, before map[string]any, changes map[string]map[string]any, out changed) (changed, error) {
	pages := maps.Clone(before)
	if s.Desk != nil {
		changes, _, _ = withHours(before, changes)
	}
	changes, more := s.followed(p, before, changes)
	out.Redraw = out.Redraw || more
	var words []string // the pages with words of their own changed beside it
	for _, changed := range slices.Sorted(maps.Keys(changes)) {
		next := changes[changed]
		if why := s.mayEdit(p, changed, next); why != "" {
			if changed != name {
				return out, fmt.Errorf("this part is kept on “%s”, and %s", changed, why)
			}
			return out, errors.New(why)
		}
		pages[changed] = next
		if fault := s.newFault(changed, before[changed], next); fault != "" {
			return out, errors.New("that cannot be saved: " + fault)
		}
		if changed != target {
			words = append(words, changed)
		}
	}
	// Whoever may see the history reads the message, and whoever made the
	// change what it is called, with the page's own words in it.
	called := cmp.Or(out.called, changeWords[do], changeWords["words"])
	plain := called
	if slices.Contains([]string{"words", "picture", "fields", "fill"}, do) && strings.Contains(called, "“") {
		plain = cmp.Or(changeWords[do], changeWords["words"])
	}
	message := fmt.Sprintf("%s on %s", plain, strings.Join(words, ", "))
	if target != "" {
		if message = fmt.Sprintf("%s on %s", plain, target); len(words) > 0 {
			message += ", and words on " + strings.Join(words, ", ")
		}
	}
	was := s.Store.GetRef(site.RefDraft)
	cid, joined, err := site.SaveDraftOnce(s.Store, pages, plaintext.Clip(message, 200, "…"), called, slices.Sorted(maps.Keys(changes)), p.Name, read, once)
	var clash *site.MergeConflict
	var again *site.PressedBefore
	switch {
	case errors.As(err, &again):
		// It was done, and the answer did not arrive.
		out.Base, out.Redraw = again.Commit, true
		return s.whatCanGoBack(p, name, pages, out), nil
	case errors.As(err, &clash):
		if !s.hadPage(s.Store.GetRef(site.RefDraft), name) {
			return out, errPageGone
		}
		return out, errChangedMeanwhile
	case err != nil:
		return out, err
	}
	s.byHand(p, was, cid)
	for _, changed := range slices.Sorted(maps.Keys(changes)) {
		did := do
		if changed != target {
			did = "words"
		}
		s.auditPub(p, "section.edit", "/"+changed, map[string]string{"did": did})
	}
	out.Base = cid
	if len(joined.TookTheirs) > 0 {
		out.Redraw = true
	}
	return s.whatCanGoBack(p, name, pages, out), nil
}

var errChangedMeanwhile = errors.New("somebody changed the same thing while you had this open, and theirs was kept. Look at the page as it is now, and change it again if you still want to")

// changeWords are what a change is called on Undo and in the history.
var changeWords = map[string]string{"words": "change words", "picture": "change a picture", "fill": "fill in what was asked for"}

// calledChange is what other words in a place are called: by what they say now,
// so that somebody who presses Undo knows what goes.
func calledChange(path, was, value string) string {
	quote := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if r := []rune(s); len(r) > 28 {
			s = strings.TrimSpace(string(r[:28])) + "…"
		}
		return "“" + s + "”"
	}
	switch kind := kindOf(section.Editable{Path: path}); {
	case kind == "link":
		return "change where a button goes"
	case kind == "icon":
		return "change a small picture"
	case kind == "picture" || kind == "file":
		return changeWords["picture"]
	case section.IsLook(path):
		return "change how a part looks"
	case blankOf(was) != "" && value != "":
		return "fill in " + quote(blankOf(was))
	case value == "" && strings.TrimSpace(was) != "":
		return "take out " + quote(was)
	case value != "":
		return "change " + quote(value)
	}
	return ""
}

// oneMore is a thing with the word before it that English wants.
func oneMore(thing string) string {
	if strings.ContainsRune("aeiou", rune(thing[0])) {
		return "an " + thing
	}
	return "a " + thing
}

func lineNumber(path string) int {
	n, err := strconv.Atoi(path[strings.LastIndexByte(path, '.')+1:])
	if err != nil {
		return -1
	}
	return n
}

// withoutLine is a page without a line somebody emptied, or nil when the place
// is no line or is all its part has: a tick with nothing beside it says
// nothing to a reader, and a text with no paragraph left has nowhere to write.
func withoutLine(body any, path string) map[string]any {
	if !section.IsLine(path) {
		return nil
	}
	next, err := section.EditLine(body, path, "remove")
	if err != nil {
		return nil
	}
	list := path[:strings.LastIndexByte(path, '.')]
	if _, left := section.Get(next, list+".0"); !left && strings.Count(list, ".") == 3 {
		return nil
	}
	return next
}

// wordForLine is what a line is called when it goes.
func wordForLine(path string) string {
	// "sections.0.prose.paragraphs.1" is in the part, and "….items.0.features.1"
	// in a card of it.
	segs := strings.Split(path, ".")
	if len(segs) != 5 {
		return "line"
	}
	return strings.ToLower(section.ListWords(segs[2], segs[3]))
}

// answersOf are the answers of a request, by what was asked: one, or several
// that were asked together.
func answersOf(form url.Values) map[string]string {
	out := map[string]string{}
	for i, asks := range form["asks"] {
		if i < len(form["value"]) {
			out[asks] = asWritten(formText(form["value"][i]))
		}
	}
	return out
}

// fillIn writes what only the owner knows into every place that asks for it,
// or leaves it out with what stood round it when there is no value: on the page
// and in the parts shown from elsewhere, and for one person on every page, who
// is asked each thing once.
func (s *Server) fillIn(p principal, name string, pages map[string]any, answers map[string]string, out changed) (map[string]map[string]any, changed, error) {
	here := shownOn(name, pages)
	on := here
	if s.Desk != nil {
		answers = shutSaid(answers)
		for _, page := range slices.Sorted(maps.Keys(pages)) {
			if !slices.Contains(here, page) && s.mayEdit(p, page, pages[page]) == "" {
				on = append(slices.Clip(on), page)
			}
		}
	}
	changes, places, filled := map[string]map[string]any{}, 0, 0
	var loose []looseEnd
	for _, kept := range on {
		next, n, err := fillPage(pages, kept, answers, slices.Contains(here, kept))
		if err != nil {
			return nil, out, err
		}
		if n == 0 {
			continue
		}
		places += n
		if !site.IsBlock(pages[kept]) {
			filled++
		}
		changes[kept] = next
		for asks, value := range answers {
			if value == "" {
				loose = append(loose, looseOn(name, kept, pages, asks)...)
			}
		}
	}
	if places == 0 {
		return nil, out, errFilled
	}
	now := maps.Clone(pages)
	for kept, next := range changes {
		now[kept] = next
	}
	left := map[string]bool{}
	for _, kept := range shownOn(name, now) {
		for _, b := range section.Unfilled(now[kept]) {
			left[s.oneAsk(b.What)] = true
		}
	}
	// What the table of hours says now is not asked again as a sentence.
	if s.Desk != nil && hoursSaid(now) != "" {
		delete(left, asksHours)
	}
	asks := slices.Sorted(maps.Keys(answers))
	what := "“" + asks[0] + "”"
	if s.oneAsk(asks[0]) == asksHours && s.Desk != nil {
		what = "when you are open"
	}
	out.Say, out.called = "Filled in.", "fill in "+what
	if answers[asks[0]] == "" {
		out.Say, out.called = "Left out.", "leave out "+what
	}
	switch {
	case strings.HasPrefix(asks[0], asksPicture):
		if out.Say, out.called = "The picture has its sentence.", "say what is in a picture"; answers[asks[0]] == "" {
			out.Say, out.called = "The picture is decoration.", "make a picture decoration"
		}
	case s.Desk == nil && places > 1:
		out.Say += fmt.Sprintf(" It was wanted in %d places on this page.", places)
	case s.Desk != nil && filled > 1:
		out.Say += fmt.Sprintf(" It is on %d pages now, and is not asked again.", filled)
		if answers[asks[0]] == "" {
			out.Say = fmt.Sprintf("Left out, on %d pages.", filled)
		}
	}
	switch n := len(left); {
	case strings.HasPrefix(asks[0], asksPicture):
		// Said of a picture that was just brought in, and not to go on.
	case n == 0 && s.Desk != nil && !waitsAnywhere(now):
		out.Say = "That was the last one. Everything is filled in."
	case n == 0:
		out.Say += " Nothing on this page is left to fill in."
	case n == 1:
		out.Say += " One more to go."
	default:
		out.Say += fmt.Sprintf(" %d more to go.", n)
	}
	out.At, out.Redraw, out.Loose = firstChanged(name, pages, now), true, loose
	return changes, out, nil
}

// stillAsked is whether any of this is asked for on the page as it is by now.
// It may have been answered since it was drawn, in another window or a moment
// ago: joined to that, a late answer would be lost and said to be filled in.
func (s *Server) stillAsked(name, drawn string, answers map[string]string) bool {
	now := s.Store.GetRef(site.RefDraft)
	if now == "" || now == drawn {
		return true
	}
	pages, err := site.PagesAt(s.Store, now)
	if err != nil || pages[name] == nil {
		return true // What is wrong is said where it is saved.
	}
	on := shownOn(name, pages)
	if s.Desk != nil {
		on = slices.Collect(maps.Keys(pages))
	}
	return slices.ContainsFunc(on, func(page string) bool {
		return slices.ContainsFunc(section.Unfilled(pages[page]), func(b section.Blank) bool {
			_, answered := answers[b.What]
			return answered
		})
	})
}

// waitsAnywhere is whether anything is left to fill in on any page.
func waitsAnywhere(pages map[string]any) bool {
	for _, body := range pages {
		if len(section.Unfilled(body)) > 0 {
			return true
		}
	}
	return false
}

// fillPage is a page with the answers in it, and in how many places. On a page
// that is not being looked at, a sentence that would lose its end is left to be
// asked about there.
func fillPage(pages map[string]any, kept string, answers map[string]string, seen bool) (map[string]any, int, error) {
	values, links, places := map[string]string{}, []section.Blank(nil), 0
	for _, b := range section.Unfilled(pages[kept]) {
		value, answered := answers[b.What]
		if !answered || value == "" && !seen && len(section.LooseWithout(pages[kept], b.What)) > 0 {
			continue
		}
		if utf8.RuneCountInString(value) > maxTouched {
			return nil, 0, errors.New("that is longer than fits in one place")
		}
		values[b.What] = value
		places++
		if kindOf(section.Editable{Path: b.Field}) == "link" {
			links = append(links, b)
		}
	}
	if places == 0 {
		return nil, 0, nil
	}
	filled, _ := section.Fill(pages[kept], values)
	next, _ := filled.(map[string]any)
	for _, b := range links {
		// A link with nothing in it but its beginning calls nobody.
		to := ""
		if values[b.What] != "" {
			to, _ = section.Get(next, b.Field)
		}
		to, err := asKept(b.Field, to, pages)
		if err != nil {
			return nil, 0, err
		}
		if next, err = section.Set(next, b.Field, to); err != nil {
			return nil, 0, err
		}
	}
	return next, places, nil
}

// looseOn are the sentences of a page that lose a part of themselves when a
// blank is left out, by where they are on the page that shows them.
func looseOn(name, kept string, pages map[string]any, asks string) []looseEnd {
	var out []looseEnd
	drawn := site.PartsOf(name, pages[name], pages)
	for _, l := range section.LooseWithout(pages[kept], asks) {
		if kindOf(section.Editable{Path: l.Field}) == "link" {
			continue
		}
		path := l.Field
		if rest, in := strings.CutPrefix(path, section.Field+"."); in {
			num, tail, _ := strings.Cut(rest, ".")
			n := slices.IndexFunc(drawn, func(p site.Part) bool { return p.Page == kept && strconv.Itoa(p.At) == num })
			if n < 0 {
				continue
			}
			path = fmt.Sprintf("%s.%d.%s", section.Field, n, tail)
		} else if kept != name {
			continue
		}
		out = append(out, looseEnd{Path: path, Says: l.Says, More: l.More})
	}
	return out
}

// firstChanged is the part of a page that two versions of it differ in, as the
// later one has it: the one moved when they are in another order, and the one
// before the gap when one is gone. -1 when it is the top, or nothing.
func firstChanged(name string, before, after map[string]any) int {
	says := func(pages map[string]any) []string {
		var out []string
		for _, part := range site.PartsOf(name, pages[name], pages) {
			kept, _ := pages[part.Page].(map[string]any)
			list, _ := kept[section.Field].([]any)
			if part.At >= len(list) {
				continue
			}
			entry, _ := list[part.At].(map[string]any)
			entry = maps.Clone(entry)
			delete(entry, section.IDField) // One without a name is given it by the next move.
			b, _ := json.Marshal(entry)
			out = append(out, string(b))
		}
		return out
	}
	was, now := says(before), says(after)
	from := 0
	for from < len(was) && from < len(now) && was[from] == now[from] {
		from++
	}
	back := 0
	for back < len(was)-from && back < len(now)-from && was[len(was)-1-back] == now[len(now)-1-back] {
		back++
	}
	had, has := len(was)-from-back, len(now)-from-back
	switch {
	case had == 0 && has == 0:
		return -1
	case has == 0:
		return min(max(0, from-1), len(now)-1)
	case had == has && had > 1 && was[from+1] == now[from]:
		return from + has - 1
	}
	return from
}

const (
	takenBack = "take back: "
	putBack   = "put back: "
)

// backWords is what Undo says it would take back: the change, without where it
// was when that is the page being looked at, alone or with parts it shows.
func backWords(message, page string) string {
	said := plainMessage(message)
	if strings.HasPrefix(said, addedAs) {
		return "what was added"
	}
	if at := strings.LastIndex(said, " on "); at > 0 && slices.Contains(strings.Split(said[at+len(" on "):], ", "), page) {
		return said[:at]
	}
	if gone, is := strings.CutPrefix(said, "remove "); is && slices.Contains(strings.Split(gone, ", "), page) {
		return "take the page away"
	}
	// The screens beside this one say it so.
	if what, here := strings.CutSuffix(said, " added to "+page); here {
		return what + " added"
	}
	return said
}

// calledHere is what a change is called beside the page looked at, with where
// it was made when that was in a part kept on another.
func calledHere(did string, pages []string, message, page string) string {
	if did == "" {
		return backWords(message, page)
	}
	if len(pages) > 0 && !slices.Contains(pages, page) {
		did += " on " + strings.Join(pages, ", ")
	}
	return did
}

// Its place in the menu of one person is not the one it has in a team's, and
// what is filled on a screen they are not shown is not offered to them.
func (s *Server) partFrom(path string) (from, screen string) {
	if s.Desk == nil {
		return path, screenAt(path)
	}
	for _, d := range deskDestinations() {
		if d.Path == path {
			return path, d.Label
		}
	}
	return "", ""
}

// soldAt is where one person says what they sell and what it costs.
const soldAt = cardAt + "#h-goods"

// shownFrom is the screen on which what a part shows is changed. A list shows
// what is kept under Lists, and a price on a page is one of those: it is changed
// where it is kept, and is the new one everywhere.
func (s *Server) shownFrom(body any, at int, kind section.Plain) (from, screen string) {
	if s.Desk == nil || kind.Kind != "listing" {
		return s.partFrom(kind.From)
	}
	name, _ := section.Get(body, fmt.Sprintf("%s.%d.listing.name", section.Field, at))
	return s.listedFrom(name)
}

// listedFrom is the same for a list by its name.
func (s *Server) listedFrom(name string) (from, screen string) {
	in := ""
	if s.Listings != nil && s.Listings.Load != nil {
		if set, err := s.Listings.Load(); err == nil {
			for _, l := range set.Listings {
				if l.Name == name {
					in = l.Collection
				}
			}
		}
	}
	if from, screen = s.partFrom("/records"); from != "" && in != "" {
		from += "?c=" + url.QueryEscape(in)
	}
	if card, _ := s.partFrom(cardAt); card != "" && in != "" && s.sellsFrom(in) {
		return soldAt, "What you sell"
	}
	return from, screen
}

// sellsFrom is whether what is in a collection is what the shop sells.
func (s *Server) sellsFrom(coll string) bool {
	if s.Shop == nil || s.Shop.Look == nil {
		return false
	}
	kept, err := s.Shop.Look()
	return err == nil && kept.Collection == coll
}

// listsToShow are the lists a part can show, by what they are called: one person
// chooses among them, and has no name of one to write.
func (s *Server) listsToShow(now string) []fieldChoice {
	if s.Listings == nil || s.Listings.Load == nil {
		return nil
	}
	set, err := s.Listings.Load()
	if err != nil {
		return nil
	}
	var out []fieldChoice
	has := false
	for _, l := range set.Listings {
		if has = has || l.Name == now; l.Name == now || len(l.Params) == 0 {
			out = append(out, fieldChoice{l.Name, cmp.Or(l.Label, l.Name)})
		}
	}
	if !has && len(out) > 0 {
		says := "Choose a list"
		if now != "" {
			says = now + " (not there any more)"
		}
		out = append([]fieldChoice{{now, says}}, out...)
	}
	return out
}

// listedUnder is listedFrom for what is not a part, nil when one person has no
// screen for it.
func (s *Server) listedUnder(name string) *keptUnder {
	from, screen := s.listedFrom(name)
	if from == "" {
		return nil
	}
	return &keptUnder{from, screen}
}

// partKinds are the parts that can be added to a page.
func (s *Server) partKinds() []section.Plain {
	kinds := section.InPlainWords()
	if s.Desk == nil {
		return kinds
	}
	for i := range kinds {
		if kinds[i].Kind == "business" {
			kinds[i].For = "From your card"
		}
	}
	return slices.DeleteFunc(kinds, func(k section.Plain) bool {
		from, _ := s.partFrom(k.From)
		// What visitors with an account add and see: nobody signs in to what
		// one person makes.
		return k.From != "" && from == "" || k.Kind == "app_data"
	})
}

// screenAt is what the menu calls the screen at an address, "" for none.
func screenAt(path string) string {
	for _, s := range destinations {
		if s.Path == path {
			return s.Label
		}
	}
	return ""
}

// plainMessage is what a change was called before it was taken back.
func plainMessage(message string) string {
	return strings.TrimPrefix(strings.TrimPrefix(message, takenBack), putBack)
}

// shownOn are the pages somebody changes on this one: itself, and those that
// keep a part it shows.
func shownOn(name string, pages map[string]any) []string {
	out := []string{name}
	for _, part := range site.PartsOf(name, pages[name], pages) {
		if !slices.Contains(out, part.Page) {
			out = append(out, part.Page)
		}
	}
	return out
}

func (s *Server) whatCanGoBack(p principal, name string, pages map[string]any, out changed) changed {
	on := shownOn(name, pages)
	// The change that began the page is not taken back here (changeBack), and is
	// not offered.
	if last, ok, err := site.LastChange(s.Store, p.Name, on...); err == nil && ok && !s.began(last, name) {
		out.Undo = calledHere(last.Did, last.Pages, last.Message, name)
	}
	// Nor is a page that came back taken away once more with a button that says
	// Put back.
	if last, ok, err := site.LastUndone(s.Store, p.Name, on...); err == nil && ok && s.hadPage(last.Before, name) {
		out.Redo = calledHere(last.Did, last.Pages, last.Message, name)
	}
	return out
}

// began is whether a page began with a change. One that another web app had
// under the same name begins anew with a new web app: taking that back would
// put the first page of a restaurant into the web app of a fair. The web app
// from before is there again with Go back, whole.
func (s *Server) began(c site.Step, name string) bool {
	return s.Desk != nil && (c.Message == madeRoom || s.madeWhole(c.Message)) || !s.hadPage(c.Before, name)
}

// addedAs begins what a version is called that something was added with, a page
// for cakes or a whole web app, by whoever does that (cmd/quilzo, applyFeature).
const addedAs = "feature "

// madeWhole is whether a version is the one a whole web app was made with.
// Something added to it has a name of its own.
func (s *Server) madeWhole(message string) bool {
	what, is := strings.CutPrefix(message, addedAs)
	if !is || s.Features == nil || s.Features.Installed == nil {
		return false
	}
	name, _, _ := strings.Cut(what, " ")
	installed, err := s.Features.Installed()
	return err == nil && slices.ContainsFunc(installed, func(in feature.Installed) bool { return in.Name == name && slices.Contains(in.Owns, feature.SiteRef) })
}

// madeRoom is the version before that, without the pages it replaces.
const madeRoom = "take away the pages a new web app replaces"

// hadPage is whether a version of the site has a page.
func (s *Server) hadPage(version, name string) bool {
	if version == "" {
		return false
	}
	had, err := site.PageIDsAt(s.Store, version)
	return err == nil && had[name] != ""
}

// changeBack takes the person's last change to the page back, or puts it in
// again. Only on this page and in the parts it shows: a change that was to
// other pages too stays on those, where nobody would see it go.
func (s *Server) changeBack(p principal, name, once string, again bool) (changed, error) {
	out := changed{At: -1, Page: name, Redraw: true}
	draft := s.Store.GetRef(site.RefDraft)
	pages, err := pagesAtOrNone(s, cmp.Or(draft, s.Store.GetRef(site.RefLive)))
	if err != nil {
		return out, err
	}
	did := func(cid string) (changed, error) {
		c, err := s.Store.GetCommit(cid)
		if err != nil {
			return out, err
		}
		called, on := site.Did(c)
		called = calledHere(called, on, c.Message, name)
		out.Base, out.Say = cid, "Taken back: "+called+"."
		if strings.HasPrefix(c.Message, putBack) {
			out.Say = s.says("Put back: ", "Done again: ") + called + "."
		}
		if now, err := site.PagesAt(s.Store, cid); err == nil {
			// Where it was, to be shown: somebody who takes four things back
			// sees each go.
			if len(c.Parents) > 0 {
				if then, err := site.PagesAt(s.Store, c.Parents[0]); err == nil {
					out.At = firstChanged(name, then, now)
					if s.Desk != nil && then[name] == nil && now[name] != nil {
						out.Say = "“" + cmp.Or(titleOf(now[name]), wordsOf(name)) + "” is here again."
					}
				}
			}
			pages = now
		}
		return s.whatCanGoBack(p, name, pages, out), nil
	}
	find, none, prefix, verb := site.LastChange, "there is nothing of yours to take back on this page", takenBack, "undo"
	if again {
		find, none, prefix, verb = site.LastUndone, "there is nothing to put back", putBack, "redo"
	}
	step, ok, err := find(s.Store, p.Name, shownOn(name, pages)...)
	// Asked after that, so that what the other of two presses at once did in
	// between is not taken for the change before it.
	if done := site.Pressed(s.Store, p.Name, once); done != "" {
		return did(done)
	}
	if err != nil {
		return out, err
	}
	if !ok {
		return out, errors.New(none)
	}
	// An answer that went to several pages goes from all of them: one person
	// gave it once.
	here := step.Pages
	if s.Desk != nil {
		if c, err := s.Store.GetCommit(step.Commit); err == nil {
			if _, on := site.Did(c); len(on) > len(step.Pages) {
				step.Pages = on
			}
		}
	}
	was, err := pagesAtOrNone(s, step.Before)
	if err != nil {
		return out, err
	}
	// Taking back a change that began a page would take the page away: that is
	// done on Pages, where it is said.
	if s.began(step, name) {
		return out, errors.New("this is how the page began. To take the whole page away, use Pages")
	}
	// A part the page showed then from elsewhere, and that is not kept any
	// more, comes back with it.
	for _, kept := range shownOn(name, was) {
		if pages[kept] == nil && was[kept] != nil && !slices.Contains(step.Pages, kept) {
			step.Pages = append(step.Pages, kept)
		}
	}
	for _, changed := range step.Pages {
		why := s.mayEdit(p, changed, was[changed])
		if why == "" && pages[changed] != nil {
			why = s.mayEdit(p, changed, pages[changed])
		}
		if why != "" {
			return out, fmt.Errorf("that change was to “%s”, and %s", changed, why)
		}
		if fault := s.newFault(changed, pages[changed], was[changed]); fault != "" {
			return out, errors.New("that cannot be taken back, because the page as it was would be refused now: " + fault)
		}
	}
	cid, err := site.TakeBack(s.Store, step, plaintext.Clip(prefix+plainMessage(step.Message), 200, "…"), p.Name, once)
	var twice *site.PressedBefore
	if errors.Is(err, site.ErrChangedSince) && len(here) < len(step.Pages) {
		// Written over on another page since, it goes from this one.
		step.Pages = here
		cid, err = site.TakeBack(s.Store, step, plaintext.Clip(prefix+plainMessage(step.Message), 200, "…"), p.Name, once)
	}
	if errors.As(err, &twice) {
		return did(twice.Commit)
	}
	if errors.Is(err, site.ErrChangedSince) {
		return out, errors.New("that cannot be taken back by itself: the same words were changed again since. The history has every version")
	}
	if err != nil {
		return out, err
	}
	s.byHand(p, draft, cid)
	for _, changed := range step.Pages {
		s.auditPub(p, "section.edit", "/"+changed, map[string]string{"did": verb})
	}
	return did(cid)
}

// drawing is a small picture a card can have, by its name and in words.
type drawing struct {
	Name  string `json:"name"`
	Words string `json:"words"`
	Also  string `json:"also,omitempty"`
	Line  string `json:"d,omitempty"`
}

func drawings() []drawing {
	var out []drawing
	for _, name := range icons.Names() {
		out = append(out, drawing{Name: name, Words: icons.Words(name)})
	}
	slices.SortFunc(out, func(a, b drawing) int { return strings.Compare(a.Words, b.Words) })
	return out
}

// changeIcons answers with the small pictures as the site draws them.
func (s *Server) changeIcons(w http.ResponseWriter) {
	style, all := s.iconStyle(), drawings()
	for i, d := range all {
		all[i].Line, all[i].Also = icons.Path(d.Name, style), icons.Also(d.Name)
	}
	writeJSON(w, map[string]any{"icons": all})
}

// changePicture is a picture to choose.
type changePicture struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Alt    string `json:"alt"`
	Width  int    `json:"w,omitempty"`
	Height int    `json:"h,omitempty"`
}

// changePictures lists the library's pictures, the newest first.
func (s *Server) changePictures(w http.ResponseWriter, r *http.Request, p principal) {
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	all, more, err := s.filesFor(string(media.Image), r.URL.Query().Get("pictures"), 60)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"pictures": all, "more": more})
}

// filesFor are the library's files of one sort whose name or description has the
// words asked for, the newest first, and how many more there are.
func (s *Server) filesFor(kind, asked string, most int) ([]changePicture, int, error) {
	out := []changePicture{}
	if s.Media == nil || s.Media.Library == nil {
		return out, 0, nil
	}
	lib, err := s.Media.Library()
	if err != nil {
		return nil, 0, err
	}
	files, err := lib.List()
	if err != nil {
		return nil, 0, err
	}
	find := search.FoldLetters(strings.TrimSpace(asked))
	files = slices.DeleteFunc(files, func(f media.File) bool {
		return string(f.Kind) != kind || f.RenditionOf != "" ||
			find != "" && !strings.Contains(search.FoldLetters(f.Name), find) && !strings.Contains(search.FoldLetters(f.Alt), find)
	})
	slices.SortStableFunc(files, func(a, b media.File) int {
		if a.UploadedAt != b.UploadedAt {
			return cmp.Compare(b.UploadedAt, a.UploadedAt)
		}
		return strings.Compare(a.Name, b.Name)
	})
	for _, f := range files[:min(most, len(files))] {
		out = append(out, changePicture{ID: f.ID, Name: f.Name, Alt: f.Alt, Width: f.Width, Height: f.Height})
	}
	return out, len(files) - len(out), nil
}
