// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package witness cosigns transparency logs' checkpoints, and asks
// witnesses to cosign Quilzo's, by the protocol in c2sp.org/tlog-witness.
//
// # What a witness is for
//
// A log's own signature proves what the log said. A witness's proves that it
// said the same to the witness as to everybody else the witness has spoken
// for: a witness keeps the last checkpoint it cosigned for each log, and
// cosigns a new one only with a proof that the new tree holds the old one as
// it was. A log that shows one history to an auditor and another to a court
// has to get every witness to sign both, and a witness that has signed one
// signs no other.
//
// # What it refuses, and keeps
//
// A checkpoint the log did not sign; one smaller than the last it cosigned;
// one of the same size with another root; one larger without a proof that it
// extends the last. Two roots of one size are the log contradicting itself,
// signed by its own key, which is the evidence a witness exists to catch:
// both checkpoints are kept, as the log signed them, in the witness's state
// file, and `quilzo witness show` shows them. A larger one without the proof
// is refused and not kept. The proof is the sender's, and anybody may send a
// log's checkpoints, which are public: one sent with a wrong proof proves
// nothing about the log, and keeping it let anybody who could reach the
// witness have it report a fork, and fill the room kept for real ones.
//
// The old size the log sends must be the size the witness last cosigned;
// otherwise the answer is 409 with that size, so a log that lost count, or
// that has never been here, learns where to start. The check and the write
// of the new state are one step under one lock, and the state is on disk
// before the cosignature is sent, so a witness that crashes between them has
// signed nothing it does not remember.
package witness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/translog"
)

// maxProof is the most consistency-proof lines a request may carry, as the
// protocol sets it.
const maxProof = 63

// maxRequest bounds a request: a note with a log's signature and a few
// cosignatures, and sixty-three proof lines.
const maxRequest = 1 << 16

// Latest is the last checkpoint a witness cosigned for one log.
type Latest struct {
	Size int64 `json:"size"`
	// Root is the checkpoint's root, base64 as the checkpoint writes it.
	Root string `json:"root"`
	// Note is the checkpoint as the log signed it, with this witness's
	// cosignatures: what the monitoring address serves.
	Note string    `json:"note"`
	At   time.Time `json:"at"`
}

// Fork is two checkpoints a log signed that this witness could not cosign
// as one history, kept as the log signed them: the same size with two
// roots, a contradiction under the log's own key.
type Fork struct {
	Origin string `json:"origin"`
	// Why says what the two contradict.
	Why string `json:"why"`
	// Cosigned is the checkpoint this witness had cosigned; Offered is the
	// one the log sent after it.
	Cosigned string    `json:"cosigned"`
	Offered  string    `json:"offered"`
	Seen     time.Time `json:"seen"`
}

// State is what a witness keeps, in one file.
type State struct {
	Logs  map[string]Latest `json:"logs"`
	Forks []Fork            `json:"forks,omitempty"`
}

// maxForks bounds the evidence kept for one log, so a log refused on every
// request cannot fill the disk; the first are the ones that matter.
const maxForks = 16

// Witness cosigns the checkpoints of the logs it is given.
type Witness struct {
	mu      sync.Mutex
	signers []checkpoint.Signer
	logs    map[string][]checkpoint.Verifier
	path    string
	state   State
	now     func() time.Time
}

// New is a witness that cosigns with signers, under one name, for the logs
// whose keys it is given, keeping its state at path. A log's key is named
// for its origin, as c2sp.org/tlog-checkpoint says it should be.
func New(signers []checkpoint.Signer, logs []checkpoint.Verifier, path string) (*Witness, error) {
	if len(signers) == 0 {
		return nil, errors.New("a witness needs a key to cosign with")
	}
	name := signers[0].Verifier().Name()
	for _, s := range signers {
		if !s.Verifier().Cosigner() || s.Verifier().Name() != name {
			return nil, errors.New("a witness cosigns with witness keys, all under one name")
		}
	}
	w := &Witness{signers: signers, logs: map[string][]checkpoint.Verifier{}, path: path, now: time.Now,
		state: State{Logs: map[string]Latest{}}}
	for _, v := range logs {
		if v.Cosigner() {
			return nil, fmt.Errorf("%s is a witness's key, not a log's", v.Name())
		}
		w.logs[v.Name()] = append(w.logs[v.Name()], v)
	}
	if len(w.logs) == 0 {
		return nil, errors.New("a witness needs the key of at least one log to witness")
	}
	raw, err := atomicfile.Read(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(raw, &w.state); err != nil {
			return nil, fmt.Errorf("%s is not a witness's state: %w", path, err)
		}
		if w.state.Logs == nil {
			w.state.Logs = map[string]Latest{}
		}
	}
	return w, nil
}

// Name is the witness's name, which its keys are under.
func (w *Witness) Name() string { return w.signers[0].Verifier().Name() }

// State is a copy of what the witness keeps.
func (w *Witness) State() State {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := State{Logs: map[string]Latest{}, Forks: append([]Fork(nil), w.state.Forks...)}
	for k, v := range w.state.Logs {
		s.Logs[k] = v
	}
	return s
}

