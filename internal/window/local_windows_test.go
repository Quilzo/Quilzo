// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// hand is somebody at the mouse and the keyboard of this computer: what a
// person presses is told apart from what a page presses by itself, so only
// Windows' own input will do.
type hand struct {
	t *testing.T
	w *Window
}

var (
	setCursor  = user32.NewProc("SetCursorPos")
	mouseEvent = user32.NewProc("mouse_event")
	keyEvent   = user32.NewProc("keybd_event")
	toScreen   = user32.NewProc("ClientToScreen")
)

func (h hand) js(s string) string {
	c := make(chan string, 1)
	h.w.Script(s, func(v string, err error) {
		if err != nil {
			v = "no: " + err.Error()
		}
		c <- v
	})
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		return "no answer"
	}
}

func (h hand) until(what string, is func() bool) bool {
	h.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if is() {
			return true
		}
	}
	h.t.Errorf("never came: %s (at %s, %s)", what, h.w.At(), h.js("document.title+' / '+document.body?.innerText"))
	return false
}

func (h hand) sees(js string) bool {
	h.t.Helper()
	return h.until(js, func() bool { return h.js("!!("+js+")") == "true" })
}

// at gives where an element is on the screen.
func (h hand) at(selector string) (x, y uintptr, ok bool) {
	q, _ := json.Marshal(selector)
	var r []float64
	if json.Unmarshal([]byte(h.js("(()=>{const e=document.querySelector("+string(q)+");if(!e)return null;const r=e.getBoundingClientRect();return [(r.x+r.width/2)*devicePixelRatio,(r.y+r.height/2)*devicePixelRatio]})()")), &r) != nil || len(r) != 2 {
		return 0, 0, false
	}
	p := struct{ x, y int32 }{int32(r[0]), int32(r[1])}
	_, _, _ = toScreen.Call(h.w.hwnd, uintptr(unsafe.Pointer(&p)))
	return uintptr(p.x), uintptr(p.y), true
}

func (h hand) press(selector string) {
	h.t.Helper()
	_, _, _ = setWindowPos.Call(h.w.hwnd, ^uintptr(0), 0, 0, 0, 0, 0x3) // above all others, or the press goes to them
	x, y, ok := h.at(selector)
	if !ok {
		h.t.Errorf("there is no %s", selector)
		return
	}
	_, _, _ = setCursor.Call(x, y)
	time.Sleep(60 * time.Millisecond)
	_, _, _ = mouseEvent.Call(2, 0, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
	_, _, _ = mouseEvent.Call(4, 0, 0, 0, 0)
}

func (h hand) back() {
	_, _, _ = mouseEvent.Call(0x80, 0, 0, 1, 0)
	time.Sleep(30 * time.Millisecond)
	_, _, _ = mouseEvent.Call(0x100, 0, 0, 1, 0)
}

func (h hand) keys(vk ...uintptr) {
	for _, k := range vk {
		_, _, _ = keyEvent.Call(k, 0, 0, 0)
		time.Sleep(20 * time.Millisecond)
	}
	for i := range vk {
		_, _, _ = keyEvent.Call(vk[len(vk)-1-i], 0, 2, 0)
		time.Sleep(20 * time.Millisecond)
	}
}

// answer presses a button of the box that says something, and says whether
// there was one.
func answer(says string, button uintptr) bool {
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _, _ := findWindow.Call(0, 0, uintptr(unsafe.Pointer(wincom.Wide("#32770"))), uintptr(unsafe.Pointer(wincom.Wide("Quilzo"))))
		if b == 0 {
			continue
		}
		var text [500]uint16
		item, _, _ := user32.NewProc("GetDlgItem").Call(b, 0xffff)
		_, _, _ = user32.NewProc("SendMessageW").Call(item, 0x000D, 500, uintptr(unsafe.Pointer(&text[0])))
		if syscall.UTF16ToString(text[:]) != says {
			continue
		}
		_, _, _ = postMessage.Call(b, 0x0111, button, 0)
		return true
	}
	return false
}

