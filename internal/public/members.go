// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// Accounts for a site's visitors.
//
// # What changes, and what does not
//
// The public server had no sessions and set no cookies: it served the same
// bytes to everybody, and the one thing it wrote was a form submission. With
// accounts on, it keeps who is signed in — and nothing else changes. Every
// page that is not for members is served exactly as before, to everybody,
// cacheable, with no cookie read; only /account and a members-only page look
// at the session at all.
//
// # The decisions
//
// Off unless site.members says "open" or "invite". Passkeys to sign in and
// recovery codes for a lost device: no passwords to leak and no mail server
// to need. A session is a random token in a __Host- cookie — HttpOnly,
// Secure, SameSite=Lax, this origin only — and only its hash is stored, so
// a copy of the store signs nobody in. Every change is a POST from this
// site's own pages, checked by Sec-Fetch-Site or Origin before anything is
// read. Sign-up, sign-in and recovery are rate limited per address.
//
// # Pages for members
//
// A page with members_only: true is left out of everything the public reads
// — the sitemap, feeds, search, the chatbot's knowledge, a static copy — by
// the same filter that applies a publish window, so no read path has to
// remember. Asked for by name, it is served to a signed-in member, privately
// and uncached, and to anybody else as a page that says it is for members.

// Members gives the public server its accounts. Nil, or a mode that is not
// open or invite, means there are none and /account is an ordinary address.
type Members struct {
	Store *member.Store
	// Mode is "open", anybody may make an account, or "invite", somebody
	// needs a code from the site's staff.
	Mode string
	// Party is this site as a passkey relying party: its domain and origin.
	Party webauthn.Party
	// Limit bounds sign-ups, sign-ins, new passkeys and recovery attempts
	// per address.
	Limit *throttle.Limiter
	// Lockout is smart lockout for a member's failing passkey: the places
	// it is tried from are locked out of the account, not the member
	// (internal/lockout).
	Lockout *lockout.Store
	// Audit records what happened to an account, by its random id. Never a
	// name: the audit log outlives an account, and an erased account must
	// not be readable there.
	Audit func(action, member, source string, ok bool)

	mu         sync.Mutex
	ceremonies map[string]ceremony
	// swept is when expired ceremonies were last let go. Every start used
	// to walk the whole map under mu, which every sign-up, sign-in and new
	// passkey waits on, so a loop of starts made each one slower than the
	// last: 600,000 held made a start hold the lock for 26ms.
	swept time.Time
}

// maxCeremonies bounds the passkey prompts held at once, from everywhere.
// Starting one is limited per address, but an address is one of millions
// to somebody with an IPv6 range, and the map is memory and the time a
// sweep takes. Ten thousand is a sign-in started every twelve
// milliseconds for the two minutes a prompt lasts, far past what a site
// sees from people.
const maxCeremonies = 10000

// errBusy is a new passkey prompt refused because maxCeremonies are held.
var errBusy = errors.New("too many passkey prompts in progress")

// ceremony is one passkey prompt in progress: server-side, single use and
// short-lived, so a challenge cannot be replayed or kept for later.
type ceremony struct {
	kind    string
	member  string
	name    string
	invite  string
	expires time.Time
}

// MemberCookie names the session cookie. __Host- makes the browser refuse
// it unless it is Secure, for this exact host, and for the whole path.
const MemberCookie = "__Host-qz_member"

// MembersOnlyField marks a page as for members.
const MembersOnlyField = "members_only"

//go:embed account.js
var accountJS string

func (st *Site) membersOn() bool {
	m := st.Members
	return m != nil && m.Store != nil && (m.Mode == "open" || m.Mode == "invite")
}

// signedIn is the member this request's session signs in, if any.
func (st *Site) signedIn(r *http.Request) (member.Member, bool) {
	if !st.membersOn() {
		return member.Member{}, false
	}
	c, err := r.Cookie(MemberCookie)
	if err != nil {
		return member.Member{}, false
	}
	m, err := st.Members.Store.SessionMember(c.Value)
	if err != nil {
		return member.Member{}, false
	}
	return m, true
}

// recovering is the member a recovery code's session is for: signed in to
// add a passkey and to nothing else (member.Session.Recovery).
func (st *Site) recovering(r *http.Request) (member.Member, bool) {
	if !st.membersOn() {
		return member.Member{}, false
	}
	c, err := r.Cookie(MemberCookie)
	if err != nil {
		return member.Member{}, false
	}
	m, err := st.Members.Store.RecoveringMember(c.Value)
	if err != nil {
		return member.Member{}, false
	}
	return m, true
}

// sameSite reports whether a request came from this site's own pages.
//
// Sec-Fetch-Site where the browser sends it, which every current one does;
// Origin otherwise (sameorigin.Check). A request with neither is refused,
// and so is one a person started by typing the address: it did not come
// from a page of this site, whatever else it is, and a member's form is
// only ever sent from one. Origin was compared with the site's origin as a
// string, so the site's own host in capitals was another site.
func (st *Site) sameSite(r *http.Request) bool {
	return sameorigin.Check(r, st.Members.Party.Origin, sameorigin.Policy{})
}

func (st *Site) audit(action, id string, r *http.Request, ok bool) {
	if st.Members.Audit != nil {
		st.Members.Audit(action, id, sourceOf(r), ok)
	}
}

