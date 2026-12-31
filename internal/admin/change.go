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
	"html"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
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
	// ID is its own name on the page that keeps it, "" while it has none.
	ID string `json:"id,omitempty"`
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
	// AltPath is where the words this page has for a picture are.
	AltPath string `json:"alt,omitempty"`
	// Changed is a box that was refused because the page says something else
	// there by now, and Theirs what it says.
	Changed bool   `json:"-"`
	Theirs  string `json:"-"`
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
		if list, _ := kept.(map[string]any)[section.Field].([]any); at.At < len(list) {
			part.ID = section.IDOf(list[at.At])
		}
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
			if sort, _ := section.FileKind(c.Path); sort == string(media.Image) {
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
	back := s.whatCanGoBack(p, name, pages, changed{})
	st.Undo, st.Redo = back.Undo, back.Redo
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
// somebody wrote in it is in its boxes again, and beside each what the page
// says there by now when that is something else.
func (s *Server) renderChange(w http.ResponseWriter, r *http.Request, p principal, name, base string, names []string, pages map[string]any, list bool, typed url.Values, problem string) {
	data := map[string]any{"Title": "Change a page", "Principal": p, "Nav": "change", "Pages": names, "Page": name, "List": list,
		"Message": r.URL.Query().Get("m"), "Error": problem, "Script": "/change.js", "Assist": s.Assist != nil, "Blocks": reusable(name, pages), "Press": rand.Text()}
	if len(names) > 0 {
		st := s.changeStateOf(p, name, base, pages)
		wrote, left := s.wroteIn(name, pages, typed)
		put := func(fields []changeField) {
			for i := range fields {
				if v, ok := wrote[fields[i].Path]; ok {
					fields[i].Value, fields[i].Blank, fields[i].Changed, fields[i].Theirs = v.Value, "", v.Changed, v.Theirs
				}
			}
		}
		put(st.Top)
		for _, part := range st.Parts {
			put(part.Fields)
		}
		data["Left"] = left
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
		was, had := section.Get(then[at.part.Page], at.path)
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
		says, _ := section.Get(pages[at.part.Page], at.path)
		wrote[now] = changeField{Value: value, Changed: says != was && says != value, Theirs: says}
	}
	return wrote, left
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
	// Clash is "changed" when the page says something else by now in the place
	// that was written in, which Theirs has, and "gone" when the place is.
	Clash  string `json:"clash,omitempty"`
	Theirs string `json:"theirs,omitempty"`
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
}

// errPageGone is for a page that is not there to change.
var errPageGone = errors.New("that page is not there any more")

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
		out = changed{Error: sentenceCase(err.Error()) + ".", At: -1}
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
		case errors.Is(err, errPartGone):
			out.Clash, out.Kept = "gone", r.PostForm.Get("value")
		default:
			out.Kept = r.PostForm.Get("value")
		}
	}
	if !asked && err != nil {
		if base, pages, mine, derr := s.draftFor(p); derr == nil && mine[name] != nil {
			s.renderChange(w, r, p, name, base, slices.Sorted(maps.Keys(mine)), pages, true, r.PostForm, out.Error)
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

var errPartGone = errors.New("that part of the page is not there any more. This is how the page stands now")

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
	typed := slices.ContainsFunc(slices.Collect(maps.Keys(form)), func(k string) bool { return strings.HasPrefix(k, "v.") })
	if do == "undo" || do == "redo" || do == "go" {
		// Words typed and not saved are the last thing somebody did, so they
		// are saved, and are what Undo takes back.
		if typed {
			first := maps.Clone(form)
			first.Set("do", "fields")
			first.Del("path")
			saved, err := s.change(p, name, first)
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
	// The page may have been drawn before the version this is made on: the
	// screen saves again before the page it shows has come back.
	if drawn := form.Get("drawn"); drawn != "" && drawn != read {
		then, err := site.PagesAt(s.Store, drawn)
		if err != nil {
			return out, errPartGone
		}
		if path, err = movedTo(name, then, pages, path); err != nil {
			return out, err
		}
		if do == "to" {
			to, err := movedTo(name, then, pages, section.Field+"."+form.Get("to"))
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
		if now, _ := section.Get(pages[at.part.Page], at.path); formText(seen[0]) != formText(now) {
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
	changes, was := map[string]map[string]any{}, pages
	if typed {
		if changes, err = s.setFields(name, pages, form); err != nil {
			return out, err
		}
		if len(changes) > 0 {
			pages = maps.Clone(pages)
			for kept, with := range changes {
				pages[kept] = with
			}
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
		// Every box of the list: what differs is changed.
		if len(changes) == 0 {
			out.Say, out.Base = "Nothing was different, so nothing was saved.", read
			return s.whatCanGoBack(p, name, pages, out), nil
		}
		out.Say = savedWords
		return s.saveChange(p, name, "", read, do, once, was, changes, out)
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
		if !leadsSomewhere(at.path, value) {
			return out, errNoSuchLink
		}
		if next, err = section.Set(body, at.path, value); err != nil {
			return out, err
		}
		out.Now, _ = section.Get(next, at.path)
		out.Say = savedWords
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
		// old ones describe another. One behind a part has none, and what
		// stands beside it is about the picture in front.
		if said := strings.TrimSpace(form.Get("alt")); said != "" {
			alt = said
		}
		if with, werr := section.Set(next, besidePicture(at.path), alt); kind == string(media.Image) && werr == nil {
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

// savedWords is what is said of words that were saved.
const savedWords = "Saved."

// besidePicture is where the words for a picture are kept.
func besidePicture(path string) string { return path[:strings.LastIndexByte(path, '.')+1] + "alt" }

// setFields sets the boxes whose words are not what the page has, and answers
// the pages that are different by it: this one, and those that keep a part of it.
func (s *Server) setFields(name string, pages map[string]any, form url.Values) (map[string]map[string]any, error) {
	next := map[string]map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(form)) {
		path, isBox := strings.CutPrefix(key, "v.")
		if !isBox {
			continue
		}
		at, err := spotAt(name, pages, path)
		if err != nil {
			return nil, err
		}
		kept := at.part.Page
		value := formText(form.Get(key))
		was, had := section.Get(pages[kept], at.path)
		// The box of a blank is empty until somebody fills it in, and of a
		// headline nobody wrote too.
		if had && formText(was) == value || value == "" && (!had || blankOf(was) != "") {
			continue
		}
		label := section.FieldWords(at.where.Kind, at.where.Field)
		if utf8.RuneCountInString(value) > maxTouched {
			return nil, fmt.Errorf("“%s”: that is longer than fits in one place", label)
		}
		if next[kept] == nil {
			next[kept], _ = pages[kept].(map[string]any)
		}
		if kind, isFile := section.FileKind(at.path); isFile && value != "" {
			var alt string
			if value, alt, err = s.libraryFile(value, kind); err != nil {
				return nil, fmt.Errorf("“%s”: %w", label, err)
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
		if !leadsSomewhere(at.path, value) {
			return nil, fmt.Errorf("“%s”: %w", label, errNoSuchLink)
		}
		if next[kept], err = section.Set(next[kept], at.path, value); err != nil {
			return nil, fmt.Errorf("“%s”: %w", label, err)
		}
	}
	return next, nil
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
	message := fmt.Sprintf("%s on %s", changeWords["words"], strings.Join(words, ", "))
	if target != "" {
		if message = fmt.Sprintf("%s on %s", changeWords[do], target); len(words) > 0 {
			message += ", and words on " + strings.Join(words, ", ")
		}
	}
	was := s.Store.GetRef(site.RefDraft)
	cid, joined, err := site.SaveDraftOnce(s.Store, pages, plaintext.Clip(message, 200, "…"), p.Name, read, once)
	var clash *site.MergeConflict
	var again *site.PressedBefore
	switch {
	case errors.As(err, &again):
		// It was done, and the answer did not arrive.
		out.Base, out.Redraw = again.Commit, true
		return s.whatCanGoBack(p, name, pages, out), nil
	case errors.As(err, &clash):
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
var changeWords = map[string]string{"words": "change words", "picture": "change a picture", "up": "move up", "down": "move down", "to": "move",
	"copy": "copy", "remove": "take away", "add": "add a part"}

const (
	takenBack = "take back: "
	putBack   = "put back: "
)

// backWords is what Undo says it would take back: the change, without the name
// of the page it is on when that is the page being looked at.
func backWords(message, page string) string {
	return strings.TrimSuffix(plainMessage(message), " on "+page)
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
	if last, ok, err := site.LastChange(s.Store, p.Name, on...); err == nil && ok {
		out.Undo = backWords(last.Message, name)
	}
	if last, ok, err := site.LastUndone(s.Store, p.Name, on...); err == nil && ok {
		out.Redo = backWords(last.Message, name)
	}
	return out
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
		out.Base, out.Say = cid, "Taken back: "+backWords(c.Message, name)+"."
		if strings.HasPrefix(c.Message, putBack) {
			out.Say = "Put back: " + backWords(c.Message, name) + "."
		}
		if now, err := site.PagesAt(s.Store, cid); err == nil {
			pages = now
		}
		return s.whatCanGoBack(p, name, pages, out), nil
	}
	if done := site.Pressed(s.Store, p.Name, once); done != "" {
		return did(done)
	}
	find, none, prefix, verb := site.LastChange, "there is nothing of yours to take back on this page", takenBack, "undo"
	if again {
		find, none, prefix, verb = site.LastUndone, "there is nothing to put back", putBack, "redo"
	}
	step, ok, err := find(s.Store, p.Name, shownOn(name, pages)...)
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
	if _, before := was[name]; !before {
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
