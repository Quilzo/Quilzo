// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

const (
	// cameLink opens what people sent, and messagesPage is where that is in
	// the studio.
	cameLink     = scheme + ":messages"
	messagesPage = "/forms"

	everyClosed = 15 * time.Minute // while Quilzo is closed
	everyOpen   = 5 * time.Minute  // while only its first window is open
	settled     = 10 * time.Second // Quilzo opens first, and then it looks
	longestLook = 6 * time.Minute  // the studio's own limit, and a little
)

// looks has what people sent fetched while the studio does not run, and keeps
// Windows' planner to what the studio wrote about it.
type looks struct {
	h     *home
	root  string // the store of the person's web app
	exe   func() (string, error)
	trial bool // a trial leaves the planner of this PC alone

	at    sync.Mutex // held during a look
	mu    sync.Mutex
	asked bool // the planner was asked, and has an entry, which ends soon:
	has   bool
	ends  bool
}

// plan has Windows start a look while Quilzo is closed from the day something
// can come, and no more when nothing can, or when the person does not want
// it. It does so only for the Quilzo that is kept on this PC: one in a folder
// for downloads may be gone tomorrow.
func (l *looks) plan() {
	c, known := wantsLook(l.root)
	if !known || l.trial {
		return
	}
	want := c.Online && !c.Quiet && l.h.Kept()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.asked {
		l.asked = true
		l.has, l.ends = l.h.looking()
	}
	if want != l.has || want && l.ends {
		l.asked = l.h.setLooking(want) == nil // or the planner is asked again
		l.has, l.ends = want, false
	}
}

// closed is a look started by Windows' planner. A Quilzo that is open is
// asked instead.
func (l *looks) closed() {
	l.plan() // so that it goes on, or is not started for nothing again
	if window.Ask(toLook) || !window.First("look") {
		return
	}
	if c, known := wantsLook(l.root); known && c.Online && !c.Quiet && !winshell.Sparing() {
		l.look(context.Background())
	}
}

// look runs the studio's fetching, and tells what came. What did not work is
// tried again the next time, and is told of where the person reads what came.
func (l *looks) look(ctx context.Context) {
	if !l.at.TryLock() {
		return
	}
	defer l.at.Unlock()
	exe, err := l.exe()
	if err != nil {
		return
	}
	ctx, stop := context.WithTimeout(ctx, longestLook)
	defer stop()
	cmd := exec.CommandContext(ctx, exe, append([]string{"--root", l.root}, fetching...)...) // #nosec G204 -- this program's second half, whose sum was compared
	const noConsole = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noConsole}
	out, _ := cmd.Output() // where the line was cut, what came before that is told all the same
	if title := heard(out); title != "" {
		_ = winshell.Tell(called(), winshell.Notice{Title: title, Text: "It is in Quilzo, on this PC.", Link: cameLink, Button: "Open"})
	}
}

// open looks while Quilzo is open and the studio is not, which looks by
// itself. It keeps the planner right meanwhile: this program may be cut off
// at any time, and nothing but the planner looks then.
func (l *looks) open(ctx context.Context, studio func() bool) {
	tick := time.NewTimer(settled)
	defer tick.Stop()
	l.plan()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			tick.Reset(time.Minute)
		}
		l.plan()
		if studio() {
			last = time.Now()
		}
		if c, _ := wantsLook(l.root); !c.Online || time.Since(last) < everyOpen || !last.IsZero() && winshell.Sparing() {
			continue
		}
		last = time.Now()
		l.look(ctx)
	}
}