// chooses names a file in Windows' own box for choosing one.
func chooses(file string) bool {
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		b, _, _ := findWindow.Call(0, 0, uintptr(unsafe.Pointer(wincom.Wide("#32770"))), uintptr(unsafe.Pointer(wincom.Wide("Open"))))
		if b == 0 {
			continue
		}
		time.Sleep(700 * time.Millisecond) // it fills itself first
		name, _, _ := user32.NewProc("GetDlgItem").Call(b, 1148)
		if name == 0 {
			continue
		}
		_, _, _ = user32.NewProc("SendMessageW").Call(name, 0x000C, 0, uintptr(unsafe.Pointer(wincom.Wide(file))))
		_, _, _ = postMessage.Call(b, 0x0111, 1, 0)
		return true
	}
	return false
}

const served = `<!doctype html><meta charset=utf-8><title>Made here</title>
<style>body{font:18px "Segoe UI";margin:2rem} a,button{display:block;width:max-content;padding:.6rem 1rem;margin:.4rem 0;background:#dde}</style>
<h1>Made here</h1>
<a id=next href="/next">Next</a>
<a id=site href="%[1]s/" target=_blank>Open the site</a>
<a id=far href="https://example.com/page">Far away</a>
<a id=farnew href="https://example.com/new" target=_blank>Far away, in a new window</a>
<a id=mail href="mailto:asha@example.com">Write</a>
<a id=bad href="ms-settings:about">A program</a>
<a id=file href="/list.csv" download>The list</a>
<a id=filenew href="/list.csv" target=_blank>The list, in a new window</a>
<button id=popup onclick="const w=open('', 'x', 'width=500,height=400'); w.location='/next?popped'; w.name2='kept'">In a small window</button>
<textarea id=words></textarea>
<input type=file id=choose>
<iframe id=film src="https://films.example/1" width=500 height=90></iframe>
<iframe srcdoc="<script>const go = () => fetch('https://framed.example/x').catch(()=>{}); go(); setInterval(go, 300)</script>" sandbox=allow-scripts hidden></iframe>
<script>
document.getElementById("words").addEventListener("input", () => addEventListener("beforeunload", e => e.preventDefault()));
document.cookie = "seen=1; SameSite=Strict";
const out = {};
const tries = async (name, fn) => { try { out[name] = String(await fn()) } catch (e) { out[name] = "no: " + e.name } };
const wait = (ms) => new Promise((_, no) => setTimeout(() => no(new Error("slow")), ms));
(async () => {
  await tries("host", () => location.origin + " " + isSecureContext);
  await tries("post", async () => (await fetch("/echo", {method: "POST", body: "Grüße"})).text());
  await tries("other", async () => (await fetch("%[1]s/echo", {method: "POST", body: "over there"})).text());
  await tries("https", async () => (await fetch("https://example.com/", {mode: "no-cors"})).type);
  await tries("http", async () => (await fetch("http://example.com/", {mode: "no-cors"})).type);
  await tries("figures", async () => (await fetch("http://127.0.0.1:%[2]s/echo", {method: "POST", mode: "no-cors"})).type);
  await tries("socket", () => Promise.race([new Promise((ok, no) => { const s = new WebSocket("wss://example.com/"); s.onopen = () => ok("open"); s.onerror = () => no(new Error("shut")) }), wait(8000)]));
  await tries("camera", async () => (await navigator.mediaDevices.getUserMedia({video: true})).id);
  await tries("place", () => new Promise((ok, no) => navigator.geolocation.getCurrentPosition(ok, e => no({name: "code " + e.code}))));
  await tries("notices", () => Notification.requestPermission());
  await tries("host objects", () => typeof chrome.webview?.hostObjects?.sync?.anything?.name);
  document.title = "Tried";
  await fetch("/report", {method: "POST", body: JSON.stringify(out)});
})();
</script>`

