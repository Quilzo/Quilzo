// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package proof is the one file format that proves records are in the
// audit log, for anything the log records: an agent's run, what an app did
// through a connection, what was forgotten about a person, a publish, a
// feature install, an approval and a write to the register.
//
// # What a bundle is
//
// The records about one subject, each with its proof of inclusion, and a
// head they are proved against, signed with Ed25519 and ML-DSA-65. Somebody
// holding the file and the log's public keys, and nothing else, can check
// that these are exactly records the log holds, unaltered, without seeing
// the rest of the log. With keys they got from somewhere other than the
// file, that proves the log's owner signed them; with the file's own keys,
// only that the file agrees with itself, and the check says which.
//
// # Why one format
//
// Agent runs, app connections and memory each had a receipt of their own,
// three formats with one checker that knew all three, and nothing proved a
// publish, an install or an approval at all. Each new thing worth proving
// was going to be a fourth format. The kinds differ only in which records
// belong, so that is what a kind is here: one rule over a record's fields
// (Belongs), the same in this package and in scripts/verify/verify.py, which
// checks a bundle with Python's standard library and openssl and none of
// this program.
//
// # What a bundle does not prove
//
// That it holds every record about its subject. It proves the records it
// carries are in the log; leaving one out leaves no mark, except where the
// records number themselves (an agent run's steps), and there the check
// says which numbers are missing. Nor does it prove when: the head's time is
// the signer's clock.
//
// # Witnesses
//
// A head this store signs is the store's word, and whoever holds its key can
// sign a second history. A bundle made after `quilzo auditlog witness run` is
// proved against the newest head witnesses cosigned, and carries their
// cosignatures (c2sp.org/tlog-cosignature): each witness says it saw that
// head, and cosigns no other history of the log, by the time it gives. They
// are checked against the witnesses' keys the person checking relies on,
// never the file's, and only when that person names them (Witnesses).
//
// # Timestamps
//
// Anybody holding a bundle can have an RFC 3161 authority stamp its head
// (`quilzo proof stamp`): a token over the head's checkpoint text, which
// says the head existed by the authority's time, and which a qualified
// authority gives legal weight. A token is CMS, which Go's standard library
// cannot read, so this package checks only that each is there to check;
// scripts/verify/verify.py verifies them with openssl against the
// authorities' certificates the person checking gives it.
package proof

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
)

// Format names the file's shape. It is frozen: a change to what a bundle
// holds or how it is checked is a new format, and readers of this one keep
// reading it. scripts/verify/testdata holds the files that pin it.
const Format = "quilzo-proof/1"

// The receipts made before Format, which a bundle replaces and which are
// still read: a receipt somebody was handed stays checkable.
const (
	LegacyRun    = "quilzo-agent-receipt/1"
	LegacyApp    = "quilzo-app-receipt/1"
	LegacyMemory = "quilzo-memory-receipt/1"
)

// Kind is what a bundle is about.
type Kind string

const (
	// Run is an agent's run: each step, the run's outcome, and for a
	// program's run how its box went and every connection it asked for.
	Run Kind = "run"
	// App is every call an app made through one connection (gr_…).
	App Kind = "app"
	// Memory is what was forgotten, deleted or rewritten about one person,
	// named by the handle the log knows them by.
	Memory Kind = "memory"
	// Publish is a commit going live: every publish of it, on any surface.
	Publish Kind = "publish"
	// Install is every install of one feature package, by its name.
	Install Kind = "install"
	// Approval is one approval, by the hash of what was approved.
	Approval Kind = "approval"
	// Decision is one write to the register, by its commit or its receipt.
	Decision Kind = "decision"
	// Script is one of the site's scripts, by its name: each approval and
	// revocation, each copy taken from its vendor, and each comparison
	// with the vendor's, failed ones too. PCI DSS 6.4.3 and 11.6.1 ask for
	// that record of a payment page's scripts.
	Script Kind = "script"
)

