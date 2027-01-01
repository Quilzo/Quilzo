// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"

	"github.com/quilzo/quilzo/internal/backup"
)

// The part that is online itself has no letterbox: what people send there
// comes straight to it.

func keysForCopy(string) []backup.Source { return nil }

// openedCopy leaves the keys out that a copy holds. Nobody here opens letters
// with them, and the copy has them still.
func openedCopy(string) error { return nil }

func shownOnline(string) func(ref string) bool { return func(string) bool { return false } }

var errNoLetterbox = errors.New("there is no letterbox to look into")
