// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/webpush"
)

// pushService is a browser maker's push service, on this machine: what it
// was sent, by address, and 410 for a subscription it has forgotten.
type pushService struct {
	*httptest.Server
	mu   sync.Mutex
	got  map[string][]byte
	auth map[string]string
	gone map[string]bool
}

func newPushService(t *testing.T) *pushService {
	ps := &pushService{got: map[string][]byte{}, auth: map[string]string{}, gone: map[string]bool{}}
	ps.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ps.mu.Lock()
		defer ps.mu.Unlock()
		if ps.gone[r.URL.Path] {
			w.WriteHeader(http.StatusGone)
			return
		}
		ps.got[r.URL.Path], ps.auth[r.URL.Path] = body, r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(ps.Close)
	// The service is on this machine, which the real rule refuses; the
	// rule itself is tested in internal/webpush.
	oldCheck, oldPost := pushCheck, pushPost
	pushCheck = func(context.Context, string, []string) error { return nil }
	pushPost = func(ctx context.Context, url string, body []byte, h map[string]string) (int, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		for k, v := range h {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	t.Cleanup(func() { pushCheck, pushPost = oldCheck, oldPost })
	return ps
}

// subscriber is one browser that asked: its keys, as a browser keeps them.
type subscriber struct {
	key  *ecdh.PrivateKey
	auth []byte
	path string
}

// subscribe asks for notifications through the site, as its page does.
func (b *subscriber) subscribe(t *testing.T, st *public.Site, ps *pushService) {
	t.Helper()
	page := httptest.NewRecorder()
	st.Handler().ServeHTTP(page, httptest.NewRequest(http.MethodGet, public.NotificationsPath, nil))
	stamp := regexp.MustCompile(`data-stamp="([^"]+)"`).FindStringSubmatch(page.Body.String())
	if stamp == nil {
		t.Fatalf("the page has no button:\n%s", page.Body.String())
	}
	later := time.Now().Add(5 * time.Second)
	st.Push.Now = func() time.Time { return later }
	b64 := base64.RawURLEncoding
	body, _ := json.Marshal(map[string]any{"endpoint": ps.URL + b.path, "stamp": stamp[1],
		"keys": map[string]string{"p256dh": b64.EncodeToString(b.key.PublicKey().Bytes()), "auth": b64.EncodeToString(b.auth)}})
	req := httptest.NewRequest(http.MethodPost, "/push/subscribe", bytes.NewReader(body))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	st.Push.Now = nil
	if w.Code != http.StatusNoContent {
		t.Fatalf("subscribing: %d %s", w.Code, w.Body.String())
	}
}

func newBrowser(path string) *subscriber {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	a := make([]byte, 16)
	_, _ = rand.Read(a)
	return &subscriber{key: k, auth: a, path: path}
}

// Two browsers subscribe through the site; a person sends; the one the
// push service still has gets a message that decrypts with its own keys
// to what was sent, signed with the site's key for that push service; the
// one it forgot (410) is dropped. The log says how many, never where.
func TestANotificationIsSentEncryptedAndAGoneSubscriptionDropped(t *testing.T) {
	root, design := builtSite(t)
	ps := newPushService(t)
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := loadDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	st, err := siteFor(root, d, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Push == nil {
		t.Fatal("app.push is on and the site offers nothing")
	}
	kept, forgotten := newBrowser("/sub/kept"), newBrowser("/sub/forgotten")
	kept.subscribe(t, st, ps)
	forgotten.subscribe(t, st, ps)
	if n, _ := pushSubs(root).Count(); n != 2 {
		t.Fatalf("%d kept", n)
	}
	ps.gone["/sub/forgotten"] = true

	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true}
	sent, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "Open on Sunday", Body: "10 to 4, for boiler checks",
		URL: "/services"})
	if err != nil {
		t.Fatal(err)
	}
	if sent.To != 2 || sent.Delivered != 1 || sent.Dropped != 1 || sent.Failed != 0 {
		t.Fatalf("%+v", sent)
	}
	plain, err := webpush.Decrypt(kept.key, kept.auth, ps.got["/sub/kept"])
	if err != nil {
		t.Fatalf("the message does not decrypt with the browser's keys: %v", err)
	}
	var m webpush.Message
	if err := json.Unmarshal(plain, &m); err != nil || m.Title != "Open on Sunday" || m.Body != "10 to 4, for boiler checks" || m.URL != "/services" {
		t.Errorf("%s %v", plain, err)
	}
	if _, err := webpush.Decrypt(forgotten.key, forgotten.auth, ps.got["/sub/kept"]); err == nil {
		t.Error("another browser's keys decrypt it")
	}
	tok, key, _ := strings.Cut(strings.TrimPrefix(ps.auth["/sub/kept"], "vapid t="), ", k=")
	claims, err := webpush.VerifyToken(tok, key)
	if err != nil || key != st.Push.Key || claims["aud"] != ps.URL || claims["sub"] != "https://leeds.example" {
		t.Errorf("the VAPID token: %v %v", claims, err)
	}
	all, _ := pushSubs(root).All()
	if len(all) != 1 || !strings.HasSuffix(all[0].Endpoint, "/sub/kept") {
		t.Errorf("after a 410, %+v", all)
	}

	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var send *audit.Event
	subscribed := 0
	for i, e := range evs {
		for _, v := range e.Detail {
			if strings.Contains(v, ps.URL) || strings.Contains(v, "/sub/") {
				t.Errorf("%s logs an address: %v", e.Action, e.Detail)
			}
		}
		if strings.Contains(e.Resource, "/sub/") {
			t.Errorf("%s logs an address as its resource", e.Action)
		}
		switch e.Action {
		case "app.push.send":
			send = &evs[i]
		case "push.subscribe":
			subscribed++
		}
	}
	if send == nil || send.Kind != audit.KindHuman || send.Detail["subscribers"] != "2" || send.Detail["delivered"] != "1" ||
		send.Detail["dropped"] != "1" {
		t.Errorf("the send's record: %+v", send)
	}
	if subscribed != 2 {
		t.Errorf("%d subscriptions logged", subscribed)
	}
}

