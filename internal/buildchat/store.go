// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Conversations are kept as files of their own rather than in the content
// store, for the reason a note is (internal/note): the store cannot forget,
// and what somebody said while working something out is theirs to remove.

// ErrNotFound is a conversation that is not there, or is somebody else's.
// One answer for both, so asking says nothing about who is talking.
var ErrNotFound = errors.New("there is no such conversation")

// MaxTalks is how many conversations one person keeps. The one touched
// longest ago makes room for a new one.
const MaxTalks = 200

// Box seals a conversation at rest and opens it again. A nil Box keeps it
// as plain JSON readable by this account only.
type Box interface {
	Seal(id string, plain []byte) ([]byte, error)
	Open(id string, sealed []byte) ([]byte, error)
}

// Store keeps conversations in a directory.
type Store struct {
	Dir string
	// Box answers the seal in use now, or nil for none. Asked each time, so
	// a store that is given a keyring starts sealing without a restart.
	Box func() (Box, error)

	mu sync.Mutex
}

const (
	plainExt  = ".json"
	sealedExt = ".sealed"
)

func (s *Store) path(id, ext string) string { return filepath.Join(s.Dir, id+ext) }

func (s *Store) box() (Box, error) {
	if s.Box == nil {
		return nil, nil
	}
	return s.Box()
}

// read opens a conversation whoever's it is.
func (s *Store) read(id string) (*Talk, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	b, err := atomicfile.Read(s.path(id, sealedExt))
	if err == nil {
		box, berr := s.box()
		if berr != nil {
			return nil, berr
		}
		if box == nil {
			return nil, errors.New("this conversation is sealed and the store has no keyring to open it with")
		}
		if b, err = box.Open(id, b); err != nil {
			return nil, fmt.Errorf("this conversation could not be opened: %w", err)
		}
	} else if os.IsNotExist(err) {
		if b, err = atomicfile.Read(s.path(id, plainExt)); os.IsNotExist(err) {
			return nil, ErrNotFound
		}
	}
	if err != nil {
		return nil, err
	}
	var t Talk
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("this conversation's file is damaged: %w", err)
	}
	if t.ID != id {
		return nil, ErrNotFound
	}
	return &t, nil
}

func (s *Store) write(t *Talk) error {
	if !ValidID(t.ID) {
		return ErrNotFound
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	box, err := s.box()
	if err != nil {
		return err
	}
	to, other := plainExt, sealedExt
	if box != nil {
		if b, err = box.Seal(t.ID, b); err != nil {
			return err
		}
		to, other = sealedExt, plainExt
	}
	if err := atomicfile.Write(s.path(t.ID, to), b, 0o600); err != nil {
		return err
	}
	// The other form, from before the store had a keyring: kept, it would
	// be a readable copy of what is now sealed, and an old one.
	if err := os.Remove(s.path(t.ID, other)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Get is a person's conversation.
func (s *Store) Get(owner, id string) (*Talk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(owner, id)
}

func (s *Store) get(owner, id string) (*Talk, error) {
	t, err := s.read(id)
	if err != nil {
		return nil, err
	}
	if t.Owner != owner {
		return nil, ErrNotFound
	}
	return t, nil
}

// Update reads a person's conversation, changes it and writes it back,
// with no other writer in between.
func (s *Store) Update(owner, id string, change func(*Talk) error) (*Talk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.get(owner, id)
	if err != nil {
		return nil, err
	}
	if err := change(t); err != nil {
		return nil, err
	}
	return t, s.write(t)
}

// Create keeps a new conversation, making room for it when its owner has
// as many as one person keeps.
func (s *Store) Create(t *Talk) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.read(t.ID); err == nil {
		return errors.New("that conversation is already there")
	}
	mine, err := s.list(t.Owner)
	if err != nil {
		return err
	}
	for len(mine) >= MaxTalks {
		oldest := mine[len(mine)-1]
		if err := s.remove(oldest.ID); err != nil {
			return err
		}
		mine = mine[:len(mine)-1]
	}
	return s.write(t)
}

// Summary is a conversation in a list.
type Summary struct {
	ID, Title string
	Changed   time.Time
	Turns     int
	Busy      bool
}

// List is a person's conversations, the newest first.
func (s *Store) List(owner string) ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(owner)
}

func (s *Store) list(owner string) ([]Summary, error) {
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Summary
	seen := map[string]bool{}
	for _, e := range entries {
		id := strings.TrimSuffix(strings.TrimSuffix(e.Name(), sealedExt), plainExt)
		if !ValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		t, err := s.read(id)
		// One that cannot be read is left out of the list rather than taking
		// the list with it; opening it says why.
		if err != nil || t.Owner != owner {
			continue
		}
		out = append(out, Summary{ID: t.ID, Title: t.Title, Changed: t.Changed, Turns: len(t.Turns), Busy: t.Busy()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Changed.After(out[j].Changed) })
	return out, nil
}

// Delete removes a person's conversation. What it did to the site stays:
// that is the draft's history, not the conversation's.
func (s *Store) Delete(owner, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.get(owner, id); err != nil {
		return err
	}
	return s.remove(id)
}

func (s *Store) remove(id string) error {
	for _, ext := range []string{plainExt, sealedExt} {
		if err := os.Remove(s.path(id, ext)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
