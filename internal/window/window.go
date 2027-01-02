// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package window shows pages in windows of their own, on Windows, with the
// web view that is part of it.
//
// # No door
//
// Nothing listens. A page's requests do not go to a port on this computer,
// where a page in the person's browser or another account's program could
// knock too: Windows hands each one to this program, which answers it with
// an http.Handler. A page that asks for any other address is refused.
//
// # No other people's code
//
// The web view is called as Windows defines it, through the calls of its
// own that Go can make. Nothing is linked in or shipped beside.
//
// # The pages of a server on this PC
//
// Some windows show what a program beside this one serves (Options.Local).
// They have a web view of their own, with a folder of its own, to which no
// name leads anywhere but this PC's. So nothing a page there asks for goes to
// the internet, and what the person presses that is there opens in their own
// browser.
package window

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Options says what a window shows.
type Options struct {
	// ID names what the window is for: its address, and its place in the
	// taskbar. Small letters, figures and hyphens.
	ID     string
	Title  string
	Width  int
	Height int
	// Handler answers the window's pages.
	Handler http.Handler
	// Path is the page it opens at.
	Path string
	// Outside is called with an address the person pressed that is not of
	// this window. Without it, nothing happens.
	Outside func(url string)
	// Light and Dark are the page's own colours behind everything, as
	// 0xRRGGBB, for the frame and for the moment before the page is there.
	Light, Dark uint32
	// Gone is called when the page's own process has ended. It is loaded
	// again after.
	Gone func(what string)
	// Group is the window whose place in the taskbar it shares, by ID.
	Group string
	// Entry is the entry in the Start menu it belongs to, where that is not
	// called after Group or ID: the Microsoft Store names its own.
	Entry string
	// Wait is a sentence Windows writes into the window until the first page
	// is there.
	Wait string
	// Closed is called when the window is gone.
	Closed func()

	// Local is a window for the pages of a server on this PC. It begins with
	// what Handler answers, and is then taken to the server (Window.Lead). A
	// page may open more windows of the same kind, with these options.
	Local bool
	// Back is asked for the way back to a page of the server when the web
	// view had to be started anew: who was signed in is not, any more.
	Back func(at string) string
	// Lost is called when the server did not answer.
	Lost func(at string)
	// Downloads is the folder for files the server gives, and Saved is
	// called with each, when it is there or did not come.
	Downloads string
	Saved     func(file string, err error)
}

// Errors a caller tells apart.
var (
	ErrNotWindows = errors.New("windows of its own are for Windows")
	// ErrNoView is a Windows without the web view.
	ErrNoView = errors.New("the part of Windows that shows pages (WebView2) is not on this computer")
	// ErrCutOff is a file that did not come, and ErrFull one for which the
	// disk has no room.
	ErrCutOff = errors.New("it was cut off")
	ErrFull   = errors.New("the disk is full")
)

// cutOff is why a file did not come, by the web view's number for it. Where
// the room ends in the middle of a file it does not always name that, so the
// disk is asked as well. A file the person stopped was stopped by them.
func cutOff(why int32, full bool) error {
	if why == 3 || full && why != 26 && why != 27 {
		return ErrFull
	}
	return fmt.Errorf("%w (%d)", ErrCutOff, why)
}

// Host is the made-up name a window's pages have. It has one part before
// the ending, so to the web view each app is a site of its own, and none
// shares a process or a store with another. The ending is kept by the
// standards for names that lead nowhere, so no name server hears of it.
func Host(id string) string { return "quilzo-" + id + ".invalid" }

func (o Options) validate() error {
	if o.ID == "" || len(o.ID) > 40 || strings.Trim(o.ID, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" ||
		o.ID[0] == '-' || o.ID[len(o.ID)-1] == '-' {
		return errors.New("a window's ID is small letters, figures and hyphens")
	}
	if o.Handler == nil {
		return errors.New("a window needs something to show")
	}
	return nil
}

var siteOnThisPC = lazyre.New(`^http://localhost:[1-9][0-9]{0,4}$`)

func validSites(sites []string) error {
	if len(sites) == 0 {
		return errors.New("no site is named")
	}
	for _, s := range sites {
		if !siteOnThisPC.MatchString(s) {
			return fmt.Errorf("%q is no server on this PC, as http://localhost:8080 is", s)
		}
	}
	return nil
}

// among says whether an address is a page of one of these sites, or
// something such a page made itself.
func among(sites []string, address string) bool {
	u, err := url.Parse(strings.TrimPrefix(address, "blob:"))
	return err == nil && u.User == nil && slices.Contains(sites, u.Scheme+"://"+u.Host)
}

// elsewhere stands where a page shows a part that comes from the internet.
func elsewhere(address string) string {
	from := "the internet"
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		from = u.Hostname()
	}
	return `<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>Not shown here</title>` +
		`<style>body{font:16px "Segoe UI Variable","Segoe UI",sans-serif;display:grid;place-items:center;text-align:center;min-height:90vh;margin:1rem}</style>` +
		`<p>This part comes from ` + html.EscapeString(from) + `.<br>You see it here when you open the page in your browser.</p>`
}

// brief is what a page says in a box, as much of it as leaves the box's own
// buttons on the screen.
func brief(s string) string {
	const lines, letters = 16, 1000
	cut := false
	if l := strings.Split(s, "\n"); len(l) > lines {
		s, cut = strings.Join(l[:lines], "\n"), true
	}
	if r := []rune(s); len(r) > letters {
		s, cut = string(r[:letters]), true
	}
	if cut {
		s += "…"
	}
	return s
}

// free is a name for a file that no other has yet.
func free(path string) string {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for n := 1; n < 10000; n++ {
		if _, err := os.Lstat(path); err != nil {
			return path
		}
		path = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
	return path
}
