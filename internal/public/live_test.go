// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A reader of a thread is told when somebody posts in it.
func TestALiveStreamSaysWhenAThreadChanges(t *testing.T) {
	st, _, _ := boardSite(t, "post")
	srv := httptest.NewServer(st.Handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/live/board/talk/index", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("the stream answered %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}

	ada := &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, ada, newDevice(t), "Ada", "")
	go func() {
		time.Sleep(300 * time.Millisecond)
		say(ada, "index", "hello")
	}()
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		if lines.Text() == "event: changed" {
			return
		}
	}
	t.Fatal("no change was announced after a post")
}

// The page runs the script by its hash, and an app's own, and nothing else,
// even when it is answered "not modified" from a cache.
func TestALivePageAllowsOnlyItsScript(t *testing.T) {
	st, _, _ := boardSite(t, "post")
	v := &visitor{t: t, st: st}
	w := v.do(http.MethodGet, "/", nil, "")
	if !strings.Contains(w.Body.String(), "<script>"+liveJS+"</script>") {
		t.Fatal("the page does not carry the live script")
	}
	if !strings.Contains(w.Body.String(), `data-live="/live/board/talk/index"`) {
		t.Error("the posts list is not marked for live updates")
	}
	csp := w.Header().Get("Content-Security-Policy")
	only := "script-src " + NativeScript + " " + liveHash
	if got := reScriptSrc.FindString(csp); got != only {
		t.Errorf("script-src is %q", got)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	rec := httptest.NewRecorder()
	st.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("a conditional request answered %d", rec.Code)
	}
	if got := reScriptSrc.FindString(rec.Header().Get("Content-Security-Policy")); got != only {
		t.Errorf("a 304 carries %q, which would stop the cached page's script", got)
	}
	// A page with no comments runs only the app's.
	if plain := v.do(http.MethodGet, "/plain", nil, "").Body.String(); strings.Contains(plain, liveJS) ||
		strings.Count(plain, "<script>") != 1 {
		t.Error("a page with no thread carries the live script")
	}
}

func TestAStaticCopyHasNoLiveUpdates(t *testing.T) {
	st, _, _ := boardSite(t, "post")
	files, err := st.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(files["index.html"]), liveJS) {
		t.Error("a static copy carries a script for a server it does not have")
	}
}

func TestALiveStreamIsOnlyForAThreadAVisitorMayRead(t *testing.T) {
	st, _, _ := boardSite(t, "post")
	v := &visitor{t: t, st: st}
	for _, path := range []string{"/live/board/talk/plain", "/live/board/other/index",
		"/live/board/talk/lounge", "/live/board/talk/", "/live/board/"} {
		if w := v.do(http.MethodGet, path, nil, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s answered %d", path, w.Code)
		}
	}
	// One address holds a handful of streams at most.
	for i := 0; i < livePerSource; i++ {
		if !st.liveAcquire("203.0.113.9") {
			t.Fatalf("stream %d was refused", i+1)
		}
	}
	if w := v.do(http.MethodGet, "/live/board/talk/index", nil, ""); w.Code != http.StatusTooManyRequests {
		t.Errorf("a stream over the limit answered %d", w.Code)
	}
}

// A field may be called action, matches or closest: the browser then answers
// for the form's own by that name with the field, and a script that asked
// for them sent somebody's record nowhere and told them to check their
// connection. This runs the shipped script under Node with such a form.
func TestTheScriptSendsAFormWhateverItsFieldsAreCalled(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed, and CI must run this test")
		}
		t.Skip("node is not installed; CI runs this")
	}
	dir := t.TempDir()
	harness := `const fs = require("fs"), vm = require("vm");
const on = {}, sent = [];
const app = { id: "tasks", contains: () => false, setAttribute: () => {}, removeAttribute: () => {},
  getAttribute: () => null, querySelector: () => null, querySelectorAll: () => [] };
const document = { readyState: "complete", activeElement: null, documentElement: { classList: { add: () => {} } },
  addEventListener: (n, f) => { on[n] = f; }, querySelector: () => app, getElementById: () => app,
  querySelectorAll: (s) => s === "[data-app]" ? [app] : [] };
const field = { tagName: "INPUT" };
const has = { "data-app-send": "", action: "/my/tasks" };
const form = { action: field, matches: field, closest: field, parentNode: { closest: () => app },
  getAttribute: (n) => n in has ? has[n] : null, hasAttribute: (n) => n in has };
const ctx = { document, URLSearchParams, URL, FormData: function () { return [["action", "call them"]]; },
  location: { pathname: "/plan", search: "" }, addEventListener: () => {},
  fetch: (u, o) => { sent.push([String(u), String(o.body)]); return new Promise(() => {}); } };
ctx.window = { DOMParser: true, fetch: ctx.fetch };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8"), ctx);
let stopped = false;
try { on.submit({ target: form, preventDefault: () => { stopped = true; } }); } catch (e) { sent.push(String(e)); }
process.stdout.write(JSON.stringify([stopped, sent]));
`
	for name, body := range map[string]string{"live.js": liveJS, "harness.js": harness} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(node, filepath.Join(dir, "harness.js"), filepath.Join(dir, "live.js")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	if want := `[true,[["/my/tasks","action=call+them"]]]`; string(out) != want {
		t.Errorf("sent %s, want %s", out, want)
	}
}
