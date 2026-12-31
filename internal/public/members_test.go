// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webauthn"
)

const memberOrigin = "https://example.org"

// device is a passkey authenticator, as a browser would drive one.
type device struct {
	key   *ecdsa.PrivateKey
	id    []byte
	count uint32
	// flags replaces present-and-verified when it is not zero.
	flags byte
}

func newDevice(t *testing.T) *device {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &device{key: k, id: id, count: 1}
}

func (d *device) authData() []byte {
	sum := sha256.Sum256([]byte("example.org"))
	flags := byte(0x05)
	if d.flags != 0 {
		flags = d.flags
	}
	out := append(append([]byte{}, sum[:]...), flags)
	return binary.BigEndian.AppendUint32(out, d.count)
}

func clientData(kind, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge,
		"origin": memberOrigin, "crossOrigin": false})
	return b
}

func (d *device) registration(t *testing.T, challenge string) map[string]any {
	t.Helper()
	spki, err := x509.MarshalPKIXPublicKey(d.key.Public())
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]any{"challenge": challenge, "id": enc(d.id),
		"clientDataJSON":    enc(clientData("webauthn.create", challenge)),
		"authenticatorData": enc(d.authData()), "publicKey": enc(spki),
		"algorithm": webauthn.AlgES256}
}

func (d *device) assertion(t *testing.T, challenge string) map[string]any {
	t.Helper()
	d.count++
	cd := clientData("webauthn.get", challenge)
	ad := d.authData()
	sum := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, d.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]any{"challenge": challenge, "id": enc(d.id),
		"clientDataJSON": enc(cd), "authenticatorData": enc(ad), "signature": enc(sig)}
}

// visitor is a browser: it keeps its cookies and says where it came from.
type visitor struct {
	t      *testing.T
	st     *Site
	cookie string
	// site is what the browser reports in Sec-Fetch-Site.
	site string
	// from is the address it connects from, when not the usual one.
	from string
}

func (v *visitor) do(method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
	return v.send(method, path, bytes.NewReader(body), ctype)
}

func (v *visitor) send(method, path string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = "203.0.113.9:4000"
	if v.from != "" {
		req.RemoteAddr = v.from
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if v.site != "" {
		req.Header.Set("Sec-Fetch-Site", v.site)
	}
	if v.cookie != "" {
		req.AddCookie(&http.Cookie{Name: MemberCookie, Value: v.cookie})
	}
	w := httptest.NewRecorder()
	v.st.Handler().ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.Name == MemberCookie {
			v.cookie = c.Value
			if c.MaxAge < 0 {
				v.cookie = ""
			}
		}
	}
	return w
}

