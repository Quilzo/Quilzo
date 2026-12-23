// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/crosswalk"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
)

// Moving the files beside the store into the register.
//
// What the files say becomes the register's own records, in one commit: a
// control, a requirement, a mapping with who judged it and when, and each
// piece of evidence with the period it speaks to, who stated or recorded
// it, and the sealed file and line it was read from. The files themselves are
// sealed first, so what was there can be read again, and then hold only what
// did not move.
//
// The files leave two things unsaid that the register asks of a control:
// the part of the organisation it is about, and somebody who answers for
// it. A person says them (MoveAsk), and nothing is guessed. A line the
// register would refuse stays in its file, where it is still read, and the
// plan says which and why.
//
// Moving again moves only what is new. What the register says already
// stands: it was decided there.

// MoveAsk is what a person says so the files can move.
type MoveAsk struct {
	// Domains is the part of the organisation each control is about, by its
	// reference; the one under the empty name is every other control's.
	Domains map[string]register.Domain
	// Owner answers for the controls whose file names nobody.
	Owner string
	// Frameworks is what a framework is called in the register, by what the
	// file calls it. One not here keeps its name in the register's spelling.
	Frameworks map[string]string
	// BuiltIn says a control is Quilzo's own, whose evidence stays in the
	// file. Nil is none.
	BuiltIn func(control string) bool
}

// MovedFile is one file and what of it moves.
type MovedFile struct {
	Name string `json:"name"`
	// Digest is the file as it was, by which it is sealed.
	Digest register.Digest `json:"digest"`
	Moves  int             `json:"moves"`
	Stays  int             `json:"stays"`
}

// MovePlan is what a move does, or did.
type MovePlan struct {
	Files []MovedFile `json:"files"`
	// How many records of each kind it writes, and how many the register
	// holds already.
	Controls     int `json:"controls"`
	Requirements int `json:"requirements"`
	Mappings     int `json:"mappings"`
	Evidence     int `json:"evidence"`
	Held         int `json:"held"`
	// Folded is how many older judgements of a mapping were followed by a
	// newer one, which is the one that moves.
	Folded int `json:"folded,omitempty"`
	// Frameworks is each framework whose name changes, by its name in the
	// file.
	Frameworks map[string]string `json:"frameworks,omitempty"`
	// Needs is what a person has to say or mend before anything moves,
	// Stays what does not move and why, and Stands what the register says
	// otherwise than the file, and keeps saying.
	Needs  []string `json:"needs,omitempty"`
	Stays  []string `json:"stays,omitempty"`
	Stands []string `json:"stands,omitempty"`
	// Receipt is the write, once it is made.
	Receipt *register.Receipt `json:"receipt,omitempty"`
}

// Writes is how many records the move writes.
func (m MovePlan) Writes() int { return m.Controls + m.Requirements + m.Mappings + m.Evidence }

// Moves reports whether there is anything for the move to do.
func (m MovePlan) Moves() bool {
	return slices.ContainsFunc(m.Files, func(f MovedFile) bool { return f.Moves > 0 })
}

// mover makes the records of a move: the same way for a plan, which writes
// nothing anywhere, as for the move itself.
type mover struct {
	p    *Programme
	by   register.Actor
	ask  MoveAsk
	live bool
	view *register.View

	plan     MovePlan
	recs     []register.Record
	seen     map[register.ID]register.Record
	people   map[string]register.ID
	texts    map[string]register.Text
	names    map[string]string // framework by its name in the file
	controls map[string]bool   // references in the register, or moving there
	reqs     map[string]bool   // framework:ref, the same
	files    []*moving
}

// moving is one file on its way.
type moving struct {
	path string
	list bool
	body []byte
	MovedFile
	stay [][]byte
	// about is the people its lines name, so that erasing one of them
	// erases the sealed file.
	about []register.ID
}

