// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/decide"
)

// Re-checks on a screen: what a decider decided alone, put to a person
// afterwards (decide.Recheck). A publisher's, as declaring and evaluating a
// decider are: a re-check shows the state somebody's ask was about, which
// may be anybody's ticket, and one that finds it wrong withdraws deciding
// alone.

// recheckRow is one answer a decider gave alone, as the re-check form asks
// about it: in its question's shape, filled in with what it answered.
type recheckRow struct {
	Q decide.Question
	A decide.Answer
	// Checked are the options it chose, for a choice or a list.
	Checked map[string]bool
}

func (s *Server) handleRechecks(w http.ResponseWriter, r *http.Request, p principal, d decide.Decider, sub string) {
	if s.Deciders.Rechecks == nil || s.Deciders.OpenRecheck == nil || s.Deciders.AnswerRecheck == nil {
		http.NotFound(w, r)
		return
	}
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	back := "/decisions/" + url.PathEscape(d.Name) + "/rechecks"
	data := map[string]any{"Nav": "decisions", "Title": "Re-checks of " + d.Title, "Principal": p, "D": d,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")}
	id, one := strings.CutPrefix(sub, "rechecks/")
	switch {
	case sub == "rechecks":
		rs, err := s.Deciders.Rechecks(d.Name)
		if err != nil {
			data["Error"] = err.Error()
		}
		var waiting, done []decide.Recheck
		for _, rc := range rs {
			if rc.Done() {
				done = append(done, rc)
			} else {
				waiting = append(waiting, rc)
			}
		}
		data["Waiting"], data["Answered"] = waiting, done[:min(len(done), 50)]
		data["Share"] = fmt.Sprintf("%g%%", decide.RecheckShare*100)
		data["Days"] = int(decide.RecheckFor.Hours() / 24)
		if s.Deciders.Standing != nil {
			data["Standing"] = s.Deciders.Standing(d)
		}
		s.render(w, r, "rechecks.html", data)
		return
	case !one || id == "" || strings.Contains(id, "/"):
		http.NotFound(w, r)
		return
	}

	if r.Method == http.MethodPost {
		if p.Limits.ReadOnly {
			http.Error(w, "this session is read-only", http.StatusForbidden)
			return
		}
		right, given := recheckGiven(r, d)
		err := s.Deciders.AnswerRecheck(d.Name, id, p.Name, right, given)
		if err != nil {
			http.Redirect(w, r, back+"/"+url.PathEscape(id)+"?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, back+"?m="+url.QueryEscape("Re-checked. Thank you."), http.StatusSeeOther)
		return
	}
	rc, err := s.Deciders.OpenRecheck(d.Name, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var state bytes.Buffer
	if json.Indent(&state, rc.State, "", "  ") != nil {
		state.Reset()
		state.Write(rc.State)
	}
	var rows []recheckRow
	for _, a := range rc.Answers {
		i := slices.IndexFunc(d.Questions, func(q decide.Question) bool { return q.Name == a.Question })
		if i < 0 {
			continue
		}
		row := recheckRow{Q: d.Questions[i], A: a, Checked: map[string]bool{}}
		for _, v := range append([]string{a.Value}, a.Values...) {
			row.Checked[v] = true
		}
		rows = append(rows, row)
	}
	data["R"], data["State"], data["Rows"] = rc, state.String(), rows
	data["CanAnswer"] = !rc.Done() && !p.Limits.ReadOnly
	s.render(w, r, "recheck.html", data)
}

// recheckGiven is what the form says: right when the person said every
// answer was right, otherwise what they would answer to each question, in
// its shape, a list's options joined as decide.AnswerOf reads them. An
// answer the same as the decider's is not a correction (decide.Agrees).
func recheckGiven(r *http.Request, d decide.Decider) (bool, map[string]string) {
	if err := r.ParseForm(); err != nil {
		return false, nil
	}
	if r.PostForm.Get("verdict") == "right" {
		return true, nil
	}
	given := map[string]string{}
	for _, q := range d.Questions {
		vs := r.PostForm["a."+q.Name]
		if len(vs) == 0 {
			continue
		}
		given[q.Name] = strings.Join(vs, ", ")
	}
	return false, given
}
