// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package winshell

import "errors"

// Elsewhere none of this is there.
var errNot = errors.New("only Windows has this")

// ErrQuiet is given when notices are turned off.
var ErrQuiet = errors.New("notices are turned off")

func Be(string)                 {}
func Put(Entry) error           { return errNot }
func Has(string) bool           { return false }
func Take(string) error         { return errNot }
func Each(Daily) error          { return errNot }
func IsEach(string) bool        { return false }
func Now(string) error          { return errNot }
func Never(string) error        { return errNot }
func Tell(string, Notice) error { return errNot }
