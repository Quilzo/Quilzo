// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/sameorigin"
)

// The admin for one person at their own computer (`quilzo studio`).
//
// Everything else in this package is written for a server: people sign in to
// it with a passkey, somebody else approves, and it may be on the internet.
// One person who makes a web app on their own computer has none of that. The
// program that shows them the window starts this one, and what proves who they
// are is that they can start a program as themselves.
//
// So the way in is a link, made by this process and handed to the window that
// started it over the pipe between them. It works once and for a minute. The
// session it gives lives in this process's memory and nowhere else, so it ends
// with the program, and no other mode of the admin has ever heard of it: it is
// not a token, and the token store does not hold it.
//
// What that leaves to guard is the browser. A page from anywhere can ask a
// browser to reach a program on this computer, so every request is held to the
// one name this answers to, to coming from this computer, and to a page of its
// own having sent it (Guard).

// Desk is the admin's one person, and their way in.
type Desk struct {
	owner, host, cookie string

	mu    sync.Mutex
	links map[[32]byte]deskLink
	// inside is the sessions given, by the hash of what their browser holds.
	inside map[[32]byte]bool
	// order is the same, oldest first.
	order [][32]byte
	now   func() time.Time
	// word is what went wrong as this started, until somebody has read it.
	word string
	// titles are what the pages of titlesAt are called (titlesNow).
	titles   map[string]string
	titlesAt [2]string

	// making is held while a web app is made, written down or put back
	// (deskback.go), and made is the answers the last one was made from and the
	// draft it is, for a button that is pressed twice.
	making sync.Mutex
	made   [2]string
}

type deskLink struct {
	path  string
	until time.Time
}

const (
	// deskPath is where a link into the admin is opened.
	deskPath = "/desk/"
	// deskLinkLife is how long one waits to be opened: the window opens it as
	// soon as it is made.
	deskLinkLife = 60 * time.Second
	// deskLinksMost and deskInsideMost bound what is kept: a window asks for a
	// link each time it is opened.
	deskLinksMost, deskInsideMost = 32, 64
)

// errNotAlone is a listener somebody on another computer could reach.
var errNotAlone = errors.New("this is for one person at their own computer, so it answers this computer and no other")

// NewDesk is the way in for owner to an admin that listens on ln, which must
// be this computer's own address: taken from the listener itself and not from
// a setting, so an admin another computer can reach is never opened this way.
func NewDesk(ln net.Listener, owner string) (*Desk, error) {
	at, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !at.IP.IsLoopback() {
		return nil, errNotAlone
	}
	if err := auth.ValidPrincipal(owner); err != nil {
		return nil, err
	}
	port := strconv.Itoa(at.Port)
	return &Desk{owner: owner, host: "localhost:" + port,
		// A browser keeps one jar of cookies for all of localhost, whatever
		// the port, so the name says whose this is.
		cookie: "quilzo_desk_" + port,
		links:  map[[32]byte]deskLink{}, inside: map[[32]byte]bool{}, now: time.Now}, nil
}

// Tell leaves a sentence about the start for the first screen to say, once.
func (d *Desk) Tell(word string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.word = word
}

func (d *Desk) told() (word string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	word, d.word = d.word, ""
	return word
}

// Address is where the admin answers.
func (d *Desk) Address() string { return "http://" + d.host }

// secretOf is 256 random bits, and the hash that is kept of them.
func secretOf() (string, [32]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", [32]byte{}, fmt.Errorf("no entropy: %w", err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	return s, sha256.Sum256([]byte(s)), nil
}

// Open makes a link that opens path, once, within a minute. A path that is
// not a screen of this admin opens the first one.
func (d *Desk) Open(path string) (string, error) {
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || strings.HasPrefix(u.Path, deskPath) {
		u = &url.URL{Path: "/build"}
	}
	to := safeLocalPath(u.Path, u.RawQuery)
	if !isLocalURL(to) {
		to = "/build"
	}
	secret, sum, err := secretOf()
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for k, l := range d.links {
		if !now.Before(l.until) {
			delete(d.links, k)
		}
	}
	if len(d.links) >= deskLinksMost {
		return "", errors.New("too many links wait to be opened; try again in a minute")
	}
	d.links[sum] = deskLink{path: to, until: now.Add(deskLinkLife)}
	return d.Address() + deskPath + secret, nil
}

