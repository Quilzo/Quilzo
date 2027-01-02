// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command quilzo-pc is Quilzo for one person on their own Windows computer:
// a window with a talk in it, which puts their files in order and gives them
// back. It listens on no port and asks nothing of the internet.
//
//	go build -ldflags "-H windowsgui" -o Quilzo.exe ./cmd/quilzo-pc
package main

import (
	"fmt"
	"os"
)

// version is set when it is built.
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("Quilzo", version)
		return
	}
	// A folder a program works in can be neither moved nor removed. The one it
	// was opened from is the person's to tidy, and its own goes with it.
	if dir, err := os.UserHomeDir(); err == nil {
		_ = os.Chdir(dir)
	}
	if err := run(); err != nil {
		complain(err)
		os.Exit(1)
	}
}
