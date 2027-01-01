// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package pretend is Cloudflare for a rehearsal: it answers as Cloudflare
// does for what cloudput asks, holds what was sent, and can lose an answer
// at any step. Nothing in the program has it; tests do.
package pretend

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
)

// T is what goes wrong being said, as a test does.
type T interface {
	Errorf(format string, args ...any)
	Error(args ...any)
}

// Account is the one account here, and NoAddress the number Cloudflare gives
// where the account has no address of its own yet.
const (
	Account   = "0123456789abcdef0123456789abcdef"
	NoAddress = 10007
)

type asset struct {
	Hash string `json:"hash"`
	Size int    `json:"size"`
}

// Cloudflare is what somebody who puts files there meets: what it has, and
// what goes wrong on the way.
type Cloudflare struct {
	T T
	// Key is the one it takes.
	Key  string
	Home string

	mu      sync.Mutex
	Scripts map[string]*Script
	Files   map[string][]byte // by hash, as they came
	Kinds   map[string]string
	pending map[string]map[string]asset // by mark: what a session was told
	n       int
	// Calls counts every request; LostBefore and LostNow name those whose
	// answer is lost, before they are done or after.
	Calls               int
	LostBefore, LostNow map[int]bool
	Busy                int // how many answers of 429 come first
	// Meanwhile is told of a call before it is answered, and answers it with
	// that status where it is not 0.
	Meanwhile func(*http.Request) int
	// Editor is that the key may change the programs there, and neither make
	// one nor take one away.
	Editor bool
	// Slow is that no address shows anything yet.
	Slow   bool
	Expire int // how many uploads find their mark run out
	Sent   int // files that went up
	Log    []string
}

// Script is one program there, and all it was before.
type Script struct {
	Tags     []string
	Open     bool
	Versions []map[string]string // address -> hash
	Build    []string
	Live     int
	Headers  string
}

// New is an account with nothing in it.
func New(t T) *Cloudflare {
	return &Cloudflare{T: t, Key: "a-token", Scripts: map[string]*Script{}, Files: map[string][]byte{}, Kinds: map[string]string{},
		pending: map[string]map[string]asset{}, LostBefore: map[int]bool{}, LostNow: map[int]bool{}}
}

// RoundTrip has it stand where the network is.
func (s *Cloudflare) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	s.Calls++
	s.Log = append(s.Log, r.Method+" "+r.URL.Path)
	if s.LostBefore[s.Calls] {
		return nil, errors.New("connection reset")
	}
	rec := httptest.NewRecorder()
	if r.URL.Host == "api.cloudflare.com" {
		s.api(rec, r)
	} else {
		s.page(rec, r)
	}
	if s.LostNow[s.Calls] {
		return nil, errors.New("connection reset")
	}
	return rec.Result(), nil
}

