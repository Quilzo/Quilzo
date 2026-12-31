// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package beside

import (
	"os"
	"os/exec"
)

// fence is one of Windows' own; elsewhere the end of its input is what ends
// the studio.
type fence struct{}

func (*fence) start(cmd *exec.Cmd) error { return cmd.Start() }
func (*fence) end()                      {}

func hold(path string) (*os.File, error) { return os.Open(path) }
