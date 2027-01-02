// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/window"
)

// run says that this program is for Windows.
func run() error {
	if err := window.Run("", nil); err == nil || !errors.Is(err, window.ErrNotWindows) {
		return err
	}
	_ = desk.Options{}
	return errors.New("this Quilzo is for Windows; the one for this computer is ./cmd/quilzo")
}

func complain(err error) { fmt.Fprintln(os.Stderr, "Quilzo:", err) }
