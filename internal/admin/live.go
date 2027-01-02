// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/lookout"
)

// Screens that are brought up to date while they are open.
//
// Somebody waiting for a run to finish, or for the next thing to approve,
// pressed reload. Now such a screen carries the address of a stream, which
// says "changed" when what the screen is about does; the page asks for
// itself again and puts in what is new (admin.js), leaving alone whatever
// somebody is in the middle of.
//
// The stream says that something changed and never what. What is shown comes
// from the screen's own address, through every check a person opening it
// meets, so there is no second way to see anything and no second set of
// permissions to keep in step with the first.
//
// The address of the stream is signed for the person the screen was drawn
// for. Who may know that something about approvals has just changed is
// whoever could open Approvals a moment ago, and the screen's own check is
// what decided that.

// liveAbout is what a screen is about, by its address; a key ending in a
// slash is every address below it. Each word is a topic the program knows
// the place of (Server.Look).
var liveAbout = map[string][]string{
	"/today":              {"waiting", "runs", "draft", "events", "messages", "bookings"},
	"/approvals":          {"waiting", "runs", "draft"},
	"/agents/runs":        {"runs"},
	"/agents/run/":        {"runs"},
	"/agents/evals/":      {"evals"},
	"/inbox":              {"chats", "messages"},
	"/inbox/":             {"chats"},
	"/records":            {"draft"},
	"/forms":              {"messages"},
	"/bookings":           {"bookings"},
	"/orders":             {"orders"},
	"/member-records/in/": {"kept"},
}

// deskLive is that for one person's admin where it differs: every screen with
// the card of what people send (answers.go) is about all of it.
var deskLive = map[string][]string{
	"/forms":     {"messages", "bookings", "answers"},
	"/bookings":  {"messages", "bookings", "answers"},
	"/analytics": {"messages", "bookings", "answers"},
	"/pay":       {"messages", "bookings", "answers"},
}

func (s *Server) liveTopics(path string) []string {
	if about, ok := deskLive[path]; ok && s.Desk != nil {
		return about
	}
	return liveTopics(path)
}

func liveTopics(path string) []string {
	if about, ok := liveAbout[path]; ok {
		return about
	}
	for at, about := range liveAbout {
		if strings.HasSuffix(at, "/") && strings.HasPrefix(path, at) {
			return about
		}
	}
	return nil
}

// liveHeader is on a request a screen makes for itself, to be brought up to
// date. It is not somebody using the screen (idle.go).
const liveHeader = "X-Quilzo-Live"

// Limits on streams. A page opens one while it can be seen, so somebody
// holds as many as they have windows side by side.
const (
	livePerPerson = 12
	liveInAll     = 500
	liveFor       = 10 * time.Minute
	livePing      = 25 * time.Second
	// liveApart keeps a busy store from being a page asked for over and
	// over: this long passes between one "changed" and the next.
	liveApart = time.Second
)

// liveNote is what a screen was about when somebody was let in to it, which
// is before anything on it was read. What changes after shows in the
// version the stream begins with, so nothing falls between the two.
type liveNote struct{ version string }

type liveNoteKey struct{}

// liveNotes leaves a place for the version of a screen that has one.
func (s *Server) liveNotes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Look != nil && r.Method == http.MethodGet && s.liveTopics(r.URL.Path) != nil {
			r = r.WithContext(context.WithValue(r.Context(), liveNoteKey{}, &liveNote{}))
		}
		next.ServeHTTP(w, r)
	})
}

// noteLive writes the version down, once whoever is asking has been let in.
func (s *Server) noteLive(r *http.Request) {
	n, _ := r.Context().Value(liveNoteKey{}).(*liveNote)
	if n == nil || n.version != "" {
		return
	}
	v, settled := lookout.Stamp(s.livePaths(s.liveTopics(r.URL.Path))...)
	v += s.lookMark()
	if !settled {
		// Changed this moment, and perhaps again before the page is drawn:
		// one the stream never answers with, so the page asks once more.
		v += "."
	}
	n.version = v
}

// lookMark is the part of a version that changes when a look for what people
// sent begins and ends (answers.go): one that brought nothing changes no file,
// and the screen still says when it was.
func (s *Server) lookMark() string {
	if s.Desk == nil {
		return ""
	}
	return "." + strconv.Itoa(s.looks.version())
}

