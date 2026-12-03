// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/meeting"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// The Meetings screens: every meeting brought in and whether a note-taker
// may read it; one meeting, with who was there and who has agreed, the
// minutes with the words behind each line, and the commitments; bringing a
// transcript in; and the answers, links, lines, erasures and deletions a
// keeper of the minutes makes. The same as `quilzo meeting`, registered
// from this file (modules.go), with the rules in internal/meeting.
//
// One page is not a keeper's: a person the minutes say agreed to do
// something opens the meeting from their Approvals list to answer, and
// holds no role on the meetings area for it. They are shown what they
// agreed to and the words it came from, and nothing else of the meeting.

func init() {
	registerScreens(screens{
		module: "meetings",
		routes: []screenRoute{
			{path: "/meetings", handle: (*Server).handleMeetings},
			{path: "/meetings/item/", handle: (*Server).handleMeeting},
			{path: "/meetings/import", handle: (*Server).handleMeetingImport},
			{path: "/meetings/consent", handle: (*Server).handleMeetingConsent},
			{path: "/meetings/who", handle: (*Server).handleMeetingWho},
			{path: "/meetings/write", handle: (*Server).handleMeetingWrite},
			{path: "/meetings/accept", handle: (*Server).handleMeetingAccept},
			{path: "/meetings/strike", handle: (*Server).handleMeetingStrike},
			{path: "/meetings/answer", handle: (*Server).handleMeetingAnswer},
			{path: "/meetings/hand", handle: (*Server).handleMeetingHand},
			{path: "/meetings/erase", handle: (*Server).handleMeetingErase},
			{path: "/meetings/remove", handle: (*Server).handleMeetingRemove},
		},
		nav: []navEntry{{
			destination: destination{Key: "meetings", Label: "Meetings", Path: "/meetings", Group: "Content",
				Doc: "agents", Needs: auth.ActView},
			icon: "groups", area: auth.AreaMeetings,
			also: []string{"minutes", "transcripts", "note-taker", "scribe", "teams", "zoom", "google meet", "action items",
				"commitments", "consent", "calls"},
		}},
	})
}

var (
	mayReadBadge    = seckit.MustBadge(seckit.Good, "A note-taker may read it")
	waitingBadge    = seckit.MustBadge(seckit.Warn, "Waiting for agreement")
	proposedBadge   = seckit.MustBadge(seckit.Warn, "Waiting for its owner")
	unacceptedBadge = seckit.MustBadge(seckit.Neutral, "Not accepted yet")
	unlinkedBadge   = seckit.MustBadge(seckit.Neutral, "Waiting for nobody yet")
	confirmBadge    = seckit.MustBadge(seckit.Good, "Confirmed")
	declineBadge    = seckit.MustBadge(seckit.Neutral, "Declined")
	orphanBadge     = seckit.MustBadge(seckit.Bad, "Its words were taken out")
)

func (s *Server) meetings() meeting.Store { return meeting.At(s.Store.Root()) }

// meetingKeep is how long a meeting is kept, by the setting meeting.keep;
// zero when the settings cannot be read, which shows no date rather than a
// wrong one.
func (s *Server) meetingKeep() time.Duration {
	if s.Settings == nil || s.Settings.Load == nil {
		return 0
	}
	cfg, err := s.Settings.Load()
	if err != nil {
		return 0
	}
	return cfg.Dur("meeting.keep")
}

// meetingsReady is the session, when it may act on the meetings area.
func (s *Server) meetingsReady(w http.ResponseWriter, r *http.Request, act auth.Action) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return p, false
	}
	return p, s.can(w, r, p, act, auth.AreaMeetings)
}

// meetingPost is the session for a change to a meeting made with POST.
func (s *Server) meetingPost(w http.ResponseWriter, r *http.Request, act auth.Action) (principal, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "a meeting is changed with POST", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if act == "" {
		return s.requireAuth(w, r)
	}
	return s.meetingsReady(w, r, act)
}

func (s *Server) meetingProblem(w http.ResponseWriter, r *http.Request, p principal, status int, heading string, err error) {
	if errors.Is(err, meeting.ErrNotFound) {
		status, heading = http.StatusNotFound, "There is no such meeting"
	}
	s.render(w, r, "message.html", map[string]any{"Status": status, "Title": "Meetings", "Principal": p,
		"Heading": heading, "Body": err.Error()})
}

