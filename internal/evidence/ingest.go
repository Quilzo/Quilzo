// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
)

// Ingester brings files into one register: it seals each in the
// register's side store, reads it, and writes what it read through
// register.Put.
type Ingester struct {
	Reg *register.Register
	Raw *Raw
	// Now is the clock, for tests. Nil is the system's.
	Now func() time.Time
}

// New is the ingester of a register, with its raw evidence kept in the
// register's side store, sealed with the store's own keyring.
func New(reg *register.Register) *Ingester {
	return &Ingester{Reg: reg, Raw: OpenRaw(reg.Side())}
}

func (g *Ingester) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Recorder wires a register that a server opened (the admin's, the content
// API's) to record its writes in the audit log the command line records in,
// and to write nothing while that log cannot take an entry. The program
// sets it; a server it was not set for writes nothing to the register,
// because Put refuses a register with no audit log.
var Recorder func(reg *register.Register)

// Clerk is the name proposals from an import are made under. It is the
// evidence clerk of the security programme: code that seals, reads and
// grades, and proposes what a person has to decide.
const Clerk = "evidence-clerk"

// Result is what an import did.
type Result struct {
	Batch   *Batch           `json:"batch"`
	Sealed  Sealed           `json:"sealed"`
	Receipt register.Receipt `json:"receipt"`
	// Proposed is the receipt of what was proposed for a person, when the
	// file proposed anything new.
	Proposed *register.Receipt `json:"proposed,omitempty"`
}

// Prepare reads the column map and the pinned keys an input needs from the
// register: the map by its machine name, and every pinned key.
func (g *Ingester) Prepare(in *Input, mapName string) error {
	if mapName != "" {
		id, err := register.DeriveID(register.KindColumnMap, register.Local, mapName)
		if err != nil {
			return err
		}
		e, err := g.Reg.Get(id)
		if errors.Is(err, register.ErrNotFound) {
			return fmt.Errorf("%w: the register has no column map called %q; a person confirms one first", register.ErrNotFound,
				plaintext.Clip(mapName, 40, "…"))
		}
		if err != nil {
			return err
		}
		m := e.Record.(register.ColumnMap)
		in.Map = &m
	}
	if in.Format == FormatDSSE {
		keys, err := g.PinnedKeys()
		if err != nil {
			return err
		}
		in.Keys = keys
	}
	return nil
}

// PinnedKeys is every key pinned with the approval of somebody other than
// whoever asked for it. A key pinned before a pin was a decision carries no
// approval, and verifies nothing until it is pinned again: a key a person
// pinned for themselves let them grade their own envelopes as signed by a
// third party.
func (g *Ingester) PinnedKeys() ([]register.PinnedKey, error) {
	var out []register.PinnedKey
	for offset := 0; ; {
		entries, total, err := g.Reg.List(register.KindPinnedKey, offset, 200)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if k := e.Record.(register.PinnedKey); k.Approval != nil {
				out = append(out, k)
			}
		}
		offset += len(entries)
		if offset >= total || len(entries) == 0 {
			return out, nil
		}
	}
}