// PlanMove says what moving the files would do, and what a person has to
// say first. It writes nothing.
func (p *Programme) PlanMove(by register.Actor, ask MoveAsk) (MovePlan, error) {
	m, err := p.compose(by, ask, false)
	if err != nil {
		return MovePlan{}, err
	}
	return m.plan, nil
}

// ErrNeeds is a move that a person has to say something for first.
var ErrNeeds = errors.New("the files cannot be moved as they are")

// Move moves the files into the register, as by, who is a person: among
// what they hold are people's statements. It writes nothing while the plan
// needs something. The files are sealed, then the records written in one
// commit, and only then are the files taken away, so a move cut off anywhere
// is finished by moving again.
func (p *Programme) Move(by register.Actor, ask MoveAsk) (MovePlan, error) {
	if by.Kind != audit.KindHuman {
		return MovePlan{}, fmt.Errorf("%w: the files hold people's statements, and a person moves them", register.ErrModel)
	}
	files := Files{Root: p.Reg.Store.Root()}
	var plan MovePlan
	err := files.locked(func() error {
		first, err := p.compose(by, ask, false)
		if err != nil {
			return err
		}
		plan = first.plan
		if len(plan.Needs) > 0 {
			return fmt.Errorf("%w: %s", ErrNeeds, strings.Join(plan.Needs, "; "))
		}
		if !plan.Moves() {
			return nil
		}
		m, err := p.compose(by, ask, true)
		if err != nil {
			return err
		}
		plan = m.plan
		if err := m.seal(); err != nil {
			return err
		}
		if len(m.recs) > 0 {
			rc, err := p.Reg.Put(by, "the controls, requirements, mappings and evidence kept in files beside the store", m.recs...)
			if err != nil {
				return err
			}
			plan.Receipt = &rc
		}
		for _, f := range m.files {
			if f.Moves == 0 {
				continue
			}
			if err := leave(f.path, f.list, f.stay); err != nil {
				return fmt.Errorf("the register holds what the files said, and %s could not be taken away; move again: %w", f.Name, err)
			}
		}
		return nil
	})
	return plan, err
}

func (p *Programme) compose(by register.Actor, ask MoveAsk, live bool) (*mover, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return nil, err
	}
	m := &mover{p: p, by: by, ask: ask, live: live, view: v, seen: map[register.ID]register.Record{}, people: map[string]register.ID{},
		texts: map[string]register.Text{}, names: map[string]string{}, controls: map[string]bool{}, reqs: map[string]bool{}}
	files := Files{Root: p.Reg.Store.Root()}
	for _, step := range []func(Files) error{m.theControls, m.theRequirements, m.theMappings, m.theEvidence} {
		if err := step(files); err != nil {
			return nil, err
		}
	}
	for _, f := range m.files {
		m.plan.Files = append(m.plan.Files, f.MovedFile)
	}
	return m, nil
}

// file begins a file with something in it.
func (m *mover) file(path, name string, list bool, body []byte) *moving {
	f := &moving{path: path, list: list, body: body, MovedFile: MovedFile{Name: name, Digest: evidence.DigestOf(body)}}
	m.files = append(m.files, f)
	return f
}

// stays leaves a line in its file. why empty is one that belongs there.
func (m *mover) stays(f *moving, raw []byte, n int, why string) {
	f.Stays++
	f.stay = append(f.stay, raw)
	if why != "" {
		m.plan.Stays = append(m.plan.Stays, fmt.Sprintf("%s line %d: %s", f.Name, n, why))
	}
}

// subject is the pseudonym of somebody a file names. A plan mints none: for
// somebody the subject map does not know yet it gives one that is nobody's.
func (m *mover) subject(name string, typ register.SubjectType) (register.ID, error) {
	if id, ok := m.people[name]; ok {
		return id, nil
	}
	var id register.ID
	var err error
	if m.live {
		id, err = m.p.Reg.SubjectFor(name, typ)
	} else {
		var known string
		var ok bool
		if known, ok, err = m.p.Reg.Side().Lookup(name); ok {
			id = register.ID(known)
		} else if err == nil {
			id, err = register.DeriveID(register.KindSubject, "planned", name)
		}
	}
	if err == nil {
		m.people[name] = id
	}
	return id, err
}