// limited spends one attempt from this address and reports whether it was
// over the limit, having answered if so.
func (st *Site) limited(w http.ResponseWriter, r *http.Request) bool {
	l := st.Members.Limit
	if l == nil {
		return false
	}
	subj := throttle.Subject{Source: sourceOf(r)}
	if d := l.Take(subj); !d.Allowed {
		jsonError(w, http.StatusTooManyRequests,
			"Too many attempts from here. Wait a minute and try again.")
		return true
	}
	return false
}

func (st *Site) startCeremony(c ceremony) (string, error) {
	ch, err := webauthn.NewChallenge()
	if err != nil {
		return "", err
	}
	m := st.Members
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.ceremonies == nil {
		m.ceremonies = map[string]ceremony{}
	}
	// At most once a second, so the walk is bounded by maxCeremonies and
	// paid once a second, not once a start. An expired one kept a second
	// longer is still refused by takeCeremony.
	if now.Sub(m.swept) >= time.Second {
		for k, v := range m.ceremonies {
			if now.After(v.expires) {
				delete(m.ceremonies, k)
			}
		}
		m.swept = now
	}
	if len(m.ceremonies) >= maxCeremonies {
		return "", errBusy
	}
	c.expires = now.Add(webauthn.ChallengeLifetime)
	m.ceremonies[ch] = c
	return ch, nil
}

// takeCeremony returns a ceremony once, if it is the kind expected and has
// not expired.
func (st *Site) takeCeremony(challenge, kind string) (ceremony, bool) {
	m := st.Members
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.ceremonies[challenge]
	delete(m.ceremonies, challenge)
	if !ok || c.kind != kind || time.Now().After(c.expires) {
		return ceremony{}, false
	}
	return c, true
}

// ceremonyRefused answers a passkey prompt that could not be started.
func ceremonyRefused(w http.ResponseWriter, err error) {
	if errors.Is(err, errBusy) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusServiceUnavailable,
			"Too many people are signing in just now. Wait a minute and try again.")
		return
	}
	jsonError(w, http.StatusInternalServerError, "Something went wrong. Try again.")
}

