// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/scim"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// Privileged changes that wait for a second administrator (internal/dual):
// proposed on the Team and All settings screens, decided on Team.

// Dual is where the requests are kept, and how the changes this package
// does not make itself are made.
type Dual struct {
	Store *dual.Store
	// Apply makes an approved change of a kind the admin has no part in
	// (the audit log's directory), as by, and says what whoever approved
	// it is to know of it beside its being made, or nothing: a move of the
	// audit log says which public keys check what was signed before it, as
	// `quilzo pending approve` does.
	Apply func(r dual.Request, by string) (string, error)
	// Decide records an approval of a request as person, with their
	// passkey's assertion over its hash (waiting.DualDecision), as the
	// command line's approvals record every approval
	// (approval.Approvals.Decide): the surface and the evidence kept beside
	// the store, and approval.decided in the audit log. Nil approves
	// nothing here; the request is approved at the console.
	Decide func(d approval.Decision, person approval.Person, proof approval.Proof, by Actor) (*approval.Decided, error)
	// Holds checks that an approved request's approval holds for it as it
	// is now (approval.Holds), before what it asked for is given.
	Holds func(r dual.Request) error
	// Raised tells whoever watches the site that somebody's access was
	// raised (the security contact), as approving it at the console does.
	// Nil tells nobody beyond the log.
	Raised func(b auth.Binding, r dual.Request)
}

// onlyAdministrator reports whether name is the only person who could
// approve, and may approve alone: nobody else administers the whole site,
// and no other administrator stopped being one in the last day
// (aloneRefusal), or the record of that cannot be read.
func (s *Server) onlyAdministrator(name string) bool {
	if !s.soleAdministrator(name) {
		return false
	}
	if s.Dual == nil || s.Dual.Store == nil {
		return true
	}
	rm, err := s.Dual.Store.Settling(time.Now())
	return err == nil && rm == nil
}

// soleAdministrator reports whether nobody but name administers the whole
// site now (dual.Administrators).
func (s *Server) soleAdministrator(name string) bool {
	if s.PolicyNow() == nil {
		return true
	}
	admins := dual.Administrators(s.PolicyNow())
	return len(admins) == 0 || (len(admins) == 1 && admins[strings.ToLower(name)])
}

// aloneRefusal is the removal that keeps name, the only administrator,
// from approving alone at now, or nil when they are not the only one or
// may.
func (s *Server) aloneRefusal(name string, now time.Time) *dual.Removal {
	if s.Dual == nil || s.Dual.Store == nil || !s.soleAdministrator(name) {
		return nil
	}
	rm, _ := s.Dual.Store.Settling(now)
	return rm
}

// refuseAlone records that the only administrator was refused approving
// alone, with the removal it follows and what they were approving, and is
// the refusal in words.
func (s *Server) refuseAlone(p principal, rm *dual.Removal, about map[string]string) string {
	detail := rm.Detail()
	maps.Copy(detail, about)
	detail["by"] = p.Name
	s.audit("dual.alone-refused", "/", detail)
	return aloneSentence(rm)
}

// aloneSentence is the refusal as a sentence on a screen.
func aloneSentence(rm *dual.Removal) string {
	why := rm.Refusal()
	return strings.ToUpper(why[:1]) + why[1:] + "."
}

// noteAdministrators is updatePolicy's note of an administrator removed
// (dual.Store.NoteAdministrators), for a server that keeps its policy in
// memory and has nothing else to note it.
func (s *Server) noteAdministrators(before map[string]bool) error {
	if s.Dual == nil || s.Dual.Store == nil {
		return nil
	}
	return s.Dual.Store.NoteAdministrators(before, dual.Administrators(s.PolicyNow()), time.Now())
}

// proposeSecond records a privileged change made on a screen. It reports
// whether to make it now, because the proposer is the only administrator,
// and otherwise what to tell them.
func (s *Server) proposeSecond(p principal, kind, what string, payload any, why string) (bool, string, error) {
	return s.proposeSecondFor(p, "", kind, what, payload, why)
}

