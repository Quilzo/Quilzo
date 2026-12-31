// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/logo"
	"github.com/quilzo/quilzo/internal/material"
	"github.com/quilzo/quilzo/internal/tidy"
)

//go:embed desk.html
var pageHTML string

//go:embed desk.css
var pageCSS []byte

//go:embed desk.js
var pageJS []byte

// maxRows is how many files of a group are listed at first, and how many more
// each time somebody asks. The group's count is of all of them.
const maxRows = 200

// ident is a name for something on the page that stays the same while the
// page changes, whatever the folder is called.
func ident(kind, s string) string { return "i" + mark([]byte(kind+"\x00"+s)) }

// room is how many files of a list are shown now. The lock is held.
func (d *Desk) room(list string) int { return maxRows + d.rows[list] }

var page = template.Must(template.New("desk").Funcs(template.FuncMap{
	"icon": func(name string) template.HTML { return template.HTML(icons.SVG(name, "rounded")) }, // #nosec G203 -- the program's own drawings
	"logo": func(id string) template.HTML { return template.HTML(logo.Word(id)) },                // #nosec G203 -- the same
	"base": func(s string) string { return path.Base(s) },
	"dir": func(s string) string {
		if d := path.Dir(s); d != "." {
			return strings.ReplaceAll(d, "/", " › ")
		}
		return ""
	},
	"files": files,
	"size":  size,
	"add":   func(a, b int) int { return a + b },
	"pair": func(page *view, it any) any {
		return struct {
			Page *view
			It   any
		}{page, it}
	},
	"place": func(s string) string {
		return strings.NewReplacer("/{year}", "", "/{month}", "", "/", " › ").Replace(s)
	},
	"id": ident,
	"list": func(name string, more int) any {
		return struct {
			Name string
			More int
		}{name, more}
	},
	"papers": func(n int) string {
		if n == 1 {
			return "1 paper"
		}
		return strconv.Itoa(n) + " papers"
	},
}).Parse(pageHTML))

func mark(b []byte) string {
	h := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(h[:6])
}

var styles = append([]byte(material.Tokens+logo.CSS), pageCSS...)

var cssMark, jsMark = mark(styles), mark(pageJS)

// view is what the page is drawn from.
type view struct {
	Key, At, CSS, JS  string
	Screen            string // "talk", "did" or "sorter"
	Name              string
	Hello, Offer      string
	Auto, Off, Cleans bool
	Busy              bool
	Mood, Word        string
	Version           int
	Loose             int
	Turns             []turnView
	Talks             []fromBefore
	Runs              []*runView
	Unread            bool
	Rules             []ruleView
	Talking           bool
	Home              *homeView
	Note              string // what came of the last press, on a page without the talk
	Web               *webView
	Install           bool // Quilzo is offered to be put on this PC
	Most              int
}

// webView is the person's web app, as this screen speaks of it.
type webView struct {
	There bool
	Name  string
}

// homeView is how the computer keeps Quilzo.
type homeView struct{ Kept, Evenings bool }

type turnView struct {
	turn
	Plan   *planView
	Work   *workView
	Done   *runView
	Unsure *unsureView
	Hits   []hitView
	Last   bool
	Auto   bool
	Offer  bool
	Back   *runView // the last run, where something of it can be put back
}

type planView struct {
	Count, Seen, Unknown, Stay int
	Groups                     []groupView
	Why                        []whyView
	Name                       string
}

type groupView struct {
	Folder, Icon, Note string
	Count, More        int
	On                 bool
	Files              []fileView
}

type fileView struct {
	Name, To, Why string
	Stay          bool
}

type whyView struct {
	Why   string
	Names []string
	More  int
	List  string // its name, to ask for more of it
}

type workView struct {
	Say string
	N   int
}

type runView struct {
	ID, When, By          string
	Put, Back, Stay, Lost int
	Total                 int
	Groups                []doneGroup
	Stays                 []whyView
	Name                  string
	Cut                   bool
	One                   string
	Gone                  []string
	Folder                string
	Left                  []whyView // what was looked at and left, and why
	LeftN, Unknown        int
	Missed                bool // one was not where it was put, when it was wanted back
}