// Refusal is an add-checkpoint request refused, with the status the
// protocol gives it.
type Refusal struct {
	Status int
	Reason string
	// Size is the size the witness last cosigned, on a 409.
	Size int64
}

func (r *Refusal) Error() string { return fmt.Sprintf("%d: %s", r.Status, r.Reason) }

func refuse(status int, format string, args ...any) *Refusal {
	return &Refusal{Status: status, Reason: fmt.Sprintf(format, args...)}
}

// Request is an add-checkpoint request, read.
type Request struct {
	Old   int64
	Proof [][]byte
	Note  []byte
}

// ParseRequest reads an add-checkpoint body: "old N", the proof's lines,
// a blank line, and the signed checkpoint.
func ParseRequest(body []byte) (Request, error) {
	var r Request
	head, note, ok := bytes.Cut(body, []byte("\n\n"))
	if !ok {
		return r, errors.New("there is no blank line before the checkpoint")
	}
	lines := strings.Split(string(head), "\n")
	old, ok := strings.CutPrefix(lines[0], "old ")
	n, err := strconv.ParseInt(old, 10, 64)
	if !ok || err != nil || n < 0 || old != strconv.FormatInt(n, 10) {
		return r, fmt.Errorf("%q is not an old size", lines[0])
	}
	r.Old = n
	if len(lines)-1 > maxProof {
		return r, fmt.Errorf("a proof of %d lines; the most is %d", len(lines)-1, maxProof)
	}
	for _, l := range lines[1:] {
		h, err := base64.StdEncoding.Strict().DecodeString(l)
		if err != nil || len(h) != sha256.Size {
			return r, fmt.Errorf("%q is not a proof hash", l)
		}
		r.Proof = append(r.Proof, h)
	}
	r.Note = note
	return r, nil
}

// Body is the request as it is sent.
func (r Request) Body() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "old %d\n", r.Old)
	for _, h := range r.Proof {
		b.WriteString(base64.StdEncoding.EncodeToString(h) + "\n")
	}
	b.WriteString("\n")
	b.Write(r.Note)
	return b.Bytes()
}

// emptyRoot is the root of a tree of no leaves, which RFC 6962 sets.
var emptyRoot = sha256.Sum256(nil)

