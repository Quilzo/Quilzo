// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package pretend is Cloudflare for a rehearsal: it answers as Cloudflare
// does for what cloudput asks, holds what was sent, and can lose an answer
// at any step. Nothing in the program has it; tests do.
//
//	sky := pretend.New(t)
//	client.Transport = sky // of the http.Client that cloudput or letterbox has
//
// A letterbox comes to be by putting one online (cloudput.PutBox), or where a
// test is not about that, by sky.Put. Either way it answers pages and this
// computer as the real one does: real_test.go asks both the same. What it
// keeps is in sky.Box(name), and somebody who writes to it, books and takes
// back is a Visitor. sky.Now moves its clock, sky.UsedUp ends the free
// allowance of the day, and sky.Cut breaks the line of any request before it
// arrives, after it was done, or in the middle of its answer:
//
//	sky.Cut = func(r *http.Request) pretend.When {
//		if r.URL.Path == "/pc" {
//			return pretend.After
//		}
//		return pretend.Never
//	}
package pretend

import (
	"bytes"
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
	"testing/iotest"
	"time"

	"github.com/quilzo/quilzo/internal/letterbox"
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
	// Cut says of each request, to Cloudflare, to a page or to a letterbox,
	// where its line breaks.
	Cut func(*http.Request) When
	// Slow is that no address shows anything yet.
	Slow   bool
	Expire int // how many uploads find their mark run out
	Sent   int // files that went up
	Log    []string

	// Now is the time there, which a test can move. nil is the real one.
	Now func() time.Time
	// Soon is how long a page has to be open before its letterbox takes
	// something from it. That is two seconds there, and nothing in a
	// rehearsal that does not ask for it.
	Soon time.Duration
	// UsedUp is that the free allowance of the day is over: no program runs
	// any more, and Cloudflare answers in its place. Files still open.
	UsedUp bool
}

func (s *Cloudflare) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// When is where a line breaks.
type When int

// Before is before the request arrived, After once it was done and with its
// answer lost, and Halfway when half of the answer had come.
const (
	Never When = iota
	Before
	After
	Halfway
)

var errReset = errors.New("connection reset")

// Script is one program there, and all it was before.
type Script struct {
	Tags     []string
	Open     bool
	Versions []map[string]string // address -> hash
	Build    []string
	Live     int
	Headers  string

	// Previews is that every version has an address of its own.
	Previews bool
	// Programs are the versions of one that runs, and nil for pages. Runs is
	// the one that answers: it goes on doing so until the newest, Live, is
	// told to take over at once.
	Programs []Program
	Runs     int
	// Migration is the last change made to what it keeps.
	Migration string
	// Box is what a letterbox keeps. It goes when the program is taken away,
	// and stays when a newer one is put in its place.
	Box *Box
}

// Program is one version of a program that runs.
type Program struct {
	// Metadata is what it was described as, as it came.
	Metadata []byte
	// Modules are its parts by name, and Kinds what each came as.
	Modules, Kinds map[string]string
	// Vars are the words it is given by name.
	Vars map[string]string
	// Flags are what the runtime was asked to have for it.
	Flags []string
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
	when := Never
	if s.Cut != nil {
		when = s.Cut(r)
	}
	if s.LostBefore[s.Calls] || when == Before {
		return nil, errReset
	}
	rec := httptest.NewRecorder()
	if r.URL.Host == "api.cloudflare.com" {
		s.api(rec, r)
	} else {
		s.page(rec, r)
	}
	if s.LostNow[s.Calls] || when == After {
		return nil, errReset
	}
	resp := rec.Result()
	if when == Halfway {
		half := rec.Body.Bytes()[:rec.Body.Len()/2]
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(half), iotest.ErrReader(errReset)))
	}
	return resp, nil
}

