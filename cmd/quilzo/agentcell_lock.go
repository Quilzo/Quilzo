// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// holdCell claims this machine's one cell, or says another run has it.
func holdCell(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "cell.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	free, err := atomicfile.TryLockFile(f)
	if err == nil && !free {
		err = errors.New("another run is using this machine's desktop cell; one runs at a time")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		atomicfile.UnlockFile(f)
		f.Close()
	}, nil
}
