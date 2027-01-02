// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package studio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/throttle"
)

// wired builds a studio with a library, a policy and one usable token.
func wired(t *testing.T) (*Server, string) {
	t.Helper()
	lib, err := medialib.Open(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatal(err)
	}
	pol := &auth.Policy{}
	if err := pol.Grant(auth.Binding{
		Principal: "ada", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts := &auth.TokenStore{}
	secret, _, err := ts.Issue("studio", "ada", auth.RoleAuthor, "/",
		time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{
		Tokens: ts, Policy: pol,
		Library:  func() (*medialib.Library, error) { return lib, nil },
		Options:  func() media.Options { return media.Options{} },
		Throttle: throttle.New(throttle.Default()),
	}, secret
}

func signedIn(t *testing.T, srv *Server, secret, path string,
	body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {

	t.Helper()
	method := http.MethodGet
	var reader *bytes.Buffer = bytes.NewBuffer(nil)
	if body != nil {
		method, reader = http.MethodPost, body
	}
	req := httptest.NewRequest(method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if secret != "" {
		req.AddCookie(&http.Cookie{Name: CookieName, Value: secret})
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// The recorder page carries a nonce, and nothing else does.
//
// The whole reason this is a separate server is that one page runs a script.
// A blanket policy on the server would be a policy somebody widens once for
// the recorder and leaves widened for the sign-in form, so the page that takes
// a credential is served under a policy that executes nothing.
func TestOnlyTheRecorderPermitsAScript(t *testing.T) {
	srv, secret := wired(t)

	in := signedIn(t, srv, secret, "/", nil, "")
	csp := in.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'nonce-") {
		t.Fatalf("the recorder does not scope its script to a nonce: %s", csp)
	}
	for _, forbidden := range []string{"unsafe-inline", "unsafe-eval", "*",
		"http:", "https:"} {
		if strings.Contains(csp, forbidden) {
			t.Errorf("the recorder's policy permits %q: %s", forbidden, csp)
		}
	}

	out := signedIn(t, srv, "", "/", nil, "")
	outCSP := out.Header().Get("Content-Security-Policy")
	if strings.Contains(outCSP, "script-src") &&
		!strings.Contains(outCSP, "script-src 'none'") {
		t.Errorf("the sign-in page permits a script: %s", outCSP)
	}
}

// Two responses never share a nonce.
//
// A value reused across responses means an injection into either page carries
// one that works on the next, which is the property that makes a nonce worth
// having at all.
func TestTheNonceIsFreshPerResponse(t *testing.T) {
	srv, secret := wired(t)
	first := signedIn(t, srv, secret, "/", nil, "").Header().
		Get("Content-Security-Policy")
	second := signedIn(t, srv, secret, "/", nil, "").Header().
		Get("Content-Security-Policy")
	if first == second {
		t.Error("two responses carried the same nonce")
	}
	re := regexp.MustCompile(`'nonce-([A-Za-z0-9+/]+)'`)
	if re.FindStringSubmatch(first) == nil {
		t.Fatalf("no nonce in %s", first)
	}
	// And the tag carries the same value as the header it was served with.
	rec := signedIn(t, srv, secret, "/", nil, "")
	got := re.FindStringSubmatch(rec.Header().Get("Content-Security-Policy"))
	if got == nil {
		t.Fatal("no nonce on the second look")
	}
	if !strings.Contains(rec.Body.String(), `<script nonce="`+got[1]+`">`) {
		t.Error("the script tag does not carry the nonce from its own header")
	}
}

// The script uses no sink that turns a string into markup or code.
//
// This page runs in a writable origin and handles bytes from a media device.
// Fetching a library would mean a CDN in the policy — reopening what the nonce
// closes — so there is nothing here but the standard library of the browser.
func TestTheScriptUsesNoDangerousSinks(t *testing.T) {
	srv, secret := wired(t)
	body := signedIn(t, srv, secret, "/", nil, "").Body.String()
	script := body[strings.Index(body, "<script"):]
	for _, sink := range []string{"innerHTML", "outerHTML", "eval(",
		"document.write", "new Function", "setTimeout(\"", "setInterval(\""} {
		if strings.Contains(script, sink) {
			t.Errorf("the script uses %s", sink)
		}
	}
	// The credential is HttpOnly and the upload is same-origin, so the script
	// never needs to see it — which is what stops an injection carrying it
	// anywhere.
	if strings.Contains(script, "document.cookie") {
		t.Error("the script reads the cookie")
	}
}

// Sound is recorded only when somebody asks for it, and the page says whose
// voices that takes in.
//
// The recorder asked the browser for the screen's audio every time, with no
// way to say no and nothing on the page about it. Sound takes in everybody
// who can be heard, and in many places recording a conversation needs the
// agreement of everyone in it, so it is a box to tick, unticked, beside a
// line that says so.
func TestSoundIsOffUntilSomebodyAsksForIt(t *testing.T) {
	srv, secret := wired(t)
	body := signedIn(t, srv, secret, "/", nil, "").Body.String()
	script := body[strings.Index(body, "<script"):]
	if regexp.MustCompile(`audio:\s*true`).MatchString(script) {
		t.Error("the recorder asks for sound whatever anybody wants")
	}
	if !strings.Contains(script, "audio: sound.checked") {
		t.Error("the recorder does not ask for sound by the box")
	}
	box := regexp.MustCompile(`<input[^>]*id="sound"[^>]*>`).FindString(body)
	if box == "" || !strings.Contains(box, `type="checkbox"`) {
		t.Fatalf("there is no box to ask for sound: %q", box)
	}
	if strings.Contains(box, "checked") {
		t.Errorf("sound is asked for unless somebody says no: %s", box)
	}
	// As a reader sees it, the markup's line breaks folded.
	if !strings.Contains(strings.Join(strings.Fields(body), " "),
		"everybody who can be heard") {
		t.Error("the page does not say whose voices sound takes in")
	}
}

// It loads nothing from anywhere else, which is what lets the policy name no
// host at all.
func TestThePageLoadsNothingExternal(t *testing.T) {
	srv, secret := wired(t)
	for _, page := range []string{
		signedIn(t, srv, secret, "/", nil, "").Body.String(),
		signedIn(t, srv, "", "/", nil, "").Body.String(),
	} {
		for _, ext := range []string{"http://", "https://", "//cdn",
			"integrity=", "<iframe"} {
			if strings.Contains(page, ext) {
				t.Errorf("the page references %q", ext)
			}
		}
	}
}

// Nobody uploads without a credential that may write.
func TestUploadingNeedsACredentialThatMayWrite(t *testing.T) {
	srv, _ := wired(t)
	body, ct := oneRecording(t, "clip.webm", webmBytes())
	if rec := signedIn(t, srv, "", "/upload", body, ct); rec.Code != 401 {
		t.Errorf("an unauthenticated upload answered %d", rec.Code)
	}

	// A token whose own role is narrower than its holder's rights.
	ts := srv.Tokens
	readonly, _, err := ts.Issue("read", "ada", auth.RoleReader, "/",
		time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	body2, ct2 := oneRecording(t, "clip.webm", webmBytes())
	if rec := signedIn(t, srv, readonly, "/upload", body2, ct2); rec.Code != 401 {
		t.Errorf("a reader's token uploaded a recording, answering %d",
			rec.Code)
	}
}

// A recording lands in the library, through the same door an upload uses.
func TestARecordingIsStored(t *testing.T) {
	srv, secret := wired(t)
	body, ct := oneRecording(t, "screen.webm", webmBytes())
	rec := signedIn(t, srv, secret, "/upload", body, ct)
	if rec.Code != http.StatusOK {
		t.Fatalf("the upload answered %d: %s", rec.Code, rec.Body.String())
	}

	lib, err := srv.Library()
	if err != nil {
		t.Fatal(err)
	}
	files, err := lib.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("nothing was stored")
	}
	if files[0].UploadedBy != "ada" {
		t.Errorf("it is recorded as uploaded by %q", files[0].UploadedBy)
	}
	if files[0].Source != "studio" {
		t.Errorf("its source is %q", files[0].Source)
	}
	// The reply says the next thing to do, because a recording in the library
	// is not yet a recording on a page and the gate that will refuse the page
	// is one nobody has met yet.
	if !strings.Contains(rec.Body.String(), "captions") {
		t.Errorf("the reply does not mention captions: %s", rec.Body.String())
	}
}

// Anything that is not a recording is refused by the parse.
//
// The browser sends video/webm and the browser is not the authority: the bytes
// are. A page could post a PNG or an HTML file to this endpoint.
func TestOnlyARecordingIsAccepted(t *testing.T) {
	srv, secret := wired(t)
	for name, payload := range map[string][]byte{
		"markup":  []byte("<html><script>alert(1)</script></html>"),
		"nothing": []byte("not any format at all"),
		"a picture": append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a},
			make([]byte, 64)...),
	} {
		body, ct := oneRecording(t, "clip.webm", payload)
		rec := signedIn(t, srv, secret, "/upload", body, ct)
		if rec.Code == http.StatusOK {
			t.Errorf("%s was accepted as a recording", name)
		}
	}
	lib, _ := srv.Library()
	if files, _ := lib.List(); len(files) != 0 {
		t.Errorf("%d file(s) were stored by a refused upload", len(files))
	}
}

// A wrong token counts against the limiter.
//
// The admin's sign-in form was measured taking forty wrong tokens without
// once answering 429, because failures there never reached the counter. A new
// door with the same shape gets the limiter from the start.
func TestWrongTokensAreThrottled(t *testing.T) {
	srv, _ := wired(t)
	var refused, limited int
	for i := 0; i < 30; i++ {
		form := bytes.NewBufferString("token=not-a-real-token")
		req := httptest.NewRequest(http.MethodPost, "/signin", form)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "10.1.2.3:5555"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		switch rec.Code {
		case http.StatusUnauthorized:
			refused++
		case http.StatusTooManyRequests:
			limited++
		}
	}
	if limited == 0 {
		t.Errorf("thirty wrong tokens produced %d refusals and never a 429; "+
			"this is the door the admin's own form was measured leaving open",
			refused)
	}
}

// The right token is let in from an address somebody else is guessing from.
//
// The studio refused every sign-in from a throttled address before looking at
// the token, so one person's wrong tokens kept everybody behind the same
// address (a NAT, an office proxy, Docker's port publishing) out of the
// recorder. Found on the admin, whose doors had the same shape; a token
// cannot be guessed, which is why the content API lets a valid one through.
func TestTheRightTokenIsLetInFromAThrottledAddress(t *testing.T) {
	srv, secret := wired(t)
	stopped := time.Now() // so the delay outlasts the test however slow it runs
	srv.Throttle = throttle.New(throttle.Default()).WithClock(func() time.Time { return stopped })
	signIn := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/signin", bytes.NewBufferString("token="+token))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "10.1.2.3:5555"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		limited = signIn("not-a-real-token") == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("thirty wrong tokens were never throttled")
	}
	if code := signIn("not-a-real-token"); code != http.StatusTooManyRequests {
		t.Fatalf("a wrong token from the throttled address: %d", code)
	}
	if code := signIn(secret); code == http.StatusTooManyRequests || code == http.StatusUnauthorized {
		t.Fatalf("the right token from the throttled address was refused: %d", code)
	}
}

// A throttled sign-in is told how long to wait as the throttle says it, in
// words. It was Go's own rendering of the wait, "try again in 1s", and
// "try again in 59m32s" at the ceiling.
func TestAThrottledSignInIsToldHowLongInWords(t *testing.T) {
	srv, _ := wired(t)
	stopped := time.Now()
	srv.Throttle = throttle.New(throttle.Default()).WithClock(func() time.Time { return stopped })
	for i := 0; i < 30; i++ {
		req := httptest.NewRequest(http.MethodPost, "/signin", bytes.NewBufferString("token=not-a-real-token"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "10.1.2.3:5555"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			continue
		}
		if b := rec.Body.String(); regexp.MustCompile(`[0-9](ms|s|m[0-9]+s|h[0-9]+m[0-9]+s)\b`).MatchString(b) ||
			!strings.Contains(b, "Try again in 1 second.") {
			t.Fatalf("a throttled sign-in was told %q", b)
		}
		return
	}
	t.Fatal("thirty wrong tokens were never throttled")
}

// Each request is decided by the store as it is now.
//
// The studio read its tokens and its policy once, at start, so a revoked
// token kept recording until it restarted. With Reload wired, what the
// store says at the moment of the request is what counts; and a store that
// cannot be read decides nothing.
func TestEachRequestIsDecidedByTheStoreAsItIsNow(t *testing.T) {
	srv, secret := wired(t)
	pol := srv.Policy
	srv.Reload = func() (*auth.Policy, *auth.TokenStore, error) {
		return pol, &auth.TokenStore{}, nil // the token is gone from it
	}
	body, ct := oneRecording(t, "clip.webm", webmBytes())
	if rec := signedIn(t, srv, secret, "/upload", body, ct); rec.Code != http.StatusUnauthorized {
		t.Errorf("a token the store no longer holds uploaded, answering %d", rec.Code)
	}

	srv.Reload = func() (*auth.Policy, *auth.TokenStore, error) {
		return nil, nil, errors.New("tokens.json: unexpected end of JSON input")
	}
	page := signedIn(t, srv, secret, "/", nil, "")
	if strings.Contains(page.Body.String(), "<script") {
		t.Error("the recorder was served while the store could not be read")
	}
	form := bytes.NewBufferString("token=" + secret)
	req := httptest.NewRequest(http.MethodPost, "/signin", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("signing in against a store that cannot be read answered %d", rec.Code)
	}
}

// Signing in sets a cookie that cannot be read by script and does not travel.
func TestTheCredentialIsHttpOnlyAndSameSite(t *testing.T) {
	srv, secret := wired(t)
	form := bytes.NewBufferString("token=" + secret)
	req := httptest.NewRequest(http.MethodPost, "/signin", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("signing in answered %d: %s", rec.Code, rec.Body.String())
	}
	set := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "SameSite=Strict", "Secure", CookieName} {
		if !strings.Contains(set, want) {
			t.Errorf("the cookie is missing %s: %s", want, set)
		}
	}
}

// Nothing here is cached, because everything here is either a credential
// prompt or somebody's screen.
func TestNothingIsCached(t *testing.T) {
	srv, secret := wired(t)
	for _, path := range []string{"/", "/studio.css"} {
		rec := signedIn(t, srv, secret, path, nil, "")
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s is served with Cache-Control %q", path, got)
		}
	}
}

// oneRecording builds a multipart body carrying a file.
func oneRecording(t *testing.T, name string, payload []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("alt", "a walkthrough"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// webmBytes is a structurally valid WebM header and some padding, which is
// what media.Accept requires of the container.
func webmBytes() []byte {
	b := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte("webm")...)
	return append(b, make([]byte, 4096)...)
}

// Every token that authenticates is told to the host, signing in and on each
// request after, so the host can write down when it was last used.
//
// Nothing was. Each request is decided by a copy of the store read for it,
// and the use Authenticate notes in the copy was lost with it, so a token
// somebody recorded with every day was listed as used "never".
func TestATokensUseIsToldToTheHost(t *testing.T) {
	srv, secret := wired(t)
	var told []string
	srv.OnTokenUsed = func(tok auth.Token) { told = append(told, tok.Principal) }
	req := httptest.NewRequest(http.MethodPost, "/signin", bytes.NewBufferString("token="+secret))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(told) != 1 || told[0] != "ada" {
		t.Fatalf("signing in (%d) told %v", rec.Code, told)
	}
	if w := signedIn(t, srv, secret, "/", nil, ""); w.Code != http.StatusOK || len(told) != 2 {
		t.Fatalf("a request signed in (%d) told %v", w.Code, told)
	}
	signedIn(t, srv, "qz_not-a-token", "/", nil, "")
	if len(told) != 2 {
		t.Fatalf("a token that did not authenticate was told: %v", told)
	}
}

// A sign-in session is not taken here, pasted or in the cookie, and the
// refusal says what to paste instead; a token is taken as before.
//
// The admin signs a session out once nobody has used it for session.idle,
// and keeps that clock in its own process. The studio is another process
// with no such clock, so a sign-in session pasted here put a recording in
// the library for the whole of session.max after the admin would have
// signed it out.
func TestASignInSessionIsNotTakenHere(t *testing.T) {
	srv, token := wired(t)
	session, _, err := srv.Tokens.IssueSession("passkey:ada", "ada", auth.RoleAuthor, "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	post := func(secret string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/signin", bytes.NewBufferString("token="+secret))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := post(session); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "quilzo token") {
		t.Errorf("a sign-in session was let in: %d %s", rec.Code, rec.Body)
	}
	body, ct := oneRecording(t, "clip.webm", webmBytes())
	if rec := signedIn(t, srv, session, "/upload", body, ct); rec.Code != http.StatusUnauthorized {
		t.Errorf("a sign-in session in the cookie uploaded a recording, answering %d", rec.Code)
	}
	if rec := post(token); rec.Code != http.StatusSeeOther {
		t.Errorf("a token was refused: %d %s", rec.Code, rec.Body)
	}
}

// A refused upload is refused from its first bytes, not after it has been
// read whole into memory.
//
// The form spills a recording to a temporary file so that a quarter of a
// gigabyte is not held in the heap to find out whether it parses, and the
// handler then read the spilled file whole with io.ReadAll anyway: one
// 200 MB upload that was not a recording took the studio from 45 MB to
// 461 MB, and three at once to 1.28 GB.
func TestARefusedUploadIsNotReadIntoMemory(t *testing.T) {
	srv, secret := wired(t)
	const size = 96 << 20
	payload := append([]byte("not any format at all"), make([]byte, size)...)
	body, ct := oneRecording(t, "clip.webm", payload)
	payload = nil

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rec := signedIn(t, srv, secret, "/upload", body, ct)
	runtime.ReadMemStats(&after)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("the upload answered %d: %s", rec.Code, rec.Body.String())
	}
	// The multipart parse keeps up to eight megabytes in memory before it
	// spills, and growing that buffer allocates a few times over (more under
	// the race detector); that is bounded whatever the file's size. Reading
	// the file whole allocates more than the file, so three quarters of it
	// is the line between the two.
	if got := after.TotalAlloc - before.TotalAlloc; got > size*3/4 {
		t.Errorf("refusing a %d MB upload allocated %d MB", size>>20, got>>20)
	}
}

// Only so many recordings are held in memory at once. A recording that
// parses is read whole to be filed, so without a bound a handful of
// concurrent uploads could take the host's memory between them; a request
// that cannot get a turn before it gives up is told so, and nothing is stored.
func TestOnlySoManyRecordingsAreReadAtOnce(t *testing.T) {
	srv, secret := wired(t)
	for i := 0; i < cap(recordingsInMemory); i++ {
		recordingsInMemory <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(recordingsInMemory); i++ {
			<-recordingsInMemory
		}
	}()
	body, ct := oneRecording(t, "clip.webm", webmBytes())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/upload", body).WithContext(ctx)
	req.Header.Set("Content-Type", ct)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: secret})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an upload with no turn answered %d: %s", rec.Code, rec.Body.String())
	}
	lib, _ := srv.Library()
	if files, _ := lib.List(); len(files) != 0 {
		t.Errorf("%d file(s) were stored without a turn", len(files))
	}
}