// words keeps words for a record of a kind, and gives the digest it holds.
// Words that name whoever wrote them are about them, and go when they are
// erased.
func (m *mover) words(kind register.Kind, words, name string, who register.ID) (register.Text, error) {
	var about []register.ID
	if name = strings.TrimSpace(name); name != "" && strings.Contains(words, name) {
		about = append(about, who)
	}
	key := fmt.Sprint(kind, "\x00", about, "\x00", words)
	if t, ok := m.texts[key]; ok {
		return t, nil
	}
	if err := checkWords(words); err != nil {
		return "", err
	}
	t := TextOf(words)
	if m.live {
		var err error
		if t, err = m.p.keepWords(m.by, kind, words, about...); err != nil {
			return "", err
		}
	}
	m.texts[key] = t
	return t, nil
}

// put adds a record to the move, or finds it is held: was is the record the
// register has by that identifier, or that an earlier line made, and nil for
// one that is new.
func (m *mover) put(rec register.Record) (was register.Record, err error) {
	if err := register.Validate(rec); err != nil {
		return nil, err
	}
	id, err := register.IDOf(rec)
	if err != nil {
		return nil, err
	}
	if was = m.seen[id]; was == nil {
		e, err := m.view.Get(id)
		switch {
		case err == nil:
			was = e.Record
		case !errors.Is(err, register.ErrNotFound):
			return nil, err
		}
	}
	if was != nil {
		m.seen[id] = was
		m.plan.Held++
		return was, nil
	}
	m.seen[id] = rec
	m.recs = append(m.recs, rec)
	return nil, nil
}

// stands says that a record keeps saying what it does, where a line of a
// file says otherwise.
func (m *mover) stands(format string, args ...any) {
	m.plan.Stands = append(m.plan.Stands, fmt.Sprintf(format, args...))
}

func (m *mover) theControls(files Files) error {
	held := map[string]assurance.Control{}
	book, err := OpenBook(m.p.Reg)
	if err != nil {
		return err
	}
	all, err := book.Controls()
	if err != nil {
		return err
	}
	for _, c := range all {
		if book.InRegister(c.ID) {
			held[c.ID], m.controls[c.ID] = c, true
		}
	}
	body, lines, err := files.controls()
	if err != nil || body == nil {
		return err
	}
	f := m.file(files.ControlsPath(), "controls.json", true, body)
	var noDomain, noOwner []string
	for _, l := range lines {
		c := l.Rec
		f.Moves++
		if was, ok := held[c.ID]; ok {
			m.plan.Held++
			if was.Name != c.Name || was.Cadence != c.Cadence || was.Entity != c.Entity || was.PerEntity != c.PerEntity {
				m.stands("the control %s says otherwise in the register than in controls.json, and stands", c.ID)
			}
			continue
		}
		m.controls[c.ID] = true
		domain, ok := m.ask.Domains[c.ID]
		if !ok {
			domain = m.ask.Domains[""]
		}
		owner := strings.TrimSpace(c.Owner)
		if owner == "" {
			owner = strings.TrimSpace(m.ask.Owner)
		}
		if domain == "" {
			noDomain = append(noDomain, c.ID)
		}
		if owner == "" {
			noOwner = append(noOwner, c.ID)
		}
		if domain == "" || owner == "" {
			m.plan.Controls++
			continue
		}
		who, err := m.subject(owner, "person")
		if err != nil {
			return err
		}
		f.about = append(f.about, who)
		if was, err := m.put(register.Control{Ref: c.ID, Title: c.Name, Domain: domain, Owner: who, Cadence: register.Cadence(c.Cadence),
			Entity: c.Entity, PerEntity: c.PerEntity, Automated: c.Automated, Cites: c.Maps}); err != nil {
			m.plan.Needs = append(m.plan.Needs, fmt.Sprintf("change the control %s in %s: %s", c.ID, files.ControlsPath(), plain(err)))
		} else if was == nil {
			m.plan.Controls++
		} else {
			m.stands("controls.json declares the control %s more than once, and the first stands", c.ID)
		}
	}
	if len(noDomain) > 0 {
		m.plan.Needs = append(m.plan.Needs, fmt.Sprintf("say which part of the organisation %s about: --domain REF=DOMAIN for one, "+
			"--domain DOMAIN for every other. The domains are %s", listed(noDomain, "is", "are"), strings.Join(register.Domain("").Values(), ", ")))
	}
	if len(noOwner) > 0 {
		m.plan.Needs = append(m.plan.Needs, fmt.Sprintf("say who answers for %s with --owner NAME: the file names nobody", listed(noOwner, "", "")))
	}
	return nil
}

