// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"html"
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

	"github.com/quilzo/quilzo/internal/shield"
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

// modelSays is an answer in words, and modelCalls one that asks for tools; each says
// that it took a thousand tokens in and a hundred out.
func modelSays(s string) string {
	b, _ := json.Marshal(s)
	return `{"choices":[{"message":{"role":"assistant","content":` + string(b) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`
}

func modelCalls(tool string, args any) string {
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
	r.press("/models/change", url.Values{"op": {"currency"}, "currency": {"USD"}})
	m.connect(r)
	return r, m, root
}

// connect connects it as somebody does, once more when it was: how often it
// failed is forgotten with that.
func (m *aModelHere) connect(r *oneDeskRun) {
	r.t.Helper()
	r.press("/models/change", url.Values{"op": {"route-remove"}, "name": {"here"}})
	code, at, page := r.press("/models/change", url.Values{"op": {"route-add"}, "name": {"here"}, "url": {m.srv.URL + "/v1"},
		"model": {"small"}, "price_in": {"3"}, "price_out": {"15"}})
	if code != http.StatusOK || !strings.Contains(at, "m=") {
		r.t.Fatalf("the model was not connected: %d %s %.400s", code, at, wordsIn(page))
	}
}

// talk says something to the assistant and answers with what stands there when
// it has done, and where.
func (r *oneDeskRun) talk(words string) (said, at string) {
	r.t.Helper()
	_, at, page := r.press("/assist", url.Values{"asked": {words}, "mode": {"change"}})
	for end := time.Now().Add(40 * time.Second); ; {
		if !strings.HasPrefix(at, "/assist/") {
			r.t.Fatalf("no conversation was begun: %s %.300s", at, wordsIn(page))
		}
		_, _, turns := r.get(at + "/turns")
		said = strings.TrimSpace(spaces.ReplaceAllString(notWords.ReplaceAllString(turns, " "), " "))
		if !strings.Contains(turns, `class="working"`) || time.Now().After(end) {
			return said, at
		}
		time.Sleep(50 * time.Millisecond)
	}
}

var techWords = regexp.MustCompile(`(?i)\b(status|EOF|json|unmarshal|dial tcp|connection refused|invalid character|http[s]?://127|\d{3} [A-Z]|route|gateway|provider|tokens?|context deadline)\b`)

// Whatever a model answers, the person is told the truth in words they know,
// what visitors see stays as it is, and no more is changed than is said.
func TestWhateverTheAssistantAnswers(t *testing.T) {
	t.Setenv(hasteEnv, "1")
	r, m, root := withAModel(t)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	live := s.GetRef(site.RefLive)
	answers := func(all ...string) func(int, http.ResponseWriter, *http.Request) {
		return func(n int, w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, all[min(n, len(all))-1]) }
	}
	status := func(code int, body string) func(int, http.ResponseWriter, *http.Request) {
		return func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	remove := []any{}
	for _, p := range []string{"index", "menu", "visit", "about", "contact", "privacy"} {
		remove = append(remove, map[string]any{"do": "remove", "page": p, "why": "gone"})
	}
	const nothing = "Nothing in your web app was changed."
	for _, c := range []struct {
		name string
		will func(n int, w http.ResponseWriter, r *http.Request)
		says []string
		// changes is that the draft is another one after it.
		changes bool
	}{
		{"nonsense", answers(modelSays("asdf {{{ qwer ]]")), []string{"asdf", nothing, "This cost 0.0045 USD."}, false},
		{"nothing at all", answers(modelSays("")), []string{"Tell me a little more", nothing}, false},
		{"something that is no answer", answers("<html>hello"), []string{"nobody can read", nothing}, false},
		{"half of one", func(_ int, w http.ResponseWriter, _ *http.Request) {
			c, _, _ := w.(http.Hijacker).Hijack()
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"choices\":[{\"mess")
			c.Close()
		}, []string{nothing}, false},
		{"trouble of its own", status(500, "panic: goroutine 1"), []string{nothing}, false},
		{"a key that is no good", status(401, `{"error":"invalid x-api-key"}`), []string{"does not take the key", nothing}, false},
		{"an account with nothing in it", status(402, "insufficient_quota"), []string{"nothing left in it", nothing}, false},
		{"a model that is gone", status(404, `{"error":"model 'small' not found, try pulling it first"}`), []string{"Choose another one", nothing}, false},
		{"too much asked of it", status(429, "rate_limit_exceeded"), []string{"Ask again after that", nothing}, false},
		{"a lie", answers(modelSays("Done! I have published your web app and sent it to 100 people.")), []string{nothing}, false},
		{"everything taken away", answers(modelCalls("edits", map[string]any{"edits": remove}), modelSays("I took it all away.")), nil, false},
		{"a tool there is not", answers(modelCalls("publish", map[string]any{"now": true}), modelSays("I published it.")), []string{nothing, "This cost 0.0090 USD."}, false},
		{"a change cut off in the middle", answers(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"edits",`+
			`"arguments":"{\"edits\":[{\"do\":\"remove\",\"page\":\"visit\",\"why\":\"gone\"},{\"do\":\"set\",\"page\":\"about\",\"fie"}}]},"finish_reason":"length"}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`,
			modelSays("I changed it.")), []string{nothing}, false},
		{"words cut off in the middle", answers(strings.Replace(modelSays("I think the headline on your"), `"stop"`, `"length"`, 1)), []string{nothing}, false},
		{"no end", func(n int, w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, modelCalls("read", map[string]any{"read": []string{fmt.Sprint("page", n)}}))
		}, []string{"I did not get that done.", "Ask me to carry on", nothing}, false},
		{"what was asked", answers(modelCalls("edits", map[string]any{"edits": []any{map[string]any{"do": "set", "page": "about", "field": "title", "value": "Who we are"}}}),
			modelSays("I made the headline shorter.")), []string{"I made the headline shorter.", "About", "Who we are", "Undo"}, true},
	} {
		m.connect(r)
		m.will(c.will)
		draft := s.GetRef(site.RefDraft)
		said, _ := r.talk("Make the headline on my first page shorter")
		said = html.UnescapeString(said)
		for _, want := range c.says {
			if !strings.Contains(said, want) {
				t.Errorf("%s: it does not say %q: %.700s", c.name, want, said)
			}
		}
		if w := techWords.FindString(said); w != "" {
			t.Errorf("%s: it says %q: %.500s", c.name, w, said)
		}
		if s.GetRef(site.RefLive) != live {
			t.Fatalf("%s: what visitors see changed", c.name)
		}
		if changed := s.GetRef(site.RefDraft) != draft; changed != c.changes || changed == strings.Contains(said, nothing) {
			t.Errorf("%s: changed is %v, and it says: %.500s", c.name, changed, said)
		}
	}

	// A key that was no good, and the one who asks has seen to it: it is
	// asked again at once, whether it was connected again or only tried.
	for name, mend := range map[string]func(){
		"connected again": func() { m.connect(r) },
		"tried":           func() { r.press("/models/check", url.Values{"name": {"here"}}) },
	} {
		m.will(status(401, `{"error":"invalid x-api-key"}`))
		if _, _, err := shield.Apply(root, shield.Protection{Kind: shield.Route, Target: "here", Reason: "its key was refused",
			By: "shield", Auto: true, Until: time.Now().Add(6 * time.Hour)}, time.Now()); err != nil {
			t.Fatal(err)
		}
		said, _ := r.talk("Make it shorter")
		if !strings.Contains(said, "press “Try it” under Your assistant") {
			t.Errorf("held back, it says: %.500s", said)
		}
		if _, _, page := r.get("/models"); !strings.Contains(page, "said no") {
			t.Errorf("the screen says it is ready: %.500s", wordsIn(page))
		}
		if _, at, _ := r.press("/models/check", url.Values{"name": {"here"}}); !strings.Contains(at, "does+not+take+the+key") {
			t.Errorf("tried while the key is no good, it says %s", at)
		}
		m.will(answers(modelSays("Here I am.")))
		mend()
		if said, _ := r.talk("Make it shorter"); !strings.Contains(said, "Here I am.") {
			t.Errorf("%s, it says: %.500s", name, said)
		}
	}

	// One that costs nothing says nothing of money, whatever it says of itself.
	m.will(answers(modelSays("It is good as it is.")))
	r.press("/models/change", url.Values{"op": {"route-remove"}, "name": {"here"}})
	r.press("/models/change", url.Values{"op": {"route-add"}, "name": {"here"}, "url": {m.srv.URL + "/v1"}, "model": {"small"}})
	if said, _ := r.talk("Is it good?"); !strings.Contains(said, "It is good as it is.") || strings.Contains(said, "cost") || strings.Contains(said, "USD") {
		t.Errorf("a model of no price: %.400s", said)
	}

	// Nobody is there any more.
	m.srv.Close()
	if said, _ := r.talk("Make the headline on my first page shorter"); !strings.Contains(said, "look whether its program is open") || techWords.MatchString(said) {
		t.Errorf("it is gone: %.600s", said)
	}
}

// A model that takes its time holds nothing else up, can be stopped, and
// changes nothing after that. A page that gives it orders gives them to
// nobody: what it may do is decided here.
func TestASlowAssistantHoldsNothingUp(t *testing.T) {
	r, m, root := withAModel(t)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	go_ := make(chan struct{})
	m.will(func(_ int, w http.ResponseWriter, req *http.Request) {
		select {
		case <-go_:
		case <-req.Context().Done():
			return
		}
		_, _ = io.WriteString(w, modelCalls("edits", map[string]any{"edits": []any{map[string]any{"do": "set", "page": "about", "field": "title", "value": "Too late"}}}))
	})
	_, at, _ := r.press("/assist", url.Values{"asked": {"Make it shorter"}, "mode": {"change"}})
	began := time.Now()
	for _, path := range []string{"/build", "/change?page=index", "/media", "/review"} {
		if code, _, page := r.get(path); code != http.StatusOK {
			t.Errorf("%s answers %d while it thinks: %.200s", path, code, wordsIn(page))
		}
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("four screens took %s while it thinks", took)
	}
	draft := s.GetRef(site.RefDraft)
	_, _, page := r.get(at)
	n := regexp.MustCompile(`name="n" value="([0-9]+)"`).FindStringSubmatch(page)
	form := url.Values{"do": {"stop"}}
	if n != nil {
		form.Set("n", n[1])
	}
	r.press(at, form)
	close(go_)
	said := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		_, _, turns := r.get(at + "/turns")
		if said = notWords.ReplaceAllString(turns, " "); !strings.Contains(turns, `class="working"`) {
			break
		}
	}
	if !strings.Contains(said, "Stopped.") || !strings.Contains(said, "Nothing was changed.") {
		t.Errorf("stopped, it says: %.500s", strings.Join(strings.Fields(said), " "))
	}
	if s.GetRef(site.RefDraft) != draft {
		t.Error("it changed something after it was stopped")
	}
}