// Ingest seals a file, reads it and writes what it read, as by. The file is
// sealed first, before anything parses it, so a file that cannot be read is
// still held, under its hash, for as long as any other.
//
// The records are written in one commit, and a second import of the same
// file writes nothing. What the file proposes is put on the proposals ref
// under the evidence clerk's name, for a person to decide; a proposal
// already decided into the register is not proposed again.
func (g *Ingester) Ingest(by register.Actor, why string, in Input) (Result, error) {
	if err := g.mayFill(by, in.Body); err != nil {
		return Result{}, err
	}
	if in.Map != nil {
		if err := g.confirmed(in.Map); err != nil {
			return Result{}, err
		}
	}
	// A signed file counts only by a key a person pinned, so the keys are
	// the register's, and never ones the caller brought.
	in.Keys = nil
	if in.Format == FormatDSSE {
		keys, err := g.PinnedKeys()
		if err != nil {
			return Result{}, err
		}
		in.Keys = keys
	}
	sealed, err := g.sealAs(by, in.Body)
	if err != nil {
		return Result{Sealed: sealed}, err
	}
	in.By = by.Kind
	in.Subject = ""
	if by.Kind == audit.KindHuman {
		in.Subject = by.Subject
	}
	in.Received = sealed.Received
	b, err := Read(in)
	if err != nil {
		return Result{Sealed: sealed}, err
	}
	if in.Shown != "" && b.Raw.Yield != in.Shown {
		return Result{Batch: b, Sealed: sealed}, fmt.Errorf("%w: nothing was written; look at what it would write again", ErrChanged)
	}
	recs, err := g.withSource(b, by.Kind, in.pull != nil || in.pipeline != nil)
	if err != nil {
		return Result{Sealed: sealed}, err
	}
	if _, err := g.Raw.PutYield(b.yield); err != nil {
		return Result{Sealed: sealed}, err
	}
	if why == "" {
		why = fmt.Sprintf("%s file %s, %s", b.Format, string(b.Digest)[7:19], b.Grade)
	}
	rc, err := g.Reg.Put(by, label(why), recs...)
	res := Result{Batch: b, Sealed: sealed, Receipt: rc}
	if err != nil {
		return res, err
	}
	// The file is kept for as long as any record read from it keeps what
	// it names: a statement about a control read from it keeps it for as
	// long as evidence is kept, longer than the file alone would be.
	held := map[register.Kind]bool{register.KindRawFile: true}
	for _, rec := range recs {
		if k := rec.Kind(); !held[k] && register.RetentionOf(k) > 0 {
			held[k] = true
			if err := g.Raw.HoldFor(b.Digest, k); err != nil {
				return res, fmt.Errorf("the file's facts were written, and the file is not kept for as long as they are: %w", err)
			}
		}
	}
	if fresh := g.unproposed(b.Proposals); len(fresh) > 0 {
		clerk := register.Actor{Name: Clerk, Kind: audit.KindService, Verified: true, May: by.May}
		prc, err := g.Reg.Propose(clerk, label("proposed by "+string(b.Format)+" file "+string(b.Digest)[7:19]), fresh...)
		if err != nil {
			return res, fmt.Errorf("the file's facts were written, and what it proposes was not: %w", err)
		}
		if prc.Commit != "" {
			res.Proposed = &prc
		}
	}
	return res, nil
}

// SealAction is the name a file sealed in the raw evidence store for the
// first time is recorded under in the audit log.
const SealAction = "evidence.seal"

// Seal keeps a file in the raw evidence store as by, before anything reads
// it, as the first step of Ingest is: the Import screen's preview seals
// what it shows, and is held to what an import is held to.
func (g *Ingester) Seal(by register.Actor, body []byte) (Sealed, error) {
	if err := g.mayFill(by, body); err != nil {
		return Sealed{}, err
	}
	return g.sealAs(by, body)
}

// mayFill refuses whoever may not fill the raw store, before anything is
// sealed: a file too large or empty; anybody but a person or a service, so
// a model's file is kept out of the raw store as the register keeps it out
// of the record; somebody the access policy does not let write the
// register; and any file while the audit log cannot record its sealing.
func (g *Ingester) mayFill(by register.Actor, body []byte) error {
	if len(body) > MaxFile {
		return fmt.Errorf("%w: it is %d bytes, and the most read is %d", ErrUnreadable, len(body), MaxFile)
	}
	if len(body) == 0 {
		return fmt.Errorf("%w: it is empty", ErrUnreadable)
	}
	switch by.Kind {
	case audit.KindHuman, audit.KindService:
	default:
		return fmt.Errorf("%w: a file a model brings is not evidence", register.ErrModel)
	}
	if by.May == nil {
		return fmt.Errorf("%w: this surface did not say how to ask it", register.ErrRefused)
	}
	for _, k := range []register.Kind{register.KindObservation, register.KindRawFile} {
		spec, _ := register.SpecOf(string(k))
		if err := by.May(auth.ActEditDraft, spec.Resource()); err != nil {
			return fmt.Errorf("%w: %v", register.ErrRefused, err)
		}
	}
	if g.Reg.Audit == nil {
		return fmt.Errorf("%w: the register has no audit log to record the file in, so nothing was sealed", register.ErrRefused)
	}
	if g.Reg.Ready != nil {
		if err := g.Reg.Ready(); err != nil {
			return fmt.Errorf("nothing was sealed or written, because the audit log cannot record it: %w", err)
		}
	}
	return nil
}

