// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/seo"
)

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
