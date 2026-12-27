// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/member"
)

// The Members screen: the site's own accounts, as `quilzo member` shows
// them. Staff see that an account exists and can stop it signing in, erase
// it, or invite somebody; nothing here can sign in as a member, because
// nothing stored would let anybody.

// MembersAdmin is the site's accounts, as the admin reaches them.
type MembersAdmin struct {
	// Mode is site.members: off, open or invite.
	Mode func() string
	// Problem is why nobody can sign in at the site's address, or empty.
	Problem  func() string
	List     func() ([]member.Member, error)
	Sessions func(id string) int
	// The changes, each recorded under who made it.
	SetDisabled func(id string, disabled bool, by string) error
	Remove      func(id, by string) error
	Invite      func(by, note string, people int, roles []string) (string, member.Invite, error)
	// Roles is every role a rule of an app here names, and SetRoles gives an
	// account exactly these.
	Roles    func() []string
	SetRoles func(id string, roles []string, by string) error
	// Link is the address that opens the site's sign-up with a code filled
	// in, and empty where the site has no address yet.
	Link    func(code string) string
	Invites func() []member.Invite
	Revoke  func(hash, by string) error
}

type memberRow struct {
	ID, Name, Joined, Seen string
	Passkeys, Sessions     int
	Disabled               bool
	// Roles are those it has and those a rule names, each with whether it
	// has it, and Has the ones it has, in words.
	Roles []roleOf
	Has   string
}

type roleOf struct {
	Name string
	On   bool
}

// rolesOf is every role a rule names or an account has, for its form.
func rolesOf(named, has []string) (out []roleOf) {
	all := slices.Concat(named, has)
	slices.Sort(all)
	for _, r := range slices.Compact(all) {
		out = append(out, roleOf{r, slices.Contains(has, r)})
	}
	return out
}

type inviteRow struct {
	Hash, Short, By, Note, Until string
	People                       int
	Roles                        string
}

func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	s.renderMembers(w, r, p, "", 0)
}

// renderMembers draws the screen; code is an invitation just made, for so
// many people.
func (s *Server) renderMembers(w http.ResponseWriter, r *http.Request, p principal, code string, people int) {
	data := map[string]any{"Title": "Members", "Nav": "members", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"), "Code": code}
	if s.Members == nil || s.Members.List == nil {
		data["Unavailable"] = "This build was started without a place to keep accounts."
		s.render(w, r, "members.html", data)
		return
	}
	data["Mode"] = s.Members.Mode()
	if s.Members.Problem != nil {
		data["Problem"] = s.Members.Problem()
	}
	if code != "" {
		data["For"] = people
		if s.Members.Link != nil {
			if link := s.Members.Link(code); link != "" {
				data["Link"] = link
				data["Mail"] = template.URL("mailto:?" + strings.ReplaceAll(url.Values{"subject": {"Your invitation"},
					"body": {"Here is your invitation. Open this link and make a passkey:\n\n" + link + "\n"}}.Encode(), "+", "%20"))
			}
		}
	}
	all, err := s.Members.List()
	if err != nil && len(all) == 0 {
		data["Unavailable"] = "The accounts could not be read: " + err.Error()
		s.render(w, r, "members.html", data)
		return
	}
	if err != nil {
		data["Unread"] = "Some accounts could not be read and are not shown here: " + err.Error()
	}
	now := time.Now()
	var named []string
	if s.Members.Roles != nil {
		named = s.Members.Roles()
	}
	data["Roles"] = rolesOf(named, nil)
	var rows []memberRow
	for _, m := range all {
		rows = append(rows, memberRow{ID: m.ID, Name: m.Name,
			Joined: m.Created.Format("2 Jan 2006"), Seen: agoText(now.Sub(m.LastSeen)),
			Passkeys: len(m.Passkeys), Sessions: s.Members.Sessions(m.ID), Disabled: m.Disabled,
			Roles: rolesOf(named, m.Roles), Has: strings.Join(m.Roles, ", ")})
	}
	data["Rows"] = rows
	var invites []inviteRow
	for _, inv := range s.Members.Invites() {
		invites = append(invites, inviteRow{Hash: inv.Hash, Short: inv.Hash[:12], By: inv.By,
			Note: inv.Note, Until: inv.Expires.Format("2 Jan 2006"), People: max(inv.Left, 1), Roles: strings.Join(inv.Roles, ", ")})
	}
	data["Invites"] = invites
	s.render(w, r, "members.html", data)
}

// nobodyIn is whether people sign in to what was just published and none can
// yet: no account and no invitation, for somebody who may make one.
func (s *Server) nobodyIn(p principal) bool {
	if s.Members == nil || s.Members.List == nil || s.Members.Mode() == "off" ||
		p.Limits.ReadOnly || !s.allows(p, auth.ActGrant, "/") ||
		s.Members.Problem != nil && s.Members.Problem() != "" {
		return false
	}
	all, err := s.Members.List()
	return err == nil && len(all) == 0 && len(s.Members.Invites()) == 0
}

func (s *Server) handleMembersAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use the form", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this token is read-only", http.StatusForbidden)
		return
	}
	if s.Members == nil || s.Members.List == nil {
		http.Error(w, "this build keeps no accounts", http.StatusServiceUnavailable)
		return
	}
	back := func(key, msg string) {
		http.Redirect(w, r, "/members?"+url.Values{key: {msg}}.Encode(), http.StatusSeeOther)
	}
	id := r.FormValue("id")
	var err error
	switch r.FormValue("do") {
	case "disable":
		err = s.Members.SetDisabled(id, true, p.Name)
		if err == nil {
			back("m", "Disabled. Its sessions are ended and it cannot sign in.")
			return
		}
	case "enable":
		err = s.Members.SetDisabled(id, false, p.Name)
		if err == nil {
			back("m", "Enabled. It can sign in again.")
			return
		}
	case "roles":
		if err = s.Members.SetRoles(id, r.Form["role"], p.Name); err == nil {
			back("m", "Saved. It holds from the next page they open.")
			return
		}
	case "remove":
		if r.FormValue("confirm") != "remove" {
			back("e", "Nothing was removed: type remove to confirm.")
			return
		}
		err = s.Members.Remove(id, p.Name)
		if err == nil {
			back("m", "Removed, with its passkeys, recovery codes, sessions, posts and records.")
			return
		}
	case "invite":
		people, perr := strconv.Atoi(firstNonEmpty(strings.TrimSpace(r.FormValue("people")), "1"))
		if perr != nil {
			err = errors.New("say how many people it is for, as a number")
			break
		}
		code, _, ierr := s.Members.Invite(p.Name, r.FormValue("note"), people, r.Form["role"])
		if ierr == nil {
			// Shown in this response and never again, so not a redirect.
			s.renderMembers(w, r, p, code, people)
			return
		}
		err = ierr
	case "revoke":
		err = s.Members.Revoke(r.FormValue("hash"), p.Name)
		if err == nil {
			back("m", "The invitation is withdrawn.")
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	back("e", err.Error())
}