// sealAs seals a file and records, as by, a file sealed for the first time
// or held again after its bytes were erased. A file sealed again while it is
// held is the same file, and a second import of it writes nothing anywhere.
func (g *Ingester) sealAs(by register.Actor, body []byte) (Sealed, error) {
	was, err := g.Raw.Meta(DigestOf(body))
	fresh := errors.Is(err, ErrNotHeld) || err == nil && !was.Held()
	sealed, err := g.Raw.Seal(body)
	if err != nil {
		return sealed, fmt.Errorf("the file could not be sealed, so it was not read: %w", err)
	}
	if !fresh {
		return sealed, nil
	}
	kind := by.Kind
	if !kind.Valid() {
		kind = audit.KindUnknown
	}
	err = g.Reg.Audit(audit.Record{Action: SealAction, Resource: register.Area, Outcome: audit.Success, Principal: by.Name,
		Kind: kind, Model: by.Model, Verified: by.Verified && kind != audit.KindUnknown,
		Detail: map[string]string{"digest": string(sealed.Digest), "size": fmt.Sprint(sealed.Size)}})
	if err != nil {
		return sealed, fmt.Errorf("%w: the file was sealed, and its sealing was not recorded: %v", register.ErrUnrecorded, err)
	}
	return sealed, nil
}

// confirmed refuses a column map that is not in the register as a person
// confirmed it: a map is how a whole table is read, and one a caller made
// up on the way in is a map nobody looked at.
func (g *Ingester) confirmed(m *register.ColumnMap) error {
	id, err := register.IDOf(*m)
	if err != nil {
		return err
	}
	e, err := g.Reg.Get(id)
	if errors.Is(err, register.ErrNotFound) {
		return fmt.Errorf("%w (the map %s is not in the register)", ErrNoMap, m.Name)
	}
	if err != nil {
		return err
	}
	have, _ := FieldsHash(e.Record)
	want, _ := FieldsHash(*m)
	if have != want {
		return fmt.Errorf("%w (the map %s differs from the one confirmed)", ErrNoMap, m.Name)
	}
	return nil
}

// withSource is a batch's records with its source and its seal: a source
// already in the register is used as it stands, and is refused when it
// yields facts of another grade than the file's, or belongs to another kind
// of actor than whoever brought the file. A connector's run and a
// pipeline's push (made) are filed only under a source a person made for
// them, which must be there.
//
// The kind of actor is what keeps a person's table from overwriting what a
// connector observed: the table's facts would have the connector's
// identifiers, since an identifier is the source and the natural key, and
// the source says whose they are.
func (g *Ingester) withSource(b *Batch, kind audit.Kind, made bool) ([]register.Record, error) {
	recs := make([]register.Record, 0, len(b.Records)+2)
	e, err := g.Reg.Get(b.SourceID)
	switch {
	case errors.Is(err, register.ErrNotFound) && made:
		return nil, fmt.Errorf("%w: the source %s is not in the register; a person adds it first", register.ErrNotFound, b.Source.Name)
	case errors.Is(err, register.ErrNotFound):
		recs = append(recs, b.Source)
	case err != nil:
		return nil, err
	default:
		have, ok := e.Record.(register.Source)
		if !ok {
			return nil, fmt.Errorf("%w: %s is not a source", register.ErrInvalid, b.SourceID)
		}
		if have.Grade != b.Grade {
			return nil, fmt.Errorf("%w: the source %s yields facts graded %s, and this file's are %s; name another source",
				register.ErrInvalid, have.Name, have.Grade, b.Grade)
		}
		if have.By != "" && have.By != byOf(kind) {
			return nil, fmt.Errorf("%w: the source %s belongs to a %s, and these facts were brought by a %s; name another source",
				ErrNotTheirs, have.Name, have.By, byOf(kind))
		}
		b.Source = have
	}
	recs = append(recs, b.Records...)
	return append(recs, b.Raw), nil
}