type doneGroup struct {
	Folder, Icon string
	Count, More  int
	Files        []doneFile
}

type doneFile struct {
	N              int
	Name, To, Now  string
	State, Said    string
	Moved, IsThere bool
}

type unsureView struct {
	Name, Kind, When, Size, Begins, Icon string
	Picture                              bool
	N, Of                                int
	Folders                              []string
	Put, To, PutTo, Learned              string
	Words                                []string
	End                                  bool
	Count                                int
}

type hitView struct {
	Name, Folder, Icon, When, Size string
	Opens                          bool
}

type ruleView struct {
	Name, To, Icon string
	Called, Says   []string
	Kinds          string
	On, Own        bool
}

// Handler answers the pages. Whoever can reach it can move the person's
// files, so it belongs in a window of this program (internal/window), which
// nothing else can ask.
func (d *Desk) Handler() http.Handler {
	mux := http.NewServeMux()
	file := func(kind string, b []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", kind)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /desk.css", file("text/css; charset=utf-8", styles))
	mux.HandleFunc("GET /quilzo-ui.woff2", file("font/woff2", material.Font))
	mux.HandleFunc("GET /desk.js", file("text/javascript; charset=utf-8", pageJS))
	mux.HandleFunc("GET /{$}", d.show)
	mux.HandleFunc("GET /did", d.show)
	mux.HandleFunc("GET /sorter", d.show)
	mux.HandleFunc("GET /wait", d.wait)
	mux.HandleFunc("GET /peek", d.peek)
	for name, fn := range d.acts() {
		mux.HandleFunc("POST /"+name, d.act(fn))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guard(w.Header())
		mux.ServeHTTP(w, r)
	})
}

// guard says to the web view what the pages here may do.
func guard(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
}

func (d *Desk) show(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Part") == "" && r.URL.RawQuery != "told" { // a page opened anew has nothing to tell of
		d.mu.Lock()
		d.since = 0
		d.mu.Unlock()
	}
	d.draw(w, r.URL.Path)
}

// wait answers with the page when it is another than the one that asks has,
// or after a while. Only a page that shows work being done asks.
func (d *Desk) wait(w http.ResponseWriter, r *http.Request) {
	have, _ := strconv.Atoi(r.URL.Query().Get("v"))
	end := time.NewTimer(20 * time.Second)
	defer end.Stop()
	d.mu.Lock()
	for d.version == have {
		c := d.changed
		d.mu.Unlock()
		select {
		case <-c:
		case <-end.C:
			d.draw(w, r.URL.Query().Get("at"))
			return
		case <-r.Context().Done():
			return
		}
		d.mu.Lock()
	}
	d.mu.Unlock()
	d.draw(w, r.URL.Query().Get("at"))
}

// act does what a form asks, for a page this program drew, and answers with
// the page that asked.
func (d *Desk) act(fn func(url.Values) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "that could not be read", http.StatusBadRequest)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("key")), []byte(d.key)) != 1 {
			http.Error(w, "this page is from before Quilzo was started again; open it once more", http.StatusForbidden)
			return
		}
		at := r.PostForm.Get("at")
		if at != "/did" && at != "/sorter" {
			at = "/"
		}
		d.mu.Lock()
		if d.since = 0; at != "/" {
			d.since = d.last + 1
		}
		if err := fn(r.PostForm); err != nil {
			d.add(turn{Say: "That did not work: " + plain(err) + "."})
		}
		d.mu.Unlock()
		if r.Header.Get("X-Part") == "" {
			if at != "/" {
				at += "?told"
			}
			http.Redirect(w, r, at, http.StatusSeeOther)
			return
		}
		d.draw(w, at)
	}
}

