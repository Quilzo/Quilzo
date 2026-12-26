// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/meeting"
)

// Meetings, read: the same as `quilzo meeting list` and `meeting show`, and
// the agent interface's meeting_list and meeting_show, asked of the policy
// as the caller on the meetings area.
//
// A caller here is a program, so it is shown a meeting as a program is
// (meeting.Program): who was there and whose answer is missing, and what
// was said and written from it only once the people in it have agreed. It
// is not told which principal each of them is. Proposing the minutes is
// the agent interface's (propose_minute), for a person to accept; answering
// a commitment is the person's own, on the command line or the Meetings
// screen.

func declareMeetingsapi() {
	object := map[string]any{"type": "object"}
	id := param("id", "path", "the meeting's id: sixteen hexadecimal digits", true, str)
	registerRoutes(apiModule{
		module: "meetings",
		routes: []apiRoute{
			{path: "/api/v1/meetings", handle: (*Server).meetingList,
				describe: map[string]map[string]any{"/api/v1/meetings": {"get": op(
					"The meetings brought in", "meetingList", nil, nil,
					map[string]any{"200": answer("Each meeting: its title, when it was held, how many people spoke, "+
						"whether a note-taker may read it and whose answer is missing. Nothing anybody said.", object)})}}},
			{path: "/api/v1/meetings/", handle: (*Server).meetingShow,
				describe: map[string]map[string]any{"/api/v1/meetings/{id}": {"get": op(
					"One meeting, as far as its people have agreed", "meetingShow", []any{id}, nil,
					map[string]any{"200": answer("Who was there and who has agreed; once they have, the transcript's "+
						"spans, the minutes with the words behind each line, and the commitments.", object)}, "404")}}},
		},
	})
}

func (s *Server) meetingsReadable(w http.ResponseWriter, r *http.Request) bool {
	if err := s.may(r, auth.ActView, auth.AreaMeetings); err != nil {
		writeError(w, http.StatusForbidden, Error{Error: "not permitted", Detail: err.Error(),
			Fix: "meetings are in the meetings area, which a role over the site does not reach: ask for a role on " +
				auth.AreaMeetings})
		return false
	}
	return true
}

func (s *Server) meetingList(w http.ResponseWriter, r *http.Request) {
	if !s.meetingsReadable(w, r) {
		return
	}
	all, err := meeting.At(s.Store.Root()).List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, Error{Error: "the meetings could not be read", Detail: err.Error()})
		return
	}
	list := make([]meeting.Summary, 0, len(all))
	for _, m := range all {
		list = append(list, m.Summarise())
	}
	writeJSON(w, http.StatusOK, map[string]any{"meetings": list, "total": len(list)})
}

func (s *Server) meetingShow(w http.ResponseWriter, r *http.Request) {
	if !s.meetingsReadable(w, r) {
		return
	}
	m, err := meeting.At(s.Store.Root()).Get(strings.TrimPrefix(r.URL.Path, "/api/v1/meetings/"))
	if errors.Is(err, meeting.ErrNotFound) {
		writeError(w, http.StatusNotFound, Error{Error: "no meeting has that id", Fix: "GET /api/v1/meetings lists them"})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, Error{Error: "the meeting could not be read", Detail: err.Error()})
		return
	}
	// The retention is the store's setting, which this server does not
	// read; the view leaves the date out rather than guess it.
	writeJSON(w, http.StatusOK, m.View(meeting.Program, 0))
}