// A recording that is taken is read into memory once, into a buffer of its
// own size.
//
// Two recordings may be in memory at once (recordingsInMemory), so what one
// costs is what that bound is worth. Read with io.ReadAll, which grows its
// buffer as it goes and copies into each next one, a 64 MB recording
// allocated 190 MB on its way in and for a moment held its buffer and the
// next together: the bound of two held well over twice two recordings. A
// file named .mp4 or opening with a recording's first bytes gets this far
// whatever else it holds, so the cost is one anybody signed in can ask for.
func TestARecordingIsReadIntoMemoryOnce(t *testing.T) {
	srv, secret := wired(t)
	const size = 64 << 20
	payload := append(webmBytes()[:8], make([]byte, size)...)
	body, ct := oneRecording(t, "clip.webm", payload)
	payload = nil

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rec := signedIn(t, srv, secret, "/upload", body, ct)
	runtime.ReadMemStats(&after)
	if rec.Code != http.StatusOK {
		t.Fatalf("the upload answered %d: %s", rec.Code, rec.Body.String())
	}
	// Once for the recording, and what the multipart parse allocates
	// growing the eight megabytes it keeps before it spills: half the
	// recording here, and as much as the recording under the race detector
	// (see TestARefusedUploadIsNotReadIntoMemory). Read with io.ReadAll it
	// was three times the recording, so two and a half is the line between.
	if got := after.TotalAlloc - before.TotalAlloc; got > size*5/2 {
		t.Errorf("taking a %d MB recording allocated %d MB", size>>20, got>>20)
	}
}

