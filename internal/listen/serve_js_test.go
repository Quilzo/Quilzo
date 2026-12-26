// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package listen

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"syscall/js"
	"testing"
	"time"
)

// These run where the code does, as WebAssembly under Node:
//
//	GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" ./internal/listen

// served starts a server and gives back a function that asks it as the
// platform does, and one that stops it.
func served(t *testing.T, h http.HandlerFunc) func(method, url string, head []any, body ...string) got {
	t.Helper()
	ready := make(chan js.Value, 2)
	serve := js.FuncOf(func(_ js.Value, a []js.Value) any { ready <- a[1]; return nil })
	js.Global().Set("quilzo", map[string]any{"serve": serve})
	stop := make(chan struct{})
	ended := make(chan error, 1)
	l := Default()
	l.Stop = stop
	go func() { ended <- l.Serve(&http.Server{Addr: "site", Handler: h}) }()
	take := <-ready
	t.Cleanup(func() {
		close(stop)
		if err := <-ended; err != nil {
			t.Error(err)
		}
		serve.Release()
	})
	return func(method, url string, head []any, body ...string) got {
		t.Helper()
		in := map[string]any{"method": method, "url": url, "host": "app.example", "from": "203.0.113.9:0", "head": head, "read": nil}
		if len(body) > 0 {
			i := 0
			read := js.FuncOf(func(js.Value, []js.Value) any {
				p := js.Global().Get("Promise")
				if i == len(body) {
					return p.Call("resolve", nil)
				}
				u := js.Global().Get("Uint8Array").New(len(body[i]))
				js.CopyBytesToJS(u, []byte(body[i]))
				i++
				return p.Call("resolve", u)
			})
			defer read.Release()
			in["read"] = read
		}
		v, err := await(take.Invoke(in))
		if err != nil {
			t.Fatal(err)
		}
		g := got{t: t, v: v, status: v.Get("status").Int(), head: http.Header{}, empty: v.Get("empty").Bool()}
		for hs, i := v.Get("head"), 0; i < hs.Length(); i += 2 {
			g.head.Add(hs.Index(i).String(), hs.Index(i+1).String())
		}
		return g
	}
}

type got struct {
	t      *testing.T
	v      js.Value
	status int
	head   http.Header
	empty  bool
}

func (g got) next() (string, bool, error) {
	p, err := await(g.v.Call("next"))
	if err != nil || p.IsNull() {
		return "", true, err
	}
	b := make([]byte, p.Length())
	js.CopyBytesToGo(b, p)
	return string(b), false, nil
}

func (g got) all() (string, error) {
	var b strings.Builder
	for {
		p, last, err := g.next()
		if err != nil || last {
			return b.String(), err
		}
		b.WriteString(p)
	}
}

func TestAPlatformsRequestIsAnsweredAsANetworksIs(t *testing.T) {
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, "<p>%s %s %s %s %s %q", r.Method, r.URL.Path, r.URL.Query().Get("q"), r.Host, r.RemoteAddr, b)
	})
	g := ask("POST", "/a%20b?q=1", []any{"Content-Length", "6", "X-A", "1", "X-A", "2"}, "abc", "def")
	body, err := g.all()
	if err != nil {
		t.Fatal(err)
	}
	if want := `<p>POST /a b 1 app.example 203.0.113.9:0 "abcdef"`; g.status != 201 || body != want {
		t.Errorf("answered %d %q, want 201 %q", g.status, body, want)
	}
	if got := g.head.Values("Set-Cookie"); len(got) != 2 {
		t.Errorf("two cookies came as %q", got)
	}
	if ct := g.head.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("an answer that names no type was called %q", ct)
	}
	if n := g.head.Get("Content-Length"); n != fmt.Sprint(len(body)) {
		t.Errorf("its length was said to be %q, of %d", n, len(body))
	}
}

func TestAnAnswerThatMayHaveNoBodyHasNone(t *testing.T) {
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/not-modified" {
			w.WriteHeader(http.StatusNotModified)
		}
		_, _ = io.WriteString(w, "words")
	})
	for _, c := range []struct{ method, url string }{{"HEAD", "/"}, {"GET", "/not-modified"}} {
		g := ask(c.method, c.url, nil)
		if body, err := g.all(); body != "" || err != nil || !g.empty {
			t.Errorf("%s %s came with %q, %v", c.method, c.url, body, err)
		}
	}
}

func TestWhatIsFlushedIsReadBeforeTheAnswerEnds(t *testing.T) {
	more := make(chan bool)
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "one")
		_ = http.NewResponseController(w).Flush()
		<-more
		_, _ = io.WriteString(w, "two")
	})
	g := ask("GET", "/live", nil)
	if p, _, _ := g.next(); p != "one" {
		t.Fatalf("the first piece was %q", p)
	}
	close(more)
	if rest, err := g.all(); rest != "two" || err != nil {
		t.Fatalf("the rest was %q, %v", rest, err)
	}
}

func TestAReaderWhoLeavesEndsTheRequest(t *testing.T) {
	ended := make(chan error, 1)
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
		_, err := io.WriteString(w, "for nobody")
		ended <- err
	})
	ask("GET", "/live", nil).v.Call("end")
	select {
	case err := <-ended:
		if err == nil {
			t.Error("writing to somebody who had gone worked")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler was never told")
	}
}

func TestAHandlerThatPanicsEndsItsOwnAnswerOnly(t *testing.T) {
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/late" {
			_, _ = io.WriteString(w, "half")
			_ = http.NewResponseController(w).Flush()
		}
		if r.URL.Path != "/" {
			panic("on purpose")
		}
		_, _ = io.WriteString(w, "well")
	})
	if g := ask("GET", "/early", nil); g.status != 500 {
		t.Errorf("a panic before the answer was %d", g.status)
	}
	g := ask("GET", "/late", nil)
	if body, err := g.all(); err == nil {
		t.Errorf("half an answer passed for a whole one: %q", body)
	}
	if body, err := ask("GET", "/", nil).all(); body != "well" || err != nil {
		t.Errorf("the next request was answered %q, %v", body, err)
	}
}

func TestALongAnswerWaitsForItsReader(t *testing.T) {
	piece := strings.Repeat("x", 100<<10)
	wrote := make(chan int, 100)
	ask := served(t, func(w http.ResponseWriter, r *http.Request) {
		for i := range 40 {
			if _, err := io.WriteString(w, piece); err != nil {
				return
			}
			wrote <- i
		}
	})
	g := ask("GET", "/film", nil)
	time.Sleep(50 * time.Millisecond)
	if n := len(wrote); n > 8 {
		t.Errorf("%d pieces were held for a reader who had read none", n)
	}
	if body, err := g.all(); len(body) != 40*len(piece) || err != nil {
		t.Errorf("%d bytes arrived of %d, %v", len(body), 40*len(piece), err)
	}
}