// Kinds is every kind, in the order help lists them.
var Kinds = []Kind{Run, App, Memory, Publish, Install, Approval, Decision, Script}

// Valid reports whether k is a kind this format has.
func (k Kind) Valid() bool {
	for _, v := range Kinds {
		if k == v {
			return true
		}
	}
	return false
}

// Subject is what a bundle proves records about.
type Subject struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
	// Label is for a person reading it: the agent's name, the app, the
	// person a memory was about. Nothing checks it.
	Label string `json:"label,omitempty"`
}

// Entry is one record and its proof of inclusion.
type Entry struct {
	Entry audit.Event `json:"entry"`
	Index int         `json:"index"`
	Proof []string    `json:"proof"`
}

// Keys are the log's public keys as the store publishes them
// (head.pub.json).
type Keys struct {
	KeyID   string `json:"key_id"`
	Ed25519 string `json:"ed25519"`
	MLDSA   string `json:"mldsa"`
	Note    string `json:"note"`
}

// Bundle is the file.
type Bundle struct {
	Format  string  `json:"format"`
	Subject Subject `json:"subject"`
	// Made is when the bundle was made, by the maker's clock, in RFC 3339:
	// said, never checked. What a bundle proves is in its head.
	Made    string           `json:"made"`
	Entries []Entry          `json:"entries"`
	Head    audit.SignedHead `json:"head"`
	// Cosignatures are witnesses' signature lines over the head's
	// checkpoint, as they gave them: none when no witness has cosigned a
	// head holding these records.
	Cosignatures []string `json:"cosignatures,omitempty"`
	// Timestamps are RFC 3161 tokens over the head's checkpoint text
	// (StampedText), added by whoever stamped the bundle.
	Timestamps []Timestamp `json:"timestamps,omitempty"`
	// Keys are the signing keys' public halves, as the store publishes
	// them. Checking against these proves only that the file agrees with
	// itself; checking against keys from somewhere else proves more.
	Keys Keys `json:"keys"`
}

// memoryActions are the acts a memory bundle holds, by their names now
// (audit.Canonical): a deletion recorded as memory.deleteed before the
// name was corrected belongs as well.
var memoryActions = map[string]bool{"memory.forgotten": true, "memory.deleted": true, "memory.edited": true}

// runActions are the records of an agent's run.
var runActions = map[string]bool{"agent.action": true, "agent.run": true, "agent.program": true, "agent.egress": true}

// scriptActions are the records of one of the site's scripts.
var scriptActions = map[string]bool{"site.script.approve": true, "site.script.revoke": true, "site.script.fetch": true,
	"site.script.vendor-check": true, "site.script.vendor-changed": true}

// Belongs reports whether e is a record about s. It is the whole
// difference between kinds, and verify.py's belongs() is the same rule.
func Belongs(s Subject, e audit.Event) bool {
	if s.ID == "" {
		return false
	}
	d := e.Detail
	switch s.Kind {
	case Run:
		return runActions[e.Action] && d["run"] == s.ID
	case App:
		return e.Action == "mcp.call" && d["grant"] == s.ID
	case Memory:
		return memoryActions[audit.Canonical(e.Action)] && d["subject"] == s.ID
	case Publish:
		// Every surface writes the commit it put live as its first twelve
		// characters; a refusal names none. A commit id is hexadecimal, and
		// one that is not names no publish: cut at twelve, an id with a
		// character of more than one byte compared one way here and another
		// in a checker that counts characters, and the two gave different
		// verdicts on one file.
		return e.Action == "publish" && e.Outcome == audit.Success && d["commit"] != "" &&
			commitID(s.ID) && short(d["commit"]) == short(s.ID)
	case Install:
		return e.Action == "feature.installed" && e.Outcome == audit.Success && d["feature"] == s.ID
	case Approval:
		return e.Action == approval.AuditDecided && e.Outcome == audit.Success && d["surface"] == s.ID
	case Decision:
		return e.Action == register.AuditAction && e.Outcome == audit.Success &&
			(d["commit"] == s.ID || d["receipt"] == s.ID)
	case Script:
		return scriptActions[e.Action] && d["script"] == s.ID
	}
	return false
}