// meetingBack goes back to a meeting's page, saying what happened.
func meetingBack(w http.ResponseWriter, r *http.Request, id, said string) {
	http.Redirect(w, r, "/meetings/item/"+id+"?said="+said, http.StatusSeeOther)
}

// meetingSaid is what a redirect back says, from a fixed list: the query
// is anybody's to write.
func meetingSaid(said string) string {
	return map[string]string{
		"imported":  "The transcript is in. Tell the people in it what the note-taker will do, and record their answers.",
		"answered":  "The answer is recorded.",
		"linked":    "Who they are here is recorded; what they agree to now waits for them.",
		"written":   "The line is written.",
		"accepted":  "Accepted into the minutes. An action in them now waits for its owner.",
		"struck":    "The proposed line is struck.",
		"confirmed": "You confirmed it.",
		"declined":  "You declined it.",
		"erased":    "Their words are out of the transcript, and the lines that rested only on them are withdrawn.",
		"removed":   "The meeting is deleted.",
	}[said]
}

func (s *Server) handleMeetings(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/meetings" {
		http.NotFound(w, r)
		return
	}
	p, ok := s.meetingsReady(w, r, auth.ActView)
	if !ok {
		return
	}
	all, err := s.meetings().List()
	if err != nil {
		s.meetingProblem(w, r, p, http.StatusServiceUnavailable, "The meetings could not be read", err)
		return
	}
	var rows []seckit.Row
	for _, m := range all {
		sum := m.Summarise()
		state := seckit.BadgeCell(mayReadBadge)
		if !sum.MayRead {
			state = seckit.BadgeCell(waitingBadge)
		}
		lines := strconv.Itoa(sum.Lines)
		if sum.Drafts > 0 {
			lines += fmt.Sprintf(", %d not accepted yet", sum.Drafts)
		}
		rows = append(rows, seckit.Row{Head: seckit.LinkCell("/meetings/item/"+m.ID, m.Title),
			Cells: []seckit.Cell{seckit.TimeCell(m.Held), state, seckit.TextCell(strconv.Itoa(sum.People)),
				seckit.TextCell(lines), seckit.TextCell(strconv.Itoa(sum.Proposed))}})
	}
	table, err := seckit.NewTable(fmt.Sprintf("Meetings, %d in all", len(all)),
		[]string{"Meeting", "Held", "Note-taker", "People", "Lines of minutes", "Commitments waiting"}, rows)
	if err != nil {
		s.meetingProblem(w, r, p, http.StatusInternalServerError, "The meetings could not be shown", err)
		return
	}
	data := map[string]any{"Title": "Meetings", "Nav": "meetings", "Principal": p,
		"Header": seckit.Header{Title: "Meetings", Lead: "Meetings held in Teams, Zoom, Meet or anywhere else, brought in " +
			"as transcripts. A note-taker reads one only once everybody the law asks has agreed; every line of the " +
			"minutes names the words it came from; and what somebody agreed to do waits for them to confirm it."},
		"Table": table, "CanAdd": s.allows(p, auth.ActEditDraft, auth.AreaMeetings), "KeepText": keepText(s.meetingKeep()),
		"Said": meetingSaid(r.URL.Query().Get("said"))}
	if len(all) == 0 {
		data["Empty"] = seckit.Empty{Title: "No meeting has been brought in",
			Body: "Bring in the transcript Teams, Zoom or Meet exported (WebVTT, SubRip or text), or a speech " +
				"service's JSON.", Href: "/meetings/import", Action: "Bring in a transcript"}
	}
	s.render(w, r, "meetings.html", data)
}