// listed is a list of names in a sentence, at most ten of them.
func listed(names []string, one, many string) string {
	verb := many
	if len(names) == 1 {
		verb = one
	}
	out := strings.Join(names[:min(len(names), 10)], ", ")
	if len(names) > 10 {
		out += fmt.Sprintf(" and %d more", len(names)-10)
	}
	return strings.TrimSpace(out + " " + verb)
}

// framework is what the register calls a framework of the files.
func (m *mover) framework(name string) string {
	if as, ok := m.names[name]; ok {
		return as
	}
	as, asked := m.ask.Frameworks[name]
	if !asked {
		as = frameworkSlug(name)
	}
	for other, was := range m.names {
		if was == as && !asked && m.ask.Frameworks[other] == "" {
			m.plan.Needs = append(m.plan.Needs, fmt.Sprintf("%s and %s would both be called %s: say what one of them is called with "+
				"--framework NAME=as-filed", other, name, as))
		}
	}
	m.names[name] = as
	if as != name {
		if m.plan.Frameworks == nil {
			m.plan.Frameworks = map[string]string{}
		}
		m.plan.Frameworks[name] = as
	}
	return as
}

func (m *mover) theRequirements(files Files) error {
	if err := m.view.Each(register.KindRequirement, func(e register.Entry, _ map[string]any) error {
		q := e.Record.(register.Requirement)
		m.reqs[q.Framework+":"+q.Ref] = true
		return nil
	}); err != nil {
		return err
	}
	body, lines, err := linesOf[crosswalk.Requirement](files.RequirementsPath())
	if err != nil || body == nil {
		return err
	}
	f := m.file(files.RequirementsPath(), "requirements.jsonl", false, body)
	for _, l := range lines {
		// A long title is a clause somebody pasted. The register's title is
		// a line, and the whole of it is kept beside it.
		q := register.Requirement{Framework: m.framework(l.Rec.Framework), Ref: l.Rec.ID, Title: strings.TrimSpace(l.Rec.Title), Family: l.Rec.Family}
		var err error
		if len(q.Title) > register.MaxLabel {
			q.Words, err = m.words(register.KindRequirement, q.Title, "", "")
			q.Title = strings.TrimSpace(plaintext.Clip(q.Title, register.MaxLabel-len("…"), "…"))
		}
		var was register.Record
		if err == nil {
			was, err = m.put(q)
		}
		if err != nil {
			m.stays(f, l.Raw, l.N, plain(err))
			continue
		}
		f.Moves++
		m.reqs[q.Framework+":"+q.Ref] = true
		if was == nil {
			m.plan.Requirements++
		} else if was := was.(register.Requirement); was.Title != q.Title {
			m.stands("%s:%s is %q in the register, and stands", q.Framework, q.Ref, was.Title)
		}
	}
	return nil
}

// plain is why the register refused a record, without the words every such
// refusal begins with.
func plain(err error) string {
	return strings.TrimPrefix(err.Error(), register.ErrInvalid.Error()+": ")
}

