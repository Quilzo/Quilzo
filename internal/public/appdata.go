// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// An app_data section: what the people who use the app keep in it, on the
// app's own pages.
//
// /my/ shows a member their own records on a plain page of the program's.
// Here they are part of the page somebody designed, for everybody a rule
// shows them to: a team's board, the offers members made, a list of
// requests with who is on each. It is drawn by the server for whoever is
// asking, field by field as the rules say (memberdata.Reads, Changes), and
// it works with no script. With the site's small one (live.js), adding and
// changing do not leave the page, and what others do appears by itself.
//
// Every address that shows one is no-store: it is drawn for one person.

//go:embed appdata.css
var appCSS string

//go:embed appdata.html
var appHTML string

var appTemplate = template.Must(template.New("app").Parse(appHTML))

// appRows is how many are drawn at once, unless a section says, and the
// most it may say.
const (
	appRows    = 60
	appRowsMax = 200
	// appPrinted is how many a list for paper holds.
	appPrinted = 500
	// appNamesUpto is how many records are searched by whose they are: a
	// name is on its account, and each is a file to read.
	appNamesUpto = 1000
)

// appOn names the collections a page's app_data sections show.
func appOn(body any) []string {
	var out []string
	for _, d := range appSections(body) {
		if name, _ := d["name"].(string); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func appSections(body any) []map[string]any {
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	sections, _ := m["sections"].([]any)
	var out []map[string]any
	for _, s := range sections {
		sec, _ := s.(map[string]any)
		if d, ok := sec["app_data"].(map[string]any); ok {
			out = append(out, d)
		}
	}
	return out
}

// AppOn is a part of a page that shows what an app's people keep: the
// collection, and the word its part of the address starts with, which
// KEY=ID opens a record by and KEY-q searches it by.
type AppOn struct{ Collection, Key string }

// AppsOn is each such part of a page.
func AppsOn(body any) []AppOn {
	var out []AppOn
	for i, d := range appSections(body) {
		if name := textOf(d, "name"); name != "" {
			out = append(out, AppOn{name, appKey(name, i+1)})
		}
	}
	return out
}

func appKey(name string, index int) string {
	if index > 1 {
		return name + strconv.Itoa(index)
	}
	return name
}

// pageShowsData reports whether a published page carries an app_data
// section for a collection. Members' pages count for a member.
func (st *Site) pageShowsData(page, name string, member bool) bool {
	pages, _, err := st.pages()
	if err != nil {
		return false
	}
	body, ok := pages[page]
	if !ok && member {
		body, _, ok = st.memberPage(page)
	}
	return ok && slices.Contains(appOn(body), name)
}

// -- what a section asks for ----------------------------------------------

// appLook is one section's settings, read from the page.
type appLook struct {
	key    string // its address on the page: the collection, and a number past the first
	view   string
	asks   memberdata.Asked // when it shows figures or a chart (appchart.go)
	group  form.Field
	fields []string
	where  map[string][]string
	filter []string
	sort   string
	rows   int
	mine   bool
	add    bool
	button string
	empty  string
}

func textOf(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return strings.TrimSpace(s)
}

func namesOf(c *memberdata.Collection, v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if name, _ := x.(string); name != "" && !slices.Contains(out, name) {
			if _, ok := c.Field(name); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

func lookOf(c *memberdata.Collection, d map[string]any, index int) appLook {
	l := appLook{key: appKey(c.Name, index), view: textOf(d, "view"), sort: textOf(d, "sort"), button: textOf(d, "button"),
		empty: textOf(d, "empty"), mine: textOf(d, "whose") == "mine", add: d["add"] != false,
		fields: namesOf(c, d["fields"]), filter: namesOf(c, d["filters"]), rows: appRows, where: memberdata.WhereOf(d)}
	if a := c.Asks(d); len(a.Figures) > 0 {
		l.asks = a
		return l
	}
	if fl, ok := c.Field(textOf(d, "group")); ok && fl.Kind == form.Choice {
		l.group = fl
	}
	if l.view == "board" && l.group.Name == "" {
		// A board needs something to be in columns by; the first choice is it.
		for _, fl := range c.Fields {
			if fl.Kind == form.Choice {
				l.group = fl
				break
			}
		}
	}
	switch {
	case l.view == "board" && l.group.Name == "", !slices.Contains([]string{"board", "table", "cards", "list"}, l.view):
		l.view = "list"
	}
	if n, ok := d["rows"].(float64); ok && n >= 1 {
		l.rows = min(int(n), appRowsMax)
	}
	for k := range l.where {
		if _, ok := c.Field(k); !ok {
			delete(l.where, k)
		}
	}
	if l.button == "" {
		l.button = "Add"
	}
	return l
}

// -- what is drawn ----------------------------------------------------------

type appField struct {
	ID, Name, Label, Kind, Help, Value, Unit string
	// By is how the device helps fill it in (internal/memberdata, by.go).
	By string
	// Says is a number as it is read: its unit, its decimals.
	Says     string
	Required bool
	Choices  []string
	// Options are the records a field of the kind record chooses from, and
	// Href where the one it names is shown.
	Options []appOption
	Href    string
	// More says that not all of them are there to choose from.
	More bool
	// File is the file it holds, when it is one; Accept and Takes are what
	// it may be sent, for the browser and for a person.
	File          *appFile
	Accept, Takes string
}

type appItem struct {
	ID, Title, By, When, Href string
	Own, Held                 bool
	// Waits is for a decision of whoever looks.
	Waits  bool
	Fields []appField
	// Cover is the first picture it holds, which a card begins with.
	Cover *appField
	// Quick is the one field moved on from the list itself, with the mark
	// of what it was.
	Quick *appField
	Was   string
}

type appColumn struct {
	Name, Label string
	Items       []appItem
}

type appOption struct {
	Value, Label string
	On           bool
}

type appFilter struct {
	Param, Label string
	Options      []appOption
}

type appForm struct {
	Fields            []appField
	Button, Was, Told string
	SeenBy            string
	Open              bool
}

// Files reports whether it asks for a file, which is sent another way.
func (f *appForm) Files() bool {
	return slices.ContainsFunc(f.Fields, func(f appField) bool { return f.Kind == appFileField })
}

// NameFrom is the field one that waits on a device is called by.
func (f *appForm) NameFrom() string { return nameFrom(f.Fields) }

type appView struct {
	Key, Action, Page, With, Live, Clear, SignIn string
	Title                                        string
	Board, Table, Cards                          bool
	Columns                                      []appColumn
	Items                                        []appItem
	Heads                                        []string
	Total, Shown                                 int
	More, Problem, Done, Empty, Note             string
	Add                                          *appForm
	One                                          *appItem
	Edit                                         *appForm
	Deletes                                      bool
	// Past is what the one record said before, and Under the records that
	// belong to it.
	Past  []appStep
	Under []appUnder
	// Within is what the list is narrowed to by where somebody came from, and
	// Waiting how many of it wait for whoever looks, with where those are.
	Within    []appOf
	Waiting   int
	WaitsAt   string
	WaitsOnly bool
	// Fig is its figures or its chart, instead of the records.
	Fig           *figView
	SignInSays    string
	Query         string
	Filters       []appFilter
	Sorts         []appOption
	Tools, Sample bool
	// Away is on a device that keeps the page for when there is no
	// connection; Offline is that one may be added then, and Who the mark of
	// whoever looks (appaway.go).
	Away, Offline bool
	// Remind is the button that has this device remind them, when it may.
	Remind *appRemind
	// Scans is that one may be found by its code. Print is the whole list,
	// for paper, and PrintAt where that is.
	Scans, Print bool
	PrintAt      string
	Who          string
	Honeypot     string
	// At is the page's address, and Last what the table's last column says
	// it is, when it has one.
	At, Last string
}

// appPair is one record with the section it is in, for a template.
type appPair struct {
	V *appView
	I appItem
}

// Of is it, in this section.
func (v *appView) Of(it appItem) appPair { return appPair{v, it} }

// appTyped is what somebody had written when it was not taken, for the page
// that is drawn again with their words still in it.
type appTyped struct {
	coll, key, id, problem string
	values                 map[string]string
}

type appTypedKey struct{}

// sentBack reports whether this request draws a page again for somebody
// whose writing was not taken, which is answered as that and not as a page.
func sentBack(r *http.Request) bool {
	t, _ := r.Context().Value(appTypedKey{}).(*appTyped)
	b, _ := r.Context().Value(bookTypedKey{}).(*bookTyped)
	return t != nil || b != nil || formBack(r) != nil
}

var appDone = map[string]string{"added": "Added.", "changed": "Saved.", "deleted": "Deleted.",
	"held": "Added. A person looks at it before others see it."}

// appDataFor draws an app_data section for one request.
func (st *Site) appDataFor(r *http.Request) func(map[string]any, int, string, map[string]string) tmpl.Markup {
	return func(d map[string]any, index int, page string, args map[string]string) tmpl.Markup {
		if r.Header.Get(CopyHeader) != "" {
			return appSays("This part works on the site itself, and not in a copy of it.")
		}
		c, ok := st.ownedCollection(textOf(d, "name"))
		if !ok {
			return appSays("Nothing is kept here yet.")
		}
		titled(d, c)
		m, in := st.signedIn(r)
		if !in {
			m = member.Member{}
		}
		typed, _ := r.Context().Value(appTypedKey{}).(*appTyped)
		look := lookOf(c, d, index)
		if st.MemberData.Tried && len(look.asks.Figures) > 0 {
			// Until somebody in the try has added one, there is nothing to count.
			if kept, err := st.MemberData.Store.All(c.Name); err != nil || len(kept) == 0 {
				return st.appDataSample(d, index, page, args)
			}
		}
		return st.drawApp(c, look, m, page, args, typed, isForDevice(r))
	}
}

// titled heads a part nobody gave a heading with what is kept there.
func titled(d map[string]any, c *memberdata.Collection) {
	if textOf(d, "title") == "" {
		d["title"] = c.Title
	}
}

func appSays(text string) tmpl.Markup {
	out, _ := tmpl.Drawn(appTemplate, &appView{Note: text})
	return out
}

// drawApp draws one section for m, who is nobody when they have no id.
func (st *Site) drawApp(c *memberdata.Collection, l appLook, m member.Member, page string, args map[string]string, typed *appTyped, device bool) tmpl.Markup {
	v := &appView{Key: l.key, Action: "/app/" + c.Name, Page: page, At: PagePath(page), Title: c.Title, With: appWith(l.key, args),
		Empty: l.empty, Honeypot: form.Honeypot, Done: appDone[args[l.key+"-done"]],
		Offline: st.Offline && c.Offline, Who: appMark(m.ID)}
	if typed != nil && typed.coll == c.Name && typed.key == l.key {
		v.Problem, v.Done = typed.problem, ""
	} else {
		typed = nil
	}
	if device {
		if !st.awayForm(v, c, l, readerOf(m), st.linking(m)) {
			return appSays("What is here is shown when there is a connection.")
		}
		return drawnApp(v)
	}
	here := PagePath(page)
	v.Remind = st.remindButton(c, m)
	if m.ID == "" && (len(c.Shared(false)) == 0 || l.mine || st.mayAdd(c)) {
		v.SignIn, v.SignInSays = accountAt(here, l.key), "Sign in to take part"
	}
	recs, version, unread, err := st.MemberData.Store.Look(c.Name)
	recs = c.WorkedAll(recs, st.formsNow())
	if err != nil {
		v.Problem = "This could not be read just now. Please try again soon."
	}
	if unread > 0 && m.ID != "" && v.Problem == "" {
		v.Problem = fmt.Sprintf("%d could not be read, so what is shown here is not everything.", unread)
	}
	if len(l.asks.Figures) > 0 {
		v.SignIn = ""
		st.drawFigures(v, c, l, recs, m)
		v.Live = st.appLive(c, page, m, version)
		return drawnApp(v)
	}
	names := map[string]string{}
	by := func(owner string) string {
		if !c.Signed || owner == m.ID {
			return ""
		}
		if n, ok := names[owner]; ok {
			return n
		}
		if who, err := st.Members.Store.Get(owner); err == nil {
			names[owner] = who.Name
		} else {
			names[owner] = ""
		}
		return names[owner]
	}
	links := st.linking(m)
	if id := args[l.key]; id != "" {
		for _, r := range recs {
			if r.ID == id && len(c.Reads(r, readerOf(m))) > 0 {
				st.drawOne(v, c, l, r, m, here, by, typed, links)
				v.Live = st.appLive(c, page, m, version)
				return drawnApp(v)
			}
		}
		if v.Problem == "" {
			v.Problem = "That is not here any more, or is not shown to you."
		}
	}
	st.drawList(v, c, l, recs, m, here, args, by, links)
	if m.ID != "" && l.add && !v.Print {
		if fields := c.Creates(readerOf(m)); len(fields) > 0 {
			f := &appForm{Button: l.button, Told: c.TellingOf(st.MemberData.sentOn(c)), SeenBy: c.SeenBy()}
			var values map[string]string
			if typed != nil && typed.id == "" {
				values, f.Open = typed.values, true
			} else if of := addedTo(c, l.key, args); len(of) > 0 {
				values, f.Open = of, true
			}
			f.Fields = appAsked(l.key+"-add", links.choices(c, appFields(c, fields, values)))
			v.Add = f
		}
	}
	v.Live = st.appLive(c, page, m, version)
	return drawnApp(v)
}

func drawnApp(v *appView) tmpl.Markup {
	out, err := tmpl.Drawn(appTemplate, v)
	if err != nil {
		return appSays("This could not be drawn just now.")
	}
	return out
}

// accountAt is where somebody signs in and comes back from to a part of a page.
func accountAt(here, key string) string {
	return "/account?next=" + url.QueryEscape(here+"#app-"+key)
}

// PagePath is where a page is served.
func PagePath(name string) string {
	if name == "index" {
		return "/"
	}
	return "/" + name
}

func (st *Site) mayAdd(c *memberdata.Collection) bool {
	return len(c.Creatable()) > 0
}

func (st *Site) appLive(c *memberdata.Collection, page string, m member.Member, version string) string {
	if version == "" || m.ID == "" && !st.openOn(c, page) {
		return ""
	}
	return "/live/app/" + c.Name + "/" + page
}

// openOn is whether somebody who has not signed in is shown anything of a
// collection on a page: records, or totals the page has.
func (st *Site) openOn(c *memberdata.Collection, page string) bool {
	return len(c.Shared(false)) > 0 || st.appTotals(c, page, false) != ""
}

// appWith is this section's part of the address, without what is only true
// once: what a form sends along so whoever pressed it comes back to the
// same search, order and place.
func appWith(key string, args map[string]string) string {
	q := url.Values{}
	for k, val := range args {
		if (k == key || strings.HasPrefix(k, key+"-")) && k != key+"-done" && len(val) <= 200 {
			q.Set(k, val)
		}
	}
	return q.Encode()
}

func appHref(here, key string, args map[string]string, set ...string) string {
	q, _ := url.ParseQuery(appWith(key, args))
	for i := 0; i+1 < len(set); i += 2 {
		if set[i+1] == "" {
			q.Del(set[i])
		} else {
			q.Set(set[i], set[i+1])
		}
	}
	if len(q) == 0 {
		return here + "#app-" + key
	}
	return here + "?" + q.Encode() + "#app-" + key
}

// appAsked gives each field of a form its own id on the page.
func appAsked(form string, fields []appField) []appField {
	for i := range fields {
		fields[i].ID = form + "-" + fields[i].Name
	}
	return fields
}

func appFields(c *memberdata.Collection, names []string, values map[string]string) []appField {
	var out []appField
	for _, n := range names {
		fl, ok := c.Field(n)
		if !ok {
			continue
		}
		label := fl.Label
		if label == "" {
			label = fl.Name
		}
		kind, choices := c.Gives(n)
		f := appField{Name: fl.Name, Label: label, Kind: string(kind), Help: fl.Help, Value: values[fl.Name],
			Required: fl.Required, Choices: choices, Unit: fl.Unit, By: fl.By}
		if fl.Kind == form.File {
			f.Accept, f.Takes = fl.AcceptTypes(), fl.Takes()
		}
		out = append(out, f)
	}
	return out
}

// Shown is a value as somebody reads it.
func (f appField) Shown() string {
	switch f.Kind {
	case string(form.Agree):
		if f.Value != "" {
			return "Yes"
		}
		return "No"
	case string(form.Date):
		if t, err := time.Parse(time.DateOnly, f.Value); err == nil {
			return t.Format("2 January 2006")
		}
	}
	return cmp.Or(f.Says, f.Value)
}

// Lines is a longer answer's paragraphs.
func (f appField) Lines() []string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(f.Value, "\r\n", "\n"), "\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (st *Site) drawItem(c *memberdata.Collection, l appLook, r memberdata.Record, m member.Member, by func(string) string, links *linker) appItem {
	reads := c.Reads(r, readerOf(m))
	it := appItem{ID: r.ID, Own: r.Owner == m.ID && m.ID != "", Held: r.Held, When: r.Created.Format("2 January 2006"), By: by(r.Owner)}
	fields := withFiles(c, r, appFields(c, reads, r.Values))
	for i, f := range fields {
		fl, _ := c.Field(f.Name)
		fields[i].Says = memberdata.Written(fl, f.Value, st.siteLang())
		if fl.Kind == form.Record && f.Value != "" {
			fields[i].Says, fields[i].Href = links.says(fl.In, f.Value)
		}
	}
	it.Waits = c.Waits(r, readerOf(m))
	if at := slices.IndexFunc(fields, func(f appField) bool { return f.Kind != appFileField && f.Kind != appLinkField }); at >= 0 {
		it.Title = strings.TrimSpace(fields[at].Shown())
		fields = slices.Delete(fields, at, at+1)
	}
	if it.Title == "" {
		it.Title = it.When
	}
	if l.group.Name != "" && slices.Contains(c.Changes(r, readerOf(m)), l.group.Name) {
		q := appFields(c, []string{l.group.Name}, r.Values)[0]
		it.Quick, it.Was = &q, c.MarkFor(r, readerOf(m), []string{l.group.Name})
	}
	it.Fields = fields
	return it
}

func (st *Site) drawOne(v *appView, c *memberdata.Collection, l appLook, r memberdata.Record, m member.Member, here string,
	by func(string) string, typed *appTyped, links *linker) {
	q, _ := url.ParseQuery(v.With)
	q.Del(l.key)
	v.Clear = here + "#app-" + l.key
	if len(q) > 0 {
		v.Clear = here + "?" + q.Encode() + "#app-" + l.key
	}
	it := st.drawItem(c, l, r, m, by, links)
	it.Quick = nil
	v.One = &it
	v.Deletes = it.Own && c.OwnerDeletes()
	if may := c.Changes(r, readerOf(m)); len(may) > 0 {
		values, open := r.Values, false
		if typed != nil && typed.id == r.ID {
			values, open = typed.values, true
		}
		v.Edit = &appForm{Fields: appAsked(l.key+"-edit", links.choices(c, withFiles(c, r, appFields(c, may, values)))), Button: "Save",
			Was: c.MarkFor(r, readerOf(m), may), Open: open || it.Waits}
		if it.Own {
			v.Edit.Told, v.Edit.SeenBy = c.TellingOf(st.MemberData.sentOn(c)), c.SeenBy()
		}
	}
	v.Past = st.pastOf(c, r, m, links)
	v.Under = links.under(c, r)
}

func (st *Site) drawList(v *appView, c *memberdata.Collection, l appLook, recs []memberdata.Record, m member.Member, here string,
	args map[string]string, by func(string) string, links *linker) {
	type row struct {
		r     memberdata.Record
		reads []string
	}
	query := strings.ToLower(strings.TrimSpace(args[l.key+"-q"]))
	v.Query = strings.TrimSpace(args[l.key+"-q"])
	picked := map[string]string{}
	filters := l.filter
	if len(filters) == 0 {
		for _, fl := range c.Fields {
			if fl.Kind == form.Choice && (l.view != "board" || fl.Name != l.group.Name) && l.where[fl.Name] == nil {
				filters = append(filters, fl.Name)
			}
		}
	}
	for _, f := range filters {
		if want := args[l.key+"-is-"+f]; want != "" {
			picked[f] = want
		}
	}
	// Those of one other record: a project's tasks, from its own page.
	for _, fl := range c.Links() {
		if id := args[l.key+"-is-"+fl.Name]; id != "" {
			picked[fl.Name] = id
			says, _ := links.says(fl.In, id)
			v.Within = append(v.Within, appOf{labelOf(fl), says, l.key + "-is-" + fl.Name, id})
		}
	}
	waits := args[l.key+"-waits"] != ""
	var rows []row
	seen := map[string]bool{}
	total := 0
	for _, r := range recs {
		if l.mine && (m.ID == "" || r.Owner != m.ID) {
			continue
		}
		reads := c.Reads(r, readerOf(m))
		if len(reads) == 0 {
			continue
		}
		has := func(f string, want ...string) bool { return slices.Contains(reads, f) && c.Fits(r, f, want) }
		fits := true
		for f, want := range l.where {
			fits = fits && has(f, want...)
		}
		if !fits {
			continue
		}
		total++
		for _, f := range reads {
			seen[f] = true
		}
		if c.Waits(r, readerOf(m)) {
			v.Waiting++
		} else if waits {
			fits = false
		}
		for f, want := range picked {
			fits = fits && has(f, want)
		}
		if fits && query != "" {
			fits = slices.ContainsFunc(reads, func(f string) bool { return strings.Contains(strings.ToLower(links.word(c, f, r.Values[f])), query) }) ||
				c.Signed && len(recs) <= appNamesUpto && strings.Contains(strings.ToLower(by(r.Owner)), query)
		}
		if fits {
			rows = append(rows, row{r, reads})
		}
	}
	order := args[l.key+"-by"]
	if order == "" {
		order = l.sort
	}
	field, back := strings.CutPrefix(order, "-")
	if fl, ok := c.Field(field); ok && seen[field] {
		// By what each is shown to say: the place of one whose answer is
		// not shown would tell it.
		says := func(x row) string {
			if slices.Contains(x.reads, field) {
				return x.r.Values[field]
			}
			return ""
		}
		fl.Kind, fl.Choices = c.Gives(field)
		slices.SortStableFunc(rows, func(a, b row) int { return byField(fl, says(a), says(b), back) })
	} else if order == "oldest" {
		slices.Reverse(rows)
	} else {
		order = "newest"
	}

	if waits {
		v.WaitsOnly = true
	} else if v.Waiting > 0 {
		v.WaitsAt = appHref(here, l.key, args, l.key, "", l.key+"-from", "", l.key+"-waits", "yes")
	}
	v.Total, v.Tools = total, total > 3 || waits || v.Query != "" || len(picked) > 0
	at, _ := strconv.Atoi(args[l.key+"-from"])
	if at < 0 || at >= len(rows) {
		at = 0
	}
	upto := min(at+l.rows, len(rows))
	if v.Scans = slices.ContainsFunc(c.Fields, func(f form.Field) bool { return f.By == memberdata.ByScan && seen[f.Name] }); v.Scans && total > 0 {
		v.Tools = true
	}
	if args[l.key+"-print"] != "" {
		// Everything there is to read, on paper: a table, and no buttons.
		at, upto = 0, min(len(rows), appPrinted)
		v.Print, v.Tools, l.view = true, false, "table"
		v.PrintAt = appHref(here, l.key, args, l.key, "", l.key+"-print", "")
		if upto < len(rows) {
			v.Problem = fmt.Sprintf("The first %d of %d are here. Find fewer to print the rest.", upto, len(rows))
		}
	} else if len(rows) > 0 {
		v.PrintAt = appHref(here, l.key, args, l.key, "", l.key+"-from", "", l.key+"-print", "yes")
	}
	if upto < len(rows) && !v.Print {
		v.More = appHref(here, l.key, args, l.key, "", l.key+"-from", strconv.Itoa(upto))
	}
	v.Shown = len(rows)
	only := l.fields
	for _, x := range rows[at:upto] {
		it := st.drawItem(c, l, x.r, m, by, links)
		it.Href = appHref(here, l.key, args, l.key, x.r.ID)
		kept := it.Fields[:0:0]
		for _, f := range it.Fields {
			switch {
			case len(only) > 0 && !slices.Contains(only, f.Name), f.Name == l.group.Name && l.view == "board":
			case f.Kind == appLinkField && picked[f.Name] != "":
			case f.Value == "" && l.view != "table" && f.Kind != string(form.Agree):
			case len(l.where[f.Name]) == 1:
			default:
				kept = append(kept, f)
			}
		}
		if at := slices.IndexFunc(kept, func(f appField) bool { return f.File != nil && f.File.Picture && f.By != memberdata.BySign }); at >= 0 && l.view != "table" {
			cover := kept[at]
			it.Cover, kept = &cover, slices.Delete(kept, at, at+1)
		}
		it.Fields = kept
		v.Items = append(v.Items, it)
	}
	switch l.view {
	case "board":
		v.Board = true
		columns := map[string]int{}
		for _, name := range l.group.Choices {
			columns[name] = len(v.Columns)
			v.Columns = append(v.Columns, appColumn{Name: name, Label: name})
		}
		var unset []appItem
		for i, it := range v.Items {
			x := rows[at+i]
			if col, ok := columns[x.r.Values[l.group.Name]]; ok && slices.Contains(x.reads, l.group.Name) {
				v.Columns[col].Items = append(v.Columns[col].Items, it)
			} else {
				unset = append(unset, it)
			}
		}
		if len(unset) > 0 {
			v.Columns = append([]appColumn{{Label: "Not set", Items: unset}}, v.Columns...)
		}
	case "table":
		v.Table = true
		v.tabled(c, l, seen)
		if !l.mine {
			v.Last = "Whose"
		} else if slices.ContainsFunc(v.Items, func(it appItem) bool { return it.Quick != nil }) {
			v.Last = "Change"
		}
	case "cards":
		v.Cards = true
	}
	v.tools(c, l, filters, picked, seen, order, args)
}

// tabled gives a table its columns: every field somebody is shown of any
// row, so each row has a cell for each.
func (v *appView) tabled(c *memberdata.Collection, l appLook, seen map[string]bool) {
	first := ""
	var names []string
	for _, fl := range c.Fields {
		switch {
		case !seen[fl.Name], len(l.where[fl.Name]) == 1:
		case first == "" && fl.Kind != form.File && fl.Kind != form.Record:
			// Its row begins with it, whatever is declared before it.
			first = fl.Name
			v.Heads = slices.Insert(v.Heads, 0, appFields(c, []string{fl.Name}, nil)[0].Label)
		case len(l.fields) > 0 && !slices.Contains(l.fields, fl.Name):
		default:
			names = append(names, fl.Name)
			v.Heads = append(v.Heads, appFields(c, []string{fl.Name}, nil)[0].Label)
		}
	}
	for i := range v.Items {
		all := appFields(c, names, nil)
		for j := range all {
			for _, f := range v.Items[i].Fields {
				if f.Name == all[j].Name {
					all[j] = f
				}
			}
		}
		v.Items[i].Fields = all
	}
}

func (v *appView) tools(c *memberdata.Collection, l appLook, filters []string, picked map[string]string, seen map[string]bool,
	order string, args map[string]string) {
	for _, f := range filters {
		_, choices := c.Gives(f)
		if !seen[f] || len(choices) == 0 {
			continue
		}
		x := appFilter{Param: l.key + "-is-" + f, Label: appFields(c, []string{f}, nil)[0].Label}
		for _, choice := range choices {
			x.Options = append(x.Options, appOption{Value: choice, Label: choice, On: picked[f] == choice})
		}
		v.Filters = append(v.Filters, x)
	}
	v.Sorts = []appOption{{"newest", "Newest first", order == "newest"}, {"oldest", "Oldest first", order == "oldest"}}
	for _, fl := range c.Fields {
		if !seen[fl.Name] || fl.Kind == form.Para || fl.Kind == form.Agree || fl.Kind == form.File || fl.Kind == form.Record {
			continue
		}
		label := appFields(c, []string{fl.Name}, nil)[0].Label
		v.Sorts = append(v.Sorts, appOption{fl.Name, label, order == fl.Name})
		if order == "-"+fl.Name {
			v.Sorts = append(v.Sorts, appOption{order, label + ", the other way", true})
		}
	}
	if len(picked) > 0 || v.Query != "" || v.WaitsOnly {
		v.Clear = appHref(PagePath(v.Page), l.key, map[string]string{})
	}
}

// byField orders two answers of one kind. One not given is last, whichever
// way.
func byField(fl form.Field, a, b string, back bool) int {
	if a == "" || b == "" {
		return cmp.Compare(b2i(a == ""), b2i(b == ""))
	}
	n := 0
	switch fl.Kind {
	case form.Number:
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		n = cmp.Compare(x, y)
	case form.Choice:
		n = cmp.Compare(slices.Index(fl.Choices, a), slices.Index(fl.Choices, b))
	default:
		n = cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	}
	if back {
		return -n
	}
	return n
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// -- what is sent -----------------------------------------------------------

// appCreate answers POST /app/COLLECTION: a new record, from a page that
// shows them.
func (st *Site) appCreate(w http.ResponseWriter, r *http.Request) {
	c, m, files, back, ok := st.appWrite(w, r)
	if !ok {
		return
	}
	fields := c.Creates(readerOf(m))
	if len(fields) == 0 {
		privately(w)
		http.Error(w, "this site does not take these from its members", http.StatusForbidden)
		return
	}
	once := r.PostForm.Get(appOnce)
	if !memberdata.ValidOnce(once) {
		once = ""
	}
	if rec, there := st.MemberData.Store.Sent(c.Name, m.ID, once); there {
		back.to(w, r, "", addedAs(rec))
		return
	}
	taken, err := c.Take(fields, memberdata.Sent{Values: sent(r), Files: files}, nil)
	var rec memberdata.Record
	there := false
	if err == nil {
		err = st.linking(m).fit(c, taken, nil)
	}
	if err == nil {
		rec, there, err = st.MemberData.Store.AddOnce(c, m.ID, taken, once)
	}
	if err == nil && !st.stillMember(m.ID) {
		_, _ = st.MemberData.Store.Erase([]memberdata.Record{rec})
		st.ownedAudit("memberdata.create", m.ID, c.Name, false)
		privately(w)
		http.Error(w, "this account was deleted, so nothing was kept", http.StatusForbidden)
		return
	}
	st.ownedAudit("memberdata.create", m.ID, c.Name, err == nil)
	if err != nil {
		back.again(st, w, r, c, "", againWith(err, files))
		return
	}
	if !there {
		st.appTell("added", c.Name, rec.ID)
	}
	back.to(w, r, "", addedAs(rec))
}

// addedAs is what somebody is told of one they added.
func addedAs(r memberdata.Record) string {
	if r.Held {
		return "held"
	}
	return "added"
}

// appChange answers POST /app/COLLECTION/ID: a change to one somebody may
// change, or its owner deleting it.
func (st *Site) appChange(w http.ResponseWriter, r *http.Request) {
	c, m, files, back, ok := st.appWrite(w, r)
	if !ok {
		return
	}
	rec, err := st.MemberData.Store.Get(c.Name, r.PathValue("id"))
	if err != nil || len(c.Reads(rec, readerOf(m))) == 0 {
		// Nobody's, or one they are not shown: the same answer.
		back.again(st, w, r, c, "", errors.New("that is not here any more"))
		return
	}
	if r.PostForm.Get(AppDo) == "delete" {
		if rec.Owner != m.ID || !c.OwnerDeletes() {
			privately(w)
			http.Error(w, "this is not yours to delete", http.StatusForbidden)
			return
		}
		_, err := st.MemberData.Store.Erase([]memberdata.Record{rec})
		st.ownedAudit("memberdata.erase", m.ID, c.Name, err == nil)
		if err != nil {
			back.again(st, w, r, c, rec.ID, errors.New("that could not be deleted just now"))
			return
		}
		back.to(w, r, "", "deleted")
		return
	}
	fields := c.Changes(rec, readerOf(m))
	if only := r.PostForm.Get(appOnly); only != "" {
		if !slices.Contains(fields, only) {
			fields = nil
		} else {
			fields = []string{only}
		}
	}
	if len(fields) == 0 {
		privately(w)
		http.Error(w, "this is not yours to change", http.StatusForbidden)
		return
	}
	taken, err := c.Take(fields, memberdata.Sent{Values: sent(r), Files: files}, &rec)
	if err == nil {
		err = st.linking(m).fit(c, taken, &rec)
	}
	if err == nil {
		_, err = st.MemberData.Store.Put(c, rec, readerOf(m), taken, r.PostForm.Get(AppWas))
	}
	st.ownedAudit("memberdata.change", m.ID, c.Name, err == nil)
	if errors.Is(err, memberdata.ErrChanged) {
		err = errors.New("somebody changed this while you were writing. What you wrote is still in the form, and saving again keeps it")
	}
	if err != nil {
		back.again(st, w, r, c, rec.ID, againWith(err, files))
		return
	}
	st.appTell("changed", c.Name, rec.ID)
	back.to(w, r, r.PostForm.Get(appStay), "changed")
}

// appWrite is what every write passes first: this site's own page, somebody
// signed in and within their limit, and a page that shows the collection.
// It answers what was sent for the fields that are files with them.
func (st *Site) appWrite(w http.ResponseWriter, r *http.Request) (*memberdata.Collection, member.Member, map[string]form.Upload, appBack, bool) {
	var none member.Member
	c, ok := st.ownedCollection(r.PathValue("collection"))
	if !ok {
		http.NotFound(w, r)
		return nil, none, nil, appBack{}, false
	}
	if _, until, off := st.shielded("member-records"); off {
		st.resting(w, r, "Changing this", until)
		return nil, none, nil, appBack{}, false
	}
	m, in := st.signedIn(r)
	if !in && waited(r) {
		privately(w)
		http.Error(w, "sign in to send this", http.StatusUnauthorized)
		return nil, none, nil, appBack{}, false
	}
	if !in && st.sameSite(r) {
		// Read for where to come back to, once they have signed in. What
		// comes with files is not: this reads no such body.
		r.Body = http.MaxBytesReader(w, r.Body, form.MaxSubmission)
		_ = r.ParseForm()
		next := "/"
		if page := r.PostForm.Get(AppPage); st.pageShowsData(page, c.Name, true) {
			next = PagePath(page)
		}
		http.Redirect(w, r, "/account?next="+url.QueryEscape(next), http.StatusSeeOther)
		return nil, none, nil, appBack{}, false
	}
	files, ok := st.ownedWrite(w, r, c, m, in)
	if !ok {
		return nil, none, nil, appBack{}, false
	}
	if r.PostForm.Get(form.Honeypot) != "" {
		st.signal(FormSpam, "app:"+c.Name, r)
		privately(w)
		http.Error(w, "that could not be taken", http.StatusBadRequest)
		return nil, none, nil, appBack{}, false
	}
	if who := r.PostForm.Get(appWho); who != "" && who != appMark(m.ID) {
		privately(w)
		http.Error(w, "this was written by somebody else, who has since signed out: open the page again", http.StatusConflict)
		return nil, none, nil, appBack{}, false
	}
	back := appBack{page: r.PostForm.Get(AppPage), key: r.PostForm.Get(AppKey), with: r.PostForm.Get(appKept)}
	if !st.pageShowsData(back.page, c.Name, true) || !strings.HasPrefix(back.key, c.Name) || len(back.key) > len(c.Name)+3 {
		http.NotFound(w, r)
		return nil, none, nil, appBack{}, false
	}
	return c, m, files, back, true
}

// What a part's own forms send beside what somebody types. No field's name
// has a hyphen in it, so a field called page, or do, is not taken for one.
const (
	AppPage = "app-page" // the page it is on
	AppKey  = "app-key"  // the part of the page
	AppWas  = "app-was"  // what the record said when the form was drawn
	AppDo   = "app-do"   // delete, and nothing else
	appKept = "app-with" // the rest of the page's address
	appOnly = "app-only" // the one field a small form changes
	appStay = "app-stay" // the record to come back to
)

// appBack is where somebody goes once what they sent is done with.
type appBack struct{ page, key, with string }

func (b appBack) args() map[string]string {
	q, _ := url.ParseQuery(b.with)
	args := map[string]string{}
	for k := range q {
		args[k] = q.Get(k)
	}
	return args
}

func (b appBack) to(w http.ResponseWriter, r *http.Request, open, done string) {
	if waited(r) {
		answerAway(w, done)
		return
	}
	privately(w)
	http.Redirect(w, r, appHref(PagePath(b.page), b.key, b.args(), b.key, open, b.key+"-done", done), http.StatusSeeOther)
}

// again draws the page somebody sent this from, with what they wrote still
// in the form and what was wrong with it.
func (b appBack) again(st *Site, w http.ResponseWriter, r *http.Request, c *memberdata.Collection, id string, why error) {
	typed := &appTyped{coll: c.Name, key: b.key, id: id, problem: strings.TrimRight(forVisitor(why), ".") + ".", values: sent(r)}
	if first, n := utf8.DecodeRuneInString(typed.problem); n > 0 {
		typed.problem = string(unicode.ToUpper(first)) + typed.problem[n:]
	}
	if waited(r) {
		privately(w)
		http.Error(w, typed.problem, http.StatusUnprocessableEntity)
		return
	}
	at, err := url.Parse(appHref(PagePath(b.page), b.key, b.args(), b.key, id))
	if err != nil {
		http.Error(w, typed.problem, http.StatusUnprocessableEntity)
		return
	}
	next := r.Clone(context.WithValue(r.Context(), appTypedKey{}, typed))
	next.Method, next.URL, next.Body = http.MethodGet, at, http.NoBody
	next.Header.Del("If-None-Match")
	privately(w)
	st.page(w, next)
}

func (st *Site) appTell(what, coll, id string) {
	if st.MemberData.Notify != nil {
		st.MemberData.Notify(what, coll, id)
	}
}

func (st *Site) appStylesheet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(appCSS))
}

// WithApp links that stylesheet from a drawn page that shows an app's data,
// wherever the page is drawn: the site, a preview of the draft, and a link
// that shares one.
func WithApp(html string, body any) string {
	if len(appOn(body)) == 0 {
		return html
	}
	return insertBeforeHead(html, `<link rel="stylesheet" href="/app.css">`)
}

// AppStylesheet is what draws an app's data on a page, for the admin's
// preview of one.
func AppStylesheet() string { return appCSS }

// appVersion is a word for what one person is shown of a collection now, so
// a page of theirs is told of what they can see and of nothing else.
func (st *Site) appVersion(c *memberdata.Collection, who memberdata.Reader) string {
	recs, _, _, err := st.MemberData.Store.Look(c.Name)
	if err != nil {
		return ""
	}
	h := sha256.New()
	for _, r := range recs {
		if fields := c.Reads(r, who); len(fields) > 0 {
			h.Write([]byte(r.ID + r.Mark(fields)))
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// appTotals is the totals of a page as they are shown now, for whoever may
// not read what they are from: they change when a new one is shown, and not
// when a record does.
func (st *Site) appTotals(c *memberdata.Collection, page string, signedIn bool) string {
	pages, _, _ := st.pages()
	body, ok := pages[page]
	if !ok && signedIn {
		body, _, _ = st.memberPage(page)
	}
	out := ""
	for _, d := range appSections(body) {
		if a := c.Asks(d); a.Totals && textOf(d, "name") == c.Name {
			for _, f := range a.Figures {
				if c.CheckTotal(f.Question, signedIn) == nil {
					x, _ := st.MemberData.Store.Total(c, f.Question)
					out += x.AsOf.String()
				}
			}
		}
	}
	return out
}

// appLives streams what changes of a collection for one person:
// GET /live/app/COLLECTION/PAGE.
func (st *Site) appLives(w http.ResponseWriter, r *http.Request) {
	name, page, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/live/app/"), "/")
	c, ok := st.ownedCollection(name)
	m, in := st.signedIn(r)
	if !ok || r.Method != http.MethodGet || !st.pageShowsData(page, name, in) || !in && !st.openOn(c, page) {
		http.NotFound(w, r)
		return
	}
	id := ""
	if in {
		id = m.ID
	}
	last, was := "", ""
	st.stream(w, r, func() string {
		// Whose records these are is asked again as it goes: an account
		// that has signed out, and a rule that has changed.
		if now, ok := st.ownedCollection(name); ok {
			c = now
		} else {
			return was
		}
		who := memberdata.Visitor
		if id != "" {
			m, err := st.Members.Store.Get(id)
			if err != nil {
				return was
			}
			who = readerOf(m)
		}
		_, version, _, err := st.MemberData.Store.Look(name)
		if err != nil || version == last {
			return was
		}
		last, was = version, st.appVersion(c, who)+st.appTotals(c, page, in)
		return was
	})
}

// appDataSample draws an app_data section where nobody is asking: a
// preview, and the checks a page passes before it is published. The rows
// are made up from what a record holds.
func (st *Site) appDataSample(d map[string]any, index int, page string, _ map[string]string) tmpl.Markup {
	var c *memberdata.Collection
	if st.MemberData != nil && st.MemberData.Set != nil {
		if set, err := st.MemberData.Set(); err == nil {
			c, _ = set.Get(textOf(d, "name"))
		}
	}
	if c == nil {
		return appSays("What people keep here is shown once it is published.")
	}
	titled(d, c)
	if err := c.CheckAsks(d); err != nil {
		return appSays("This cannot be shown: " + err.Error() + ".")
	}
	l := lookOf(c, d, index)
	if len(l.asks.Figures) > 0 {
		v := &appView{Key: l.key, Title: c.Title, Sample: true}
		v.sampleFigures(c, l)
		return drawnApp(v)
	}
	const me = "sample"
	shown := *c
	shown.Signed = false
	var recs []memberdata.Record
	fields := c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Read)
	for i := range 4 {
		rec := memberdata.Record{ID: fmt.Sprintf("%032x", i+1), Collection: c.Name, Owner: me, Values: map[string]string{},
			Created: time.Date(2026, 5, 20-i, 9, 0, 0, 0, time.UTC)}
		for _, f := range fields {
			fl, _ := c.Field(f)
			rec.Values[f] = sampleOf(fl, i)
		}
		for f, want := range l.where {
			if len(want) == 0 {
				continue
			}
			rec.Values[f] = want[i%len(want)]
		}
		recs = append(recs, c.Worked(rec, rec.Created))
	}
	v := &appView{Key: l.key, Page: page, At: PagePath(page), Title: c.Title, Sample: true, Action: "/app/" + c.Name}
	st.drawList(v, &shown, l, recs, member.Member{ID: me}, PagePath(page), map[string]string{}, func(string) string { return "" }, &linker{sample: true})
	made := func(it *appItem) {
		it.Href = "#app-" + l.key
		for i, f := range it.Fields {
			if fl, _ := c.Field(f.Name); fl.Kind == form.File {
				it.Fields[i].File = sampleFile(fl)
			}
		}
		if it.Cover == nil && !v.Table {
			if at := slices.IndexFunc(it.Fields, func(f appField) bool { return f.File != nil && f.File.Picture }); at >= 0 {
				cover := it.Fields[at]
				it.Cover, it.Fields = &cover, slices.Delete(it.Fields, at, at+1)
			}
		}
	}
	for i := range v.Items {
		if !v.Board {
			made(&v.Items[i])
		}
	}
	for i := range v.Columns {
		for j := range v.Columns[i].Items {
			made(&v.Columns[i].Items[j])
		}
	}
	if ask := c.Creatable(); len(ask) > 0 && l.add {
		v.Add = &appForm{Fields: appAsked(l.key+"-add", appFields(c, ask, nil)), Button: l.button, Told: c.Told(), SeenBy: c.SeenBy()}
	}
	return drawnApp(v)
}

func sampleOf(fl form.Field, i int) string {
	switch fl.Kind {
	case form.Choice:
		return fl.Choices[i%len(fl.Choices)]
	case form.Number:
		return strconv.Itoa((i + 1) * 10)
	case form.Date:
		return time.Date(2026, 6, 1+i*3, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	case form.Agree:
		if i%2 == 0 {
			return ""
		}
		return "yes"
	case form.Email:
		return "somebody@example.com"
	case form.Para:
		return "A few words about it, as somebody might write them."
	case form.File:
		return "example"
	case form.Record:
		return strconv.Itoa(i%2 + 1)
	}
	switch fl.By {
	case memberdata.ByScan:
		return "50123450000" + strconv.Itoa(17+i)
	case memberdata.ByPlace:
		return "51.50335, -0.1196" + strconv.Itoa(i%10)
	}
	label := strings.TrimRight(fl.Label, " ?:.")
	if label == "" {
		label = fl.Name
	}
	return fmt.Sprintf("%s %d", label, i+1)
}