func (v *visitor) json(path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	b, _ := json.Marshal(body)
	w := v.do(http.MethodPost, path, b, "application/json")
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func (v *visitor) form(path string, values url.Values) *httptest.ResponseRecorder {
	return v.do(http.MethodPost, path, []byte(values.Encode()), "application/x-www-form-urlencoded")
}

var memberSiteParty = webauthn.Party{ID: "example.org", Origin: memberOrigin}

// memberID is the account the visitor is signed in to.
func (v *visitor) memberID(t *testing.T) string {
	t.Helper()
	m, err := v.st.Members.Store.SessionMember(v.cookie)
	if err != nil {
		t.Fatalf("the visitor is not signed in: %v", err)
	}
	return m.ID
}

func memberSite(t *testing.T, mode string) (*Site, *member.Store) {
	t.Helper()
	st := published(t, map[string]any{
		"index":  map[string]any{"title": "Home", "body": "Welcome to the club."},
		"lounge": map[string]any{"title": "The lounge", "body": "Members talk about the secret recipe here.", MembersOnlyField: true},
	})
	store, err := member.Open(filepath.Join(t.TempDir(), "members"))
	if err != nil {
		t.Fatal(err)
	}
	st.Members = &Members{Store: store, Mode: mode,
		Party: webauthn.Party{ID: "example.org", Origin: memberOrigin}}
	return st, store
}

func signUp(t *testing.T, v *visitor, d *device, name, invite string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w, start := v.json("/account/signup/start", map[string]string{"name": name, "invite": invite})
	if w.Code != 200 {
		return w, start
	}
	ch, _ := start["challenge"].(string)
	return v.json("/account/signup/finish", d.registration(t, ch))
}

func signIn(t *testing.T, v *visitor, d *device) *httptest.ResponseRecorder {
	t.Helper()
	_, start := v.json("/account/signin/start", nil)
	ch, _ := start["challenge"].(string)
	w, _ := v.json("/account/signin/finish", d.assertion(t, ch))
	return w
}

func TestAVisitorMakesAnAccountAndSignsIn(t *testing.T) {
	st, store := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)

	w, out := signUp(t, v, d, "Ada", "")
	if w.Code != 200 {
		t.Fatalf("signing up: %d %v", w.Code, out)
	}
	codes, _ := out["codes"].([]any)
	if len(codes) != member.RecoveryCodes || v.cookie == "" {
		t.Fatalf("signed up with %d codes and cookie %q", len(codes), v.cookie)
	}
	// The cookie is the kind a browser keeps to this host, over HTTPS, away
	// from scripts.
	cookie := w.Header().Get("Set-Cookie")
	for _, part := range []string{MemberCookie + "=", "Path=/", "Secure", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("the session cookie lacks %s: %s", part, cookie)
		}
	}
	if strings.Contains(cookie, "Domain=") {
		t.Errorf("the session cookie is shared with other hosts: %s", cookie)
	}
	if body := v.do(http.MethodGet, "/account", nil, "").Body.String(); !strings.Contains(body, "Hello, Ada") {
		t.Error("the account page does not know who is signed in")
	}

	// Signed out, then in again with the passkey.
	v.form("/account/signout", nil)
	if v.cookie != "" {
		t.Fatal("signing out left the cookie")
	}
	if w := signIn(t, v, d); w.Code != 200 || v.cookie == "" {
		t.Fatalf("signing in: %d", w.Code)
	}
	list, _ := store.List()
	if len(list) != 1 || list[0].Name != "Ada" {
		t.Errorf("the store holds %v", list)
	}
}

// A members' page is for members, and nothing public mentions it.
func TestAMembersPageIsForMembersOnly(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.Assistants = &Assistants{Set: func() (*assistant.Set, error) {
		set := &assistant.Set{}
		_ = set.Put(assistant.Assistant{Name: "help", Title: "Help", Public: true, Static: true})
		return set, nil
	}}
	anon := &visitor{t: t, st: st, site: "same-origin"}

	w := anon.do(http.MethodGet, "/lounge", nil, "")
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "secret recipe") ||
		strings.Contains(w.Body.String(), "The lounge") {
		t.Fatalf("a stranger asking for the lounge got %d", w.Code)
	}
	for _, path := range []string{"/sitemap.xml", "/llms.txt", "/search.json?q=recipe",
		"/ask/help/knowledge.json", "/ask/help?q=what+do+members+talk+about"} {
		if body := anon.do(http.MethodGet, path, nil, "").Body.String(); strings.Contains(body, "secret recipe") ||
			strings.Contains(body, "/lounge") {
			t.Errorf("%s mentions the members' page", path)
		}
	}
	files, err := st.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		if strings.Contains(string(b), "secret recipe") {
			t.Errorf("the static copy carries the members' page in %s", name)
		}
	}

	m := &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, m, newDevice(t), "Ada", "")
	w = m.do(http.MethodGet, "/lounge", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "The lounge") {
		t.Fatalf("a member asking for the lounge got %d:\n%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Vary") != "Cookie" {
		t.Errorf("a members' page is cacheable: %q %q",
			w.Header().Get("Cache-Control"), w.Header().Get("Vary"))
	}
	if !strings.Contains(m.do(http.MethodGet, "/account", nil, "").Body.String(), `href="/lounge"`) {
		t.Error("the account page does not list the pages for members")
	}
}