// proposeSecondFor is proposeSecond for a way in for subject, approved
// alone also when subject is an administrator with no way in yet and the
// proposer the only other one (dual.FirstWayIn), as `quilzo auth enrol`
// approves it.
func (s *Server) proposeSecondFor(p principal, subject, kind, what string, payload any, why string) (bool, string, error) {
	if s.Dual == nil || s.Dual.Store == nil {
		return false, "", errors.New("this server keeps no requests for a second administrator, so this change cannot be made here")
	}
	now := time.Now()
	alone := s.onlyAdministrator(p.Name)
	first := !alone && subject != "" && s.firstWayIn(p.Name, subject, now)
	alone = alone || first
	r, err := s.Dual.Store.Propose(kind, what, payload, why, p.Name, alone, now)
	if err != nil {
		return false, "", err
	}
	detail := map[string]string{"by": p.Name, "request": r.ID, "kind": kind, "what": what}
	maps.Copy(detail, r.About())
	if alone {
		detail["alone"] = "true"
		if first {
			detail["first_way_in"] = "true"
		}
		s.audit("dual.approved", "/", detail)
		return true, "", nil
	}
	s.audit("dual.proposed", "/", detail)
	msg := fmt.Sprintf("%s waits for a second administrator, who approves it here (request %s).", what, r.ID)
	// The only administrator, whose request would have been approved as
	// they made it, a moment after another administrator was removed.
	if rm := s.aloneRefusal(p.Name, now); rm != nil {
		msg += " " + s.refuseAlone(p, rm, map[string]string{"request": r.ID, "kind": kind})
	}
	return false, msg, nil
}

// firstWayIn is dual.FirstWayIn for this server at now: subject has never
// been an administrator who could sign in, by a token or session
// (dual.WayIn), a passkey or single sign-on, and no administrator stopped
// being one in the last day.
func (s *Server) firstWayIn(asker, subject string, now time.Time) bool {
	if rm, err := s.Dual.Store.Settling(now); err != nil || rm != nil {
		return false
	}
	held := s.TokensNow() != nil && dual.WayIn(s.PolicyNow(), s.TokensNow().Snapshot(), subject, now)
	if s.Passkeys != nil {
		for _, c := range s.Passkeys.list() {
			if strings.EqualFold(c.Principal, subject) {
				held = true
			}
		}
	}
	if !dual.FirstWayIn(s.PolicyNow(), asker, subject, held || s.signsInBySSO(subject)) {
		return false
	}
	open, err := s.Dual.Store.OpenBy(asker, subject, now)
	return err == nil && len(open) == 0
}

// signsInBySSO reports whether an identity provider this server signs
// people in through could sign who in (dual.SingleSignOn). Providers that
// cannot be read are taken to.
func (s *Server) signsInBySSO(who string) bool {
	if s.SAML != nil && s.SAML.Providers != nil {
		all, err := s.SAML.Providers()
		if err != nil {
			return true
		}
		for _, c := range all {
			if dual.SAML(c.Domains).Covers(who) {
				return true
			}
		}
	}
	st := s.openID()
	return st.Unread != nil || st.Setup != nil && dual.OpenIDConnect(st.Setup.Claim, st.Setup.Domains).Covers(who)
}

// applyDual makes an approved change, as by, and says what Dual.Apply
// says of one the admin has no part in.
func (s *Server) applyDual(r dual.Request, by string) (string, error) {
	switch r.Kind {
	case dual.Grant:
		var ch dual.GrantChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return "", err
		}
		return "", s.changePolicy(func(p *auth.Policy) error {
			for _, b := range ch.Bindings {
				if err := p.Grant(b); err != nil {
					return err
				}
			}
			return nil
		})
	case dual.Setting:
		var ch dual.SettingChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return "", err
		}
		if s.Settings == nil {
			return "", errors.New("no configuration")
		}
		cfg, err := s.Settings.Load()
		if err != nil {
			return "", err
		}
		if err := cfg.Set(ch.Key, ch.Value, ch.Reason, r.By); err != nil {
			return "", err
		}
		return "", s.Settings.Save(cfg)
	case dual.Mapping:
		var ch dual.MappingChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return "", err
		}
		if s.SCIM == nil || s.SCIM.Map == nil {
			return "", errors.New("this server has no provisioning")
		}
		return "", s.SCIM.Map(ch.Group, ch.To, by)
	case dual.Token, dual.Enrol, dual.SCIMToken:
		// Issued to whoever asked: a token on the command line (quilzo
		// pending redeem), a link or a provisioning token there or on
		// People.
		return "", nil
	case dual.Elevate:
		b, err := dual.Raised(r)
		if err != nil {
			return "", err
		}
		if err := s.changePolicy(func(p *auth.Policy) error { return p.Grant(b) }); err != nil {
			return "", err
		}
		if s.Dual.Raised != nil {
			s.Dual.Raised(b, r)
		}
		return dual.RaisedWords(b), nil
	}
	if s.Dual.Apply == nil {
		return "", fmt.Errorf("request %s is a %s, which this server cannot make", r.ID, r.Kind)
	}
	return s.Dual.Apply(r, by)
}