// take uses a link up and gives a session for it.
func (d *Desk) take(secret string) (to, session string, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sum := sha256.Sum256([]byte(secret))
	l, found := d.links[sum]
	delete(d.links, sum)
	if !found || !d.now().Before(l.until) {
		return "", "", false
	}
	session, in, err := secretOf()
	if err != nil {
		return "", "", false
	}
	if len(d.order) >= deskInsideMost {
		// The oldest goes, and never the one somebody has open since.
		delete(d.inside, d.order[0])
		d.order = d.order[1:]
	}
	d.inside[in], d.order = true, append(d.order, in)
	return l.path, session, true
}

// principal is the one person, when their browser holds a session of this
// process. Nothing else is anybody here: a token that signs a program in to a
// server is not read.
func (d *Desk) principal(r *http.Request) (principal, error) {
	c, err := r.Cookie(d.cookie)
	if err != nil {
		return principal{}, errNoCredential
	}
	d.mu.Lock()
	in := d.inside[sha256.Sum256([]byte(c.Value))]
	d.mu.Unlock()
	if !in {
		return principal{}, errNoCredential
	}
	return principal{Name: d.owner, Role: auth.RoleAdmin, Scope: "/", Session: true, Level: 2,
		Methods: []string{methodDesk}}, nil
}

// methodDesk is how the one person signed in. It is not one of auth's, which
// a stored session may name and be given an assurance level for.
const methodDesk = "desk"

type deskKey struct{}

// deskWords has a screen say in words for one person what the system says of
// its disk, whichever handler it came through.
func (s *Server) deskWords(data map[string]any) {
	for _, k := range []string{"Error", "Message", "Body"} {
		if said, ok := data[k].(string); ok {
			if better := atomicfile.Trouble(said); better != "" {
				data[k] = better
			}
		}
	}
}

// fault is what a screen's script, or a conversation, is told of an error.
func (s *Server) fault(err error) string {
	if s.Desk != nil {
		if better := atomicfile.Trouble(err.Error()); better != "" {
			return better
		}
	}
	return err.Error()
}

// deskAnswer keeps back an answer that is a line for a program, a browser
// having asked for a page. Such a line fills a window that has no way back.
type deskAnswer struct {
	http.ResponseWriter
	code  int
	bare  bool
	lines strings.Builder
}

func (a *deskAnswer) WriteHeader(code int) {
	if a.code != 0 {
		return
	}
	a.code = code
	if a.bare = code >= 400 && strings.HasPrefix(a.Header().Get("Content-Type"), "text/plain"); !a.bare {
		a.ResponseWriter.WriteHeader(code)
	}
}

func (a *deskAnswer) Write(b []byte) (int, error) {
	if a.code == 0 {
		a.WriteHeader(http.StatusOK)
	}
	if a.bare {
		if a.lines.Len() < 1000 {
			a.lines.Write(b)
		}
		return len(b), nil
	}
	return a.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (a *deskAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// deskPlain answers with a screen where a handler had only a line to say.
func (s *Server) deskPlain(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" {
			next.ServeHTTP(w, r)
			return
		}
		a := &deskAnswer{ResponseWriter: w}
		next.ServeHTTP(a, r)
		if !a.bare {
			return
		}
		p, ok := s.deskAuth(w, r)
		if !ok {
			return
		}
		said := strings.TrimSpace(a.lines.String())
		head, body := "That did not work", "Something went wrong on this computer. What you made is safe. Go back and try once more. If it happens again, close Quilzo and open it again."
		switch {
		case atomicfile.Trouble(said) != "":
			body = said
		case a.code == http.StatusNotFound, a.code == http.StatusMethodNotAllowed:
			head, body = "There is nothing here", "There is no screen at this address. Everything there is, is in the menu."
		case a.code == http.StatusRequestEntityTooLarge:
			body = "That was too large to take in. Try a smaller one."
		case a.code < 500:
			body = "What was sent could not be read. Go back and try once more."
		}
		fmt.Fprintf(os.Stderr, "  %s %s: %d %s\n", r.Method, r.URL.Path, a.code, said)
		w.Header().Del("Content-Length")
		s.render(w, r, "message.html", map[string]any{"Status": a.code, "Title": head, "Principal": p, "Heading": head, "Body": body})
	})
}

// says is what is told after something was done: to a team in the words its
// screens use, and to one person at their own computer in theirs.
func (s *Server) says(team, alone string) string {
	if s.Desk != nil {
		return alone
	}
	return team
}

// atDesk is whether a request came through the one person's door.
func atDesk(r *http.Request) bool { return r.Context().Value(deskKey{}) != nil }