// unproposed is the proposals that are neither in the register already nor
// waiting the same on the proposals ref.
func (g *Ingester) unproposed(recs []register.Record) []register.Record {
	if len(recs) == 0 {
		return nil
	}
	var out []register.Record
	for _, rec := range recs {
		id, err := register.IDOf(rec)
		if err != nil {
			continue
		}
		if _, err := g.Reg.Get(id); err == nil {
			continue
		}
		out = append(out, rec)
	}
	return out
}

// Files is the sealed files the register holds a record of, a page at a
// time, each with what the raw store knows of it.
func (g *Ingester) Files(offset, limit int) ([]File, int, error) {
	entries, total, err := g.Reg.List(register.KindRawFile, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		out = append(out, g.file(e))
	}
	return out, total, nil
}

// File is one sealed file: its record in the register and what the raw
// store knows of it.
type File struct {
	ID     register.ID      `json:"id"`
	Record register.RawFile `json:"record"`
	// Sealed is the raw store's own account; Held says the bytes are kept.
	Sealed  *Sealed   `json:"sealed,omitempty"`
	Held    bool      `json:"held"`
	Updated time.Time `json:"updated"`
	// Problem is why the raw store could not say, when it could not.
	Problem string `json:"problem,omitempty"`
}

func (g *Ingester) file(e register.Entry) File {
	rf := e.Record.(register.RawFile)
	f := File{ID: e.ID, Record: rf, Updated: e.Updated.At()}
	s, err := g.Raw.Meta(rf.Digest)
	if err != nil {
		f.Problem = err.Error()
		return f
	}
	f.Sealed, f.Held = &s, s.Held()
	return f
}

// FileNamed is a sealed file by its record's identifier or by its digest.
func (g *Ingester) FileNamed(name string) (File, error) {
	if register.ID(name).Valid() {
		e, err := g.Reg.Get(register.ID(name))
		if err != nil {
			return File{}, err
		}
		if e.Kind != register.KindRawFile {
			return File{}, fmt.Errorf("%w: %s is a %s, not a sealed file", register.ErrNotFound, name, e.Kind)
		}
		return g.file(e), nil
	}
	if !strings.HasPrefix(name, "sha256:") {
		name = "sha256:" + name
	}
	if _, err := hexOf(register.Digest(name)); err != nil {
		return File{}, fmt.Errorf("%w: %v", register.ErrNotFound, err)
	}
	for offset := 0; ; {
		files, total, err := g.Files(offset, 200)
		if err != nil {
			return File{}, err
		}
		for _, f := range files {
			if string(f.Record.Digest) == name {
				return f, nil
			}
		}
		offset += len(files)
		if offset >= total || len(files) == 0 {
			return File{}, fmt.Errorf("%w: no sealed file has the digest %s", register.ErrNotFound, name)
		}
	}
}

// Check is what Verify found of one sealed file.
type Check struct {
	File File `json:"file"`
	// Seal is whether the bytes still hash to the digest they were read
	// under: "checks", or "erased" once their time was up.
	Seal string `json:"seal"`
	// Yield is whether the list of what was read is beside the seal and
	// hashes to the digest the register holds.
	Yield string `json:"yield"`
	// Replay is whether reading the file again yields the same list:
	// "same", or why it could not be read again.
	Replay string `json:"replay"`
	// Facts is how many records the list names; Standing is how many are in
	// the register as they were read; Superseded how many a later file has
	// replaced since; Changed how many were changed by anything else.
	Facts      int      `json:"facts"`
	Standing   int      `json:"standing"`
	Superseded int      `json:"superseded"`
	Changed    int      `json:"changed"`
	Problems   []string `json:"problems,omitempty"`
}

