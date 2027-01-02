// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
)

// What goes wrong, said to one person at their own computer.
//
// An error is written for whoever looks after a server: it names a file, and
// says what the system answered. At the desk nobody looks after anything, so
// the few things their own computer does to them are said in their words, with
// what became of their work and what to do next.

// troubles are what a computer answers, and what is said instead, beside a full
// disk and a file that another program holds (atomicfile.Trouble). The words
// are the system's own. They come in English where Windows has any, and else in
// its own language, so what it numbers so is known by that too.
var troubles = []struct {
	any     []string
	windows []syscall.Errno
	says    string
}{
	{[]string{"access is denied", "permission denied", "read-only file system", "operation not permitted", "media is write protected", "blocked by your administrator", "contains a virus"}, []syscall.Errno{5, 19, 225, 1260},
		"This computer did not let Quilzo write its files, so this could not be finished. What you had before is still there. " +
			"Restart the computer and do it once more. If it says this again, a program that guards the computer may be in the way."},
	{[]string{"input/output error", "i/o device error", "cyclic redundancy check", "file or directory is corrupted", "device is not ready", "network name is no longer available"}, []syscall.Errno{1117, 23, 1392, 21, 64},
		"The disk of this computer did not answer as it should, so this could not be finished. Make a copy of what you have, under Backup, and keep it on another disk."},
	{[]string{"json: unknown field"}, nil,
		"A newer Quilzo than this one made something here, and this one cannot read it. Nothing of yours is lost. Get the newest Quilzo, and open your web app with it once more."},
	{[]string{"does not hash to its own id", "no object ", "is malformed"}, nil,
		"A page of your web app cannot be read, because the disk lost a part of it. Close Quilzo and open it again, which mends what can be mended. " +
			"If it says this again, open a copy you made before, under Backup."},
	{[]string{"no longer has the digest"}, nil,
		"A file your web app was made from is broken, so this could not be finished. Your pages are still there. Close Quilzo and try again. If it says this again, open a copy you made before, under Backup."},
}

// inItsWords is what this Windows says of a fault, and "" elsewhere.
var inItsWords = func(n syscall.Errno) string {
	if runtime.GOOS != "windows" {
		return ""
	}
	return n.Error()
}

// troubleSaid is a fault of the computer in words, and whether it was one.
func troubleSaid(msg string) (string, bool) {
	if said := atomicfile.Trouble(msg); said != "" {
		return said, true
	}
	low := strings.ToLower(msg)
	for _, t := range troubles {
		for _, a := range t.any {
			if strings.Contains(low, a) {
				return t.says, true
			}
		}
		for _, n := range t.windows {
			if its := inItsWords(n); its != "" && strings.Contains(msg, its) {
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

// whyNot is why something the assistant wanted was not done. The one who said
// no to it is the one who reads it, and was told so by their own name.
func whyNot(why string) string {
	if strings.Contains(why, " declined this") {
		return "you said no"
	}
	return why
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

// saidPublished goes on to where it goes online, which is the other half of the
// same press: to the account there, to what is looked at first, or to what is
// on its way. same is that there was nothing new in it.
func (s *Server) saidPublished(w http.ResponseWriter, r *http.Request, p principal, same bool) {
	s.thenOnline(p)
	if on := s.PagesOnline; on != nil && on.Now != nil {
		if s.asksCloudflare() {
			if at, err := on.Connect(p.actor()); err != nil {
				http.Redirect(w, r, "/online?"+url.Values{"e": {asNotice(err.Error())}}.Encode(), http.StatusSeeOther)
				return
			} else if on.Browse != nil {
				on.Browse(at)
			}
		}
		http.Redirect(w, r, "/online?kept=1", http.StatusSeeOther)
		return
	}
	s.render(w, r, "deskpublished.html", map[string]any{"Title": "Your web app is ready", "Principal": p, "Nav": "online",
		"Site": s.siteAddress(), "Same": same})
}

// What is said when a press did not put anything online.
var errOtherSince = errors.New("something changed while this page was open, so nothing went online. This is how it is now: look, and press once more")

const (
	sayReadFirst = "It is not online yet. Read what was found below. Mend it, or tick the box at the end and put it online all the same."
	sayMendFirst = "It is not online yet. Mend what is said below first."
)

// accountFor writes down who wrote the pages that the computer went off over,
// between the page and the note of who wrote it: where every change since the
// last note was this person's own (site.ByHandSince). They were asked who
// wrote their own words, each time they published, and had nowhere to answer.
//
// mine is those pages, and err is why it could not be written down now: on a
// full disk they are as much this person's, and are not asked about.
func (s *Server) accountFor(p principal, draft string) (mine map[string]string, err error) {
	if s.Desk == nil || draft == "" || s.LoadProvenance == nil || s.ChangeProvenance == nil {
		return nil, nil
	}
	// What cannot be read is said by the checks that read it next.
	idx, lerr := s.LoadProvenance()
	if lerr != nil {
		return nil, nil
	}
	now, lerr := site.PageIDsAt(s.Store, draft)
	if lerr != nil {
		return nil, nil
	}
	was, mine := map[string]string{}, map[string]string{}
	for page, id := range now {
		if r, ok := idx.Get(page); ok && r.ContentHash != id && site.ByHandSince(s.Store, draft, page, r.ContentHash) {
			was[page], mine[page] = r.ContentHash, id
		}
	}
	if len(mine) > 0 {
		err = s.ChangeProvenance(func(idx *provenance.Index) error {
			idx.ByHand(was, mine, p.Name, time.Now().Unix())
			return nil
		})
	}
	return mine, err
}