func (s *Server) livePaths(topics []string) []lookout.Path {
	var paths []lookout.Path
	for _, t := range topics {
		for _, p := range s.Look(t) {
			// Once each: a change between two looks at one folder would be
			// half seen, and told of twice.
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// liveAddress is where the screen's stream is, or "" for one that has none.
func (s *Server) liveAddress(r *http.Request, p principal) string {
	n, _ := r.Context().Value(liveNoteKey{}).(*liveNote)
	if n == nil || n.version == "" {
		return ""
	}
	return LivePath + "?" + url.Values{"at": {r.URL.Path}, "has": {n.version},
		"for": {s.liveMAC(p.Name, s.liveTopics(r.URL.Path))}}.Encode()
}

func (s *Server) liveMAC(who string, topics []string) string {
	h := hmac.New(sha256.New, s.flashKey)
	fmt.Fprintf(h, "quilzo-live\x00%q\x00%q", who, topics)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18])
}

func (s *Server) liveJoin(who string) bool {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	if s.liveN >= liveInAll || s.liveBy[who] >= livePerPerson {
		return false
	}
	if s.liveBy == nil {
		s.liveBy = map[string]int{}
	}
	s.liveN++
	s.liveBy[who]++
	return true
}

func (s *Server) liveLeave(who string) {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	s.liveN--
	if s.liveBy[who]--; s.liveBy[who] <= 0 {
		delete(s.liveBy, who)
	}
}

// stillIn is whether what the stream was opened with still signs that person
// in: read again, because a session is ended from anywhere.
func (s *Server) stillIn(r *http.Request, was principal) bool {
	if s.ReloadTokens != nil {
		s.ReloadTokens()
	}
	p, err := s.authenticate(r)
	return err == nil && p.Name == was.Name
}

// handleLive says "changed" to one open screen whenever what it is about
// does: GET /live?at=SCREEN&has=VERSION&for=SIGNATURE.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	topics := s.liveTopics(q.Get("at"))
	if s.Look == nil || topics == nil || r.Method != http.MethodGet ||
		!hmac.Equal([]byte(q.Get("for")), []byte(s.liveMAC(p.Name, topics))) {
		http.NotFound(w, r)
		return
	}
	if !s.liveJoin(p.Name) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many screens open at once to keep them all up to date", http.StatusTooManyRequests)
		return
	}
	defer s.liveLeave(p.Name)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// For a proxy in front that would otherwise hold the stream back.
	h.Set("X-Accel-Buffering", "no")
	send := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err := fmt.Fprint(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 3000\n\n") {
		return
	}

	// The version the page has: the one it last heard, when the browser has
	// opened the stream again, or else the one it was drawn at.
	has := r.Header.Get("Last-Event-ID")
	if has == "" {
		has = q.Get("has")
	}
	paths := s.livePaths(topics)
	x := s.lookout.Listen(strings.Join(topics, " "), func() string { return lookout.Look(paths...) + s.lookMark() })
	defer x.Close()
	end := time.NewTimer(liveFor)
	defer end.Stop()
	ping := time.NewTicker(livePing)
	defer ping.Stop()
	gone := listen.Stopping(r)
	s.lookInTime(q.Get("at"), p.actor())
	// wait answers false when the stream is over.
	wait := func(on <-chan struct{}, or <-chan time.Time) bool {
		for {
			select {
			case <-on:
				return true
			case <-or:
				return true
			case <-ping.C:
				// Somebody signed out, or whose access has ended, is told
				// nothing more, not even that something happened.
				if !s.stillIn(r, p) || !send(": still here\n\n") {
					return false
				}
				s.lookInTime(q.Get("at"), p.actor())
			case <-r.Context().Done():
				return false
			case <-gone:
				return false
			case <-end.C:
				return false
			}
		}
	}
	for {
		version, changed := x.Now()
		if version != has {
			if !s.stillIn(r, p) || !send("event: changed\nid: "+version+"\ndata: "+version+"\n\n") {
				return
			}
			has = version
			if !wait(nil, time.After(liveApart)) {
				return
			}
			continue
		}
		if !wait(changed, nil) {
			return
		}
	}
}