type pendingRow struct {
	dual.Request
	Words                              string
	CanDecide, CanTakeBack, CanReceive bool
	// Gives is what receiving it gives, in words: the link or the token.
	// The button said "the link" for a provisioning token too, which gives
	// no link.
	Gives string
	// Mapping says this is a group mapped to make administrators, and
	// Tokens are the provisioning tokens approving it lets make them, or
	// TokensUnread why they could not be read.
	//
	// A token made while no group made administrators was made by one
	// person, rightly, and stays valid once such a mapping is approved;
	// whoever approved the mapping here could not see it.
	Mapping      bool
	Tokens       []scim.LiveToken
	TokensUnread string
	// Hash and Short are what approving it signs, and Challenge and
	// Approve the ceremony over it; Problem says why it cannot be approved
	// here instead.
	Hash, Short, Challenge, Approve, Problem string
	// Like says that whoever it is about reads like somebody else.
	Like string
}

// pendingRows are the requests waiting, for the Team screen, with what p
// may do about each.
func (s *Server) pendingRows(p principal, now time.Time) []pendingRow {
	if s.Dual == nil || s.Dual.Store == nil {
		return nil
	}
	pend, err := s.Dual.Store.Pending(now)
	if err != nil {
		return nil
	}
	alone := s.onlyAdministrator(p.Name)
	var out []pendingRow
	var tokens []scim.LiveToken
	var unread error
	read := false
	for _, r := range pend {
		// Whose it is to take back or receive is whose dual.Store says;
		// who may decide it is the store's own rule (dual.MayApprove), as
		// the waiting list asks it: raised access is never its asker's.
		mine := strings.EqualFold(r.By, p.Name)
		row := pendingRow{Request: r, Words: dual.StateWords(r, now),
			CanDecide: dual.MayApprove(r, p.Name, alone, now) == nil, CanTakeBack: mine,
			CanReceive: mine && r.Redeemable(now) && receivedHere(r),
			Gives:      map[bool]string{true: "the link", false: "the token"}[r.Kind == dual.Enrol],
			Like:       s.PolicyNow().ReadsLikeWords(r.Subject())}
		if row.CanDecide {
			if d, err := waiting.DualDecision(r); err != nil {
				row.Problem = err.Error()
			} else if s.Dual.Decide == nil {
				row.Problem = "This server approves nothing here: quilzo pending approve " + r.ID + " --surface " + string(d.Digest())
			} else {
				row.Hash = string(d.Digest())
				row.Short = seckit.Short(row.Hash)
				q := "?id=" + url.QueryEscape(r.ID)
				row.Challenge, row.Approve = "/people/pending/challenge"+q, "/people/pending/approve"+q
			}
		}
		if r.Kind == dual.Mapping {
			if !read {
				tokens, unread = s.liveTokens()
				read = true
			}
			row.Mapping, row.Tokens = true, tokens
			if unread != nil {
				row.TokensUnread = unread.Error()
			}
		}
		out = append(out, row)
	}
	return out
}

// mappedTokens is, for the only administrator who has just mapped a group
// to make administrators and so approved it alone, which provisioning
// tokens now make them, as People lists them under the request for a
// second administrator. Nothing waited, so nothing was shown, and a token
// made before any group made administrators went on working as a way to
// make them.
func (s *Server) mappedTokens() string {
	live, err := s.liveTokens()
	switch {
	case err != nil:
		return "This lets the provisioning token make administrators, and which tokens work could not be read: " +
			err.Error() + "."
	case len(live) == 0:
		return "No provisioning token works now; one made from now on asks a second administrator, when there is one."
	}
	words := make([]string, 0, len(live))
	for _, t := range live {
		words = append(words, t.Words())
	}
	return "This lets the provisioning token make administrators: " + strings.Join(words, "; ") +
		". If that is not who should hold it, revoke it here."
}

// liveTokens are the provisioning tokens that work now.
func (s *Server) liveTokens() ([]scim.LiveToken, error) {
	if s.SCIM == nil || s.SCIM.LiveTokens == nil {
		return nil, errors.New("this build cannot say which provisioning tokens work")
	}
	return s.SCIM.LiveTokens()
}

