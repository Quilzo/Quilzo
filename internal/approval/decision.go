// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package approval

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/register"
)

// Decisions outside the register, approved the way the register's are.
//
// An agent's step that asks a person first is the same kind of thing as a
// risk accepted: somebody agrees to something, and what matters later is
// what they were shown and whether that is what happened. It was approved
// by a click on whatever the page showed then, or by a command naming the
// run and the step, and nothing tied the approval to the action: a session
// somebody else held approved it as well as its owner, and the record said
// who clicked and not what they agreed to.
//
// So a decision outside the register is a surface too. The source writes
// down exactly what deciding lets happen (the agent, the action with its
// whole input, why it waits), and the approver's passkey signs the hash of
// that, or an administrator at the console types the hash back. The
// surface is kept beside the store under its hash and the evidence beside
// it, so the place that then acts reads back what was approved and holds
// what it is about to do to it (Holds): an approval of one action is never
// taken for another, and "what you approved is what ran" is a check, not a
// sentence. Each is in the audit log with both hashes.
//
// Several decisions of one kind that are the same thing (one action,
// waiting in several runs) are approved together over one surface that
// names each of them (Together), with one signature.

// DecisionVersion names the way a decision's surface is written, inside
// the bytes that are hashed, so one written another way later never hashes
// the same.
const DecisionVersion = "quilzo-decision/1"

// ForDecision is what a passkey signs approving a decision outside the
// register: its own purpose, so a signature given for a record of the
// register is never taken for an agent's step, or the other way round.
const ForDecision Purpose = "decide"

func declareDecision() { tags[ForDecision] = "quilzo.decide.v1\x00" }

// batchID is the ID of a surface that decides several at once.
const batchID = "batch"

// Decision is a decision outside the register, as its approver is shown
// it.
type Decision struct {
	Version string `json:"v"`
	// Source is what it is: run, for an agent's step.
	Source string `json:"source"`
	// ID is what the source calls it (RUN/STEP for a run's step), or
	// "batch" for several at once.
	ID string `json:"id"`
	// What is exactly what deciding lets happen, as canonical JSON: for a
	// batch, {"each": what each lets happen, "ids": the IDs, in order}.
	What json.RawMessage `json:"what"`
	// Resource is where it is recorded in the audit log; not part of what
	// is approved.
	Resource string `json:"-"`
}

// NewDecision is a decision as its source shows it. what is written as
// canonical JSON: a struct's fields in their order and a map's keys sorted,
// as encoding/json writes them, with nothing between.
func NewDecision(source, id, resource string, what any) (Decision, error) {
	raw, err := canonicalJSON(what)
	if err != nil {
		return Decision{}, err
	}
	if source == "" || id == "" || id == batchID {
		return Decision{}, fmt.Errorf("a decision names its source and what that source calls it")
	}
	return Decision{Version: DecisionVersion, Source: source, ID: id, What: raw, Resource: resource}, nil
}

// Together is one surface for several decisions of a source that let the
// same thing happen, each named by its ID in the order shown. A batch of
// one is that one decision.
func Together(ds []Decision) (Decision, error) {
	switch len(ds) {
	case 0:
		return Decision{}, fmt.Errorf("a batch decides something")
	case 1:
		return ds[0], nil
	}
	first := ds[0]
	ids := make([]string, 0, len(ds))
	for _, d := range ds {
		if d.Source != first.Source || !bytes.Equal(d.What, first.What) {
			return Decision{}, errRefused("a batch is of decisions that let the same thing happen, and %s does not", d.ID)
		}
		if slices.Contains(ids, d.ID) {
			return Decision{}, fmt.Errorf("%s is in the batch twice", d.ID)
		}
		ids = append(ids, d.ID)
	}
	raw, err := canonicalJSON(struct {
		Each json.RawMessage `json:"each"`
		IDs  []string        `json:"ids"`
	}{first.What, ids})
	if err != nil {
		return Decision{}, err
	}
	return Decision{Version: DecisionVersion, Source: first.Source, ID: batchID, What: raw, Resource: first.Resource}, nil
}

// Digest is the decision's hash: SHA-256 over its JSON.
func (d Decision) Digest() register.Digest {
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return register.Digest("sha256:" + hex.EncodeToString(sum[:]))
}

// Covers reports whether approving d approved x: x itself, or a batch
// that names x and lets happen exactly what x does.
func (d Decision) Covers(x Decision) bool {
	if d.Version != x.Version || d.Source != x.Source {
		return false
	}
	if d.ID != batchID {
		return d.ID == x.ID && bytes.Equal(d.What, x.What)
	}
	var b struct {
		Each json.RawMessage `json:"each"`
		IDs  []string        `json:"ids"`
	}
	return json.Unmarshal(d.What, &b) == nil && bytes.Equal(b.Each, x.What) && slices.Contains(b.IDs, x.ID)
}

