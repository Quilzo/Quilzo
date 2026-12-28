// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
)

// Somebody who downloads Quilzo opens it as they open any program: with two
// clicks. That is a start with no command, and it used to answer with the
// help, in a window Windows closed before a word of it could be read.
//
// So a start of that kind (openedByClick) is `quilzo start`, in a window
// that stays for as long as Quilzo runs, and that says what went wrong
// before it closes.

// clicked is `quilzo start` for somebody who opened the program with no
// terminal, and is the code to leave with. at is where the admin answers.
func clicked(at string, in io.Reader, say io.Writer, open func(string), start func() error) int {
	if running(at) {
		browse, _ := adminAddress(at)
		fmt.Fprintf(say, "\nQuilzo is already running. Opening %s\n", browse)
		open(browse)
		return 0
	}
	err := start()
	if err == nil {
		return 0
	}
	fmt.Fprint(say, "\nQuilzo has stopped. What went wrong is above. Press Enter to close this window.\n")
	_, _ = bufio.NewReader(in).ReadString('\n')
	return 1
}

// startHere runs `quilzo start` in this window. A process of its own, since
// a command that fails ends the one it is in, and the window with it.
func startHere() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Ctrl-C is for the one that serves; this one leaves when that has.
	heard := make(chan os.Signal, 1)
	signal.Notify(heard, os.Interrupt)
	defer signal.Stop(heard)
	cmd := exec.Command(exe, "start")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// running is whether a Quilzo's admin answers at an address on this machine.
func running(at string) bool {
	if canListen(at) == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+at+"/signin", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Transport{}).RoundTrip(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	page, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return err == nil && resp.StatusCode == http.StatusOK && strings.Contains(string(page), "Quilzo")
}

// openWindow opens the admin in the browser.
func openWindow(url string) { _ = admin.Open(url) }
