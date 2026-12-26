// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/translog"
)

// aWitness is a witness of one store's log, as c2sp.org/tlog-witness has it,
// over TLS as one is reached: it cosigns a checkpoint only with a proof that
// it holds the last one it cosigned.
type aWitness struct {
	vkeys   []string
	srv     *httptest.Server
	signers []checkpoint.Signer
	log     checkpoint.Verifier

	mu   sync.Mutex
	last map[string]cosigned
}

type cosigned struct {
	size int64
	root [32]byte
}

func startWitness(t *testing.T, root string) *aWitness {
	t.Helper()
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	ml, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), seed)
	if err != nil {
		t.Fatal(err)
	}
	a := &aWitness{last: map[string]cosigned{}}
	for _, k := range []crypto.Signer{ed25519.NewKeyFromSeed(seed), ml} {
		s, err := checkpoint.Cosigner("witness.example/w1", k, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.signers = append(a.signers, s)
		a.vkeys = append(a.vkeys, s.Verifier().VKey())
	}
	if a.log, err = logCheckpointVerifier(root); err != nil {
		t.Fatal(err)
	}
	a.srv = httptest.NewTLSServer(a)
	t.Cleanup(a.srv.Close)
	saved := witnessClient
	witnessClient = func([]string) (*http.Client, error) { return a.srv.Client(), nil }
	t.Cleanup(func() { witnessClient = saved })
	return a
}

func (a *aWitness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	head, note, _ := bytes.Cut(body, []byte("\n\n"))
	lines := strings.Split(string(head), "\n")
	old, err := strconv.ParseInt(strings.TrimPrefix(lines[0], "old "), 10, 64)
	if r.URL.Path != "/add-checkpoint" || err != nil {
		http.Error(w, "not a request", http.StatusBadRequest)
		return
	}
	var proof [][]byte
	for _, l := range lines[1:] {
		h, _ := base64.StdEncoding.DecodeString(l)
		proof = append(proof, h)
	}
	n, _, err := checkpoint.Open(note, []checkpoint.Verifier{a.log})
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	c, err := checkpoint.Parse(n.Text)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	last := a.last[c.Origin]
	if old != last.size {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprintf(w, "%d\n", last.size)
		return
	}
	switch {
	case old == c.Size && old > 0 && c.Root != last.root:
		err = fmt.Errorf("two roots of %d entries", old)
	case old > 0 && old < c.Size:
		err = translog.VerifyConsistency(int(old), int(c.Size), proof, last.root[:], c.Root[:])
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	var out strings.Builder
	for _, s := range a.signers {
		sig, err := s.Sign(n.Text)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out.WriteString(sig.Line())
	}
	a.last[c.Origin] = cosigned{size: c.Size, root: c.Root}
	io.WriteString(w, out.String())
}