// setSession gives the browser the session it has just been signed in to,
// and ends the one it had: replaced in the browser and left in force, the
// old one was good for as long as a session is, out of its person's reach.
func (st *Site) setSession(w http.ResponseWriter, r *http.Request, token string) {
	if c, err := r.Cookie(MemberCookie); err == nil {
		st.Members.Store.EndSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: MemberCookie, Value: token, Path: "/",
		MaxAge:   int(member.SessionMax / time.Second),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// fresh reports whether this browser's session was signed in to a moment
// ago (member.Store's Fresh), which changing how an account is signed in to
// asks for.
func (st *Site) fresh(r *http.Request) bool {
	c, err := r.Cookie(MemberCookie)
	return err == nil && st.Members.Store.Fresh(c.Value)
}

// proveFirst is what a member is told who signed in a while ago.
const proveFirst = "Use your passkey once more first, so that nobody else at this browser can do this."

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: MemberCookie, Value: "", Path: "/",
		MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	replyJSON(w, code, map[string]string{"error": msg})
}

func replyJSON(w http.ResponseWriter, code int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		jsonError(w, http.StatusBadRequest, "That request could not be read.")
		return false
	}
	return true
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// account answers /account and everything under it.
func (st *Site) account(w http.ResponseWriter, r *http.Request) {
	if !st.membersOn() {
		// An ordinary address when there are no accounts, so a page called
		// "account" on a site without them is still served.
		st.page(w, r)
		return
	}
	switch {
	case r.URL.Path == "/account" || r.URL.Path == "/account/":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET")
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		m, ok := st.signedIn(r)
		v := accountView{Member: m, SignedIn: ok, Done: r.URL.Query().Get("done")}
		if !ok {
			v.Member, v.Recovering = st.recovering(r)
		}
		st.renderAccount(w, v, http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	if !st.sameSite(r) {
		http.Error(w, "this can only be done from this site's own pages",
			http.StatusForbidden)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/account/") {
	case "signup/start":
		st.signupStart(w, r)
	case "signup/finish":
		st.signupFinish(w, r)
	case "signin/start":
		st.signinStart(w, r)
	case "signin/finish":
		st.signinFinish(w, r)
	case "passkey/start":
		st.passkeyStart(w, r)
	case "passkey/finish":
		st.passkeyFinish(w, r)
	default:
		st.accountForm(w, r, strings.TrimPrefix(r.URL.Path, "/account/"))
	}
}

func (st *Site) signupStart(w http.ResponseWriter, r *http.Request) {
	if st.limited(w, r) {
		return
	}
	if _, until, off := st.shielded("signup"); off {
		st.resting(w, r, "Making an account", until)
		return
	}
	var in struct{ Name, Invite string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := member.ValidName(in.Name); err != nil {
		jsonError(w, http.StatusUnprocessableEntity, err.Error()+".")
		return
	}
	if st.Members.Mode == "invite" {
		if err := st.Members.Store.CheckInvite(in.Invite); err != nil {
			jsonError(w, http.StatusUnprocessableEntity,
				"That invitation code is not valid. Ask whoever invited you for a new one.")
			return
		}
	}
	ch, err := st.startCeremony(ceremony{kind: "signup", name: in.Name, invite: in.Invite})
	if err != nil {
		ceremonyRefused(w, err)
		return
	}
	handle := make([]byte, 16)
	_, _ = rand.Read(handle)
	replyJSON(w, http.StatusOK, map[string]any{
		"challenge": ch,
		"rp":        map[string]string{"id": st.Members.Party.ID, "name": st.siteName()},
		"user":      map[string]string{"id": b64(handle), "name": in.Name, "displayName": in.Name},
	})
}

type registrationIn struct {
	Challenge string `json:"challenge"`
	Label     string `json:"label"`
	webauthn.Registration
}

func (st *Site) signupFinish(w http.ResponseWriter, r *http.Request) {
	if _, until, off := st.shielded("signup"); off {
		st.resting(w, r, "Making an account", until)
		return
	}
	var in registrationIn
	if !readJSON(w, r, &in) {
		return
	}
	c, ok := st.takeCeremony(in.Challenge, "signup")
	if !ok {
		jsonError(w, http.StatusUnprocessableEntity, "That took too long. Start again.")
		return
	}
	cred, err := st.Members.Party.Register(in.Challenge, in.Registration)
	if err != nil {
		st.audit("member.signup", "", r, false)
		jsonError(w, http.StatusUnprocessableEntity, passkeyRefusal(err, "That passkey could not be checked. Start again."))
		return
	}
	// An invitation is spent only now and with the account, so a prompt
	// somebody closed, or a disk that is full, does not cost them theirs.
	var m member.Member
	var codes []string
	if st.Members.Mode == "invite" {
		m, codes, err = st.Members.Store.CreateInvited(c.name, cred, c.invite)
	} else {
		m, codes, err = st.Members.Store.Create(c.name, cred)
	}
	if errors.Is(err, member.ErrNoCode) {
		jsonError(w, http.StatusUnprocessableEntity, "That invitation has been used or has expired.")
		return
	}
	if err != nil {
		st.audit("member.signup", "", r, false)
		jsonError(w, http.StatusUnprocessableEntity, forVisitor(err)+".")
		return
	}
	token, err := st.Members.Store.StartSession(m.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Your account was made, but you are not signed in. Sign in with your passkey.")
		return
	}
	st.setSession(w, r, token)
	st.audit("member.signup", m.ID, r, true)
	// Where they signed up from is a place they use.
	if st.Members.Lockout != nil {
		_, _ = st.Members.Lockout.Succeed(m.ID, sourceOf(r), time.Now())
	}
	replyJSON(w, http.StatusOK, map[string]any{"codes": codes, "file": st.codesFile(m.Name, codes)})
}

// signinStart is where a sign-in is counted against its address, as a
// sign-up is counted where it starts. It was not limited at all: anybody
// could ask for challenges in a loop, each one held for two minutes, and
// only the finish was counted. Counted here and not again at the finish,
// so one sign-in is one attempt: a finish needs a challenge only a start
// makes, and takes it once, so the finishes are bounded by the starts.
func (st *Site) signinStart(w http.ResponseWriter, r *http.Request) {
	if st.limited(w, r) {
		return
	}
	ch, err := st.startCeremony(ceremony{kind: "signin"})
	if err != nil {
		ceremonyRefused(w, err)
		return
	}
	replyJSON(w, http.StatusOK, map[string]string{"challenge": ch, "rpId": st.Members.Party.ID})
}

func (st *Site) signinFinish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge string `json:"challenge"`
		webauthn.Assertion
	}
	if !readJSON(w, r, &in) {
		return
	}
	// One answer for every failure: which part failed would tell somebody
	// probing whether a credential belongs to an account here.
	refuse := func(id string) {
		st.audit("member.signin", id, r, false)
		jsonError(w, http.StatusUnauthorized, "That passkey did not sign you in.")
	}
	if _, ok := st.takeCeremony(in.Challenge, "signin"); !ok {
		jsonError(w, http.StatusUnprocessableEntity, "That took too long. Start again.")
		return
	}
	credID, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.ID, "="))
	if err != nil {
		refuse("")
		return
	}
	m, cred, err := st.Members.Store.ByCredential(credID)
	if err != nil {
		refuse("")
		return
	}
	// Refused with the same answer as any failure: a lockout said as one
	// would tell somebody holding a credential id that it is an account's.
	src := sourceOf(r)
	if st.Members.Lockout != nil {
		if d, lerr := st.Members.Lockout.Check(m.ID, src, time.Now()); lerr == nil && !d.Allowed {
			st.audit("member.signin-held", m.ID, r, false)
			refuse(m.ID)
			return
		}
	}
	used, err := st.Members.Party.Verify(cred, in.Challenge, in.Assertion)
	if err == nil && !m.Disabled {
		// Written before a session is started, and checked again against
		// the counter held now (member.Store.Used): another sign-in with
		// this key recorded since it was read is refused as a counter that
		// went back, and a counter that is not written leaves the clone
		// check comparing against a number that never moves.
		if uerr := st.Members.Store.Used(m.ID, used); uerr != nil {
			if !errors.Is(uerr, webauthn.ErrCounterWentBack) {
				// The store failed, which says nothing against the key.
				refuse(m.ID)
				return
			}
			err = uerr
		}
	}
	if errors.Is(err, webauthn.ErrUserNotVerified) && !m.Disabled {
		// Said as itself, because the signature verified: this is the
		// member's own key, and they need to know what it is missing.
		st.audit("member.signin", m.ID, r, false)
		jsonError(w, http.StatusUnauthorized, noUserVerification)
		return
	}
	// A counter that went back is refused like any failure, and is on the
	// record as what it is, as a passkey of staff's is (internal/admin): the
	// one sign WebAuthn gives that the credential was copied off its
	// authenticator. It was recorded as a failed sign-in and nothing else,
	// the line a stranger's guess at a credential id leaves.
	if errors.Is(err, webauthn.ErrCounterWentBack) {
		st.audit("member.passkey-counter-refused", m.ID, r, false)
	}
	if err != nil || m.Disabled {
		if err != nil && st.Members.Lockout != nil {
			if _, ev, lerr := st.Members.Lockout.Fail(m.ID, src, time.Now()); lerr == nil && ev != lockout.NoEvent {
				st.audit("member."+string(ev), m.ID, r, false)
			}
		}
		refuse(m.ID)
		return
	}
	if st.Members.Lockout != nil {
		if since, lerr := st.Members.Lockout.Succeed(m.ID, src, time.Now()); lerr == nil {
			_ = st.Members.Store.FailedBefore(m.ID, since)
		}
	}
	token, err := st.Members.Store.StartSession(m.ID)
	if err != nil {
		refuse(m.ID)
		return
	}
	st.setSession(w, r, token)
	st.audit("member.signin", m.ID, r, true)
	replyJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (st *Site) passkeyStart(w http.ResponseWriter, r *http.Request) {
	m, ok := st.signedIn(r)
	recovering := false
	if !ok {
		m, ok = st.recovering(r)
		recovering = ok
	}
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Sign in first.")
		return
	}
	if !recovering && !st.fresh(r) {
		// The script asks for the passkey and starts again.
		replyJSON(w, http.StatusForbidden, map[string]any{"error": proveFirst, "prove": true})
		return
	}
	// Counted like a sign-in, for the same reason: each start holds a
	// prompt, and a member in a loop would otherwise fill them for
	// everybody.
	if st.limited(w, r) {
		return
	}
	ch, err := st.startCeremony(ceremony{kind: "add", member: m.ID})
	if err != nil {
		ceremonyRefused(w, err)
		return
	}
	var exclude []string
	for _, c := range m.Passkeys {
		exclude = append(exclude, b64(c.ID))
	}
	handle := make([]byte, 16)
	_, _ = rand.Read(handle)
	replyJSON(w, http.StatusOK, map[string]any{
		"challenge": ch, "exclude": exclude,
		"rp":   map[string]string{"id": st.Members.Party.ID, "name": st.siteName()},
		"user": map[string]string{"id": b64(handle), "name": m.Name, "displayName": m.Name},
	})
}