// An agent drafts and a person sends; an agent, or a program's token,
// sending is refused before anything goes. At most three a day go, and a
// fourth needs --force with a reason, which the log keeps.
func TestOnlyAPersonSendsAndOnlyAFewADay(t *testing.T) {
	root, _ := builtSite(t)
	ps := newPushService(t)
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	b := newBrowser("/sub/one")
	b64 := base64.RawURLEncoding
	if err := pushSubs(root).Add(webpush.Subscription{Endpoint: ps.URL + b.path, P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()),
		Auth: b64.EncodeToString(b.auth)}); err != nil {
		t.Fatal(err)
	}
	agent := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindAI, Model: "a-model", Verified: true}
	d, err := draftPush(root, agent, "Leak season", "Book a check before winter", "/contact", "the forecast says frost")
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []*Caller{agent, {Name: "ci", Role: auth.RoleAdmin, Kind: audit.KindService, Verified: true}} {
		if _, err := sendPush(context.Background(), root, who, pushSendOpts{Draft: d.ID}); err == nil ||
			!strings.Contains(err.Error(), "sent by a person") {
			t.Errorf("%s sent: %v", who.Kind, err)
		}
	}
	if len(ps.got) != 0 {
		t.Fatal("something was sent for an agent")
	}
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true}
	sent, err := sendPush(context.Background(), root, dana, pushSendOpts{Draft: d.ID})
	if err != nil || sent.Delivered != 1 {
		t.Fatalf("%+v %v", sent, err)
	}
	plain, _ := webpush.Decrypt(b.key, b.auth, ps.got["/sub/one"])
	if !strings.Contains(string(plain), `"title":"Leak season"`) {
		t.Errorf("the draft's words were not sent: %s", plain)
	}
	if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Draft: d.ID}); err == nil {
		t.Error("a draft was sent twice")
	}
	for i := 0; i < 2; i++ {
		if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "Update"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "A fourth"}); err == nil ||
		!strings.Contains(err.Error(), "3 is the most") {
		t.Errorf("a fourth in a day: %v", err)
	}
	if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "A fourth", Force: true}); err == nil {
		t.Error("--force with no reason sent")
	}
	if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "Burst main on Elm Street", Force: true,
		Reason: "water is off for the street"}); err != nil {
		t.Errorf("forced with a reason: %v", err)
	}
	evs, _ := audit.Read(auditPath(root))
	forced := false
	for _, e := range evs {
		forced = forced || (e.Action == "app.push.send" && e.Detail["forced"] == "water is off for the street")
	}
	if !forced {
		t.Error("the log does not say why the limit was passed")
	}
	// Off, nothing is sent.
	if err := cmdConfig(root, []string{"set", "app.push", "false"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "x", Force: true, Reason: "y"}); err == nil {
		t.Error("sent with notifications off")
	}
	// A page off the site is not opened from a notification.
	if _, err := pushMessage("x", "", "https://elsewhere.example/"); err == nil {
		t.Error("an address off the site was taken as the page")
	}
}

