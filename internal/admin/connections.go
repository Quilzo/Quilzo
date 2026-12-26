// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Connections: the services this site works with, each connected in one
// press, and each person's own account at them (internal/connect).
//
// Each person sees and changes only their own account. Connecting starts
// here and finishes here, in the browser of the person who started it: the
// service's answer is refused for anybody else, so a link to somebody's
// half-finished connection cannot put their account in another person's
// name. Adding a service to the site, and saying what it may do without
// asking, is an administrator's.

// Connections are the hooks the screen uses.
type Connections struct {
	// Services are the ones on this site and the ones with a button, as
	// they are for one person.
	Services func(person string) ([]Service, error)
	Mine     func(person string) ([]ConnectedAccount, error)
	// Connect is the one press.
	Connect func(ctx context.Context, press ConnectPress) (Connecting, error)
	// Finish completes one, for the person signed in where the service
	// sent them back.
	Finish func(ctx context.Context, back ConnectAnswer) (Connecting, error)
	Revoke func(ctx context.Context, provider, person string) error
	// Look asks a service what it offers now, beside what was agreed.
	Look func(ctx context.Context, name, person string) (Service, []Offered, error)
	// Agree takes what the person was shown: each tool's name, and the
	// fingerprint of its definition as it was on their screen.
	Agree func(ctx context.Context, name, person string, seen map[string]string) (int, error)
	// Let says whether one tool goes ahead without asking a person.
	Let func(name, tool, person string, on bool) error
	// Remove takes a service off the site.
	Remove func(ctx context.Context, name, person string) error
	// Document is this installation's Client ID Metadata Document for a
	// service that takes those in place of registrations, or the one
	// document of an install that has a single return address when name is
	// empty; nil serves none.
	Document func(name string) ([]byte, error)
}

// Service is one service, as the screen shows it to one person.
type Service struct {
	Name, Title, What, Group, Address string
	// Here says it is on this site, and Own that each person reaches it
	// with an account of their own.
	Here, Own bool
	Mine      *ConnectedAccount
	// Agreed is what an app here may use of it.
	Agreed []Offered
	// Changed are tools whose definition is not the one agreed to any
	// more: refused until somebody looks.
	Changed []string
	Scopes  []string
	Hosts   []string
	// People is how many have an account of theirs connected.
	People int
}

// Offered is one tool of a service.
type Offered struct {
	// Name is the service's own name for it, and What what the service says
	// of it: shown to a person, never given to a model.
	Name, What, Definition string
	// Reads says it only reads there; Let, that it changes something and
	// goes ahead without asking.
	Reads, Let bool
	// State is "same", "new", "changed" or "gone", for one looked at now.
	State string
}

// Reading and Asking count a service's agreed tools.
func (s Service) Reading() int { return s.count(func(o Offered) bool { return o.Reads }) }
func (s Service) Asking() int  { return s.count(func(o Offered) bool { return !o.Reads && !o.Let }) }
func (s Service) Letting() int { return s.count(func(o Offered) bool { return !o.Reads && o.Let }) }

func (s Service) count(is func(Offered) bool) int {
	n := 0
	for _, o := range s.Agreed {
		if is(o) {
			n++
		}
	}
	return n
}

// Notice is what is wrong with it for this person, and empty when nothing
// is.
func (s Service) Notice(now time.Time) string {
	if s.Mine == nil {
		return ""
	}
	return s.Mine.Notice(now)
}

// ConnectPress is one press of Connect.
type ConnectPress struct {
	// Name is a service with a button or one on this site; Address any
	// other's, and Key what one that takes a key is reached with.
	Name, Address, Key string
	// Origin is this admin's address as the person's browser has it.
	Origin string
	// Back is the page of the admin they were on, when not this screen.
	Back string
	// Manage says they may add a service to the site.
	Manage bool
	Person string
}

// ConnectAnswer is what a service sent somebody back with.
type ConnectAnswer struct {
	State, Code string
	// Service is the name its own return address ends in, and Issuer who
	// it says it is.
	Service, Issuer string
	Manage          bool
	Person          string
}