// acts are the things a page can ask for. Each holds the lock.
func (d *Desk) acts() map[string]func(url.Values) error {
	return map[string]func(url.Values) error{
		"say": func(f url.Values) error { d.said(f.Get("text")); return nil },
		"new": func(url.Values) error {
			d.leave()
			d.shut()
			d.talk = talk{At: d.o.Now()}
			d.touch()
			return nil
		},
		"more": func(f url.Values) error {
			if len(f.Get("list")) < 20 && len(d.rows) < 1000 {
				d.rows[f.Get("list")] += maxRows
			}
			d.touch()
			return nil
		},
		"talk":  func(f url.Values) error { return d.open(f.Get("id")) },
		"look":  func(f url.Values) error { d.look(f.Get("again") != "", nil); return nil },
		"do":    func(url.Values) error { d.do(); return nil },
		"drop":  func(url.Values) error { d.drop(); return nil },
		"group": func(f url.Values) error { return d.flip(f.Get("folder"), "") },
		"stay":  func(f url.Values) error { return d.flip("", f.Get("name")) },
		"stop": func(url.Values) error {
			if d.work != nil {
				d.work.stop()
			}
			return nil
		},
		"back": func(f url.Values) error {
			var which []int
			for _, s := range f["n"] {
				n, err := strconv.Atoi(s)
				if err != nil || n < 0 {
					return errors.New("no such file")
				}
				which = append(which, n)
			}
			d.back(f.Get("run"), which)
			return nil
		},
		"unsure": func(url.Values) error { d.unsure(); return nil },
		"put":    func(f url.Values) error { return d.put(f.Get("name"), f.Get("folder")) },
		"skip":   func(f url.Values) error { return d.skip(f.Get("name")) },
		"learn":  func(f url.Values) error { return d.learn(f.Get("word"), f.Get("folder")) },
		"find":   func(f url.Values) error { d.find(f.Get("words"), f.Get("inside") != ""); return nil },
		"open":   func(f url.Values) error { return d.shell(f.Get("name"), true) },
		"where":  func(f url.Values) error { return d.shell(f.Get("name"), false) },
		"folder": func(f url.Values) error { return d.shell(f.Get("name"), false) },
		"auto": func(f url.Values) error {
			return d.change(func(s *settings) { s.Auto = f.Get("on") != "" })
		},
		"hold": func(f url.Values) error {
			if f.Get("on") != "" && d.work != nil {
				d.work.stop()
			}
			return d.change(func(s *settings) { s.Off = f.Get("on") != "" })
		},
		"cleaner": func(url.Values) error {
			if d.o.Shell == nil {
				return errors.New("this setting is one of Windows")
			}
			return d.o.Shell.CleanSetting()
		},
		"web": func(f url.Values) error {
			defer d.touch()
			return d.studio(f.Get("to"), f.Get("wish"))
		},
		"keep": func(url.Values) error { return d.home(Home.Keep) },
		"install": func(f url.Values) error {
			if f.Get("on") == "" {
				return d.change(func(s *settings) { s.NoHome = true })
			}
			if err := d.home(Home.Keep); err != nil {
				return err
			}
			d.add(turn{Say: "Quilzo is on this PC now. You find it in the Start menu, under Q. The file you downloaded is not needed any more.", Card: "jobs"})
			return nil
		},
		"gone": func(url.Values) error { return d.home(Home.Leave) },
		"evening": func(f url.Values) error {
			return d.home(func(h Home) error { return h.SetEvenings(f.Get("on") != "") })
		},
		"rule": func(f url.Values) error { return d.rule(f.Get("name"), f.Get("on") != "") },
	}
}

// home asks the computer to keep Quilzo in another way. The lock is held.
func (d *Desk) home(do func(Home) error) error {
	if d.o.Home == nil {
		return errors.New("only an installed Quilzo on Windows can do this")
	}
	defer d.touch()
	return do(d.o.Home)
}

// flip switches a group, or one file, between going and staying.
func (d *Desk) flip(folder, name string) error {
	if d.plan == nil {
		return errors.New("that list is no longer open; look again")
	}
	if folder != "" {
		d.plan.off[folder] = !d.plan.off[folder]
	} else {
		d.plan.stay[name] = !d.plan.stay[name]
	}
	d.touch()
	return nil
}

// unsure begins with the files nobody could tell, one after another.
func (d *Desk) unsure() {
	begin := func(p *plan) {
		if p.at >= len(p.asked) { // those that were passed over can be asked about once more
			p.asked, p.at = nil, 0
			for _, l := range p.base.Left {
				if l.Why == tidy.Unknown {
					p.asked = append(p.asked, l.Name)
				}
			}
		}
		if p.at >= len(p.asked) {
			d.add(turn{Say: "There is no file left that I could not tell."})
			return
		}
		d.asked()
		d.add(turn{Card: "unsure"})
	}
	if d.plan != nil {
		begin(d.plan)
		return
	}
	d.look(false, begin)
}

