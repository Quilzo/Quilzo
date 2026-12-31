// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"context"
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
	"testing"
	"time"
)

const appID = "aaaabbbbccccdddd"

// sky is Cloudflare as somebody who puts files there meets it: what it has,
// and what goes wrong on the way.
type sky struct {
	mu      sync.Mutex
	t       *testing.T
	home    string
	scripts map[string]*skyScript
	files   map[string][]byte // by hash, as they came
	kinds   map[string]string
	pending map[string]map[string]asset // by mark: what a session was told
	n       int
	// each is every request; fail names those whose answer is lost, before
	// they are done or after.
	calls               int
	lostBefore, lostNow map[int]bool
	busy                int // how many answers of 429 come first
	expire              int // how many uploads find their mark run out
	sent                int // files that went up
	log                 []string
}

type skyScript struct {
	tags     []string
	open     bool
	versions []map[string]string // address -> hash
	build    []string
	live     int
	headers  string
}

func newSky(t *testing.T) (*sky, *Cloudflare) {
	quick(t)
	s := &sky{t: t, scripts: map[string]*skyScript{}, files: map[string][]byte{}, kinds: map[string]string{},
		pending: map[string]map[string]asset{}, lostBefore: map[int]bool{}, lostNow: map[int]bool{}}
	c, err := With("a-token")
	if err != nil {
		t.Fatal(err)
	}
	c.Client = &http.Client{Transport: s}
	return s, c
}

// quick makes every wait of this package a short one for a test.
func quick(t *testing.T) {
	f, l, p := freshFor, lookFor, firstPause
	freshFor, lookFor, firstPause = 0, 1500*time.Millisecond, time.Millisecond
	t.Cleanup(func() { freshFor, lookFor, firstPause = f, l, p })
}

func (s *sky) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	s.calls++
	s.log = append(s.log, r.Method+" "+r.URL.Path)
	if s.lostBefore[s.calls] {
		return nil, errors.New("connection reset")
	}
	rec := httptest.NewRecorder()
	if r.URL.Host == "api.cloudflare.com" {
		s.api(rec, r)
	} else {
		s.page(rec, r)
	}
	if s.lostNow[s.calls] {
		return nil, errors.New("connection reset")
	}
	return rec.Result(), nil
}