// Box is the letterbox of that name, or nil.
func (s *Cloudflare) Box(name string) *Box {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it := s.Scripts[name]; it != nil {
		return it.Box
	}
	return nil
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
			one := map[string]any{"id": n, "tags": s.Scripts[n].Tags}
			if tag := s.Scripts[n].Migration; tag != "" {
				one["migration_tag"] = tag
			}
			out = append(out, one)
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
		form := multipart.NewReader(r.Body, p["boundary"])
		part, err := form.NextPart()
		if err != nil || part.FormName() != "metadata" {
			s.T.Errorf("a program with no description: %v", err)
			no(400, 10021)
			return
		}
		meta, err := io.ReadAll(part)
		if err != nil {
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
		if err := json.Unmarshal(meta, &in); err != nil {
			s.T.Error(err)
		}
		if in.Main != "" {
			if code := s.program(name, in.Main, meta, form); code != 0 {
				no(400, code)
				return
			}
			s.Scripts[name].Tags = in.Tags
			say(200, nil)
			return
		}
		set := s.pending[in.Assets.JWT]
		if set == nil || it != nil && it.Programs != nil {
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
		in := struct {
			Enabled  bool
			Previews *bool `json:"previews_enabled"`
		}{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		// What is not said is on.
		it.Open, it.Previews = in.Enabled, in.Previews == nil || *in.Previews
		say(200, nil)
	case rest == "settings" && r.Method == http.MethodGet && it.Programs != nil:
		say(200, json.RawMessage(it.Programs[it.Live].Metadata))
	case rest == "deployments" && r.Method == http.MethodGet:
		say(200, map[string]any{"deployments": []any{map[string]any{"versions": []any{map[string]any{"version_id": fmt.Sprint("v", it.Live)}}}}})
	case rest == "deployments":
		var in struct {
			Versions []struct {
				ID string `json:"version_id"`
			}
			How struct{ Mode string } `json:"code_update_strategy"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if _, err := fmt.Sscanf(in.Versions[0].ID, "v%d", &it.Live); err != nil {
			no(400, 1)
			return
		}
		if it.Programs != nil && in.How.Mode == "immediate" {
			it.runs(it.Live)
		}
		say(200, nil)
	case rest == "" && r.Method == http.MethodDelete && it.Box != nil && r.URL.Query().Get("force") != "true":
		no(400, 10064) // it keeps something
	case rest == "" && r.Method == http.MethodDelete:
		delete(s.Scripts, name)
		say(200, nil)
	default:
		s.T.Errorf("asked for %s %s", r.Method, at)
		no(404, 7003)
	}
}

// program puts one that runs there, and answers with Cloudflare's number for
// what is wrong with it, or 0.
func (s *Cloudflare) program(name, main string, meta []byte, form *multipart.Reader) int {
	var in struct {
		Flags    []string `json:"compatibility_flags"`
		Bindings []struct {
			Type, Name, Text string
			Class            string `json:"class_name"`
		}
		Migrations *struct {
			New   string `json:"new_tag"`
			Old   string `json:"old_tag"`
			Steps []struct {
				Classes []string `json:"new_sqlite_classes"`
			}
		}
	}
	if err := json.Unmarshal(meta, &in); err != nil {
		s.T.Error(err)
		return 10021
	}
	p := Program{Metadata: meta, Modules: map[string]string{}, Kinds: map[string]string{}, Vars: map[string]string{}, Flags: in.Flags}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 10021
		}
		b, err := io.ReadAll(part)
		if err != nil {
			return 10021
		}
		p.Modules[part.FileName()], p.Kinds[part.FileName()] = string(b), part.Header.Get("Content-Type")
	}
	if _, ok := p.Modules[main]; !ok {
		return 10021
	}
	it := s.Scripts[name]
	if it == nil {
		it = &Script{Runs: -1, Previews: true}
	}
	if it.Versions != nil && it.Programs == nil {
		return 10021 // those are pages
	}
	if m := in.Migrations; m != nil {
		if m.New == it.Migration || m.Old != it.Migration {
			return 10079 // the change was made already
		}
		it.Migration = m.New
	}
	keeps := false
	for _, b := range in.Bindings {
		switch b.Type {
		case "plain_text":
			p.Vars[b.Name] = b.Text
		case "durable_object_namespace":
			keeps = true
		}
	}
	if keeps && it.Migration == "" {
		return 10061 // nothing was ever made for it to keep things in
	}
	it.Programs, it.Versions, it.Build = append(it.Programs, p), append(it.Versions, nil), append(it.Build, "")
	it.Live = len(it.Programs) - 1
	s.Scripts[name] = it
	if keeps && it.Box == nil {
		it.Box = newBox(s)
	}
	if it.Runs < 0 {
		it.runs(0)
	}
	return 0
}

// modern is what Cloudflare has to be told for a program to have ML-DSA.
const modern = "webcrypto_modern_algorithms"

// runs has a version of a program be the one that answers.
func (it *Script) runs(version int) {
	it.Runs = version
	if it.Box == nil {
		return
	}
	vars := it.Programs[version].Vars
	key, _ := base64.StdEncoding.DecodeString(vars["PC"])
	it.Box.App, it.Box.Place, it.Box.PC = vars["APP"], vars["PLACE"], key
	it.Box.modern = slices.Contains(it.Programs[version].Flags, modern)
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
	if it.Programs != nil {
		switch {
		case s.UsedUp:
			usedUp(w)
		case it.Box == nil || len(it.Box.PC) != letterbox.SignPublicLen:
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "error code: 1101")
		default:
			it.Box.answer(w, r)
		}
		return
	}
	set, p := it.Versions[it.Live], r.URL.Path
	ruled(w.Header(), it.Headers, p)
	w.Header().Set("X-Build", it.Build[it.Live])
	h, ok := set[p]
	if !ok {
		h, ok = set[strings.TrimSuffix(p, "/")+"/index.html"]
	}
	if !ok {
		h = set["/404.html"]
	}
	if kind := s.Kinds[h]; kind != "" {
		w.Header().Set("Content-Type", kind)
	}
	w.Header().Set("ETag", `"`+h+`"`)
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
	}
	switch {
	case !ok:
		w.WriteHeader(404)
	case r.Header.Get("If-None-Match") == `"`+h+`"`:
		w.WriteHeader(304)
		return
	}
	_, _ = w.Write(s.Files[h])
}

// ruled puts on an answer what the list of headers has for its address.
func ruled(h http.Header, rules, at string) {
	on := false
	for _, l := range strings.Split(rules, "\n") {
		name, value, is := strings.Cut(strings.TrimSpace(l), ": ")
		if strings.HasPrefix(l, "/") {
			start, all := strings.CutSuffix(l, "*")
			on = l == at || all && strings.HasPrefix(at, start)
		} else if on && is {
			h.Set(name, value)
		}
	}
}

// usedUp is Cloudflare's own page for a program that was asked more often in a
// day than the free plan has it.
func usedUp(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = io.WriteString(w, "<!DOCTYPE html>\n<html lang=\"en-US\"><head><title>Please check back later</title></head><body>\n"+
		"<h1><span class=\"cf-error-type\" data-translate=\"error\">Error</span>\n<span class=\"cf-error-code\">1027</span></h1>\n"+
		"<h2>This website has been temporarily rate limited</h2></body></html>\n")
}
