// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/allowance"
	"github.com/quilzo/quilzo/internal/auth"
)

// Put it online: what was made on this computer, on the owner's own account
// at Cloudflare, in one form.
//
// The token somebody pastes is used and let go of. It is on no page that comes
// back, in no log and in no file; where an account has to be chosen first, it
// is pasted once more.

// Online puts this store online. Nil where it is there already.
type Online struct {
	Now func() (OnlineNow, error)
	// Accounts are the accounts a token may use.
	Accounts func(ctx context.Context, token string) ([]OnlineAccount, error)
	// Put begins putting it online, and Renew putting this release in the
	// place of the one there. How far that is, Now says.
	Put, Renew func(ask OnlineAsk, by Actor) error
	// Stay has this copy be the one that works again.
	Stay func(by Actor) error
	// Seen is that somebody has read how it ended.
	Seen func()
	// Moved is where the store is worked on now, "" while that is here.
	Moved func() string
	// Used is how much of the day's allowance is used, where the store is
	// online; Now and the rest are nil there. Site and Admin are where.
	Used        func(context.Context) (allowance.Meter, error)
	Site, Admin string
}

// OnlineAccount is an account at Cloudflare.
type OnlineAccount struct{ ID, Name string }

// OnlineAsk is what the form asks for.
type OnlineAsk struct {
	Token, Account, Name, Domain string
	// Link asks for a new address to sign in with.
	Link bool
}

// OnlineNow is where the store is.
type OnlineNow struct {
	// Site and Admin are the addresses there, Version what runs there, and
	// This what runs here.
	Site, Admin, Version, This string
	By                         string
	There                      time.Time
	// Begun is a try that did not get to its end. Name is what it is called
	// there, or would be.
	Begun   bool
	Name    string
	Blocked string
	// Many is how many files there are to move, when that is more than the
	// free plan takes in a day.
	Many      int
	TokenLink string
	Run       *OnlineRun
}

// OnlineRun is one putting online, while it goes on and until somebody has
// read how it ended.
type OnlineRun struct {
	By, Doing   string
	Step, Steps int
	// Percent is of this step, -1 where nobody can say.
	Percent int
	Over    bool
	Problem string
	// Link signs its reader in there, once.
	Link string
}

// handleOnline is the screen. How it ended is shown to whoever began it, and
// the link that signs them in to nobody else.
func (s *Server) handleOnline(w http.ResponseWriter, r *http.Request) {
	if s.PagesOnline != nil {
		s.handlePagesOnline(w, r)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	s.showOnline(w, r, p, nil)
}

func (s *Server) showOnline(w http.ResponseWriter, r *http.Request, p principal, more map[string]any) {
	if s.Online == nil {
		s.unwired(w, r, p, "Put it online", "putting it online")
		return
	}
	if s.Online.Used != nil {
		data := map[string]any{"Nav": "online", "Title": "Online", "Principal": p, "Site": s.Online.Site, "Admin": s.Online.Admin}
		if m, err := s.Online.Used(r.Context()); err != nil {
			data["Error"] = asNotice(err.Error())
		} else {
			data["Meter"] = m
		}
		s.render(w, r, "onlinehere.html", data)
		return
	}
	now, err := s.Online.Now()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data := map[string]any{"Nav": "online", "Title": "Put it online", "Principal": p, "Now": now,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"), "Name": now.Name}
	if run := now.Run; run != nil {
		switch {
		case !run.Over:
			data["Refresh"] = "2"
		case !strings.EqualFold(run.By, p.Name):
			run.Link = ""
		}
	}
	for k, v := range more {
		data[k] = v
	}
	s.render(w, r, "online.html", data)
}

// handleOnlineDo is what the forms on it ask for.
func (s *Server) handleOnlineDo(w http.ResponseWriter, r *http.Request) {
	if s.PagesOnline != nil {
		s.handlePagesOnlineDo(w, r)
		return
	}
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Online == nil || s.Online.Put == nil {
		http.Error(w, "it is online already", http.StatusNotFound)
		return
	}
	back := func(err error) {
		to := "/online"
		if err != nil {
			to += "?" + url.Values{"e": {asNotice(err.Error())}}.Encode()
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	ask := OnlineAsk{Token: v("token"), Account: v("account"), Name: strings.ToLower(v("name")), Domain: v("domain"), Link: v("link") == "1"}
	switch v("do") {
	case "put":
		accounts, err := s.Online.Accounts(r.Context(), ask.Token)
		if err != nil {
			s.showOnline(w, r, p, map[string]any{"Error": asNotice(err.Error()), "Name": ask.Name, "Domain": ask.Domain})
			return
		}
		known := false
		for _, a := range accounts {
			known = known || a.ID == ask.Account
		}
		if len(accounts) == 1 {
			ask.Account, known = accounts[0].ID, true
		}
		if !known {
			s.showOnline(w, r, p, map[string]any{"Accounts": accounts, "Name": ask.Name, "Domain": ask.Domain})
			return
		}
		if err := s.Online.Put(ask, p.actor()); err != nil {
			s.showOnline(w, r, p, map[string]any{"Error": asNotice(err.Error()), "Name": ask.Name, "Domain": ask.Domain})
			return
		}
		back(nil)
	case "renew":
		back(s.Online.Renew(ask, p.actor()))
	case "seen":
		s.Online.Seen()
		back(nil)
	case "stay":
		back(s.Online.Stay(p.actor()))
	default:
		back(errors.New("that is not something this screen does"))
	}
}