func (st *Site) passkeyFinish(w http.ResponseWriter, r *http.Request) {
	m, ok := st.signedIn(r)
	recovering := false
	if !ok {
		m, ok = st.recovering(r)
		recovering = ok
	}
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Sign in first.")
		return
	}
	var in registrationIn
	if !readJSON(w, r, &in) {
		return
	}
	c, ok := st.takeCeremony(in.Challenge, "add")
	if !ok || c.member != m.ID {
		jsonError(w, http.StatusUnprocessableEntity, "That took too long. Start again.")
		return
	}
	cred, err := st.Members.Party.Register(in.Challenge, in.Registration)
	if err != nil {
		jsonError(w, http.StatusUnprocessableEntity, passkeyRefusal(err, "That passkey could not be checked. Start again."))
		return
	}
	cred.Label = clipLabel(in.Label)
	if err := st.Members.Store.AddPasskey(m.ID, cred); err != nil {
		jsonError(w, http.StatusUnprocessableEntity, forVisitor(err)+".")
		return
	}
	st.audit("member.passkey-added", m.ID, r, true)
	// The new passkey is what a recovery was for: the code's session ends
	// and an ordinary one begins, as a sign-in with that passkey would.
	if recovering {
		if c, err := r.Cookie(MemberCookie); err == nil {
			st.Members.Store.EndSession(c.Value)
		}
		token, err := st.Members.Store.StartSession(m.ID)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "The passkey was added. Sign in with it.")
			return
		}
		st.setSession(w, r, token)
		st.audit("member.recovered", m.ID, r, true)
	}
	replyJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// noUserVerification is what a member hears when their passkey was only
// touched. A passkey here is both factors at once only when the device asks
// for its PIN, fingerprint or face, and a browser that is asked to will
// offer to set one up.
const noUserVerification = "Your passkey has to ask for your PIN, fingerprint or face, " +
	"and this one did not. Set one up on it (your browser offers to) and try again."

// passkeyRefusal is the member's answer to a passkey that was not accepted:
// what to do when it lacked user verification, otherwise the general one.
func passkeyRefusal(err error, general string) string {
	if errors.Is(err, webauthn.ErrUserNotVerified) {
		return noUserVerification
	}
	return general
}

func clipLabel(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return s
}

