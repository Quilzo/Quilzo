// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"

	"github.com/quilzo/quilzo/internal/site"
)

// saveBeside saves a draft that this change made different in the pages named,
// on the version its form was drawn from. What somebody else did to other pages
// since is joined to it: two people at work on two pages are in nobody's way.
// Anything done since to a page named is still refused, as a *site.Conflict,
// for the form shows that page as it was.
//
// pages is the draft as it stands, with the change made in it.
func (s *Server) saveBeside(pages map[string]any, msg, by, base string, named ...string) (string, error) {
	commit, err := site.SaveDraftFrom(s.Store, pages, msg, by, base)
	var moved *site.Conflict
	if !errors.As(err, &moved) || len(moved.Touches(named)) > 0 {
		return commit, err
	}
	commit, _, err = site.MergeDraftFrom(s.Store, pages, msg, by, base)
	var both *site.MergeConflict
	if errors.As(err, &both) {
		return "", moved
	}
	return commit, err
}
