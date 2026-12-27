// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js && !front

package main

import (
	"context"
	"fmt"
	"os"
	"syscall/js"
	"time"

	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/out"
)

// The owner's part of Quilzo, run by cloud/office.js: the admin, the assistant
// and everything that is kept. It holds no command line, since nobody types
// there.
func main() {
	compliance.Version = version
	w = out.New(false)
	agentCard = cardOfAgents
	contentAPI = withContentAPI

	const root, templates = "/app/.quilzo", "/app/templates"
	link, err := prepareHosted(root, templates, hostedAt{
		Admin: os.Getenv("ADMIN_URL"), Site: os.Getenv("SITE_URL"), Begin: os.Getenv("BEGIN"),
		For: os.Getenv("BEGIN_FOR")})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Quilzo did not start:", err)
		os.Exit(1)
	}
	if link != "" {
		fmt.Println("Open this to begin. It makes your passkey, once:", link)
	}
	go takeLogBox(context.Background(), root)
	js.Global().Get("quilzo").Call("due", js.FuncOf(func(_ js.Value, a []js.Value) any {
		say := a[0]
		go func() {
			at, ok, err := nextDue(root, time.Now())
			if err != nil {
				fmt.Fprintln(os.Stderr, "what is due next:", err)
			}
			if !ok {
				say.Invoke(js.Null())
				return
			}
			say.Invoke(at.UnixMilli())
		}()
		return nil
	}))
	fmt.Fprintln(os.Stderr, "Quilzo ended:", serveAdmin(root, adminRun{addr: "127.0.0.1:8080", templates: templates,
		publicAddr: "127.0.0.1:8081", behindProxy: true}))
}
