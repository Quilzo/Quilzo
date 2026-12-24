// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/fetch"
)

// quilzo connect provider discover NAME https://SERVER/mcp
//
// A remote MCP server that asks people to sign in, made a provider people
// connect their own accounts at: who authorises it read from what it
// publishes, this installation registered there as a public client when the
// server takes registrations, or the client id given. Then an integration
// naming the connection reaches it as each person (internal/connect
// discover.go).

// discoverGet and discoverPost go through the checked client: https, no
// private addresses, bounded answers.
var discoverGet connect.Getter = func(ctx context.Context, u string) (int, http.Header, []byte, error) {
	c := fetch.For("accounts")
	c.Limits = fetch.Limits{MaxBytes: 64 << 10, Timeout: 15 * time.Second, MaxRedirects: -1}
	res, err := c.Do(ctx, http.MethodGet, u, nil, map[string]string{"Accept": "application/json"})
	if err != nil {
		return 0, nil, nil, err
	}
	return res.Status, res.Header, res.Body, nil
}

var discoverPost connect.JSONPoster = func(ctx context.Context, u string, body []byte) (int, []byte, error) {
	c := fetch.For("accounts")
	c.Limits = fetch.Limits{MaxBytes: 64 << 10, Timeout: 15 * time.Second, MaxRedirects: -1}
	res, err := c.Do(ctx, http.MethodPost, u, body, map[string]string{"Content-Type": "application/json", "Accept": "application/json"})
	if err != nil {
		return 0, nil, err
	}
	return res.Status, res.Body, nil
}

func connectDiscover(root string, caller *Caller, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("provider discover", flag.ContinueOnError)
	clientID := fs.String("client-id", "", "the client id the server's authorization server issued; registered there when empty and it takes registrations")
	title := fs.String("title", "", "what people connecting see; the server's host when empty")
	scope := fs.String("scope", "", "the scopes a connection asks for, separated by spaces; what the server lists when empty")
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{errors.New("usage: quilzo connect provider discover NAME https://SERVER/mcp [--client-id ID] [--scope S] [--title T]")}
	}
	// The scopes the person deciding names, when they name any: what a
	// server lists says what it offers, not what this agent will do there,
	// and with nothing to say otherwise a connection asked for exactly
	// what the list said, mcp:read alone at another Quilzo.
	asked, err := connect.Scopes(*scope)
	if err != nil {
		return err
	}
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	name, server := pos[0], pos[1]
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	base, err := connectBase(root)
	if err != nil {
		return err
	}
	if !connect.ValidName(name) {
		return errMisused{fmt.Errorf("%q is not a provider's name: lower-case letters, digits and hyphens", name)}
	}
	t := strings.TrimSpace(*title)
	if t == "" {
		t = strings.TrimPrefix(strings.TrimPrefix(strings.TrimRight(server, "/"), "https://"), "www.")
	}
	p, how, err := introduce(ctx, root, base, connect.Service{Name: name, Title: t, Address: server},
		strings.TrimSpace(*clientID), asked, caller.Name)
	if err != nil {
		return err
	}
	if err := saveProvider(root, p); err != nil {
		return err
	}
	record(root, caller.auditRecord("connect.provider.discovered", "/connections", audit.Success, map[string]string{
		"provider": name, "resource": p.Resource, "issuer": p.Issuer, "registered": fmt.Sprint(how.registered),
		"metadata_document": fmt.Sprint(how.byDocument)}))
	if w.JSON(p) {
		return nil
	}
	w.Human("%s%s%s: people connect at %s, for %s\n", bold, name, reset, p.Issuer, p.Resource)
	if how.registered {
		w.Human("  %sregistered there as a public client; PKCE protects it%s\n", dim, reset)
	}
	if how.byDocument {
		w.Human("  %sknown there by this installation's client metadata document, %s, which it reads from the admin%s\n",
			dim, p.ClientID, reset)
	}
	if strings.TrimSpace(*clientID) != "" {
		w.Human("  %sthat client has to be registered there to come back to %s%s\n", dim, p.Callback(base), reset)
	}
	if len(p.Scopes) > 0 {
		w.Human("  %sasks for %s%s\n", dim, strings.Join(p.Scopes, " "), reset)
	}
	w.Human("\nnext: an MCP integration at %s with \"connection\": %q, then each person connects in Connections\n",
		p.Hosts[0], name)
	return nil
}
