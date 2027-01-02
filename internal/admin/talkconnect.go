// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/feature"
)

// Connecting a service from the conversation, and carrying on.
//
// Somebody says "put new enquiries into Linear". The model says which
// service that needs, and the person sees a button that connects it: the
// same press as on the Connections screen, held to the same rules, which
// brings them back here. The conversation then goes on by itself with what
// was asked. A model connects nothing: what it may ask for is a service
// with a button here, or an address the person themselves wrote.

// wantedView is a service a turn asked for, as it stands now.
type wantedView struct {
	buildchat.Wanted
	// Done says it can be used: it is on the site, and this person's own
	// account is connected where it needs one.
	Done bool
	// Press says this person may press Connect.
	Press bool
}

// ready reports whether a service can be used by an app of this person's.
func (s Service) ready(now time.Time) bool {
	return s.Here && (!s.Own || s.Mine != nil && !s.Mine.Over(now))
}

// servicesOf are the services as they are for a person, nil when there are
// none to connect here.
//
// One person at their own computer has none: people sign in to a service in
// their browser, which brings them back there and not to the window, and no
// page that goes online has a use for one.
func (s *Server) servicesOf(person string) []Service {
	if s.Desk != nil || s.Connections == nil || s.Connections.Services == nil || s.Connections.Connect == nil {
		return nil
	}
	all, err := s.Connections.Services(person)
	if err != nil {
		return nil
	}
	return all
}

// wants turns the services a model asked for into cards, and says which it
// may not ask for.
func (r *turnRun) wants(asked []string) {
	if len(asked) == 0 {
		return
	}
	all := r.s.servicesOf(r.p.Name)
	now := time.Now().UTC()
	for _, a := range asked {
		a = strings.TrimSpace(a)
		i := slices.IndexFunc(all, func(x Service) bool {
			return strings.EqualFold(x.Name, a) || strings.EqualFold(x.Title, a) ||
				x.Address != "" && strings.TrimRight(x.Address, "/") == strings.TrimRight(a, "/")
		})
		var w buildchat.Wanted
		switch {
		case i >= 0 && all[i].ready(now):
			continue
		case i >= 0:
			w = buildchat.Wanted{Name: all[i].Name, Title: all[i].Title, What: all[i].What}
		case all != nil && r.gave(a):
			svc, err := connect.ServiceAt(a)
			if err != nil {
				r.refused = append(r.refused, "connecting "+clipTitle(a)+": "+err.Error())
				continue
			}
			w = buildchat.Wanted{Title: svc.Title, What: svc.What, Address: svc.Address}
		default:
			r.refused = append(r.refused, "connecting "+clipTitle(a)+r.s.says(", which is not a service with a button here. Paste its "+
				"address in the conversation, or on the Connections screen", ", which finished pages have no use for"))
			continue
		}
		if !slices.Contains(r.t.Connect, w) && len(r.t.Connect) < buildchat.MaxConnect {
			r.t.Connect = append(r.t.Connect, w)
		}
	}
}

// gave reports whether the person wrote this address themselves, here. An
// address from anywhere else, a page of the site included, is somebody
// else's idea of where their work should be sent.
func (r *turnRun) gave(address string) bool {
	host := func(s string) string {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	want := host(address)
	if want == "" || !strings.Contains(want, ".") {
		return false
	}
	said := []string{r.t.Asked}
	for _, t := range r.talk.Turns {
		said = append(said, t.Asked)
	}
	for _, text := range said {
		for _, word := range strings.Fields(text) {
			if host(strings.Trim(word, "\"'`<>()[]{},.;:!?")) == want {
				return true
			}
		}
	}
	return false
}

// wantedOf is a turn's cards as things stand now, and whether all are ready.
func (s *Server) wantedOf(p principal, t *buildchat.Turn, all []Service, now time.Time) (out []wantedView, ready bool) {
	ready = len(t.Connect) > 0
	for _, w := range t.Connect {
		v := wantedView{Wanted: w}
		here := false
		for _, svc := range all {
			if w.Name != "" && svc.Name == w.Name || w.Address != "" && strings.TrimRight(svc.Address, "/") == strings.TrimRight(w.Address, "/") {
				v.Done, here = svc.ready(now), svc.Here
				break
			}
		}
		v.Press = !p.Limits.ReadOnly && (here || s.mayAddServices(p))
		ready = ready && v.Done
		out = append(out, v)
	}
	return out, ready
}

// carryOn goes on with what was asked, now that what it needed is connected.
func (s *Server) carryOn(p principal, talk *buildchat.Talk, n int) error {
	all := s.servicesOf(p.Name)
	return s.newTurn(p, talk.ID, func(k *buildchat.Talk) (*buildchat.Turn, error) {
		t := k.Turn(n)
		if t == nil || t.Went || n != len(k.Turns) {
			return nil, errors.New("there is nothing waiting there to carry on with")
		}
		wanted, ready := s.wantedOf(p, t, all, time.Now().UTC())
		if !ready {
			return nil, errors.New("not everything that needs is connected yet")
		}
		var titles []string
		for _, w := range wanted {
			titles = append(titles, w.Title)
		}
		t.Went = true
		are := " is"
		if len(titles) > 1 {
			are = " are"
		}
		return k.Say(buildchat.Change, strings.Join(titles, " and ")+are+" connected now. Carry on with what I asked for.",
			t.Page, nil, 0, time.Now().UTC())
	})
}

// draftAround is the site a draft's jobs may name things of.
func (s *Server) draftAround() feature.Around {
	if s.Features == nil || s.Features.Around == nil {
		return feature.Around{}
	}
	return s.Features.Around()
}

// readsPeople reports whether a package adds a job that reads what people
// send or keep in an app, which needs a model that may be sent it.
func readsPeople(pkg *feature.Package) bool {
	return slices.ContainsFunc(pkg.Agents, func(m agent.Manifest) bool {
		return slices.ContainsFunc(agent.TheirWords, func(op string) bool { return slices.Contains(m.Capabilities, op) })
	})
}

// readerFor is the model somebody would have to let read what people send
// before a package's jobs could, and "" when nobody has to; whole says it
// would be sent it as it was written.
func (s *Server) readerFor(pkg *feature.Package) (name string, whole bool) {
	if s.Features == nil || s.Features.Reader == nil || pkg == nil || !readsPeople(pkg) {
		return "", false
	}
	return s.Features.Reader()
}

// letRead is the tick beside a package that needs it, checked before the
// package goes in and done after: who was named on their screen, and that
// they said so.
func (s *Server) letRead(p principal, pkg *feature.Package, ticked bool, shown string) (func() error, error) {
	reader, _ := s.readerFor(pkg)
	switch {
	case reader == "":
		return func() error { return nil }, nil
	case !s.allows(p, auth.ActGrant, "/") || s.Features.LetRead == nil:
		return nil, errors.New("it has a job that reads what people send, and no model here may be sent that yet; an administrator decides which may")
	case !ticked:
		return nil, errors.New("say whether " + reader + " may read what people send, or ask for it without the job that does")
	case shown != reader:
		return nil, errors.New("the model that would read it is " + reader + " now, not the one you were shown; read it again")
	}
	return func() error { return s.Features.LetRead(shown, p.actor()) }, nil
}
