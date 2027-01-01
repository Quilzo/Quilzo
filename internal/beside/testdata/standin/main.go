// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command standin keeps the studio's side of what internal/beside says, and
// nothing more: a program small enough to try the other side with, which can
// also be told to misbehave. Its site is a process of its own, as the
// studio's is.
//
//	standin --root DIR/.quilzo studio --templates DIR/templates
//	standin --root DIR/.quilzo online fetch --json
//
// The second is the letterbox: it gives what comes.json in the store holds,
// once, and writes down that it was asked.
//
// STANDIN says how it misbehaves: "error", "silent", "dies", "deaf", "mute",
// "wrong" or "chatty".
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "site" {
		site(os.Args[2])
		return
	}
	if len(os.Args) == 6 && os.Args[1] == "--root" && strings.Join(os.Args[3:], " ") == "online fetch --json" {
		if err := fetch(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "standin:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "mcp" { // somebody's assistant keeps one running
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	if len(os.Args) != 6 || os.Args[1] != "--root" || os.Args[3] != "studio" || os.Args[4] != "--templates" {
		fmt.Fprintln(os.Stderr, "standin: not started as the studio is:", os.Args[1:])
		os.Exit(2)
	}
	root, how := os.Args[2], os.Getenv("STANDIN")
	switch how {
	case "error":
		say(map[string]any{"error": "Your web work is open in another Quilzo.\nClose that one first."})
		return
	case "silent":
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	case "dies":
		fmt.Fprintln(os.Stderr, "standin: it falls at once")
		os.Exit(3)
	case "wrong":
		say(map[string]any{"ready": true, "studio": "http://example.com:80", "site": "http://localhost:2", "open": "http://example.com:80/desk/" + rand.Text()})
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	case "chatty":
		fmt.Println("this is no line of ours")
		fmt.Println(`{"other":1}`)
	}
	if err := studio(root, how == "deaf"); err != nil {
		say(map[string]any{"error": err.Error()})
		os.Exit(1)
	}
}

func fetch(root string) error {
	f, err := os.OpenFile(filepath.Join(root, "asked.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, time.Now().Format(time.RFC3339Nano))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	at := filepath.Join(root, "comes.json")
	b, err := atomicfile.Read(at)
	if errors.Is(err, os.ErrNotExist) {
		b = []byte("{}")
	} else if err != nil {
		return err
	}
	_, _ = os.Stdout.Write(b)
	_ = os.Remove(at)
	return nil
}

var out sync.Mutex

func say(v any) {
	out.Lock()
	defer out.Unlock()
	_ = json.NewEncoder(os.Stdout).Encode(v)
}

// ports are the two it had last time, where they are free.
func ports(root string) (a, b net.Listener, err error) {
	at := filepath.Join(root, "ports.json")
	var had [2]string
	if s, err := atomicfile.Read(at); err == nil {
		_ = json.Unmarshal(s, &had)
	}
	listen := func(addr string) (net.Listener, error) {
		if addr != "" {
			if l, err := net.Listen("tcp", addr); err == nil {
				return l, nil
			}
		}
		return net.Listen("tcp", "127.0.0.1:0")
	}
	if a, err = listen(had[0]); err != nil {
		return nil, nil, err
	}
	if b, err = listen(had[1]); err != nil {
		return nil, nil, err
	}
	s, _ := json.Marshal([]string{a.Addr().String(), b.Addr().String()})
	return a, b, os.WriteFile(at, s, 0o600)
}

func studio(root string, deaf bool) error {
	for _, dir := range []string{root, filepath.Join(root, "objects")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	a, b, err := ports(root)
	if err != nil {
		return err
	}
	siteAddr := b.Addr().String()
	_ = b.Close()
	child := exec.Command(os.Args[0], "site", siteAddr)
	hold, err := child.StdinPipe() // it ends when this does
	if err != nil {
		return err
	}
	if err := child.Start(); err != nil {
		return err
	}
	at := func(addr string) string { _, port, _ := net.SplitHostPort(addr); return "http://localhost:" + port }
	here, there := at(a.Addr().String()), at(siteAddr)

	session := rand.Text()
	var mu sync.Mutex
	doors := map[string]struct {
		to   string
		till time.Time
	}{}
	door := func(to string) string {
		mu.Lock()
		defer mu.Unlock()
		secret := rand.Text() + rand.Text()
		doors[secret] = struct {
			to   string
			till time.Time
		}{to, time.Now().Add(time.Minute)}
		return here + "/desk/" + secret
	}
	mux := http.NewServeMux()
	page := func(w http.ResponseWriter, title, body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><title>%s</title><style>body{font:18px "Segoe UI",sans-serif;margin:3rem;background:#f0f4f9}a,button{display:block;width:max-content;margin:.6rem 0}textarea{width:30rem;height:6rem}</style><h1>%[1]s</h1>%s`, html.EscapeString(title), body)
	}
	first := func(w http.ResponseWriter, _ *http.Request) {
		page(w, "The stand-in studio", `<a id="site" href="`+there+`/" target="_blank">Open the site</a><a id="build" href="/build">Make something</a><a id="file" href="/copy.zip" download>A copy of everything</a><a id="far" href="https://quilzo.io/">Read more</a><button onclick="fetch('/fall')">Fall</button><button onclick="fetch('/busy?for=8')">Send it</button><textarea id="words" aria-label="Some words"></textarea>`)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { page(w, "A list of pages", "") })
	mux.HandleFunc("GET /build", func(w http.ResponseWriter, r *http.Request) {
		wish := r.URL.Query().Get("say")
		if wish == "" {
			first(w, r)
			return
		}
		if name, ok := strings.CutPrefix(wish, "make a website for "); ok {
			b, _ := json.Marshal(map[string]any{"values": map[string]string{"site.name": name}})
			_ = os.WriteFile(filepath.Join(root, "config.json"), b, 0o600)
			_ = os.MkdirAll(filepath.Join(root, "refs"), 0o700)
			_ = os.WriteFile(filepath.Join(root, "refs", "draft"), []byte("something\n"), 0o600)
		}
		page(w, "What shall it be?", `<textarea id="wish" aria-label="What shall it be?">`+html.EscapeString(wish)+`</textarea>`)
	})
	mux.HandleFunc("GET /assist", func(w http.ResponseWriter, r *http.Request) {
		page(w, "Ask for changes", `<textarea aria-label="What shall be different?">`+html.EscapeString(r.URL.Query().Get("asked"))+`</textarea>`)
	})
	mux.HandleFunc("GET /forms", func(w http.ResponseWriter, _ *http.Request) {
		page(w, "Messages", "<p>Asha asks: is there bread on Sunday?</p>")
	})
	mux.HandleFunc("GET /online", func(w http.ResponseWriter, _ *http.Request) { page(w, "Put it online", "") })
	mux.HandleFunc("GET /copy.zip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="copy.zip"`)
		_, _ = io.WriteString(w, "PK")
	})
	mux.HandleFunc("GET /fall", func(w http.ResponseWriter, _ *http.Request) {
		go func() { time.Sleep(50 * time.Millisecond); os.Exit(3) }()
	})
	mux.HandleFunc("GET /busy", func(_ http.ResponseWriter, r *http.Request) {
		say(map[string]any{"busy": true})
		if n, _ := strconv.Atoi(r.URL.Query().Get("for")); n > 0 { // and it has arrived after so many seconds
			time.AfterFunc(time.Duration(n)*time.Second, func() {
				_ = os.WriteFile(filepath.Join(root, "arrived.txt"), []byte("arrived\n"), 0o600)
				say(map[string]any{"busy": false})
			})
		}
	})
	mux.HandleFunc("GET /done", func(http.ResponseWriter, *http.Request) { say(map[string]any{"busy": false}) })
	mux.HandleFunc("GET /again", func(http.ResponseWriter, *http.Request) { say(map[string]any{"again": true}) })
	mux.HandleFunc("GET /pids", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "[%d,%d]", os.Getpid(), child.Process.Pid)
	})
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret, ok := strings.CutPrefix(r.URL.Path, "/desk/"); ok {
			mu.Lock()
			d, known := doors[secret]
			delete(doors, secret)
			mu.Unlock()
			if !known || time.Now().After(d.till) {
				http.Error(w, "this address was used already", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "desk", Value: session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, d.to, http.StatusSeeOther)
			return
		}
		if c, err := r.Cookie("desk"); (err != nil || c.Value != session) && r.URL.Path != "/pids" {
			http.Error(w, "nobody is signed in", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(a) }()
	say(map[string]any{"ready": true, "studio": here, "site": there, "open": door("/build")})

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		if os.Getenv("STANDIN") == "mute" {
			continue
		}
		var ask struct {
			Open string `json:"open"`
		}
		if json.Unmarshal(in.Bytes(), &ask) != nil || !strings.HasPrefix(ask.Open, "/") {
			say(map[string]any{"error": "That is no page here."})
			continue
		}
		if _, err := url.Parse(ask.Open); err != nil {
			say(map[string]any{"error": "That is no page here."})
			continue
		}
		say(map[string]any{"open": door(ask.Open)})
	}
	if deaf {
		time.Sleep(time.Hour)
	}
	_ = os.WriteFile(filepath.Join(root, "saved.txt"), []byte("saved\n"), 0o600)
	_ = hold.Close()
	_ = child.Wait()
	return srv.Close()
}

func site(addr string) {
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	srv := &http.Server{Addr: addr, ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html lang="en"><title>The finished site</title><h1>The finished site</h1>`)
	})}
	_ = srv.ListenAndServe()
	os.Exit(1)
}
