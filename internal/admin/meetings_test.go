// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/meeting"
)

const standupVTT = "WEBVTT\n\n" +
	"00:00:01.000 --> 00:00:04.000\n<v Ada Byron>We ship the importer on Friday.\n\n" +
	"00:00:05.000 --> 00:00:09.000\n<v Grace Hopper>I will write the migration by Thursday.\n"

// withStandup is a meeting everybody agreed to, with Grace linked and an
// action of hers in the minutes.
func withStandup(t *testing.T, srv *Server) string {
	t.Helper()
	_, spans, err := meeting.Parse("standup.vtt", []byte(standupVTT))
	if err != nil {
		t.Fatal(err)
	}
	m, err := meeting.New("Standup", time.Now(), meeting.Workplace, nil, "vtt", spans, "editor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.Names() {
		if err := m.Answer(n, "texas", true, "editor", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Link("Grace Hopper", "grace"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write(meeting.Draft{Kind: meeting.Action, Text: "Write the migration", Owner: "Grace Hopper",
		Due: "Thursday", Anchors: []int{1}}, "agent:notes", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := meeting.At(srv.Store.Root()).Add(m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func meetingSession(t *testing.T, srv *Server, who string, role auth.Role, on string) string {
	t.Helper()
	if err := srv.Policy.Grant(auth.Binding{Principal: who, Role: role, Resource: on}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := srv.Tokens.IssueSession(who, who, role, on, time.Hour, role, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func postMeeting(t *testing.T, srv *Server, token, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestTheMeetingsScreens(t *testing.T) {
	srv, editor := setup(t)
	id := withStandup(t, srv)

	for _, path := range []string{"/meetings", "/meetings/item/" + id, "/meetings/import"} {
		w := get(t, srv, path, editor)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		accessible(t, path, w.Body.String())
	}
	page := get(t, srv, "/meetings/item/"+id, editor).Body.String()
	for _, want := range []string{"We ship the importer on Friday.", "Write the migration", "Waiting for its owner",
		"written by agent:notes", "grace", "Record the answer"} {
		if !strings.Contains(page, want) {
			t.Errorf("the meeting's page does not say %q", want)
		}
	}
	// The administrator keeps the minutes and does not answer for Grace.
	if strings.Contains(page, "I will do it") {
		t.Error("the administrator is offered Grace's answer")
	}
	if w := postMeeting(t, srv, editor, "/meetings/answer", url.Values{"id": {id}, "n": {"1"}, "answer": {"confirm"}}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "Grace Hopper&#39;s to answer") {
		t.Errorf("the administrator answered for Grace: %d %s", w.Code, w.Body)
	}

	// Grace holds no role on the meetings area: she sees her commitment
	// and the words it came from, and none of the rest.
	grace := meetingSession(t, srv, "grace", auth.RoleReader, "/")
	if w := get(t, srv, "/approvals", grace); !strings.Contains(w.Body.String(), "/meetings/item/"+id+"#c-1") {
		t.Errorf("Grace's approvals do not link her commitment: %d", w.Code)
	}
	w := get(t, srv, "/meetings/item/"+id, grace)
	mine := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(mine, "Write the migration") || !strings.Contains(mine, "I will do it") ||
		strings.Contains(mine, "importer") || strings.Contains(mine, "Record the answer") {
		t.Fatalf("Grace's view of the meeting: %d\n%s", w.Code, mine)
	}
	accessible(t, "/meetings/item/ (owner)", mine)
	if w := get(t, srv, "/meetings", grace); w.Code != http.StatusForbidden {
		t.Errorf("Grace listed the meetings: %d", w.Code)
	}
	if w := postMeeting(t, srv, grace, "/meetings/answer", url.Values{"id": {id}, "n": {"1"}, "answer": {"confirm"},
		"note": {"on it"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Grace's answer: %d %s", w.Code, w.Body)
	}
	m, err := meeting.At(srv.Store.Root()).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Commitment(1); c.State != meeting.Confirmed || c.By != "grace" || c.Note != "on it" {
		t.Errorf("the commitment is %+v", c)
	}

	// Somebody owed nothing in it is refused the page, as for a meeting
	// that does not exist.
	sam := meetingSession(t, srv, "sam", auth.RoleReader, "/")
	if a, b := get(t, srv, "/meetings/item/"+id, sam), get(t, srv, "/meetings/item/0000000000000000", sam); a.Code != http.StatusForbidden || b.Code != a.Code {
		t.Errorf("sam: %d for the meeting, %d for none", a.Code, b.Code)
	}

	// Taking Ada's words out.
	if w := postMeeting(t, srv, editor, "/meetings/erase", url.Values{"id": {id}, "name": {"Ada Byron"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("erase: %d %s", w.Code, w.Body)
	}
	if page := get(t, srv, "/meetings/item/"+id, editor).Body.String(); strings.Contains(page, "importer") ||
		!strings.Contains(page, "their words were taken out") {
		t.Error("Ada's words are still shown")
	}
	if w := postMeeting(t, srv, editor, "/meetings/remove", url.Values{"id": {id}}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove: %d", w.Code)
	}
	if _, err := meeting.At(srv.Store.Root()).Get(id); err != meeting.ErrNotFound {
		t.Errorf("the meeting is still there: %v", err)
	}
}

// A transcript brought in from the screen, and one that does not say who
// spoke refused beside its field.
func TestATranscriptIsBroughtInFromTheScreen(t *testing.T) {
	srv, editor := setup(t)
	upload := func(body string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"title": "Planning", "setting": "workplace", "held": "2026-12-03T15:00"} {
			_ = mw.WriteField(k, v)
		}
		for _, d := range []string{"summarise", "actions"} {
			_ = mw.WriteField("does", d)
		}
		fw, _ := mw.CreateFormFile("file", "planning.vtt")
		_, _ = fw.Write([]byte(body))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/meetings/import", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+editor)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}
	w := upload(standupVTT)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/meetings/item/") {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	all, err := meeting.At(srv.Store.Root()).List()
	if err != nil || len(all) != 1 || all[0].Can(meeting.Decisions) || !all[0].Can(meeting.Actions) {
		t.Fatalf("imported: %+v %v", all, err)
	}
	w = upload("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nNobody said who I am.\n")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "does not say who is speaking") {
		t.Errorf("a transcript with no speakers: %d", w.Code)
	}
	accessible(t, "/meetings/import (refused)", w.Body.String())
}

// What a note-taker proposed waits on the keeper's Approvals, is marked on
// the meeting's page, and is accepted or struck there.
func TestProposedMinutesAreAcceptedOrStruckFromTheScreen(t *testing.T) {
	srv, editor := setup(t)
	_, spans, err := meeting.Parse("standup.vtt", []byte(standupVTT))
	if err != nil {
		t.Fatal(err)
	}
	m, err := meeting.New("Standup", time.Now(), meeting.Workplace, nil, "vtt", spans, "editor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []meeting.Draft{{Kind: meeting.Decision, Text: "Ship on Friday", Anchors: []int{0}},
		{Kind: meeting.Point, Text: "Something nobody said", Anchors: []int{0}}} {
		if _, err := m.Propose(d, "agent:notes", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := meeting.At(srv.Store.Root()).Add(m); err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/approvals", editor); !strings.Contains(w.Body.String(), "Accept or strike the minutes proposed for") {
		t.Errorf("the keeper's approvals do not list the proposed minutes: %d", w.Code)
	}
	page := get(t, srv, "/meetings/item/"+m.ID, editor).Body.String()
	if !strings.Contains(page, "proposed, not accepted") || !strings.Contains(page, "Strike line 2") {
		t.Fatalf("the page does not mark the proposals:\n%s", page)
	}
	accessible(t, "/meetings/item/ (proposed)", page)
	if w := postMeeting(t, srv, editor, "/meetings/strike", url.Values{"id": {m.ID}, "line": {"2"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("strike: %d %s", w.Code, w.Body)
	}
	if w := postMeeting(t, srv, editor, "/meetings/accept", url.Values{"id": {m.ID}}); w.Code != http.StatusSeeOther {
		t.Fatalf("accept: %d %s", w.Code, w.Body)
	}
	got, err := meeting.At(srv.Store.Root()).Get(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 1 || got.Lines[0].Draft || got.Lines[0].AcceptedBy != "editor" || got.Drafts() != 0 {
		t.Errorf("the minutes: %+v", got.Lines)
	}
	if w := get(t, srv, "/approvals", editor); strings.Contains(w.Body.String(), "Accept or strike the minutes proposed for") {
		t.Error("accepted minutes still wait")
	}
}

// Grace hands a commitment she confirmed to an agent she may run, from her
// own view of the meeting, and reads the run it made; the form is offered
// to nobody else, and only for agents she may run.
func TestACommitmentIsHandedToAnAgentFromTheScreen(t *testing.T) {
	srv, editor := setup(t)
	id := withStandup(t, srv)
	if err := meeting.At(srv.Store.Root()).Change(id, func(m *meeting.Meeting) error {
		return m.AnswerCommitment(1, "grace", true, "", time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	const run = "run-20261203-0000e001"
	var handed []string
	srv.Agents = &Agents{
		Load: func() (map[string]agent.Manifest, error) {
			return map[string]agent.Manifest{"builder": {Name: "builder"}, "poster": {Name: "poster"}}, nil
		},
		Errand: func(mid string, n int, name string, by Actor) (string, error) {
			handed = append(handed, fmt.Sprintf("%s/%d %s by %s", mid, n, name, by.Name))
			return run, nil
		},
		RunGet: func(rid string) (agent.Record, error) {
			if rid != run {
				return agent.Record{}, fmt.Errorf("no run %s", rid)
			}
			return agent.Record{ID: run, Agent: "builder", By: "grace", Errand: id + "/1", Started: time.Now()}, nil
		},
		MayApprove: func(agent.Record, Actor) bool { return false },
	}
	// An author may run agents; a reader of the site may not, and is
	// offered none.
	reader := meetingSession(t, srv, "grace", auth.RoleReader, "/")
	if page := get(t, srv, "/meetings/item/"+id, reader).Body.String(); strings.Contains(page, "Hand it to an agent") {
		t.Error("a session that may run no agent is offered one")
	}
	grace := meetingSession(t, srv, "grace", auth.RoleAuthor, "/")

	page := get(t, srv, "/meetings/item/"+id, grace).Body.String()
	if !strings.Contains(page, "Hand it to an agent") || !strings.Contains(page, "<option>builder</option>") {
		t.Fatalf("grace's page offers:\n%s", page)
	}
	accessible(t, "/meetings/item/ (hand)", page)
	if strings.Contains(get(t, srv, "/meetings/item/"+id, editor).Body.String(), "Hand it to an agent") {
		t.Error("the administrator is offered grace's commitment to hand on")
	}
	w := postMeeting(t, srv, grace, "/meetings/hand", url.Values{"id": {id}, "n": {"1"}, "agent": {"builder"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/agents/run/"+run {
		t.Fatalf("hand: %d %s %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if len(handed) != 1 || handed[0] != id+"/1 builder by grace" {
		t.Errorf("handed %v", handed)
	}
	if w := get(t, srv, "/agents/run/"+run, grace); w.Code != http.StatusOK {
		t.Errorf("grace cannot read the run she started: %d", w.Code)
	}
	sam := meetingSession(t, srv, "sam", auth.RoleAuthor, "/")
	if w := get(t, srv, "/agents/run/"+run, sam); w.Code == http.StatusOK {
		t.Error("somebody else read grace's errand")
	}
}
