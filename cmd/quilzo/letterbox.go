// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// What people send to a web app that is online as files is taken by a small
// program beside it, the letterbox (internal/letterbox), and fetched from there
// by this computer:
//
//	letterboxkeys.go   the keys, and that a copy has them
//	letterboxstate.go  what was brought here and what was sent
//	letterboxlook.go   one look: what is there comes here
//	letterboxtell.go   what is different here goes there
//	letterboxput.go    putting it online, going back, taking it down
//	letterboxhooks.go  when it looks, and the screens
//	asks.go            what commands and Claude ask the person to press
//
// Here is what the rest of the program needs of it everywhere.

// boxSet is what a set of finished pages has that writes to the letterbox:
// the forms and their versions, the services, the pages and printed codes
// that are counted, and the number of the key they lock to.
type boxSet struct {
	Forms    map[string]string `json:"forms,omitempty"`
	Services []booking.Service `json:"services,omitempty"`
	Pages    []string          `json:"pages,omitempty"`
	Codes    []string          `json:"codes,omitempty"`
	Key      uint32            `json:"key,omitempty"`
}

// copiedKeys is what the keys are called in a copy, and for the moment after
// one was opened in the store (letterboxkeys.go).
const copiedKeys = "letterbox/keys.json"

func boxDir(root string) string { return filepath.Join(root, "letterbox") }

// unreadableDir holds letters that did not open, as they came. Each is kept for
// 30 days: a copy with the right key may be opened before that.
func unreadableDir(root string) string { return filepath.Join(boxDir(root), "unreadable") }

const unreadableKept = 30 * 24 * time.Hour

func sweepUnreadable(root string, now time.Time) int {
	entries, err := os.ReadDir(unreadableDir(root))
	if err != nil {
		return 0
	}
	gone := 0
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > unreadableKept &&
			os.Remove(filepath.Join(unreadableDir(root), e.Name())) == nil {
			gone++
		}
	}
	return gone
}