// TestPagesOfAServer is somebody in a window that shows what a server on
// this computer makes: links, new windows, files, going back, and closing it
// with something unsaved. None of it reaches the internet.
func TestPagesOfAServer(t *testing.T) {
	if os.Getenv("NEED_VIEW") == "" {
		t.Skip("NEED_VIEW is not set")
	}
	listen := func() (net.Listener, string) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ := net.SplitHostPort(l.Addr().String())
		return l, port
	}
	la, pa := listen()
	lb, pb := listen()
	a, b := "http://localhost:"+pa, "http://localhost:"+pb
	var loads atomic.Int32
	reports := make(chan map[string]string, 40)
	serve := func(title string) http.Handler {
		mux := http.NewServeMux()
		page := func(rw http.ResponseWriter, s string) {
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(rw, s)
		}
		mux.HandleFunc("/{$}", func(rw http.ResponseWriter, r *http.Request) {
			if title == "studio" {
				page(rw, fmt.Sprintf(served, b, pa))
				return
			}
			page(rw, "<!doctype html><title>The site</title><h1>The site</h1><p id=o></p><script>document.getElementById('o').textContent = opener ? 'opened' : 'alone'</script>")
		})
		mux.HandleFunc("/next", func(rw http.ResponseWriter, r *http.Request) {
			loads.Add(1)
			page(rw, "<!doctype html><title>Next page</title><h1>Next page</h1><a id=home href='/'>Home</a>")
		})
		mux.HandleFunc("/alone", func(rw http.ResponseWriter, r *http.Request) {
			page(rw, `<!doctype html><title>By itself</title><script>open("/next?by-itself"); location.href = "https://example.com/by-itself"</script>`)
		})
		mux.HandleFunc("/echo", func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Access-Control-Allow-Origin", a)
			s, _ := io.ReadAll(r.Body)
			fmt.Fprintf(rw, "%s %s", r.Method, s)
		})
		mux.HandleFunc("/list.csv", func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Content-Type", "text/csv")
			rw.Header().Set("Content-Disposition", `attachment; filename="My list.csv"`)
			_, _ = io.WriteString(rw, "a,b\n1,2\n")
		})
		mux.HandleFunc("/report", func(rw http.ResponseWriter, r *http.Request) {
			var got map[string]string
			_ = json.NewDecoder(r.Body).Decode(&got)
			reports <- got
		})
		return mux
	}
	for l, title := range map[net.Listener]string{la: "studio", lb: "site"} {
		s := &http.Server{Handler: serve(title), ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = s.Serve(l) }()
		defer s.Close()
	}

	// Somebody else on this PC, at the same numbers of its other address, which
	// is the one a browser asks for localhost first.
	var others atomic.Int32
	for _, port := range []string{pa, pb} {
		l, err := net.Listen("tcp", net.JoinHostPort("::1", port))
		if err != nil {
			t.Errorf("nobody else can be at %s: %v", port, err)
			continue
		}
		s := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			others.Add(1)
			_, _ = io.WriteString(rw, "somebody else")
		})}
		go func() { _ = s.Serve(l) }()
		defer s.Close()
	}
	defer func() {
		if n := others.Load(); n != 0 {
			t.Errorf("another account's server was asked %d times", n)
		}
	}()

	folder := t.TempDir()
	outside := make(chan string, 20)
	saved := make(chan string, 20)
	backs := make(chan string, 20)
	lost := make(chan string, 20)
	gone := make(chan string, 90)
	refused := make(chan string, 200)
	profile, err := os.MkdirTemp("", "local")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	own := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(rw, "<!doctype html><title>Own</title><h1>Own %s</h1>", r.URL.Path)
	})
	start := time.Now()
	since := func(what string) { t.Logf("%-36s %6d ms", what, time.Since(start).Milliseconds()) }
	hears := func(what string, c chan string) string {
		t.Helper()
		select {
		case s := <-c:
			return s
		case <-time.After(15 * time.Second):
			t.Errorf("nothing came of %s", what)
			return ""
		}
	}
	silent := func(what string, c chan string) {
		t.Helper()
		time.Sleep(400 * time.Millisecond)
		select {
		case s := <-c:
			t.Errorf("%s: %s", what, s)
		default:
		}
	}

	err = Run(profile, func(app *App) error {
		stages := 0
		app.stage = func(what string) {
			if stages++; stages == 1 && what != "it is written in the window: desk" {
				t.Errorf("somebody sees an empty window until after this: %s", what)
			}
			since(what)
		}
		app.refused = func(u string) {
			select {
			case refused <- u:
			default:
			}
		}
		desk, err := app.Open(Options{ID: "desk", Title: "Desk", Width: 500, Height: 300, Handler: own, Wait: "One moment"})
		if err != nil {
			return err
		}
		w, err := app.Open(Options{ID: "studio", Title: "Your web app", Group: "desk", Handler: own, Wait: "Opening your web app…", Local: true,
			Outside: func(u string) { outside <- u }, Downloads: folder, Path: "wait",
			Back: func(at string) string { backs <- at; return a + "/next?again" },
			Lost: func(at string) { lost <- at }, Gone: func(s string) { gone <- s },
			Saved: func(f string, err error) { saved <- fmt.Sprintf("%s %v", filepath.Base(f), err) }})
		if err != nil {
			return err
		}
		if err := desk.Lead(a+"/", a); err == nil {
			t.Error("a window for this program's own pages was led to a server")
		}
		if err := w.Lead("https://example.com/", "https://example.com"); err == nil {
			t.Error("a window was led to the internet")
		}
		if err := w.Lead(b+"/", a); err == nil {
			t.Error("a window was led to a server nobody named")
		}
		go func() {
			defer app.do(func() { app.stop(nil) })
			h := hand{t, w}
			if !h.sees(`document.title === "Own"`) {
				return
			}
			since("its own page is there")
			start = time.Now()
			if err := w.Lead(a+"/", a, b); err != nil {
				t.Error(err)
				return
			}
			var got map[string]string
			select {
			case got = <-reports:
			case <-time.After(60 * time.Second):
				t.Error("the page never reported")
				return
			}
			since("the server's page tried everything")
			for name, want := range map[string]string{"host": a + " true", "post": "POST Grüße", "other": "POST over there"} {
				if got[name] != want {
					t.Errorf("%s: %q, want %q", name, got[name], want)
				}
			}
			for _, name := range []string{"http", "figures", "socket", "camera", "place"} {
				if !strings.HasPrefix(got[name], "no: ") {
					t.Errorf("%s: %q, and it was to be refused", name, got[name])
				}
			}
			if got["notices"] != "denied" || got["host objects"] != "undefined" && got["host objects"] != "no: Error" {
				t.Errorf("notices %q, host objects %q", got["notices"], got["host objects"])
			}
			heard := map[string]bool{}
			for _, u := range []string{"https://example.com/", "https://films.example/1", "https://framed.example/x"} {
				h.until(u+" refused by this program", func() bool {
					for len(refused) > 0 {
						heard[<-refused] = true
					}
					return heard[u]
				})
			}

			// Going back once too often stays on the page: the one before it is
			// this program's own, which says that the page is coming, and would
			// say so for ever.
			h.press("h1")
			for range 2 {
				h.back()
				time.Sleep(300 * time.Millisecond)
				h.keys(0x12, 0x25) // Alt and left
				time.Sleep(300 * time.Millisecond)
			}
			if at, title := w.At(), h.js("document.title"); at != a+"/" || title != `"Tried"` {
				t.Errorf("going back led to %s, %s", at, title)
			}

			// What is of the internet opens in the browser, once a person presses it.
			_ = w.Lead(a+"/alone", a, b)
			h.sees(`document.title === "By itself"`)
			silent("a page opened the browser by itself", outside)
			if n := len(app.Local()); n != 1 {
				t.Errorf("%d windows after a page opened one by itself", n)
			}
			_ = w.Lead(a+"/", a, b)
			h.sees(`document.title === "Tried"`)
			h.press("#far")
			if u := hears("a link to the internet", outside); u != "https://example.com/page" {
				t.Error(u)
			}
			h.press("#farnew")
			if u := hears("a link to the internet in a new window", outside); u != "https://example.com/new" {
				t.Error(u)
			}
			h.press("#mail")
			if u := hears("a link to write to somebody", outside); u != "mailto:asha@example.com" {
				t.Error(u)
			}
			h.press("#bad")
			silent("a page started a program", outside)

			// A new window of the server's is one of Quilzo's, and the same
			// page again is the same window.
			for i := range 2 {
				if i == 1 { // it is loaded anew, by which the second press is known to have arrived
					hand{t, app.Local()[1]}.js("window.before = true")
				}
				h.press("#site")
				h.until("the site in a window of its own", func() bool { return len(app.Local()) == 2 })
				site := hand{t, app.Local()[1]}
				site.sees(`document.title === "The site" && !window.before`)
				if site.w.At() != b+"/" {
					t.Error(site.w.At())
				}
			}
			since("the site was opened twice")
			app.Local()[1].Close()
			h.until("one window again", func() bool { return len(app.Local()) == 1 })
			h.press("#popup")
			h.until("a small window", func() bool { return len(app.Local()) == 2 })
			small := hand{t, app.Local()[1]}
			small.sees(`document.title === "Next page"`)
			if s := small.js("innerWidth < 700 && !!opener"); s != "true" {
				t.Errorf("the small window: %s, %s wide", s, small.js("innerWidth"))
			}
			small.js("close()") // as its page can
			h.until("one window once more", func() bool { return len(app.Local()) == 1 })

			// A window closes though its page is stuck.
			h.press("#site")
			h.until("the site once more", func() bool { return len(app.Local()) == 2 })
			stuck := hand{t, app.Local()[1]}
			stuck.sees(`document.title === "The site"`)
			stuck.w.Script(`setTimeout(() => { for (const end = Date.now() + 15000; Date.now() < end;); }, 0)`, func(string, error) {})
			time.Sleep(300 * time.Millisecond)
			closes(t, "a stuck page", stuck.w, letsGo)

			// Files.
			h.press("#file")
			if s := hears("a file", saved); s != "My list.csv <nil>" {
				t.Error(s)
			}
			h.press("#filenew")
			if s := hears("a file in a new window", saved); s != "My list (1).csv <nil>" {
				es, _ := os.ReadDir(folder)
				t.Errorf("%q; in the folder are %v", s, es)
				screen(t, "a-file")
			}
			h.until("no window left of a file", func() bool { return len(app.Local()) == 1 })
			h.until("no empty list of files over the page", func() bool {
				c := make(chan bool, 1)
				app.do(func() { c <- w.listed() })
				return !<-c
			})
			if f, err := os.ReadFile(filepath.Join(folder, "My list (1).csv")); string(f) != "a,b\n1,2\n" {
				t.Errorf("the file holds %q, %v", f, err)
			}
			if at := w.At(); at != a+"/" {
				t.Errorf("a file led the window to %s", at)
			}

			// Going on, loading again, going back, larger and smaller.
			h.press("#next")
			h.sees(`document.title === "Next page"`)
			before := loads.Load()
			h.keys(0x74) // F5
			h.until("the page once more", func() bool { return loads.Load() > before })
			h.sees(`document.title === "Next page"`)
			ratio := h.js("devicePixelRatio")
			h.keys(0x11, 0x6B) // Ctrl and plus
			h.until("larger", func() bool { return h.js("devicePixelRatio") != ratio })
			h.keys(0x11, 0x30) // Ctrl and nought
			h.until("as before", func() bool { return h.js("devicePixelRatio") == ratio })
			x, y, _ := h.at("h1")
			_, _, _ = setCursor.Call(x, y)
			h.back()
			h.sees(`!!document.getElementById("words")`)
			h.keys(0x7B) // F12
			since("pages, keys and the mouse")

			// Closing with something unsaved asks first.
			h.press("#words")
			h.keys(0x41)
			h.sees(`document.getElementById("words").value !== ""`)
			h.keys(0x11, 0x41) // everything,
			h.keys(0x11, 0x43) // copied,
			h.keys(0x23)       // and at its end
			h.keys(0x11, 0x56) // put in again
			h.sees(`document.getElementById("words").value === "aa"`)
			h.press("#choose")
			photo := filepath.Join(folder, "é Asha’s ज photo.jpg")
			if err := os.WriteFile(photo, []byte("a photo"), 0o600); err != nil {
				t.Error(err)
			}
			if !chooses(photo) {
				screen(t, "no-file-chooser")
				t.Error("no file can be chosen")
			}
			h.sees(`document.getElementById("choose").files[0]?.name === "é Asha’s ज photo.jpg"`)
			_, _, _ = postMessage.Call(w.hwnd, wmClose, 0, 0)
			time.Sleep(1500 * time.Millisecond)
			screen(t, "asks-first")
			if len(app.Local()) != 1 {
				t.Error("a window with something unsaved closed without a word")
				return
			}
			if !answer("What you typed here is not saved yet.\n\nClose it anyway?", 7) {
				t.Error("it does not ask in words of its own")
				return
			}
			h.sees(`document.getElementById("words").value !== ""`)

			// The server is gone, and this program's own page comes at once.
			w.Own("fell")
			h.sees(`document.body.innerText.includes("Own /fell")`)
			shut, port := listen()
			_ = shut.Close()
			nobody := "http://localhost:" + port
			if err := w.Lead(nobody+"/x", nobody); err != nil {
				t.Error(err)
			}
			if at := hears("a server that does not answer", lost); at != nobody+"/x" {
				t.Error(at)
			}
			if err := w.Lead(a+"/next", a, b); err != nil {
				t.Error(err)
			}
			h.sees(`document.title === "Next page"`)
			t.Log("two web views:", memory())

			// The process of these windows is ended. They come back by the way
			// asked for, and the other kind of window never notices.
			var pid uint32
			c := make(chan struct{})
			app.do(func() { _ = w.view.Call(viewBrowserPID, uintptr(unsafe.Pointer(&pid))); close(c) })
			<-c
			_ = exec.Command("taskkill", "/F", "/T", "/PID", fmt.Sprint(pid)).Run()
			if at := hears("the end of the web view", backs); at != a+"/next" {
				t.Errorf("the way back was asked for from %s", at)
			}
			h.sees(`location.search === "?again"`)
			if s := (hand{t, desk}).js("document.title"); s != `"Own"` {
				t.Errorf("the other window: %s", s)
			}

			// The web view itself is stuck, which holds up every window. The
			// one that is closed closes, and the others come back.
			if err := w.Lead(a+"/", a, b); err != nil {
				t.Error(err)
			}
			h.press("#site")
			h.until("the site beside a page", func() bool { return len(app.Local()) == 2 })
			also := hand{t, app.Local()[1]}
			also.sees(`document.title === "The site"`)
			stands(t, app, also.w)
			closes(t, "a stuck web view", also.w, 2*letsGo)
			if at := hears("the end of a stuck web view", backs); at != a+"/" {
				t.Errorf("the way back was asked for from %s", at)
			}
			h.sees(`location.search === "?again"`)
			h.until("one window after the stuck one", func() bool { return len(app.Local()) == 1 })

			// A page that ends again and again: its window says so, stays,
			// and can be tried again. The other goes on.
			for range most + 1 {
				h.sees(`document.title === "Next page"`)
				kill := `Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | Where-Object { $_.CommandLine -like '*--type=renderer*' -and $_.CommandLine -like '*` + filepath.Base(profile) + `-local*' } | ForEach-Object { Stop-Process -Force -Id $_.ProcessId }`
				if out, err := exec.Command("powershell", "-NoProfile", "-Command", kill).CombinedOutput(); err != nil {
					t.Logf("%v %s", err, out)
				}
				time.Sleep(700 * time.Millisecond)
			}
			halted := func() bool {
				c := make(chan bool, 1)
				app.do(func() { c <- w.halted })
				return <-c
			}
			if h.until("a window that gives up", halted) {
				screen(t, "gave-up")
				if s := (hand{t, desk}).js("document.title"); s != `"Own"` {
					t.Errorf("the other window: %s", s)
				}
				_, _, _ = postMessage.Call(w.hwnd, wmPressed, 0, 0)
				h.sees(`document.title === "Next page"`)
			}

			// What a page asks is asked, and a yes is one.
			h.js(`setTimeout(() => { document.title = confirm("Shall I?") + "" }, 0)`)
			if !answer("Shall I?", 6) {
				t.Error("a page cannot ask")
			}
			h.sees(`document.title === "true"`)
			h.js(`addEventListener("beforeunload", e => e.preventDefault())`)
			h.press("h1")
			_, _, _ = postMessage.Call(w.hwnd, wmClose, 0, 0)
			if !answer("What you typed here is not saved yet.\n\nClose it anyway?", 6) {
				t.Error("it does not ask a second time")
			}
			h.until("the window closed", func() bool { return len(app.Local()) == 0 })
			none := make(chan bool, 1)
			app.do(func() { none <- app.local.env == nil && app.made.env != nil })
			if !<-none {
				t.Error("a web view without a window stays")
			}
			time.Sleep(3 * time.Second)
			t.Log("one web view:", memory())
		}()
		return nil
	})
	if errors.Is(err, ErrNoView) {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// closes presses a window's own button for closing it, and sees it close.
func closes(t *testing.T, what string, w *Window, within time.Duration) {
	t.Helper()
	from := time.Now()
	_, _, _ = postMessage.Call(w.hwnd, wmClose, 0, 0)
	for there := uintptr(1); there != 0; there, _, _ = user32.NewProc("IsWindow").Call(w.hwnd) {
		if time.Since(from) > within+5*time.Second {
			t.Errorf("with %s the window stays", what)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("with %s the window closed after %d ms", what, time.Since(from).Milliseconds())
}

// stands has the web view of a window stand still for good.
func stands(t *testing.T, app *App, w *Window) {
	t.Helper()
	var pid uint32
	c := make(chan struct{})
	app.do(func() { _ = w.view.Call(viewBrowserPID, uintptr(unsafe.Pointer(&pid))); close(c) })
	<-c
	h, err := syscall.OpenProcess(0x0800, false, pid) // PROCESS_SUSPEND_RESUME
	if err != nil {
		t.Errorf("the web view is not reached: %v", err)
		return
	}
	defer syscall.CloseHandle(h)
	_, _, _ = syscall.NewLazyDLL("ntdll.dll").NewProc("NtSuspendProcess").Call(uintptr(h))
}

// TestLettersAsLargeAsWindowsHasThem is somebody who has Windows' letters
// larger, for all that is on the screen.
func TestLettersAsLargeAsWindowsHasThem(t *testing.T) {
	if os.Getenv("NEED_VIEW") == "" {
		t.Skip("NEED_VIEW is not set")
	}
	const key = `HKCU\Software\Microsoft\Accessibility`
	has := func(n string) {
		if out, err := exec.Command("reg", "add", key, "/v", "TextScaleFactor", "/t", "REG_DWORD", "/d", n, "/f").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	defer func() { _ = exec.Command("reg", "delete", key, "/v", "TextScaleFactor", "/f").Run() }()
	has("200")
	profile, err := os.MkdirTemp("", "letters")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	err = Run(profile, func(app *App) error {
		w, err := app.Open(Options{ID: "desk", Title: "Desk", Width: 500, Height: 300, Wait: "One moment", Handler: http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(rw, `<!doctype html><title>Letters</title><p style="font:16px/20px 'Segoe UI';width:max-content">Large enough</p>`)
		})})
		if err != nil {
			return err
		}
		go func() {
			defer w.Close()
			h := hand{t, w}
			// Twice as large, and with as much room as ever. This tells too when
			// a web view comes that no longer does its part.
			h.sees(`document.title === "Letters" && devicePixelRatio === 2 && document.querySelector("p").offsetHeight === 20`)
			if wide := h.js("innerWidth"); wide < "470" || wide > "500" {
				t.Errorf("the page has room for %s, and it is to have 500 less the frame, larger", wide)
			}
			screen(t, "large-letters")
			has("100")
			_, _, _ = user32.NewProc("SendMessageW").Call(w.hwnd, wmSettings, 0, 0) // Windows lets nobody post this one
			h.until("they are as they were", func() bool {
				c := make(chan bool, 1)
				app.do(func() { c <- app.letters == 100 })
				return <-c
			})
		}()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAnotherStillHasTheFolder is a Quilzo that takes the place of an older
// one: the older one's web view is still ending, was started another way, and
// lets nobody else have the folder they share until it is gone.
func TestAnotherStillHasTheFolder(t *testing.T) {
	if os.Getenv("NEED_VIEW") == "" {
		t.Skip("NEED_VIEW is not set")
	}
	page := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(rw, "<!doctype html><title>Here</title><p>Here")
	})
	const older = "QUILZO_TRIAL_HAS"
	if profile := os.Getenv(older); profile != "" {
		if err := Run(profile, func(app *App) error {
			app.made.asked += " --disable-databases"
			w, err := app.Open(Options{ID: "older", Title: "Older", Handler: page})
			if err != nil {
				return err
			}
			go func() {
				defer w.Close()
				hand{t, w}.sees(`document.title === "Here"`)
				fmt.Println("it is there")
				_, _ = io.Copy(io.Discard, os.Stdin)
			}()
			return nil
		}); err != nil {
			t.Error(err)
		}
		return
	}
	profile, err := os.MkdirTemp("", "older")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	cmd := exec.Command(os.Args[0], "-test.run=^TestAnotherStillHasTheFolder$")
	cmd.Env = append(os.Environ(), older+"="+profile)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, len("it is there"))); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	time.AfterFunc(3*time.Second, func() { _ = in.Close() })
	tried := 0
	err = Run(profile, func(app *App) error {
		app.stage = func(what string) {
			t.Logf("%-36s %6d ms", what, time.Since(start).Milliseconds())
			if strings.HasPrefix(what, "no view yet") {
				tried++
			}
		}
		w, err := app.Open(Options{ID: "newer", Title: "Newer", Handler: page})
		if err != nil {
			return err
		}
		go func() {
			defer w.Close()
			hand{t, w}.sees(`document.title === "Here"`)
		}()
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if tried == 0 {
		t.Error("the older one was in nobody's way, so this shows nothing")
	}
	_, _ = io.Copy(io.Discard, out)
	_ = cmd.Wait()
}

// screen takes a picture of the whole screen, for whoever looks at the run.
func screen(t *testing.T, name string) {
	dir := os.Getenv("PICTURES")
	if dir == "" {
		return
	}
	cmd := exec.Command("powershell", "-NoProfile", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object Drawing.Bitmap $b.Width,$b.Height; [Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('`+filepath.Join(dir, name+".png")+`')`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("no picture of the screen: %v %.200s", err, out)
	}
}
