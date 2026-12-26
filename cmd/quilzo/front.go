// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build front && !js

package main

import (
	"fmt"
	"os"

	"github.com/quilzo/quilzo/internal/out"
)

func main() {
	w = out.New(false)
	fmt.Fprintln(os.Stderr, "site ended:", serveSite(os.Args[1], siteFlags{addr: "127.0.0.1:8081", tplDir: "templates", index: "index"}))
}