// Guard stands in front of everything else the admin answers with.
//
// Outside the limits, the log and the shield, so a link into the admin is
// read here and named by nothing after it.
func (d *Desk) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if why := d.refuses(r); why != "" {
			http.Error(w, why, http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, deskPath) {
			d.enter(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deskKey{}, true)))
	})
}

// refuses is why a request is not one the person's own window made, or "".
func (d *Desk) refuses(r *http.Request) string {
	if at, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && !loopbackAddr(at.String()) || !loopbackAddr(r.RemoteAddr) {
		return "Quilzo answers this computer only."
	}
	// The one name. A site can give its own name this computer's address, and
	// a browser then takes the two for one site.
	if !strings.EqualFold(r.Host, d.host) {
		return "Quilzo does not answer to that name."
	}
	const elsewhere = "This came from another page, and Quilzo listens only to its own."
	own := d.Address()
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !strings.EqualFold(o, own) {
		return elsewhere
	}
	reads := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
	case "":
		// Not a browser of this century. It may read what its cookie lets it,
		// and changes something only when it says which page it is on.
		if !reads && !sameorigin.Check(r, own, sameorigin.Policy{}) {
			return elsewhere
		}
	default:
		// Another port of this computer is the same site to a browser, and is
		// sent the cookie. It may open a screen as a link does, in a window of
		// its own, which it cannot see into; it may ask for nothing else.
		if !reads || r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" {
			return elsewhere
		}
	}
	return ""
}

func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// enter opens a link into the admin.
func (d *Desk) enter(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", adminPolicy("'none'"))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	// A browser that looks ahead opens addresses nobody pressed, and this one
	// works once.
	if r.Method != http.MethodGet || strings.Contains(r.Header.Get("Sec-Purpose")+r.Header.Get("Purpose"), "prefetch") {
		h.Set("Allow", http.MethodGet)
		http.Error(w, "open this in a window", http.StatusMethodNotAllowed)
		return
	}
	to, session, ok := d.take(strings.TrimPrefix(r.URL.Path, deskPath))
	if !ok {
		// Somebody already inside pressed Back, or opened the same link again.
		if _, err := d.principal(r); err == nil {
			http.Redirect(w, r, "/build", http.StatusSeeOther)
			return
		}
		deskPage(w, http.StatusGone, "This link was used", "It works once, for a minute. Go to the Quilzo window and open your web app from there.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: d.cookie, Value: session, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: true}) // a browser takes this computer's own address for a safe one
	// Asked for by the window itself, it goes on at once. Asked for by a page
	// of another program, as when the window's own page opens it, a browser
	// does not send a strict cookie along the redirect, and the person would
	// arrive as nobody: a page of this admin's own takes them on instead.
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-site", "cross-site":
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=%s"><title>Quilzo</title><p><a href="%s">Go on to Quilzo</a></p></html>`,
			html.EscapeString(to), html.EscapeString(to))
	default:
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// deskPage is a page for somebody who is not inside, in the few words that
// help them. It needs nothing else of the admin.
func deskPage(w http.ResponseWriter, status int, head, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">`+
		`<meta name="color-scheme" content="light dark"><title>`+html.EscapeString(head)+`</title><link rel="stylesheet" href="/style.css"></head>`+
		`<body><main id="main" class="shell"><h1>`+html.EscapeString(head)+`</h1><p>`+html.EscapeString(body)+`</p></main></body></html>`)
}

// deskAuth is requireAuth for the one person. There is nothing to sign in
// with: the window that started this opens the way in.
func (s *Server) deskAuth(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, err := s.authenticate(r)
	if err != nil {
		deskPage(w, http.StatusUnauthorized, "Open this from Quilzo",
			"Your web app opens from the Quilzo window. Go there and press Open my web app.")
		return principal{}, false
	}
	s.noteLive(r)
	return p, true
}

// deskProof is the one person's yes to what a screen showed them.
//
// Where several people decide, each signs the hash of what they were shown
// with a passkey. Here there is one person at their own computer, which the
// approvals know as an administrator at the store's own console. The evidence
// says how it was given: a button was pressed, no hash was typed, and no
// credential said who pressed it. The press is held to what was shown all the
// same, by a challenge made for this hash and this purpose, and used once.
func deskProof(of register.Digest) approval.Proof {
	return approval.Proof{Console: &approval.ConsoleProof{Typed: of, Pressed: true}}
}
