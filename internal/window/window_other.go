// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package window

// App is the program's side of its windows.
type App struct{}

// Run is for Windows.
func Run(string, func(*App) error) error { return ErrNotWindows }

// Open is for Windows.
func (*App) Open(Options) (*Window, error) { return nil, ErrNotWindows }

// Window is one window.
type Window struct{}

// These are for Windows, as the window is.
func (*App) Local() []*Window                { return nil }
func (*App) CloseAll()                       {}
func (*Window) Lead(string, ...string) error { return ErrNotWindows }
func (*Window) Own(string)                   {}
func (*Window) At() string                   { return "" }