// canonicalJSON is v as encoding/json writes it, compacted.
func canonicalJSON(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decided is a decision approved: the hash of what was shown, the hash of
// the approver's evidence, and how they gave it.
type Decided struct {
	Surface  register.Digest `json:"surface"`
	Evidence register.Digest `json:"evidence"`
	Method   register.Method `json:"method"`
}

// AuditDecided is the name a decision outside the register is recorded
// under when it is approved, and AuditRefused (shared with the register's)
// when an approval of one is refused.
const AuditDecided = "approval.decided"

// Decide approves a decision as a person: their passkey's assertion over
// its hash, or the hash typed back at the console. The source has already
// said the person may decide it (its own rules: who started a run, whose
// sponsor they are); this holds them to the rules every approval is held
// to, keeps the surface and the evidence beside the store, and records it.
func (m *Approvals) Decide(by Person, d Decision, proof Proof) (*Decided, error) {
	if m.Audit == nil {
		return nil, fmt.Errorf("the approvals have no audit log to record a decision in, so nothing is approved")
	}
	if d.Version != DecisionVersion || d.Source == "" || d.ID == "" {
		return nil, fmt.Errorf("that is not a decision this program shows")
	}
	pol, err := m.policy()
	if err != nil {
		return nil, err
	}
	surface := d.Digest()
	refuse := func(err error) (*Decided, error) {
		m.recordDecision(by, d, audit.Denied, AuditRefused, map[string]string{"why": err.Error()})
		return nil, err
	}
	if err := m.mayDecide(pol, by); err != nil {
		return refuse(err)
	}
	subject, err := m.people().Pseudonym(by.Name)
	if err != nil {
		return nil, err
	}
	ev, err := m.evidenceOf(by, subject, ForDecision, surface, proof, m.now())
	if err != nil {
		return refuse(err)
	}
	if err := keepDecision(m.Root, d); err != nil {
		return nil, err
	}
	evd, err := keep(m.Root, ev)
	if err != nil {
		return nil, err
	}
	out := &Decided{Surface: surface, Evidence: evd, Method: ev.Method}
	if err := m.recordDecision(by, d, audit.Success, AuditDecided, map[string]string{"evidence": string(evd),
		"method": string(ev.Method)}); err != nil {
		return nil, err
	}
	return out, nil
}

// recordDecision puts a decision, approved or refused, in the audit log.
func (m *Approvals) recordDecision(by Person, d Decision, outcome audit.Outcome, action string, more map[string]string) error {
	if m.Audit == nil {
		return nil
	}
	kind := by.Kind
	if !kind.Valid() {
		kind = audit.KindUnknown
	}
	detail := map[string]string{"source": d.Source, "decision": d.ID, "surface": string(d.Digest())}
	for k, v := range more {
		detail[k] = v
	}
	resource := d.Resource
	if resource == "" {
		resource = "/"
	}
	return m.Audit(audit.Record{Action: action, Resource: resource, Outcome: outcome, Principal: by.Name,
		Kind: kind, Verified: by.Verified && kind != audit.KindUnknown, Detail: detail})
}

// ErrNotApproved is an approval that does not hold for what is about to
// happen: given for something else, by somebody else, or not given.
var ErrNotApproved = errors.New("not approved")

type notApproved struct{ msg string }

func (e notApproved) Error() string        { return e.msg }
func (e notApproved) Is(target error) bool { return target == ErrNotApproved }

// Holds checks, where a decision is acted on, that it was approved: the
// surface kept under surface covers what is about to happen, the evidence
// kept under evidence is a signature over that surface that holds by
// itself, and it was given by the person the action names, as people knows
// them. What is about to happen is d, written by the source from what it
// is about to do, and not from anything the approval carried.
func Holds(root string, people interface {
	Known(name string) (register.ID, bool)
}, d Decision, surface, evidence register.Digest, by string) error {
	if surface == "" || evidence == "" {
		return notApproved{"nothing was approved: an approval is a signature over the hash of what was shown"}
	}
	shown, err := LoadDecision(root, surface)
	if err != nil {
		return notApproved{fmt.Sprintf("the approval names %s, which is not a decision kept here: %v", surface, err)}
	}
	if !shown.Covers(d) {
		return notApproved{fmt.Sprintf("what was approved (%s) is not what is about to happen (%s): it changed "+
			"after it was shown. Nothing was done; show it again and approve what it shows", surface, d.Digest())}
	}
	ev, err := LoadEvidence(root, evidence)
	if err != nil {
		return notApproved{err.Error()}
	}
	if ev.Purpose != ForDecision || ev.For != surface {
		return notApproved{fmt.Sprintf("the evidence %s is not a signature over %s", evidence, surface)}
	}
	if err := ev.Check(); err != nil {
		return notApproved{err.Error()}
	}
	if people != nil {
		if who, ok := people.Known(by); !ok || who != ev.Subject {
			return notApproved{"the approval was given by somebody other than the person it names"}
		}
	}
	return nil
}

// decisionDir is where the surfaces of decisions outside the register are
// kept, each under its hash.
func decisionDir(root string) string { return filepath.Join(root, "approvals", "decisions") }

func decisionPath(root string, d register.Digest) (string, error) {
	if !d.Valid() {
		return "", fmt.Errorf("%q is not the hash of a decision", clip(string(d)))
	}
	return filepath.Join(decisionDir(root), strings.TrimPrefix(string(d), "sha256:")+".json"), nil
}

// keepDecision writes a decision's surface beside the store under its
// hash, once.
func keepDecision(root string, d Decision) error {
	path, err := decisionPath(root, d.Digest())
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, raw, 0o600)
}

// LoadDecision reads the surface kept under a hash, and refuses a file that
// is not what its name says.
func LoadDecision(root string, d register.Digest) (Decision, error) {
	path, err := decisionPath(root, d)
	if err != nil {
		return Decision{}, err
	}
	raw, err := atomicfile.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Decision{}, fmt.Errorf("no decision is kept under %s", d)
	}
	if err != nil {
		return Decision{}, err
	}
	var out Decision
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return Decision{}, fmt.Errorf("the decision kept as %s does not read as one: %w", d, err)
	}
	if out.Digest() != d {
		return Decision{}, fmt.Errorf("the decision kept as %s is not what that hash names", d)
	}
	return out, nil
}
