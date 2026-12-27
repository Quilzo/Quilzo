// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js && front

package main

import (
	"fmt"
	"os"

	"github.com/quilzo/quilzo/internal/out"
)

// The part of Quilzo the internet talks to, run by cloud/front.js. The files it
// is given are its own and copies of what is published: checkSiteConfined tries
// the others, and it does not start if one of them opens.
func main() {
	w = out.New(false)
	logIsElsewhere = true
	_ = os.Setenv(siteConfinedEnv, "1")
	fmt.Fprintln(os.Stderr, "Quilzo ended:", serveSite("/app/.quilzo",
		siteFlags{addr: "127.0.0.1:8081", tplDir: "/app/templates", index: "index"}))
}
