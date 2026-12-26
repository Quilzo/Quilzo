// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js && !front

package main

import (
	"fmt"
	"os"

	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/out"
)

func main() {
	compliance.Version = version
	w = out.New(false)
	agentCard = cardOfAgents
	contentAPI = withContentAPI
	fmt.Fprintln(os.Stderr, "the office ended:", serveAdmin("/app/.quilzo", adminRun{addr: "127.0.0.1:8080", templates: "/app/templates", publicAddr: "127.0.0.1:8081", behindProxy: true}))
}
