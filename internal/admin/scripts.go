// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

// The scripts the site's people write, on a screen: each one's declaration,
// its code, what happens to it now, and approving or taking back for an
// administrator.
//
// What a person approves is what they read here. The approve form carries
// the digest of the declaration on the screen, and a script changed between
// reading and pressing is refused rather than approved unread. A script a
// model drafted says so, and under each script's code is what the lint saw
// in it, the lines to read twice; it never refuses anything.

// ScriptRow is one script as the screen shows it.
type ScriptRow struct {
	Name, Purpose, Runs, Consent, Digest string
	On, Connects                         []string
	// Loads is where it loads code from, unpinned; From the vendor's
	// address it is a copy of, and Vendor what the last check found.
	Loads        []string
	From, Vendor string
	// Two is whether approving it takes a second administrator.
	Two   bool
	Bytes int
	// State is what happens to it now, in words; Running is whether it runs
	// for anybody (or would once published, for the draft).
	State   string
	Running bool
	// Approved is whether an approval stands for it at all, current or not.
	Approved   bool
	ApprovedBy []string
	ApprovedAt *time.Time
	Problem    string
	Code       string
	Style      string
	// Drafted says a model wrote it, from its provenance record, or is
	// empty.
	Drafted string
	// Lint is what its code and declaration do that its reader should look
	// at: advice, never a refusal.
	Lint []site.LintFinding
}

// ScriptList is the site's scripts and whether any runs.
type ScriptList struct {
	// On is whether the site's scripts run at all; Off says what keeps them
	// off when they do not.
	On      bool
	Off     string
	Scripts []ScriptRow
}

// Scripts is the site's scripts, supplied by whatever wired this server.
type Scripts struct {
	// List is the scripts in the draft or as published.
	List func(draft bool, by Actor) (ScriptList, error)
	// Approve approves name as it is in the draft, if its digest is still
	// digest, and reports whether it is approved now or waits for a second
	// administrator.
	Approve func(name, digest, why string, by Actor) (bool, error)
	// Revoke takes an approval back.
	Revoke func(name string, by Actor) error
	// Fetch takes the vendor's copy of name into the draft, and reports
	// whether that changed it.
	Fetch func(name string, by Actor) (bool, error)
}

func (s *Server) handleScripts(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	draft := r.URL.Query().Get("published") == ""
	data := map[string]any{"Nav": "scripts", "Title": "Scripts", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"), "Draft": draft,
		"CanApprove": s.mayUse(p, auth.ActGrant, "/") && !p.Limits.ReadOnly, "CanFetch": !p.Limits.ReadOnly}
	if s.Scripts == nil || s.Scripts.List == nil {
		data["Unavailable"] = "This build was started without the site's scripts."
		s.render(w, r, "scripts.html", data)
		return
	}
	list, err := s.Scripts.List(draft, p.actor())
	if err != nil {
		data["Unavailable"] = err.Error()
		s.render(w, r, "scripts.html", data)
		return
	}
	data["List"] = list
	s.render(w, r, "scripts.html", data)
}

func (s *Server) handleScriptChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "takes a POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Taking a vendor's copy into the draft is an edit of the draft, which
	// an approval is then given to; approving and taking back are grants.
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	op := r.FormValue("op")
	need := auth.ActGrant
	if op == "fetch" {
		need = auth.ActEditDraft
	}
	if !s.can(w, r, p, need, "/") {
		return
	}
	if s.Scripts == nil || s.Scripts.Approve == nil || s.Scripts.Revoke == nil || s.Scripts.Fetch == nil {
		http.Error(w, "this build cannot change the site's scripts", http.StatusServiceUnavailable)
		return
	}
	back := func(k, msg string) {
		http.Redirect(w, r, "/scripts?"+k+"="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	name := strings.TrimSpace(r.FormValue("name"))
	switch op {
	case "fetch":
		changed, err := s.Scripts.Fetch(name, p.actor())
		switch {
		case err != nil:
			back("e", err.Error())
		case changed:
			back("m", "The vendor's copy of "+name+" is in the draft. Read it below, then approve it and publish.")
		default:
			back("m", "The draft's "+name+" is the vendor's copy already.")
		}
	case "approve":
		now, err := s.Scripts.Approve(name, strings.TrimSpace(r.FormValue("digest")),
			strings.TrimSpace(r.FormValue("reason")), p.actor())
		switch {
		case err != nil:
			back("e", err.Error())
		case now:
			back("m", name+" is approved as it is in the draft. It runs once it is published, while the site's scripts are on.")
		default:
			back("m", name+" waits for a second administrator, in Approvals: it runs on the page, or loads code nobody here approves.")
		}
	case "revoke":
		if err := s.Scripts.Revoke(name, p.actor()); err != nil {
			back("e", err.Error())
			return
		}
		back("m", name+" no longer runs.")
	default:
		back("e", "that is not a change this screen makes")
	}
}
