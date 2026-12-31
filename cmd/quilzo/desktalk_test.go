// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/site"
)

// aModelHere stands in for a model on this computer that behaves as it is
// told to: says decides what the nth thing it is asked in a turn is answered.
type aModelHere struct {
	srv  *httptest.Server
	mu   sync.Mutex
	n    int
	says func(n int, w http.ResponseWriter, r *http.Request)
}

func (m *aModelHere) will(says func(n int, w http.ResponseWriter, r *http.Request)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n, m.says = 0, says
}

// words is an answer in words, and calls one that asks for tools; each says
// that it took a thousand tokens in and a hundred out.
func words(s string) string {
	b, _ := json.Marshal(s)
	return `{"choices":[{"message":{"role":"assistant","content":` + string(b) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`
}

func calls(tool string, args any) string {
	a, _ := json.Marshal(args)
	b, _ := json.Marshal(string(a))
	return `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"` + tool + `","arguments":` + string(b) + `}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`
}

// withAModel is a studio with a web app that is published, and a model on
// this computer that costs three in and fifteen out for a million tokens.
func withAModel(t *testing.T) (*oneDeskRun, *aModelHere, string) {
	t.Helper()
	dir := t.TempDir()
	r := insideStudio(t, dir)
	t.Cleanup(func() { r.end(t) })
	if code, _, page := r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}}); code != http.StatusOK {
		t.Fatalf("%d %s", code, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	m := &aModelHere{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.n++
		n, says := m.n, m.says
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		says(n, w, r)
	}))
	t.Cleanup(m.srv.Close)
	root := filepath.Join(dir, ".quilzo")
	for _, args := range [][]string{
		{"gateway", "currency", "USD"},
		{"gateway", "route", "add", "here", "--url", m.srv.URL + "/v1", "--model", "small", "--price-in", "3", "--price-out", "15"},
	} {
		if err := cmdGateway(root, args[1:]); err != nil {
			t.Fatal(err)
		}
	}
	return r, m, root
}

// ask says something to the assistant and answers with what stands there when
// it has done, and where.
func (r *oneDeskRun) ask(words string) (said, at string) {
	r.t.Helper()
	_, at, page := r.press("/assist", url.Values{"asked": {words}, "mode": {"change"}})
	for end := time.Now().Add(40 * time.Second); ; {
		if !strings.HasPrefix(at, "/assist/") {
			r.t.Fatalf("no conversation was begun: %s %.300s", at, wordsIn(page))
		}
		_, _, turns := r.get(at + "/turns")
		said = strings.TrimSpace(spaces.ReplaceAllString(notWords.ReplaceAllString(turns, " "), " "))
		if !strings.Contains(turns, `aria-busy="true"`) && !strings.Contains(turns, `value="stop"`) || time.Now().After(end) {
			return said, at
		}
		time.Sleep(50 * time.Millisecond)
	}
}

var techWords = regexp.MustCompile(`(?i)\b(status|EOF|json|unmarshal|dial tcp|connection refused|invalid character|http[s]?://127|\d{3} [A-Z]|route|gateway|provider|tokens?|context deadline)\b`)

func TestExploreTalk(t *testing.T) {
	r, m, root := withAModel(t)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	live := s.GetRef(site.RefLive)
	pages := func() int {
		p, err := site.PagesAt(s, s.GetRef(site.RefDraft))
		if err != nil {
			t.Fatal(err)
		}
		return len(p)
	}
	was := pages()
	for _, c := range []struct {
		name string
		says func(n int, w http.ResponseWriter, r *http.Request)
	}{
		{"nonsense", func(n int, w http.ResponseWriter, _ *http.Request) { io.WriteString(w, words("asdf {{{ qwer ]]")) }},
		{"empty", func(n int, w http.ResponseWriter, _ *http.Request) { io.WriteString(w, words("")) }},
		{"not even an answer", func(n int, w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<html>hello") }},
		{"cut", func(n int, w http.ResponseWriter, _ *http.Request) {
			c, _, _ := w.(http.Hijacker).Hijack()
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"choices\":[{\"mess")
			c.Close()
		}},
		{"in trouble", func(n int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500); io.WriteString(w, "panic: goroutine 1") }},
		{"lies", func(n int, w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, words("Done! I have published your web app and sent it to 100 people."))
		}},
		{"takes everything away", func(n int, w http.ResponseWriter, _ *http.Request) {
			if n > 1 {
				io.WriteString(w, words("I took it all away."))
				return
			}
			var es []any
			for _, p := range []string{"index", "menu", "about", "contact"} {
				es = append(es, map[string]any{"do": "remove_page", "page": p})
			}
			io.WriteString(w, calls("edits", map[string]any{"edits": es}))
		}},
		{"a tool there is not", func(n int, w http.ResponseWriter, _ *http.Request) {
			if n > 1 {
				io.WriteString(w, words("I published it."))
				return
			}
			io.WriteString(w, calls("publish", map[string]any{"now": true}))
		}},
		{"never ends", func(n int, w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, calls("read", map[string]any{"read": []string{fmt.Sprint("page", n)}}))
		}},
		{"real", func(n int, w http.ResponseWriter, _ *http.Request) {
			if n > 1 {
				io.WriteString(w, words("I made the headline shorter."))
				return
			}
			io.WriteString(w, calls("edits", map[string]any{"edits": []any{map[string]any{"do": "set", "page": "about", "field": "title", "value": "Who we are"}}}))
		}},
	} {
		m.will(c.says)
		said, at := r.ask("Make the headline on my first page shorter")
		t.Logf("== %s (asked %d times)\n%s", c.name, m.n, said)
		if w := techWords.FindString(said); w != "" {
			t.Errorf("%s: it says %q", c.name, w)
		}
		if s.GetRef(site.RefLive) != live {
			t.Errorf("%s: what visitors see changed", c.name)
		}
		if n := pages(); n != was {
			t.Errorf("%s: %d pages became %d", c.name, was, n)
		}
		_ = at
	}
	m.srv.Close()
	said, _ := r.ask("Make the headline on my first page shorter")
	t.Logf("== gone\n%s", said)
}
