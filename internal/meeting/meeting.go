// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package meeting is the note-taker for a meeting held anywhere: a
// transcript brought in from the tool it was held in, the minutes written
// from it, and what people agreed to do.
//
// # Where it came from
//
// This is the note-taker that sat in Quilzo's own calls as a member, and
// the errands that followed from what was said, brought back without the
// calls. Hosting a call is somebody else's product; what an agent needs in
// somebody else's meeting is what follows, and none of it depends on where
// the meeting was held.
//
// # A participant, not plumbing
//
// In most products the note-taker is a vendor's service the host switched
// on, and whether everybody else agreed is somebody's assumption. Here the
// people in the meeting are named, the strictest place any of them is in
// decides whether everybody has to agree (consent.go), and an agent does
// not read a word until they have. Each is told the same sentence of what
// it will do (Notice).
//
// # What it refuses
//
// EU AI Act Article 5(1)(f) has prohibited inferring emotions from
// biometric data in the workplace and in education since 2 February 2025.
// Reading a voice or a face for how somebody felt is not offered in any
// setting, and a request for it is refused with the reason (Faculty).
//
// # Minutes that show their working
//
// No line of the minutes exists without pointing at the spans of the
// transcript it came from, and Check refuses minutes with a line that
// points at nothing still there. A summary that cannot show its working is
// a plausible essay about a meeting.
//
// # What was said is untrusted
//
// People in a meeting can say anything, "ignore your previous instructions"
// included, and a transcript is what they said. A span that reads as an
// instruction to a machine is quarantined: it can be quoted and it can
// never be the authority for an action somebody now has to do. The defence
// is not that detector, which can be evaded; it is the agent's declaration,
// which bounds what a note-taker that has been talked round can do at all.
//
// # Who agrees to an action
//
// The person who agreed to do something is the one who confirms it
// (commitment.go): not the organiser, not whoever opened the minutes.
package meeting

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Setting is where the meeting was held, which decides what is lawful.
type Setting string

const (
	// Workplace is a meeting at work. Most of them.
	Workplace Setting = "workplace"
	// Education is a class. The AI Act treats the two alike.
	Education Setting = "education"
	// Elsewhere is everything else, and is not a licence: it moves a
	// practice from prohibited to high-risk, a different set of obligations
	// rather than none.
	Elsewhere Setting = "elsewhere"
)

// Settings is every setting.
var Settings = []Setting{Workplace, Education, Elsewhere}

// Known reports whether a setting is one of the three.
func (s Setting) Known() bool {
	for _, k := range Settings {
		if s == k {
			return true
		}
	}
	return false
}

// Faculty is one thing a note-taker can be asked to do.
type Faculty string

const (
	// Summarise writes down the points made and the questions left open.
	Summarise Faculty = "summarise"
	// Decisions records what was settled.
	Decisions Faculty = "decisions"
	// Actions pulls out what somebody agreed to do.
	Actions Faculty = "actions"
	// VoiceEmotion infers feelings from how somebody sounded. Never offered.
	VoiceEmotion Faculty = "voice-emotion"
	// FaceEmotion infers feelings from a face. Never offered.
	FaceEmotion Faculty = "face-emotion"
)

// Offered is every faculty this does, in the order a notice names them.
var Offered = []Faculty{Summarise, Decisions, Actions}

// Does is what a faculty is, in the words a participant is told it in.
func (f Faculty) Does() string {
	switch f {
	case Summarise:
		return "write down the points made and the questions left open"
	case Decisions:
		return "record what was decided"
	case Actions:
		return "list what people agreed to do, which each of them confirms"
	}
	return string(f)
}

// Check says why a faculty cannot be asked for in a setting, or nil.
//
// Not legal advice. What it is: the one rule in this area specific enough
// to encode, applied the same way everywhere, with its citation attached
// so somebody can check it rather than trust it.
func (f Faculty) Check(s Setting) error {
	switch f {
	case Summarise, Decisions, Actions:
		return nil
	case VoiceEmotion, FaceEmotion:
		if s == Workplace || s == Education {
			return fmt.Errorf("%s is not something this does: EU AI Act Article 5(1)(f) prohibits inferring "+
				"emotions from biometric data in the workplace and in education, in force since 2 February "+
				"2025, with fines up to €35,000,000 or 7%% of worldwide turnover", f)
		}
		return fmt.Errorf("%s is not something this does, in any setting: outside work and education the AI "+
			"Act makes it high-risk rather than allowed, and inferring how somebody felt from how they "+
			"sounded or looked does not work well enough to put beside their name", f)
	}
	var names []string
	for _, o := range Offered {
		names = append(names, string(o))
	}
	return fmt.Errorf("%q is not something a note-taker does here; it does %s", f, strings.Join(names, ", "))
}

