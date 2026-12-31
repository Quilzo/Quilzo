// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/winshell"
)

const (
	// appID is the window's own, so the entry, the window and the notices
	// are one thing in the taskbar.
	appID   = "Quilzo.desk"
	scheme  = "quilzo"
	didLink = scheme + ":did"
)

// home is Quilzo kept on this PC, for this person only: a copy of the
// program in the folder Windows has for a person's own programs, an entry in
// the Start menu, and a time in the evening. The copy is there because
// somebody tidies the folder they fetched it into; Quilzo does so itself.
type home struct {
	name, folder string

	mu    sync.Mutex
	asked bool // the planner was asked, and said:
	eve   bool
	read  bool // both programs were compared, and are:
	alike bool
}

func here() desk.Home {
	return &home{name: "Quilzo", folder: filepath.Join(winshell.Programs(), "Quilzo")}
}

func (h *home) exe() string { return filepath.Join(h.folder, "Quilzo.exe") }

// Kept says no as well when the copy is of another version than this one, so
// that putting it there once more brings the new one.
func (h *home) Kept() bool {
	if !winshell.Has(h.name) {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.read {
		self, err := os.Executable()
		h.read, h.alike = true, err == nil && winshell.Alike(self, h.exe())
	}
	return h.alike
}

func (h *home) Keep() error {
	defer func() { h.mu.Lock(); h.read = false; h.mu.Unlock() }()
	from, err := os.Executable()
	if err != nil {
		return err
	}
	if err := winshell.Install(from, h.exe()); err != nil {
		return err
	}
	if err := winshell.Link(scheme, h.exe()); err != nil {
		return err
	}
	return winshell.Put(winshell.Entry{ID: appID, Name: h.name, About: "Your local apps and agents", Exe: h.exe()})
}

func (h *home) Evenings() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.asked {
		h.asked, h.eve = true, winshell.IsEach(h.task())
	}
	return h.eve
}

func (h *home) task() string { return h.name + ", each evening" }

func (h *home) SetEvenings(on bool) error {
	do := func() error { return winshell.Never(h.task()) }
	if on {
		if !h.Kept() { // a notice needs an entry to come from
			if err := h.Keep(); err != nil {
				return err
			}
		}
		do = func() error {
			return winshell.Each(winshell.Daily{Name: h.task(), About: "Puts your Downloads in order, as you set it in Quilzo.",
				Exe: h.exe(), Args: "evening", Hour: desk.EveningHour})
		}
	}
	err := do()
	h.mu.Lock()
	h.asked = false
	h.mu.Unlock()
	return err
}

// Leave takes away the entry, the evenings and the links. The copy goes too,
// but for one that is running: that one cannot go while it is.
func (h *home) Leave() error {
	err := errors.Join(h.SetEvenings(false), winshell.Take(h.name), winshell.Unlink(scheme))
	if self, e := os.Executable(); e != nil || !winshell.Same(self, h.exe()) {
		_ = os.Remove(h.exe())
		_ = os.Remove(h.folder) // only when it is empty
	}
	return err
}
