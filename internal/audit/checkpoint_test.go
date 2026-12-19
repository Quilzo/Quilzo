// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package audit_test

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/checkpoint"
)

// Every head the log's key signs carries the same head as a checkpoint,
// signed as a note by the Ed25519 half, which a witness checks with the
// verifier key the log publishes and nothing else.
func TestASignedHeadCarriesItsCheckpoint(t *testing.T) {
	l, err := audit.New(audit.Options{Path: filepath.Join(t.TempDir(), "audit.jsonl"), Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"publish", "page.edited", "publish"} {
		if _, err := l.Append(audit.Record{Action: a, Resource: "/", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: true}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := l.Events()
	if err != nil {
		t.Fatal(err)
	}
	h, err := audit.TreeHead(events, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := signer(t)
	sh, err := s.Sign(h)
	if err != nil {
		t.Fatal(err)
	}
	if sh.Checkpoint == "" {
		t.Fatal("a signed head carries no checkpoint")
	}
	n, err := sh.Note()
	if err != nil {
		t.Fatal(err)
	}
	c, err := checkpoint.Parse(n.Text)
	if err != nil || c.Size != int64(h.Size) || c.Origin != checkpoint.Origin(sh.KeyID) {
		t.Fatalf("%+v %v", c, err)
	}
	v, err := s.Verifier().CheckpointVerifier()
	if err != nil {
		t.Fatal(err)
	}
	// Published as a string, read back as one: what a witness is given.
	pub, err := checkpoint.ParseVKey(v.VKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, good, err := checkpoint.Open([]byte(n.String()), []checkpoint.Verifier{pub}); err != nil || len(good) != 1 {
		t.Fatalf("the checkpoint does not verify with the published key: %v", err)
	}
	// Another log's key does not verify it.
	other, err := signer(t).Verifier().CheckpointVerifier()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := checkpoint.Open([]byte(n.String()), []checkpoint.Verifier{other}); err == nil {
		t.Error("another log's key verified this checkpoint")
	}
	// The head's own signatures are unchanged by it.
	if err := s.Verifier().Verify(sh); err != nil {
		t.Error(err)
	}
	// The one key signs two messages that cannot be one another: a note
	// holds no zero byte, and a head's message begins with one after its
	// context.
	if bytes.IndexByte([]byte(n.Text), 0) >= 0 {
		t.Error("a checkpoint holds a zero byte")
	}
}

// A head signed before checkpoints says so when asked for one, rather than
// making one up.
func TestAHeadWithoutACheckpointSaysSo(t *testing.T) {
	sh := audit.SignedHead{Head: audit.Head{Size: 1, Root: "00", At: "x"}, KeyID: "0123456789abcdef"}
	if _, err := sh.Note(); err == nil {
		t.Error("a head with no checkpoint signature gave a note")
	}
}