// commitID says whether id is a commit id as a publish is named by: twelve
// to sixty-four hexadecimal digits, in lower case.
func commitID(id string) bool {
	if len(id) < 12 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// short is a commit id's first twelve digits, which is what a publish
// record carries.
func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Collect is the records of the log about s, each with its proof, and the
// head they are proved against, unsigned. No records is not an error here:
// the caller says what there was none of.
func Collect(events []audit.Event, s Subject, now time.Time) ([]Entry, audit.Head, error) {
	head, err := audit.TreeHead(events, now)
	if err != nil {
		return nil, audit.Head{}, err
	}
	var out []Entry
	for i, e := range events {
		if !Belongs(s, e) {
			continue
		}
		p, _, err := audit.Inclusion(events, e.Seq)
		if err != nil {
			return nil, audit.Head{}, err
		}
		out = append(out, Entry{Entry: e, Index: i, Proof: p})
	}
	return out, head, nil
}

// Taken is entries without the approvals that were not taken.
//
// A log written before an author's own try was refused in time holds that
// try as an approval given, with no review.approve after it by the same
// person. It is proved to be in the log as every record is, and handed to
// an auditor it said that the author approved their own work.
func Taken(events []audit.Event, entries []Entry) []Entry {
	return slices.DeleteFunc(entries, func(x Entry) bool {
		e := x.Entry
		if e.Action != approval.AuditDecided || e.Detail["source"] != "review" {
			return false
		}
		return !slices.ContainsFunc(events[x.Index+1:], func(l audit.Event) bool {
			return l.Action == "review.approve" && l.Outcome == audit.Success && l.Principal == e.Principal &&
				l.Detail["surface"] == e.Detail["surface"]
		})
	})
}

// legacy is the shape of the receipts before Format.
type legacy struct {
	Format     string           `json:"format"`
	Run        string           `json:"run,omitempty"`
	Agent      string           `json:"agent,omitempty"`
	Connection string           `json:"connection,omitempty"`
	App        string           `json:"app,omitempty"`
	Subject    string           `json:"subject,omitempty"`
	Person     string           `json:"person,omitempty"`
	Made       string           `json:"made"`
	Entries    []Entry          `json:"entries"`
	Head       audit.SignedHead `json:"head"`
	Keys       Keys             `json:"keys"`
}

// Read reads a bundle, or a receipt made before bundles, as a bundle. A
// receipt keeps its own format's name, which Check uses to hold it to the
// rule it was made under.
func Read(data []byte) (Bundle, error) {
	if err := strictJSON(data); err != nil {
		return Bundle{}, fmt.Errorf("this is not a proof bundle: %w", err)
	}
	var probe struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return Bundle{}, fmt.Errorf("this is not a proof bundle: %w", err)
	}
	switch probe.Format {
	case Format:
		var b Bundle
		if err := json.Unmarshal(data, &b); err != nil {
			return Bundle{}, fmt.Errorf("this bundle cannot be read: %w", err)
		}
		return b, nil
	case LegacyRun, LegacyApp, LegacyMemory:
		var l legacy
		if err := json.Unmarshal(data, &l); err != nil {
			return Bundle{}, fmt.Errorf("this receipt cannot be read: %w", err)
		}
		b := Bundle{Format: l.Format, Made: l.Made, Entries: l.Entries, Head: l.Head, Keys: l.Keys}
		switch l.Format {
		case LegacyRun:
			b.Subject = Subject{Kind: Run, ID: l.Run, Label: l.Agent}
		case LegacyApp:
			b.Subject = Subject{Kind: App, ID: l.Connection, Label: l.App}
		case LegacyMemory:
			b.Subject = Subject{Kind: Memory, ID: l.Subject, Label: l.Person}
		}
		return b, nil
	}
	return Bundle{}, fmt.Errorf("this is a %q file, not a proof bundle (%s) or a receipt (%s, %s, %s)",
		probe.Format, Format, LegacyRun, LegacyApp, LegacyMemory)
}