func (m *mover) theMappings(files Files) error {
	body, lines, err := linesOf[crosswalk.Mapping](files.MappingsPath())
	if err != nil || body == nil {
		return err
	}
	f := m.file(files.MappingsPath(), "mappings.jsonl", false, body)
	newest := map[string]time.Time{}
	for _, l := range lines {
		if at, ok := newest[l.Rec.Key()]; !ok || !at.After(l.Rec.At) {
			newest[l.Rec.Key()] = l.Rec.At
		}
	}
	last := map[string]int{}
	for i, l := range lines {
		if l.Rec.At.Equal(newest[l.Rec.Key()]) {
			last[l.Rec.Key()] = i
		}
	}
	for i, l := range lines {
		c := l.Rec
		framework, ref, _ := strings.Cut(c.Requirement, ":")
		framework = m.framework(framework)
		switch {
		case !m.controls[c.Control]:
			m.stays(f, l.Raw, l.N, "nothing declares the control "+c.Control)
			continue
		case !m.reqs[framework+":"+ref]:
			m.stays(f, l.Raw, l.N, "no framework here has the requirement "+c.Requirement)
			continue
		}
		who, err := m.subject(strings.TrimSpace(c.By), typeOf(c.Kind))
		if err != nil {
			return err
		}
		if last[c.Key()] != i {
			// Somebody changed their mind. The one that stands moves; this
			// one is in the sealed file.
			f.Moves++
			f.about = append(f.about, who)
			m.plan.Folded++
			continue
		}
		from, err := register.DeriveID(register.KindControl, register.Local, c.Control)
		if err != nil {
			return err
		}
		to, err := register.DeriveID(register.KindRequirement, framework, ref)
		if err != nil {
			return err
		}
		rec := register.Mapping{From: from, To: to, Relation: register.Relation(c.Relation), Judged: who, On: register.TimeOf(c.At)}
		rec.Rationale, err = m.words(register.KindMapping, c.Rationale, c.By, who)
		if err == nil && c.Remainder != "" {
			rec.Remainder, err = m.words(register.KindMapping, c.Remainder, c.By, who)
		}
		if err == nil {
			err = register.Validate(rec)
		}
		if err != nil {
			m.stays(f, l.Raw, l.N, plain(err))
			continue
		}
		f.Moves++
		f.about = append(f.about, who)
		id, err := register.IDOf(rec)
		if err != nil {
			return err
		}
		if e, err := m.view.Get(id); err == nil {
			was := e.Record.(register.Mapping)
			on := was.On
			if on == 0 {
				on = e.Updated
			}
			if on < rec.On {
				m.recs = append(m.recs, rec)
				m.plan.Mappings++
				continue
			}
			if was.Relation != rec.Relation {
				m.stands("%s to %s was judged again in the register since, and that stands", c.Control, c.Requirement)
			}
			m.plan.Held++
			continue
		}
		m.recs = append(m.recs, rec)
		m.plan.Mappings++
	}
	return nil
}

// typeOf is what sort of subject somebody a file names is: a service's
// account, or a person.
func typeOf(k audit.Kind) register.SubjectType {
	if k == audit.KindService {
		return "service-account"
	}
	return "person"
}

func (m *mover) theEvidence(files Files) error {
	body, lines, err := linesOf[assurance.Evidence](files.EvidencePath())
	if err != nil || body == nil {
		return err
	}
	f := m.file(files.EvidencePath(), "evidence.jsonl", false, body)
	for _, l := range lines {
		e := l.Rec
		if m.ask.BuiltIn != nil && m.ask.BuiltIn(e.Control) {
			m.stays(f, l.Raw, l.N, "")
			continue
		}
		if !m.controls[e.Control] {
			m.stays(f, l.Raw, l.N, "nothing declares the control "+e.Control)
			continue
		}
		who, err := m.subject(strings.TrimSpace(e.By), typeOf(e.Kind))
		if err != nil {
			return err
		}
		rec, err := m.record(e, who)
		if err == nil {
			rec.Raw, rec.Place = f.Digest, fmt.Sprintf("line %d", l.N)
		}
		var was register.Record
		if err == nil {
			was, err = m.put(rec)
		}
		if err != nil {
			m.stays(f, l.Raw, l.N, plain(err))
			continue
		}
		f.Moves++
		f.about = append(f.about, who)
		if was == nil {
			m.plan.Evidence++
		}
	}
	return nil
}

