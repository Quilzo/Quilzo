// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/meeting"
)

const meetingVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\n<v Ada Byron>We ship the importer on Friday.\n\n" +
	"00:00:05.000 --> 00:00:09.000\n<v Grace Hopper>I will write the migration by Thursday.\n"

func withMeeting(t *testing.T, s *Server) *meeting.Meeting {
	t.Helper()
	_, spans, err := meeting.Parse("standup.vtt", []byte(meetingVTT))
	if err != nil {
		t.Fatal(err)
	}
	m, err := meeting.New("Standup", time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC), meeting.Workplace, nil, "vtt",
		spans, "olu", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := meeting.At(s.Store.Root()).Add(m); err != nil {
		t.Fatal(err)
	}
	return m
}

// keeperOfMinutes is a token for somebody granted a role on the meetings
// area, which a role over the site does not reach.
func keeperOfMinutes(t *testing.T, s *Server) string {
	t.Helper()
	if err := s.Policy.Grant(auth.Binding{Principal: "mo", Role: auth.RoleReader, Resource: auth.AreaMeetings}); err != nil &&
		!strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	tok, _, err := s.Tokens.Issue("m", "mo", auth.RoleReader, auth.AreaMeetings, time.Hour, auth.RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func init() {
	moduleExamples["/api/v1/meetings"] = func(t *testing.T, s *Server) (string, string) {
		withMeeting(t, s)
		return "/api/v1/meetings", keeperOfMinutes(t, s)
	}
	moduleExamples["/api/v1/meetings/{id}"] = func(t *testing.T, s *Server) (string, string) {
		return "/api/v1/meetings/" + withMeeting(t, s).ID, keeperOfMinutes(t, s)
	}
}

// A program reads a meeting as far as the people in it have agreed: before
// they have, who was there and whose answer is missing, and nothing said;
// after, the spans. It is never told who each person is here.
func TestTheAPIShowsAMeetingAsFarAsItsPeopleAgreed(t *testing.T) {
	s, siteReader, _ := setup(t)
	m := withMeeting(t, s)
	tok := keeperOfMinutes(t, s)
	get := func() meeting.View {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/meetings/"+m.ID, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var v meeting.View
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := get()
	if v.MayRead || len(v.Spans) != 0 || v.Withheld == "" || len(v.Missing) != 2 {
		t.Fatalf("before anybody agreed, a program was shown %+v", v)
	}
	store := meeting.At(s.Store.Root())
	if err := store.Change(m.ID, func(m *meeting.Meeting) error {
		for _, n := range m.Names() {
			if err := m.Answer(n, "texas", true, "mo", time.Now()); err != nil {
				return err
			}
		}
		return m.Link("Grace Hopper", "grace")
	}); err != nil {
		t.Fatal(err)
	}
	v = get()
	if !v.MayRead || len(v.Spans) != 2 || v.Withheld != "" {
		t.Fatalf("after everybody agreed, a program was shown %+v", v)
	}
	for _, p := range v.People {
		if p.Is != "" {
			t.Errorf("a program was told %s is %s here", p.Name, p.Is)
		}
	}
	// And a role over the whole site does not reach it.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/meetings", nil)
	req.Header.Set("Authorization", "Bearer "+siteReader)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("a reader of the whole site read the meetings: %d %s", rec.Code, rec.Body)
	}
}
