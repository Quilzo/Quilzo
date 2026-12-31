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

	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/tidy"
	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

// places are where the files and this program's own things are. A trial says
// others, so that it never touches a person's own.
func places() (downloads, state string, err error) {
	if downloads, state = os.Getenv("QUILZO_PC_FOLDER"), os.Getenv("QUILZO_PC_STATE"); downloads != "" && state != "" {
		return downloads, state, nil
	}
	if downloads, err = desk.Downloads(); err != nil {
		return "", "", fmt.Errorf("your Downloads folder was not found: %w", err)
	}
	state, err = desk.State()
	return downloads, state, err
}

// opened is told of the first window. A test looks at the running program
// from there.
var opened = func(*window.App, *window.Window) {}

// What the program is started for.
const (
	toTalk    = iota // by the person, to talk
	toShow           // from a notice, to see what was done
	toEvening        // by Windows' planner, to do the evening's work
)

// wanted reads what the program is started for. A link can come from any page
// of the web, so only one is known, and it only shows a page.
func wanted(args []string) int {
	if len(args) == 1 {
		switch args[0] {
		case "evening":
			return toEvening
		case didLink, didLink + "/":
			return toShow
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
	if title, text := d.Evening(ctx); title != "" {
		_ = winshell.Tell(appID, winshell.Notice{Title: title, Text: text, Link: didLink, Button: "See what I did"})
	}
}

func run() error {
	window.Alone()
	what := wanted(os.Args[1:])
	downloads, state, err := places()
	if err != nil {
		return err
	}
	if what != toEvening && !window.Lone("desk", what) {
		return nil // the one that runs comes to the front
	}
	debug.SetGCPercent(50)          // this program keeps little, and memory is the person's
	debug.SetMemoryLimit(256 << 20) // what it reads inside files is let go before more is asked for
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	// A program in a window has nowhere to say why it fell, so it is written.
	if f, err := os.OpenFile(filepath.Join(state, "fell.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		_ = f.Close()
	}
	o := desk.Options{State: state, Folder: downloads, Name: "Downloads", Shell: desk.Computer{}, Home: here(), Now: time.Now}
	if what == toEvening {
		return evening(o)
	}
	d, err := desk.New(o)
	if err != nil {
		return err
	}
	defer d.Close()
	open := func(a *window.App, path string) (*window.Window, error) {
		return a.Open(window.Options{ID: "desk", Title: "Quilzo", Width: 1180, Height: 800, Handler: d.Handler(),
			Path: path, Light: desk.Light, Dark: desk.Dark})
	}
	return window.Run(filepath.Join(state, "view"), func(a *window.App) error {
		a.Again = func(what int) {
			switch what {
			case toEvening:
				go tell(d)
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
		path := ""
		if what == toShow {
			path = "did"
		}
		w, err := open(a, path)
		if err == nil {
			opened(a, w)
		}
		return err
	})
}

// complain says in a box of Windows' own what went wrong.
func complain(err error) {
	if wanted(os.Args[1:]) == toEvening {
		return // nobody is there; it is tried again tomorrow
	}
	text := "Quilzo could not start.\n\n" + err.Error()
	switch {
	case errors.Is(err, window.ErrNoView):
		text = "Quilzo needs the part of Windows that shows pages, called Microsoft Edge WebView2 Runtime, and it is not on this PC.\n\n" +
			"It comes with Microsoft Edge. Look for “WebView2 Runtime” on microsoft.com, install it, and open Quilzo again."
	case errors.Is(err, tidy.ErrBusy):
		text = "Quilzo is still busy with your files from before. Try again in a minute."
	}
	window.Say("Quilzo", text)
}
