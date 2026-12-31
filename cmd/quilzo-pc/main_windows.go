// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/tidy"
	"github.com/quilzo/quilzo/internal/window"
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

func run() error {
	window.Alone()
	downloads, state, err := places()
	if err != nil {
		return err
	}
	if !window.Lone("desk") {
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
	d, err := desk.New(desk.Options{State: state, Folder: downloads, Name: "Downloads", Shell: desk.Computer{}, Now: time.Now})
	if err != nil {
		return err
	}
	defer d.Close()
	open := func(a *window.App) (*window.Window, error) {
		return a.Open(window.Options{ID: "desk", Title: "Quilzo", Width: 1180, Height: 800, Handler: d.Handler(),
			Light: desk.Light, Dark: desk.Dark})
	}
	return window.Run(filepath.Join(state, "view"), func(a *window.App) error {
		a.Again = func() { _, _ = open(a) }
		w, err := open(a)
		if err == nil {
			opened(a, w)
		}
		return err
	})
}

// complain says in a box of Windows' own what went wrong.
func complain(err error) {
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
