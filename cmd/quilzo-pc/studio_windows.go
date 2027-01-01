// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/beside"
	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

// studioSum is the SHA-256 of the studio this program belongs to, set when
// it is built. Beside this program may be the Downloads folder, where any
// page can put a file of any name.
var studioSum = ""

// after is how long the studio stays when its last window is closed: long
// enough for somebody who closed it by mistake, and no longer, for its memory
// is the person's.
const after = 20 * time.Second

// webs is the person's web app: the studio in a window of this program.
type webs struct {
	app       *window.App
	dir       string // the folder the work is in
	state     string
	downloads string
	exe       func() (string, error)
	keep      beside.Keeper
	between   desk.Between
	pages     http.Handler

	mu   sync.Mutex
	why  string                    // what was wrong the last time
	was  map[*window.Window]string // where a window goes when it is opened again
	last string                    // the file that came last
}

func newWebs(dir, state, downloads string, exe func() (string, error)) *webs {
	s := &webs{dir: dir, state: state, downloads: downloads, exe: exe, was: map[*window.Window]string{}}
	s.keep = beside.Keeper{After: after, Fell: s.fell, Studio: beside.Studio{Dir: dir, Sum: studioSum,
		Args: []string{"--root", filepath.Join(dir, ".quilzo"), "studio", "--templates", filepath.Join(dir, "templates")},
		Log:  filepath.Join(state, "studio.txt"), Browse: func(u string) { _ = desk.Computer{}.Open(u) }, Again: s.anew}}
	s.between = desk.Between{Again: func() { go s.again() }, Why: func() string { s.mu.Lock(); defer s.mu.Unlock(); return s.why }}
	s.pages = s.between.Handler()
	return s
}

// Made reads from the work itself whether there is something, and its name:
// the studio does not run while nobody uses it.
func (s *webs) Made() (there bool, name string) {
	root := filepath.Join(s.dir, ".quilzo")
	for _, ref := range []string{"draft", "live"} {
		if fi, err := os.Stat(filepath.Join(root, "refs", ref)); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			there = true
		}
	}
	if !there {
		return false, ""
	}
	b, err := atomicfile.Read(filepath.Join(root, "config.json"))
	var set struct {
		Values map[string]string `json:"values"`
	}
	if err != nil || json.Unmarshal(b, &set) != nil {
		return true, ""
	}
	name = strings.Join(strings.Fields(set.Values["site.name"]), " ")
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60]) + "…"
	}
	return true, name
}

// Open opens the studio at one of its pages, in the window for it. The window
// comes first, and says what is wrong where something is: to find the studio
// and to see that it is the right one takes a while on an old computer.
func (s *webs) Open(path string) error {
	w, err := s.app.Open(window.Options{ID: "web", Title: "Your web app", Group: "desk", Entry: winshell.Package(), Width: 1280, Height: 860, Local: true,
		Handler: s.pages, Path: desk.Coming, Wait: "Opening your web app…", Light: desk.Light, Dark: desk.Dark,
		Outside: func(u string) { _ = desk.Computer{}.Open(u) }, Downloads: s.downloads, Saved: s.saved,
		Back: s.back, Lost: s.lost, Closed: s.look})
	if err != nil {
		return err
	}
	go s.lead(w, path)
	return nil
}

// messages opens what people sent, and says whether that is open. Any page of
// the web can ask for it, so nothing is begun for it: where no web app was
// made there are no messages.
func (s *webs) messages() bool {
	there, _ := s.Made()
	return there && s.Open(messagesPage) == nil
}

// lead takes a window to a page, and starts the studio for it when it does
// not run.
func (s *webs) lead(w *window.Window, path string) {
	if r := s.keep.Runs(); r != nil && path == "/" && strings.HasPrefix(w.At(), r.Studio+"/") {
		return // it is open, wherever the person is in it, and came to the front
	}
	s.mu.Lock()
	s.was[w] = path
	s.mu.Unlock()
	exe, err := s.exe()
	var door string
	var sites []string
	if err == nil {
		s.keep.Use(exe)
		door, sites, err = s.keep.Door(begins(path))
	}
	if err != nil {
		s.wrong(w, err)
	} else if err = w.Lead(door, sites...); err == nil {
		s.mu.Lock()
		delete(s.was, w)
		s.mu.Unlock()
	}
	s.look() // it may have been closed meanwhile
}

func (s *webs) wrong(w *window.Window, err error) {
	why := "Something went wrong: " + desk.Plain(err) + "."
	var said beside.Said
	switch {
	case window.Full(s.dir):
		why = "The disk of this PC is full, and your web app needs some room on it. Delete something you do not need, and open it again."
	case errors.As(err, &said):
		why = string(said)
	case errors.Is(err, beside.ErrMissing), errors.Is(err, beside.ErrOther):
		why = string(missing)
	}
	s.mu.Lock()
	s.why = why
	s.mu.Unlock()
	w.Own(desk.Wrong)
}

