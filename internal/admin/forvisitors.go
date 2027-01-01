// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import "github.com/quilzo/quilzo/internal/site"

// What visitors get of the pages one person works on: the same pages without
// what nobody wrote yet (cmd/quilzo/forvisitors.go). Every screen that says
// what is new, what is wrong and what goes out asks about that, and the person
// goes on with pages that have lost nothing.

// theirs is the version visitors get of a version of the draft. One that
// cannot be made is the draft itself, with its questions, which the checks
// refuse and say why.
func (s *Server) theirs(draft string) string {
	if made, err := s.forVisitors(draft); err == nil {
		return made
	}
	return draft
}

func (s *Server) forVisitors(draft string) (string, error) {
	if s.Desk == nil || s.ForVisitors == nil || draft == "" {
		return draft, nil
	}
	return s.ForVisitors(draft)
}

// nothingNew is whether visitors have all there is of the pages.
func (s *Server) nothingNew() bool {
	draft := s.Store.GetRef(site.RefDraft)
	return draft == "" || s.theirs(draft) == s.Store.GetRef(site.RefLive)
}