func (d *Desk) put(name, folder string) error {
	if d.plan == nil {
		return errors.New("that list is no longer open; look again")
	}
	folder = strings.TrimSpace(folder)
	next, err := d.folder.Put(d.plan.base, name, folder)
	if err != nil {
		return err
	}
	p := d.plan
	p.base = next
	// A folder that was to stay gets this file and no other.
	for _, m := range next.Moves {
		if g := group(m); m.From == name && p.off[g] {
			for _, o := range next.Moves {
				if group(o) == g {
					p.stay[o.From] = true
				}
			}
			delete(p.off, g)
		}
	}
	delete(p.stay, name)
	p.next(name)
	p.put, p.to, p.words, p.learned = name, folder, tidy.Words(name), ""
	d.touch()
	return nil
}

func (d *Desk) skip(name string) error {
	if d.plan == nil {
		return errors.New("that list is no longer open; look again")
	}
	d.plan.next(name)
	d.plan.put = ""
	d.touch()
	return nil
}

// next goes on to the file after this one.
func (p *plan) next(name string) {
	if p.at < len(p.asked) && p.asked[p.at] == name {
		p.at++
	}
}

// learn keeps a rule from where the person just put a file.
func (d *Desk) learn(word, folder string) error {
	if d.plan == nil || d.plan.put == "" || d.plan.to != folder || !slices.Contains(d.plan.words, word) {
		return errors.New("that file was put somewhere else since")
	}
	all := append(slices.Clone(d.set.Own), tidy.Starter()...)
	next, err := tidy.Learn(all, word, folder)
	if err != nil {
		return err
	}
	if err := d.change(func(s *settings) { s.Own = slices.Clone(next[:len(next)-len(tidy.Starter())]) }); err != nil {
		return err
	}
	d.plan.words, d.plan.learned = nil, word
	return nil
}

// rule turns one on or off. One the person taught is forgotten instead.
func (d *Desk) rule(name string, on bool) error {
	return d.change(func(s *settings) {
		s.Own = slices.DeleteFunc(s.Own, func(r tidy.Rule) bool { return r.Name == name && !on })
		s.Not = slices.DeleteFunc(s.Not, func(n string) bool { return n == name })
		if !on && slices.ContainsFunc(tidy.Starter(), func(r tidy.Rule) bool { return r.Name == name }) {
			s.Not = append(s.Not, name)
		}
	})
}

// shell opens a file or shows where it is.
func (d *Desk) shell(name string, open bool) error {
	if d.o.Shell == nil {
		return errors.New("files can be opened only on Windows")
	}
	if name == "" {
		return d.o.Shell.Show(d.folder.Dir())
	}
	p, err := d.where(name)
	if err != nil {
		return fmt.Errorf("“%s” is no longer there", path.Base(name))
	}
	if open {
		if !canOpen(name) {
			return errors.New("I open pictures, papers, sound and films, and no file that could start a program")
		}
		return d.o.Shell.Open(p)
	}
	return d.o.Shell.Show(p)
}

// pictures a page can show, told by how the file begins.
var pictures = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

const maxPicture = 12 << 20