func (s *Server) handleMeeting(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/meetings/item/")
	keeper := s.allows(p, auth.ActView, auth.AreaMeetings)
	m, err := s.meetings().Get(id)
	if err != nil {
		// Somebody with no role here is told what they would be told of a
		// meeting that exists, so the page says nothing of which do.
		if !keeper {
			s.can(w, r, p, auth.ActView, auth.AreaMeetings)
			return
		}
		s.meetingProblem(w, r, p, http.StatusServiceUnavailable, "The meeting could not be read", err)
		return
	}
	v := m.View(meeting.Keeper, s.meetingKeep())
	mine := ownedBy(v, p.Name)
	if !keeper {
		// Somebody owed a commitment in it, and nobody else.
		if len(mine) == 0 {
			s.can(w, r, p, auth.ActView, auth.AreaMeetings)
			return
		}
		v = meeting.View{ID: v.ID, Title: v.Title, Held: v.Held, Commitments: mine}
	}
	var badges []seckit.Badge
	answerable, handable := map[int]bool{}, map[int]bool{}
	for _, c := range v.Commitments {
		badges = append(badges, commitmentBadge(c))
		mine := c.Owes != "" && auth.SamePerson(c.Owes, p.Name)
		answerable[c.N] = c.State == meeting.Proposed && mine
		handable[c.N] = c.State == meeting.Confirmed && mine
	}
	runnable := s.runnableAgents(p)
	if len(runnable) == 0 {
		handable = map[int]bool{}
	}
	edit := keeper && s.allows(p, auth.ActEditDraft, auth.AreaMeetings)
	s.render(w, r, "meeting.html", map[string]any{"Title": m.Title, "Nav": "meetings", "Principal": p,
		"Header": seckit.Header{Title: m.Title, Lead: "Held " + m.Held.Format("2 January 2006, 15:04 MST") + "."},
		"Said":   meetingSaid(r.URL.Query().Get("said")), "View": v, "Keeper": keeper, "CanEdit": edit,
		"Mine": mine, "Answerable": answerable, "Handable": handable, "Runnable": runnable, "Drafts": m.Drafts(), "Badges": badges, "ReadBadge": map[bool]seckit.Badge{true: mayReadBadge, false: waitingBadge}[v.MayRead],
		"Places": meeting.Places, "Kinds": meeting.Kinds, "Notice": m.Notice(""), "ReadOnly": p.Limits.ReadOnly})
}

