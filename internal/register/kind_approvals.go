// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package register

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/quilzo/quilzo/internal/translog"
)

// The kinds that hold what happened to approvals after they were given: the
// review a decision made alone owes, and the batch in which several were
// approved by one assertion. The approval itself is never one of these: it
// lives in the record it decides (types.go).

// ReviewOutcome is what a compensating review found.
type ReviewOutcome string

// Values lists the outcomes: the reviewer upheld the decision, or challenged
// it, which leaves it standing and on the record as challenged until it is
// decided again.
func (ReviewOutcome) Values() []string { return []string{"upheld", "challenged"} }

// Review is the compensating review of a decision made alone: somebody other
// than the person who made it looked at exactly what they approved and said
// whether it stands. A team of one approves alone because there is nobody
// else to ask at the time; the review is the second pair of eyes arriving
// later, and until it does the decision carries a badge saying so.
type Review struct {
	About    ID            `json:"about" reg:"required" about:"the record whose approval was made alone"`
	Surface  Digest        `json:"surface" reg:"required" about:"the hash of the approval it reviews, which is what the reviewer was shown"`
	Reviewer ID            `json:"reviewer" reg:"required,ref=Subject" about:"who reviewed it"`
	At       Time          `json:"at" reg:"required" about:"when they reviewed it"`
	Outcome  ReviewOutcome `json:"outcome" reg:"required" about:"whether the reviewer upheld the decision or challenged it"`
	// Assertion is the digest of the reviewer's authentication evidence,
	// bound to the same surface as the approval it reviews.
	Assertion Digest `json:"assertion" reg:"required" about:"the digest of the reviewer's authentication evidence, bound to the surface"`
	Method    Method `json:"method,omitempty" about:"how the evidence binds them: a passkey, or an administrator at the console"`
}

const KindReview Kind = "Review"

func (Review) Kind() Kind              { return KindReview }
func (r Review) Key() (string, string) { return Local, string(r.About) + "/" + string(r.Surface) }
func (Review) Check() error            { return nil }
func (r Review) index(w *Row) {
	w.About, w.Via, w.At, w.State = r.About.bytes(), r.Reviewer.bytes(), int64(r.At), ordinal(r.Outcome)
}

var _ = define[Review]("The compensating review of a decision made alone, by somebody else.", ClassRestricted, immutable)

// BatchItem is one record of a batch, as the approver was shown it.
type BatchItem struct {
	Record  ID     `json:"record" reg:"required" about:"the record approved"`
	Kind    string `json:"kind" reg:"required,label" about:"the record's kind"`
	Surface Digest `json:"surface" reg:"required" about:"the hash of what was shown of it, which is its leaf"`
	// Sampled marks the items the batch chose at random, which the approver
	// had to open before the batch could be approved; Opened says they did.
	Sampled bool `json:"sampled,omitempty" about:"it was one of the forced sample, which had to be opened first"`
	Opened  bool `json:"opened,omitempty" about:"the approver opened it before approving"`
	// Seconds is how long the approver spent on it: from opening it to
	// opening the next, or to approving the batch.
	Seconds int64 `json:"seconds,omitempty" reg:"min=0" about:"how long the approver spent on it, in seconds"`
}

// ApprovalBatch is several approvals given by one assertion: a passkey's
// signature over the Merkle root of the items' surfaces, in the order they
// were shown. Each record approved carries its own approval, whose signer
// names this root; this record shows which surfaces the root covers, which
// of them the approver was made to open, and how long each was looked at,
// which is what tells a batch approved with care from one approved without
// reading.
type ApprovalBatch struct {
	Root      Digest      `json:"root" reg:"required" about:"the Merkle root over the items' surfaces in the order shown; with the approver, its natural key"`
	Items     []BatchItem `json:"items" reg:"required,min=2" about:"the records approved, in the order they were shown"`
	Approver  ID          `json:"approver" reg:"required,ref=Subject" about:"who approved them, whose batch this is"`
	At        Time        `json:"at" reg:"required" about:"when"`
	Assertion Digest      `json:"assertion" reg:"required" about:"the digest of the approver's authentication evidence, bound to the root"`
	Method    Method      `json:"method,omitempty" about:"how the evidence binds them: a passkey, or an administrator at the console"`
	// Seconds is how long passed from the batch being shown to its being
	// approved.
	Seconds int64 `json:"seconds,omitempty" reg:"min=0" about:"how long passed from the batch being shown to its approval, in seconds"`
}