// peek gives the picture of a file being asked about.
func (d *Desk) peek(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !filepath.IsLocal(name) {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(d.folder.Dir())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxPicture || !tidy.Here(fi) {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPicture))
	kind := http.DetectContentType(b)
	if err != nil || !slices.Contains(pictures, kind) || points(b) == 0 || points(b) > maxPoints {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(b)
}

func (d *Desk) draw(w http.ResponseWriter, at string) {
	d.mu.Lock()
	v := d.see(at)
	d.mu.Unlock()
	var b bytes.Buffer
	if err := page.Execute(&b, v); err != nil {
		http.Error(w, "this page could not be drawn", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b.Bytes())
}

// see gathers what a page shows. The lock is held.
func (d *Desk) see(at string) *view {
	now := d.o.Now()
	v := &view{Key: d.key, At: "/", CSS: cssMark, JS: jsMark, Screen: "talk", Name: d.o.Name, Auto: d.set.Auto,
		Off: d.set.Off, Busy: d.work != nil, Version: d.version, Talks: d.talks(), Most: maxSaid}
	if d.o.Studio != nil {
		there, name := d.o.Studio.Made()
		v.Web = &webView{there, name}
	}
	switch {
	case d.work != nil:
		v.Mood = "work"
	case len(d.talk.Turns) > 0 && slices.Contains([]string{"done", "back"}, d.talk.Turns[len(d.talk.Turns)-1].Card):
		v.Mood = "done"
	}
	v.Word = v.Mood
	v.Cleans = d.o.Shell != nil && d.o.Shell.Cleans()
	// Windows' planner is slow to ask, so it is asked only where it is shown.
	if last := len(d.talk.Turns) - 1; d.o.Home != nil && (at == "/sorter" || at == "/" && d.set.Auto && last >= 0 && d.talk.Turns[last].Card == "done") {
		v.Home = &homeView{d.o.Home.Kept(), d.o.Home.Evenings()}
	}
	if at != "/" {
		v.Note = d.told()
	}
	switch at {
	case "/did":
		v.At, v.Screen, v.Unread = at, "did", d.unread
		for _, id := range d.order {
			v.Runs = append(v.Runs, d.run(d.runs[id], 0))
		}
		return v
	case "/sorter":
		v.At, v.Screen = at, "sorter"
		v.Rules = d.ruleViews()
		return v
	}
	switch h := now.Hour(); {
	case h >= 5 && h < 12:
		v.Hello = "Good morning."
	case h >= 12 && h < 18:
		v.Hello = "Good afternoon."
	default:
		v.Hello = "Good evening."
	}
	v.Talking = len(d.talk.Turns) > 0
	if !v.Talking {
		v.Loose, v.Word = d.loose(), "hello"
		v.Install = d.o.Home != nil && !d.set.NoHome && !d.o.Home.Kept()
	}
	for i, t := range d.talk.Turns {
		v.Turns = append(v.Turns, d.turn(t, i == len(d.talk.Turns)-1))
	}
	return v
}

// told is what came of what was last pressed, in one sentence, for a page
// that does not show the talk it is written in.
func (d *Desk) told() string {
	if d.since == 0 {
		return ""
	}
	for i := len(d.talk.Turns) - 1; i >= 0 && d.talk.Turns[i].ID >= d.since; i-- {
		t := d.talk.Turns[i]
		r := d.runs[t.Run]
		switch {
		case t.Card == "work":
			return ""
		case t.Say != "":
			return t.Say
		case t.Card == "back" && r != nil:
			if one := d.run(r, t.One).One; one != "" {
				return "“" + one + "” is back where it was."
			}
			if n := r.Count(tidy.Moved); n > 0 {
				return files(r.Count(tidy.Back)) + " put back. " + files(n) + " could not be."
			}
			return "All " + strconv.Itoa(r.Count(tidy.Back)) + " are back where they were."
		}
	}
	return ""
}

func (d *Desk) turn(t turn, last bool) turnView {
	v := turnView{turn: t, Last: last, Auto: d.set.Auto}
	switch t.Card {
	case "plan":
		if d.plan == nil || d.plan.turn != t.ID {
			v.Card, v.Say = "", "I looked at the folder here. That list is closed now."
			break
		}
		v.Plan = d.planView()
	case "work":
		if d.work == nil || d.work.turn != t.ID {
			v.Card, v.Say = "", "This was cut off here."
			break
		}
		v.Work = d.working()
	case "unsure":
		if d.plan == nil {
			break
		}
		v.Unsure = d.unsureView()
	case "done", "back", "cut":
		r := d.runs[t.Run]
		if r == nil {
			v.Card, v.Say = "", "What I did here is no longer in the log."
			break
		}
		v.Done = d.run(r, t.One)
		v.Offer = t.Card == "done" && last && !d.set.Auto && v.Done.Put > 0
		if t.Card == "done" {
			why := map[string][]string{}
			for _, l := range r.Left {
				if why[l.Why] = append(why[l.Why], l.Name); l.Why == tidy.Unknown {
					v.Done.Unknown++
				}
			}
			v.Done.Left, v.Done.LeftN = d.whys(why, "left"+r.ID), len(r.Left)
		}
	case "canback":
		if len(d.order) > 0 {
			if r := d.runs[d.order[0]]; r.Count(tidy.Moved) > 0 {
				v.Back = d.run(r, 0)
			}
		}
	case "found":
		for _, name := range t.Found {
			h := hitView{Name: name, Icon: iconFor(name), Opens: canOpen(name)}
			if fi, err := os.Lstat(filepath.Join(d.folder.Dir(), filepath.FromSlash(name))); err == nil {
				h.When, h.Size = day(fi.ModTime(), d.o.Now()), size(fi.Size())
				v.Hits = append(v.Hits, h)
			}
		}
	}
	return v
}

func (d *Desk) working() *workView {
	w := &workView{N: d.work.n}
	switch d.work.kind {
	case "look":
		w.Say = "I am looking at your " + d.o.Name + "."
	case "move":
		w.Say = "I am putting the files away."
	case "back":
		w.Say = "I am putting them back."
	case "read":
		w.Say = "I am looking inside the papers."
	}
	return w
}

func (d *Desk) planView() *planView {
	p := d.plan
	v := &planView{Seen: p.base.Seen, Name: d.o.Name}
	at := map[string]int{}
	for _, m := range p.base.Moves {
		g := group(m)
		i, ok := at[g]
		if !ok {
			i = len(v.Groups)
			at[g] = i
			gv := groupView{Folder: g, Icon: d.iconOf(g), On: !p.off[g]}
			if g == Copies {
				gv.Note = "The same to the last letter as another file. I delete none."
			}
			v.Groups = append(v.Groups, gv)
		}
		gv := &v.Groups[i]
		stay := p.stay[m.From]
		if !stay {
			gv.Count++
		}
		if gv.On && !stay {
			v.Count++
		}
		if len(gv.Files) < d.room(ident("d", g)) {
			gv.Files = append(gv.Files, fileView{m.From, m.To, m.Why, stay})
		} else {
			gv.More++
		}
	}
	sort.SliceStable(v.Groups, func(i, j int) bool {
		if a, b := v.Groups[i].Folder == Copies, v.Groups[j].Folder == Copies; a != b {
			return b
		}
		return v.Groups[i].Count > v.Groups[j].Count
	})
	why := map[string][]string{}
	for _, l := range p.base.Left {
		if l.Why == tidy.Unknown {
			v.Unknown++
		}
		why[l.Why] = append(why[l.Why], l.Name)
	}
	v.Stay = len(p.base.Left)
	v.Why = d.whys(why, "plan")
	return v
}

func (d *Desk) whys(m map[string][]string, of string) []whyView {
	var out []whyView
	for w, names := range m {
		v := whyView{Why: w, Names: names, List: ident(of, w)}
		if n := d.room(v.List); len(names) > n {
			v.Names, v.More = names[:n], len(names)-n
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := len(out[i].Names)+out[i].More, len(out[j].Names)+out[j].More
		return a > b || a == b && out[i].Why < out[j].Why
	})
	return out
}

func (d *Desk) run(r *tidy.Run, one int) *runView {
	when := day(r.At, d.o.Now())
	if r.By == byItself {
		when += ", by myself"
	}
	v := &runView{ID: r.ID, When: when, Put: r.Count(tidy.Moved), Back: r.Count(tidy.Back),
		Stay: r.Count(tidy.Stayed), Lost: r.Count(tidy.Lost), Total: len(r.Moves), Name: d.o.Name}
	at := map[string]int{}
	why := map[string][]string{}
	for _, m := range r.Moves {
		if m.N == one-1 {
			v.One = m.From
		}
		switch m.State {
		case tidy.Stayed:
			why[m.Said] = append(why[m.Said], m.From)
			continue
		case tidy.Lost:
			v.Gone = append(v.Gone, m.From)
			continue
		}
		g := group(m.Move)
		i, ok := at[g]
		if !ok {
			i = len(v.Groups)
			at[g] = i
			v.Groups = append(v.Groups, doneGroup{Folder: g, Icon: d.iconOf(g)})
		}
		gv := &v.Groups[i]
		if m.State == tidy.Moved {
			gv.Count++
		}
		v.Missed = v.Missed || m.State == tidy.Moved && strings.HasPrefix(m.Said, "not put back: it is no longer")
		if len(gv.Files) < d.room(ident(r.ID, g)) {
			gv.Files = append(gv.Files, doneFile{N: m.N, Name: m.From, To: m.To, State: string(m.State), Said: m.Said, Moved: m.State == tidy.Moved})
		} else {
			gv.More++
		}
	}
	sort.SliceStable(v.Groups, func(i, j int) bool {
		if a, b := v.Groups[i].Folder == Copies, v.Groups[j].Folder == Copies; a != b {
			return b
		}
		return v.Groups[i].Count > v.Groups[j].Count
	})
	if len(v.Groups) == 1 {
		v.Folder = v.Groups[0].Folder
	}
	v.Stays = d.whys(why, "stays"+r.ID)
	return v
}

func (d *Desk) unsureView() *unsureView {
	p := d.plan
	v := &unsureView{N: p.at + 1, Of: len(p.asked), Put: p.put, To: strings.ReplaceAll(p.to, "/{year}", ""), PutTo: p.to, Words: p.words, Learned: p.learned}
	if p.at >= len(p.asked) {
		v.End, v.Count = true, len(p.now().Moves)
		return v
	}
	v.Name = p.asked[p.at]
	v.Icon, v.Kind = iconFor(v.Name), "a "+tidy.Kind(v.Name)
	if tidy.Kind(v.Name) == tidy.Other {
		v.Kind = "a file"
	}
	root, err := os.OpenRoot(d.folder.Dir())
	if err != nil {
		return v
	}
	defer root.Close()
	fi, err := root.Lstat(v.Name)
	if err != nil || !fi.Mode().IsRegular() {
		return v
	}
	v.When, v.Size = day(fi.ModTime(), d.o.Now()), size(fi.Size())
	v.Folders = d.folders(fi.ModTime())
	v.Picture = tidy.Kind(v.Name) == tidy.Picture && fi.Size() <= maxPicture && tidy.Here(fi)
	v.Begins = p.begins[v.Name]
	return v
}

func (d *Desk) ruleViews() []ruleView {
	var out []ruleView
	see := func(r tidy.Rule, on, own bool) {
		v := ruleView{Name: r.Name, To: strings.NewReplacer("/{year}", ", a folder for each year", "/", " › ").Replace(r.To),
			Icon: d.iconOf(strings.Split(r.To, "/")[0]), Called: r.Called, Says: r.Says, On: on, Own: own}
		if len(r.Called) == 0 && len(r.Says) == 0 {
			v.Kinds = "Every " + strings.Join(r.Kinds, " and ") + " that is nothing else."
		}
		out = append(out, v)
	}
	for _, r := range d.set.Own {
		see(r, true, true)
	}
	for _, r := range tidy.Starter() {
		see(r, !slices.Contains(d.set.Not, r.Name), false)
	}
	return out
}

// iconOf is the drawing for a folder.
func (d *Desk) iconOf(folder string) string {
	switch folder {
	case "Bills and receipts":
		return "payments"
	case "Bank and tax":
		return "savings"
	case "Tickets and travel":
		return "flight"
	case "Jobs and CVs":
		return "person"
	case "Certificates and forms":
		return "verified"
	case "Reports and manuals":
		return "description"
	case "Pictures":
		return "palette"
	case "Films":
		return "videocam"
	case "Music and sound":
		return "campaign"
	case "Programs":
		return "terminal"
	case "Packed files":
		return "download"
	case Copies:
		return "sync"
	}
	return "folder"
}

func iconFor(name string) string {
	switch tidy.Kind(name) {
	case tidy.Picture:
		return "palette"
	case tidy.Film:
		return "videocam"
	case tidy.Sound:
		return "campaign"
	case tidy.Program:
		return "terminal"
	case tidy.Packed:
		return "download"
	case tidy.Table:
		return "analytics"
	case tidy.Code:
		return "code"
	}
	return "description"
}
