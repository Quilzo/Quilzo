// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// With forms that wait offline, every page carries the one script, as
// written here, allowed by its hash and by nothing broader, and the
// worker gains what keeps a form; the page the worker answers with
// carries the same script under a policy naming the same hash. Off, there
// is neither.
func TestOfflineFormsAreOneScriptAllowedByItsHash(t *testing.T) {
	st, _ := withForm(t)
	st.OfflineForms = true
	w := get(st, "/", nil)
	page := w.Body.String()
	if strings.Count(page, "<script>") != 1 || !strings.Contains(page, offlineFormsTag) {
		t.Fatalf("the page does not carry the script as written:\n%s", page)
	}
	sum := sha256.Sum256([]byte(offlineFormsJS))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	policy := w.Header().Get("Content-Security-Policy")
	if s := regexp.MustCompile(`script-src[^;]*`).FindString(policy); s != "script-src "+hash {
		t.Errorf("the policy allows %q; the script is %s", s, hash)
	}
	if !strings.Contains(policy, "worker-src 'self'") {
		t.Errorf("the policy does not let the page register the worker: %s", policy)
	}
	if got := ScriptsIn(page); len(got) != 1 || got[0].On != "app.offline_forms" {
		t.Errorf("the page's script is named %+v", got)
	}
	js := get(st, "/sw.js", nil).Body.String()
	for _, want := range []string{
		"url.pathname.startsWith('/form/')", "application/x-www-form-urlencoded",
		"sync.register('quilzo-forms')", "FORMS_OLDEST = 86100",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the worker lacks %s", want)
		}
	}
	if strings.Contains(js, "FORMS_TAG") || strings.Contains(js, "FORMS_POLICY") || strings.Contains(js, "FORMS_NEVER_LIST") ||
		strings.Contains(js, "unregister()") {
		t.Errorf("the worker is not filled in, or retires itself:\n%s", js)
	}
	tag, _ := json.Marshal(offlineFormsTag)
	pol, _ := json.Marshal("default-src 'none'; script-src " + hash + "; worker-src 'self'")
	if !strings.Contains(js, string(tag)) || !strings.Contains(js, string(pol)) {
		t.Error("the page the worker answers with does not carry the script under its hash")
	}
	if int((form.OldestPage - 5*time.Minute).Seconds()) != 86100 {
		t.Error("the worker's oldest page no longer follows form.OldestPage")
	}

	st.OfflineForms = false
	forget(st)
	if strings.Contains(get(st, "/", nil).Body.String(), "<script>") {
		t.Error("off, a page still carries the script")
	}
	if !strings.Contains(get(st, "/sw.js", nil).Body.String(), "unregister()") {
		t.Error("off, the worker does not retire")
	}
}

// formChromium is the headless browser these tests drive, or a skip.
func formChromium(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("QUILZO_TEST_CHROMIUM"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	found, _ := filepath.Glob(filepath.Join(home, ".cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"))
	if len(found) == 0 {
		t.Skip("no Chromium here (set QUILZO_TEST_CHROMIUM)")
	}
	return found[len(found)-1]
}

// eval runs expr in the page as its own scripts run, awaiting a promise,
// and decodes what it answers into out.
func eval(ctx context.Context, t *testing.T, p *cdp.Page, expr string, out any) {
	t.Helper()
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := p.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true,
		"returnByValue": true}, &r); err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	if r.Exception != nil {
		t.Fatalf("%s: %s %s", expr, r.Exception.Text, r.Exception.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		if err := json.Unmarshal(r.Result.Value, out); err != nil {
			t.Fatalf("%s: %s: %v", expr, r.Result.Value, err)
		}
	}
}

// waitFor polls expr in the page until it answers true.
func waitFor(ctx context.Context, t *testing.T, p *cdp.Page, expr, what string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var ok bool
		var r struct {
			Result struct {
				Value bool `json:"value"`
			} `json:"result"`
		}
		if err := p.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true,
			"returnByValue": true}, &r); err == nil {
			ok = r.Result.Value
		}
		if ok {
			return
		}
	}
	var page string
	eval(ctx, t, p, "document.documentElement.outerHTML", &page)
	t.Fatalf("waited for %s; the page is:\n%.2000s", what, page)
}

