// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js && front

package main

import (
	"fmt"
	"os"

	"github.com/quilzo/quilzo/internal/out"
)

func main() {
	w = out.New(false)
	fmt.Fprintln(os.Stderr, "site ended:", serveSite("/app/.quilzo", siteFlags{addr: "127.0.0.1:8081", tplDir: "/app/templates", index: "index"}))
}