// An upload leaves nothing behind in the temporary directory, taken or
// refused.
//
// The form spills a recording to a temporary file, and the handler left
// removing it to whatever served the request. net/http's server does, once
// the request is finished; anything else that calls the handler did not,
// these tests among them, and each run of the test above that posts a 96 MB
// file left 96 MB in the temporary directory until a shared disk was full.
// The handler removes what its own parse wrote.
func TestAnUploadLeavesNoTemporaryFile(t *testing.T) {
	spill := t.TempDir()
	t.Setenv("TMPDIR", spill)
	srv, secret := wired(t)
	// Over the eight megabytes the parse keeps in memory, so it spills.
	const size = 9 << 20
	for _, upload := range []struct {
		name  string
		head  []byte
		taken bool
	}{
		{"clip.webm", webmBytes()[:8], true},
		{"notes.webm", []byte("not any format at all"), false},
	} {
		body, ct := oneRecording(t, upload.name, append(upload.head, make([]byte, size)...))
		rec := signedIn(t, srv, secret, "/upload", body, ct)
		if upload.taken != (rec.Code == http.StatusOK) {
			t.Fatalf("%s answered %d: %s", upload.name, rec.Code, rec.Body.String())
		}
		left, err := filepath.Glob(filepath.Join(spill, "multipart-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != 0 {
			t.Errorf("uploading %s left %d file(s) in the temporary directory", upload.name, len(left))
		}
	}
}

// The recording is named to the listener as the one body that carries a
// file, with the limit the upload applies; the sign-in form is not, so it
// has what a form has on the public site rather than the hours a
// recording may take.
func TestTheRecordingIsTheOneBodyNamedAsAFile(t *testing.T) {
	if got := FileBody(httptest.NewRequest(http.MethodPost, "/upload", nil)); got != MaxRecording {
		t.Errorf("POST /upload: %d, and the upload reads %d", got, MaxRecording)
	}
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "/signin", nil),
		httptest.NewRequest(http.MethodGet, "/upload", nil),
		httptest.NewRequest(http.MethodPost, "/", nil),
	} {
		if got := FileBody(r); got != 0 {
			t.Errorf("%s %s was given %d as a file", r.Method, r.URL.Path, got)
		}
	}
}