// handlePeoplePending approves, declines or withdraws a request.
func (s *Server) handlePeoplePending(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Dual == nil || s.Dual.Store == nil {
		http.NotFound(w, r)
		return
	}
	id, do := strings.TrimSpace(r.FormValue("id")), r.FormValue("do")
	now := time.Now()
	var req dual.Request
	var err error
	switch do {
	case "approve":
		// Posted by the form with the page's script off, which a passkey
		// cannot sign: the console's way is given, with the hash.
		line := "quilzo pending approve " + id
		if mine, err := s.Dual.Store.Get(id); err == nil {
			if d, err := waiting.DualDecision(mine); err == nil {
				line += " --surface " + string(d.Digest())
			}
		}
		s.withoutScript(w, r, p, line)
		return
	case "decline":
		req, err = s.Dual.Store.Decline(id, p.Name, now)
	case "withdraw":
		req, err = s.Dual.Store.Withdraw(id, p.Name, now)
	case "receive":
		s.receiveCredential(w, r, p, id, now)
		return
	default:
		err = errors.New("approve, decline or withdraw?")
	}
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	detail := decidedDetail(req)
	detail["by"] = p.Name
	s.audit(map[string]string{"decline": "dual.declined", "withdraw": "dual.withdrawn"}[do], "/", detail)
	s.peopleBack(w, r, req.What+": "+dual.StateWords(req, now)+".")
}

// decidedDetail is what the audit log records of a request decided, beside
// who decided it.
func decidedDetail(req dual.Request) map[string]string {
	detail := map[string]string{"request": req.ID, "kind": req.Kind, "what": req.What, "proposed_by": req.By}
	maps.Copy(detail, req.About())
	if req.Alone {
		detail["alone"] = "true"
	}
	if req.Surface != "" {
		detail["surface"] = string(req.Surface)
	}
	return detail
}

// handlePeoplePendingCeremony is the passkey ceremony over a request that
// waits for a second administrator: /people/pending/challenge asks for a
// challenge over the hash of the request as it is now
// (waiting.DualDecision), and /people/pending/approve takes the passkey's
// assertion over it, approves the request bound to that hash (dual.Bound)
// and makes the change.
//
// Approving was a button naming the request's ID, and the change made was
// whatever the request held when the click arrived.
func (s *Server) handlePeoplePendingCeremony(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	what := strings.TrimPrefix(r.URL.Path, "/people/pending/")
	if what != "challenge" && what != "approve" || s.Dual == nil || s.Dual.Store == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this is a ceremony endpoint and takes a POST", http.StatusMethodNotAllowed)
		return
	}
	if s.Dual.Decide == nil {
		writeJSONError(w, http.StatusServiceUnavailable, errors.New("this server approves no request here: use quilzo pending approve"))
		return
	}
	now := time.Now()
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	req, err := s.Dual.Store.Get(id)
	// Their own request, approved alone: not for a day after another
	// administrator stopped being one.
	if err == nil && auth.SamePerson(req.By, p.Name) {
		if rm := s.aloneRefusal(p.Name, now); rm != nil {
			err = refusedHere{s.refuseAlone(p, rm, map[string]string{"request": req.ID, "kind": req.Kind})}
		}
	}
	alone := s.onlyAdministrator(p.Name)
	if err == nil {
		err = dual.MayApprove(req, p.Name, alone, now)
	}
	var d approval.Decision
	if err == nil {
		d, err = waiting.DualDecision(req)
	}
	if what == "challenge" {
		if err != nil {
			dualError(w, err)
			return
		}
		s.startCeremony(w, r, p, approval.ForDecision, d.Digest())
		return
	}
	if !fromScript(r) {
		line := "quilzo pending approve " + id
		if err == nil {
			line += " --surface " + string(d.Digest())
		}
		s.withoutScript(w, r, p, line)
		return
	}
	if err != nil {
		dualError(w, err)
		return
	}
	var body ceremonyBody
	if err := readJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	proof, code, err := s.passkeyProof(r, p, approval.ForDecision, body)
	if err != nil {
		writeJSONError(w, code, err)
		return
	}
	decided, err := s.Dual.Decide(d, s.approver(p), approval.Proof{Passkey: proof}, p.actor())
	if err != nil {
		approvalError(w, err)
		return
	}
	// Held, as it stands when the approval is written, to the hash the
	// passkey signed: a request changed since the challenge is refused.
	req, err = s.Dual.Store.Approve(id, p.Name, alone, dual.Bound{Surface: decided.Surface, Evidence: decided.Evidence,
		Shows: waiting.DualShows}, now)
	if err != nil {
		dualError(w, err)
		return
	}
	said, aerr := s.applyDual(req, p.Name)
	detail := decidedDetail(req)
	detail["by"] = p.Name
	s.audit("dual.approved", "/", detail)
	msg := req.What + ": " + dual.StateWords(req, now) + ". Your passkey signed " + string(decided.Surface) + "."
	if aerr != nil {
		msg += " Making the change failed: " + aerr.Error()
	}
	if said != "" {
		msg += " " + said
	}
	if dual.Received(req.Kind) {
		if receivedHere(req) {
			msg += " " + req.By + " receives it here, within a day."
		} else {
			msg += " " + req.By + " receives it with quilzo pending redeem " + req.ID + ", within a day."
		}
	}
	key := "m"
	if aerr != nil {
		key = "e"
	}
	writeJSON(w, map[string]any{"surface": decided.Surface, "said": msg,
		"next": signFlash(s.flashKey, "/people?"+key+"="+url.QueryEscape(msg))})
}