// Add answers an add-checkpoint request: the cosignature lines, or a
// Refusal.
func (w *Witness) Add(req Request) ([]checkpoint.Signature, error) {
	n, err := checkpoint.ParseNote(req.Note)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	c, err := checkpoint.Parse(n.Text)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	keys, ok := w.logs[c.Origin]
	if !ok {
		return nil, refuse(http.StatusNotFound, "this witness does not witness %s", c.Origin)
	}
	if _, _, err := checkpoint.Open(req.Note, keys); err != nil {
		return nil, refuse(http.StatusForbidden, "the checkpoint is not signed by %s's key: %v", c.Origin, err)
	}
	if req.Old > c.Size {
		return nil, refuse(http.StatusBadRequest, "the old size %d is larger than the checkpoint's %d", req.Old, c.Size)
	}
	if c.Size > math.MaxInt || req.Old > math.MaxInt {
		return nil, refuse(http.StatusBadRequest, "a size this witness cannot hold")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	last := w.state.Logs[c.Origin]
	if req.Old != last.Size {
		r := refuse(http.StatusConflict, "this witness last cosigned %s at %d, not %d", c.Origin, last.Size, req.Old)
		r.Size = last.Size
		return nil, r
	}
	root := base64.StdEncoding.EncodeToString(c.Root[:])
	switch {
	case c.Size == 0 && c.Root != emptyRoot:
		return nil, refuse(http.StatusUnprocessableEntity, "a tree of no entries has the root of nothing, and this one does not")
	case (req.Old == 0 || req.Old == c.Size) && len(req.Proof) != 0:
		return nil, refuse(http.StatusUnprocessableEntity, "a proof from a tree of no entries, or to the same size, is empty")
	case req.Old == c.Size && last.Note != "" && root != last.Root:
		w.fork(c.Origin, "two checkpoints of one size with different roots, both signed by the log", last.Note, string(req.Note))
		return nil, refuse(http.StatusUnprocessableEntity,
			"%s signed two checkpoints of %d entries with different roots: this witness keeps both", c.Origin, c.Size)
	case req.Old > 0 && req.Old < c.Size:
		old, err := base64.StdEncoding.DecodeString(last.Root)
		if err != nil {
			return nil, fmt.Errorf("the state holds a root that is not base64: %w", err)
		}
		if err := translog.VerifyConsistency(int(req.Old), int(c.Size), req.Proof, old, c.Root[:]); err != nil {
			// Refused, and not kept: the proof is the sender's.
			return nil, refuse(http.StatusUnprocessableEntity,
				"the checkpoint of %d entries does not extend the one of %d this witness cosigned: %v", c.Size, req.Old, err)
		}
	}

	var sigs []checkpoint.Signature
	for _, s := range w.signers {
		sig, err := s.Sign(n.Text)
		if err != nil {
			return nil, refuse(http.StatusUnprocessableEntity, "%v", err)
		}
		sigs = append(sigs, sig)
	}
	cosigned := checkpoint.Note{Text: n.Text, Sigs: append(append([]checkpoint.Signature(nil), n.Sigs...), sigs...)}
	next := w.state
	next.Logs = map[string]Latest{}
	for k, v := range w.state.Logs {
		next.Logs[k] = v
	}
	next.Logs[c.Origin] = Latest{Size: c.Size, Root: root, Note: cosigned.String(), At: w.now().UTC()}
	if err := w.save(next); err != nil {
		return nil, fmt.Errorf("the witness could not keep its state, so it signs nothing: %w", err)
	}
	w.state = next
	return sigs, nil
}

// fork keeps two checkpoints it could not cosign as one history, under the
// lock.
func (w *Witness) fork(origin, why, cosigned, offered string) {
	n := 0
	for _, f := range w.state.Forks {
		// The same pair sent again is the evidence already kept, and kept
		// again it would take the room of another.
		if f.Origin == origin && f.Cosigned == cosigned && f.Offered == offered {
			return
		}
		if f.Origin == origin {
			n++
		}
	}
	if n >= maxForks {
		return
	}
	next := w.state
	next.Forks = append(append([]Fork(nil), w.state.Forks...),
		Fork{Origin: origin, Why: why, Cosigned: cosigned, Offered: offered, Seen: w.now().UTC()})
	if w.save(next) == nil {
		w.state = next
	}
}

// save writes the state whole (atomicfile), so a crash leaves the old state
// or the new and never half of one.
func (w *Witness) save(s State) error {
	raw, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(w.path, append(raw, '\n'), 0o600)
}

// Handler serves the protocol: POST /add-checkpoint, and GET
// /<hex SHA-256 of an origin>/checkpoint, the newest checkpoint cosigned for
// that log.
func (w *Witness) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /add-checkpoint", func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequest+1))
		if err != nil || len(body) > maxRequest {
			http.Error(rw, "the request is too long", http.StatusRequestEntityTooLarge)
			return
		}
		req, err := ParseRequest(body)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		sigs, err := w.Add(req)
		var ref *Refusal
		switch {
		case errors.As(err, &ref) && ref.Status == http.StatusConflict:
			rw.Header().Set("Content-Type", "text/x.tlog.size")
			rw.WriteHeader(http.StatusConflict)
			fmt.Fprintf(rw, "%d\n", ref.Size)
			return
		case errors.As(err, &ref):
			http.Error(rw, ref.Reason, ref.Status)
			return
		case err != nil:
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		rw.Header().Set("Content-Type", "text/x.tlog.signature")
		for _, s := range sigs {
			io.WriteString(rw, s.Line())
		}
	})
	mux.HandleFunc("GET /{origin}/checkpoint", func(rw http.ResponseWriter, r *http.Request) {
		want := r.PathValue("origin")
		for origin, l := range w.State().Logs {
			sum := sha256.Sum256([]byte(origin))
			if hex.EncodeToString(sum[:]) == want {
				rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
				io.WriteString(rw, l.Note)
				return
			}
		}
		http.NotFound(rw, r)
	})
	return mux
}

// Conflict is a witness that last cosigned another size than the one sent:
// Size is that size.
type Conflict struct{ Size int64 }

func (c *Conflict) Error() string {
	return fmt.Sprintf("the witness last cosigned this log at %d entries", c.Size)
}

// Ask sends an add-checkpoint request to the witness at base, and returns
// the signature lines it answers with, unverified: the caller checks them
// against the witness's keys. A 409 is a *Conflict.
func Ask(ctx context.Context, client *http.Client, base string, req Request) ([]checkpoint.Signature, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+"/add-checkpoint",
		bytes.NewReader(req.Body()))
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(hr)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRequest))
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		s := strings.TrimSuffix(string(body), "\n")
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || s != strconv.FormatInt(n, 10) {
			return nil, fmt.Errorf("the witness answered 409 without a size it last cosigned")
		}
		return nil, &Conflict{Size: n}
	default:
		return nil, fmt.Errorf("the witness answered %d: %s", resp.StatusCode, oneLine(string(body)))
	}
	var sigs []checkpoint.Signature
	for rest := string(body); rest != ""; {
		line, after, found := strings.Cut(rest, "\n")
		if !found {
			return nil, errors.New("the witness's answer does not end its last line")
		}
		s, err := checkpoint.ParseSignature(line + "\n")
		if err != nil {
			return nil, fmt.Errorf("the witness answered with something that is not a signature: %w", err)
		}
		sigs = append(sigs, s)
		rest = after
	}
	if len(sigs) == 0 {
		return nil, errors.New("the witness answered with no signature")
	}
	return sigs, nil
}

// oneLine is a reply's first line, bounded, for an error message.
func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.ToValidUTF8(plaintext.Clip(s, 200, ""), "?")
}
