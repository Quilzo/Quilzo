// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/tmpl"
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
	// Shared is the reusable block it is kept in, and Uses on how many pages
	// that is shown.
	Shared string `json:"shared,omitempty"`
	Uses   int    `json:"uses,omitempty"`
	// From is the screen its content is kept on, when it is not the page's own.
	From  string `json:"from,omitempty"`
	First bool   `json:"first,omitempty"`
	Last  bool   `json:"last,omitempty"`
	// Entry is what one of its cards is called, List what they are kept under
	// and Cards how many there are.
	Entry  string        `json:"entry,omitempty"`
	List   string        `json:"list,omitempty"`
	Cards  int           `json:"cards,omitempty"`
	Fields []changeField `json:"fields"`
}

// changeField is one value somebody can change.
type changeField struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	// Kind is how it is filled in: words, long, picture, file, link, day or
	// number.
	Kind  string `json:"kind"`
	Value string `json:"value"`
	// Now is what the page shows while it is empty: a headline nobody wrote
	// is the page's name.
	Now string `json:"now,omitempty"`
	// Blank is what a value left to be filled in asks for. Only the owner knows
	// it, and it is asked for and never taken for words somebody wrote.
	Blank string `json:"-"`
	// Takes is what sort of file goes there, for a picture or another file.
	Takes string `json:"-"`
	// Look is one about how the part looks.
	Look bool `json:"look,omitempty"`
	// Card is which entry it is in, counted from 1, 0 for the part itself.
	Card int `json:"card,omitempty"`
	// Alt is the words this page has for a picture, and AltPath where they are.
	AltPath string `json:"alt,omitempty"`
}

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
}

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
	case f.Number:
		return "number"
	case last == "date" || last == "published":
		return "day"
	case f.Long || last == "body" || last == "lead" || last == "intro" || last == "a" || strings.Contains(f.Path, "paragraphs"):
		return "long"
	}
	return "words"
}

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
	if named {
		st.Top = append(st.Top, changeField{Path: "title", Label: "Name of the page, in its tab and in searches", Kind: "words", Value: title})
	}
	for _, k := range []string{"lead", "description"} {
		if v, ok := body[k].(string); ok {
			st.Top = append(st.Top, changeField{Path: k, Label: section.FieldWords("page", k), Kind: "long", Value: v})
		}
	}
	uses := site.BlockUses(pages)
	drawn := site.PartsOf(name, body, pages)
	for n, at := range drawn {
		kept := pages[at.Page]
		kind, _ := section.KindAt(kept, at.At)
		plain := section.PlainOf(kind)
		part := changePart{N: n, Kind: kind, Name: plain.Name, From: plain.From, First: at.On == 0,
			Last: at.On == drawn[len(drawn)-1].On, Entry: section.EntryWords(kind), Fields: []changeField{}}
		if at.Page != name {
			part.Shared, part.Uses = at.Page, len(uses[at.Page])
		}
		for _, l := range section.Lists(kept, at.At) {
			if l == "items" || part.List == "" {
				part.List = l
			}
		}
		fields, _ := section.Fields(kept, at.At)
		section.ReadingOrder(fields)
		for _, f := range fields {
			c := changeField{Path: fmt.Sprintf("sections.%d.%s.%s", n, kind, f.Path), Label: section.FieldWords(kind, f.Path),
				Kind: kindOf(f), Value: f.Value, Look: section.IsLook(f.Path)}
			if list, i := splitGroup(f.Group); f.Group != "" && list == part.List {
				c.Card = i + 1
				part.Cards = max(part.Cards, i+1)
			}
			if c.Kind == "picture" {
				c.AltPath = c.Path[:strings.LastIndexByte(c.Path, '.')+1] + "alt"
			}
			part.Fields = append(part.Fields, c)
		}
		st.Parts = append(st.Parts, part)
	}
	for i := range st.Top {
		st.Top[i].Blank = blankOf(st.Top[i].Value)
	}
	for _, part := range st.Parts {
		for i := range part.Fields {
			part.Fields[i].Blank = blankOf(part.Fields[i].Value)
		}
	}
	if last, ok, err := site.LastChange(s.Store, p.Name, name); err == nil && ok {
		st.Undo = backWords(last.Message, name)
	}
	if last, ok, err := site.LastUndone(s.Store, p.Name, name); err == nil && ok {
		st.Redo = backWords(last.Message, name)
	}
	return st
}

