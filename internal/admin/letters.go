// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/letters"
)

// Letters to customers (internal/letters): what each says, whether it goes,
// and one switch for all of them.

// LetterHooks are what the screen asks for.
type LetterHooks struct {
	Now func() (LettersNow, error)
	// Turn has them sent, or none.
	Turn func(on bool, by Actor) error
	// Set keeps one letter as its owner has it.
	Set func(kind string, o letters.Own, by Actor) error
	// Test sends each that goes to one address.
	Test func(to string, by Actor) (int, error)
	// Look is one letter as its reader sees it, about something made up.
	Look func(kind string) (letters.Letter, error)
	// Friend has the thank-you letter offer a page to pass on, or not.
	Friend func(on bool, words, to, code string, by Actor) error
}

// FriendNow is what the thank-you letter offers to pass on.
type FriendNow struct {
	On                              bool
	Words, To, Code, Address, Offer string
	// Codes are the voucher codes there are, Came how many came by it in
	// ninety days, and Problem why the letter says nothing of it.
	Codes   []string
	Came    int
	Problem string
}

// LettersNow is how things stand.
type LettersNow struct {
	On      bool
	Letters []letters.Shown
	// Missing is why none could go, or "".
	Missing string
	// NoMail says it is a mail server that is missing.
	NoMail bool
	// Bookings and Shop are what the site takes.
	Bookings, Shop bool
	// Went and Failed are the last thirty days, by kind.
	Went, Failed map[string]int
	Friend       FriendNow
}

type letterRow struct {
	letters.Shown
	Went, Failed int
	// Typed is what was sent and could not be kept, there to put right.
	Problem string
}

func (s *Server) handleLetters(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Letters == nil {
		s.unwired(w, r, p, "Letters", "letters to customers")
		return
	}
	q := r.URL.Query()
	s.showLetters(w, r, p, letterRow{}, q.Get("m"), q.Get("e"))
}

func (s *Server) showLetters(w http.ResponseWriter, r *http.Request, p principal, typed letterRow, message, problem string) {
	now, err := s.Letters.Now()
	if err != nil && problem == "" {
		problem = asNotice(err.Error())
	}
	var rows []letterRow
	n := 0
	for _, l := range now.Letters {
		row := letterRow{Shown: l, Went: now.Went[l.Key], Failed: now.Failed[l.Key]}
		if typed.Key == l.Key {
			row.Subject, row.Words, row.Off, row.Problem = typed.Subject, typed.Words, typed.Off, typed.Problem
		}
		n += row.Went
		rows = append(rows, row)
	}
	s.render(w, r, "letters.html", map[string]any{"Title": "Letters", "Nav": "letters", "Principal": p, "Message": message, "Error": problem,
		"Now": now, "Rows": rows, "Went": n, "Marks": letters.Marks, "MaxSubject": letters.MaxSubject, "MaxWords": letters.MaxWords,
		"CanChange": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed})
}

// handleLettersLook is one letter, framed by the screen as a mail program
// shows it: with its own styles, and nothing in it that can run or be sent.
func (s *Server) handleLettersLook(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Letters == nil {
		http.NotFound(w, r)
		return
	}
	kind := r.URL.Query().Get("kind")
	if !slices.ContainsFunc(letters.Kinds, func(k letters.Kind) bool { return k.Key == kind }) {
		http.NotFound(w, r)
		return
	}
	l, err := s.Letters.Look(kind)
	if err != nil {
		http.Error(w, "that letter cannot be shown", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox")
	_, _ = io.WriteString(w, l.HTML)
}

func (s *Server) handleLettersDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActPublish)
	if !ok {
		return
	}
	if s.Letters == nil {
		http.NotFound(w, r)
		return
	}
	said, err := "", error(nil)
	switch do := r.PostFormValue("do"); do {
	case "on":
		if err = s.Letters.Turn(true, p.actor()); err == nil {
			said = "Letters go out from now on, for what is booked and bought from now on and for visits still to come."
		}
	case "off":
		if err = s.Letters.Turn(false, p.actor()); err == nil {
			said = "No letter goes out until you turn them on again."
		}
	case "save", "usual":
		kind := r.PostFormValue("kind")
		o := letters.Own{Off: r.PostFormValue("sent") == ""}
		said = "Kept. The next one says this."
		if do == "usual" {
			said = "It says the usual words again."
		} else {
			o.Subject, o.Words = r.PostFormValue("subject"), r.PostFormValue("words")
			switch {
			case o.Off:
				said = "Kept. This letter does not go out until you tick “Send this one” again."
			case strings.TrimSpace(o.Words) == "":
				// Emptied, a letter has the words it came with.
				said = "It says the usual words again."
			}
		}
		if err = s.Letters.Set(kind, o, p.actor()); err != nil {
			row := letterRow{Problem: asNotice(err.Error())}
			row.Key, row.Subject, row.Words, row.Off = kind, o.Subject, o.Words, o.Off
			s.showLetters(w, r, p, row, "", row.Problem)
			return
		}
	case "friend", "friend-off":
		if s.Letters.Friend == nil {
			http.NotFound(w, r)
			return
		}
		said = "Kept. The next thank-you letter says it."
		if do == "friend-off" {
			said = "The thank-you letter no longer says it. The link it gave still opens."
		}
		err = s.Letters.Friend(do == "friend", r.PostFormValue("words"), r.PostFormValue("to"), r.PostFormValue("code"), p.actor())
	case "test":
		to, n := strings.TrimSpace(r.PostFormValue("to")), 0
		if n, err = s.Letters.Test(to, p.actor()); err == nil {
			said = counted(n, "letter", "letters") + " sent to that address, about a booking that never was. If they do not arrive, look in the spam folder."
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	q := url.Values{"m": {said}}
	if err != nil {
		q = url.Values{"e": {asNotice(err.Error())}}
	}
	http.Redirect(w, r, "/letters?"+q.Encode(), http.StatusSeeOther)
}
