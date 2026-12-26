// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package ext

import "os/exec"

// A platform that starts no programs runs no extensions: starting one fails,
// and says so. Nothing is ever here to end.
type containment struct{}

func confineProcess(*exec.Cmd) *containment { return &containment{} }

func (c *containment) run(cmd *exec.Cmd) error { return cmd.Run() }
