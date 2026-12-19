// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package witness

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/translog"
)

func seed(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

const origin = "quilzo/audit/0123456789abcdef"

// aLog is a log that signs its checkpoints: a real Merkle tree, so its
// consistency proofs are real ones.
type aLog struct {
	t    *testing.T
	tree *translog.Log
	key  checkpoint.Signer
}

func newLog(t *testing.T, who string) *aLog {
	t.Helper()
	k, err := checkpoint.LogSigner(origin, ed25519.NewKeyFromSeed(seed(who)))
	if err != nil {
		t.Fatal(err)
	}
	return &aLog{t: t, tree: translog.New(), key: k}
}

func (l *aLog) grow(n int, tag string) {
	for i := 0; i < n; i++ {
		l.tree.Append([]byte(fmt.Sprintf("%s %d %d", tag, l.tree.Size(), i)))
	}
}

// note is the log's signed checkpoint at its size now.
func (l *aLog) note() []byte {
	l.t.Helper()
	h := l.tree.Head()
	root, _ := hex.DecodeString(h.Root)
	c := checkpoint.Checkpoint{Origin: origin, Size: int64(h.Size)}
	copy(c.Root[:], root)
	sig, err := l.key.Sign(c.Text())
	if err != nil {
		l.t.Fatal(err)
	}
	return []byte(checkpoint.Note{Text: c.Text(), Sigs: []checkpoint.Signature{sig}}.String())
}

func (l *aLog) request(old int) Request {
	l.t.Helper()
	r := Request{Old: int64(old), Note: l.note()}
	if old > 0 && old < l.tree.Size() {
		p, err := l.tree.ConsistencyProof(old, l.tree.Size())
		if err != nil {
			l.t.Fatal(err)
		}
		if r.Proof, err = translog.DecodeHashes(p); err != nil {
			l.t.Fatal(err)
		}
	}
	return r
}

func signers(t *testing.T) []checkpoint.Signer {
	t.Helper()
	ed, err := checkpoint.Cosigner("witness.example/w1", ed25519.NewKeyFromSeed(seed("w1 ed25519")), nil)
	if err != nil {
		t.Fatal(err)
	}
	mk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), seed("w1 ml-dsa-44"))
	if err != nil {
		t.Fatal(err)
	}
	ml, err := checkpoint.Cosigner("witness.example/w1", mk, nil)
	if err != nil {
		t.Fatal(err)
	}
	return []checkpoint.Signer{ed, ml}
}

func status(err error) int {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Status
	}
	return 0
}

