// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// The page tries what a page of ours needs, and what none may do, and says
// what came of each.
const page = `<!doctype html><meta charset=utf-8><title>A page of its own</title>
<style>body{font:20px "Segoe UI";margin:3rem;background:#f6f2ea;color:#222}</style>
<h1>Good evening</h1><p id=said>…</p>
<iframe hidden src="https://quilzo-other.invalid/in-a-frame"></iframe>
<iframe hidden sandbox=allow-scripts srcdoc="<script>const go = () => { for (const u of ['https://quilzo-first.invalid/framed', 'https://example.org/framed']) fetch(u).catch(() => {}) }; go(); setInterval(go, 300)</script>"></iframe>
<script>
const out = {};
const tries = async (name, fn) => { try { out[name] = String(await fn()) } catch (e) { out[name] = "no: " + e.name } };
const wait = (ms) => new Promise((_, no) => setTimeout(() => no(new Error("slow")), ms));
(async () => {
  await tries("host", () => location.origin + " " + isSecureContext);
  await tries("post", async () => (await fetch("/echo?a=1", {method: "POST", body: "Grüße 🧾", headers: {"X-Mine": "yes"}})).text());
  await tries("large", async () => (await fetch("/size", {method: "POST", body: new Uint8Array(5 << 20)})).text());
  await tries("form", async () => { const f = new FormData(); f.append("name", "Ann"); f.append("file", new File(["inside"], "a.txt"));
    return (await fetch("/form", {method: "POST", body: f})).text() });
  await tries("away", async () => (await fetch("https://example.com/")).status);
  await tries("port", async () => (await fetch("http://127.0.0.1:9/")).status);
  await tries("socket", () => Promise.race([new Promise((ok, no) => { const s = new WebSocket("wss://example.com/"); s.onopen = () => ok("open"); s.onerror = () => no(new Error("shut")) }), wait(4000)]));
  await tries("stored", () => { localStorage.setItem("a", "kept"); return localStorage.getItem("a") });
  await tries("hidden", () => typeof chrome.webview.hostObjects);
  await tries("told", () => Promise.race([new Promise((ok) => { chrome.webview.addEventListener("message", (e) => ok(e.data.said)); fetch("/tell", {method: "POST"}) }), wait(4000)]));
  document.getElementById("said").textContent = "Everything was tried.";
  await fetch("/report", {method: "POST", body: JSON.stringify(out)});
})();
</script>`