const KindApprovalBatch Kind = "ApprovalBatch"

// The key is the root and the approver: two people who approve the same
// decisions, as one that takes two of them asks, sign the same root, and
// each one's batch is a record of its own.
func (ApprovalBatch) Kind() Kind { return KindApprovalBatch }
func (b ApprovalBatch) Key() (string, string) {
	return Local, string(b.Root) + "/" + string(b.Approver)
}
func (b ApprovalBatch) Check() error {
	seen := map[ID]bool{}
	sampled := 0
	leaves := make([]Digest, 0, len(b.Items))
	for _, it := range b.Items {
		if seen[it.Record] {
			return fmt.Errorf("a batch holds each record once")
		}
		seen[it.Record] = true
		if it.Sampled {
			sampled++
			if !it.Opened {
				return fmt.Errorf("an item the batch chose to be opened was not opened before it was approved")
			}
		}
		leaves = append(leaves, it.Surface)
	}
	if sampled == 0 {
		return fmt.Errorf("a batch makes its approver open at least one of its items")
	}
	// The root is the items' and nothing else's: a record that said it
	// covered surfaces it does not would let one signature stand for
	// approvals nobody signed.
	if MerkleRoot(leaves) != b.Root {
		return fmt.Errorf("the root is not the Merkle root of the items' surfaces in the order shown")
	}
	return nil
}
func (b ApprovalBatch) index(r *Row) {
	r.Via, r.At, r.N = b.Approver.bytes(), int64(b.At), clamp32(int64(len(b.Items)))
}

var _ = define[ApprovalBatch]("Several approvals given by one assertion over the Merkle root of what was shown.",
	ClassRestricted, immutable)

// MerkleRoot is the root of an RFC 6962 Merkle tree over surfaces, built by
// internal/translog, the tree every log in Quilzo is: a leaf is SHA-256
// over a zero byte and the surface's 32 bytes, a node over a one byte and
// its two children, and a tree of n leaves is split at the largest power
// of two below n. The prefixes keep a leaf from ever being taken for a
// node, so no list of surfaces has the root of another. An empty list, or
// one with a surface that is not a digest, has no root.
func MerkleRoot(leaves []Digest) Digest {
	if len(leaves) == 0 {
		return ""
	}
	t := translog.New()
	for _, d := range leaves {
		raw, err := hex.DecodeString(strings.TrimPrefix(string(d), "sha256:"))
		if !d.Valid() || err != nil || len(raw) != sha256.Size {
			return ""
		}
		t.Append(raw)
	}
	return Digest("sha256:" + t.Head().Root)
}

// Covers reports whether the batch holds a surface as the leaf of a record.
func (b ApprovalBatch) Covers(record ID, surface Digest) bool {
	for _, it := range b.Items {
		if it.Record == record && it.Surface == surface {
			return true
		}
	}
	return false
}

// Canonical is a record's fields as bytes that are the same whoever wrote
// them: keys in order at every depth, numbers as they were written. It is
// what a surface hashes, so the hash a person is shown is the hash of the
// record the register will hold.
func Canonical(rec Record) (json.RawMessage, error) { return canonicalFields(rec) }

// approvalCheck makes, for a register as it is opened, the check of its
// approvals' authentication evidence. The approvals module sets it once, at
// start (CheckApprovalsWith), so that a register opened anywhere in the
// program, by a command, a screen or the API, is held to the evidence
// without each surface remembering to ask: a check one surface forgot is
// the check that surface did not make.
var approvalCheck func(*Register) func(rec Record, id ID, a *Approval) error

// holders are the checks of a kind's records against what its module
// keeps beside the register, such as the authentication evidence a review
// names, which Put asks before it writes one on the register's ref. The
// module that owns the kind sets its check once, at start (HoldWith).
var holders = map[Kind]func(r *Register, rec Record, id ID) error{}

