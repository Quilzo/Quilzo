// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/tidy"
	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

// places are where the files, this program's own things and the web work are.
// A trial says others, so that it never touches a person's own.
func places() (p struct {
	downloads, state, work string
	trial                  bool
}, err error) {
	if p.downloads, p.state = os.Getenv("QUILZO_PC_FOLDER"), os.Getenv("QUILZO_PC_STATE"); p.downloads != "" && p.state != "" {
		p.trial = true
		if p.work = os.Getenv("QUILZO_PC_WORK"); p.work == "" {
			p.work = filepath.Join(p.state, "work")
		}
		return p, nil
	}
	if p.downloads, err = desk.Downloads(); err != nil {
		return p, fmt.Errorf("your Downloads folder was not found: %w", err)
	}
	if p.state, err = desk.State(); err != nil {
		return p, err
	}
	// Where `quilzo start` has always kept it, so work from before is found;
	// not in Documents, which is often on another computer as well, and a
	// store that is changed from two places at once is no store.
	person, err := os.UserHomeDir()
	p.work = filepath.Join(person, "Quilzo")
	return p, err
}

// opened is told of the first window. A test looks at the running program
// from there.
var opened = func(*window.App, *window.Window) {}

// What the program is started for.
const (
	toTalk      = iota // by the person, to talk
	toShow             // from a notice, to see what was done
	toEvening          // by Windows' planner, to do the evening's work
	toSaved            // from a notice, to see a file a web app gave
	toEnd              // by another Quilzo that takes its place, or takes it away
	toInstall          // by a script, to put it on this PC without a question
	toUninstall        // by Windows, to take it off
	toFinish           // by itself, to remove what could not go before
	toLook             // by Windows' planner, to fetch what people sent
	toMessages         // from a notice, to read it
)

// wanted reads what the program is started for. A link can come from any page
// of the web, so only three are known, and they only show something. What
// changes the PC is one plain word: a link always begins with "quilzo:".
func wanted(args []string) int {
	if len(args) == 1 {
		switch args[0] {
		case "evening":
			return toEvening
		case "look":
			return toLook
		case "install":
			return toInstall
		case "uninstall":
			return toUninstall
		case "finish":
			return toFinish
		case didLink, didLink + "/":
			return toShow
		case savedLink, savedLink + "/":
			return toSaved
		case cameLink, cameLink + "/":
			return toMessages
		}
	}
	return toTalk
}

// evening does the day's work with no window and tells of it at the corner
// of the screen. An open Quilzo is asked to do it instead.
func evening(o desk.Options) error {
	if window.Ask(toEvening) {
		return nil
	}
	d, err := desk.New(o)
	if err != nil {
		return err
	}
	defer d.Close()
	tell(d)
	return nil
}

func tell(d *desk.Desk) {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Minute)
	defer stop()
	title, text, did := d.Evening(ctx)
	if title == "" {
		return
	}
	n := winshell.Notice{Title: title, Text: text, Link: talkLink, Button: "Open Quilzo"}
	if did {
		n.Link, n.Button = didLink, "See what I did"
	}
	_ = winshell.Tell(called(), n)
}

func run() error {
	window.Alone()
	what := wanted(os.Args[1:])
	at, err := places()
	if err != nil {
		return err
	}
	studio := func() (string, error) { return second(at.downloads, at.state) }
	h := here(studio)
	came := &looks{h: h, root: filepath.Join(at.work, ".quilzo"), exe: studio, trial: at.trial}
	if h.store != "" && (what == toInstall || what == toUninstall || what == toFinish) {
		return nil // the Store's own to do
	}
	switch what {
	case toInstall:
		return h.renew(false)
	case toUninstall:
		return uninstall(h, at.work)
	case toFinish:
		return finish(h, at.state, at.work)
	case toEvening:
		if !at.trial {
			h.goOn()
		}
	case toLook:
		came.closed()
		return nil
	default:
		if at.trial || h.store != "" {
			break
		}
		if over, err := h.settle(os.Args[1:]); over || err != nil {
			return err
		}
	}
	if what != toEvening && !window.Lone("desk", what) {
		return nil // the one that runs comes to the front
	}
	debug.SetGCPercent(50)          // this program keeps little, and memory is the person's
	debug.SetMemoryLimit(256 << 20) // what it reads inside files is let go before more is asked for
	if err := os.MkdirAll(at.state, 0o700); err != nil {
		return err
	}
	// A program in a window has nowhere to say why it fell, so it is written.
	if f, err := atomicfile.OpenFile(filepath.Join(at.state, "fell.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		_ = f.Close()
	}
	web := newWebs(at.work, at.state, at.downloads, studio)
	o := desk.Options{State: at.state, Folder: at.downloads, Name: "Downloads", Shell: desk.Computer{}, Home: h, Studio: web, Now: time.Now}
	if what == toEvening {
		return evening(o)
	}
	d, err := desk.New(o)
	if err != nil {
		return err
	}
	defer d.Close()
	defer came.plan() // what was put online meanwhile is looked after from now on
	defer web.keep.Close()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	go came.open(ctx, func() bool { return web.keep.Runs() != nil })
	open := func(a *window.App, path string) (*window.Window, error) {
		return a.Open(window.Options{ID: "desk", Title: "Quilzo", Width: 1180, Height: 800, Handler: d.Handler(),
			Path: path, Wait: "Opening Quilzo…", Entry: winshell.Package(), Light: desk.Light, Dark: desk.Dark})
	}
	return window.Run(filepath.Join(at.state, "view"), func(a *window.App) error {
		web.app, a.Stays = a, web.sends
		a.Again = func(what int) {
			switch what {
			case toEvening:
				go tell(d)
			case toLook: // the studio looks by itself
				if web.keep.Runs() == nil {
					go came.look(ctx)
				}
			case toMessages:
				go func() {
					if !web.messages() {
						_, _ = open(a, "")
					}
				}()
			case toEnd:
				a.CloseAll()
			case toSaved:
				go web.show()
			case toShow:
				go func() {
					if w, err := open(a, "did"); err == nil {
						w.Script(`if (location.pathname !== "/did") location.assign("/did")`, func(string, error) {})
					}
				}()
			default:
				go func() { _, _ = open(a, "") }()
			}
		}
		if what == toMessages && web.messages() {
			return nil
		}
		path := ""
		if what == toShow {
			path = "did"
		}
		w, err := open(a, path)
		if err == nil {
			opened(a, w)
		}
		if what == toSaved {
			go web.show()
		}
		return err
	})
}

// complain says in a box of Windows' own what went wrong.
func complain(err error) {
	switch wanted(os.Args[1:]) {
	case toEvening, toLook:
		return // nobody is there; it is tried again
	case toInstall:
		fmt.Fprintln(os.Stderr, "Quilzo:", err) // whoever started it reads what comes back
		return
	}
	text := "Quilzo could not start.\n\n" + err.Error()
	switch {
	case wanted(os.Args[1:]) == toUninstall || wanted(os.Args[1:]) == toFinish:
		text = "Quilzo could not be taken off this PC completely.\n\n" + err.Error()
	case errors.Is(err, window.ErrNoView):
		text = "Quilzo needs the part of Windows that shows pages, called Microsoft Edge WebView2 Runtime, and it is not on this PC.\n\n" +
			"It comes with Microsoft Edge. Look for “WebView2 Runtime” on microsoft.com, install it, and open Quilzo again."
	case errors.Is(err, tidy.ErrBusy):
		text = "Quilzo is still busy with your files from before. Try again in a minute."
	}
	window.Say("Quilzo", text)
}