// studioBehindTheListener is the studio served as cmd/quilzo serves it,
// under listen.Uploads with the recording named, and a body's deadline
// short enough for a test to wait out.
func studioBehindTheListener(t *testing.T, srv *Server, body time.Duration) string {
	t.Helper()
	l := listen.Uploads()
	l.Body = body
	l.Files = FileBody
	hs := &http.Server{Handler: srv.Handler()}
	l.Apply(hs)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })
	return ln.Addr().String()
}

// Somebody signed out who posts a recording is waited on for a form's
// time, not a recording's. The listener gave every body on /upload the time
// a quarter of a gigabyte takes, eighteen hours, before anybody knew who was
// sending; the upload refuses somebody signed out without reading, and
// net/http then read what was left under that deadline.
func TestSomebodySignedOutIsNotWaitedOnForARecordingsTime(t *testing.T) {
	srv, _ := wired(t)
	addr := studioBehindTheListener(t, srv, 300*time.Millisecond)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, "POST /upload HTTP/1.1\r\nHost: x\r\n"+
		"Content-Type: multipart/form-data; boundary=x\r\nTransfer-Encoding: chunked\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = c.SetReadDeadline(start.Add(5 * time.Second))
	_, err = io.Copy(io.Discard, c)
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("a recording posted signed out, sending nothing, was still held after " +
			"five seconds against a form's 300ms")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("a recording posted signed out was held %v against a form's 300ms", took)
	}
}

// Somebody signed in still has the time their recording takes.
func TestARecordingIsGivenTheTimeItTakes(t *testing.T) {
	srv, secret := wired(t)
	addr := studioBehindTheListener(t, srv, 300*time.Millisecond)
	body, ct := oneRecording(t, "screen.webm", webmBytes())
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	_, _ = fmt.Fprintf(c, "POST /upload HTTP/1.1\r\nHost: x\r\nCookie: %s=%s\r\n"+
		"Content-Type: %s\r\nContent-Length: %d\r\n\r\n", CookieName, secret, ct, body.Len())
	// Six pieces with 200ms between them: four times a form's deadline.
	b := body.Bytes()
	step := len(b)/6 + 1
	for len(b) > 0 {
		n := min(step, len(b))
		if _, err := c.Write(b[:n]); err != nil {
			t.Fatalf("the recording was cut off: %v", err)
		}
		b = b[n:]
		time.Sleep(200 * time.Millisecond)
	}
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	said, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("a recording sent slowly answered %d: %s", res.StatusCode, said)
	}
}