// accountForm handles the account page's ordinary forms.
func (st *Site) accountForm(w http.ResponseWriter, r *http.Request, action string) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	back := func(done string) {
		http.Redirect(w, r, "/account?done="+done, http.StatusSeeOther)
	}
	if action == "recover" {
		if st.limited(w, r) {
			return
		}
		m, err := st.Members.Store.Recover(r.PostFormValue("code"))
		if err != nil {
			st.audit("member.recover", "", r, false)
			st.renderAccount(w, accountView{Problem: "That recovery code did not work. " +
				"Each code works once; check it and try another."}, http.StatusUnauthorized)
			return
		}
		// A session for adding a passkey and nothing else: a code is one
		// factor, written down, and what it opens is bound to a new passkey
		// before it is used for anything.
		token, err := st.Members.Store.StartRecoverySession(m.ID)
		if err != nil {
			st.renderAccount(w, accountView{Problem: "That account cannot be signed in to."},
				http.StatusForbidden)
			return
		}
		st.setSession(w, r, token)
		st.audit("member.recover", m.ID, r, true)
		// The member proved themselves another way, so their passkeys work
		// again from everywhere.
		if st.Members.Lockout != nil {
			if held, _ := st.Members.Lockout.Unlock(m.ID, time.Now()); held {
				st.audit("member.unlocked", m.ID, r, true)
			}
		}
		back("recovered")
		return
	}
	if action == "signout" {
		if _, rec := st.recovering(r); rec {
			if c, err := r.Cookie(MemberCookie); err == nil {
				st.Members.Store.EndSession(c.Value)
			}
			clearSession(w)
			back("signed-out")
			return
		}
	}

	m, ok := st.signedIn(r)
	if !ok {
		back("signed-out")
		return
	}
	store := st.Members.Store
	switch action {
	case "passkey/remove", "codes", "delete":
		if !st.fresh(r) {
			st.renderAccount(w, accountView{Member: m, SignedIn: true, Prove: true,
				Problem: proveFirst + " Nothing was changed."}, http.StatusForbidden)
			return
		}
	}
	switch action {
	case "signout":
		if c, err := r.Cookie(MemberCookie); err == nil {
			store.EndSession(c.Value)
		}
		clearSession(w)
		st.audit("member.signout", m.ID, r, true)
		back("signed-out")
	case "signout-all":
		store.EndSessions(m.ID)
		clearSession(w)
		st.audit("member.signout-all", m.ID, r, true)
		back("signed-out")
	case "name":
		if err := store.Rename(m.ID, r.PostFormValue("name")); err != nil {
			m.Name = r.PostFormValue("name")
			st.renderAccount(w, accountView{Member: m, SignedIn: true,
				Problem: forVisitor(err) + "."}, http.StatusUnprocessableEntity)
			return
		}
		back("renamed")
	case "passkey/remove":
		id, err := base64.RawURLEncoding.DecodeString(r.PostFormValue("id"))
		if err == nil {
			err = store.RemovePasskey(m.ID, id)
		}
		if err != nil {
			st.renderAccount(w, accountView{Member: m, SignedIn: true,
				Problem: removeProblem(err)}, http.StatusUnprocessableEntity)
			return
		}
		// What it signed in to ends with it: a passkey is taken away because
		// the phone it was on is lost, and the phone stayed signed in.
		st.endOthers(r, m.ID)
		st.audit("member.passkey-removed", m.ID, r, true)
		back("passkey-removed")
	case "codes":
		codes, err := store.NewRecoveryCodes(m.ID)
		st.audit("member.recovery-codes", m.ID, r, err == nil)
		if codes == nil {
			st.renderAccount(w, accountView{Member: m, SignedIn: true,
				Problem: "New codes could not be made just now. The codes you have still work. Please try again later."},
				http.StatusInternalServerError)
			return
		}
		if now, gerr := store.Get(m.ID); gerr == nil {
			m = now
		}
		view := accountView{Member: m, SignedIn: true, Codes: codes, CodesFile: st.codesFile(m.Name, codes)}
		if err != nil {
			view.Problem = "These codes work, and one or more of your old ones could not be stopped. Make new codes again to stop them."
		}
		// Shown in this response and never again, so not a redirect.
		st.renderAccount(w, view, http.StatusOK)
	case "post/delete":
		if !st.boardsOn() {
			http.NotFound(w, r)
			return
		}
		if err := st.Boards.Store.Remove(r.PostFormValue("id"), m.ID); err != nil {
			st.renderAccount(w, accountView{Member: m, SignedIn: true,
				Problem: "That post could not be deleted: it is not one of yours."}, http.StatusUnprocessableEntity)
			return
		}
		back("post-deleted")
	case "delete":
		if strings.TrimSpace(strings.ToLower(r.PostFormValue("confirm"))) != "delete" {
			st.renderAccount(w, accountView{Member: m, SignedIn: true,
				Problem: "Type delete to confirm. Nothing was deleted."}, http.StatusUnprocessableEntity)
			return
		}
		// What they wrote first, so a failure part-way leaves an account
		// that can try again rather than posts nobody can delete. Their
		// records too: an account deleted leaves nothing of what they
		// kept here.
		var err error
		if st.boardsOn() {
			_, err = st.Boards.Store.RemoveAuthor(m.ID)
		}
		// A post that cannot be read may be anybody's: no reason to keep
		// the account, and on the record for the staff to finish.
		var damaged *board.UnreadError
		if errors.As(err, &damaged) {
			err = nil
		}
		deleted := false
		if err == nil {
			deleted, err = st.forgetMember(m.ID, func() error { return store.Delete(m.ID) })
		}
		if !deleted {
			http.Error(w, "your account could not be deleted with everything it keeps, so it is kept; try again", http.StatusInternalServerError)
			return
		}
		said := "deleted"
		if damaged != nil {
			st.audit("member.posts-unread", m.ID, r, false)
			said = "deleted-unsure"
		}
		if err != nil {
			// The account is gone and something sent as it went could not
			// be erased after it: on the record, for the staff to erase.
			st.ownedAudit("memberdata.erase", m.ID, "", false)
			said = "deleted-unsure"
		}
		if l := st.Members.Lockout; l != nil {
			// The networks they signed in from.
			if err := l.Forget(m.ID); err != nil {
				st.audit("member.places-kept", m.ID, r, false)
				said = "deleted-unsure"
			}
		}
		clearSession(w)
		st.audit("member.deleted", m.ID, r, true)
		back(said)
	default:
		http.NotFound(w, r)
	}
}