// OK reports whether nothing was found wrong.
func (c Check) OK() bool { return len(c.Problems) == 0 }

// Verify checks sealed files: the named ones, or every one the register
// holds a record of. A file whose bytes were erased when its time was up
// still checks: its seal, the list of what was read from it and every fact
// that list names.
func (g *Ingester) Verify(names ...string) ([]Check, error) {
	var files []File
	if len(names) == 0 {
		for offset := 0; ; {
			page, total, err := g.Files(offset, 200)
			if err != nil {
				return nil, err
			}
			files = append(files, page...)
			offset += len(page)
			if offset >= total || len(page) == 0 {
				break
			}
		}
	}
	for _, n := range names {
		f, err := g.FileNamed(n)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	out := make([]Check, 0, len(files))
	for _, f := range files {
		out = append(out, g.check(f))
	}
	return out, nil
}

func (g *Ingester) check(f File) Check {
	c := Check{File: f}
	rf := f.Record
	problem := func(format string, args ...any) { c.Problems = append(c.Problems, fmt.Sprintf(format, args...)) }
	body, err := g.Raw.Open(rf.Digest)
	var gone *Expired
	switch {
	case err == nil:
		c.Seal = "checks"
		if int64(len(body)) != rf.Size {
			problem("the file is %d bytes and its record says %d", len(body), rf.Size)
		}
	case errors.As(err, &gone):
		c.Seal = "erased"
	default:
		c.Seal = "missing"
		problem("the raw file: %v", err)
	}
	list, err := g.Raw.Yield(rf.Yield)
	if err != nil {
		c.Yield = "missing"
		problem("the list of what was read from it: %v", err)
	} else {
		c.Yield = "checks"
		g.checkFacts(&c, rf, list, problem)
	}
	switch {
	case body == nil:
		c.Replay = "not possible: the file is not held"
	case list == nil:
		c.Replay = "not possible: there is no list to compare with"
	default:
		c.Replay = g.replay(rf, body, list)
		if c.Replay != "same" {
			problem("read again, the file yields another list: %s", c.Replay)
		}
	}
	return c
}

// checkFacts holds each record the list names to the register: there, and
// as it was read, or replaced by a later read of another file.
func (g *Ingester) checkFacts(c *Check, rf register.RawFile, list []byte, problem func(string, ...any)) {
	for _, line := range strings.Split(strings.TrimRight(string(list), "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 3 {
			problem("the list has a line that names no record")
			continue
		}
		c.Facts++
		e, err := g.Reg.Get(register.ID(parts[1]))
		if err != nil {
			problem("the %s %s it yielded is not in the register", strings.ToLower(parts[0]), parts[1])
			continue
		}
		hash, err := FieldsHash(e.Record)
		if err != nil || hash == parts[2] {
			c.Standing++
			continue
		}
		raw, holds := rawOf(e.Record)
		switch {
		case holds && raw != rf.Digest:
			c.Superseded++
		case !holds:
			// An asset's name is a label and changes with the file that
			// last named it; it carries no raw digest of its own.
			c.Superseded++
		default:
			c.Changed++
			problem("the %s %s was changed after it was read, and not by a later file", strings.ToLower(parts[0]), parts[1])
		}
	}
	if int64(c.Facts) != rf.Facts {
		problem("the list names %d records and the seal's record says %d", c.Facts, rf.Facts)
	}
}

// rawOf is the raw digest a record says it was read from, and whether its
// kind holds one.
func rawOf(rec register.Record) (register.Digest, bool) {
	b, _ := json.Marshal(rec)
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return "", false
	}
	spec, _ := register.SpecOf(string(rec.Kind()))
	for _, f := range spec.Fields {
		if f.Name == "raw" {
			var d register.Digest
			_ = json.Unmarshal(fields["raw"], &d)
			return d, true
		}
	}
	return "", false
}

