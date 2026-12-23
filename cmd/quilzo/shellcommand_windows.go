// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// shellCommand is a line somebody wrote to be run by the system's shell.
//
// Given to cmd.exe as it was written, in the one pair of quotes /S has it
// take off: os/exec would escape the quotes inside for a program that reads
// its arguments as C does, which cmd.exe does not. Found by its full path,
// so that a cmd.exe in the folder this runs in is not it.
func shellCommand(line string) *exec.Cmd {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	c := exec.Command(filepath.Join(root, "System32", "cmd.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /D /S /C "` + line + `"`}
	return c
}