// runnableAgents are the agents this person may run, by name, to hand a
// commitment of theirs to: none when this host runs no agents for
// meetings.
func (s *Server) runnableAgents(p principal) []string {
	if s.Agents == nil || s.Agents.Errand == nil || s.Agents.Load == nil || p.Limits.ReadOnly {
		return nil
	}
	declared, err := s.Agents.Load()
	if err != nil {
		return nil
	}
	var out []string
	for name := range declared {
		if s.allows(p, auth.ActRunAgents, auth.AgentResource(name)) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// ownedBy is the commitments in a view waiting for, or answered by, the
// principal name.
func ownedBy(v meeting.View, name string) []meeting.CommitmentView {
	var out []meeting.CommitmentView
	for _, c := range v.Commitments {
		if (c.Owes != "" && auth.SamePerson(c.Owes, name)) || (c.By != "" && auth.SamePerson(c.By, name)) {
			out = append(out, c)
		}
	}
	return out
}

// commitmentBadge is how a commitment stands, in a word. One still to be
// answered waits for its owner only once its line is accepted and somebody
// has said who its owner is here.
func commitmentBadge(c meeting.CommitmentView) seckit.Badge {
	switch c.State {
	case meeting.Confirmed:
		return confirmBadge
	case meeting.Declined:
		return declineBadge
	case meeting.Orphaned:
		return orphanBadge
	}
	switch {
	case c.Held:
		return unacceptedBadge
	case !c.Waits:
		return unlinkedBadge
	}
	return proposedBadge
}

// meetingForm is what the import form was given, kept to show it again.
type meetingForm struct {
	Title, Setting, Held string
	Does                 []string
}

func (s *Server) meetingImportData(p principal, f meetingForm, problems []seckit.Problem) map[string]any {
	by := map[string]seckit.Problem{}
	for _, pr := range problems {
		by[pr.Field] = pr
	}
	does := map[string]bool{}
	for _, d := range f.Does {
		does[d] = true
	}
	return map[string]any{"Title": "Bring in a transcript", "Nav": "meetings", "Principal": p,
		"Header": seckit.Header{Title: "Bring in a transcript", Lead: "The transcript the meeting's own tool exported. " +
			"Nobody's words are read by a note-taker until they have agreed."},
		"Form": f, "Does": does, "Offered": meeting.Offered, "Settings": meeting.Settings,
		"Problems": problems, "ByField": by, "Max": meeting.MaxTranscript >> 20}
}

func (s *Server) handleMeetingImport(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingsReady(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		s.render(w, r, "meeting_import.html", s.meetingImportData(p, meetingForm{Setting: string(meeting.Workplace),
			Does: []string{"summarise", "decisions", "actions"}}, nil))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, meeting.MaxTranscript+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.render(w, r, "meeting_import.html", s.meetingImportData(p, meetingForm{}, []seckit.Problem{{Field: "meeting-file",
			Label: "The transcript", Message: fmt.Sprintf("the upload could not be read; the most read is %d MB", meeting.MaxTranscript>>20)}}))
		return
	}
	f := meetingForm{Title: strings.TrimSpace(r.FormValue("title")), Setting: r.FormValue("setting"),
		Held: strings.TrimSpace(r.FormValue("held")), Does: r.Form["does"]}
	var problems []seckit.Problem
	bad := func(field, label, msg string) {
		problems = append(problems, seckit.Problem{Field: field, Label: label, Message: msg})
	}
	if f.Title == "" {
		bad("meeting-title", "Its title", "the title the minutes and every commitment are called by")
	}
	if !meeting.Setting(f.Setting).Known() {
		bad("meeting-setting-workplace", "Where it was held", "choose where it was held, which decides what is lawful")
	}
	now := time.Now().UTC()
	held := now
	if f.Held != "" {
		t, err := time.ParseInLocation("2006-01-02T15:04", f.Held, time.UTC)
		if err != nil {
			bad("meeting-held", "When it was held", "a date and time, such as 2026-12-03T15:00")
		}
		held = t
	}
	if len(f.Does) == 0 {
		bad("meeting-does-summarise", "What the note-taker does", "choose at least one thing for it to do")
	}
	var name string
	var body []byte
	if file, hdr, err := r.FormFile("file"); err == nil {
		name = hdr.Filename
		body, err = io.ReadAll(io.LimitReader(file, meeting.MaxTranscript+1))
		file.Close()
		if err != nil || len(body) == 0 {
			bad("meeting-file", "The transcript", "the file could not be read, or is empty")
		}
	} else {
		bad("meeting-file", "The transcript", "choose the transcript to bring in")
	}
	var spans []meeting.Span
	var format string
	if len(problems) == 0 {
		var err error
		if format, spans, err = meeting.Parse(name, body); err != nil {
			bad("meeting-file", "The transcript", err.Error())
		}
	}
	var does []meeting.Faculty
	for _, d := range f.Does {
		does = append(does, meeting.Faculty(d))
	}
	var m *meeting.Meeting
	if len(problems) == 0 {
		var err error
		if m, err = meeting.New(f.Title, held, meeting.Setting(f.Setting), does, format, spans, p.Name, now); err != nil {
			bad("meeting-does-summarise", "What the note-taker does", err.Error())
		}
	}
	if len(problems) == 0 {
		if err := s.meetings().Add(m); err != nil {
			bad("meeting-file", "The transcript", "it could not be kept: "+err.Error())
		}
	}
	if len(problems) > 0 {
		s.render(w, r, "meeting_import.html", s.meetingImportData(p, f, problems))
		return
	}
	s.audit("meeting.imported", auth.AreaMeetings+"/"+m.ID, map[string]string{"by": p.Name, "meeting": m.ID,
		"format": format, "spans": strconv.Itoa(len(m.Spans)), "people": strconv.Itoa(len(m.People))})
	meetingBack(w, r, m.ID, "imported")
}

// changeMeeting makes one change to a meeting, records it and goes back
// to its page; a change refused is shown with why.
func (s *Server) changeMeeting(w http.ResponseWriter, r *http.Request, p principal, action, said string,
	change func(*meeting.Meeting) (map[string]string, error)) {
	id := r.FormValue("id")
	var detail map[string]string
	err := s.meetings().Change(id, func(m *meeting.Meeting) error {
		var err error
		detail, err = change(m)
		return err
	})
	if err != nil {
		s.meetingProblem(w, r, p, http.StatusUnprocessableEntity, "That was not done", err)
		return
	}
	if detail == nil {
		detail = map[string]string{}
	}
	detail["by"], detail["meeting"] = p.Name, id
	s.audit(action, auth.AreaMeetings+"/"+id, detail)
	meetingBack(w, r, id, said)
}

func (s *Server) handleMeetingConsent(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	given := r.FormValue("answer") == "yes"
	if a := r.FormValue("answer"); a != "yes" && a != "no" {
		http.Error(w, "the answer is yes or no", http.StatusUnprocessableEntity)
		return
	}
	s.changeMeeting(w, r, p, "meeting.consent", "answered", func(m *meeting.Meeting) (map[string]string, error) {
		return map[string]string{"answer": map[bool]string{true: "agreed", false: "refused"}[given]},
			m.Answer(r.FormValue("name"), r.FormValue("where"), given, p.Name, time.Now())
	})
}

func (s *Server) handleMeetingWho(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	principal := strings.TrimSpace(r.FormValue("principal"))
	s.changeMeeting(w, r, p, "meeting.linked", "linked", func(m *meeting.Meeting) (map[string]string, error) {
		return map[string]string{"linked": strconv.FormatBool(principal != "")}, m.Link(r.FormValue("name"), principal)
	})
}

func (s *Server) handleMeetingWrite(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	var anchors []int
	for _, f := range strings.Split(r.FormValue("from"), ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil {
			s.meetingProblem(w, r, p, http.StatusUnprocessableEntity, "That was not written",
				fmt.Errorf("%q is not a span's number; the spans are written as 3, 4, 7", f))
			return
		}
		anchors = append(anchors, n)
	}
	d := meeting.Draft{Kind: meeting.Kind(r.FormValue("kind")), Text: r.FormValue("text"),
		Owner: strings.TrimSpace(r.FormValue("owner")), Due: strings.TrimSpace(r.FormValue("due")), Anchors: anchors}
	s.changeMeeting(w, r, p, "meeting.line", "written", func(m *meeting.Meeting) (map[string]string, error) {
		c, err := m.Write(d, p.Name, time.Now())
		detail := map[string]string{"kind": string(d.Kind)}
		if err == nil {
			detail["line"] = strconv.Itoa(m.Lines[len(m.Lines)-1].N)
		}
		if c != nil {
			detail["commitment"] = strconv.Itoa(c.N)
		}
		return detail, err
	})
}

// handleMeetingAccept accepts what a note-taker proposed into the minutes:
// every proposed line, or the one named.
func (s *Server) handleMeetingAccept(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	var which []int
	if l := r.FormValue("line"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil {
			http.Error(w, "which line?", http.StatusUnprocessableEntity)
			return
		}
		which = []int{n}
	}
	s.changeMeeting(w, r, p, "meeting.accepted", "accepted", func(m *meeting.Meeting) (map[string]string, error) {
		n, err := m.Accept(which, p.Name, time.Now())
		return map[string]string{"lines": strconv.Itoa(n)}, err
	})
}

func (s *Server) handleMeetingStrike(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.FormValue("line"))
	if err != nil {
		http.Error(w, "which line?", http.StatusUnprocessableEntity)
		return
	}
	s.changeMeeting(w, r, p, "meeting.struck", "struck", func(m *meeting.Meeting) (map[string]string, error) {
		return map[string]string{"line": strconv.Itoa(n)}, m.Strike(n)
	})
}

// handleMeetingAnswer is somebody answering a commitment the minutes say
// they made. It asks no role: the meeting refuses anybody but the
// principal its owner was said to be (meeting.Meeting.AnswerCommitment).
func (s *Server) handleMeetingAnswer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, "")
	if !ok {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this session was issued read-only, and an answer changes the minutes", http.StatusForbidden)
		return
	}
	n, err := strconv.Atoi(r.FormValue("n"))
	if err != nil {
		http.Error(w, "which commitment?", http.StatusUnprocessableEntity)
		return
	}
	confirm := r.FormValue("answer") == "confirm"
	if a := r.FormValue("answer"); a != "confirm" && a != "decline" {
		http.Error(w, "the answer is confirm or decline", http.StatusUnprocessableEntity)
		return
	}
	action, said := "meeting.declined", "declined"
	if confirm {
		action, said = "meeting.confirmed", "confirmed"
	}
	s.changeMeeting(w, r, p, action, said, func(m *meeting.Meeting) (map[string]string, error) {
		return map[string]string{"commitment": strconv.Itoa(n)},
			m.AnswerCommitment(n, p.Name, confirm, r.FormValue("note"), time.Now())
	})
}