// changeMeta is the state as the page drawn for touching carries it, so what
// the screen knows and what it shows are of one version and arrive together.
func changeMeta(st changeState) string {
	b, err := json.Marshal(st)
	if err != nil {
		return ""
	}
	return `<meta name="quilzo-change" content="` + html.EscapeString(string(b)) + `">`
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
	s.renderChange(w, r, p, name, base, names, pages, list, nil, q.Get("e"))
}

// renderChange draws the screen. typed is a form that was refused: what
// somebody wrote in it is in its boxes again.
func (s *Server) renderChange(w http.ResponseWriter, r *http.Request, p principal, name, base string, names []string, pages map[string]any, list bool, typed url.Values, problem string) {
	data := map[string]any{"Title": "Change a page", "Principal": p, "Nav": "change", "Pages": names, "Page": name, "List": list,
		"Message": r.URL.Query().Get("m"), "Error": problem, "Script": "/change.js", "Assist": s.Assist != nil, "Blocks": reusable(name, pages)}
	if len(names) > 0 {
		st := s.changeStateOf(p, name, base, pages)
		put := func(fields []changeField) {
			for i := range fields {
				if v, ok := typed["v."+fields[i].Path]; ok && len(v) > 0 && (v[0] != "" || fields[i].Blank == "") {
					fields[i].Value, fields[i].Blank = v[0], ""
				}
			}
		}
		put(st.Top)
		for _, part := range st.Parts {
			put(part.Fields)
		}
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
		data["State"], data["Kinds"] = st, section.InPlainWords()
	}
	if len(names) > 0 && s.allows(p, auth.ActPublish, "/") {
		staged, _ := s.stagedFirst(base)
		data["MayPublish"], data["PublishNow"] = true, staged == "" && !s.approvalFor(p, base).Configured
	}
	if problem != "" && typed != nil {
		w.WriteHeader(http.StatusConflict)
	}
	s.render(w, r, "change.html", data)
}

