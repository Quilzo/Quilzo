// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Your own account, and only your own.
//
// The split here is the whole design: a person may change how this looks to
// them and may end their own sessions, and may not change what they are
// allowed to do. That second half is not a limitation to be worked around —
// self-service privilege escalation is the shape of most access-control
// failures, and the way it usually arrives is a profile page that lets
// somebody edit one field too many.
//
// So the screen is in three parts, and the middle one is deliberately
// read-only:
//
//	what you may do        read-only, with the rule that decided it
//	your sessions          you can end any of your own, including this one
//	how this looks to you  yours entirely, stored in a cookie
//
// A display name is the one piece of information about a person this stores,
// because "dana" is a principal and a policy is written in terms of it, while
// "Dana Okonkwo" is what a colleague reading an audit log needs. Changing it
// changes a label and nothing else — which is why it is safe to let people do
// it, and why the principal itself is not editable here at any level.

// Profile is the person-supplied part of an account.
type Profile struct {
	// Load holds display names, keyed by principal.
	Load func() (map[string]PersonDetails, error)
	// Change changes one person's details as they are stored when it is
	// made. Saving everybody's as this screen had read them lost what
	// somebody else saved meanwhile, and wrote one person over everybody
	// when the file could not be read.
	Change func(name string, change func(*PersonDetails)) error
}

// PersonDetails is what somebody may say about themselves.
//
// Deliberately short. Every field here is data this system did not need before
// and now stores about a person, which is a privacy cost paid per field — so
// each one has to earn its place, and "what shall I call you" and "where can a
// colleague reach you" are the two that do.
type PersonDetails struct {
	// DisplayName is shown beside the principal. Never instead of it: an audit
	// record that says "Dana Okonkwo" and not which principal acted is an
	// audit record that cannot be checked against the policy.
	DisplayName string `json:"display_name,omitempty"`
	// Contact is free text — a room, a handle, a rota. Not validated as an
	// email address, because validating it would imply mail is sent to it,
	// and nothing is: the mail this program sends goes to the addresses set
	// for it, such as the security contact.
	Contact string `json:"contact,omitempty"`
	// UpdatedAt is when they last changed it.
	UpdatedAt int64 `json:"updated_at,omitempty"`
	// Looked is when one person at their own computer last looked at what
	// customers sent, by the screen: what came since is new to them.
	Looked map[string]Sitting `json:"looked,omitempty"`
}

// MaxDetail bounds a self-supplied field.
//
// A limit rather than none, because these are rendered on a screen an
// administrator reads, and an unbounded field somebody controls is a way to
// make that screen unreadable for everybody else.
const MaxDetail = 120

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}

	if r.Method == http.MethodPost {
		s.saveProfile(w, r, p)
		return
	}

	// What this person may do, resolved against the policy as written rather
	// than inferred from their role. A role is a rung; a binding can be
	// scoped to a subtree, or a deny — and only Evaluate knows.
	//
	// Asked at the root and wherever they hold something, and through this
	// session, as every screen asks (allows). Asked at "/" alone, an
	// analyst, administrator of /@security, and an author of /blog were told
	// they may do nothing; asked of the person and not the credential, an
	// administrator signed in with a reader's token was told they may grant.
	type permission struct {
		Action  string
		Allowed bool
		Reason  string
		Where   string
	}
	places := s.heldPlaces(p.Name)
	var may []permission
	for _, a := range auth.Actions() {
		row := permission{Action: string(a)}
		var where []string
		for i, at := range places {
			d := s.PolicyNow().Evaluate(p.Name, a, at)
			ok, why := d.Allowed, d.Reason
			if ok {
				if err := auth.CheckGranted(d, p.Role, p.Scope, p.Limits, a, at); err != nil {
					ok, why = false, "this session cannot: "+err.Error()
				}
			}
			switch {
			case ok && !row.Allowed:
				row.Allowed, row.Reason = true, why
				where = append(where, at)
			case ok:
				where = append(where, at)
			case i == 0:
				row.Reason = why
			}
		}
		row.Where = strings.Join(where, ", ")
		may = append(may, row)
	}

	// Their own sessions, and nobody else's. The people screen is where an
	// administrator sees everybody; this is where a person sees themselves,
	// and the filter is the difference.
	type session struct {
		ID, Role, Resource string
		Issued, Expires    int64
		Current            bool
	}
	var mine []session
	here := s.currentTokenID(r)
	if s.TokensNow() != nil {
		for _, t := range s.TokensNow().Snapshot() {
			if t.Principal != p.Name || t.Revoked {
				continue
			}
			mine = append(mine, session{
				ID: t.ID, Role: string(s.carries(t)), Resource: t.Resource,
				Issued: t.CreatedAt, Expires: t.ExpiresAt,
				// Marked, so ending a session is a decision rather than a
				// surprise. Signing yourself out of a list of eight identical
				// rows is how somebody locks themselves out.
				Current: here != "" && t.ID == here,
			})
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].Issued > mine[j].Issued })

	details := PersonDetails{}
	if s.Profile != nil && s.Profile.Load != nil {
		if all, err := s.Profile.Load(); err == nil {
			details = all[p.Name]
		}
	}

	s.render(w, r, "profile.html", map[string]any{
		"Nav": "profile", "Title": "You", "Principal": p,
		"Details": details, "May": may, "Sessions": mine,
		"TabGroups": tabGroups(s.arrangement(r, p), r.URL.Query().Get("moved")),
		"Message":   r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
	})
}

