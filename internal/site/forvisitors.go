// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"fmt"
	"maps"

	"github.com/quilzo/quilzo/internal/store"
)

// What visitors get of the pages one person works on.
//
// Those pages keep their questions: [[the price of your best-known dish]], the
// whole table it stands in, the sentence nobody has found the words for yet.
// Visitors get them without. Putting them online early used to take the
// questions out of the person's own pages too, and the next day there was
// nothing left to go on with. So the two are two versions, and the second one
// says which it was made from.

// MadeFromKey is the note in a version for visitors that names the version it
// was made from.
const MadeFromKey = "made_from"

// ForVisitors writes down what visitors get of a version: pages, and notes
// beside them. It moves nothing, and the same pages of the same version with
// the same notes are the same version, so asking twice whether anything is new
// gives one answer.
func ForVisitors(s *store.Store, from string, pages map[string]any, notes map[string]string) (string, error) {
	made, err := s.GetCommit(from)
	if err != nil {
		return "", err
	}
	tree, err := buildTreeKeepingRecords(s, pages, from)
	if err != nil {
		return "", err
	}
	meta := maps.Clone(notes)
	if meta == nil {
		meta = map[string]string{}
	}
	meta[MadeFromKey] = from
	return s.PutCommit(store.Commit{Tree: tree, Parents: []string{from}, Message: "what visitors get",
		Author: made.Author, At: made.At, Meta: meta})
}

// MadeFrom is the version somebody worked on that a version for visitors was
// made from, and any other version itself.
func MadeFrom(s *store.Store, commit string) string {
	if commit == "" {
		return ""
	}
	if c, err := s.GetCommit(commit); err == nil && c.Meta[MadeFromKey] != "" {
		return c.Meta[MadeFromKey]
	}
	return commit
}

// Note is what was noted beside a version under a key, "" for nothing.
func Note(s *store.Store, commit, key string) (string, error) {
	if commit == "" {
		return "", nil
	}
	c, err := s.GetCommit(commit)
	if err != nil {
		return "", fmt.Errorf("what was noted beside a version cannot be read: %w", err)
	}
	return c.Meta[key], nil
}