// The menu names a page for members where the page is one member's own, and
// nowhere a page is for everybody.
func TestAMembersMenuNamesTheirPages(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.Layouts = layoutSaying("")
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "home", Label: "Home", Kind: menu.Page, Target: "index"}, {ID: "lounge", Label: "Lounge", Kind: menu.Page, Target: "lounge", Order: 1}}}); err != nil {
		t.Fatal(err)
	}
	st.Menus = func() (*menu.Set, error) { return set, nil }
	m := &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, m, newDevice(t), "Ada", "")
	if page := m.do(http.MethodGet, "/lounge", nil, "").Body.String(); !strings.Contains(page, `<a href="">Lounge</a>`) || !strings.Contains(page, `>Home</a>`) {
		t.Errorf("a member's own page has a menu without the pages for members:\n%s", page)
	}
	anon := &visitor{t: t, st: st, site: "same-origin"}
	for who, v := range map[string]*visitor{"a member": m, "a stranger": anon} {
		if page := v.do(http.MethodGet, "/", nil, "").Body.String(); strings.Contains(page, `<a href="">Lounge</a>`) {
			t.Errorf("a page for everybody names the lounge to %s", who)
		}
	}
}

// Every change has to come from this site's own pages.
func TestAnotherSiteCannotActForAMember(t *testing.T) {
	st, store := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, v, newDevice(t), "Ada", "")
	m, _ := store.List()

	for _, from := range []string{"cross-site", "same-site", "none"} {
		evil := &visitor{t: t, st: st, cookie: v.cookie, site: from}
		w := evil.form("/account/delete", url.Values{"confirm": {"delete"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("a delete sent with Sec-Fetch-Site %s answered %d", from, w.Code)
		}
	}
	// No Sec-Fetch-Site: then Origin decides, and a missing one is refused.
	noHeaders := &visitor{t: t, st: st, cookie: v.cookie}
	if w := noHeaders.form("/account/delete", url.Values{"confirm": {"delete"}}); w.Code != http.StatusForbidden {
		t.Errorf("a delete with neither header answered %d", w.Code)
	}
	if _, err := store.Get(m[0].ID); err != nil {
		t.Fatal("a cross-site request deleted the account")
	}
}

func TestAnInvitationIsNeededWhenSignUpIsByInvitation(t *testing.T) {
	st, store := memberSite(t, "invite")
	v := &visitor{t: t, st: st, site: "same-origin"}
	if w, _ := signUp(t, v, newDevice(t), "Ada", ""); w.Code == 200 {
		t.Fatal("an account was made with no invitation")
	}
	if w, _ := signUp(t, v, newDevice(t), "Ada", "0000-0000-0000-0000"); w.Code == 200 {
		t.Fatal("an account was made with a made-up invitation")
	}
	code, _, _ := store.NewInvite("staff", "")
	if w, out := signUp(t, v, newDevice(t), "Ada", code); w.Code != 200 {
		t.Fatalf("a real invitation: %d %v", w.Code, out)
	}
	other := &visitor{t: t, st: st, site: "same-origin"}
	if w, _ := signUp(t, other, newDevice(t), "Bo", code); w.Code == 200 {
		t.Error("one invitation made two accounts")
	}
}

func TestARecoveryCodeSignsInOnce(t *testing.T) {
	st, _ := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	_, out := signUp(t, v, newDevice(t), "Ada", "")
	code := out["codes"].([]any)[0].(string)
	v.form("/account/signout", nil)

	if w := v.form("/account/recover", url.Values{"code": {code}}); w.Code != http.StatusSeeOther || v.cookie == "" {
		t.Fatalf("recovering: %d", w.Code)
	}
	v.form("/account/signout", nil)
	if w := v.form("/account/recover", url.Values{"code": {code}}); w.Code == http.StatusSeeOther || v.cookie != "" {
		t.Error("a recovery code worked twice")
	}
}

// A challenge answers once, for the ceremony it was issued for.
func TestAPasskeyAnswerCannotBeReplayed(t *testing.T) {
	st, _ := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	signUp(t, v, d, "Ada", "")
	v.form("/account/signout", nil)

	_, start := v.json("/account/signin/start", nil)
	ch := start["challenge"].(string)
	answer := d.assertion(t, ch)
	if w, _ := v.json("/account/signin/finish", answer); w.Code != 200 {
		t.Fatalf("the first answer: %d", w.Code)
	}
	v.form("/account/signout", nil)
	if w, _ := v.json("/account/signin/finish", answer); w.Code == 200 || v.cookie != "" {
		t.Error("the same signed answer signed in twice")
	}
	// A sign-up challenge is not a sign-in one.
	_, up := v.json("/account/signup/start", map[string]string{"name": "Eve"})
	if w, _ := v.json("/account/signin/finish", d.assertion(t, up["challenge"].(string))); w.Code == 200 {
		t.Error("a sign-up challenge was used to sign in")
	}
}

func TestDeletingAnAccountEndsItEverywhere(t *testing.T) {
	st, store := memberSite(t, "open")
	st.Members.Lockout = &lockout.Store{Path: filepath.Join(t.TempDir(), "lockout.json")}
	a := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	signUp(t, a, d, "Ada", "")
	b := &visitor{t: t, st: st, site: "same-origin"}
	signIn(t, b, d)
	id := b.memberID(t)
	if kept, err := os.ReadFile(st.Members.Lockout.Path); err != nil || !strings.Contains(string(kept), id) {
		t.Fatalf("where she signs in from is not kept, so nothing is tested: %v", err)
	}

	if w := a.form("/account/delete", url.Values{"confirm": {"nope"}}); w.Code == http.StatusSeeOther {
		t.Fatal("an account was deleted without the confirmation")
	}
	if w := a.form("/account/delete", url.Values{"confirm": {"delete"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("deleting: %d", w.Code)
	}
	if list, _ := store.List(); len(list) != 0 {
		t.Error("the account is still stored")
	}
	if w := b.do(http.MethodGet, "/lounge", nil, ""); w.Code != http.StatusForbidden {
		t.Error("another browser of the deleted account still reads members' pages")
	}
	if w := signIn(t, a, d); w.Code == 200 {
		t.Error("the deleted account's passkey still signs in")
	}
	// Nothing about it is kept, as the page says: the networks it was signed
	// in to from were.
	if kept, _ := os.ReadFile(st.Members.Lockout.Path); strings.Contains(string(kept), id) {
		t.Errorf("where the deleted account signed in from is still kept: %s", kept)
	}
}

// Signing in again ends the session the browser had, which nobody could
// reach any more and a copy of its cookie could.
func TestSigningInAgainEndsTheSessionBefore(t *testing.T) {
	st, store := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	signUp(t, v, d, "Ada", "")
	before, id := v.cookie, v.memberID(t)
	if w := signIn(t, v, d); w.Code != 200 || v.cookie == before {
		t.Fatalf("signing in again: %d", w.Code)
	}
	if _, err := store.SessionMember(before); err == nil {
		t.Error("the session before still signs in")
	}
	if n := store.Sessions(id); n != 1 {
		t.Errorf("%d sessions in force, and the browser has one", n)
	}
}

// With accounts off, nothing about them exists.
func TestWithAccountsOffThereAreNone(t *testing.T) {
	st, _ := memberSite(t, "off")
	v := &visitor{t: t, st: st, site: "same-origin"}
	if w := v.do(http.MethodGet, "/account", nil, ""); w.Code != 404 {
		t.Errorf("/account with accounts off: %d", w.Code)
	}
	if w, _ := v.json("/account/signup/start", map[string]string{"name": "Ada"}); w.Code != 404 {
		t.Errorf("signing up with accounts off: %d", w.Code)
	}
	if w := v.do(http.MethodGet, "/lounge", nil, ""); w.Code != 404 ||
		strings.Contains(w.Body.String(), "secret recipe") {
		t.Errorf("a members' page with accounts off: %d", w.Code)
	}
}

// The account page runs its script by nonce, and an app's own, and says nothing a
// redirect could put words into.
func TestTheAccountPageRunsOnlyItsOwnScript(t *testing.T) {
	st, _ := memberSite(t, "open")
	v := &visitor{t: t, st: st}
	w := v.do(http.MethodGet, "/account?done=%3Cscript%3Ealert(1)%3C/script%3E", nil, "")
	body := w.Body.String()
	if strings.Contains(body, "alert(1)") {
		t.Error("the address put words on the page")
	}
	csp := w.Header().Get("Content-Security-Policy")
	m := regexp.MustCompile(`script-src ` + regexp.QuoteMeta(NativeScript) + ` 'nonce-([A-Za-z0-9_-]+)'(?:;|$)`).FindStringSubmatch(csp)
	if m == nil || !strings.Contains(body, `nonce="`+m[1]+`"`) {
		t.Errorf("the page's script and its policy disagree:\n  %s", csp)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("the account page is cacheable")
	}
}

// Search answers only from pages a visitor may read.
//
// The index holds every published page, and both the search page and the
// API answered from it unfiltered: searching for a word on a members' page,
// or on one whose publish window had not opened, returned its title and
// address to anybody.
func TestSearchDoesNotNameAPageAVisitorCannotRead(t *testing.T) {
	st, _ := memberSite(t, "open")
	all := map[string]any{
		"index":  map[string]any{"title": "Home", "body": "Welcome to the club."},
		"lounge": map[string]any{"title": "The lounge", "body": "the secret recipe", MembersOnlyField: true},
		"later":  map[string]any{"title": "Coming soon", "body": "the secret launch", "starts": "2099-01-01"},
	}
	idx := search.Build("", all)
	st.Search = idx
	v := &visitor{t: t, st: st}
	for _, q := range []string{"secret", "recipe", "launch"} {
		body := v.do(http.MethodGet, "/search.json?q="+q, nil, "").Body.String()
		if strings.Contains(body, "lounge") || strings.Contains(body, "later") {
			t.Errorf("searching %q named a page nobody may read: %s", q, body)
		}
	}
}

// A recovery code opens the account for one thing, a new passkey: not the
// members' pages, not new codes, not deleting it. Adding the passkey ends
// that session and begins an ordinary one.
func TestARecoveryCodeOpensTheAccountOnlyToAddAPasskey(t *testing.T) {
	st, store := memberSite(t, "open")
	v := &visitor{t: t, st: st, site: "same-origin"}
	_, out := signUp(t, v, newDevice(t), "Ada", "")
	code := out["codes"].([]any)[0].(string)
	id := v.memberID(t)
	v.form("/account/signout", nil)
	if w := v.form("/account/recover", url.Values{"code": {code}}); w.Code != http.StatusSeeOther || v.cookie == "" {
		t.Fatalf("recovering: %d", w.Code)
	}
	recovery := v.cookie
	if w := v.do(http.MethodGet, "/lounge", nil, ""); w.Code == 200 || strings.Contains(w.Body.String(), "The lounge") {
		t.Errorf("a recovery code's session read a members' page: %d", w.Code)
	}
	if w := v.form("/account/codes", nil); strings.Contains(w.Body.String(), `tabindex="-1">Save your recovery codes`) {
		t.Error("a recovery code's session made new recovery codes")
	}
	v.form("/account/delete", url.Values{"confirm": {"delete"}})
	if _, err := store.Get(id); err != nil {
		t.Fatal("a recovery code's session deleted the account")
	}
	if body := v.do(http.MethodGet, "/account", nil, "").Body.String(); !strings.Contains(body, "Add a new passkey, Ada") {
		t.Fatalf("the account page does not offer the new passkey:\n%s", body)
	}
	w, start := v.json("/account/passkey/start", nil)
	if w.Code != 200 {
		t.Fatalf("a recovery code's session could not start a passkey: %d %v", w.Code, start)
	}
	if w, out := v.json("/account/passkey/finish", newDevice(t).registration(t, start["challenge"].(string))); w.Code != 200 {
		t.Fatalf("adding the passkey: %d %v", w.Code, out)
	}
	if v.cookie == recovery {
		t.Fatal("the recovery code's session went on after the passkey was added")
	}
	if _, err := store.SessionMember(recovery); err == nil {
		t.Error("the recovery code's session still signs in")
	}
	if w := v.do(http.MethodGet, "/lounge", nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "The lounge") {
		t.Errorf("after the new passkey the member is not signed in: %d", w.Code)
	}
}

// Somebody trying a member's passkey from elsewhere is locked out of the
// account from there, with the same answer as any failure; the member,
// from where they signed up, signs straight in. A recovery code lets the
// passkeys work from everywhere again.
func TestFailuresFromElsewhereLockOutThePlaceNotTheMember(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.Members.Lockout = &lockout.Store{Path: filepath.Join(t.TempDir(), "lockout.json")}
	ada := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	_, out := signUp(t, ada, d, "Ada", "")
	code := out["codes"].([]any)[0].(string)
	id := ada.memberID(t)
	ada.form("/account/signout", nil)

	guesser := &visitor{t: t, st: st, site: "same-origin", from: "198.51.100.20:5000"}
	forged := &device{key: newDevice(t).key, id: d.id, count: 50}
	var failed string
	for i := 0; i < lockout.Threshold; i++ {
		w := signIn(t, guesser, forged)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d", i+1, w.Code)
		}
		failed = w.Body.String()
	}
	right := &device{key: d.key, id: d.id, count: 100}
	w := signIn(t, guesser, right)
	if w.Code != http.StatusUnauthorized || w.Body.String() != failed || guesser.cookie != "" {
		t.Fatalf("the right passkey from the locked-out place: %d %s", w.Code, w.Body)
	}
	d.count = 200
	if w := signIn(t, ada, d); w.Code != http.StatusOK {
		t.Fatalf("Ada was locked out of her own account at home: %d %s", w.Code, w.Body)
	}
	if page := ada.do(http.MethodGet, "/account", nil, ""); !strings.Contains(page.Body.String(),
		"10 failed sign-ins to your account came before your last one") {
		t.Error("Ada was not told about the failures")
	}
	ada.form("/account/signout", nil)

	if held, _ := st.Members.Lockout.Held(time.Now()); len(held) != 1 || held[0].Name != id {
		t.Fatalf("held: %+v", held)
	}
	if w := ada.form("/account/recover", url.Values{"code": {code}}); w.Code != http.StatusSeeOther {
		t.Fatalf("recovering: %d", w.Code)
	}
	if held, _ := st.Members.Lockout.Held(time.Now()); len(held) != 0 {
		t.Errorf("a recovery code left the account held: %+v", held)
	}
}

// Starting a sign-in is limited per address, as starting a sign-up is, and
// so is starting to add a passkey. Neither was: anybody could ask for
// sign-in challenges in a loop, each one held for two minutes under the
// lock every sign-in waits on, and fifty-one thousand from one address
// were all answered.
func TestStartingAPasskeyPromptIsLimitedPerAddress(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.Members.Limit = throttle.New(throttle.Default())
	v := &visitor{t: t, st: st, site: "same-origin"}
	refused := 0
	for i := 0; i < 50; i++ {
		if w, _ := v.json("/account/signin/start", nil); w.Code == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("fifty sign-in starts from one address were all answered")
	}
	if held := len(st.Members.ceremonies); held > 10 {
		t.Fatalf("one address holds %d sign-in prompts", held)
	}
	// Somebody else, somewhere else, is not held up by it.
	other := &visitor{t: t, st: st, site: "same-origin", from: "198.51.100.7:5000"}
	if w, _ := other.json("/account/signin/start", nil); w.Code != http.StatusOK {
		t.Fatalf("another address was refused a sign-in: %d", w.Code)
	}

	// A member asking to add a passkey, again and again.
	member := &visitor{t: t, st: st, site: "same-origin", from: "192.0.2.44:6000"}
	if w, _ := signUp(t, member, newDevice(t), "Ada", ""); w.Code != http.StatusOK {
		t.Fatalf("signing up: %d", w.Code)
	}
	refused = 0
	for i := 0; i < 50; i++ {
		if w, _ := member.json("/account/passkey/start", nil); w.Code == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("fifty passkey starts from one member were all answered")
	}
}

// A sign-in is one attempt, counted where it starts as a sign-up's is, so
// a member is not charged twice for signing in once and an office behind
// one address keeps the sign-ins it had.
func TestASignInIsOneAttempt(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.Members.Limit = throttle.New(throttle.Default())
	v := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	if w, _ := signUp(t, v, d, "Ada", ""); w.Code != http.StatusOK {
		t.Fatalf("signing up: %d", w.Code)
	}
	v.form("/account/signout", nil)
	if w := signIn(t, v, d); w.Code != http.StatusOK {
		t.Fatalf("signing in: %d %s", w.Code, w.Body)
	}
	req := httptest.NewRequest(http.MethodPost, "/account/signin/start", nil)
	req.RemoteAddr = "203.0.113.9:4000"
	if n := st.Members.Limit.Failures(throttle.Subject{Source: sourceOf(req)}); n != 2 {
		t.Fatalf("a sign-up and a sign-in cost %d attempts, not two", n)
	}
}

// However many addresses ask, the passkey prompts held at once are
// bounded: past the bound a new one is refused, plainly, until older ones
// expire. Before, the map grew with every start and every start walked all
// of it under the lock: 600,000 held made each start hold it for 26ms.
func TestPasskeyPromptsHeldAtOnceAreBounded(t *testing.T) {
	st, _ := memberSite(t, "open")
	for i := 0; i < maxCeremonies; i++ {
		if _, err := st.startCeremony(ceremony{kind: "signin"}); err != nil {
			t.Fatalf("prompt %d: %v", i+1, err)
		}
	}
	v := &visitor{t: t, st: st, site: "same-origin"}
	w, out := v.json("/account/signin/start", nil)
	if w.Code != http.StatusServiceUnavailable || out["challenge"] != nil || out["error"] == nil {
		t.Fatalf("one prompt past the bound: %d %v", w.Code, out)
	}
	if held := len(st.Members.ceremonies); held > maxCeremonies {
		t.Fatalf("%d prompts held, past the bound of %d", held, maxCeremonies)
	}
	// Once they have expired and been let go, signing in works again.
	m := st.Members
	m.mu.Lock()
	for k, c := range m.ceremonies {
		c.expires = time.Now().Add(-time.Second)
		m.ceremonies[k] = c
	}
	m.swept = time.Time{}
	m.mu.Unlock()
	if w, _ := v.json("/account/signin/start", nil); w.Code != http.StatusOK {
		t.Fatalf("after the old prompts expired: %d", w.Code)
	}
	if held := len(st.Members.ceremonies); held != 1 {
		t.Fatalf("expired prompts kept: %d held", held)
	}
}

// A member's change is taken from this site's own origin in any case of
// its host, when the browser sends Origin and not Sec-Fetch-Site; another
// origin, or none, is refused as before (sameorigin.Check).
//
// Origin was compared with the site's origin as a string, so the site's own
// host in capitals was another site.
func TestAMembersChangeComesFromTheSitesOwnOriginWhateverItsCase(t *testing.T) {
	st, _ := memberSite(t, "open")
	for origin, allowed := range map[string]bool{
		memberOrigin:               true,
		"HTTPS://Example.ORG":      true,
		"https://example.org:443":  true,
		"http://example.org":       false,
		"https://evil.example":     false,
		"https://example.org:8443": false,
		"null":                     false,
		"":                         false,
	} {
		r := httptest.NewRequest(http.MethodPost, "/account/delete", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if st.sameSite(r) != allowed {
			t.Errorf("Origin %q: allowed=%v", origin, !allowed)
		}
	}
}