// endOthers signs a member out everywhere but in this browser.
func (st *Site) endOthers(r *http.Request, id string) {
	if c, err := r.Cookie(MemberCookie); err == nil {
		st.Members.Store.EndOtherSessions(id, c.Value)
	}
}

func removeProblem(err error) string {
	if errors.Is(err, member.ErrNotFound) {
		return "That passkey is not on this account."
	}
	return forVisitor(err) + "."
}

func (st *Site) siteName() string {
	if st.Name != "" {
		return st.Name
	}
	return "this site"
}

// -- the page ---------------------------------------------------------------

type accountView struct {
	Member   member.Member
	SignedIn bool
	// Recovering is a recovery code's session, which may add a passkey.
	Recovering bool
	Done       string
	Problem    string
	// Prove offers the passkey prompt beside the problem (proveFirst).
	Prove bool
	Codes []string
	// CodesFile saves them (codesFile).
	CodesFile template.URL
	// Filled in by renderAccount.
	Site, Invite, Nonce, Message string
	MemberPages                  []memberPage
	// Records are the collections they keep records in (memberdata.go).
	Records  []memberPage
	Passkeys []passkeyRow
	Posts    []postRow
}

type postRow struct {
	ID, Board, Href, Excerpt, When string
	Waiting                        bool
}

type memberPage struct{ Title, Href string }

type passkeyRow struct{ ID, Label, Added, Used string }

// doneMessages are the only things a redirect can make the page say, so the
// address cannot be used to put words on it.
var doneMessages = map[string]string{
	"recovered":       "The recovery code worked, and will not work again. Add a new passkey now: until you do, that is all this does, for fifteen minutes.",
	"signed-out":      "You are signed out.",
	"renamed":         "Your name is changed.",
	"passkey-added":   "The passkey is added.",
	"passkey-removed": "The passkey is removed, and everywhere else you were signed in is signed out.",
	"deleted":         "Your account is deleted, with its passkeys, recovery codes, sessions, posts and records. Nothing about it is kept.",
	"deleted-unsure": "Your account is deleted, with its passkeys, recovery codes and sessions. Something that may be yours " +
		"could not be read or erased. The people who run this site have it in their log, to finish by hand.",
	"post-held":    "Your post is waiting for a person to read it. It is listed below until then.",
	"post-deleted": "Your post is deleted.",
}