// replay reads a held file again as it was read the first time, and says
// whether the list is the same.
func (g *Ingester) replay(rf register.RawFile, body, list []byte) string {
	in := Input{Format: Format(rf.Format), Body: body, By: audit.KindHuman, Received: rf.Received.At(), Subject: rf.Stated}
	if e, err := g.Reg.Get(rf.Source); err == nil {
		src := e.Record.(register.Source)
		in.Source = src.Name
		// A run and a push are read again as they came: a run by its
		// recipe, naming accounts only by the pseudonyms they were given,
		// and a push as the job the source names.
		switch rf.Grade {
		case register.GradeConnector:
			in.By = audit.KindService
			in.pull = &pulled{source: src, subjects: g.known}
		case register.GradeCI:
			in.By = audit.KindService
			in.pipeline = &pushed{source: src, job: Workload{Repository: src.Repository, Workflow: src.Workflow}}
		}
	}
	if rf.Map != "" {
		e, err := g.Reg.Get(rf.Map)
		if err != nil {
			return "not possible: its column map is not in the register"
		}
		m := e.Record.(register.ColumnMap)
		in.Map = &m
	}
	if rf.Grade == register.GradeImported && (in.Map == nil || in.Map.Tool == "") {
		in.By = audit.KindService
	}
	if in.Format == FormatDSSE {
		keys, err := g.PinnedKeys()
		if err != nil {
			return "not possible: " + err.Error()
		}
		in.Keys = keys
	}
	key, keyed := replayKey(rf, in, list)
	if keyed {
		if said, ok := replays.get(key); ok {
			return said
		}
	}
	said := "same"
	b, err := Read(in)
	switch {
	case err != nil:
		said = "it no longer reads: " + err.Error()
	case !bytes.Equal(b.yield, list):
		said = fmt.Sprintf("%d records now, and %d then", len(b.Facts), strings.Count(string(list), "\n"))
	}
	if keyed {
		replays.put(key, said)
	}
	return said
}

// replays remembers, in this process, what reading a file again said,
// under the digest of everything the reading depends on: the file and the
// list it yielded (by their digests, in its RawFile record), the source,
// the column map and the pinned keys it is read with. Every check read
// every file again, up to 64 MB each, on every request of the evidence
// screen and the API's verify, which a reader's token could ask for in a
// loop. Reading the same things again says the same thing, so it is read
// once. A connector's run is not remembered: it is read naming accounts by
// the pseudonyms the subject map holds now, which an erasure changes.
var replays = &replayMemo{said: map[[32]byte]string{}}

// maxReplays bounds what is remembered: the oldest is forgotten first.
const maxReplays = 4096

type replayMemo struct {
	mu    sync.Mutex
	said  map[[32]byte]string
	order [][32]byte
}

func (m *replayMemo) get(k [32]byte) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	said, ok := m.said[k]
	return said, ok
}

func (m *replayMemo) put(k [32]byte, said string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.said[k]; ok {
		return
	}
	if len(m.order) >= maxReplays {
		delete(m.said, m.order[0])
		m.order = m.order[1:]
	}
	m.said[k] = said
	m.order = append(m.order, k)
}

// replayKey is the digest of everything reading a file again depends on,
// or false for a reading that is not remembered.
func replayKey(rf register.RawFile, in Input, list []byte) ([32]byte, bool) {
	if in.pull != nil {
		return [32]byte{}, false
	}
	var workload *Workload
	if in.pipeline != nil {
		workload = &in.pipeline.job
	}
	b, err := json.Marshal(struct {
		File     register.RawFile
		List     register.Digest
		Source   string
		By       audit.Kind
		Workload *Workload
		Map      *register.ColumnMap
		Keys     []register.PinnedKey
	}{rf, digestOf(list), in.Source, in.By, workload, in.Map, in.Keys})
	if err != nil {
		return [32]byte{}, false
	}
	return sha256.Sum256(b), true
}

// known is the pseudonym an account was given, without giving one to an
// account that has none: a run read again names only who it named then.
func (g *Ingester) known(name string, _ register.SubjectType) (register.ID, error) {
	id, ok, err := g.Reg.Side().Lookup(name)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("the account has no pseudonym now; it was erased, or never named")
	}
	return register.ID(id), nil
}