func TestAWindow(t *testing.T) {
	start := time.Now()
	since := func(what string) { t.Logf("%-28s %5d ms", what, time.Since(start).Milliseconds()) }
	asked := map[string]bool{}
	wincom.Trace = func(what string, iid syscall.GUID) {
		if s := fmt.Sprintf("%s %08X-%04X-%04X-%X", what, iid.Data1, iid.Data2, iid.Data3, iid.Data4); !asked[s] {
			asked[s] = true
			t.Log(s)
		}
	}
	defer func() { wincom.Trace = func(string, syscall.GUID) {} }()
	var refused sync.Map
	var once sync.Once
	var w *Window
	var app *App
	report := make(chan map[string]string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(rw http.ResponseWriter, r *http.Request) {
		once.Do(func() { since("the page is asked for") })
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(rw, page)
	})
	mux.HandleFunc("/echo", func(rw http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(rw, "%s %s %s %s", r.Method, r.URL.RawQuery, b, r.Header.Get("X-Mine"))
	})
	mux.HandleFunc("/size", func(rw http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		fmt.Fprint(rw, n)
	})
	mux.HandleFunc("/form", func(rw http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil {
			fmt.Fprint(rw, err)
			return
		}
		b, _ := io.ReadAll(f)
		fmt.Fprintf(rw, "%s %s %s", r.FormValue("name"), h.Filename, b)
	})
	framed := make(chan bool, 9)
	mux.HandleFunc("/framed", func(http.ResponseWriter, *http.Request) {
		select {
		case framed <- true:
		default:
		}
	})
	mux.HandleFunc("/tell", func(http.ResponseWriter, *http.Request) { w.Tell(`{"said":"something new"}`) })
	mux.HandleFunc("/report", func(rw http.ResponseWriter, r *http.Request) {
		var got map[string]string
		_ = json.NewDecoder(r.Body).Decode(&got)
		report <- got
	})
	pictures := os.Getenv("PICTURES")
	picture := func(of *Window, name string) {
		c := make(chan error, 1)
		of.Picture(func(b []byte, err error) {
			if err == nil && !strings.HasPrefix(string(b), "\x89PNG") {
				err = errors.New("not a picture")
			}
			if err == nil && pictures != "" {
				err = os.WriteFile(filepath.Join(pictures, name+".png"), b, 0o644)
			}
			c <- err
		})
		select {
		case err := <-c:
			if err != nil {
				t.Errorf("picture of %s: %v", name, err)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("no picture of %s came", name)
		}
	}

	fell := make(chan string, 20)
	profile, err := os.MkdirTemp("", "view")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile) // what the web view has not let go of yet stays; a test's leftovers
	err = Run(profile, func(a *App) error {
		since("windows can be opened")
		app = a
		a.stage = since
		a.refused = func(u string) { refused.Store(u, true) }
		var err error
		w, err = a.Open(Options{ID: "first", Title: "First", Handler: mux, Gone: func(s string) { fell <- s }})
		if err != nil {
			return err
		}
		since("the window is there")
		go func() {
			defer func() { app.do(func() { app.stop(nil) }) }()
			var got map[string]string
			select {
			case got = <-report:
			case <-time.After(60 * time.Second):
				t.Error("the page never reported")
				return
			}
			since("everything was tried")
			habits := make(chan map[int]bool, 1)
			app.do(func() { habits <- maps.Clone(app.does) })
			for which, off := range <-habits {
				if !off {
					t.Errorf("the web view does not do as it was told (%d)", which)
				}
			}
			answer := make(chan string, 1)
			w.Script("[1+1, document.title]", func(s string, err error) { answer <- fmt.Sprint(s, err) })
			if got := <-answer; got != `[2,"A page of its own"]<nil>` {
				t.Errorf("a script of ours came to %s", got)
			}
			for name, want := range map[string]string{
				"host": "https://quilzo-first.invalid true", "post": "POST a=1 Grüße 🧾 yes", "large": "5242880",
				"form": "Ann a.txt inside", "away": "403", "port": "403", "socket": "no: Error", "stored": "kept",
				"told": "something new",
			} {
				// Refused by us, or before it came to us, is both refused.
				if (name == "away" || name == "port") && strings.HasPrefix(got[name], "no: ") {
					continue
				}
				if got[name] != want {
					t.Errorf("%s: %q, want %q", name, got[name], want)
				}
			}
			// What a frame of nobody's asks for is answered and refused as well.
			select {
			case <-framed:
			case <-time.After(5 * time.Second):
				t.Error("a request of a frame was not answered")
			}
			for _, u := range []string{"https://quilzo-other.invalid/in-a-frame", "https://example.org/framed", "https://example.com/"} {
				ok := false
				for end := time.Now().Add(5 * time.Second); !ok && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					_, ok = refused.Load(u)
				}
				if !ok {
					t.Errorf("%s was not refused", u)
				}
			}
			picture(w, "first")
			since("a picture was taken")
			t.Log("one window:", memory())

			var more []*Window
			for i := range 9 {
				one, err := a.Open(Options{ID: fmt.Sprintf("app-%d", i), Title: fmt.Sprint("App ", i), Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
					rw.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprintf(rw, "<!doctype html><title>App %d</title><h1>App %d</h1>", i, i)
				})})
				if err != nil {
					t.Error(err)
					return
				}
				more = append(more, one)
			}
			time.Sleep(3 * time.Second)
			since("ten windows")
			picture(more[8], "tenth")
			t.Log("ten windows:", memory())
			for _, one := range more {
				a.do(func() { _, _, _ = showWindow.Call(one.hwnd, 6) })
			}
			time.Sleep(5 * time.Second)
			t.Log("nine of them put away:", memory())

			// The process all windows share is ended. They come back.
			var pid uint32
			c := make(chan struct{})
			a.do(func() { _ = w.view.Call(viewBrowserPID, uintptr(unsafe.Pointer(&pid))); close(c) })
			<-c
			if out, err := exec.Command("taskkill", "/F", "/T", "/PID", fmt.Sprint(pid)).CombinedOutput(); err != nil {
				t.Errorf("%v %s", err, out)
				return
			}
			gone := time.Now()
			since("the web view is ended")
			select {
			case what := <-fell:
				t.Logf("ended: %s", what)
			case <-time.After(20 * time.Second):
				t.Error("nobody noticed that the web view ended")
				return
			}
			select {
			case <-report:
				t.Logf("all windows were back after %d ms", time.Since(gone).Milliseconds())
			case <-time.After(60 * time.Second):
				t.Error("the page did not come back")
				return
			}
			picture(w, "back")
			for _, one := range more {
				one.Close()
			}
			w.Close()
			time.Sleep(time.Second)
		}()
		return nil
	})
	if errors.Is(err, ErrNoView) && os.Getenv("NEED_VIEW") == "" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}

	// The second start of the day: everything is on the disk and known.
	time.Sleep(2 * time.Second)
	start = time.Now()
	err = Run(profile, func(a *App) error {
		a.stage = since
		_, err := a.Open(Options{ID: "first", Title: "First", Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				since("warm: the page is asked for")
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, "<!doctype html><h1>Here</h1><script>requestAnimationFrame(() => setTimeout(() => fetch('/drawn')))</script>")
			case "/drawn":
				since("warm: it is drawn")
				a.do(func() { a.stop(nil) })
			}
		})})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// memory counts what this program and the web view's processes hold for
// themselves.
func memory() string {
	out, _ := exec.Command("powershell", "-NoProfile", "-Command",
		`$v = Get-Process msedgewebview2 -ErrorAction SilentlyContinue; `+
			`"{0} processes of the web view, {1:n0} MB of their own, {3:n0} MB in use; this program {2:n0} MB" -f @($v).Count, `+
			`(($v | Measure-Object PrivateMemorySize64 -Sum).Sum / 1MB), ((Get-Process -Id `+fmt.Sprint(os.Getpid())+`).PrivateMemorySize64 / 1MB), `+
			`(($v | Measure-Object WorkingSet64 -Sum).Sum / 1MB)`).Output()
	return strings.TrimSpace(string(out))
}