func (s *sky) api(w http.ResponseWriter, r *http.Request) {
	say := func(status int, result any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": status/100 == 2, "result": result, "errors": []any{}})
	}
	no := func(status, code int) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": code, "message": "no"}}})
	}
	if s.busy > 0 {
		s.busy--
		w.Header().Set("Retry-After", "0")
		no(429, 971)
		return
	}
	at := strings.TrimPrefix(r.URL.Path, "/client/v4/accounts/"+acct+"/workers")
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if (bearer == "a-token") == (at == "/assets/upload") {
		no(401, 10000)
		return
	}
	name, rest, _ := strings.Cut(strings.TrimPrefix(at, "/scripts/"), "/")
	it := s.scripts[name]
	switch {
	case at == "/subdomain" && r.Method == http.MethodGet:
		if s.home == "" {
			no(404, noAddress)
			return
		}
		say(200, map[string]string{"subdomain": s.home})
	case at == "/subdomain":
		var in struct{ Subdomain string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.home = in.Subdomain
		say(200, in)
	case at == "/scripts":
		out := []any{}
		for _, n := range slices.Sorted(maps.Keys(s.scripts)) {
			out = append(out, map[string]any{"id": n, "tags": s.scripts[n].tags})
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
			if h := in.Manifest[p].Hash; s.files[h] == nil && !seen[h] {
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
		if s.expire > 0 {
			s.expire--
			no(401, 10000)
			return
		}
		_, p, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			s.t.Error(err)
		}
		form := multipart.NewReader(r.Body, p["boundary"])
		for {
			part, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				s.t.Errorf("a lot of files that cannot be read: %v", err)
				no(400, 1)
				return
			}
			raw, _ := io.ReadAll(part)
			b, err := base64.StdEncoding.DecodeString(string(raw))
			if err != nil || part.FormName() != part.FileName() {
				s.t.Errorf("%s came as %q, %v", part.FormName(), part.FileName(), err)
			}
			s.files[part.FormName()], s.kinds[part.FormName()] = b, part.Header.Get("Content-Type")
			s.sent++
		}
		for _, a := range want {
			if b, ok := s.files[a.Hash]; !ok || len(b) != a.Size {
				say(202, map[string]any{})
				return
			}
		}
		say(201, map[string]string{"jwt": bearer})
	case rest == "" && r.Method == http.MethodPut:
		_, p, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		part, err := multipart.NewReader(r.Body, p["boundary"]).NextPart()
		if err != nil || part.FormName() != "metadata" {
			s.t.Fatalf("a program with no description: %v", err)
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
			s.t.Error(err)
		}
		set := s.pending[in.Assets.JWT]
		if set == nil || in.Main != "" {
			no(400, 10021)
			return
		}
		pages := map[string]string{}
		for p, a := range set {
			if s.files[a.Hash] == nil {
				s.t.Errorf("%s was opened before it was there", p)
			}
			pages[p] = a.Hash
		}
		if it == nil {
			it = &skyScript{}
			s.scripts[name] = it
		}
		it.tags, it.headers = in.Tags, in.Assets.Config["_headers"]
		_, b, _ := strings.Cut(it.headers, BuildHeader+": ")
		it.versions, it.build = append(it.versions, pages), append(it.build, strings.TrimSpace(b))
		it.live = len(it.versions) - 1
		say(200, nil)
	case it == nil:
		no(404, 10007)
	case rest == "subdomain":
		var in struct{ Enabled bool }
		_ = json.NewDecoder(r.Body).Decode(&in)
		it.open = in.Enabled
		say(200, nil)
	case rest == "deployments" && r.Method == http.MethodGet:
		say(200, map[string]any{"deployments": []any{map[string]any{"versions": []any{map[string]any{"version_id": fmt.Sprint("v", it.live)}}}}})
	case rest == "deployments":
		var in struct {
			Versions []struct {
				ID string `json:"version_id"`
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if _, err := fmt.Sscanf(in.Versions[0].ID, "v%d", &it.live); err != nil {
			no(400, 1)
			return
		}
		say(200, nil)
	case rest == "" && r.Method == http.MethodDelete:
		delete(s.scripts, name)
		say(200, nil)
	default:
		s.t.Errorf("asked for %s %s", r.Method, at)
		no(404, 7003)
	}
}

func (s *sky) page(w http.ResponseWriter, r *http.Request) {
	name, _, _ := strings.Cut(r.URL.Host, ".")
	it := s.scripts[name]
	if it == nil || !it.open {
		w.WriteHeader(404)
		return
	}
	p := r.URL.Path
	if strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	w.Header().Set(BuildHeader, it.build[it.live])
	h, ok := it.versions[it.live][p]
	if !ok {
		w.WriteHeader(404)
		return
	}
	_, _ = w.Write(s.files[h])
}

func quiet(string, int64, int64) {}

func someFiles(n int, word string) map[string][]byte {
	out := map[string][]byte{"index.html": []byte("<h1>" + word + "</h1>"), "404.html": []byte("nothing here")}
	for i := range n {
		out[fmt.Sprintf("p%d/index.html", i)] = []byte(fmt.Sprintf("page %d", i))
	}
	return out
}

// put asks for the address and puts a set there.
func put(ctx context.Context, c *Cloudflare, p Pages, say func(string, int64, int64)) (Online, error) {
	at, err := c.AddressOf(ctx, p.Account, p.Name, "")
	if err != nil {
		return Online{}, err
	}
	p.At = at
	return c.PutPages(ctx, p, say)
}

func set(files map[string][]byte) Pages {
	return Pages{Account: acct, Name: "bakery", App: appID, Files: files, Headers: "/*\n  X-Content-Type-Options: nosniff\n"}
}

func TestPagesGoOnlineAndOnlyWhatChangedGoesAgain(t *testing.T) {
	s, c := newSky(t)
	var told []string
	on, err := put(t.Context(), c, set(someFiles(7, "one")), func(what string, done, of int64) {
		told = append(told, fmt.Sprintf("%s %d %d", what, done, of))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.home, "app-") || on.Site != "https://bakery."+s.home+".workers.dev" {
		t.Errorf("it is at %s, of an account called %s: an app's name must not be the account's", on.Site, s.home)
	}
	if s.sent != 9 || !s.scripts["bakery"].open || on.Version != "v0" || on.Build == "" {
		t.Errorf("%d files went, open %v, %+v", s.sent, s.scripts["bakery"].open, on)
	}
	if last := told[len(told)-2]; !strings.HasPrefix(last, PagesOpening) || told[len(told)-1] != PagesLooking+" 0 0" {
		t.Errorf("it said %q", told)
	}
	if k := s.kinds[assetOf("index.html", []byte("<h1>one</h1>")).Hash]; k != "text/html; charset=utf-8" {
		t.Errorf("the page is given out as %q", k)
	}
	// Nothing changed: nothing goes, and the mark is the same.
	again, err := put(t.Context(), c, set(someFiles(7, "one")), quiet)
	if err != nil || s.sent != 9 || again.Build != on.Build {
		t.Errorf("the same set sent %d more files, build %s then %s: %v", s.sent-9, on.Build, again.Build, err)
	}
	two, err := put(t.Context(), c, set(someFiles(7, "two")), quiet)
	if err != nil || s.sent != 10 || two.Build == on.Build {
		t.Errorf("one changed page sent %d files: %v", s.sent-9, err)
	}
	// And back to the first.
	if err := c.BackTo(t.Context(), on, appID); err != nil {
		t.Fatal(err)
	}
	if got := s.files[s.scripts["bakery"].versions[s.scripts["bakery"].live]["/index.html"]]; string(got) != "<h1>one</h1>" {
		t.Errorf("going back shows %q", got)
	}
}

// Wherever the line is cut, before a request arrives or after it was done,
// what visitors see is the old set or the new one, whole.
func TestACutLineLeavesTheOldPagesOrTheNewOnesWhole(t *testing.T) {
	run := func(cut func(*sky, int, int)) (calls int) {
		for at := 1; ; at++ {
			s, c := newSky(t)
			s.home = "mine"
			if _, err := put(t.Context(), c, set(someFiles(5, "old")), quiet); err != nil {
				t.Fatal(err)
			}
			from := s.calls
			for i := range 6 { // gone for good: more often than it is asked again
				cut(s, from+at, i)
			}
			_, err := put(t.Context(), c, set(someFiles(5, "new")), quiet)
			it := s.scripts["bakery"]
			page := string(s.files[it.versions[it.live]["/index.html"]])
			if err == nil && page != "<h1>new</h1>" {
				t.Errorf("cut at %d: it says it is online and shows %q", at, page)
			}
			if len(it.versions[it.live]) != 7 || !it.open {
				t.Errorf("cut at %d: %d of 7 pages are there, open %v", at, len(it.versions[it.live]), it.open)
			}
			clear(s.lostBefore)
			clear(s.lostNow)
			if _, err := put(t.Context(), c, set(someFiles(5, "new")), quiet); err != nil {
				t.Errorf("cut at %d: trying again: %v", at, err)
			}
			if at > s.calls-from || at > 14 {
				return at
			}
		}
	}
	if n := run(func(s *sky, at, i int) { s.lostBefore[at+i] = true }); n < 8 {
		t.Errorf("only %d places were tried", n)
	}
	run(func(s *sky, at, i int) { s.lostNow[at+i] = true })
	// Once is mended without anybody hearing of it.
	for at := 1; at < 10; at++ {
		s, c := newSky(t)
		s.lostNow[at], s.lostBefore[at+1] = true, true
		if _, err := put(t.Context(), c, set(someFiles(5, "x")), quiet); err != nil {
			t.Errorf("one lost answer at %d: %v", at, err)
		}
	}
}

func TestAnotherProgramOfTheNameIsNeverTouched(t *testing.T) {
	s, c := newSky(t)
	s.home = "mine"
	theirs := &skyScript{tags: []string{"quilzo", Tag("ffffffffffffffff")}, open: true, versions: []map[string]string{{"/index.html": "x"}}, build: []string{"b"}}
	s.scripts["bakery"] = theirs
	if _, err := put(t.Context(), c, set(someFiles(1, "x")), quiet); !errors.Is(err, ErrTaken) {
		t.Errorf("a name somebody else has: %v", err)
	}
	if err := c.TakeDown(t.Context(), Online{Account: acct, Name: "bakery"}, appID); !errors.Is(err, ErrTaken) {
		t.Errorf("taking down somebody else's: %v", err)
	}
	if err := c.BackTo(t.Context(), Online{Account: acct, Name: "bakery", Version: "v0"}, appID); !errors.Is(err, ErrTaken) {
		t.Errorf("turning back somebody else's: %v", err)
	}
	if s.scripts["bakery"] != theirs || len(theirs.versions) != 1 || !theirs.open || s.sent != 0 {
		t.Error("it was touched")
	}
	for _, bad := range []string{"", "../x", "Bakery", "a b", strings.Repeat("a", 64)} {
		p := set(someFiles(1, "x"))
		p.Name = bad
		if _, err := put(t.Context(), c, p, quiet); err == nil {
			t.Errorf("%q was taken for a name", bad)
		}
	}
}

func TestPagesAreTakenDownAndStayDown(t *testing.T) {
	s, c := newSky(t)
	on, err := put(t.Context(), c, set(someFiles(1, "x")), quiet)
	if err != nil {
		t.Fatal(err)
	}
	s.scripts["other"] = &skyScript{}
	s.lostNow[s.calls+3] = true // the answer to the taking away
	if err := c.TakeDown(t.Context(), on, appID); err != nil {
		t.Fatal(err)
	}
	if s.scripts["bakery"] != nil || s.scripts["other"] == nil {
		t.Error("it is still there, or something else is not")
	}
	if err := c.TakeDown(t.Context(), on, appID); err != nil {
		t.Errorf("taking down what is gone: %v", err)
	}
	if err := c.BackTo(t.Context(), on, appID); err == nil {
		t.Error("what was taken away answered again")
	}
}

func TestABusyCloudflareIsAskedAgainAndARefusalIsNot(t *testing.T) {
	s, c := newSky(t)
	s.busy, s.expire = 3, 2
	if _, err := put(t.Context(), c, set(someFiles(6, "x")), quiet); err != nil {
		t.Fatal(err)
	}
	c.token = "wrong"
	before := s.calls
	var p *Problem
	if _, err := put(t.Context(), c, set(someFiles(6, "x")), quiet); !errors.As(err, &p) || p.Status != 401 || s.calls != before+1 {
		t.Errorf("a token that is not taken was used %d times: %v", s.calls-before, err)
	}
}

func TestStoppingStops(t *testing.T) {
	s, c := newSky(t)
	ctx, stop := context.WithCancel(t.Context())
	_, err := put(ctx, c, set(someFiles(30, "x")), func(what string, done, of int64) {
		if what == PagesSending && done > 0 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) || len(s.scripts) != 0 {
		t.Errorf("stopped while sending: %v, and %d programs are there", err, len(s.scripts))
	}
}

func TestWhatCannotBeAnAddressDoesNotGo(t *testing.T) {
	_, c := newSky(t)
	for _, bad := range []string{"../up", "/two", "a//b", "a\\b", "a?b", "x/../y", "new\nline", ""} {
		if _, err := put(t.Context(), c, set(map[string][]byte{bad: nil}), quiet); err == nil {
			t.Errorf("%q went up", bad)
		}
	}
	if _, err := put(t.Context(), c, set(map[string][]byte{"film.mp4": make([]byte, MostBytes+1)}), quiet); err == nil {
		t.Error("a file larger than Cloudflare takes was sent")
	}
	if _, err := put(t.Context(), c, set(nil), quiet); err == nil {
		t.Error("nothing was put online")
	}
}
