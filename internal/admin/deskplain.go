// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
)

// What goes wrong, said to one person at their own computer.
//
// An error is written for whoever looks after a server: it names a file, and
// says what the system answered. At the desk nobody looks after anything, so
// the few things their own computer does to them are said in their words, with
// what became of their work and what to do next.

// troubles are what a computer answers, and what is said instead. The words
// are the system's own, which come in English on every Windows.
var troubles = []struct {
	any  []string
	says string
}{
	{[]string{"no space left on device", "not enough space on the disk", "disk is full", "disk quota exceeded"},
		"The disk of this computer is full, so this could not be finished. What you had before is still there. Make some room, and do it once more."},
	{[]string{"being used by another process", "sharing violation", "locked a portion of the file", "resource temporarily unavailable"},
		"Another program is holding one of the files, so this could not be finished. What you had before is still there. Wait a moment, and do it once more."},
	{[]string{"access is denied", "permission denied", "read-only file system", "operation not permitted", "media is write protected", "blocked by your administrator", "contains a virus"},
		"This computer did not let Quilzo write its files, so this could not be finished. What you had before is still there. " +
			"Restart the computer and do it once more. If it says this again, a program that guards the computer may be in the way."},
	{[]string{"input/output error", "i/o device error", "cyclic redundancy check", "file or directory is corrupted", "device is not ready", "network name is no longer available"},
		"The disk of this computer did not answer as it should, so this could not be finished. Make a copy of what you have, under Backup, and keep it on another disk."},
}

// troubleSaid is a fault of the computer in words, and whether it was one.
func troubleSaid(msg string) (string, bool) {
	low := strings.ToLower(msg)
	for _, t := range troubles {
		for _, a := range t.any {
			if strings.Contains(low, a) {
				return t.says, true
			}
		}
	}
	return msg, false
}

// deskSaid is an error as one person reads it on a screen: a sentence, and
// about their computer where it is the computer's.
func deskSaid(msg string) string {
	said, _ := troubleSaid(strings.TrimSpace(msg))
	if strings.HasSuffix(said, "?") || strings.HasSuffix(said, "!") {
		return sentenceCase(said)
	}
	return asNotice(said)
}

// plainOr is a fault of the computer in words, and else what is said of any
// other.
func plainOr(err error, other string) string {
	if said, known := troubleSaid(err.Error()); known {
		return said
	}
	return other
}

// deskAnswer turns an answer of bare words into a screen. An address from
// yesterday, a page that was taken away and a form that arrived broken were
// answered with a line of small type on white, with no menu and no way on.
type deskAnswer struct {
	http.ResponseWriter
	status int
	said   bytes.Buffer
}

func (a *deskAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *deskAnswer) WriteHeader(status int) {
	if a.status == 0 && status >= 400 && strings.HasPrefix(a.Header().Get("Content-Type"), "text/plain") {
		a.status = status
		return
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *deskAnswer) Write(b []byte) (int, error) {
	if a.status == 0 {
		return a.ResponseWriter.Write(b)
	}
	if a.said.Len() < 4096 {
		a.said.Write(b)
	}
	return len(b), nil
}

// asScreens has a person's own steps answered with a screen, whatever a
// handler says. What a script asks for is its own to say.
func (s *Server) asScreens(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to := r.Header.Get("Sec-Fetch-Dest"); to != "document" && (to != "" || !strings.Contains(r.Header.Get("Accept"), "text/html")) {
			next.ServeHTTP(w, r)
			return
		}
		a := &deskAnswer{ResponseWriter: w}
		next.ServeHTTP(a, r)
		if a.status == 0 {
			return
		}
		h := w.Header()
		h.Del("Content-Type")
		h.Del("X-Content-Type-Options")
		p, err := s.authenticate(r)
		if err != nil {
			deskPage(w, http.StatusUnauthorized, "Open this from Quilzo",
				"Your web app opens from the Quilzo window. Go there and press Open my web app.")
			return
		}
		data := map[string]any{"Status": a.status, "Title": "Not here", "Principal": p, "Heading": "There is nothing here",
			"Body": "It may have been taken away, or have another name now. Everything there is, is in the menu."}
		said := strings.TrimSpace(a.said.String())
		plain, known := troubleSaid(said)
		switch {
		case known:
			data["Title"], data["Heading"], data["Body"] = "Not finished", "That is not finished", plain
		case a.status == http.StatusRequestEntityTooLarge:
			data["Title"], data["Heading"], data["Body"] = "Too large", "That is too large", "Nothing was changed. Do it with less at once."
		case a.status == http.StatusNotFound, a.status == http.StatusMethodNotAllowed:
		case a.status < 500:
			data["Title"], data["Heading"], data["Body"] = "Not done", "That was not done", "Something was missing from what was sent, so nothing was changed. Go back, and do it once more."
		default:
			data["Title"], data["Heading"], data["Body"] = "Not finished", "That is not finished", "Something went wrong here. What you had before is still there. Go back, and do it once more."
			if said != "" {
				data["Notes"] = []string{"What went wrong, for somebody who helps you: " + said}
			}
		}
		s.render(w, r, "message.html", data)
	})
}