// Connecting is where a press got to.
type Connecting struct {
	// Name and Title are the service's.
	Name, Title string
	// To is the service's own page asking whether this may have access,
	// when the person has to say so there.
	To string
	// Key says it wants a key of its own, pasted here.
	Key bool
	// Said is what came of it, in a sentence, once it is connected, and
	// Trouble what did not work of it, with the account connected.
	Said, Trouble string
	Back          string
}

// handleConnectionsDocument serves the document to anybody: it is read by
// the authorization server, which signs nobody in here, and says only
// what registering there would have.
func (s *Server) handleConnectionsDocument(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	name := ""
	if r.URL.Path != ConnectionsDocumentPath {
		var ok bool
		if name, ok = strings.CutSuffix(strings.TrimPrefix(r.URL.Path, connectionsDocuments), ".json"); !ok || !connect.ValidName(name) {
			http.NotFound(w, r)
			return
		}
	}
	if s.Connections == nil || s.Connections.Document == nil {
		http.NotFound(w, r)
		return
	}
	b, err := s.Connections.Document(name)
	if err != nil {
		// No address to serve it at, or nothing that is known by it.
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(b)
}

// ConnectedAccount is one of a person's connections, as the screen shows it.
type ConnectedAccount struct {
	Provider  string
	Scope     string
	Connected time.Time
	// Expires is when its tokens end, as far as is known: never a token.
	Expires connect.Ends
	// Trouble is what the service said when it last refused to renew it.
	Trouble string
}

// EndsSaid is when its tokens end, in words, in UTC as the screen's other
// dates are.
func (a ConnectedAccount) EndsSaid() string { return a.Expires.Said(time.UTC) }

// Notice is what the screen says of a connection that stops working within
// connect.ExpiryNotice of now, or has stopped; empty for any other.
func (a ConnectedAccount) Notice(now time.Time) string {
	if a.Trouble != "" {
		return "It stopped working: connect it again. The service said: " + a.Trouble
	}
	if !a.Expires.LapsesSoon(now) {
		return ""
	}
	at := a.Expires.Lapses().UTC()
	if at.After(now) {
		return "Connect it again before " + at.Format("2 Jan 2006 15:04 MST") + ": it stops working then."
	}
	return "It stopped working " + at.Format("2 Jan 2006") + ": connect it again."
}

// Lapsing reports whether it has to be connected again within a week, or
// already.
func (a ConnectedAccount) Lapsing(now time.Time) bool {
	return a.Trouble != "" || a.Expires.LapsesSoon(now)
}

// Over reports whether it does not work any more.
func (a ConnectedAccount) Over(now time.Time) bool {
	return a.Trouble != "" || a.Expires.LapsesSoon(now) && !a.Expires.Lapses().After(now)
}

func (s *Server) connectionsReady(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return p, false
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return p, false
	}
	return p, true
}

// mayAddServices reports whether somebody may add a service to the site,
// and say what it may do without asking.
func (s *Server) mayAddServices(p principal) bool {
	return s.allows(p, auth.ActGrant, "/") && !p.Limits.ReadOnly
}

func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	p, ok := s.connectionsReady(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	data := map[string]any{"Nav": "accounts", "Title": "Connections", "Principal": p,
		"Message": q.Get("m"), "Error": q.Get("e"), "Manage": s.mayAddServices(p), "Now": time.Now().UTC()}
	if s.Connections == nil || s.Connections.Services == nil {
		data["Unavailable"] = "This build was started without connections."
		s.render(w, r, "connections.html", data)
		return
	}
	all, err := s.Connections.Services(p.Name)
	if err != nil {
		data["Unavailable"] = "The connections could not be read: " + err.Error()
		s.render(w, r, "connections.html", data)
		return
	}
	var here []Service
	var more []serviceGroup
	for _, svc := range all {
		if svc.Here {
			here = append(here, svc)
			continue
		}
		if n := len(more); n == 0 || more[n-1].Name != svc.Group {
			more = append(more, serviceGroup{Name: svc.Group})
		}
		g := &more[len(more)-1]
		g.Services = append(g.Services, svc)
	}
	data["Added"], data["More"] = here, more
	// One that wants a key, and which: said by the press before, and shown
	// only when it is an address or a name a press would take.
	if at := q.Get("key"); at != "" {
		if svc, err := connect.ServiceAt(at); err == nil {
			data["KeyFor"], data["Back"] = svc, signInNext(q.Get("back"))
		}
	}
	s.render(w, r, "connections.html", data)
}