// refusedHere is a refusal the screen has already put in words and
// recorded, as refuseAlone does.
type refusedHere struct{ msg string }

func (e refusedHere) Error() string { return e.msg }

// dualError answers a ceremony over a request that cannot be approved:
// one that is not there, not waiting, the caller's own, or changed since
// it was shown.
func dualError(w http.ResponseWriter, err error) {
	var here refusedHere
	switch {
	case errors.Is(err, dual.ErrNoRequest):
		writeJSONError(w, http.StatusNotFound, err)
	case errors.Is(err, dual.ErrChanged):
		writeJSONError(w, http.StatusConflict, err)
	case errors.Is(err, dual.ErrRefused), errors.As(err, &here):
		writeJSONError(w, http.StatusForbidden, err)
	default:
		writeJSONError(w, http.StatusUnprocessableEntity, err)
	}
}

// receivedHere reports whether an approved request is received on Team:
// an enrolment link, and a provisioning token asked for here. A token, and
// a provisioning token asked for on the command line for a number of days
// the screen cannot make, are received with quilzo pending redeem.
func receivedHere(r dual.Request) bool {
	switch r.Kind {
	case dual.Enrol:
		return true
	case dual.SCIMToken:
		var ch dual.SCIMTokenChange
		return json.Unmarshal(r.Payload, &ch) == nil && ch.Days == 0
	}
	return false
}

// receiveCredential gives whoever asked for an enrolment link or a
// provisioning token what they asked for, once another administrator has
// approved it, and only them.
func (s *Server) receiveCredential(w http.ResponseWriter, r *http.Request, p principal, id string, now time.Time) {
	// Asked before it is redeemed, so nothing is used up here that cannot
	// be given here.
	req, err := s.Dual.Store.Get(id)
	if err == nil && !receivedHere(req) {
		err = fmt.Errorf("request %s is not received here: quilzo pending redeem %s", req.ID, req.ID)
	}
	var ch dual.EnrolChange
	switch {
	case err != nil:
	case req.Kind == dual.Enrol && s.Enrol == nil:
		err = errors.New("this server was started without enrolment links")
	case req.Kind == dual.Enrol:
		if err = json.Unmarshal(req.Payload, &ch); err == nil && len(s.heldBy(ch.Principal)) == 0 {
			err = errors.New("a passkey would sign " + ch.Principal + " in to nothing now: they hold nothing here")
		}
	case s.SCIM == nil || s.SCIM.NewToken == nil:
		err = errors.New("this build has no provisioning")
	}
	// What is given is what was approved: the request as its approver
	// signed it, by that approver.
	if err == nil && s.Dual.Holds == nil {
		err = errors.New("this server cannot check the approval, so nothing is given here: quilzo pending redeem " + req.ID)
	} else if err == nil {
		err = s.Dual.Holds(req)
	}
	if err == nil {
		req, err = s.Dual.Store.Redeem(id, p.Name, now)
	}
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	detail := map[string]string{"by": p.Name, "request": req.ID, "kind": req.Kind, "approved_by": req.DecidedBy}
	maps.Copy(detail, req.About())
	s.audit("dual.redeemed", "/", detail)
	if req.Kind == dual.Enrol {
		s.giveEnrolLink(w, r, p, ch.Principal, req.DecidedBy, ch.For)
		return
	}
	made := scim.TokenMade{By: p.Name, Approval: scim.ByTwo, ApprovedBy: req.DecidedBy}
	if req.Alone {
		made = scim.TokenMade{By: p.Name, Approval: scim.Alone}
	}
	token, err := s.SCIM.NewToken(made)
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	// Shown in this response and never again, as on Provisioning.
	s.renderProvisioning(w, r, p, token)
}

// separation is the separation policy whose deciders a change to the
// access policy is noted against: the one declared beside the store, or
// the default, which also stands for one that cannot be read.
func (s *Server) separation() *approval.Policy {
	if s.Store != nil {
		if p, _, err := approval.LoadPolicy(s.Store.Root()); err == nil && p != nil {
			return p
		}
	}
	return approval.Default()
}
