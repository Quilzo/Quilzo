// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/public"
)

const acct = "0123456789abcdef0123456789abcdef"

// world is Cloudflare, and the office it runs, as this package sees them.
type world struct {
	t      *testing.T
	token  string
	home   string
	order  []string
	made   map[string]map[string]any // its metadata, by name
	files  map[string][]string
	open   []string
	domain map[string]any
	kept   map[string][]byte
	state  string
	// drop is how many answers are lost on the way, of every three.
	drop, calls int
	refuse      map[string]string
	// ran is the versions of each program that were put there, the last one
	// last; busy is the one of them that answers, which goes on doing so until
	// the next is to take over at once; broken is one that never answers.
	ran  map[string][]string
	busy map[string]string
	// stale is how many times the one before is still said to be running, and
	// stays has nothing but the last one put there taken.
	stale int
	stays bool
	// site answers for the site's own page.
	site   func(http.ResponseWriter)
	broken string
}

// runs is the version of a program that answers now.
func (w *world) runs(name string) string { return w.busy[name] }

func (w *world) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	if r.URL.Host == "api.cloudflare.com" {
		w.api(rec, r)
		return rec.Result(), nil
	}
	w.calls++
	if w.calls%3 < w.drop {
		if w.calls%2 == 0 {
			w.office(httptest.NewRecorder(), r) // Done, and the answer lost.
		}
		return nil, errors.New("connection reset")
	}
	w.office(rec, r)
	return rec.Result(), nil
}

