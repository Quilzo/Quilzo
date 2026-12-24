// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	p, err := st.path(form, id)
	if err != nil {
		return err
	}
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
	unlock, err := st.lock(form)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := st.Get(form, id)
	if err != nil {
		return err
	}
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
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(p, append(body, '\n'), 0o600)
}