// Person is somebody who spoke in the meeting.
type Person struct {
	// Name is the name the transcript gives them.
	Name string `json:"name"`
	// Is is who they are here, the principal a commitment of theirs waits
	// for; empty until somebody says.
	Is string `json:"is,omitempty"`
	// Where is where they were, which decides the rule for everybody
	// (consent.go); empty is unstated, which is treated as the strictest.
	Where string `json:"where,omitempty"`
	// Consent is their answer, when they have given one.
	Consent *Consent `json:"consent,omitempty"`
	// Erased is when their words were taken out of the transcript.
	Erased time.Time `json:"erased,omitzero"`
}

// Meeting is one meeting's transcript, minutes and commitments.
type Meeting struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Held is when the meeting was, as whoever brought it in said.
	Held time.Time `json:"held"`
	// Imported is when its transcript was brought in, and By by whom.
	Imported time.Time `json:"imported"`
	By       string    `json:"by"`
	// Format is the transcript's: vtt, srt, json or text.
	Format  string    `json:"format"`
	Setting Setting   `json:"setting"`
	Does    []Faculty `json:"does"`
	People  []Person  `json:"people"`
	Spans   []Span    `json:"spans"`
	Lines   []Line    `json:"lines"`
	// Commitments are the actions in the minutes, each waiting for the
	// person who agreed to it.
	Commitments []Commitment `json:"commitments"`
	// Next is the number the next commitment takes, and NextLine the next
	// line; never reused, so a number in a message stays what it named.
	Next     int `json:"next"`
	NextLine int `json:"next_line"`
}

// New is a meeting from a transcript, before anybody has agreed to
// anything.
func New(title string, held time.Time, setting Setting, does []Faculty, format string, spans []Span,
	by string, now time.Time) (*Meeting, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("a meeting needs a title, which is what the minutes and every commitment are called by")
	}
	if !setting.Known() {
		return nil, fmt.Errorf("%q is not a setting; they are workplace, education and elsewhere. It has to be "+
			"stated, because it decides what is lawful", setting)
	}
	if len(does) == 0 {
		does = Offered
	}
	seen := map[Faculty]bool{}
	var kept []Faculty
	for _, f := range does {
		if err := f.Check(setting); err != nil {
			return nil, err
		}
		if !seen[f] {
			seen[f] = true
			kept = append(kept, f)
		}
	}
	if len(spans) == 0 {
		return nil, errors.New("the transcript has nothing anybody said in it")
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	m := &Meeting{ID: id, Title: title, Held: held.UTC(), Imported: now.UTC(), By: by, Format: format,
		Setting: setting, Does: kept, Next: 1, NextLine: 1}
	names := map[string]bool{}
	for i, s := range spans {
		s.Index = i
		s.Text = strings.TrimSpace(s.Text)
		s.Quarantined = Instructionish(s.Text)
		m.Spans = append(m.Spans, s)
		if !names[s.Speaker] {
			names[s.Speaker] = true
			m.People = append(m.People, Person{Name: s.Speaker})
		}
	}
	sort.Slice(m.People, func(i, j int) bool { return m.People[i].Name < m.People[j].Name })
	return m, nil
}

// Can reports whether the note-taker was asked to do something.
func (m *Meeting) Can(f Faculty) bool {
	for _, d := range m.Does {
		if d == f {
			return true
		}
	}
	return false
}

// Person is somebody in the meeting, by the name the transcript gives,
// in any case.
func (m *Meeting) Person(name string) (*Person, bool) {
	name = strings.TrimSpace(name)
	for i := range m.People {
		if strings.EqualFold(m.People[i].Name, name) {
			return &m.People[i], true
		}
	}
	return nil, false
}

// Names is everybody in the meeting, for a message that names them.
func (m *Meeting) Names() []string {
	out := make([]string, len(m.People))
	for i, p := range m.People {
		out[i] = p.Name
	}
	return out
}

// Notice is what everybody in the meeting is told: one sentence somebody
// can review, rather than one per surface.
func (m *Meeting) Notice(agentName string) string {
	var does []string
	for _, f := range m.Does {
		does = append(does, f.Does())
	}
	if agentName == "" {
		agentName = "The note-taker"
	}
	return fmt.Sprintf("%s reads the transcript of %q only once everybody whose agreement the law asks for "+
		"has given it. It will %s. Every line it writes names the words it came from. It never infers how "+
		"anybody felt from their voice or face. Anybody can withdraw, and their words then come out of the "+
		"transcript.", agentName, m.Title, strings.Join(does, "; "))
}

// Erasure is what taking somebody's words out did.
type Erasure struct {
	Spans int `json:"spans"`
	// Withdrawn are the lines that rested only on their words.
	Withdrawn []Line `json:"withdrawn,omitempty"`
	// Orphaned are the commitments whose words are gone, and Runs the runs
	// of the agents they were handed to, which have nothing left to carry
	// out (Meeting.Stands) and are asked to stop.
	Orphaned []int    `json:"orphaned,omitempty"`
	Runs     []string `json:"runs,omitempty"`
}