// sends says that something of the person's is on its way to the internet,
// though they closed every window: it is let arrive, for as long as the studio
// is (beside.Keeper.Idle).
func (s *webs) sends() bool {
	r := s.keep.Runs()
	return r != nil && r.Busy()
}

// look ends the studio a while after its last window is closed.
func (s *webs) look() {
	open := s.app.Local()
	s.mu.Lock()
	for w := range s.was {
		there := false
		for _, o := range open {
			there = there || o == w
		}
		if !there {
			delete(s.was, w)
		}
	}
	s.mu.Unlock()
	if len(open) == 0 {
		s.keep.Idle()
	}
}

// fell is told when the studio ended by itself. Each window says so, and
// remembers where it was.
func (s *webs) fell() {
	for _, w := range s.app.Local() {
		s.stopped(w, w.At())
	}
}

func (s *webs) stopped(w *window.Window, at string) {
	s.mu.Lock()
	if strings.HasPrefix(at, "http://localhost:") {
		s.was[w] = at
	}
	s.mu.Unlock()
	w.Own(desk.Stopped)
}

// lost is told when a page did not come, though the studio runs.
func (s *webs) lost(at string) {
	for _, w := range s.app.Local() {
		if w.At() == at {
			s.stopped(w, at)
		}
	}
}

// again opens every window once more where it was.
func (s *webs) again() {
	exe, err := s.exe()
	for _, w := range s.app.Local() {
		s.mu.Lock()
		at, waits := s.was[w]
		s.mu.Unlock()
		switch {
		case !waits:
		case err != nil:
			s.wrong(w, err)
		default:
			s.keep.Use(exe)
			if to, err := s.door(at); err != nil {
				s.wrong(w, err)
			} else if w.Lead(to.at, to.sites...) == nil {
				s.mu.Lock()
				delete(s.was, w)
				s.mu.Unlock()
			}
		}
	}
	s.look()
}

// anew starts the studio once more, which then has what it was given: a copy
// somebody opened takes the place of what was here before anything opens it.
func (s *webs) anew() {
	r := s.keep.Runs()
	for _, w := range s.app.Local() {
		at := "/"
		if r != nil && strings.HasPrefix(w.At(), r.Site+"/") {
			at = w.At()
		}
		s.mu.Lock()
		s.was[w] = at
		s.mu.Unlock()
	}
	s.keep.Renew()
	s.again()
}

type way struct {
	at    string
	sites []string
}

// door gives the way to where a window was: a path of the studio, a page of
// it, or a page of the made site, which nobody has to sign in to.
func (s *webs) door(at string) (way, error) {
	path, ofSite := at, false
	if u, err := url.Parse(at); err == nil && u.Host != "" {
		path, ofSite = u.RequestURI(), s.keep.OfSite(u.Scheme+"://"+u.Host)
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, "/desk/") {
		path = "/"
	}
	if ofSite {
		_, sites, err := s.keep.Door(path) // so that it runs
		if err != nil {
			return way{}, err
		}
		return way{sites[1] + path, sites}, nil
	}
	door, sites, err := s.keep.Door(begins(path))
	return way{door, sites}, err
}

// begins is the page the studio is opened at where none is named: the one
// that says what can be done with the web app. Its own first page is a list
// of the pages.
func begins(path string) string {
	if path == "/" {
		return "/build"
	}
	return path
}

// back is asked for when the web view was started anew and is not signed in.
func (s *webs) back(at string) string {
	to, err := s.door(at)
	if err != nil {
		return at // and what comes of that is told of
	}
	return to.at
}

// saved tells of a file a page gave: at the corner of the screen, or, while
// Quilzo has no place there, by showing it in its folder.
func (s *webs) saved(file string, err error) {
	name := filepath.Base(file)
	n := winshell.Notice{Title: "“" + name + "” is in your Downloads", Link: savedLink, Button: "Show it"}
	if err != nil {
		n = winshell.Notice{Title: "“" + name + "” did not come", Text: "Press it once more in your web app."}
		if errors.Is(err, window.ErrFull) {
			n.Text = "The disk of this PC is full. Delete something you do not need, and press it once more."
		}
	} else {
		s.mu.Lock()
		s.last = file
		s.mu.Unlock()
	}
	if (winshell.Package() != "" || winshell.Has(appName)) && winshell.Tell(called(), n) == nil {
		return
	}
	if err == nil {
		_ = desk.Computer{}.Show(file)
		return
	}
	window.Say("Quilzo", n.Title+".\n\n"+n.Text)
}

// show shows the file that came last, or the folder it is in: a notice can be
// pressed long after the Quilzo that gave it has ended.
func (s *webs) show() {
	s.mu.Lock()
	file := s.last
	s.mu.Unlock()
	if file == "" {
		file = s.downloads
	}
	_ = desk.Computer{}.Show(file)
}