// A witness cosigns a log's first checkpoint, and after it only checkpoints
// proved to extend the last; it refuses a checkpoint it cannot cosign as the
// same history, keeping as evidence only what the log's own key contradicts;
// and it remembers across a restart.
func TestAWitnessCosignsOnlyAHistoryThatGrows(t *testing.T) {
	log := newLog(t, "the log")
	path := filepath.Join(t.TempDir(), "witness.json")
	ws := signers(t)
	w, err := New(ws, []checkpoint.Verifier{log.key.Verifier()}, path)
	if err != nil {
		t.Fatal(err)
	}
	verifiers := []checkpoint.Verifier{log.key.Verifier(), ws[0].Verifier(), ws[1].Verifier()}
	cosigned := func(req Request) {
		t.Helper()
		sigs, err := w.Add(req)
		if err != nil {
			t.Fatalf("refused: %v", err)
		}
		n, _ := checkpoint.ParseNote(req.Note)
		n.Sigs = append(n.Sigs, sigs...)
		if _, good, err := checkpoint.Open([]byte(n.String()), verifiers); err != nil || len(good) != 3 {
			t.Fatalf("the cosignatures do not verify: %d %v", len(good), err)
		}
	}

	log.grow(3, "a")
	cosigned(log.request(0))
	// A log that does not know where the witness is learns it.
	log.grow(2, "a")
	if _, err := w.Add(log.request(0)); status(err) != http.StatusConflict || err.(*Refusal).Size != 3 {
		t.Fatalf("an old size the witness did not cosign: %v", err)
	}
	cosigned(log.request(3))
	// The same checkpoint again is cosigned again.
	cosigned(log.request(5))

	// A log that signs another tree of the same size is caught.
	fork := newLog(t, "the log")
	fork.grow(5, "b")
	if _, err := w.Add(fork.request(5)); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("two roots at one size: %v", err)
	}
	// Sent again, it is the evidence already kept.
	if _, err := w.Add(fork.request(5)); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("two roots at one size, again: %v", err)
	}
	// And one that grows a rewritten history from the size the witness
	// holds, with the proof that history has, is refused, and not kept: a
	// proof that does not hold proves nothing about the log, since anybody
	// may send its checkpoints with any proof.
	fork.grow(2, "b")
	if _, err := w.Add(fork.request(5)); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a rewritten history: %v", err)
	}
	if f := w.State().Forks; len(f) != 1 || f[0].Origin != origin || f[0].Cosigned == f[0].Offered {
		t.Fatalf("the evidence kept: %+v", f)
	}

	for name, c := range map[string]struct {
		req  Request
		want int
	}{
		"a size smaller than the old one": {Request{Old: 9, Note: log.note()}, http.StatusBadRequest},
		"another log's key": {func() Request {
			other := newLog(t, "somebody else")
			other.grow(6, "a")
			return other.request(5)
		}(), http.StatusForbidden},
		"a log this witness does not witness": {func() Request {
			k, _ := checkpoint.LogSigner("example.com/other", ed25519.NewKeyFromSeed(seed("x")))
			c := checkpoint.Checkpoint{Origin: "example.com/other", Size: 1, Root: sha256.Sum256(nil)}
			sig, _ := k.Sign(c.Text())
			return Request{Old: 0, Note: []byte(checkpoint.Note{Text: c.Text(), Sigs: []checkpoint.Signature{sig}}.String())}
		}(), http.StatusNotFound},
		"a proof sent to the same size": {Request{Old: 5, Proof: [][]byte{make([]byte, 32)}, Note: log.note()},
			http.StatusUnprocessableEntity},
	} {
		if _, err := w.Add(c.req); status(err) != c.want {
			t.Errorf("%s: %v, want %d", name, err, c.want)
		}
	}

	// A wrong proof from the right size.
	log.grow(4, "a")
	bad := log.request(5)
	bad.Proof[0][0] ^= 1
	if _, err := w.Add(bad); status(err) != http.StatusUnprocessableEntity {
		t.Errorf("a proof altered: %v", err)
	}
	// Anybody sending the log's real checkpoints with wrong proofs has the
	// witness report no fork, however often, and the log's own request
	// with the right proof is cosigned after them.
	for range maxForks + 1 {
		if _, err := w.Add(bad); status(err) != http.StatusUnprocessableEntity {
			t.Fatalf("a proof altered: %v", err)
		}
	}
	if f := w.State().Forks; len(f) != 1 {
		t.Fatalf("wrong proofs kept as forks: %d", len(f))
	}
	cosigned(log.request(5))

	// Restarted, it remembers.
	again, err := New(ws, []checkpoint.Verifier{log.key.Verifier()}, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Add(log.request(0)); status(err) != http.StatusConflict || err.(*Refusal).Size != 9 {
		t.Errorf("a witness restarted forgot what it cosigned: %v", err)
	}
	if len(again.State().Forks) != 1 {
		t.Errorf("the evidence after a restart: %d", len(again.State().Forks))
	}
}