// HoldWith sets how every register checks a kind's records against what
// its module keeps beside the register, before Put writes one: a record
// whose evidence does not hold is refused, not written and then ignored.
// It is called from the owning module's init and nowhere else.
func HoldWith(k Kind, check func(r *Register, rec Record, id ID) error) { holders[k] = check }

// CheckApprovalsWith sets how every register opened from now on checks the
// authentication evidence of the approvals written to it. It is called from
// the approvals module's init and nowhere else; a program without that
// module checks an approval's shape and its separation, and not its
// evidence.
func CheckApprovalsWith(make func(*Register) func(rec Record, id ID, a *Approval) error) {
	approvalCheck = make
}

// surfaceOf is what a person approving a record is shown, as the hash
// their passkey signs: the approvals module's (internal/approval's
// SurfaceOf), the record as it will be written, the evidence it cites and
// the change from the record as the register holds it. The module sets it
// once, at start (SurfaceWith), as it sets approvalCheck.
//
// There is one of these in the program. The screen that shows the hash,
// the command that prints it, the passkey's challenge, the receipt, the
// audit entry and every check of a record against its approval read it
// through Register.Surface, so the hash a person was shown is the hash the
// register holds the record to. Two ways of working it out, one for the
// screen and one for the check, were two hashes of one record, and every
// approval made the one way was refused the other.
var surfaceOf func(r *Register, rec Record, id ID) (Digest, error)

// SurfaceWith sets what an approver is shown, for every register in the
// program. It is called from the approvals module's init and nowhere else.
func SurfaceWith(f func(r *Register, rec Record, id ID) (Digest, error)) { surfaceOf = f }

// SurfaceInstalled reports whether the approvals module's surface is the
// one the register holds approvals to. The program's own test holds that it
// is: the stand-in is for the register's tests alone.
func SurfaceInstalled() bool { return surfaceOf != nil }

// Surface is the hash of what a person approving rec, whose identifier is
// id, is shown, against the register as it stands. An approval whose
// Surface is this hash was given for this record as it would be written
// now, and no other. Without the approvals module in the program, the hash
// of the record's own fields stands in (recordSurface).
func (r *Register) Surface(rec Record, id ID) (Digest, error) {
	if surfaceOf != nil {
		return surfaceOf(r, rec, id)
	}
	return recordSurface(rec), nil
}

// awaitingApproval is the record a write is held to: the record itself,
// except that a decision proposed without its approval is held to every
// rule but the approval it has not yet been given. A proposal waits for its
// approval; refusing it for not having one left no way to ask for one. The
// stand-in is what the kind's own rules ask of an approval, raised by
// whoever the record says raised it and agreed by somebody else, and it is
// never stored: the proposal is kept without an approval (Register.prepare
// drops any a proposer sends), and the person who accepts it gives the
// approval it is written with.
func awaitingApproval(ref string, rec Record) Record {
	if ref != ProposalsRef || approvalOf(rec) != nil || !holdsApproval(rec) {
		return rec
	}
	raised := ID("00000000000000000000000000000001")
	if r, ok := stringField(rec, "raised_by"); ok && ID(r).Valid() {
		raised = ID(r)
	}
	other := ID("00000000000000000000000000000002")
	if other == raised {
		other = "00000000000000000000000000000003"
	}
	// The stand-in's hashes are none: what an approval is bound to is held
	// at Put, when the record is written with the approval it was given.
	none := Digest("sha256:" + strings.Repeat("0", 64))
	return withApproval(rec, &Approval{Atom: "awaiting", Rule: "awaiting", Needed: 1, Of: 2, Surface: none, Raised: raised,
		Signers: []Signer{{Subject: other, At: 1, Assertion: none}}})
}

// holdsApproval reports whether a record's kind has a field for an
// approval.
func holdsApproval(rec Record) bool {
	v := reflect.Indirect(reflect.ValueOf(rec))
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return false
	}
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).Type() == reflect.TypeOf((*Approval)(nil)) {
			return true
		}
	}
	return false
}

// stringField is a string field of a record, by its JSON name.
func stringField(rec Record, name string) (string, bool) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", false
	}
	s, ok := m[name].(string)
	return s, ok
}