// belongs is Belongs as the file's format holds it: a receipt made before
// bundles by the rule its checker used, which a bundle of the same kind
// tightened.
func belongs(b Bundle, e audit.Event) bool {
	if b.Format == LegacyRun {
		return b.Subject.ID != "" && e.Detail["run"] == b.Subject.ID
	}
	return Belongs(b.Subject, e)
}

// Report is what checking a bundle found.
type Report struct {
	Format  string  `json:"format"`
	Subject Subject `json:"subject"`
	Records int     `json:"records"`
	// Steps and Missing are an agent run's step numbers: those of the
	// records that belong and are proved, and the first maxMissing below
	// the highest of them that are not there.
	Steps   []int  `json:"steps,omitempty"`
	Missing []int  `json:"missing,omitempty"`
	KeyID   string `json:"key_id"`
	// Cosignatures is how many the bundle carries, and Cosigned the
	// witnesses asked about whose cosignature over the head verified.
	Cosignatures int        `json:"cosignatures,omitempty"`
	Cosigned     []Cosigned `json:"cosigned,omitempty"`
	// Timestamps is how many RFC 3161 tokens the bundle carries, which
	// this package does not verify (see the package's doc).
	Timestamps int `json:"timestamps,omitempty"`
	// OwnKeys says the head was checked against the keys the file brought,
	// which proves the file agrees with itself and nothing about who
	// signed it.
	OwnKeys  bool     `json:"checked_against_its_own_keys"`
	Problems []string `json:"problems,omitempty"`
}

// OK reports whether nothing was found wrong.
func (r Report) OK() bool { return len(r.Problems) == 0 }

// ErrNoKeys is a key file that holds no keys.
var ErrNoKeys = errors.New("the key file holds no keys")

// Witnesses is what the person checking asks of a bundle's cosignatures:
// the keys of the witnesses they rely on, as each witness publishes them,
// and how many of those witnesses must have cosigned the head, where 0 is every one of them.
type Witnesses struct {
	Keys   []checkpoint.Verifier
	Quorum int
}

// Timestamp is one RFC 3161 token over the head's checkpoint text.
type Timestamp struct {
	// Authority is the host of the authority that issued it, as it was
	// asked: said, never checked. Who signed it is in the token.
	Authority string `json:"authority"`
	// Token is the TimeStampToken, DER, in base64.
	Token string `json:"token"`
}

// MaxTimestamps is the most timestamps a bundle is read with.
const MaxTimestamps = 16

// StampedText is what a bundle's timestamps are over: its head as a
// checkpoint (c2sp.org/tlog-checkpoint), the text witnesses cosign.
func StampedText(b Bundle) (string, error) {
	c, err := audit.CheckpointOf(b.Head)
	if err != nil {
		return "", err
	}
	return c.Text(), nil
}

// Cosigned is a witness whose cosignature over the head verified, and the
// time it says it cosigned, by its own clock: the head was signed, and the
// records under it were in the log, by then.
type Cosigned struct {
	Witness string `json:"witness"`
	At      string `json:"at"`
}

// maxCosignatures is the most cosignatures a bundle is read with. A head
// has one or two from each witness, and a file with thousands is checked
// line by line against each key for nothing.
const maxCosignatures = 100

// maxMissing is the most missing step numbers a report lists: a step
// number far beyond the rest is not a reason to list every number below it.
const maxMissing = 1000

