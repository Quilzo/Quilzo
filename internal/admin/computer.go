// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/helper"
)

// Computer is the Your computer screen (internal/helper), which is one screen
// with two halves. Online, where Quilzo has no computer of its own, a computer
// is joined and taken away; on a computer, an online Quilzo is helped, and
// what it may have done here is ticked.
type Computer struct {
	// Line answers the computers themselves: they have no session, and each
	// request is signed with its pair's key. It is nil on a computer.
	Line   http.Handler
	Joined func() ([]helper.Shown, error)
	Code   func(by Actor) (code string, ends time.Time, err error)
	Remove func(id string, by Actor) (name string, err error)

	// The rest are nil online.
	Helping func() ([]Helped, error)
	// Can are the things that may be ticked, with why one cannot be done here.
	Can   func() []ComputerThing
	Peek  func(ctx context.Context, address, code string) (helper.Office, error)
	Join  func(ctx context.Context, address, code string, may []string, by Actor) (site string, err error)
	Let   func(id string, may []string, by Actor) error
	Leave func(ctx context.Context, id string, by Actor) (site string, err error)
}

// Helped is an online Quilzo this computer helps.
type Helped struct {
	helper.Pair
	// Up says it is being asked for work now, and Why why it is not.
	Up  bool
	Why string
}

// ComputerThing is one thing to tick.
type ComputerThing struct {
	helper.Thing
	WhyNot string
	On     bool
}

const computerPath = "/computer"

func declareComputer() {
	registerScreens(screens{
		module: "computer",
		routes: []screenRoute{
			{computerPath, (*Server).handleComputer},
			{computerPath + "/change", (*Server).handleComputerChange},
		},
		nav: []navEntry{{
			destination: destination{Key: "computer", Label: "Your computer", Path: computerPath, Group: "Settings",
				Doc: "settings", Needs: auth.ActGrant},
			icon: "devices",
			also: []string{"help out", "home computer", "local models", "join", "pair", "commands", "browser", "desktop", "laptop"},
		}},
	})
}

// Here reports whether somebody signed in did something here within
// helper.After, which is how long a computer is kept on the line for them.
func (s *Server) Here() bool {
	return time.Since(time.Unix(0, s.lastHere.Load())) < helper.After
}

func (s *Server) handleComputer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	q := r.URL.Query()
	s.showComputer(w, r, p, map[string]any{"Message": q.Get("m"), "Error": q.Get("e")})
}

func (s *Server) showComputer(w http.ResponseWriter, r *http.Request, p principal, data map[string]any) {
	data["Nav"], data["Title"], data["Principal"], data["Address"] = "computer", "Your computer", p, s.ownOrigin(r)
	c := s.Computer
	var err error
	switch {
	case c == nil:
		data["Off"] = true
	case c.Line != nil:
		data["Online"] = true
		data["Joined"], err = c.Joined()
	default:
		var helping []Helped
		if helping, err = c.Helping(); len(helping) > 0 {
			type row struct {
				Helped
				Things []ComputerThing
			}
			var rows []row
			for _, h := range helping {
				rows = append(rows, row{h, ticked(c.Can(), h.May)})
			}
			data["Helping"] = rows
		}
	}
	if err != nil {
		data["Error"] = err.Error()
	}
	s.render(w, r, "computer.html", data)
}

func ticked(all []ComputerThing, may []string) []ComputerThing {
	for i := range all {
		all[i].On = slices.Contains(may, all[i].ID)
	}
	return all
}

func (s *Server) handleComputerChange(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	c := s.Computer
	if c == nil || p.Limits.ReadOnly {
		s.showComputer(w, r, p, map[string]any{"Error": "a read-only session changes nothing here"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	back := func(said string, err error) {
		k := "m"
		if err != nil {
			k, said = "e", err.Error()
		}
		http.Redirect(w, r, computerPath+"?"+k+"="+url.QueryEscape(said), http.StatusSeeOther)
	}
	op, id := r.PostFormValue("op"), r.PostFormValue("id")
	address, code := strings.TrimSpace(r.PostFormValue("address")), strings.TrimSpace(r.PostFormValue("code"))
	switch {
	case op == "code" && c.Code != nil:
		secret, ends, err := c.Code(p.actor())
		if err != nil {
			back("", err)
			return
		}
		// In this answer and nowhere else: not in an address, which is kept in
		// a history, and not kept here to be shown again.
		w.Header().Set("Cache-Control", "no-store")
		s.showComputer(w, r, p, map[string]any{"Code": secret, "Ends": ends})
	case op == "remove" && c.Remove != nil:
		name, err := c.Remove(id, p.actor())
		back(name+" is taken away. Whatever it was doing has ended.", err)
	case op == "look" && c.Peek != nil:
		o, err := c.Peek(ctx, address, code)
		if err != nil {
			s.showComputer(w, r, p, map[string]any{"Error": err.Error(), "At": address})
			return
		}
		at, _ := helper.Address(address)
		s.showComputer(w, r, p, map[string]any{"Asking": o, "At": at, "Typed": code, "Things": c.Can()})
	case op == "join" && c.Join != nil:
		site, err := c.Join(ctx, address, code, r.PostForm["may"], p.actor())
		back("This computer helps "+site+" now.", err)
	case op == "let" && c.Let != nil:
		back("Saved. It holds from now on.", c.Let(id, r.PostForm["may"], p.actor()))
	case op == "leave" && c.Leave != nil:
		site, err := c.Leave(ctx, id, p.actor())
		if site != "" && err != nil {
			back("This computer does not help "+site+" any more. It could not be told, so take the computer away there too.", nil)
			return
		}
		back("This computer does not help "+site+" any more.", err)
	default:
		back("Choose what to do.", nil)
	}
}