func (s *Cloudflare) api(w http.ResponseWriter, r *http.Request) {
	say := func(status int, result any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": status/100 == 2, "result": result, "errors": []any{}})
	}
	no := func(status, code int) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": code, "message": "no"}}})
	}
	if s.Meanwhile != nil {
		if status := s.Meanwhile(r); status != 0 {
			no(status, 1)
			return
		}
	}
	if s.Busy > 0 {
		s.Busy--
		w.Header().Set("Retry-After", "0")
		no(429, 971)
		return
	}
	if r.URL.Path == "/client/v4/accounts" {
		if r.Header.Get("Authorization") != "Bearer "+s.Key {
			no(403, 9109)
			return
		}
		say(200, []any{map[string]string{"id": Account, "name": "My account"}})
		return
	}
	at := strings.TrimPrefix(r.URL.Path, "/client/v4/accounts/"+Account+"/workers")
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if up := at == "/assets/upload"; (bearer == s.Key) == up {
		// It says of a key that it does not know it with 403, and the code.
		if up {
			no(401, 10000)
		} else {
			no(403, 9109)
		}
		return
	}
	name, rest, _ := strings.Cut(strings.TrimPrefix(at, "/scripts/"), "/")
	it := s.Scripts[name]
	if s.Editor && strings.HasPrefix(at, "/scripts/") && (r.Method == http.MethodDelete || it == nil && r.Method != http.MethodGet) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"result":null,"success":false,"errors":[{"message":"No access to the specified resource."}],"messages":[]}`)
		return
	}
	switch {
	case at == "/subdomain" && r.Method == http.MethodGet:
		if s.Home == "" {
			no(404, NoAddress)
			return
		}
		say(200, map[string]string{"subdomain": s.Home})
	case at == "/subdomain":
		var in struct{ Subdomain string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.Home = in.Subdomain
		say(200, in)
	case at == "/scripts":
		out := []any{}
		for _, n := range slices.Sorted(maps.Keys(s.Scripts)) {
			out = append(out, map[string]any{"id": n, "tags": s.Scripts[n].Tags})
		}
		say(200, out)
	case rest == "assets-upload-session":
		var in struct{ Manifest map[string]asset }
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.n++
		mark := fmt.Sprintf("mark-%d", s.n)
		s.pending[mark] = in.Manifest
		var buckets [][]string
		seen := map[string]bool{}
		for _, p := range slices.Sorted(maps.Keys(in.Manifest)) {
			if h := in.Manifest[p].Hash; s.Files[h] == nil && !seen[h] {
				if seen[h] = true; len(buckets) == 0 || len(buckets[len(buckets)-1]) == 2 {
					buckets = append(buckets, nil)
				}
				buckets[len(buckets)-1] = append(buckets[len(buckets)-1], h)
			}
		}
		say(200, map[string]any{"jwt": mark, "buckets": buckets})
	case at == "/assets/upload":
		want := s.pending[bearer]
		if want == nil || r.URL.Query().Get("base64") != "true" {
			no(400, 1)
			return
		}
		if s.Expire > 0 {
			s.Expire--
			no(401, 10000)
			return
		}
		_, p, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			s.T.Error(err)
		}
		form := multipart.NewReader(r.Body, p["boundary"])
		for {
			part, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				s.T.Errorf("a lot of files that cannot be read: %v", err)
				no(400, 1)
				return
			}
			raw, _ := io.ReadAll(part)
			b, err := base64.StdEncoding.DecodeString(string(raw))
			if err != nil || part.FormName() != part.FileName() {
				s.T.Errorf("%s came as %q, %v", part.FormName(), part.FileName(), err)
			}
			s.Files[part.FormName()], s.Kinds[part.FormName()] = b, part.Header.Get("Content-Type")
			s.Sent++
		}
		for _, a := range want {
			if b, ok := s.Files[a.Hash]; !ok || len(b) != a.Size {
				say(202, map[string]any{})
				return
			}
		}
		say(201, map[string]string{"jwt": bearer})
	case rest == "" && r.Method == http.MethodPut:
		_, p, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		part, err := multipart.NewReader(r.Body, p["boundary"]).NextPart()
		if err != nil || part.FormName() != "metadata" {
			s.T.Errorf("a program with no description: %v", err)
			no(400, 10021)
			return
		}
		var in struct {
			Main   string `json:"main_module"`
			Tags   []string
			Assets struct {
				JWT    string
				Config map[string]string
			}
		}
		if err := json.NewDecoder(part).Decode(&in); err != nil {
			s.T.Error(err)
		}
		set := s.pending[in.Assets.JWT]
		if set == nil || in.Main != "" {
			no(400, 10021)
			return
		}
		pages := map[string]string{}
		for p, a := range set {
			if s.Files[a.Hash] == nil {
				s.T.Errorf("%s was opened before it was there", p)
			}
			pages[p] = a.Hash
		}
		if it == nil {
			it = &Script{}
			s.Scripts[name] = it
		}
		it.Tags, it.Headers = in.Tags, in.Assets.Config["_headers"]
		_, b, _ := strings.Cut(it.Headers, "X-Build"+": ")
		it.Versions, it.Build = append(it.Versions, pages), append(it.Build, strings.TrimSpace(b))
		it.Live = len(it.Versions) - 1
		say(200, nil)
	case it == nil:
		no(404, 10007)
	case rest == "subdomain":
		var in struct{ Enabled bool }
		_ = json.NewDecoder(r.Body).Decode(&in)
		it.Open = in.Enabled
		say(200, nil)
	case rest == "deployments" && r.Method == http.MethodGet:
		say(200, map[string]any{"deployments": []any{map[string]any{"versions": []any{map[string]any{"version_id": fmt.Sprint("v", it.Live)}}}}})
	case rest == "deployments":
		var in struct {
			Versions []struct {
				ID string `json:"version_id"`
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if _, err := fmt.Sscanf(in.Versions[0].ID, "v%d", &it.Live); err != nil {
			no(400, 1)
			return
		}
		say(200, nil)
	case rest == "" && r.Method == http.MethodDelete:
		delete(s.Scripts, name)
		say(200, nil)
	default:
		s.T.Errorf("asked for %s %s", r.Method, at)
		no(404, 7003)
	}
}

// Says is whether the first page that a program there answers with has words
// in it. It can be asked while something is sent.
func (s *Cloudflare) Says(name, words string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.Scripts[name]
	return it != nil && strings.Contains(string(s.Files[it.Versions[it.Live]["/index.html"]]), words)
}

// page answers as the finished pages would. html_handling is
// "drop-trailing-slash" there.
func (s *Cloudflare) page(w http.ResponseWriter, r *http.Request) {
	name, _, _ := strings.Cut(r.URL.Host, ".")
	it := s.Scripts[name]
	if it == nil || !it.Open || s.Slow {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("X-Build", it.Build[it.Live])
	set, p := it.Versions[it.Live], r.URL.Path
	h, ok := set[p]
	if !ok {
		h, ok = set[strings.TrimSuffix(p, "/")+"/index.html"]
	}
	if !ok {
		w.WriteHeader(404)
		h = set["/404.html"]
	}
	_, _ = w.Write(s.Files[h])
}
