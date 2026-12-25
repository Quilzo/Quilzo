// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package house

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Store is where a site's rules are kept.
type Store struct{ Path string }

type file struct {
	Rules Rules `json:"rules"`
}

// ErrNone is a rule that is not there.
var ErrNone = errors.New("there is no such rule")

// Load is every rule. Rules that cannot be read are an error and not no
// rules: whatever asked does not go ahead without them.
func (s Store) Load() (Rules, error) {
	b, err := atomicfile.Read(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the rules of this site cannot be read, and nothing goes ahead without them: %w", err)
	}
	// A part nobody here knows is a rule that would hold less than it says.
	var f file
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("the rules of this site cannot be read, and nothing goes ahead without them: %w", err)
	}
	for i := range f.Rules {
		if err := f.Rules[i].Check(); err != nil {
			return nil, fmt.Errorf("the rule %s cannot be held to, and nothing goes ahead without it: %w", f.Rules[i].ID, err)
		}
	}
	return f.Rules, nil
}

// Add keeps a rule, in the place of the one with its ID when it has one.
func (s Store) Add(r Rule, by string, now time.Time) (Rule, error) {
	if err := r.Check(); err != nil {
		return Rule{}, err
	}
	r.By, r.At = by, now.UTC().Truncate(time.Second)
	err := atomicfile.Update(s.Path, func(f *file) error {
		if r.ID != "" {
			i := slices.IndexFunc(f.Rules, func(x Rule) bool { return x.ID == r.ID })
			if i < 0 {
				return ErrNone
			}
			f.Rules[i] = r
			return nil
		}
		if len(f.Rules) >= MaxRules {
			return fmt.Errorf("there are %d rules already, and all of them are told every time: put two together, or make a skill of one", len(f.Rules))
		}
		if slices.ContainsFunc(f.Rules, func(x Rule) bool { return strings.EqualFold(x.Words, r.Words) }) {
			return errors.New("that is a rule here already")
		}
		r.ID = newID()
		f.Rules = append(f.Rules, r)
		return nil
	})
	return r, err
}

// Remove takes a rule away.
func (s Store) Remove(id string) (gone Rule, err error) {
	err = atomicfile.Update(s.Path, func(f *file) error {
		i := slices.IndexFunc(f.Rules, func(x Rule) bool { return x.ID == id })
		if i < 0 {
			return ErrNone
		}
		gone = f.Rules[i]
		f.Rules = slices.Delete(f.Rules, i, i+1)
		return nil
	})
	return gone, err
}

func newID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "r" + hex.EncodeToString(b)
}