// handleMeetingHand is somebody handing a commitment they confirmed to an
// agent. Like answering it, it asks no role on the meetings area: the
// command line refuses anybody but its owner, and runs the agent under the
// owner's own permission to run it (handCommitment there). What the run did
// is on its page, which they may read.
func (s *Server) handleMeetingHand(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, "")
	if !ok {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this session was issued read-only, and handing a commitment on runs an agent", http.StatusForbidden)
		return
	}
	if s.Agents == nil || s.Agents.Errand == nil {
		http.Error(w, "this server runs no agents for meetings", http.StatusServiceUnavailable)
		return
	}
	n, err := strconv.Atoi(r.FormValue("n"))
	if err != nil {
		http.Error(w, "which commitment?", http.StatusUnprocessableEntity)
		return
	}
	run, err := s.Agents.Errand(r.FormValue("id"), n, r.FormValue("agent"), p.actor())
	if run == "" {
		if err == nil {
			err = errors.New("no run was made")
		}
		s.meetingProblem(w, r, p, http.StatusUnprocessableEntity, "The commitment was not handed on", err)
		return
	}
	http.Redirect(w, r, "/agents/run/"+run, http.StatusSeeOther)
}

func (s *Server) handleMeetingErase(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	var runs []string
	s.changeMeeting(w, r, p, "meeting.erased", "erased", func(m *meeting.Meeting) (map[string]string, error) {
		e, err := m.Erase(r.FormValue("name"), time.Now())
		runs = e.Runs
		return map[string]string{"spans": strconv.Itoa(e.Spans), "withdrawn": strconv.Itoa(len(e.Withdrawn)),
			"orphaned": strconv.Itoa(len(e.Orphaned))}, err
	})
	s.stopErrands(runs, p)
}

