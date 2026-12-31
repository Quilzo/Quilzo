// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Notes: what a job of the site makes of what somebody sent.
//
// An enquiry comes in, a job reads it, works out what it is about and drafts
// an answer. Where does the draft go? Into a record or a page, it would be a
// copy of what a member of the public said, in a store that keeps every
// version of everything and deletes none. So it is kept beside the answers
// themselves: shown with them, and gone with them, whether that is the
// form's keeping time running out or the person asking to be forgotten.
//
// A note goes nowhere. Sending a drafted reply is a person's to do, from
// their own mail, or another tool's, which asks first.

// Note is one thing a job wrote beside one submission.
type Note struct {
	// By is the job that wrote it.
	By string `json:"by"`
	At int64  `json:"at"`
	// Label is what it is: "Draft reply", "What it is about".
	Label string `json:"label"`
	Text  string `json:"text"`
	// Reply says the text is an answer to the person, for somebody to send.
	Reply bool `json:"reply,omitempty"`
}

// Bounds on notes.
const (
	MaxNotes     = 8
	MaxNoteLabel = 60
	MaxNoteText  = 4000
)

// lock is held while a submission is changed or removed, so that a note
// written as somebody's answers are erased cannot put them back.
func (st *Store) lock(form string) (func(), error) {
	dir := filepath.Join(st.dir, form)
	if _, err := os.Stat(dir); err != nil {
		return nil, ErrNoSubmission
	}
	return atomicfile.Lock(filepath.Join(dir, ".lock"))
}

// Get is one submission.
func (st *Store) Get(form, id string) (Submission, error) {
	var s Submission
	p, err := st.path(form, id)
	if err != nil {
		return s, err
	}
	body, err := atomicfile.Read(p)
	if errors.Is(err, os.ErrNotExist) {
		return s, ErrNoSubmission
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(body, &s)
}

// Note writes a note beside a submission. One with the same label by the
// same job is replaced, so a job that looks twice says it once.
func (st *Store) Note(form, id string, n Note) error {
	n.Label = strings.Join(strings.Fields(plaintext.Clean(n.Label)), " ")
	n.Text = strings.TrimSpace(plaintext.Clean(n.Text))
	switch {
	case n.By == "":
		return errors.New("a note says who wrote it")
	case n.Label == "" || len([]rune(n.Label)) > MaxNoteLabel:
		return fmt.Errorf("a note's label is a few words, at most %d characters", MaxNoteLabel)
	case n.Text == "":
		return errors.New("the note says nothing")
	case len([]rune(n.Text)) > MaxNoteText:
		return fmt.Errorf("a note is at most %d characters", MaxNoteText)
	}
	if n.At == 0 {
		n.At = time.Now().Unix()
	}
	return st.change(form, id, func(s *Submission) error {
		at := len(s.Notes)
		for i, was := range s.Notes {
			if was.By == n.By && strings.EqualFold(was.Label, n.Label) {
				at = i
			}
		}
		switch {
		case at < len(s.Notes):
			s.Notes[at] = n
		case at >= MaxNotes:
			return fmt.Errorf("there are %d notes beside it already, which is as many as are kept", MaxNotes)
		default:
			s.Notes = append(s.Notes, n)
		}
		return nil
	})
}

// change rewrites one submission, one writer at a time.
func (st *Store) change(form, id string, with func(*Submission) error) error {
	p, err := st.path(form, id)
	if err != nil {
		return err
	}
	unlock, err := st.lock(form)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := st.Get(form, id)
	if err != nil {
		return err
	}
	if err := with(&s); err != nil {
		return err
	}
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(p, append(body, '\n'), 0o600)
}

// Reply is one answer somebody here gave: sent from here, or, with no words,
// given another way.
type Reply struct {
	By   string `json:"by"`
	At   int64  `json:"at"`
	Text string `json:"text,omitempty"`
}

// MaxReplies is how many answers are kept beside one submission.
const MaxReplies = 20

// ErrAnswered is said when somebody else answered in the meantime.
var ErrAnswered = errors.New("somebody answered this one while you were writing. Read theirs first, and send yours if it is still needed")

// Answered writes an answer beside a submission that had seen of them when it
// was written, so that two people do not answer one without knowing.
func (st *Store) Answered(form, id string, seen int, r Reply) error {
	r.Text = strings.TrimSpace(plaintext.Clean(r.Text))
	switch {
	case r.By == "":
		return errors.New("an answer says who gave it")
	case len([]rune(r.Text)) > MaxNoteText:
		return fmt.Errorf("an answer is at most %d characters", MaxNoteText)
	}
	if r.At == 0 {
		r.At = time.Now().Unix()
	}
	return st.change(form, id, func(s *Submission) error {
		if len(s.Replies) >= MaxReplies {
			return fmt.Errorf("there are %d answers beside it already, which is as many as are kept: write from your own mail from here on", MaxReplies)
		}
		if len(s.Replies) != seen {
			return ErrAnswered
		}
		s.Replies = append(s.Replies, r)
		return nil
	})
}

// Unanswered takes an answer away again that could not be sent.
func (st *Store) Unanswered(form, id string, r Reply) error {
	r.Text = strings.TrimSpace(plaintext.Clean(r.Text))
	return st.change(form, id, func(s *Submission) error {
		s.Replies = slices.DeleteFunc(s.Replies, func(had Reply) bool { return had == r })
		return nil
	})
}

// From is the address a submission can be answered at, and "" where the form
// asks for none, or holds it back from whoever reads the answers.
func (f *Form) From(s Submission) string {
	for _, fl := range f.Fields {
		if fl.Kind == Email && !fl.Sensitive && s.Values[fl.Name] != "" {
			return s.Values[fl.Name]
		}
	}
	return ""
}

// Who is the name somebody gave, by the field that asks for one.
func (f *Form) Who(s Submission) string {
	for _, fl := range f.Fields {
		if fl.Kind == Line && !fl.Sensitive && (strings.EqualFold(fl.Name, "name") || strings.Contains(strings.ToLower(fl.Label), "name")) {
			return s.Values[fl.Name]
		}
	}
	return ""
}

// Said is what somebody wrote: their longest answer in their own words.
func (f *Form) Said(s Submission) string {
	said := ""
	for _, kind := range []Kind{Para, Line} {
		for _, fl := range f.Fields {
			if v := s.Values[fl.Name]; fl.Kind == kind && !fl.Sensitive && len(v) > len(said) {
				said = v
			}
		}
		if said != "" {
			break
		}
	}
	return said
}
