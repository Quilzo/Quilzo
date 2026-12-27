// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/webpush"
)

// pushSite is a site that offers notifications, with a clock the test
// moves and a rule that takes push.example.net only.
func pushSite(t *testing.T) (*Site, webpush.Store, *time.Time) {
	t.Helper()
	st, _ := setup(t)
	now := time.Now()
	subs := webpush.Dir{Path: t.TempDir()}
	st.Push = &Push{Subs: subs, Key: "BKEY", Now: func() time.Time { return now },
		Check: func(_ context.Context, e string) error {
			if !strings.HasPrefix(e, "https://push.example.net/") {
				return errors.New("not a push service this takes")
			}
			return nil
		}}
	return st, subs, &now
}

// The page asks nothing as it opens: it has a button, and the one script
// it carries is allowed by its hash and nothing else is; the worker it
// registers shows notifications. With notifications off there is no page.
func TestThePushPageAsksOnlyWhenTheButtonIsPressed(t *testing.T) {
	st, _, _ := pushSite(t)
	w := get(st, NotificationsPath, nil)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	page := w.Body.String()
	if !strings.Contains(page, `<button type="button" id="qz-push" data-key="BKEY"`) {
		t.Fatalf("no button:\n%s", page)
	}
	m := regexp.MustCompile(`<script>(.*)</script>`).FindStringSubmatch(page)
	if m == nil || m[1] != pushJS {
		t.Fatal("the page does not carry the script as written")
	}
	sum := sha256.Sum256([]byte(m[1]))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	policy := w.Header().Get("Content-Security-Policy")
	if s := regexp.MustCompile(`script-src[^;]*`).FindString(policy); s != "script-src "+hash {
		t.Errorf("the policy allows %q; the script is %s", s, hash)
	}
	if !strings.Contains(policy, "worker-src 'self'") || !strings.Contains(policy, "connect-src 'self'") {
		t.Errorf("the policy: %s", policy)
	}
	// Permission is asked inside the click handler, and nowhere before it.
	click := strings.Index(pushJS, `addEventListener("click"`)
	if i := strings.Index(pushJS, "pushManager.subscribe("); i < click || click < 0 {
		t.Error("the script subscribes before the button is pressed")
	}
	if strings.Contains(pushJS, "requestPermission") {
		t.Error("the script asks for permission on its own")
	}
	if js := get(st, "/sw.js", nil).Body.String(); !strings.Contains(js, "showNotification(title, opts)") ||
		!strings.Contains(js, "caches.delete(k)") || strings.Contains(js, "unregister()") {
		t.Errorf("the worker for notifications:\n%s", js)
	}
	// Other pages carry no script for it.
	if strings.Contains(get(st, "/about", nil).Body.String(), "qz-push") {
		t.Error("a page other than /notifications carries the button")
	}
	if got := ScriptsIn(page); len(got) != 1 || got[0].On != "app.push, on /notifications" {
		t.Errorf("the page's script is named %+v", got)
	}

	st.Push = nil
	if w := get(st, NotificationsPath, nil); w.Code != http.StatusNotFound {
		t.Errorf("off, the page answers %d", w.Code)
	}
	if w := postPush(st, "/push/subscribe", "{}", true); w.Code != http.StatusNotFound {
		t.Errorf("off, subscribing answers %d", w.Code)
	}
}