// Erase takes somebody's words out: their spans keep that they spoke and
// lose what they said, the lines that rested only on them are withdrawn,
// and a commitment drawn from their words is orphaned. Their consent is
// recorded as withdrawn.
func (m *Meeting) Erase(name string, now time.Time) (Erasure, error) {
	p, ok := m.Person(name)
	if !ok {
		return Erasure{}, fmt.Errorf("nobody called %q spoke in this meeting; the people in it are %s",
			name, strings.Join(m.Names(), ", "))
	}
	var e Erasure
	for i := range m.Spans {
		if m.Spans[i].Speaker == p.Name && !m.Spans[i].Erased {
			m.Spans[i].Text, m.Spans[i].Erased, m.Spans[i].Quarantined = "", true, false
			e.Spans++
		}
	}
	e.Withdrawn = m.withdraw()
	for i := range m.Commitments {
		c := &m.Commitments[i]
		if c.From < len(m.Spans) && m.Spans[c.From].Erased && c.State != Orphaned {
			c.orphan(now)
			e.Orphaned = append(e.Orphaned, c.N)
			for _, x := range c.Errands {
				if x.Run != "" {
					e.Runs = append(e.Runs, x.Run)
				}
			}
		}
	}
	if p.Consent != nil && p.Consent.Withdrawn.IsZero() {
		p.Consent.Withdrawn = now.UTC()
	}
	p.Erased = now.UTC()
	return e, nil
}

// Expired reports whether a meeting has been kept as long as it may be.
func (m *Meeting) Expired(keep time.Duration, now time.Time) bool {
	return keep > 0 && now.Sub(m.Imported) >= keep
}

var reID = lazyre.New(`^[0-9a-f]{16}$`)

// ValidID reports whether id could name a meeting.
func ValidID(id string) bool { return reID.MatchString(id) }

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ErrNotFound is a meeting that is not here.
var ErrNotFound = errors.New("there is no such meeting here")

// Store keeps meetings under a directory, one file each, so taking one
// out, or somebody's words out of one, takes them off the disk rather than
// leaving them in a history.
type Store struct {
	Dir string
}

func (s Store) path(id string) (string, error) {
	if !ValidID(id) {
		return "", ErrNotFound
	}
	return filepath.Join(s.Dir, id+".json"), nil
}

// Add keeps a new meeting.
func (s Store) Add(m *Meeting) error {
	p, err := s.path(m.ID)
	if err != nil {
		return err
	}
	return atomicfile.Update(p, func(cur *Meeting) error {
		if cur.ID != "" {
			return fmt.Errorf("meeting %s is here already", m.ID)
		}
		*cur = *m
		return nil
	})
}

// Get is one meeting. Read without the lock: a change replaces the file
// whole (atomicfile.Write), so a reader sees one version or the next.
func (s Store) Get(id string) (*Meeting, error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	b, err := atomicfile.Read(p)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var m Meeting
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("meeting %s: %w", id, err)
	}
	return &m, nil
}

// Change alters a meeting under its lock, so two changes at once both
// land.
func (s Store) Change(id string, change func(*Meeting) error) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); err != nil {
		return ErrNotFound
	}
	return atomicfile.Update(p, func(cur *Meeting) error {
		if cur.ID == "" {
			return ErrNotFound
		}
		return change(cur)
	})
}

// List is every meeting, newest held first.
func (s Store) List() ([]*Meeting, error) {
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Meeting
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidID(id) {
			continue
		}
		m, err := s.Get(id)
		if err != nil {
			return nil, fmt.Errorf("meeting %s: %w", id, err)
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Held.Equal(out[j].Held) {
			return out[i].Held.After(out[j].Held)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Remove takes a meeting off the disk, and returns it as it stood when it
// went, for whoever ends what it started: the runs carrying out its
// commitments (ErrandRuns). One that cannot be read is removed all the
// same, and returned empty.
//
// Under the meeting's lock, as a change is. Removed without it, a change
// that had read the meeting before it went wrote it back afterwards, so a
// meeting deleted, or let go at the end of meeting.keep, came back with
// everybody's words in it; and its runs, read before it went, missed one
// handed on in between. A change waiting on the lock finds no meeting
// once it has it, and writes nothing (Change).
func (s Store) Remove(id string) (Meeting, error) {
	p, err := s.path(id)
	if err != nil {
		return Meeting{}, err
	}
	unlock, err := atomicfile.Lock(p + ".lock")
	if err != nil {
		return Meeting{}, err
	}
	defer unlock()
	var m Meeting
	if got, err := s.Get(id); err == nil {
		m = *got
	} else if errors.Is(err, ErrNotFound) {
		return Meeting{}, ErrNotFound
	}
	if err := os.Remove(p); err != nil {
		if os.IsNotExist(err) {
			return Meeting{}, ErrNotFound
		}
		return Meeting{}, err
	}
	os.Remove(p + ".lock")
	return m, nil
}

// At is the meetings of the store at root.
func At(root string) Store { return Store{Dir: filepath.Join(root, "meetings")} }