// Check verifies every record's inclusion, that each is about the
// bundle's subject, the head's two signatures and its checkpoint's, and
// the cosignatures of the witnesses wit names. keys nil means the file's
// own.
func Check(b Bundle, keys *Keys, wit Witnesses) Report {
	r := Report{Format: b.Format, Subject: b.Subject, Records: len(b.Entries), KeyID: b.Head.KeyID}
	switch b.Format {
	case Format, LegacyRun, LegacyApp, LegacyMemory:
	default:
		r.Problems = append(r.Problems, fmt.Sprintf("this is a %q file, not a %s", b.Format, Format))
		return r
	}
	if !b.Subject.Kind.Valid() || b.Subject.ID == "" {
		r.Problems = append(r.Problems, fmt.Sprintf("the bundle names no subject this format has (%q %q)",
			b.Subject.Kind, b.Subject.ID))
		return r
	}
	if len(b.Entries) == 0 {
		r.Problems = append(r.Problems, "the bundle holds no records")
	}
	if keys == nil {
		keys, r.OwnKeys = &b.Keys, true
	}
	ed, err1 := base64.StdEncoding.DecodeString(keys.Ed25519)
	ml, err2 := base64.StdEncoding.DecodeString(keys.MLDSA)
	if err1 != nil || err2 != nil {
		r.Problems = append(r.Problems, "the public keys are not base64")
		return r
	}
	if len(ed) == 0 {
		r.Problems = append(r.Problems, ErrNoKeys.Error())
		return r
	}
	v, err := audit.NewHeadVerifier(ed, ml)
	if err != nil {
		r.Problems = append(r.Problems, err.Error())
		return r
	}
	if err := v.Verify(b.Head); err != nil {
		r.Problems = append(r.Problems, "the head's signature does not verify: "+err.Error())
	}
	witnessed(&r, b, v, wit)
	stamped(&r, b)
	// A step counts only from a record that belongs and is proved: a step
	// number is what the file says until then, and a forged one far beyond
	// the rest is not a reason to count to it.
	steps := map[int]bool{}
	// A record is in a bundle once: the same one again is proved again,
	// and counted again, so twelve records verified were three listed four
	// times each.
	at := map[int]bool{}
	for _, e := range b.Entries {
		if at[e.Index] {
			r.Problems = append(r.Problems, fmt.Sprintf("record %d is in the bundle more than once", e.Entry.Seq))
			continue
		}
		at[e.Index] = true
		proved := belongs(b, e.Entry)
		if !proved {
			r.Problems = append(r.Problems, fmt.Sprintf("record %d is not about %s %s", e.Entry.Seq,
				b.Subject.Kind, b.Subject.ID))
		}
		if err := audit.VerifyInclusion(e.Entry, e.Index, e.Proof, b.Head.Head); err != nil {
			r.Problems = append(r.Problems, fmt.Sprintf("record %d is not proved to be in the log: %v", e.Entry.Seq, err))
			proved = false
		}
		if !proved || b.Subject.Kind != Run || e.Entry.Action != "agent.action" {
			continue
		}
		if n, err := strconv.Atoi(e.Entry.Detail["step"]); err == nil && n >= 1 {
			steps[n] = true
		}
	}
	for n := range steps {
		r.Steps = append(r.Steps, n)
	}
	sort.Ints(r.Steps)
	prev := 0
	for _, n := range r.Steps {
		for m := prev + 1; m < n && len(r.Missing) < maxMissing; m++ {
			r.Missing = append(r.Missing, m)
		}
		prev = n
	}
	return r
}

