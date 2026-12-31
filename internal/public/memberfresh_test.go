// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/member"
)

// A session copied from a browser reads what its member may read. It does
// not change how the account is signed in to: whoever had one could add a
// passkey of their own, take the member's away, make the recovery codes
// theirs, or delete the account, for as long as the session lasted.
func TestAnOldSessionCannotTakeTheAccountOver(t *testing.T) {
	st, store := memberSite(t, "open")
	now := time.Now()
	store.Now = func() time.Time { return now }
	ada := &visitor{t: t, st: st, site: "same-origin"}
	d, second := newDevice(t), newDevice(t)
	if w, out := signUp(t, ada, d, "Ada", ""); w.Code != 200 {
		t.Fatalf("signing up: %d %v", w.Code, out)
	}
	id := ada.memberID(t)
	_, start := ada.json("/account/passkey/start", nil)
	if w, out := ada.json("/account/passkey/finish", second.registration(t, start["challenge"].(string))); w.Code != 200 {
		t.Fatalf("just signed in, a second passkey: %d %v", w.Code, out)
	}
	key := base64.RawURLEncoding.EncodeToString(second.id)

	now = now.Add(time.Hour)
	thief := &visitor{t: t, st: st, site: "same-origin", cookie: ada.cookie}
	w, out := thief.json("/account/passkey/start", nil)
	if w.Code != http.StatusForbidden || out["prove"] != true || out["challenge"] != nil {
		t.Errorf("a session of an hour ago adds a passkey: %d %v", w.Code, out)
	}
	for path, values := range map[string]url.Values{
		"/account/passkey/remove": {"id": {key}},
		"/account/codes":          nil,
		"/account/delete":         {"confirm": {"delete"}},
	} {
		w := thief.form(path, values)
		if body := w.Body.String(); w.Code != http.StatusForbidden || !strings.Contains(body, "Use your passkey once more") ||
			!strings.Contains(body, `id="signin-button"`) || strings.Contains(body, `tabindex="-1">Save your recovery codes`) {
			t.Errorf("%s from a session of an hour ago: %d", path, w.Code)
		}
	}
	m, err := store.Get(id)
	if err != nil || len(m.Passkeys) != 2 {
		t.Fatalf("the account after that: %v %v", m, err)
	}

	// The member shows their passkey again, and is asked nothing more.
	if w := signIn(t, ada, d); w.Code != 200 {
		t.Fatalf("signing in again: %d", w.Code)
	}
	if w := ada.form("/account/passkey/remove", url.Values{"id": {key}}); w.Code != http.StatusSeeOther {
		t.Errorf("just signed in, taking a passkey away: %d", w.Code)
	}
	if w := ada.form("/account/delete", url.Values{"confirm": {"delete"}}); w.Code != http.StatusSeeOther {
		t.Errorf("just signed in, deleting the account: %d", w.Code)
	}
}

// Taking a passkey away signs out whatever was signed in elsewhere, the lost
// phone it was on being why it is taken away, and a sign-in with it that was
// under way comes to nothing.
func TestTakingAPasskeyAwaySignsOutElsewhere(t *testing.T) {
	st, store := memberSite(t, "open")
	ada := &visitor{t: t, st: st, site: "same-origin"}
	d, lost := newDevice(t), newDevice(t)
	signUp(t, ada, d, "Ada", "")
	_, start := ada.json("/account/passkey/start", nil)
	ada.json("/account/passkey/finish", lost.registration(t, start["challenge"].(string)))
	phone := &visitor{t: t, st: st, site: "same-origin"}
	if w := signIn(t, phone, lost); w.Code != 200 {
		t.Fatalf("the phone signing in: %d", w.Code)
	}
	bea := &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, bea, newDevice(t), "Bea", "")
	m, _ := store.Get(ada.memberID(t))
	cred := m.Passkeys[1]

	if w := ada.form("/account/passkey/remove",
		url.Values{"id": {base64.RawURLEncoding.EncodeToString(lost.id)}}); w.Code != http.StatusSeeOther {
		t.Fatalf("taking it away: %d", w.Code)
	}
	if _, err := store.SessionMember(phone.cookie); err == nil {
		t.Error("the lost phone is still signed in")
	}
	if ada.memberID(t) != m.ID || bea.memberID(t) == "" {
		t.Error("somebody else was signed out")
	}
	cred.SignCount += 10
	if err := store.Used(m.ID, cred); err != member.ErrNotFound {
		t.Errorf("a sign-in with the passkey taken away meanwhile: %v", err)
	}
}

// The page asks for the passkey by itself: before the three forms are sent,
// and, for another passkey, when the server says to.
func TestTheAccountPageAsksForThePasskeyFirst(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed, and CI must run this test")
		}
		t.Skip("node is not installed; CI runs this")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "account.js"), []byte(accountJS), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := `const fs = require("fs"), vm = require("vm"), path = require("path");
const script = fs.readFileSync(path.join(process.argv[2], "account.js"), "utf8");
const did = [];
let signedIn = false, submit = null, click = null;
const buf = new ArrayBuffer(1);
const form = {
  addEventListener: function (type, f) { submit = f; },
  querySelector: function () { return {}; },
  submit: function () { did.push("sent"); }
};
const add = { addEventListener: function (type, f) { click = f; } };
const g = {
  URL: URL, URLSearchParams: URLSearchParams, atob: atob, btoa: btoa, setTimeout: setTimeout,
  PublicKeyCredential: function () {},
  document: {
    getElementById: function (id) { return id === "add-passkey" ? add : null; },
    querySelectorAll: function (q) { return q === "form[data-prove]" ? [form] : [{ value: "AAAA" }]; },
    body: { getAttribute: function () { return null; } }
  },
  location: { href: "https://shop.example/account", origin: "https://shop.example", search: "", hash: "",
    assign: function (to) { did.push(to); } },
  navigator: { credentials: {
    get: function (o) { did.push("passkey of " + o.publicKey.allowCredentials.length); return Promise.resolve({ id: "k",
      response: { clientDataJSON: buf, authenticatorData: buf, signature: buf } }); },
    create: function () { did.push("made"); return Promise.resolve({ id: "n", response: { clientDataJSON: buf,
      getAuthenticatorData: function () { return buf; }, getPublicKey: function () { return buf; },
      getPublicKeyAlgorithm: function () { return -7; } } }); }
  } },
  fetch: function (to) {
    if (to.endsWith("/signin/finish")) signedIn = true;
    if (to.endsWith("/passkey/start") && !signedIn) {
      return Promise.resolve({ ok: false, json: function () { return Promise.resolve({ error: "again", prove: true }); } });
    }
    return Promise.resolve({ ok: true, json: function () { return Promise.resolve({ challenge: "AAAA",
      rp: {}, user: { id: "AAAA" } }); } });
  }
};
g.window = g;
vm.runInNewContext(script, g);
let stopped = false;
submit({ preventDefault: function () { stopped = true; } });
setTimeout(function () {
  did.push(stopped ? "|" : "not stopped");
  signedIn = false;
  click();
  setTimeout(function () { process.stdout.write(did.join(", ")); }, 200);
}, 200);
`
	if err := os.WriteFile(filepath.Join(dir, "harness.js"), []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, filepath.Join(dir, "harness.js"), dir).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := "passkey of 1, sent, |, passkey of 1, made, /account?done=passkey-added"; string(out) != want {
		t.Errorf("the page did %q, want %q", out, want)
	}
}