// deskPress is one press of Publish at the desk, by what the form held.
//
// A button is pressed twice by many people, and the second press arrives when
// the first has published: it was told that something had changed meanwhile and
// that nothing was published, over a web app that was public. The presses go
// one after another, and one that is the last again gets the answer that one
// had.
type deskPress struct {
	mu   sync.Mutex
	form [32]byte
	live string
	then AfterPublish
}

// pressSum is a form as one press of it.
func pressSum(form url.Values) [32]byte { return sha256.Sum256([]byte(form.Encode())) }

// saidPublished goes on to where it goes online, which is the other half of the
// same press: to the account there, to what is looked at first, or to what is
// on its way. same is that there was nothing new in it.
func (s *Server) saidPublished(w http.ResponseWriter, r *http.Request, p principal, same bool) {
	if s.PagesOnline != nil && s.PagesOnline.Now != nil {
		http.Redirect(w, r, "/online?kept=1", http.StatusSeeOther)
		return
	}
	s.render(w, r, "deskpublished.html", map[string]any{"Title": "Your web app is ready", "Principal": p, "Nav": "review",
		"Site": s.siteAddress(), "Same": same})
}

// What is said when a press did not put anything online.
var errOtherSince = errors.New("something changed while this page was open, so nothing went online. This is how it is now: look, and press once more")

const (
	sayReadFirst = "It is not online yet. Read what was found below. Mend it, or tick the box at the end and put it online all the same."
	sayMendFirst = "It is not online yet. Mend what is said below first."
)

// deskGoesBack has the pages one person works on go back with the web app.
//
// The draft stayed the later one, so the screen said that the web app was that
// one again while every page opened to be changed was the other, and Publish
// offered it as new. Changes nobody published are not in the list to come back
// to: with those the draft stays where it is, and that is said. from is what
// was public before, and target what is now.
func (s *Server) deskGoesBack(from, target string) (kept bool) {
	draft, to := s.Store.GetRef(site.RefDraft), site.MadeFrom(s.Store, target)
	switch {
	case draft == "" || draft == to:
		return false
	case s.theirs(draft) != from:
		if d, err := site.Diff(s.Store, from, s.theirs(draft)); err != nil || len(d) > 0 {
			return true
		}
	}
	return s.Store.CompareAndSwapRef(site.RefDraft, draft, to) != nil
}

// accountFor writes down who wrote the pages that the computer went off over,
// between the page and the note of who wrote it: where every change since the
// last note was this person's own (site.ByHandSince). They were asked who
// wrote their own words, each time they published, and had nowhere to answer.
func (s *Server) accountFor(p principal, draft string) {
	if s.Desk == nil || draft == "" || s.LoadProvenance == nil || s.ChangeProvenance == nil {
		return
	}
	idx, err := s.LoadProvenance()
	if err != nil {
		return
	}
	now, err := site.PageIDsAt(s.Store, draft)
	if err != nil {
		return
	}
	was, mine := map[string]string{}, map[string]string{}
	for page, id := range now {
		if r, ok := idx.Get(page); ok && r.ContentHash != id && site.ByHandSince(s.Store, draft, page, r.ContentHash) {
			was[page], mine[page] = r.ContentHash, id
		}
	}
	if len(mine) > 0 {
		_ = s.ChangeProvenance(func(idx *provenance.Index) error {
			idx.ByHand(was, mine, p.Name, time.Now().Unix())
			return nil
		})
	}
}

// leadsNowhere is what is wrong with the menu for the pages that are public.
// The menu is not a page and does not go back with them.
func (s *Server) leadsNowhere() bool {
	broken, err := s.brokenLinks(site.PagesOf(s.Store, s.Store.GetRef(site.RefLive)))
	return err == nil && len(broken) > 0
}