// witnessed checks the head's checkpoint signature, when it carries one,
// and the bundle's cosignatures against the witnesses wit names.
func witnessed(r *Report, b Bundle, v *audit.HeadVerifier, wit Witnesses) {
	if b.Head.Checkpoint != "" {
		if p := checkpointProblem(b.Head, v); p != "" {
			r.Problems = append(r.Problems, p)
		}
	}
	r.Cosignatures = len(b.Cosignatures)
	if len(b.Cosignatures) > maxCosignatures {
		r.Problems = append(r.Problems, fmt.Sprintf("the bundle carries %d cosignatures, and at most %d are read",
			len(b.Cosignatures), maxCosignatures))
		return
	}
	var sigs []checkpoint.Signature
	for i, line := range b.Cosignatures {
		s, err := checkpoint.ParseSignature(line)
		if err != nil {
			r.Problems = append(r.Problems, fmt.Sprintf("cosignature %d is not a signature line", i+1))
			continue
		}
		sigs = append(sigs, s)
	}
	if len(wit.Keys) == 0 {
		return
	}
	c, err := audit.CheckpointOf(b.Head)
	if err != nil {
		r.Problems = append(r.Problems, "the head cannot be read as the checkpoint witnesses cosign: "+err.Error())
		return
	}
	text := c.Text()
	asked := map[string]bool{}
	at := map[string]time.Time{}
	for _, k := range wit.Keys {
		asked[k.Name()] = true
		for _, s := range sigs {
			if s.Name != k.Name() || s.ID != k.ID() {
				continue
			}
			// A line under a key the person relies on that does not verify
			// is refused, as c2sp.org/signed-note has it, rather than passed
			// over: it is that witness's name on something it did not sign.
			if !k.Verify(text, s.Sig) {
				r.Problems = append(r.Problems, fmt.Sprintf("a cosignature of %s does not verify", k.Name()))
				continue
			}
			t, _ := checkpoint.CosignedAt(s)
			if old, ok := at[k.Name()]; !ok || t.Before(old) {
				at[k.Name()] = t
			}
		}
	}
	for name, t := range at {
		r.Cosigned = append(r.Cosigned, Cosigned{Witness: name, At: t.Format(time.RFC3339)})
	}
	sort.Slice(r.Cosigned, func(i, j int) bool { return r.Cosigned[i].Witness < r.Cosigned[j].Witness })
	want := wit.Quorum
	if want <= 0 {
		want = len(asked)
	}
	if len(at) < want {
		r.Problems = append(r.Problems, fmt.Sprintf("%d of the %d witnesses asked about cosigned this head, and %d must",
			len(at), len(asked), want))
	}
}

// stamped counts the bundle's timestamps, and refuses one that is not there
// to check: a token that is not base64, or is empty.
func stamped(r *Report, b Bundle) {
	r.Timestamps = len(b.Timestamps)
	if len(b.Timestamps) > MaxTimestamps {
		r.Problems = append(r.Problems, fmt.Sprintf("the bundle carries %d timestamps, and at most %d are read",
			len(b.Timestamps), MaxTimestamps))
		return
	}
	for i, t := range b.Timestamps {
		if tok, err := base64.StdEncoding.DecodeString(t.Token); err != nil || len(tok) == 0 {
			r.Problems = append(r.Problems, fmt.Sprintf("timestamp %d is not a token in base64", i+1))
		}
	}
}

// checkpointProblem is what is wrong with the head's checkpoint signature,
// the log's own over the head as witnesses read it, or "".
func checkpointProblem(sh audit.SignedHead, v *audit.HeadVerifier) string {
	note, err := sh.Note()
	if err != nil {
		return "the head's checkpoint signature cannot be read: " + err.Error()
	}
	cv, err := v.CheckpointVerifier()
	if err != nil {
		return "the head's checkpoint signature cannot be checked: " + err.Error()
	}
	if s := note.Sigs[0]; s.ID != cv.ID() || !cv.Verify(note.Text, s.Sig) {
		return "the head's checkpoint signature does not verify"
	}
	return ""
}

// What is a sentence naming the subject, for a person.
func (s Subject) What() string {
	label := ""
	if s.Label != "" {
		label = " (" + s.Label + ")"
	}
	switch s.Kind {
	case Run:
		return "run " + s.ID + label
	case App:
		return "connection " + s.ID + label
	case Memory:
		return "memory about " + strings.TrimSpace(cmp.Or(s.Label, s.ID))
	case Publish:
		return "the publishes of " + plaintext.Clip(s.ID, 12, "")
	case Install:
		return "the installs of " + s.ID
	case Approval:
		return "the approval of " + s.ID
	case Decision:
		return "the register write " + s.ID
	}
	return string(s.Kind) + " " + s.ID
}
