// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/sameorigin"
)

// Being reminded, on one's own device, of the days in what is one's own
// (memberdata.Remind).
//
// Where an app keeps something with such a day, its page has a button for it.
// Pressed, the browser asks, and what the site keeps is the browser's address
// with the name of the session it was pressed in. The owner's part sends each
// morning (cmd/quilzo, appremind.go), to a session that still goes on: signing
// out stops it, and so does every other way a session ends.

//go:embed appremind.js
var remindJS string

var remindHash = hashSource(remindJS)

func remindScript() string { return "<script>" + remindJS + "</script>\n" }

// appRemind is the button on a page.
type appRemind struct{ Key, Says string }

// remindsOn reports whether a page has a part that reminds people of a day.
func (st *Site) remindsOn(body any) bool {
	return st.Push != nil && st.Push.Subs != nil && slices.ContainsFunc(appOn(body), func(name string) bool {
		c, ok := st.ownedCollection(name)
		return ok && c.Remind != nil
	})
}

func (st *Site) remindButton(c *memberdata.Collection, m member.Member) *appRemind {
	if m.ID == "" || c.Remind == nil || st.Push == nil || st.Push.Subs == nil {
		return nil
	}
	fl, _ := c.Field(c.Remind.On)
	when := "In the morning of"
	switch n := c.Remind.Before; {
	case n == 1:
		when = "In the morning, the day before"
	case n > 1:
		when = fmt.Sprintf("In the morning, %d days before", n)
	}
	return &appRemind{Key: st.Push.Key,
		Says: fmt.Sprintf("%s “%s”, while you are signed in here.", when, strings.TrimRight(fl.Label, " :.?"))}
}

// sessionName is what this request's session is kept under, while it signs
// somebody in.
func (st *Site) sessionName(r *http.Request) string {
	if _, in := st.signedIn(r); !in {
		return ""
	}
	c, err := r.Cookie(MemberCookie)
	if err != nil {
		return ""
	}
	return member.SessionName(c.Value)
}

// pushState says what a browser is sent here, to that browser: its address is
// known to nobody else.
func (st *Site) pushState(w http.ResponseWriter, r *http.Request) {
	p := st.Push
	if p == nil || p.Subs == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !sameorigin.Check(r, st.BaseURL, sameorigin.Policy{}) {
		http.Error(w, "this is asked from this site's own page", http.StatusForbidden)
		return
	}
	var in pushRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil || in.Endpoint == "" {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	var says struct {
		News bool `json:"news"`
		Mine bool `json:"mine"`
	}
	held, err := p.Subs.Get(in.Endpoint)
	if err != nil {
		http.Error(w, "that could not be read just now", http.StatusInternalServerError)
		return
	}
	if held != nil {
		says.News = !held.Only
		says.Mine = held.Session != "" && held.Session == st.sessionName(r)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(says)
}