// record is a piece of evidence as the register files it, with its words
// kept beside it.
func (m *mover) record(e assurance.Evidence, who register.ID) (register.Evidence, error) {
	control, err := register.DeriveID(register.KindControl, register.Local, e.Control)
	if err != nil {
		return register.Evidence{}, err
	}
	rec := filedAs(e)
	rec.Control = control
	if e.Kind == audit.KindService {
		rec.Recorded, rec.Grade = who, register.GradeImported
	} else {
		rec.Attested, rec.Grade = who, register.GradeUploaded
	}
	if rec.What, err = m.words(register.KindEvidence, strings.TrimSpace(e.What), e.By, who); err != nil {
		return rec, err
	}
	rec.Produced, err = m.words(register.KindEvidence, strings.TrimSpace(e.Source), e.By, who)
	return rec, err
}

// seal keeps each file that moves as it was, in the raw evidence store, for
// as long as evidence is kept, and about the people it names, so erasing one
// of them erases it. Each is a document there: what it says is in the
// register already.
func (m *mover) seal() error {
	ing := evidence.New(m.p.Reg)
	ing.Now = m.p.Now
	for _, f := range m.files {
		if f.Moves == 0 {
			continue
		}
		if _, err := ing.Ingest(m.by, "the file "+f.Name+" as it was before it moved into the register",
			evidence.Input{Format: evidence.FormatDocument, Body: f.body, Source: "files-beside-the-store"}); err != nil {
			return fmt.Errorf("%s could not be sealed, so nothing moved: %w", f.Name, err)
		}
		people := map[register.ID]bool{}
		for _, id := range f.about {
			people[id] = true
		}
		if _, err := m.p.Reg.PutRaw(m.by, register.KindEvidence, "application/octet-stream", f.body,
			slices.Sorted(maps.Keys(people))...); err != nil {
			return fmt.Errorf("%s could not be sealed, so nothing moved: %w", f.Name, err)
		}
	}
	return nil
}

// RecordEvidence writes a piece of evidence about a control the register
// holds, as by: a person's statement, or what a service recorded. The
// caller records it in the audit log as it does one written to the file.
func (p *Programme) RecordEvidence(by register.Actor, e assurance.Evidence) (register.ID, register.Receipt, error) {
	if err := e.Validate(); err != nil {
		return "", register.Receipt{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	if !by.Subject.Valid() {
		return "", register.Receipt{}, fmt.Errorf("%w: evidence names who gathered it", register.ErrInvalid)
	}
	plan := &mover{p: p, by: by, texts: map[string]register.Text{}}
	e.Kind = by.Kind
	rec, err := plan.record(e, by.Subject)
	if err == nil {
		_, err = p.Reg.Get(rec.Control)
	}
	if err == nil {
		err = register.Validate(rec)
	}
	if err != nil {
		return "", register.Receipt{}, fmt.Errorf("%w: %s", register.ErrInvalid, plain(err))
	}
	// Held to what a record is before a word of it is kept.
	plan.live, plan.texts = true, map[string]register.Text{}
	if rec, err = plan.record(e, by.Subject); err != nil {
		return "", register.Receipt{}, err
	}
	id, err := register.IDOf(rec)
	if err != nil {
		return "", register.Receipt{}, err
	}
	rc, err := p.Reg.Put(by, "evidence of the control "+plaintext.Clip(e.Control, 100, "…"), rec)
	return id, rc, err
}