// In a real browser, a form sent while the device is offline is kept,
// the page says so, nothing reaches the site; when the device is back
// online the form arrives as typed, the page says it has gone and the
// device keeps nothing. That is so when the page's online event asks, and
// when the browser's sync event does with no page asking. A form opened
// more than a day before is not kept.
//
// The network is taken away by the browser's own emulation
// (Network.emulateNetworkConditions), for the page and for its service
// worker, so the page sees navigator.onLine false and the worker's fetch
// fails as it does on a train.
func TestAFormSentOfflineIsKeptAndSentWhenTheConnectionReturns(t *testing.T) {
	exe := formChromium(t)
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, map[string]any{
		"index":   map[string]any{"title": "Home"},
		"contact": map[string]any{"title": "Contact", "form": "contact", "layout": "contact"},
		"intake":  map[string]any{"title": "Intake", "form": "intake", "layout": "intake"}}, "first", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	layouts, err := render.NewLayouts(map[string]string{
		"page": tpl,
		"contact": `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
			`<form method="post" action="/form/contact"><input name="name"><input name="email">` +
			`<input type="hidden" name="form_started" id="stamp"><button>Send</button></form></body></html>`,
		"intake": `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
			`<form method="post" action="/form/intake"><input name="name"><input name="email">` +
			`<input type="hidden" name="form_started" id="stamp"><button>Send</button></form></body></html>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := &form.Set{Forms: []form.Form{{Name: "contact", Notice: "Kept 90 days, used only to reply.",
		Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line, Required: true},
			{Name: "email", Label: "Email", Kind: form.Email}}},
		{Name: "intake", Notice: "Kept 30 days, read by the clinic only.",
			Fields: []form.Field{{Name: "name", Label: "What brings you in", Kind: form.Line, Required: true, Sensitive: true},
				{Name: "email", Label: "Email", Kind: form.Email}}}}}
	st := New(s, layouts)
	st.Forms = &Forms{Set: func() (*form.Set, error) { return set, nil }, Store: fs}
	st.OfflineForms = true
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		st.Handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	profile := t.TempDir()
	b, err := cdp.Launch(ctx, cdp.Options{Path: exe, Profile: filepath.Join(profile, "p"), Stderr: io.Discard,
		Env:  []string{"HOME=" + profile, "TMPDIR=" + profile, "LANG=C.UTF-8"},
		Args: []string{"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1"}})
	if err != nil {
		t.Skipf("the browser does not start here: %v", err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Navigate(ctx, srv.URL+"/contact"); err != nil {
		t.Fatal(err)
	}
	waitFor(ctx, t, p, "navigator.serviceWorker.ready.then(() => !!navigator.serviceWorker.controller)",
		"the worker to control the page")

	worker, offline := network(ctx, t, b, p)
	send := func(name string, stamp time.Time) {
		t.Helper()
		eval(ctx, t, p, fmt.Sprintf(`(() => { const f = document.forms[0]; f.name.value = %q; `+
			`f.email.value = "dana@example.org"; document.getElementById("stamp").value = %q; f.submit(); return true })()`,
			name, form.Stamp(st.stampKey(), "/form/contact", stamp)), nil)
	}

	offline(true)
	waitFor(ctx, t, p, "navigator.onLine === false", "the page to be offline")
	send("Dana", time.Now().Add(-10*time.Second))
	waitFor(ctx, t, p, `document.title === "Kept until you are back online"`, "the page that says the form is kept")
	waitFor(ctx, t, p, `(document.getElementById("qz-forms-state") || {}).textContent === `+
		`"A form you sent is waiting on this device, and is sent when the connection returns."`, "the page to say it waits")
	if n := posts.Load(); n != 0 {
		t.Fatalf("%d posts reached the site while offline", n)
	}
	if got, _ := fs.List("contact"); len(got) != 0 {
		t.Fatalf("stored while offline: %+v", got)
	}

	offline(false)
	waitFor(ctx, t, p, `(document.getElementById("qz-forms-state") || {}).textContent === `+
		`"The form you sent while offline has now been sent."`, "the page to say it has gone")
	got, err := fs.List("contact")
	if err != nil || len(got) != 1 || got[0].Values["name"] != "Dana" || got[0].Values["email"] != "dana@example.org" {
		t.Fatalf("what arrived: %+v %v", got, err)
	}
	// The page has said so, and then has the worker forget it.
	waitFor(ctx, t, p, `new Promise((ok) => { const r = indexedDB.open("quilzo-forms"); r.onsuccess = () => { `+
		`const t = r.result.transaction(["waiting", "done"]); let n = 0; `+
		`t.objectStore("waiting").count().onsuccess = (e) => { n += e.target.result }; `+
		`t.objectStore("done").count().onsuccess = (e) => { n += e.target.result }; t.oncomplete = () => ok(n === 0) } })`,
		"the device to keep nothing after sending")

	// Where the browser has Background Sync, its sync event sends what is
	// kept, with no page asking: here the page stays offline, so it fires
	// no online event, the worker has the network back, and the browser's
	// sync is dispatched as the browser would when its connection returns.
	regs, stop := b.Subscribe(func(e cdp.Event) bool {
		return e.SessionID == p.Session && e.Method == "ServiceWorker.workerRegistrationUpdated"
	})
	defer stop()
	if err := p.Call(ctx, "ServiceWorker.enable", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	var registration string
	for registration == "" {
		select {
		case e := <-regs:
			var u struct {
				Registrations []struct {
					ID    string `json:"registrationId"`
					Scope string `json:"scopeURL"`
				} `json:"registrations"`
			}
			_ = json.Unmarshal(e.Params, &u)
			for _, r := range u.Registrations {
				if strings.HasPrefix(r.Scope, srv.URL) {
					registration = r.ID
				}
			}
		case <-ctx.Done():
			t.Fatal("the worker's registration was never reported")
		}
	}
	if err := p.Navigate(ctx, srv.URL+"/contact"); err != nil {
		t.Fatal(err)
	}
	offline(true)
	waitFor(ctx, t, p, "navigator.onLine === false", "the page to be offline")
	send("Sam", time.Now().Add(-10*time.Second))
	waitFor(ctx, t, p, `document.title === "Kept until you are back online"`, "the page that says the form is kept")
	if err := b.Call(ctx, *worker, "Network.emulateNetworkConditions", map[string]any{"offline": false, "latency": 0,
		"downloadThroughput": -1, "uploadThroughput": -1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Call(ctx, "ServiceWorker.dispatchSyncEvent", map[string]any{"origin": srv.URL,
		"registrationId": registration, "tag": "quilzo-forms", "lastChance": false}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(ctx, t, p, `(document.getElementById("qz-forms-state") || {}).textContent === `+
		`"The form you sent while offline has now been sent."`, "the page to say the sync sent it")
	if got, _ := fs.List("contact"); len(got) != 2 {
		t.Fatalf("after the sync: %+v", got)
	}
	offline(false)

	// A form whose page is more than a day old is not kept, since the
	// site would refuse it; the visitor is told to send it again.
	if err := p.Navigate(ctx, srv.URL+"/contact"); err != nil {
		t.Fatal(err)
	}
	offline(true)
	waitFor(ctx, t, p, "navigator.onLine === false", "the page to be offline")
	send("Kim", time.Now().Add(-25*time.Hour))
	waitFor(ctx, t, p, `document.title === "Not sent: send it again"`, "the page that says to send it again")
	offline(false)
	if err := p.Navigate(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.List("contact"); len(got) != 2 {
		t.Errorf("a day-old form was kept and sent: %+v", got)
	}

	// A form with a field marked sensitive is never kept on the device:
	// offline, the visitor is told it was not sent, and nothing of it
	// waits in the browser's database or reaches the site later.
	if err := p.Navigate(ctx, srv.URL+"/intake"); err != nil {
		t.Fatal(err)
	}
	before := posts.Load()
	offline(true)
	waitFor(ctx, t, p, "navigator.onLine === false", "the page to be offline")
	send("A rash since Tuesday", time.Now().Add(-10*time.Second))
	waitFor(ctx, t, p, `document.title === "Not sent: send it again"`, "the page that says a sensitive form was not kept")
	var waiting int
	eval(ctx, t, p, `new Promise((ok) => { const r = indexedDB.open("quilzo-forms"); r.onsuccess = () => { `+
		`const t = r.result.transaction("waiting"); t.objectStore("waiting").count().onsuccess = (e) => ok(e.target.result) } })`, &waiting)
	if waiting != 0 {
		t.Errorf("a sensitive form waits on the device: %d", waiting)
	}
	offline(false)
	if err := p.Navigate(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.List("intake"); len(got) != 0 || posts.Load() != before {
		t.Errorf("a sensitive form sent offline reached the site later: %+v", got)
	}
}

// network takes the network from a page and its service worker, and gives it
// back, with the worker's session once it has.
func network(ctx context.Context, t *testing.T, b *cdp.Browser, p *cdp.Page) (*string, func(on bool)) {
	t.Helper()
	// The emulation is set on the page and on its service worker, which
	// is a target of its own: set on the page alone, the worker's fetch
	// still reaches the site.
	var worker string
	return &worker, func(on bool) {
		t.Helper()
		if worker == "" {
			var ts struct {
				Infos []struct {
					TargetID string `json:"targetId"`
					Type     string `json:"type"`
				} `json:"targetInfos"`
			}
			if err := b.Call(ctx, "", "Target.getTargets", map[string]any{}, &ts); err != nil {
				t.Fatal(err)
			}
			for _, i := range ts.Infos {
				if i.Type != "service_worker" {
					continue
				}
				var a struct {
					SessionID string `json:"sessionId"`
				}
				if err := b.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": i.TargetID, "flatten": true}, &a); err != nil {
					t.Fatal(err)
				}
				worker = a.SessionID
			}
			if worker == "" {
				t.Fatal("no service worker to take the network from")
			}
		}
		// Back online, the worker first: the page's online event has it
		// send at once.
		sessions := []string{p.Session, worker}
		if !on {
			sessions = []string{worker, p.Session}
		}
		for _, session := range sessions {
			if err := b.Call(ctx, session, "Network.enable", map[string]any{}, nil); err != nil {
				t.Fatal(err)
			}
			if err := b.Call(ctx, session, "Network.emulateNetworkConditions", map[string]any{"offline": on, "latency": 0,
				"downloadThroughput": -1, "uploadThroughput": -1}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The worker is told which forms it never keeps: each with a field marked
// sensitive, read as the worker is asked for, and every form when the
// site's forms cannot be read.
func TestTheWorkerIsToldTheFormsItNeverKeeps(t *testing.T) {
	st, _ := setup(t)
	st.OfflineForms = true
	set := &form.Set{Forms: []form.Form{
		{Name: "contact", Fields: []form.Field{{Name: "email", Kind: form.Email}}},
		{Name: "intake", Fields: []form.Field{{Name: "email", Kind: form.Email}, {Name: "symptoms", Kind: form.Para, Sensitive: true}}},
	}}
	var setErr error
	st.Forms = &Forms{Set: func() (*form.Set, error) { return set, setErr }}
	never := func() string {
		js := get(st, "/sw.js", nil).Body.String()
		m := regexp.MustCompile(`const FORMS_NEVER = (.*);`).FindStringSubmatch(js)
		if m == nil {
			t.Fatal("the worker has no list of forms it never keeps")
		}
		return m[1]
	}
	if got := never(); got != `["/form/intake"]` {
		t.Errorf("never kept: %s", got)
	}
	set.Forms[0].Fields[0].Sensitive = true
	if got := never(); got != `["/form/contact","/form/intake"]` {
		t.Errorf("a field marked since is not read: %s", got)
	}
	setErr = errors.New("forms.json is not JSON")
	if got := never(); got != `["*"]` {
		t.Errorf("with the forms unreadable: %s", got)
	}
	st.Forms = nil
	if got := never(); got != `[]` {
		t.Errorf("with no forms: %s", got)
	}
}