// Sends at the same moment take the day's last place once: the count and
// the place are taken under one lock, so of several sends with one place
// left, one goes and the rest are refused, and nothing more is recorded.
func TestSendsAtOnceTakeTheLastPlaceOnce(t *testing.T) {
	root, _ := builtSite(t)
	ps := newPushService(t)
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	b := newBrowser("/sub/one")
	b64 := base64.RawURLEncoding
	if err := pushSubs(root).Add(webpush.Subscription{Endpoint: ps.URL + b.path, P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()),
		Auth: b64.EncodeToString(b.auth)}); err != nil {
		t.Fatal(err)
	}
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true}
	for i := 0; i < pushPerDay-1; i++ {
		if _, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "Earlier"}); err != nil {
			t.Fatal(err)
		}
	}
	const at = 6
	var wg sync.WaitGroup
	errs := make([]error, at)
	for i := range at {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = sendPush(context.Background(), root, dana, pushSendOpts{Title: "At once"})
		}()
	}
	wg.Wait()
	went := 0
	for _, err := range errs {
		if err == nil {
			went++
		} else if !strings.Contains(err.Error(), "is the most") {
			t.Errorf("refused for another reason: %v", err)
		}
	}
	if went != 1 {
		t.Errorf("%d of %d sends at once went, with one place left", went, at)
	}
	book, err := readPushBook(root)
	if err != nil {
		t.Fatal(err)
	}
	if n := book.sentToday(time.Now()); n != pushPerDay {
		t.Errorf("%d sends recorded today, not %d", n, pushPerDay)
	}
	for _, s := range book.Sent {
		if s.Title == "At once" && s.Delivered != 1 {
			t.Errorf("the send that went is recorded as %+v", s)
		}
	}
}

// A draft sent from two places at once goes once: the draft is claimed in
// the same locked step as the day's count, so of the sends that read it
// waiting, one goes and the rest are told it was sent.
func TestADraftSentAtOnceGoesOnce(t *testing.T) {
	root, _ := builtSite(t)
	ps := newPushService(t)
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	b := newBrowser("/sub/one")
	b64 := base64.RawURLEncoding
	if err := pushSubs(root).Add(webpush.Subscription{Endpoint: ps.URL + b.path, P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()),
		Auth: b64.EncodeToString(b.auth)}); err != nil {
		t.Fatal(err)
	}
	agent := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindAI, Model: "a-model", Verified: true}
	d, err := draftPush(root, agent, "Leak season", "Book a check before winter", "/contact", "")
	if err != nil {
		t.Fatal(err)
	}
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true}
	const at = 6
	var wg sync.WaitGroup
	errs := make([]error, at)
	for i := range at {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = sendPush(context.Background(), root, dana, pushSendOpts{Draft: d.ID})
		}()
	}
	wg.Wait()
	went := 0
	for _, err := range errs {
		if err == nil {
			went++
		} else if !strings.Contains(err.Error(), "no draft") {
			t.Errorf("refused for another reason: %v", err)
		}
	}
	if went != 1 {
		t.Errorf("one draft went %d times", went)
	}
}