func (st *Site) renderAccount(w http.ResponseWriter, v accountView, status int) {
	v.Site = st.siteName()
	v.Message = doneMessages[v.Done]
	if st.Members.Mode == "invite" {
		v.Invite = "yes"
	}
	if v.SignedIn {
		v.MemberPages = st.memberPages()
		v.Records = st.ownedCollections(readerOf(v.Member))
		for _, c := range v.Member.Passkeys {
			row := passkeyRow{ID: b64(c.ID), Label: c.Label,
				Added: time.Unix(c.CreatedAt, 0).UTC().Format("2 January 2006")}
			if c.LastUsed > 0 {
				row.Used = time.Unix(c.LastUsed, 0).UTC().Format("2 January 2006")
			}
			v.Passkeys = append(v.Passkeys, row)
		}
		if st.boardsOn() {
			titles := map[string]string{}
			if set, err := st.Boards.Set(); err == nil {
				for _, b := range set.Boards {
					titles[b.Name] = b.Title
				}
			}
			for _, p := range st.Boards.Store.ByAuthor(v.Member.ID) {
				href := "/" + p.Thread
				if p.Thread == st.indexName() {
					href = "/"
				}
				ex := []rune(p.Body)
				if len(ex) > 120 {
					ex = append(ex[:120], '…')
				}
				title := titles[p.Board]
				if title == "" {
					title = p.Board
				}
				v.Posts = append(v.Posts, postRow{ID: p.ID, Board: title, Href: href,
					Excerpt: string(ex), When: p.Created.Format("2 January 2006"),
					Waiting: p.State == board.Held})
			}
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "same-origin")
	if n, err := newNonce(); err == nil {
		v.Nonce = n
		allowScript(h, "'nonce-"+n+"'")
	}
	st.writeNative(w, status, "/account", v.SignedIn, accountTemplate, map[string]any{"V": v,
		"Icon": template.HTML(st.iconLink())})
}

// memberPages are the pages for members, by title, for the account page:
// the navigation is built for everybody and leaves them out.
func (st *Site) memberPages() []memberPage {
	pages, err := st.membersOnlyPages()
	if err != nil {
		return nil
	}
	var out []memberPage
	for name, body := range pages {
		title := name
		if m, ok := body.(map[string]any); ok {
			if t, ok := m["title"].(string); ok && strings.TrimSpace(t) != "" {
				title = t
			}
		}
		out = append(out, memberPage{Title: title, Href: "/" + name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

func (st *Site) accountScript(w http.ResponseWriter, r *http.Request) {
	if !st.membersOn() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(accountJS))
}

// membersOnlyGate answers a members-only page for somebody not signed in.
func (st *Site) membersOnlyGate(w http.ResponseWriter, path string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	st.writeNative(w, http.StatusForbidden, path, false, gateTemplate, map[string]any{"Site": st.siteName(), "Next": path,
		"Icon": template.HTML(st.iconLink())})
}

var accountTemplate = template.Must(template.New("account").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .V.Codes}}Save your recovery codes{{else if .V.SignedIn}}Your account{{else if .V.Recovering}}Add a passkey{{else}}Sign in{{end}} — {{.V.Site}}</title>
<meta name="robots" content="noindex">
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{.Icon}}</head>
<body class="qz-ask qz-account" data-account="/account"><main>
<p class="qz-home"><a href="/">{{.V.Site}}</a></p>
{{if .V.Message}}<p class="qz-notice" role="status">{{.V.Message}}</p>{{end}}
{{if .V.Problem}}<p class="qz-problem" role="alert">{{.V.Problem}}</p>{{end}}
{{if .V.Prove}}<p><button type="button" id="signin-button" class="qz-button">Use your passkey</button></p>{{end}}
<p id="account-msg" class="qz-status" role="status"></p>
{{if .V.Codes}}
<h1 id="account-h" tabindex="-1">Save your recovery codes</h1>
{{template "codes" .V}}
{{else if .V.SignedIn}}
<h1>Hello, {{.V.Member.Name}}</h1>
{{with .V.Member.FailedBefore}}<p class="qz-notice" role="status">{{.}} failed sign-in{{if ne . 1}}s{{end}} to your account came before your last one. If {{if eq . 1}}it was{{else}}they were{{end}} not you, your passkey kept {{if eq . 1}}it{{else}}them{{end}} out.</p>{{end}}
{{if .V.MemberPages}}<section class="qz-turn" aria-labelledby="pages-h">
  <h2 id="pages-h">For members</h2>
  <ul>{{range .V.MemberPages}}<li><a href="{{.Href}}">{{.Title}}</a></li>{{end}}</ul>
</section>{{end}}
{{if .V.Records}}<section class="qz-turn" aria-labelledby="records-h">
  <h2 id="records-h">Your records</h2>
  <ul>{{range .V.Records}}<li><a href="{{.Href}}">{{.Title}}</a></li>{{end}}</ul>
</section>{{end}}
{{if .V.Posts}}<section class="qz-turn" aria-labelledby="posts-h">
  <h2 id="posts-h">Your posts</h2>
  <ul class="qz-keys">{{range .V.Posts}}<li><span><a href="{{.Href}}#comments">{{.Board}}</a>, {{.When}}{{if .Waiting}} <strong>waiting for a person</strong>{{end}}<br><span class="qz-small">{{.Excerpt}}</span></span>
    <form method="post" action="/account/post/delete"><input type="hidden" name="id" value="{{.ID}}"><button type="submit" class="qz-button-quiet">Delete<span class="qz-sr"> this post</span></button></form></li>{{end}}</ul>
</section>{{end}}
<section class="qz-turn" aria-labelledby="keys-h">
  <h2 id="keys-h">Your passkeys</h2>
  <ul class="qz-keys">{{range .V.Passkeys}}<li><strong>{{.Label}}</strong> <span class="qz-small">added {{.Added}}{{if .Used}}, last used {{.Used}}{{end}}</span>
    <form method="post" action="/account/passkey/remove" data-prove><input type="hidden" name="id" value="{{.ID}}"><button type="submit" class="qz-button-quiet">Remove<span class="qz-sr"> {{.Label}}</span></button></form></li>{{end}}</ul>
  <p><label for="passkey-label">Name for a new passkey</label><br>
  <input id="passkey-label" maxlength="40" placeholder="My laptop"></p>
  <p><button type="button" id="add-passkey" class="qz-button">Add a passkey</button></p>
</section>
<section class="qz-turn" aria-labelledby="rec-h">
  <h2 id="rec-h">Recovery codes</h2>
  <p>{{.V.Member.Recovery}} unused. Making new ones replaces them all.</p>
  <form method="post" action="/account/codes" data-prove><button type="submit" class="qz-button-quiet">Make new recovery codes</button></form>
</section>
<section class="qz-turn" aria-labelledby="name-h">
  <h2 id="name-h">Your name</h2>
  <form method="post" action="/account/name"><label for="name">Shown as</label><br>
    <input id="name" name="name" value="{{.V.Member.Name}}" maxlength="40" required>
    <button type="submit" class="qz-button-quiet">Save</button></form>
</section>
<section class="qz-turn" aria-labelledby="out-h">
  <h2 id="out-h">Signing out</h2>
  <form method="post" action="/account/signout" class="qz-inline"><button type="submit" class="qz-button">Sign out</button></form>
  <form method="post" action="/account/signout-all" class="qz-inline"><button type="submit" class="qz-button-quiet">Sign out everywhere</button></form>
</section>
<section class="qz-turn qz-danger" aria-labelledby="del-h">
  <h2 id="del-h">Delete your account</h2>
  <p>Deletes your account, its passkeys, recovery codes, sessions and records, now and for good.</p>
  <form method="post" action="/account/delete" data-prove><label for="confirm">Type <strong>delete</strong> to confirm</label><br>
    <input id="confirm" name="confirm" autocomplete="off" required>
    <button type="submit" class="qz-button-quiet">Delete my account</button></form>
</section>
{{else if .V.Recovering}}
<h1 id="account-h">Add a new passkey, {{.V.Member.Name}}</h1>
<section class="qz-turn" aria-labelledby="new-key-h">
  <h2 id="new-key-h">Your new passkey</h2>
  <p>Your recovery code opened your account for this one step. Once your device has made a passkey, you are signed in with it as usual.</p>
  <p><label for="passkey-label">Name for the new passkey</label><br>
  <input id="passkey-label" maxlength="40" placeholder="My laptop"></p>
  <p><button type="button" id="add-passkey" class="qz-button">Add a passkey</button></p>
  <form method="post" action="/account/signout" class="qz-inline"><button type="submit" class="qz-button-quiet">Stop and sign out</button></form>
</section>
<noscript><p class="qz-problem">Passkeys are a feature of your browser that a page reaches with JavaScript, so adding one needs it switched on.</p></noscript>
{{else}}
<h1 id="account-h" tabindex="-1">Sign in to {{.V.Site}}</h1>
<section class="qz-turn" aria-labelledby="in-h">
  <h2 id="in-h">With a passkey</h2>
  <p>Your device signs you in with your fingerprint, face or screen lock. There is no password.</p>
  <p><button type="button" id="signin-button" class="qz-button">Sign in with a passkey</button></p>
</section>
<section class="qz-turn" aria-labelledby="up-h">
  <h2 id="up-h">New here?</h2>
  <form id="signup-form" method="get" action="/account">
    <p><label for="signup-name">The name others will see</label><br>
    <input id="signup-name" name="name" maxlength="40" required autocomplete="nickname"></p>
    {{if .V.Invite}}<p><label for="signup-invite">Invitation code</label><br>
    <input id="signup-invite" name="invite" required autocomplete="off" spellcheck="false"></p>{{end}}
    <p><button type="submit" class="qz-button">Create an account with a passkey</button></p>
  </form>
</section>
{{template "codes" .V}}
<section class="qz-turn" aria-labelledby="rc-h">
  <h2 id="rc-h">Lost your passkey?</h2>
  <form method="post" action="/account/recover"><label for="code">A recovery code</label><br>
    <input id="code" name="code" autocomplete="off" spellcheck="false" required>
    <button type="submit" class="qz-button-quiet">Sign in with it</button></form>
</section>
<noscript><p class="qz-problem">Passkeys are a feature of your browser that a page reaches with JavaScript, so signing in here needs it switched on.</p></noscript>
{{end}}
<p class="qz-small">An account here is a name and the passkeys that sign you in. Nothing else is kept, and deleting it deletes all of it.</p>
</main>
<script src="/account.js" nonce="{{.V.Nonce}}" defer></script>
</body></html>
{{- /* The codes, on the page that makes new ones and, filled in by the script,
after joining. The two buttons need the script and stay hidden without it; the
file does not, being in the page already, and nor does the browser's Print. */ -}}
{{define "codes"}}<section id="account-codes" class="qz-turn" aria-labelledby="account-h"{{if not .Codes}} hidden{{end}}>
  <p>Each one signs you in once if you lose your passkeys. Keep them somewhere safe; they are not shown again{{if and .Codes (not .Problem)}}, and the old ones no longer work{{end}}.</p>
  <ol id="account-code-list" class="qz-codes">{{range .Codes}}<li>{{.}}</li>{{end}}</ol>
  <div class="qz-actions"><button type="button" id="codes-copy" class="qz-button-quiet" hidden>Copy them</button>
  <a id="codes-file" class="qz-button-quiet" download="recovery-codes.txt" href="{{.CodesFile}}">Save as a file</a>
  <button type="button" id="codes-print" class="qz-button-quiet" hidden>Print</button></div>
  <noscript><p class="qz-small">To print them, choose Print in your browser's menu.</p></noscript>
  <p id="codes-msg" class="qz-status" role="status"></p>
  <p class="qz-actions"><a class="qz-button" href="/account">I have saved them</a></p>
</section>{{end}}`))

// codesFile is a member's recovery codes as a file to keep, written into the
// link that saves it: the codes go nowhere to become one, and it works where
// nothing runs.
func (st *Site) codesFile(member string, codes []string) template.URL {
	var b strings.Builder
	fmt.Fprintf(&b, "Recovery codes of %s for %s\r\n", member, st.siteName())
	if st.BaseURL != "" {
		b.WriteString(strings.TrimSuffix(st.BaseURL, "/") + "/account\r\n")
	}
	b.WriteString("\r\n")
	for i, c := range codes {
		fmt.Fprintf(&b, "%d. %s\r\n", i+1, c)
	}
	b.WriteString("\r\nEach one signs you in once if you lose your passkeys. Keep this somewhere safe.\r\n")
	return template.URL("data:text/plain;charset=utf-8," + url.PathEscape(b.String())) // #nosec G203 -- every character outside the letters and digits is escaped
}

var gateTemplate = template.Must(template.New("gate").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>For members — {{.Site}}</title>
<meta name="robots" content="noindex">
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{.Icon}}</head>
<body class="qz-ask"><main>
<p class="qz-home"><a href="/">{{.Site}}</a></p>
<h1>This page is for members</h1>
<p class="qz-small">Sign in with your passkey: your fingerprint, your face or a PIN. If you have no account yet, the next page says how to get one.</p>
<p><a class="qz-button" href="/account?next={{.Next}}">Sign in</a></p>
</main></body></html>`))