func postPush(st *Site, path, body string, sameOrigin bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if sameOrigin {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	return w
}

// A subscription is kept only from the site's own page, with the page's
// stamp, keys a message can be encrypted to and an address the rule
// takes; unsubscribing removes it.
func TestASubscriptionIsKeptOnlyAsTheSitesPageSendsIt(t *testing.T) {
	st, subs, now := pushSite(t)
	page := get(st, NotificationsPath, nil).Body.String()
	stamp := regexp.MustCompile(`data-stamp="([^"]+)"`).FindStringSubmatch(page)[1]
	*now = now.Add(10 * time.Second)
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	b64 := base64.RawURLEncoding
	body := func(endpoint, p256dh, a, stamp string) string {
		b, _ := json.Marshal(map[string]any{"endpoint": endpoint, "keys": map[string]string{"p256dh": p256dh, "auth": a}, "stamp": stamp})
		return string(b)
	}
	good := body("https://push.example.net/wp/1", b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(auth), stamp)
	for name, c := range map[string]struct {
		body string
		same bool
		code int
	}{
		"another site's page":    {good, false, http.StatusForbidden},
		"no stamp":               {body("https://push.example.net/wp/1", b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(auth), ""), true, 400},
		"a key that is no point": {body("https://push.example.net/wp/1", b64.EncodeToString([]byte("nope")), b64.EncodeToString(auth), stamp), true, 400},
		"a short secret":         {body("https://push.example.net/wp/1", b64.EncodeToString(ua.PublicKey().Bytes()), "AAAA", stamp), true, 400},
		"an address inside":      {body("https://10.0.0.1/wp/1", b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(auth), stamp), true, 400},
	} {
		if w := postPush(st, "/push/subscribe", c.body, c.same); w.Code != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if n, _ := subs.Count(); n != 0 {
		t.Fatalf("%d kept from refused requests", n)
	}
	if w := postPush(st, "/push/subscribe", good, true); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	all, _ := subs.All()
	if len(all) != 1 || all[0].Endpoint != "https://push.example.net/wp/1" {
		t.Fatalf("%+v", all)
	}
	// A page opened more than a day ago is reloaded first.
	*now = now.Add(25 * time.Hour)
	if w := postPush(st, "/push/subscribe", good, true); w.Code != 400 || !strings.Contains(w.Body.String(), "reload") {
		t.Errorf("a day-old page: %d %s", w.Code, w.Body.String())
	}
	if w := postPush(st, "/push/unsubscribe", `{"endpoint":"https://push.example.net/wp/1"}`, false); w.Code != http.StatusForbidden {
		t.Errorf("unsubscribed from another site: %d", w.Code)
	}
	if w := postPush(st, "/push/unsubscribe", `{"endpoint":"https://push.example.net/wp/1"}`, true); w.Code != http.StatusNoContent {
		t.Errorf("%d", w.Code)
	}
	if n, _ := subs.Count(); n != 0 {
		t.Errorf("%d left after unsubscribing", n)
	}
}

// Past the most a site keeps, a new subscription is refused and one
// already kept still renews: a stream of addresses that change does not
// fill the disk, and the people subscribed are not dropped by it.
func TestPastTheMostOnlyABrowserAlreadySubscribedRenews(t *testing.T) {
	st, subs, now := pushSite(t)
	st.Push.Most = 2
	page := get(st, NotificationsPath, nil).Body.String()
	stamp := regexp.MustCompile(`data-stamp="([^"]+)"`).FindStringSubmatch(page)[1]
	*now = now.Add(10 * time.Second)
	b64 := base64.RawURLEncoding
	sub := func(n int) int {
		ua, _ := ecdh.P256().GenerateKey(rand.Reader)
		auth := make([]byte, 16)
		_, _ = rand.Read(auth)
		b, _ := json.Marshal(map[string]any{"endpoint": "https://push.example.net/wp/" + strconv.Itoa(n),
			"keys": map[string]string{"p256dh": b64.EncodeToString(ua.PublicKey().Bytes()), "auth": b64.EncodeToString(auth)}, "stamp": stamp})
		return postPush(st, "/push/subscribe", string(b), true).Code
	}
	for n := 1; n <= 2; n++ {
		if code := sub(n); code != http.StatusNoContent {
			t.Fatalf("subscription %d: %d", n, code)
		}
	}
	if code := sub(3); code != http.StatusServiceUnavailable {
		t.Errorf("a third, past the most: %d", code)
	}
	if code := sub(1); code != http.StatusNoContent {
		t.Errorf("a browser already subscribed renewing: %d", code)
	}
	if n, _ := subs.Count(); n != 2 {
		t.Errorf("%d kept, and the most is 2", n)
	}
}

// The site's name, which its people write, goes into the worker as a
// JSON string: quotes, a backslash, a closing tag and a line separator
// stay inside it, and nothing of the template is left unfilled.
func TestTheWorkerTakesTheSitesNameAsAString(t *testing.T) {
	st, _, _ := pushSite(t)
	st.Name = "O'Brien \"&\" \\ </script>\u2028Sons"
	js := get(st, "/sw.js", nil).Body.String()
	want, _ := json.Marshal(st.Name)
	if !strings.Contains(js, "m.title : "+string(want)+";") {
		t.Errorf("the name is not the JSON string %s", want)
	}
	if strings.Contains(js, "PUSH_NAME") || strings.Contains(js, "PUSH_COUNTS") || strings.Contains(js, "PUSH_ICON") || strings.Contains(js, "\u2028") {
		t.Error("the worker is left unfilled, or carries a raw line separator")
	}
	if !strings.Contains(js, `...{"badge":"/icon-monochrome-512.png","icon":"/icon-192.png"},`) {
		t.Error("a notification has no icon")
	}
	// An app counts on its icon what waits to be read; a site has no icon
	// on a phone to count on.
	if !strings.Contains(js, "count = () => false &&") {
		t.Error("a site nobody signs in to counts on an icon")
	}
	accounts, _ := memberSite(t, "open")
	st.Members = accounts.Members
	if js := get(st, "/sw.js", nil).Body.String(); !strings.Contains(js, "count = () => true &&") || !strings.Contains(js, ".then(count)") {
		t.Error("an app does not count")
	}
}
