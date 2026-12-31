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
package window

import (
	"errors"
	"net/http"
	"strings"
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
}

// Errors a caller tells apart.
var (
	ErrNotWindows = errors.New("windows of its own are for Windows")
	// ErrNoView is a Windows without the web view.
	ErrNoView = errors.New("the part of Windows that shows pages (WebView2) is not on this computer")
)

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