// stopErrands asks the runs carrying out commitments that are gone to stop.
// One that is not going on has nothing to stop, and one waiting for a
// person is refused when somebody lets it go on.
func (s *Server) stopErrands(runs []string, p principal) {
	if s.Agents == nil || s.Agents.Stop == nil {
		return
	}
	for _, id := range runs {
		_ = s.Agents.Stop(id, p.actor())
	}
}

func (s *Server) handleMeetingRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.meetingPost(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	id := r.FormValue("id")
	var runs []string
	if m, err := s.meetings().Get(id); err == nil {
		runs = m.ErrandRuns()
	}
	if err := s.meetings().Remove(id); err != nil {
		s.meetingProblem(w, r, p, http.StatusUnprocessableEntity, "The meeting was not deleted", err)
		return
	}
	s.audit("meeting.removed", auth.AreaMeetings+"/"+id, map[string]string{"by": p.Name, "meeting": id})
	s.stopErrands(runs, p)
	http.Redirect(w, r, "/meetings?said=removed", http.StatusSeeOther)
}

// meetingsDrafted is the meetings with lines a note-taker proposed, for
// the Approvals list of whoever keeps the minutes.
func (s *Server) meetingsDrafted() ([]waiting.Drafted, error) {
	drafted, err := s.meetings().Drafted()
	out := make([]waiting.Drafted, len(drafted))
	for i, d := range drafted {
		out[i] = waiting.Drafted(d)
	}
	return out, err
}

// meetingsWaiting is the commitments that wait for somebody, for the
// Approvals list (internal/waiting).
func (s *Server) meetingsWaiting() ([]waiting.Owed, error) {
	owed, err := s.meetings().Owed()
	out := make([]waiting.Owed, len(owed))
	for i, o := range owed {
		out[i] = waiting.Owed(o)
	}
	return out, err
}

// keepText is how long a meeting is kept, in words; empty when it is kept
// until somebody removes it.
func keepText(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return seckit.Age(d)
}
