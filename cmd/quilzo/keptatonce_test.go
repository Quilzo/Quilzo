// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/fleet"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/seo"
)

// An agent registered while the cards were being read again is kept, and
// the agent whose card was read is marked checked. The check reads every
// card over the network for as long as that takes, and wrote back the
// registry it began with.
func TestAnAgentRegisteredDuringACheckIsKept(t *testing.T) {
	root := t.TempDir()
	const at = "https://agents.example.com/.well-known/agent-card.json"
	card := `{"name":"Help Desk","description":"Answers tickets","version":"1","provider":{"organization":"Example"},
		"supportedInterfaces":[{"url":"https://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"skills":[]}`
	e, err := fleet.ReadCard([]byte(card), at)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(fleetPath(root), fleet.Registry{Agents: []fleet.External{e}}); err != nil {
		t.Fatal(err)
	}
	was := cardFetch
	defer func() { cardFetch = was }()
	cardFetch = func(context.Context, string) ([]byte, error) {
		// Somebody registers another agent while this card is read.
		if err := changeFleet(root, func(r *fleet.Registry) error {
			r.Agents = append(r.Agents, fleet.External{Name: "other", CardURL: "https://other.example/card"})
			return nil
		}); err != nil {
			t.Error(err)
		}
		return []byte(card), nil
	}
	now := time.Now()
	if changed, err := fleetCheck(root, now); err != nil || len(changed) != 0 {
		t.Fatalf("%v %v", changed, err)
	}
	reg, err := loadFleet(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]fleet.External{}
	for _, x := range reg.Agents {
		got[x.Name] = x
	}
	if _, ok := got["other"]; !ok {
		t.Fatal("an agent registered during the check was lost")
	}
	if !got[e.Name].Checked.Equal(now.UTC()) {
		t.Fatalf("the agent whose card was read was not marked checked: %+v", got[e.Name])
	}
}

// Packages built at once, from the command line and over MCP, are all
// remembered, so the pages of each can say they were written by software.
func TestPackagesBuiltAtOnceAreAllRemembered(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	digests := make([]string, 12)
	for i := range digests {
		p := &feature.Package{Format: feature.Format, Name: fmt.Sprintf("site-%d", i), Version: "1.0.0"}
		d, err := p.Digest()
		if err != nil {
			t.Fatal(err)
		}
		digests[i] = d
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := rememberBuilt(root, p, ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for i, d := range digests {
		if source, _ := pagesWrittenBy(root, &feature.Package{}, d); source != provenance.AlgorithmicMedia {
			t.Errorf("site-%d was not remembered as built here", i)
		}
	}
	var f builtFile
	if err := atomicfile.Update(builtPath(root), func(b *builtFile) error { f = *b; return atomicfile.ErrUnchanged }); err != nil {
		t.Fatal(err)
	}
	if len(f.Packages) != 12 {
		t.Fatalf("%d of 12 remembered", len(f.Packages))
	}
}

// Redirects added at once, from the admin's analytics screen and the
// command line, are all kept.
func TestRedirectsAddedAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := addSiteRedirect(root, seo.Redirect{From: fmt.Sprintf("/old-%d", i), To: "/new"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var f redirectFile
	if err := loadRedirectFile(storeRedirectsPath(root), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Redirects) != 12 {
		t.Fatalf("%d of 12 redirects kept", len(f.Redirects))
	}
	for i := range 12 {
		if err := removeSiteRedirect(root, fmt.Sprintf("/old-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(storeRedirectsPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the last redirect removed left the file: %v", err)
	}
}
