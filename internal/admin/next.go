// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/whatnext"
)

// NextHooks is the one thing most worth doing this week, on Today.
type NextHooks struct {
	Now func() (whatnext.Now, error)
	Not func(id string, by Actor) error
}

// nextFor is this week's for somebody who could do it, nil for anybody else.
func (s *Server) nextFor(p principal) *whatnext.Now {
	if s.Next == nil || !s.mayUse(p, auth.ActEditDraft, "/") {
		return nil
	}
	n, err := s.Next.Now()
	// Today is not stopped by it: the screens it reads say what is wrong
	// with them.
	if err != nil {
		return nil
	}
	return &n
}

// handleTodayNot leaves this week's suggestion out for three months.
func (s *Server) handleTodayNot(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	if s.Next == nil {
		http.NotFound(w, r)
		return
	}
	m := "Left out for three months."
	if err := s.Next.Not(r.PostFormValue("id"), p.actor()); err != nil {
		m = asNotice(err.Error())
	}
	http.Redirect(w, r, "/today?m="+url.QueryEscape(m), http.StatusSeeOther)
}
