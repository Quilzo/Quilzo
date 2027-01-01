// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/listen"
)

// A copy of everything, to keep: one encrypted file, in the browser of
// whoever may let others in, from wherever Quilzo runs.
//
// The key is made for the one file and shown to the person beside it. It is on
// the page they pressed the button on and in what that page sends back, and
// kept nowhere: the program may be put away between the two, and a key it had
// kept would open every copy to whoever reached it.

// Copy makes a copy of everything.
type Copy struct {
	// Key is a new key, and Name what the file is called.
	Key  func() (string, error)
	Name func(now time.Time) string
	// Write writes the file, encrypted with key, and records that it was.
	Write func(w io.Writer, key string, by Actor) error
	// Restore reads a copy and leaves it to be opened in the place of what is
	// here the next time this starts. Nil where a copy is opened from a command line instead.
	Restore func(file io.Reader, key string, by Actor) error
	// Restored has this start once more, where a window can do that.
	Restored func()
}

// restoredAfter is how long the page that says so is there first.
const restoredAfter = 1500 * time.Millisecond

// MaxCopy bounds a copy that is brought back, on the computer it is on: more
// than anybody's pictures and films. It was a gigabyte, and a copy larger than
// that was made without a word and could not be opened again.
const MaxCopy = 64 << 30

// handleRestore takes a copy to open again.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Copy == nil || s.Copy.Restore == nil {
		http.NotFound(w, r)
		return
	}
	back := func(e string) {
		http.Redirect(w, r, "/transfer?"+url.Values{"e": {asNotice(e)}}.Encode(), http.StatusSeeOther)
	}
	listen.Receive(r)
	r.Body = http.MaxBytesReader(w, r.Body, MaxCopy+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		back(plainOr(err, "The file did not arrive whole. Choose it once more."))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	f, _, err := r.FormFile("file")
	if err != nil {
		back("Choose the file of the copy first.")
		return
	}
	defer f.Close()
	if err := s.Copy.Restore(f, strings.TrimSpace(r.PostFormValue("key")), p.actor()); err != nil {
		back(err.Error())
		return
	}
	s.render(w, r, "message.html", map[string]any{"Title": "The copy is ready", "Principal": p, "Heading": "The copy is ready",
		"Body": "It opens here in a moment. Does this page stay? Then close this window, and open your web app again from Quilzo. What was here before is kept too, in a folder beside it whose name begins with “before”."})
	if s.Copy.Restored != nil {
		time.AfterFunc(restoredAfter, s.Copy.Restored)
	}
}

func (s *Server) handleCopy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Copy == nil {
		http.Error(w, "a copy cannot be made here", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	key := r.PostFormValue("key")
	if key == "" {
		key, err := s.Copy.Key()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.render(w, r, "copy.html", map[string]any{"Nav": "transfer", "Title": "A copy of everything", "Principal": p,
			"Key": key, "File": s.Copy.Name(time.Now())})
		return
	}
	out := &download{w: w, rc: http.NewResponseController(w), name: s.Copy.Name(time.Now())}
	if err := s.Copy.Write(out, key, p.actor()); err != nil {
		if !out.begun {
			w.Header().Del("Content-Disposition")
			http.Redirect(w, r, "/transfer?"+url.Values{"e": {plainOr(err, asNotice(err.Error()))}}.Encode(), http.StatusSeeOther)
			return
		}
		// Half a file must not pass for one: the line is cut, and the browser
		// says that the download failed.
		panic(http.ErrAbortHandler)
	}
}

// download is an answer that is a file, however long it takes, for as long as
// somebody is taking it.
type download struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	name  string
	begun bool
}

func (d *download) Write(b []byte) (int, error) {
	if !d.begun {
		d.begun = true
		h := d.w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", `attachment; filename="`+d.name+`"`)
	}
	_ = d.rc.SetWriteDeadline(time.Now().Add(time.Minute))
	return d.w.Write(b)
}