// A witness that cannot write its state cosigns nothing: a cosignature it
// does not remember is one it could contradict.
func TestAWitnessThatCannotRememberSignsNothing(t *testing.T) {
	log := newLog(t, "the log")
	dir := t.TempDir()
	w, err := New(signers(t), []checkpoint.Verifier{log.key.Verifier()}, filepath.Join(dir, "gone", "witness.json"))
	if err != nil {
		t.Fatal(err)
	}
	log.grow(2, "a")
	if sigs, err := w.Add(log.request(0)); err == nil || len(sigs) != 0 {
		t.Fatalf("cosigned without keeping state: %v", err)
	}
	if len(w.State().Logs) != 0 {
		t.Error("the state in memory moved without the file")
	}
}

// Over HTTP, as c2sp.org/tlog-witness has it: the log's client asks, a 409
// carries the witness's size, and the monitoring address serves the newest
// cosigned checkpoint.
func TestTheProtocolOverHTTP(t *testing.T) {
	log := newLog(t, "the log")
	ws := signers(t)
	w, err := New(ws, []checkpoint.Verifier{log.key.Verifier()}, filepath.Join(t.TempDir(), "w.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(w.Handler())
	defer srv.Close()
	ctx := context.Background()

	log.grow(4, "a")
	sigs, err := Ask(ctx, srv.Client(), srv.URL, log.request(0))
	if err != nil || len(sigs) != 2 {
		t.Fatalf("%d %v", len(sigs), err)
	}
	log.grow(1, "a")
	var conflict *Conflict
	if _, err := Ask(ctx, srv.Client(), srv.URL, log.request(1)); !errors.As(err, &conflict) || conflict.Size != 4 {
		t.Fatalf("a 409: %v", err)
	}
	if _, err := Ask(ctx, srv.Client(), srv.URL+"/", log.request(4)); err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte(origin))
	resp, err := http.Get(srv.URL + "/" + hex.EncodeToString(sum[:]) + "/checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	n, good, err := checkpoint.Open(body, []checkpoint.Verifier{log.key.Verifier(), ws[0].Verifier(), ws[1].Verifier()})
	if err != nil || len(good) != 3 || !strings.Contains(n.Text, "\n5\n") {
		t.Fatalf("the monitoring address: %d %v %q", len(good), err, body)
	}
	if resp, err := http.Get(srv.URL + "/" + strings.Repeat("0", 64) + "/checkpoint"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("a log never cosigned: %v %v", resp.StatusCode, err)
	}

	// Malformed requests are refused before anything is read as a note.
	for _, body := range []string{"old 01\n\nx", "nope\n\nx", "old 1\nnot base64\n\nx", "old 1"} {
		resp, err := http.Post(srv.URL+"/add-checkpoint", "text/plain", strings.NewReader(body))
		if err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: %v %v", body, resp.StatusCode, err)
		}
	}
	// A request body sent back as it was read.
	req := log.request(4)
	parsed, err := ParseRequest(req.Body())
	if err != nil || parsed.Old != 4 || len(parsed.Proof) != len(req.Proof) || string(parsed.Note) != string(req.Note) {
		t.Errorf("a request does not read back: %v", err)
	}
}

func TestAWitnessIsMadeOfTheRightKeys(t *testing.T) {
	log := newLog(t, "the log")
	ws := signers(t)
	path := filepath.Join(t.TempDir(), "w.json")
	if _, err := New(nil, []checkpoint.Verifier{log.key.Verifier()}, path); err == nil {
		t.Error("a witness with no key")
	}
	if _, err := New(ws, nil, path); err == nil {
		t.Error("a witness of no log")
	}
	if _, err := New(ws, []checkpoint.Verifier{ws[0].Verifier()}, path); err == nil {
		t.Error("a witness's key taken as a log's")
	}
	other, _ := checkpoint.Cosigner("witness.example/w2", ed25519.NewKeyFromSeed(seed("w2")), nil)
	if _, err := New([]checkpoint.Signer{ws[0], other}, []checkpoint.Verifier{log.key.Verifier()}, path); err == nil {
		t.Error("a witness with keys under two names")
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ws, []checkpoint.Verifier{log.key.Verifier()}, path); err == nil {
		t.Error("a state file that is not one was taken")
	}
}