// reusable are the blocks that can be put on a page.
func reusable(name string, pages map[string]any) []string {
	var out []string
	for b := range site.BlockUses(pages) {
		if site.CanReuse(name, b, pages) == nil {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return out
}

// changed is what a change answers the screen with.
type changed struct {
	Say string `json:"say,omitempty"`
	// Error is why nothing was changed, in words for the person, and Kept what
	// they had typed, so it is not lost with the refusal.
	Error string `json:"error,omitempty"`
	Kept  string `json:"kept,omitempty"`
	Base  string `json:"base,omitempty"`
	// Redraw is whether the page has to be drawn again: anything but other
	// words where words were, or somebody else's change joined to this one.
	Redraw bool   `json:"redraw"`
	Undo   string `json:"undo"`
	Redo   string `json:"redo"`
	// At is the part to go to afterwards, -1 for none.
	At   int    `json:"at"`
	Page string `json:"page,omitempty"`
}

// errPageGone is for a page that is not there to change.
var errPageGone = errors.New("that page is not there any more")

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
		out = changed{Error: err.Error(), At: -1}
		if v := r.PostForm.Get("value"); r.PostForm.Get("do") == "words" {
			out.Kept = v
		}
	}
	if !asked && err != nil && r.PostForm.Get("do") != "undo" {
		if base, pages, mine, derr := s.draftFor(p); derr == nil && mine[name] != nil {
			s.renderChange(w, r, p, name, base, slices.Sorted(maps.Keys(mine)), pages, true, r.PostForm, err.Error())
			return
		}
	}
	if !asked {
		to := url.Values{"page": {firstNonEmpty(out.Page, name)}}
		if out.Error != "" {
			to.Set("e", out.Error)
		} else {
			to.Set("m", out.Say)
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
		at.path = fmt.Sprintf("%s.%d.%s", section.Field, at.part.At, tail)
		if tail == "" {
			return at, nil
		}
	}
	var err error
	at.where, err = section.Find(pages[at.part.Page], at.path)
	return at, err
}

var errPartGone = errors.New("that part of the page is not there any more. This is how the page stands now")

// change does what a request asks to a page and saves the draft.
func (s *Server) change(p principal, name string, form url.Values) (changed, error) {
	out := changed{At: -1, Page: name}
	do := form.Get("do")
	if do == "undo" || do == "redo" {
		return s.changeBack(p, name, do == "redo")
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
	if path != "" {
		if at, err = spotAt(name, pages, path); err != nil {
			return out, err
		}
	}
	// A card is moved on the page that keeps it, and a whole part on the page
	// it is seen on: a shared part taken off this page stays on the others.
	whole := form.Get("whole") != "" && path == form.Get("path") || at.where.List == ""
	target := at.part.Page
	if whole && do != "words" && do != "picture" {
		target = name
	}
	// What was typed in the part's boxes goes with whatever button is pressed.
	changes, was := map[string]map[string]any{}, pages
	if kept := at.part.Page; do != "fields" && slices.ContainsFunc(slices.Collect(maps.Keys(form)), func(k string) bool { return strings.HasPrefix(k, "v.") }) {
		with, n, err := s.setFields(name, kept, pages, form)
		if err != nil {
			return out, err
		}
		if n > 0 {
			pages = maps.Clone(pages)
			pages[kept], changes[kept] = with, with
		}
	}
	body := pages[target]
	var next map[string]any
	title := func(n int) string {
		if n < 0 || at.n < 0 {
			return "part"
		}
		kind, _ := section.KindAt(pages[at.part.Page], at.part.At)
		return section.PlainOf(kind).Name
	}
	entry := strings.ToLower(section.EntryWords(at.where.Kind))
	on := -1 // where the part is in the page's list afterwards, when it moved
	out.Redraw, out.At = true, at.n
	switch do {
	case "fields":
		// Every box of one part, from the list: what differs is changed.
		var n int
		if next, n, err = s.setFields(name, target, pages, form); err != nil {
			return out, err
		}
		if n == 0 {
			out.Say, out.Base = "Nothing was different, so nothing was saved.", read
			return s.whatCanGoBack(p, name, out), nil
		}
		out.Say = "Saved."
	case "words":
		value := formText(form.Get("value"))
		if len(value) > maxTouched {
			return out, fmt.Errorf("that is %d letters, and the most that fits in one place is %d. Put the rest in another part", len([]rune(value)), maxTouched)
		}
		if at.where.Kind == "" {
			return out, errPartGone
		}
		if kind, isFile := section.FileKind(at.path); isFile && value != "" {
			if value, _, err = s.libraryFile(value, kind); err != nil {
				return out, err
			}
		}
		if !leadsSomewhere(at.path, value) {
			return out, errNoSuchLink
		}
		next, err = section.Set(body, at.path, value)
		out.Say = "Saved."
		if n := len(site.BlockUses(pages)[target]); target != name && n > 1 {
			out.Say = fmt.Sprintf("Saved. It changed on the %d pages that show this part.", n)
		}
		out.Redraw = form.Get("redraw") != ""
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
		// old ones describe another.
		if said := strings.TrimSpace(form.Get("alt")); said != "" {
			alt = said
		}
		beside := at.path[:strings.LastIndexByte(at.path, '.')+1] + "alt"
		if with, werr := section.Set(next, beside, alt); werr == nil {
			next = with
		}
		out.Say = "The picture is changed."
		if value == "" {
			out.Say = "The picture is taken away."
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
			next, err = section.MoveItem(body, at.part.At, at.where.List, at.where.Item, by)
			out.Say = fmt.Sprintf("The %s moved %s.", entry, do)
			break
		}
		if next, err = section.Move(body, at.part.On, by); err != nil {
			err = fmt.Errorf("it is already the %s part", map[bool]string{true: "first", false: "last"}[by < 0])
		}
		out.Say = fmt.Sprintf("“%s” moved %s.", title(at.n), do)
		on = at.part.On + by
	case "to":
		drawn := site.PartsOf(name, pages[name], pages)
		to, terr := strconv.Atoi(form.Get("to"))
		if terr != nil || to < 0 || to >= len(drawn) || at.n < 0 {
			return out, errPartGone
		}
		next, err = section.MoveTo(body, at.part.On, drawn[to].On)
		out.Say = fmt.Sprintf("“%s” is moved.", title(at.n))
		on = drawn[to].On
	case "copy":
		if at.n < 0 {
			return out, errPartGone
		}
		if !whole {
			next, err = section.CopyItem(body, at.part.At, at.where.List, at.where.Item)
			out.Say = fmt.Sprintf("There are two of that %s now. Change the second one.", entry)
			break
		}
		next, err = section.Copy(body, at.part.On)
		out.Say = fmt.Sprintf("There are two of “%s” now. Change the second one.", title(at.n))
		out.At = at.n + 1
	case "remove":
		if at.n < 0 {
			return out, errPartGone
		}
		if !whole {
			next, err = section.RemoveItem(body, at.part.At, at.where.List, at.where.Item)
			out.Say = fmt.Sprintf("The %s is taken away. Undo puts it back.", entry)
			break
		}
		next, err = section.Remove(body, at.part.On)
		out.Say = fmt.Sprintf("“%s” is taken away. Undo puts it back.", title(at.n))
		out.At = max(0, at.n-1)
	case "add":
		// After the part named, or before all of them.
		place := 0
		if at.n >= 0 {
			place = at.part.On + 1
		}
		if block := form.Get("block"); block != "" {
			if err = site.CanReuse(name, block, pages); err == nil {
				next, err = section.InsertBlock(pages[name], block, place)
			}
			out.Say = "“" + block + "” is on the page."
		} else {
			kind := form.Get("kind")
			if len(site.PartsOf(name, pages[name], pages)) >= section.MaxSections {
				return out, fmt.Errorf("this page has %d parts, which is as many as fit. Make another page for the rest", section.MaxSections)
			}
			next, err = section.Insert(pages[name], kind, place)
			out.Say = fmt.Sprintf("“%s” is on the page. Change its words to yours.", section.PlainOf(kind).Name)
		}
		out.At = at.n + 1
	default:
		return out, errors.New("that is not something to do to a page")
	}
	if err != nil {
		return out, err
	}
	if on >= 0 {
		out.At = slices.IndexFunc(site.PartsOf(name, next, pages), func(p site.Part) bool { return p.On == on })
	}
	changes[target] = next
	return s.saveChange(p, name, target, read, do, was, changes, out)
}

// setFields sets the boxes of one part whose words are not what the page has.
func (s *Server) setFields(name, target string, pages map[string]any, form url.Values) (map[string]any, int, error) {
	next, _ := pages[target].(map[string]any)
	set := 0
	for _, key := range slices.Sorted(maps.Keys(form)) {
		path, isBox := strings.CutPrefix(key, "v.")
		if !isBox {
			continue
		}
		at, err := spotAt(name, pages, path)
		if err != nil {
			return nil, 0, err
		}
		if at.part.Page != target {
			return nil, 0, errPartGone
		}
		value := formText(form.Get(key))
		was, had := section.Get(pages[target], at.path)
		// The box of a blank is empty until somebody fills it in, and of a
		// headline nobody wrote too.
		if had && was == value || value == "" && (!had || blankOf(was) != "") {
			continue
		}
		if len(value) > maxTouched {
			return nil, 0, fmt.Errorf("“%s”: that is longer than fits in one place", section.FieldWords(at.where.Kind, at.where.Field))
		}
		if kind, isFile := section.FileKind(at.path); isFile && value != "" {
			var alt string
			if value, alt, err = s.libraryFile(value, kind); err != nil {
				return nil, 0, err
			}
			// The words for people who cannot see it change with it, unless
			// others were typed beside it.
			beside := at.path[:strings.LastIndexByte(at.path, '.')+1] + "alt"
			said, _ := section.Get(pages[target], beside)
			if typed, there := form["v."+path[:strings.LastIndexByte(path, '.')+1]+"alt"]; !there || typed[0] == "" || formText(typed[0]) == said {
				if with, werr := section.Set(next, beside, alt); werr == nil {
					next = with
				}
			}
		}
		if !leadsSomewhere(at.path, value) {
			return nil, 0, errNoSuchLink
		}
		if next, err = section.Set(next, at.path, value); err != nil {
			return nil, 0, fmt.Errorf("“%s”: %w", section.FieldWords(at.where.Kind, at.where.Field), err)
		}
		set++
	}
	return next, set, nil
}

var errNoSuchLink = errors.New("that address cannot be linked to. A link goes to a page of yours, like /contact, to a website, like https://example.com, or to tel: or mailto:")

// leadsSomewhere is false for a link no page would draw, so that nobody is
// left with a button that does nothing and no word of why.
func leadsSomewhere(path, value string) bool {
	return value == "" || kindOf(section.Editable{Path: path}) != "link" || tmpl.Linkable(value)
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

// saveChange writes a changed page into the draft and says what stands now.
// was is the draft it was made on, and changes the pages that are different.
func (s *Server) saveChange(p principal, name, target, read, do string, before map[string]any, changes map[string]map[string]any, out changed) (changed, error) {
	pages := maps.Clone(before)
	for _, changed := range slices.Sorted(maps.Keys(changes)) {
		next := changes[changed]
		if why := s.mayEdit(p, changed, next); why != "" {
			if changed != name {
				return out, fmt.Errorf("this part is kept on “%s”, and %s", changed, why)
			}
			return out, errors.New(why)
		}
		pages[changed] = next
		if s.CheckTypes == nil {
			continue
		}
		had := map[string]bool{}
		for _, f := range s.CheckTypes(map[string]any{changed: before[changed]}) {
			for _, problem := range f.Problems {
				had[problem.String()] = true
			}
		}
		// What was wrong before is not this change's doing, and whoever
		// touches a word is not made to mend the rest first.
		for _, f := range s.CheckTypes(map[string]any{changed: next}) {
			for _, problem := range f.Problems {
				if !had[problem.String()] {
					return out, errors.New("that cannot be saved: " + problem.String())
				}
			}
		}
	}
	message, was := fmt.Sprintf("%s on %s", changeWords[do], target), s.Store.GetRef(site.RefDraft)
	cid, joined, err := site.SaveDraftOver(s.Store, pages, plaintext.Clip(message, 200, "…"), p.Name, read)
	var clash *site.MergeConflict
	switch {
	case errors.As(err, &clash):
		return out, errors.New("somebody changed the same thing while you had this open, and theirs was kept. Look at the page as it is now, and change it again if you still want to")
	case err != nil:
		return out, err
	}
	s.byHand(p, was, cid)
	s.auditPub(p, "section.edit", "/"+target, map[string]string{"did": do})
	out.Base = cid
	if len(joined.TookTheirs) > 0 {
		out.Redraw = true
	}
	return s.whatCanGoBack(p, name, out), nil
}

// changeWords are what a change is called on Undo and in the history.
var changeWords = map[string]string{"words": "change words", "fields": "change words", "picture": "change a picture", "up": "move up", "down": "move down", "to": "move",
	"copy": "copy", "remove": "take away", "add": "add a part"}

// backWords is what Undo says it would take back: the change, without the name
// of the page it is on when that is the page being looked at.
func backWords(message, page string) string {
	return strings.TrimSuffix(strings.TrimPrefix(message, "take back: "), " on "+page)
}

func (s *Server) whatCanGoBack(p principal, name string, out changed) changed {
	if last, ok, err := site.LastChange(s.Store, p.Name, name); err == nil && ok {
		out.Undo = backWords(last.Message, name)
	}
	if last, ok, err := site.LastUndone(s.Store, p.Name, name); err == nil && ok {
		out.Redo = backWords(last.Message, name)
	}
	return out
}

// changeBack takes the person's last change to the page back, or puts it in
// again.
func (s *Server) changeBack(p principal, name string, again bool) (changed, error) {
	out := changed{At: -1, Page: name, Redraw: true}
	find, none, prefix := site.LastChange, "there is nothing of yours to take back on this page", "take back: "
	if again {
		find, none, prefix = site.LastUndone, "there is nothing to put back", ""
	}
	step, ok, err := find(s.Store, p.Name, name)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, errors.New(none)
	}
	was, err := pagesAtOrNone(s, step.Before)
	if err != nil {
		return out, err
	}
	// Taking back a change that began a page would take the page away: that is
	// done on Pages, where it is said.
	if _, before := was[name]; !before && !again {
		return out, errors.New("this is how the page began. To take the whole page away, use Pages")
	}
	for _, changed := range step.Pages {
		if why := s.mayEdit(p, changed, was[changed]); why != "" {
			return out, fmt.Errorf("that change was also to “%s”, and %s", changed, why)
		}
	}
	what, before := strings.TrimPrefix(step.Message, "take back: "), s.Store.GetRef(site.RefDraft)
	cid, err := site.TakeBack(s.Store, step, plaintext.Clip(prefix+what, 200, "…"), p.Name)
	if errors.Is(err, site.ErrChangedSince) {
		return out, errors.New("that cannot be taken back by itself: the same words were changed again since. The history has every version")
	}
	if err != nil {
		return out, err
	}
	s.byHand(p, before, cid)
	did := "undo"
	out.Say = "Taken back: " + backWords(what, name) + "."
	if again {
		did, out.Say = "redo", "Put back: "+backWords(what, name)+"."
	}
	s.auditPub(p, "section.edit", "/"+name, map[string]string{"did": did})
	out.Base = cid
	return s.whatCanGoBack(p, name, out), nil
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
