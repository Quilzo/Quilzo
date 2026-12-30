// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
)

// Enquiries: what somebody sent through a form and can be answered, in the
// one list with the visitors who asked a chatbot for a person.
//
// They were under Forms, a table for each form with a link that opened a mail
// program. Nothing there said which had been answered, so two people answered
// one and nobody the next, and the customer who waits longest is the one who
// buys elsewhere.

// Enquiry is one of them.
type Enquiry struct {
	form.Submission
	// About is what the form is called, From where an answer goes, Who the
	// name they gave, and Said what they wrote.
	About, From, Who, Said string
	Lines                  []EnquiryLine
}

// EnquiryLine is one thing they filled in.
type EnquiryLine struct{ Label, Value string }

// Waiting says nobody has answered it.
func (e Enquiry) Waiting() bool { return len(e.Replies) == 0 }

// Enquiries is what the inbox needs to show and answer them.
type Enquiries struct {
	List func() ([]Enquiry, error)
	Get  func(form, id string) (Enquiry, error)
	// Draft is an answer from the site's own pages, for the person to finish,
	// and the pages it came from.
	Draft func(e Enquiry, by Actor) (text string, from []string, err error)
	// Reply sends an answer by mail and keeps it beside what they sent. With
	// no words it keeps that they were answered another way.
	Reply func(e Enquiry, text string, by Actor) error
	// Mail says answers can be sent from here, and Answers where the
	// customer's own reply goes.
	Mail func() (ok bool, answers string)
}

// enquiryPath is one's own page.
func enquiryPath(form, id string) string { return "/inbox/enquiry/" + form + "/" + id }

func (s *Server) enquiryRows(p principal, now time.Time) (waiting, rest []inboxRow, err error) {
	if s.Inbox.Enquiries == nil || !s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed {
		return nil, nil, nil
	}
	all, err := s.Inbox.Enquiries.List()
	for _, e := range all {
		at := time.Unix(e.At, 0)
		row := inboxRow{Title: e.About, Href: enquiryPath(e.Form, e.ID), Preview: clipText(e.Said, 140), When: agoText(now.Sub(at)), At: at,
			Count: 1 + len(e.Replies), Who: e.Who}
		if row.Who == "" {
			row.Who = e.From
		}
		if row.State, row.Tone = "answered", "good"; e.Waiting() {
			row.State, row.Tone = "waiting for you", "warning"
			waiting = append(waiting, row)
			continue
		}
		rest = append(rest, row)
	}
	return waiting, rest, err
}

// enquiry answers /inbox/enquiry/FORM/ID.
func (s *Server) enquiry(w http.ResponseWriter, r *http.Request, p principal, name, id string) {
	if s.Inbox == nil || s.Inbox.Enquiries == nil {
		http.NotFound(w, r)
		return
	}
	// What was sent through a form is read by whoever may read the forms.
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	e, err := s.Inbox.Enquiries.Get(name, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.showEnquiry(w, r, p, e, map[string]any{"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")})
}

func (s *Server) showEnquiry(w http.ResponseWriter, r *http.Request, p principal, e Enquiry, extra map[string]any) {
	who := e.Who
	if who == "" {
		who = e.From
	}
	sends, answers := false, ""
	if s.Inbox.Enquiries.Mail != nil {
		sends, answers = s.Inbox.Enquiries.Mail()
	}
	data := map[string]any{"Title": "Enquiry", "Nav": "inbox", "Principal": p, "E": e, "Who": who, "Sends": sends, "Answers": answers,
		"Sent": time.Unix(e.At, 0).UTC().Format("Mon 2 Jan 2006 15:04 UTC"), "MaxReply": form.MaxNoteText}
	// A job's draft is in the box already: it was asked for once, for every
	// enquiry.
	for _, n := range e.Notes {
		if n.Reply && e.Waiting() {
			data["Draft"], data["DraftBy"] = n.Text, n.By
		}
	}
	for k, v := range extra {
		data[k] = v
	}
	draft, _ := data["Draft"].(string)
	data["Own"] = mailLink(e.From, e.About, draft)
	s.render(w, r, "enquiry.html", data)
}

func (s *Server) handleEnquiryAct(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.Inbox == nil || s.Inbox.Enquiries == nil {
		http.NotFound(w, r)
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, auth.AreaInbox) {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this token is read-only", http.StatusForbidden)
		return
	}
	e, err := s.Inbox.Enquiries.Get(r.PostFormValue("form"), r.PostFormValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	text := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n"))
	said := "Sent to " + e.From + ", and kept here."
	switch r.PostFormValue("do") {
	case "suggest":
		draft, from, err := s.Inbox.Enquiries.Draft(e, p.actor())
		if err != nil {
			s.showEnquiry(w, r, p, e, map[string]any{"Draft": text, "Error": "No suggestion: " + err.Error()})
			return
		}
		note := "A suggestion is in the box. Read it, change it, and send it if it is right."
		if len(from) == 0 {
			note = "Your pages do not answer this, so the middle is yours to write. Once it is on a page, the next one is answered from there."
		}
		s.showEnquiry(w, r, p, e, map[string]any{"Draft": draft, "DraftSources": from, "Message": note})
		return
	case "send":
		if text == "" {
			s.showEnquiry(w, r, p, e, map[string]any{"Error": "Write an answer first."})
			return
		}
	case "done":
		text, said = "", "Marked as answered."
	default:
		http.Error(w, "nothing to do", http.StatusBadRequest)
		return
	}
	// As many answers as the page they wrote on showed.
	if seen, err := strconv.Atoi(r.PostFormValue("seen")); err != nil || seen != len(e.Replies) {
		s.showEnquiry(w, r, p, e, map[string]any{"Draft": r.PostFormValue("text"), "Error": asNotice(form.ErrAnswered.Error())})
		return
	}
	if err := s.Inbox.Enquiries.Reply(e, text, p.actor()); err != nil {
		if now, gerr := s.Inbox.Enquiries.Get(e.Form, e.ID); gerr == nil {
			e = now
		}
		// What they wrote is given back, so a mail server that is away does
		// not lose it.
		s.showEnquiry(w, r, p, e, map[string]any{"Draft": r.PostFormValue("text"), "Error": asNotice(err.Error())})
		return
	}
	http.Redirect(w, r, enquiryPath(e.Form, e.ID)+"?"+url.Values{"m": {said}}.Encode(), http.StatusSeeOther)
}
