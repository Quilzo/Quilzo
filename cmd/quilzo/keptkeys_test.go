// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
)

// A key file a full disk left empty is no key: the log went on without one
// and wrote down who did what under their own names, and the rest of what
// is signed here stopped for good.
func TestAKeyLeftEmptyIsMadeAgain(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{auditKeyPath(root), headKeyPath(root), streamKeyPath(root), indexNowKeyPath(root), provenanceKeyPath(root)} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log, err := openAudit(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Append(audit.Record{Action: "page.save", Resource: "/", Outcome: audit.Success,
		Principal: "dana.lind", Kind: audit.KindHuman}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(auditPath(root))
	if err != nil || strings.Contains(string(b), "dana.lind") {
		t.Errorf("the log holds who it was in clear: %v\n%s", err, b)
	}
	if _, err := localHeadSigner(root); err != nil {
		t.Error(err)
	}
	if _, err := streamKey(root); err != nil {
		t.Error(err)
	}
	if k, err := indexNowKey(root); err != nil || len(k) != 32 {
		t.Errorf("%q, %v", k, err)
	}
	if _, _, err := provenanceSigner(root, "A site", time.Now()); err != nil {
		t.Error(err)
	}
}

// Programs that start together keep one key, and pictures are signed with
// the one the certificate is for.
func TestProgramsStartingTogetherKeepOneKey(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	var mu sync.Mutex
	pairs := map[string]bool{}
	for range 12 {
		wg.Go(func() {
			chain, key, err := provenanceSigner(root, "A site", time.Now())
			if err != nil {
				t.Error(err)
				return
			}
			cert, err := x509.ParseCertificate(chain[0])
			if err != nil {
				t.Error(err)
				return
			}
			pub := key.Public().(ed25519.PublicKey)
			if !bytes.Equal(cert.PublicKey.(ed25519.PublicKey), pub) {
				t.Error("the certificate is another key's")
			}
			mu.Lock()
			pairs[string(pub)] = true
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(pairs) != 1 {
		t.Errorf("%d keys were used", len(pairs))
	}
}