// heldPlaces is the root and every resource somebody holds a live grant
// on, where what they may do is asked.
func (s *Server) heldPlaces(name string) []string {
	out := []string{"/"}
	seen := map[string]bool{"/": true}
	now := time.Now()
	for _, b := range s.PolicyNow().Snapshot() {
		if b.Principal != name || b.Deny || !b.Live(now) || seen[b.Resource] {
			continue
		}
		seen[b.Resource] = true
		out = append(out, b.Resource)
	}
	return out
}

// holding is what the access policy grants somebody, in their own words:
// "admin on /@security, reader on /@log". Each rung no higher than their
// credential carries, because the credential is what acts: an
// administrator signed in with a reader's token holds reader here.
//
// The profile named the session's role as the role somebody held, and the
// menu said "Signed in as" it. A session carries the highest role held
// anywhere, as a cap (auth.Policy.Highest), so an analyst, administrator of
// /@security only, was told they held admin. Empty when the policy names
// them nowhere, and the screens then say the session's role as before.
func (s *Server) holding(p principal) string {
	if s.PolicyNow() == nil {
		return ""
	}
	now := time.Now()
	var out []string
	seen := map[string]bool{}
	for _, b := range s.PolicyNow().Snapshot() {
		if b.Principal != p.Name || b.Deny || !b.Live(now) {
			continue
		}
		what := string(b.Permission)
		if what == "" {
			r := b.Role
			if p.Role.Valid() && !p.Role.AtLeast(r) {
				r = p.Role
			}
			what = string(r)
		}
		h := what + " on " + b.Resource
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	held := strings.Join(out, ", ")
	if held != "" && p.Scope != "" && p.Scope != "/" {
		held += "; this credential reaches " + p.Scope + " only"
	}
	return held
}

// arrangement is the person's navigation order, as rows with move buttons.
type navRow struct {
	Key, Label, Group string
	First, Last       bool
}

// tabGroup is one group of tabs on You, closed unless it holds the tab that
// was just moved: sixty-odd rows open at once made the page six screens long.
type tabGroup struct {
	Name string
	Rows []navRow
	Open bool
}

// tabGroups gathers the rows under their groups, in the order the groups
// first appear.
func tabGroups(rows []navRow, moved string) []tabGroup {
	var out []tabGroup
	at := map[string]int{}
	for _, row := range rows {
		i, ok := at[row.Group]
		if !ok {
			i = len(out)
			at[row.Group] = i
			out = append(out, tabGroup{Name: row.Group})
		}
		out[i].Rows = append(out[i].Rows, row)
		if moved != "" && row.Key == moved {
			out[i].Open = true
		}
	}
	return out
}

func (s *Server) arrangement(r *http.Request, p principal) []navRow {
	ordered := applyOrder(subjectsOf(visibleTo(s, p)), storedOrder(r))

	// First and last within a place, because that is the boundary a move
	// respects. Without it the buttons at the edges do nothing and look
	// broken rather than disabled.
	count := map[string]int{}
	seen := map[string]int{}
	for _, sub := range ordered {
		count[sub.Screens[0].Group]++
	}
	out := make([]navRow, 0, len(ordered))
	for _, sub := range ordered {
		place := sub.Screens[0].Group
		seen[place]++
		out = append(out, navRow{
			Key: sub.Key, Label: sub.Screens[0].Label, Group: place,
			First: seen[place] == 1, Last: seen[place] == count[place],
		})
	}
	return out
}

// saveProfile records what somebody says about themselves.
func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request, p principal) {
	if s.Profile == nil || s.Profile.Change == nil {
		s.profileRedirect(w, r, "", "this build cannot store profile details")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	// Keyed by the authenticated principal, taken from the session and never
	// from the form. A profile screen that accepts "which account am I editing"
	// as a parameter is a profile screen that edits somebody else's.
	display := clip(strings.TrimSpace(r.FormValue("display_name")), MaxDetail)
	contact := clip(strings.TrimSpace(r.FormValue("contact")), MaxDetail)
	if err := s.Profile.Change(p.Name, func(d *PersonDetails) {
		d.DisplayName, d.Contact, d.UpdatedAt = display, contact, time.Now().Unix()
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "profile.update", "/"+p.Name, map[string]string{
		"display_name": display})
	s.profileRedirect(w, r, "saved", "")
}

// handleSessionEnd revokes one of the caller's own sessions.
//
// Separate from the administrator's revoke on the people screen, and gated on
// the token belonging to the person asking rather than on a role. Somebody
// with no administrative permission at all must still be able to end a session
// they think has been taken — making that an administrator's job means it
// happens tomorrow.
func (s *Server) handleSessionEnd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id := r.FormValue("id")

	// Ownership is checked here and not taken from the form. The id names a
	// token; whether it is yours is a fact about the store.
	owned := false
	for _, t := range s.TokensNow().Snapshot() {
		if t.ID == id && t.Principal == p.Name {
			owned = true
			break
		}
	}
	if !owned {
		// Not found rather than forbidden: telling somebody that a token
		// exists and belongs to another person is telling them something.
		s.profileRedirect(w, r, "", "you have no session with that identifier")
		return
	}
	n, err := s.endToken(id)
	if err != nil {
		s.profileRedirect(w, r, "", err.Error())
		return
	}
	if n == 0 {
		s.profileRedirect(w, r, "", "that session had already ended")
		return
	}
	s.auditPub(p, "session.end", "/"+p.Name, map[string]string{"session": id})

	// Ending the session you are using signs you out, which is the honest
	// outcome — leaving the cookie in place would mean a revoked credential
	// that still works until the next request notices.
	if s.currentTokenID(r) == "" {
		// The credential on this request no longer authenticates, which means
		// it was the one just revoked. Clearing the cookie is the honest
		// outcome; leaving it would be a revoked credential that still looks
		// signed in until the next request notices.
		s.handleSignOut(w, r)
		return
	}
	s.profileRedirect(w, r, plural2(n, "that session has ended",
		"that session and the ones minted from it have ended"), "")
}

// currentTokenID is the id of the credential this request arrived with.
//
// Resolved by authenticating it rather than by comparing strings, because the
// secret is never stored — only its hash is — so the only way to know which
// row a presented credential is, is to present it. Empty when there is none or
// when it no longer authenticates, and the second case is the useful one: it
// is how ending your own session is detected.
func (s *Server) currentTokenID(r *http.Request) string {
	raw := presentedToken(r)
	if raw == "" || s.TokensNow() == nil {
		return ""
	}
	t, err := s.TokensNow().Authenticate(raw, time.Now())
	if err != nil {
		return ""
	}
	return t.ID
}

// presentedToken is the raw credential on this request, if there is one.
func presentedToken(r *http.Request) string {
	if t, scheme := auth.Presented(r.Header.Get("Authorization")); scheme == "Bearer" {
		return t
	}
	if c, err := r.Cookie("quilzo_token"); err == nil {
		return c.Value
	}
	return ""
}

func clip(s string, n int) string { return plaintext.Clip(s, n, "") }

func (s *Server) profileRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/profile"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