func (w *world) api(rec http.ResponseWriter, r *http.Request) {
	say := func(status int, result any) {
		rec.WriteHeader(status)
		_ = json.NewEncoder(rec).Encode(map[string]any{"success": status == 200, "result": result, "errors": []any{}})
	}
	no := func(status, code int, what string) {
		rec.WriteHeader(status)
		_ = json.NewEncoder(rec).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": code, "message": what}}})
	}
	at := strings.TrimPrefix(r.URL.Path, "/client/v4")
	if r.Header.Get("Authorization") != "Bearer "+w.token {
		no(401, 10000, "Authentication error")
		return
	}
	if what := w.refuse[r.Method+" "+at]; what != "" {
		no(400, 10021, what)
		return
	}
	base := "/accounts/" + acct + "/workers"
	switch {
	case at == "/accounts":
		say(200, []map[string]string{{"id": acct, "name": "Mine"}})
	case at == base+"/subdomain" && r.Method == http.MethodGet:
		if w.home == "" {
			no(404, 10007, "none")
			return
		}
		say(200, map[string]string{"subdomain": w.home})
	case at == base+"/subdomain":
		var in struct{ Subdomain string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Subdomain == "shop" {
			no(409, 10031, "taken")
			return
		}
		w.home = in.Subdomain
		say(200, in)
	case at == base+"/scripts":
		var out []map[string]any
		for _, name := range slices.Sorted(maps.Keys(w.made)) {
			tag := ""
			if m, ok := w.made[name]["migrations"].(map[string]any); ok {
				tag, _ = m["new_tag"].(string)
			}
			out = append(out, map[string]any{"id": name, "migration_tag": tag})
		}
		say(200, out)
	case strings.HasPrefix(at, base+"/scripts/") && strings.HasSuffix(at, "/deployments"):
		name := strings.TrimSuffix(strings.TrimPrefix(at, base+"/scripts/"), "/deployments")
		if r.Method == http.MethodPost {
			var in struct {
				Strategy string
				Versions []struct {
					ID         string `json:"version_id"`
					Percentage int
				}
				Update struct{ Mode string } `json:"code_update_strategy"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Strategy != "percentage" || len(in.Versions) != 1 || in.Versions[0].Percentage != 100 || !slices.Contains(w.ran[name], in.Versions[0].ID) {
				no(400, 10001, "not a deployment")
				return
			}
			if all := w.ran[name]; w.stays && in.Versions[0].ID != all[len(all)-1] {
				no(400, 10021, "a class was added")
				return
			}
			w.ran[name] = append(w.ran[name], in.Versions[0].ID)
			if in.Update.Mode == "immediate" {
				w.busy[name] = in.Versions[0].ID
			}
			say(200, nil)
			return
		}
		var out []any
		all := w.ran[name]
		if w.stale > 0 && len(all) > 1 {
			w.stale--
			all = all[:len(all)-1]
		}
		for _, id := range slices.Backward(all) {
			out = append(out, map[string]any{"id": "d-" + id, "versions": []any{map[string]any{"version_id": id, "percentage": 100}}})
		}
		say(200, map[string]any{"deployments": out})
	case strings.HasPrefix(at, base+"/scripts/") && strings.HasSuffix(at, "/subdomain"):
		w.open = append(w.open, strings.TrimSuffix(strings.TrimPrefix(at, base+"/scripts/"), "/subdomain"))
		say(200, nil)
	case strings.HasPrefix(at, base+"/scripts/") && r.Method == http.MethodPut:
		name := strings.TrimPrefix(at, base+"/scripts/")
		_, p, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			w.t.Error(err)
		}
		form, meta := multipart.NewReader(r.Body, p["boundary"]), map[string]any{}
		w.files[name] = nil
		for {
			part, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				w.t.Fatal(err)
			}
			b, _ := io.ReadAll(part)
			if part.FormName() == "metadata" {
				_ = json.Unmarshal(b, &meta)
				continue
			}
			w.files[name] = append(w.files[name], part.FileName()+" "+part.Header.Get("Content-Type"))
		}
		if old := w.made[name]; old != nil && meta["migrations"] == nil {
			meta["migrations"] = old["migrations"]
		}
		// A program can be given another only once that is there.
		for _, b := range meta["bindings"].([]any) {
			if to, ok := b.(map[string]any)["service"].(string); ok && w.made[to] == nil {
				no(400, 10143, "no such service")
				return
			}
		}
		w.made[name] = meta
		if w.ran == nil {
			w.ran, w.busy = map[string][]string{}, map[string]string{}
		}
		w.ran[name] = append(w.ran[name], fmt.Sprintf("%s-%d", name, len(w.ran[name])+1))
		if w.busy[name] == "" {
			w.busy[name] = w.ran[name][0]
		}
		w.order = append(w.order, name)
		say(200, nil)
	case at == "/zones":
		if r.URL.Query().Get("name") == "example.com" {
			say(200, []any{map[string]any{"id": "z1", "name": "example.com", "account": map[string]string{"id": acct}}})
			return
		}
		say(200, []any{})
	case at == base+"/domains":
		w.domain = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&w.domain)
		say(200, nil)
	default:
		w.t.Errorf("asked for %s %s", r.Method, at)
		no(404, 7003, "no route")
	}
}

func (w *world) given(name, what string) string {
	if w.made[name] == nil {
		return ""
	}
	for _, b := range w.made[name]["bindings"].([]any) {
		if m := b.(map[string]any); m["name"] == what {
			s, _ := m["text"].(string)
			return s
		}
	}
	return ""
}

// office is cloud/move.js, as told there.
func (w *world) office(rec http.ResponseWriter, r *http.Request) {
	name, _, _ := strings.Cut(r.URL.Host, ".")
	if w.made[name] == nil {
		http.Error(rec, "nothing here", 404)
		return
	}
	if w.broken != "" && w.runs(name) == w.broken {
		http.Error(rec, "it stopped", 500)
		return
	}
	if r.URL.Path == "/" {
		if w.site != nil {
			w.site(rec)
		}
		return
	}
	if r.URL.Path == "/signin" {
		if w.state != "done" {
			http.Error(rec, "not yet", 503)
		}
		return
	}
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path != "/move" || r.Header.Get("Authorization") != "Bearer "+w.given(name, "MOVE") {
		w.t.Errorf("the office was asked for %s", r.URL.Path)
		return
	}
	rec.Header().Set("Content-Type", "application/json")
	no := func(what string) {
		rec.WriteHeader(400)
		_ = json.NewEncoder(rec).Encode(map[string]string{"problem": what})
	}
	long := binary.BigEndian.Uint32(body)
	var head struct {
		Do, Sum     string
		Files       [][4]any
		Count, Size int64
	}
	if err := json.Unmarshal(body[4:4+long], &head); err != nil {
		w.t.Error(err)
	}
	body = body[4+long:]
	switch {
	case w.state == "done":
	case head.Do == "begin":
		w.state, w.kept = "begun", map[string][]byte{}
	case head.Do == "files":
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != head.Sum || len(body) > atOnce || len(head.Files) > manyFiles {
			no("damaged")
			return
		}
		for _, f := range head.Files {
			p, at, n := f[0].(string), int(f[2].(float64)), int(f[3].(float64))
			b := w.kept[p]
			if at == 0 {
				b = []byte{}
			}
			w.kept[p] = append(b[:at:at], body[:n]...)
			body = body[n:]
		}
	case head.Do == "end":
		var n int64
		for _, b := range w.kept {
			n += int64(len(b))
		}
		if int64(len(w.kept)) != head.Count || n != head.Size {
			no("not all of it")
			return
		}
		w.state = "done"
	}
	_, _ = io.WriteString(rec, `{"done":true}`)
}

func program(t *testing.T) Program {
	t.Helper()
	dir := t.TempDir()
	for _, part := range []string{"front", "office"} {
		conf, err := os.ReadFile(filepath.Join("..", "..", "cloud", part+".jsonc"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, part), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, b := range map[string]string{part + ".jsonc": string(conf), part + ".js": "export {}", "quilzo.wasm": "\x00asm"} {
			if err := os.WriteFile(filepath.Join(dir, part, name), []byte(b), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	p, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newWorld(t *testing.T) (*world, *Cloudflare) {
	w := &world{t: t, token: "good", home: "ada", made: map[string]map[string]any{}, files: map[string][]string{}, refuse: map[string]string{}}
	c, err := With(" good\n")
	if err != nil {
		t.Fatal(err)
	}
	c.Client = &http.Client{Transport: w}
	return w, c
}

func files(m map[string][]byte) (out []Kept) {
	for _, p := range slices.Sorted(maps.Keys(m)) {
		b := m[p]
		out = append(out, Kept{Path: p, Open: func() (io.ReadCloser, int64, error) {
			return io.NopCloser(bytes.NewReader(append(b[:len(b):len(b)], "written since"...))), int64(len(b)), nil
		}})
	}
	return out
}

func way(t *testing.T, kept map[string][]byte) Way {
	return Way{Program: program(t), Account: acct, Name: "shop", Owner: "ada", Say: func(Step, int64, int64) {},
		Began: func(Place) ([]Kept, error) { return files(kept), nil }}
}

func TestAStoreIsPutOnlineWhole(t *testing.T) {
	w, c := newWorld(t)
	w.drop = 1
	big := make([]byte, 2*atOnce+77)
	_, _ = rand.Read(big)
	kept := map[string][]byte{Store + "config.json": []byte("{}"), Store + "media/big": big, Store + "none": {}, Templates + "page.html": []byte("<p>")}
	for i := range manyFiles + 5 {
		kept[Store+"objects/"+string(rune('a'+i%26))+random(12)] = []byte{byte(i)}
	}
	ask := way(t, kept)
	ask.Domain = "www.example.com"
	var steps []Step
	ask.Say = func(s Step, done, of int64) {
		if done > of && of > 0 {
			t.Errorf("%d of %d", done, of)
		}
		if len(steps) == 0 || steps[len(steps)-1] != s {
			steps = append(steps, s)
		}
	}
	at, link, err := c.PutOnline(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Place{Account: acct, Name: "shop", Site: "https://www.example.com", Admin: "https://shop-office.ada.workers.dev"}); at != want {
		t.Errorf("it says it is at %+v", at)
	}
	if !strings.HasPrefix(link, at.Admin+"/enrol/qzenrol_") || !strings.HasSuffix(link, w.given("shop-office", "BEGIN")) {
		t.Error("the link does not sign its owner in")
	}
	if !slices.Equal(steps, []Step{Asking, Sending, Starting, Moving, Opening}) {
		t.Errorf("the steps were %v", steps)
	}
	if !maps.EqualFunc(w.kept, kept, bytes.Equal) {
		t.Errorf("%d files arrived of %d, or some are not as they were", len(w.kept), len(kept))
	}
	// The public part is there before the owner's is given it, and is given
	// the owner's last.
	if !slices.Equal(w.order, []string{"shop", "shop-office", "shop"}) || !slices.Equal(w.open, []string{"shop", "shop-office"}) {
		t.Errorf("put there in the order %v, opened %v", w.order, w.open)
	}
	if w.domain["hostname"] != "www.example.com" || w.domain["service"] != "shop" || w.domain["zone_id"] != "z1" {
		t.Errorf("the domain was given as %v", w.domain)
	}
	for name, v := range map[string]string{"ADMIN_URL": at.Admin, "SITE_URL": at.Site, "BEGIN_FOR": "ada"} {
		if got := w.given("shop-office", name); got != v {
			t.Errorf("%s is %q", name, got)
		}
	}
	if w.given("shop", "MOVE")+w.given("shop", "BEGIN") != "" {
		t.Error("the public part was given a secret of the owner's")
	}
	b, _ := json.Marshal(w.made["shop"])
	for _, want := range []string{`"entrypoint":"ForFront"`, `"service":"shop-office"`, `"class_name":"Front"`,
		`"migrations":{"new_tag":"1","steps":[{"new_sqlite_classes":["Front"]}]}`, `"main_module":"front.js"`, `"keep_bindings":["secret_text"]`,
		`"observability":{"enabled":true,"logs":{"enabled":true,"invocation_logs":false}}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s is not in %s", want, b)
		}
	}
	if got := w.files["shop"]; !slices.Equal(got, []string{"front.js application/javascript+module", "quilzo.wasm application/wasm"}) {
		t.Errorf("sent %v", got)
	}
}

func TestATryThatBrokeOffIsGoneOnWith(t *testing.T) {
	w, c := newWorld(t)
	ask := way(t, map[string][]byte{Store + "config.json": []byte("{}")})
	w.refuse["PUT /accounts/"+acct+"/workers/scripts/shop-office"] = "too much"
	if _, _, err := c.PutOnline(t.Context(), ask); err == nil || !strings.Contains(err.Error(), "too much") {
		t.Fatalf("it said %v", err)
	}
	clear(w.refuse)
	// Somebody else's program of that name is never written over.
	if _, _, err := c.PutOnline(t.Context(), ask); !errors.Is(err, ErrTaken) {
		t.Fatalf("it said %v", err)
	}
	ask.Mine = true
	if _, _, err := c.PutOnline(t.Context(), ask); err != nil {
		t.Fatal(err)
	}
}

func TestANewProgramTakesTheOldOnesPlace(t *testing.T) {
	quickly(t)
	w, c := newWorld(t)
	ask := way(t, map[string][]byte{Store + "config.json": []byte("{}")})
	at, _, err := c.PutOnline(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	w.order, w.calls = nil, 0
	ran := maps.Clone(w.busy)
	// Cloudflare may go on naming the one before for a moment.
	patience = 12 * time.Second
	was := c.Client.Transport
	c.Client.Transport = after(func(r *http.Request) {
		if r.Method == http.MethodPut {
			w.stale = 1
		}
	}, was)
	link, err := c.Renew(t.Context(), ask, at)
	c.Client.Transport = was
	if err != nil || link != "" {
		t.Fatalf("%q, %v", link, err)
	}
	if !slices.Equal(w.order, []string{"shop", "shop-office"}) {
		t.Errorf("put there in the order %v", w.order)
	}
	for _, name := range w.order {
		if w.runs(name) == ran[name] {
			t.Errorf("%s still runs %s of %v", name, ran[name], w.ran[name])
		}
	}
	if w.given("shop-office", "BEGIN")+w.given("shop-office", "MOVE") != "" {
		t.Error("a secret was set anew that nobody asked for")
	}
	ask.Link = true
	if link, err = c.Renew(t.Context(), ask, at); err != nil || !strings.HasPrefix(link, at.Admin+"/enrol/") {
		t.Errorf("%q, %v", link, err)
	}
	// One put there by a newer Quilzo is left alone.
	w.made["shop"]["migrations"] = map[string]any{"new_tag": "9"}
	if _, err := c.Renew(t.Context(), ask, at); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("it said %v", err)
	}
	delete(w.made, "shop")
	if _, err := c.Renew(t.Context(), ask, at); err == nil || !strings.Contains(err.Error(), "not on this account") {
		t.Errorf("it said %v", err)
	}
}

// A release that does not work is not left there: what ran before it runs
// again, whichever of the two parts it was that broke.
func TestAReleaseThatDoesNotWorkIsTakenBack(t *testing.T) {
	quickly(t)
	for _, broken := range []string{"shop", "shop-office"} {
		w, c := newWorld(t)
		ask := way(t, map[string][]byte{Store + "config.json": []byte("{}")})
		at, _, err := c.PutOnline(t.Context(), ask)
		if err != nil {
			t.Fatal(err)
		}
		before := map[string]string{"shop": w.runs("shop"), "shop-office": w.runs("shop-office")}
		w.broken = fmt.Sprintf("%s-%d", broken, len(w.ran[broken])+1)
		link, err := c.Renew(t.Context(), ask, at)
		if err == nil || link != "" || !strings.Contains(err.Error(), "the one before it runs again") {
			t.Errorf("%s broke: %q, %v", broken, link, err)
		}
		for name, v := range before {
			if w.runs(name) != v {
				t.Errorf("%s broke, and %s runs %s, not %s", broken, name, w.runs(name), v)
			}
		}
		// One that cannot be put back is said to be so.
		w.broken = fmt.Sprintf("%s-%d", broken, len(w.ran[broken])+1)
		w.stays = true
		if _, err := c.Renew(t.Context(), ask, at); err == nil || !strings.Contains(err.Error(), "could not be put back") {
			t.Errorf("%s broke for good: %v", broken, err)
		}
	}
}

// A site that has published nothing says so with a 503, and is updated like any
// other. The same number from a part whose program is not there is no answer.
func TestASiteThatIsNotOpenYetIsUpdated(t *testing.T) {
	quickly(t)
	w, c := newWorld(t)
	ask := way(t, map[string][]byte{Store + "config.json": []byte("{}")})
	at, _, err := c.PutOnline(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	w.site = func(rec http.ResponseWriter) {
		rec.Header().Set(public.NotOpen, public.NotOpenYet)
		http.Error(rec, "Not open yet", 503)
	}
	if _, err := c.Renew(t.Context(), ask, at); err != nil {
		t.Errorf("%v", err)
	}
	w.site = func(rec http.ResponseWriter) { http.Error(rec, "This is not answering just now", 503) }
	if _, err := c.Renew(t.Context(), ask, at); err == nil || !strings.Contains(err.Error(), "the site answered 503") {
		t.Errorf("a site without its program passed for one that works: %v", err)
	}
}

// What stops between the two parts goes back to what ran, and an office that was
// not replaced is not started anew for it.
func TestAReleaseThatStopsHalfwayIsTakenBack(t *testing.T) {
	quickly(t)
	w, c := newWorld(t)
	ask := way(t, map[string][]byte{Store + "config.json": []byte("{}")})
	at, _, err := c.PutOnline(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	site, office := w.runs("shop"), slices.Clone(w.ran["shop-office"])
	w.refuse["PUT /accounts/"+acct+"/workers/scripts/shop-office"] = "too much"
	if _, err := c.Renew(t.Context(), ask, at); err == nil || !strings.Contains(err.Error(), "too much") || !strings.Contains(err.Error(), "the one before it runs again") {
		t.Errorf("it said %v", err)
	}
	if w.runs("shop") != site || !slices.Equal(w.ran["shop-office"], office) {
		t.Errorf("the site runs %s, not %s, and the office was put %v, not %v", w.runs("shop"), site, w.ran["shop-office"], office)
	}
}

// after is a transport that tells f of each request once it is answered.
func after(f func(*http.Request), t http.RoundTripper) http.RoundTripper {
	return tripper(func(r *http.Request) (*http.Response, error) {
		resp, err := t.RoundTrip(r)
		f(r)
		return resp, err
	})
}

type tripper func(*http.Request) (*http.Response, error)

func (t tripper) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

// quickly has what waits for the internet wait for hardly anything.
func quickly(t *testing.T) {
	p, b := patience, between
	patience, between = 3*time.Second, time.Millisecond
	t.Cleanup(func() { patience, between = p, b })
}

func TestAnAccountWithoutAnAddressIsGivenOne(t *testing.T) {
	w, c := newWorld(t)
	w.home = ""
	home, fresh, err := c.Home(t.Context(), acct, "shop")
	if err != nil || !fresh || !strings.HasPrefix(home, "shop-") || home != w.home {
		t.Errorf("%q, %v, %v", home, fresh, err)
	}
	home, fresh, err = c.Home(t.Context(), acct, "other")
	if err != nil || fresh || home != w.home {
		t.Errorf("%q, %v, %v", home, fresh, err)
	}
}

func TestWhatCloudflareRefusesIsSaidPlainly(t *testing.T) {
	w, c := newWorld(t)
	w.token = "another"
	if _, err := c.Accounts(t.Context()); err == nil || !strings.Contains(err.Error(), "does not accept this key") || strings.Contains(err.Error(), "good") {
		t.Errorf("it said %v", err)
	}
	for _, bad := range []string{"", "two words", "é", strings.Repeat("a", 600), "a\r\nX: y"} {
		if _, err := With(bad); err == nil {
			t.Errorf("%q was taken for a token", bad)
		}
	}
	w.token = "good"
	if err := c.Attach(t.Context(), acct, "shop", "www.other.org"); err == nil || !strings.Contains(err.Error(), "not a domain of this Cloudflare account") {
		t.Errorf("it said %v", err)
	}
	if u, err := url.Parse(TokenLink); err != nil || !json.Valid([]byte(u.Query().Get("permissionGroupKeys"))) {
		t.Errorf("the link is not one: %v", err)
	}
}

// As the real Cloudflare answers, tried on 1 January 2027: a key that ended is
// told 403 as well, and so is one that may not do a thing.
func TestAnEndedKeyIsNotOneThatMayNot(t *testing.T) {
	for _, c := range []struct {
		status, code int
		ended        bool
	}{{403, 9109, true}, {401, 10000, true}, {400, 6003, true}, {401, 1000, true}, {403, 0, false}, {403, 10000, false}, {404, 10007, false}, {500, 0, false}} {
		if p := (&Problem{Status: c.status, Code: c.code}); p.KeyEnded() != c.ended {
			t.Errorf("%d with code %d: ended %v", c.status, c.code, p.KeyEnded())
		}
	}
	p := &Problem{Status: 403, Said: "No access to the specified resource.", At: "PUT " + asked("/accounts/0123456789abcdef0123456789abcdef/workers/scripts/my-shop?x=y")}
	if p.Exactly() != "PUT /workers/scripts/my-shop: 403, code 0. No access to the specified resource." {
		t.Error(p.Exactly())
	}
}

func TestAnOfficeThatNeverAnswersIsGivenUp(t *testing.T) {
	n := 0
	err := again(t.Context(), 1500*time.Millisecond, func() error { n++; return notYet{errors.New("it answered 404")} })
	if err == nil || n != 2 || !strings.Contains(err.Error(), "did not answer in time") {
		t.Errorf("%d tries, %v", n, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := again(ctx, time.Hour, func() error { return notYet{errors.New("no")} }); !errors.Is(err, context.Canceled) {
		t.Errorf("it said %v", err)
	}
}

func TestOnlyThisReleasesProgramIsUnpacked(t *testing.T) {
	pack := func(names ...string) ([]byte, string) {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		for _, n := range names {
			_ = w.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o600, Size: 1})
			_, _ = w.Write([]byte("x"))
		}
		_ = w.Close()
		_ = z.Close()
		sum := sha256.Sum256(b.Bytes())
		return b.Bytes(), hex.EncodeToString(sum[:])
	}
	good, sum := pack("front/front.js", "office/quilzo.wasm")
	dir := t.TempDir()
	if err := Unpack(good, sum, dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "office", "quilzo.wasm")); err != nil || string(b) != "x" {
		t.Errorf("%q, %v", b, err)
	}
	if err := Unpack(good, strings.Repeat("0", 64), t.TempDir()); err == nil {
		t.Error("another archive was taken for this release's")
	}
	for _, name := range []string{"front/../../x", "/front/x", "front/a/b", "other/x", "x", `front/..\x`, "front/c:x", "../front/x"} {
		b, sum := pack(name)
		at := t.TempDir()
		if err := Unpack(b, sum, at); err == nil {
			t.Errorf("%q was unpacked", name)
		}
	}
	if _, err := Read(t.TempDir()); err == nil {
		t.Error("an empty folder was read as the program")
	}
}

func TestNamesAndDomains(t *testing.T) {
	for in, want := range map[string]string{"Vale Joinery & Sons": "vale-joinery-sons", "  ": "", "Å bakery": "bakery", "a": "a", strings.Repeat("ab ", 40): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-a"} {
		if got := NameFrom(in); got != want || got != "" && !IsName(Office(got)) {
			t.Errorf("%q became %q", in, got)
		}
	}
	for in, want := range map[string]string{" https://Example.com/ ": "example.com", "app.example.co.uk": "app.example.co.uk", "": "", "example.com.": "example.com"} {
		if got, err := Host(in); err != nil || got != want {
			t.Errorf("%q became %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"localhost", "a b.com", "-a.com", "a..b", "x/../y.com", "a.com:80", "a_b.com"} {
		if got, err := Host(bad); err == nil {
			t.Errorf("%q was read as %q", bad, got)
		}
	}
}