type serviceGroup struct {
	Name     string
	Services []Service
}

// handleConnection is one service: what it offers now, beside what was
// agreed, and what may go ahead without asking.
func (s *Server) handleConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := s.connectionsReady(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if s.Connections == nil || s.Connections.Look == nil || !connect.ValidName(name) {
		s.connectionsBack(w, r, "", "e", "that service is not connected to this site")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	svc, now, err := s.Connections.Look(ctx, name, p.Name)
	if svc.Name == "" {
		msg := "that service is not connected to this site"
		if err != nil {
			msg = err.Error()
		}
		s.connectionsBack(w, r, "", "e", msg)
		return
	}
	data := map[string]any{"Nav": "accounts", "Title": svc.Title, "Principal": p, "Service": svc, "Manage": s.mayAddServices(p),
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"), "Now": time.Now().UTC()}
	if err != nil {
		// What was agreed is shown all the same: a service that is down, or
		// that this person has no account at, is still one to look at.
		data["Silent"], now = err.Error(), svc.Agreed
	}
	var moved, reads, changes []Offered
	for _, o := range now {
		switch {
		case o.State != "" && o.State != "same":
			moved = append(moved, o)
		case o.Reads:
			reads = append(reads, o)
		default:
			changes = append(changes, o)
		}
	}
	data["Moved"], data["Reads"], data["Changes"] = moved, reads, changes
	s.render(w, r, "connection.html", data)
}

// connectionsBack returns to the screen, or the page somebody came from,
// with one message.
func (s *Server) connectionsBack(w http.ResponseWriter, r *http.Request, to, key, msg string) {
	if to = signInNext(to); to == "" {
		to = connectionsPath
	}
	path, query, _ := strings.Cut(to, "?")
	q, err := url.ParseQuery(query)
	if err != nil {
		q = url.Values{}
	}
	q.Set(key, msg)
	http.Redirect(w, r, path+"?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) handleConnectionsChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.connectionsReady(w, r)
	if !ok {
		return
	}
	c := s.Connections
	if c == nil {
		s.connectionsBack(w, r, "", "e", "this build cannot connect anything")
		return
	}
	if p.Limits.ReadOnly {
		s.connectionsBack(w, r, "", "e", "a read-only session connects nothing")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	name := strings.TrimSpace(r.FormValue("service"))
	one := connectionsPath + "/service?name=" + url.QueryEscape(name)
	manage := s.mayAddServices(p)
	done := func(to, said string, err error) {
		if err != nil {
			s.connectionsBack(w, r, to, "e", err.Error())
			return
		}
		s.connectionsBack(w, r, to, "m", said)
	}
	op := r.FormValue("op")
	switch op {
	case "agree", "let", "ask", "remove":
		if !manage {
			s.connectionsBack(w, r, one, "e", "what a service may do here is an administrator's to decide")
			return
		}
	}
	switch {
	case op == "connect" && c.Connect != nil:
		press := ConnectPress{Name: name, Address: strings.TrimSpace(r.FormValue("address")), Key: r.FormValue("key"),
			Origin: s.ownOrigin(r), Back: signInNext(r.FormValue("back")), Manage: manage, Person: p.Name}
		if press.Name == "" && press.Address == "" {
			s.connectionsBack(w, r, press.Back, "e", "say which service, or paste its address")
			return
		}
		got, err := c.Connect(ctx, press)
		if err != nil {
			s.connectionsBack(w, r, press.Back, "e", err.Error())
			return
		}
		s.audit("connect.start", connectionsPath, map[string]string{"by": p.Name, "provider": got.Name})
		s.connecting(w, r, got)
	case op == "revoke" && c.Revoke != nil:
		err := c.Revoke(ctx, name, p.Name)
		if err == nil {
			s.audit("connect.revoked", connectionsPath, map[string]string{"by": p.Name, "provider": name, "own": "true"})
		}
		done("", "Disconnected. Nothing here reaches it as you any more.", err)
	case op == "agree" && c.Agree != nil:
		seen := map[string]string{}
		for _, v := range r.Form["seen"] {
			if definition, tool, ok := strings.Cut(v, " "); ok {
				seen[tool] = definition
			}
		}
		n, err := c.Agree(ctx, name, p.Name, seen)
		said := "Nothing had changed."
		if n > 0 {
			said = "Agreed. It is used as it is now."
		}
		done(one, said, err)
	case (op == "let" || op == "ask") && c.Let != nil:
		err := c.Let(name, r.FormValue("tool"), p.Name, op == "let")
		said := "It asks a person first again."
		if op == "let" {
			said = "It goes ahead without asking from now on."
		}
		done(one, said, err)
	case op == "remove" && c.Remove != nil:
		done("", "Removed. Nothing on this site reaches it any more.", c.Remove(ctx, name, p.Name))
	default:
		s.connectionsBack(w, r, "", "e", "nothing asked")
	}
}

// connecting sends somebody on from where a press or an answer got to.
func (s *Server) connecting(w http.ResponseWriter, r *http.Request, got Connecting) {
	switch {
	case got.To != "":
		// Not a redirect: the admin's policy says form-action 'self', and a
		// browser holds every hop of a form's redirects to it, so the 303
		// that used to be here was stopped in silence and Connect did
		// nothing (as handleSSODiscover found of signing in). A page that
		// moves on by itself is a navigation, and has a link besides.
		s.render(w, r, "onward.html", map[string]any{"Title": "Taking you to " + got.Title, "Onward": got.To,
			"Why": got.Title + " asks you there whether this may have access, and brings you back."})
	case got.Key:
		q := url.Values{"key": {got.Name}}
		if back := signInNext(got.Back); back != "" {
			q.Set("back", back)
		}
		if got.Trouble != "" {
			q.Set("e", got.Trouble)
		}
		http.Redirect(w, r, connectionsPath+"?"+q.Encode()+"#key", http.StatusSeeOther)
	case got.Trouble != "":
		s.connectionsBack(w, r, got.Back, "e", got.Trouble)
	default:
		s.connectionsBack(w, r, got.Back, "m", got.Said)
	}
}

// handleConnectionsCallback finishes a connection, where the service sends
// the person back: at its own address when this install was introduced to it
// (connect.Provider.OwnCallback), and at the shared one when somebody
// registered that by hand.
func (s *Server) handleConnectionsCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		if _, err := s.authenticate(r); err != nil {
			// The session cookie is SameSite=Strict, so somebody arriving
			// from the service's site looks signed out, and was sent to
			// sign in with the answer lost. One hop through this page is a
			// navigation from this site, which carries it.
			s.render(w, r, "onward.html", map[string]any{"Title": "Finishing the connection",
				"Onward": r.URL.RequestURI(), "Why": "One moment."})
			return
		}
	}
	p, ok := s.connectionsReady(w, r)
	if !ok {
		return
	}
	if s.Connections == nil || s.Connections.Finish == nil {
		s.connectionsBack(w, r, "", "e", "this build cannot connect anything")
		return
	}
	service := ""
	if r.URL.Path != strings.TrimSuffix(connectionsAnswers, "/") {
		if service = strings.TrimPrefix(r.URL.Path, connectionsAnswers); !connect.ValidName(service) {
			http.NotFound(w, r)
			return
		}
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		// The service's error code, and only when it is one: this address
		// is a GET anybody can link to, with no state yet checked, so its
		// free text would be a sentence of the linker's on a screen this
		// server vouches for (flash.go). OAuth's codes are a word with
		// underscores (RFC 6749 4.1.2.1).
		msg := "It was not connected."
		switch {
		case e == "access_denied":
			msg = "It was not connected (access_denied): access was not allowed there."
		case oauthErrorCode.MatchString(e):
			msg = "It was not connected (" + e + ")."
		}
		s.connectionsBack(w, r, "", "e", msg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	got, err := s.Connections.Finish(ctx, ConnectAnswer{State: q.Get("state"), Code: q.Get("code"), Service: service,
		Issuer: q.Get("iss"), Manage: s.mayAddServices(p), Person: p.Name})
	if err != nil {
		s.connectionsBack(w, r, got.Back, "e", err.Error())
		return
	}
	s.connecting(w, r, got)
}

// oauthErrorCode is the shape of an OAuth error code.
var oauthErrorCode = lazyre.New(`^[a-z_]{1,40}$`)
