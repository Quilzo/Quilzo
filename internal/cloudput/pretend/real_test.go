// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
)

// Everybody's tests believe the pretend letterbox. Here the same is asked of
// it and of the real program, in Cloudflare's own runtime, and both have to
// answer alike. QZ_WORKERD says where that runtime is.

// theReal starts the real letterbox and answers with its address. What it
// starts is what Cloudflare is sent, in the words it is sent with: what is not
// switched on there is not switched on here.
func theReal(t *testing.T, k *letterbox.Keys, whole bool) string {
	t.Helper()
	runtime := os.Getenv("QZ_WORKERD")
	if runtime == "" {
		t.Skip("QZ_WORKERD does not say where Cloudflare's runtime is")
	}
	sky := pretend.New(t)
	sky.Home = "mine"
	c, err := cloudput.With(sky.Key)
	if err != nil {
		t.Fatal(err)
	}
	c.Client = &http.Client{Transport: sky}
	first, all := js.Modules(whole)
	if _, err := c.PutBox(t.Context(), cloudput.Box{Account: pretend.Account, Name: cloudput.BoxName("bakery"), App: k.App, Sign: k.Sign.Public(), Run: first, Modules: all},
		func(string, int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	sent := sky.Scripts["bakery-letterbox"].Programs[0]
	var as struct {
		Main     string   `json:"main_module"`
		Date     string   `json:"compatibility_date"`
		Flags    []string `json:"compatibility_flags"`
		Bindings []struct {
			Name, Text string
			Class      string `json:"class_name"`
		}
	}
	if err := json.Unmarshal(sent.Metadata, &as); err != nil {
		t.Fatal(err)
	}
	// The one that is run comes first.
	const module = "(name = %[1]q, esModule = embed %[1]q)"
	modules := []string{fmt.Sprintf(module, as.Main)}
	for name := range sent.Modules {
		if name != as.Main {
			modules = append(modules, fmt.Sprintf(module, name))
		}
	}
	var bindings []string
	for _, b := range as.Bindings {
		if b.Class != "" {
			bindings = append(bindings, fmt.Sprintf("(name = %q, durableObjectNamespace = %q)", b.Name, b.Class))
			continue
		}
		bindings = append(bindings, fmt.Sprintf("(name = %q, text = %q)", b.Name, b.Text))
	}
	dir := t.TempDir()
	files := maps.Clone(sent.Modules)
	files["box.capnp"] = `using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (
  services = [(name = "box", worker = .box), (name = "disk", disk = (path = "` + filepath.ToSlash(dir) + `/disk", writable = true))],
  sockets = [(name = "http", address = "127.0.0.1:0", http = (forwardedProtoHeader = "x-forwarded-proto"), service = "box")]);
const box :Workerd.Worker = (compatibilityDate = "` + as.Date + `", compatibilityFlags = ["` + strings.Join(as.Flags, `", "`) + `"],
  modules = [` + strings.Join(modules, ", ") + `],
  bindings = [` + strings.Join(bindings, ", ") + `],
  durableObjectNamespaces = [(className = "Letterbox", uniqueKey = "letterbox", enableSql = true)],
  durableObjectStorage = (localDisk = "disk"));
`
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "disk"), 0o700); err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), runtime, "serve", "--control-fd=1", filepath.Join(dir, "box.capnp"))
	run.Stderr = os.Stderr
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = run.Process.Kill(); _ = run.Wait() })
	for lines := bufio.NewScanner(out); lines.Scan(); {
		var said struct {
			Event string
			Port  int
		}
		if json.Unmarshal(lines.Bytes(), &said) == nil && said.Event == "listen" {
			return "http://127.0.0.1:" + strconv.Itoa(said.Port)
		}
	}
	t.Fatal("the runtime did not start")
	return ""
}

// asker asks one of the two, and writes down what it answered, without what is
// another each time.
type asker struct {
	t     *testing.T
	do    func(*http.Request) (*http.Response, error)
	at    string
	k     *letterbox.Keys
	time  int64
	stamp string
	// ids are those made up by the letterbox, in the order they came.
	ids  map[string]string
	said []string
}

var (
	reTime = regexp.MustCompile(`\b1[78]\d{11}\b|\b\d{10}\.[\w-]{22}`) // in milliseconds, or a stamp
	reOwn  = regexp.MustCompile(`\b\d{8}-[0-9a-f]{12}\b`)
)

func (a *asker) note(what string, resp *http.Response, body []byte) map[string]any {
	line, sealed, _ := bytes.Cut(body, []byte("\n"))
	var in map[string]any
	_ = json.Unmarshal(line, &in)
	for _, k := range []string{"now", "self", "born", "size"} {
		delete(in, k)
	}
	text, err := json.Marshal(in)
	if err != nil {
		a.t.Fatal(err)
	}
	plain := reOwn.ReplaceAllStringFunc(reTime.ReplaceAllString(string(text), "T"), func(s string) string {
		if a.ids[s] == "" {
			a.ids[s] = "<" + strconv.Itoa(len(a.ids)) + ">"
		}
		return a.ids[s]
	})
	a.said = append(a.said, fmt.Sprintf("%s: %d %q %s +%d", what, resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"), plain, len(sealed)))
	return in
}

func (a *asker) send(what, method, path string, head map[string]string, body []byte) map[string]any {
	a.t.Helper()
	r, err := http.NewRequestWithContext(a.t.Context(), method, a.at+path, bytes.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	for k, v := range head {
		r.Header.Set(k, v)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	resp, err := a.do(r)
	if err != nil {
		a.t.Fatal(what, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(what, err)
	}
	if strings.HasPrefix(path, "/1/calendar/") {
		resp.Header.Del("Access-Control-Allow-Origin")
		b, err = json.Marshal(map[string]any{"type": resp.Header.Get("Content-Type"), "events": bytes.Count(b, []byte("BEGIN:VEVENT")),
			"cut": bytes.Count(b, []byte("SUMMARY:Cut")), "busy": bytes.Count(b, []byte("SUMMARY:Not free"))})
		if err != nil {
			a.t.Fatal(err)
		}
	}
	return a.note(what, resp, b)
}

const shop = "https://bakery.mine.workers.dev"

func (a *asker) page(what, path, ip string, line any, sealed []byte) map[string]any {
	b, err := json.Marshal(line)
	if err != nil {
		a.t.Fatal(err)
	}
	return a.send(what, http.MethodPost, path, map[string]string{"Origin": shop, "Cf-Connecting-Ip": ip}, append(append(b, '\n'), sealed...))
}

func (a *asker) pc(what string, line map[string]any, sealed []byte) map[string]any {
	a.time = max(time.Now().UnixMilli(), a.time+1)
	return a.pcAt(what, a.time, a.k.Sign, line, sealed)
}

func (a *asker) pcAt(what string, at int64, with letterbox.SignKey, line map[string]any, sealed []byte) map[string]any {
	line["v"] = 2
	b, err := json.Marshal(line)
	if err != nil {
		a.t.Fatal(err)
	}
	b = append(append(b, '\n'), sealed...)
	sign, err := with.Question(a.k.App, at, b)
	if err != nil {
		a.t.Fatal(err)
	}
	return a.send(what, http.MethodPost, "/pc", map[string]string{"X-Quilzo-Time": strconv.FormatInt(at, 10), "X-Quilzo-Sign": sign}, b)
}

func number(m map[string]any, k string) int64 {
	f, _ := m[k].(float64)
	return int64(f)
}

// script is everything that is asked of both. now is a moment that both of
// them share, so that the free times are the same.
func (a *asker) script(hours *letterbox.Hours, secret string) {
	type line = map[string]any
	offer := &letterbox.Offer{Rev: 5, Set: "one", Origins: []string{shop, "https://elsewhere.example"}, Views: 12, Pages: []string{"/", "/menu"}, Codes: []string{"door"},
		Home: []letterbox.Home{{Page: shop, Box: strings.Replace(a.at, "http:", "https:", 1)}}, Share: 15,
		Forms: map[string]letterbox.FormOffer{"contact": {Ver: []string{"5f0c1b2a3d4e5f60"}, Max: 4096}, "-test": {Ver: []string{"0"}, Max: 1024},
			"-comment": {Ver: []string{"0"}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 45, Buffer: 15}}}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	junk := func(size int) []byte { return bytes.Repeat([]byte{9}, size+letterbox.Over) }

	a.page("before an offer", "/1/hello", "10.0.0.1", line{"page": "/"}, nil)
	a.pc("nothing", line{}, nil)
	a.pc("the offer", line{"offer": offer, "hours": hours, "shut": false}, nil)
	a.pc("an older one", line{"offer": &letterbox.Offer{Rev: 4}, "hours": &letterbox.Hours{Rev: 1}}, nil)

	for _, v := range []line{{"page": "/", "first": true, "from": "example.com", "code": "door", "count": true}, {"page": "/", "count": true}, {"page": "/no", "count": true, "code": "no"},
		{"page": "/menu", "first": true, "from": "<script>", "count": true}, {"page": "/menu", "first": true, "from": "localhost", "count": true}, {"page": "/menu", "count": false, "first": true}} {
		got := a.page("hello", "/1/hello", "10.0.0.1", v, nil)
		a.stamp, _ = got["stamp"].(string)
	}
	for _, q := range []string{"?s=cut", "?s=cut&from=" + hours.Days[3].Date, "?s=cut&from=2999-01-01", "?s=none", "", "?s=toString"} {
		a.send("free "+q, http.MethodGet, "/1/free"+q, map[string]string{"Origin": shop}, nil)
	}
	a.send("free for others", http.MethodGet, "/1/free?s=cut", map[string]string{"Origin": "https://elsewhere.example"}, nil)
	a.send("free for nobody", http.MethodGet, "/1/free?s=cut", nil, nil)
	a.send("no such path", http.MethodGet, "/1/else", map[string]string{"Origin": shop}, nil)
	a.send("no such question", http.MethodPost, "/1/else", map[string]string{"Origin": shop}, []byte("{}\n"))
	a.send("no line", http.MethodPost, "/1/hello", map[string]string{"Origin": shop}, []byte("{}"))
	a.send("no sense", http.MethodPost, "/1/hello", map[string]string{"Origin": shop}, []byte("hello\n"))
	a.send("a long line", http.MethodPost, "/1/hello", map[string]string{"Origin": shop}, append(append([]byte(`{"page":"`), bytes.Repeat([]byte("x"), 3000)...), "\"}\n"...))

	put := func(what string, size int, more line) map[string]any {
		l := line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(1), "key": 1, "stamp": a.stamp}
		for k, v := range more {
			l[k] = v
		}
		return a.page(what, "/1/put", "10.0.0.2", l, junk(size))
	}
	put("too soon", 1024, nil)
	time.Sleep(2100 * time.Millisecond)
	put("a letter", 1024, nil)
	put("the same again", 1024, line{"stamp": "x"})
	for _, more := range []line{{"id": "x"}, {"key": "x"}, {"key": nil}, {"key": 1 << 32}, {"key": -1}, {"key": 1.5}, {"ver": "0000000000000000"}, {"name": "none"}, {"name": "constructor"}, {"name": nil},
		{"stamp": "1798761600.AAAAAAAAAAAAAAAAAAAAAA"}, {"stamp": nil}} {
		if more["id"] == nil {
			more["id"] = id(2)
		}
		put(fmt.Sprint(more), 1024, more)
	}
	put("a size there is none of", 1000, line{"id": id(2)})
	put("too long for this form", 8192, line{"id": id(2)})
	put("a longer one", 4096, line{"id": id(2)})
	put("the trial", 1024, line{"id": id(3), "name": "-test", "ver": "0"})
	// With so many web apps in the account the looser limit ends soon.
	for i := range 20 {
		put("many from one house", 1024, line{"id": id(10 + i)})
	}
	put("the trial is counted apart", 1024, line{"id": id(4), "name": "-test", "ver": "0"})
	put("and so is a comment", 1024, line{"id": id(5), "name": "-comment", "ver": "0"})
	put("which has no other version", 1024, line{"id": id(6), "name": "-comment", "ver": "1"})
	for i := range 40 {
		a.page("many from one network", "/1/put", fmt.Sprintf("2001:db8:7:%x::1", i), line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(40 + i), "key": 1, "stamp": a.stamp}, junk(1024))
	}

	code, hash := "0123456789abcdef", letterbox.CodeHash("0123456789abcdef")
	book := func(what string, at int64, more line) string {
		l := line{"service": "cut", "start": at, "id": id(100), "code": hash, "key": 1, "stamp": a.stamp}
		for k, v := range more {
			l[k] = v
		}
		n, _ := a.page(what, "/1/book", "10.0.0.3", l, junk(1024))["number"].(string)
		return n
	}
	day := hours.Days[2].Clock[0].Unix
	first := book("a booking", day+10*3600, nil)
	book("the same again", day+10*3600, nil)
	book("the same with another code", day+10*3600, line{"code": letterbox.CodeHash("x")})
	book("a time that is taken", day+10*3600+1800, line{"id": id(101)})
	book("outside the hours", day+2*3600, line{"id": id(101)})
	book("another service", day+12*3600, line{"id": id(101), "service": "none"})
	book("no time", 0, line{"id": id(101)})
	book("the next", day+11*3600, line{"id": id(101)})
	book("the third", day+12*3600, line{"id": id(102)})
	book("the fourth", day+13*3600, line{"id": id(103)})
	book("one too many", day+15*3600, line{"id": id(104)})
	a.page("mine", "/1/mine", "10.0.0.3", line{"number": first, "code": code}, nil)
	a.page("not mine", "/1/mine", "10.0.0.3", line{"number": first, "code": "x"}, nil)
	a.page("nobody's", "/1/mine", "10.0.0.3", line{"number": "20270101-000000000000", "code": code}, nil)

	a.pc("orders for parts that are off", line{"do": []letterbox.Do{{Q: "00000000000000aa", A: "nothing of the kind"}, {Q: "00000000000000bb", A: "-", Len: 1024 + letterbox.Over}}}, junk(1024))
	got := a.pc("all of it", line{"since": 0, "seenfrom": "2020-01-01", "want": []string{"setup"}}, nil)
	all := number(got, "last")
	got = a.pc("as little as goes", line{"since": 0, "max": 1}, nil)
	a.pc("the next of it", line{"since": number(got, "last"), "max": 1200}, nil)
	a.pc("nothing new", line{"since": all}, nil)
	a.page("cancelling", "/1/cancel", "10.0.0.3", line{"number": first, "code": code}, nil)
	a.page("cancelling again", "/1/cancel", "10.0.0.3", line{"number": first, "code": code}, nil)
	a.page("cancelling another's", "/1/cancel", "10.0.0.3", line{"number": first, "code": "x"}, nil)
	a.pc("what is new", line{"since": all}, nil)
	// The booking comes with its letter, though it was changed after that.
	a.pc("a letter whose booking is newer", line{"since": number(a.pc("the first two", line{"since": 0, "max": 3000}, nil), "last"), "max": 5000}, nil)
	a.pc("a number there never was", line{"since": time.Now().Add(time.Hour).UnixMilli()}, nil)

	date := time.Unix(day, 0).Add(14 * time.Hour).UTC().Format("20060102")
	own := letterbox.Own{Number: date + "-aaaaaaaaaaaa", ID: id(200), Service: "cut", Start: day + 14*3600, Minutes: 45, Until: day + 15*3600, Key: 1, Len: 2710}
	blocked := letterbox.Own{Number: date + "-bbbbbbbbbbbb", ID: id(201), Start: day + 16*3600, Minutes: 60, Until: day + 17*3600, Blocked: true}
	a.pc("bookings made here", line{"own": []letterbox.Own{own, blocked}, "since": all}, junk(1024))
	a.pc("the same again", line{"own": []letterbox.Own{own, blocked}, "since": all}, junk(1024))
	gone := blocked
	gone.Gone = true
	a.pc("one is taken back", line{"own": []letterbox.Own{gone}, "since": all}, nil)
	a.send("free after that", http.MethodGet, "/1/free?s=cut", map[string]string{"Origin": shop}, nil)
	got = a.pc("erasing", line{"erase": []string{id(1), own.Number, id(77)}, "since": all}, nil)
	a.pc("after erasing", line{"since": 0}, nil)
	a.pc("counts go", line{"since": number(got, "last"), "seenbefore": "2999-01-01", "seenfrom": "2020-01-01"}, nil)
	a.send("the calendar", http.MethodGet, "/1/calendar/"+secret+".ics", nil, nil)
	a.send("a calendar nobody has", http.MethodGet, "/1/calendar/"+strings.Repeat("B", 43)+".ics", nil, nil)

	newer := *hours
	newer.Rev, newer.Closed, newer.Paused = hours.Rev+1, []string{"contact"}, true
	a.pc("a form is closed", line{"hours": newer}, nil)
	a.page("hello while paused", "/1/hello", "10.0.0.1", line{"page": "/", "count": false}, nil)
	a.page("a letter to a closed form", "/1/put", "10.0.0.9", line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(300), "key": 1, "stamp": a.stamp}, junk(1024))
	a.send("free while paused", http.MethodGet, "/1/free?s=cut", map[string]string{"Origin": shop}, nil)
	a.page("a booking while paused", "/1/book", "10.0.0.9", line{"service": "cut", "start": day + 13*3600, "id": id(301), "code": hash, "key": 1, "stamp": a.stamp}, junk(1024))
	newer.Rev, newer.Paused, newer.Closed = hours.Rev+2, false, []string{}
	a.pc("closing it", line{"hours": newer, "shut": true}, nil)
	a.page("hello at a closed one", "/1/hello", "10.0.0.1", line{"page": "/", "count": true}, nil)
	a.page("a letter to a closed one", "/1/put", "10.0.0.9", line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(300), "key": 1, "stamp": a.stamp}, junk(1024))
	a.page("cancelling at a closed one", "/1/cancel", "10.0.0.3", line{"number": first, "code": code}, nil)
	a.pc("opening it", line{"shut": false}, nil)
	a.page("a letter again", "/1/put", "10.0.0.9", line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(300), "key": 1, "stamp": a.stamp}, junk(1024))

	renewed := *offer
	renewed.Rev, renewed.Key = offer.Rev+1, 2
	a.pc("the lock is changed", line{"offer": &renewed}, nil)
	a.page("a letter with the key before", "/1/put", "10.0.0.9", line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(302), "key": 1, "stamp": a.stamp}, junk(1024))
	a.page("a booking with the key before", "/1/book", "10.0.0.9", line{"service": "cut", "start": day + 13*3600, "id": id(303), "code": hash, "key": 1, "stamp": a.stamp}, junk(1024))
	a.page("a letter with the new one", "/1/put", "10.0.0.9", line{"name": "contact", "ver": "5f0c1b2a3d4e5f60", "id": id(302), "key": 2, "stamp": a.stamp}, junk(1024))

	another, err := letterbox.NewKeys(a.k.App)
	if err != nil {
		a.t.Fatal(err)
	}
	a.pcAt("another computer", time.Now().UnixMilli(), another.Sign, line{}, nil)
	a.pcAt("half another computer", time.Now().UnixMilli(), letterbox.SignKey{P384: a.k.Sign.P384, MLDSA: another.Sign.MLDSA}, line{}, nil)
	a.pcAt("the other half", time.Now().UnixMilli(), letterbox.SignKey{P384: another.Sign.P384, MLDSA: a.k.Sign.MLDSA}, line{}, nil)
	a.pcAt("two minutes late", time.Now().UnixMilli()-120_000, a.k.Sign, line{}, nil)
	a.pcAt("a time it had", a.time-5, a.k.Sign, line{}, nil)
}

// Also the one that has every part beside it and none switched on.
func TestThePretendLetterboxAnswersAsTheRealOne(t *testing.T) {
	for name, whole := range map[string]bool{"forms and bookings": false, "with the parts": true} {
		t.Run(name, func(t *testing.T) { answersAlike(t, whole) })
	}
}

func answersAlike(t *testing.T, whole bool) {
	k, err := letterbox.NewKeys("0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	real := theReal(t, k, whole)
	sky := pretend.New(t)
	sky.Soon = 2 * time.Second
	at, box := sky.Put("bakery-letterbox", k, nil, nil)
	box.Last = 0

	secret := strings.Repeat("A", 43)
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = []booking.Span{{From: "09:00", To: "18:00"}}
	}
	hours, err := letterbox.HoursOf(&booking.Setup{Zone: "Asia/Kathmandu", AheadDays: 20, NoticeHours: 24, Week: week, Feed: booking.FeedHash(secret)}, nil, 3, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// What is written down as it goes is a list and not nothing.
	hours.Closed = []string{}

	said := map[string][]string{}
	done := make(chan *asker)
	for _, a := range []*asker{{at: real, do: http.DefaultClient.Do}, {at: at, do: sky.RoundTrip}} {
		a.t, a.k, a.ids = t, k, map[string]string{}
		go func() {
			defer func() { done <- a }()
			a.script(hours, secret)
		}()
	}
	for range 2 {
		a := <-done
		said[a.at] = a.said
	}
	theirs, ours := said[real], said[at]
	if len(theirs) < 80 || len(theirs) != len(ours) {
		t.Fatalf("%d answers and %d", len(theirs), len(ours))
	}
	for i := range theirs {
		if theirs[i] != ours[i] {
			t.Errorf("the real one answers\n%s\nand the pretend one\n%s", theirs[i], ours[i])
		}
	}
}

// local has what is meant for the letterbox go to the runtime here.
type local string

func (l local) RoundTrip(r *http.Request) (*http.Response, error) {
	to := r.Clone(r.Context())
	to.URL.Scheme, to.URL.Host = "http", strings.TrimPrefix(string(l), "http://")
	to.Header.Set("X-Forwarded-Proto", "https")
	return http.DefaultTransport.RoundTrip(to)
}

// The whole way, with nothing pretend in it: what is locked as a browser locks
// it is taken by the real letterbox, fetched by the real client and opened.
func TestTheRealLetterboxAndTheRealClientUnderstandEachOther(t *testing.T) {
	k, err := letterbox.NewKeys("0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	wire := &http.Client{Transport: local(theReal(t, k, true))}
	c := &letterbox.Client{At: "https://bakery-letterbox.mine.workers.dev", Keys: k, HTTP: wire}
	if err := c.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = []booking.Span{{From: "09:00", To: "18:00"}}
	}
	setup := &booking.Setup{Zone: "America/New_York", AheadDays: 365, Week: week}
	hours, err := letterbox.HoursOf(setup, []string{}, 3, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(72 * time.Hour).Unix()
	a := letterbox.About{Kind: letterbox.KindOwn, Name: "cut", ID: strings.Repeat("ab", 16), Start: start}
	sealed, err := letterbox.Seal(k, a, []byte("made here"))
	if err != nil {
		t.Fatal(err)
	}
	ask := letterbox.Ask{Hours: hours, Setup: true, Offer: &letterbox.Offer{Rev: 1, Origins: []string{shop}, Forms: map[string]letterbox.FormOffer{"-test": {Ver: []string{"0"}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 45}}},
		Own: []letterbox.Own{{Number: time.Unix(start, 0).UTC().Format("20060102") + "-0123456789ab", ID: a.ID, Service: "cut", Start: start, Minutes: 45, Until: start + 2700, Sealed: sealed}}}
	got, err := c.Call(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Letters) != 1 || len(got.Books) != 1 || got.Offer != 1 || got.Hours != 3 || got.Setup != hours.Setup {
		t.Fatalf("it answers %+v", got)
	}
	l := got.Letters[0]
	if plain, err := letterbox.Open(k, letterbox.About{Kind: l.Kind, Name: l.Name, ID: l.ID, Start: l.Start, Code: l.Code}, l.Sealed); err != nil || string(plain) != "made here" {
		t.Errorf("it opens as %q: %v", plain, err)
	}
	if err := c.Test(t.Context(), shop); err != nil {
		t.Errorf("trying it out: %v", err)
	}
	for _, off := range []time.Duration{2 * time.Minute, -time.Hour} {
		c.Now = func() time.Time { return time.Now().Add(off) }
		got, err := c.Call(t.Context(), letterbox.Ask{Since: got.Last, Shut: true})
		var wrong letterbox.ErrClock
		if got == nil || errors.As(err, &wrong) != (off < 0) || len(got.Letters) != 0 || len(got.Erased) != 1 {
			t.Errorf("with a clock that is %v off: %+v, %v", off, got, err)
		}
	}
	other, err := letterbox.NewKeys(k.App)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&letterbox.Client{At: c.At, Keys: other, HTTP: wire}).Call(t.Context(), letterbox.Ask{}); !errors.Is(err, letterbox.ErrOther) {
		t.Errorf("another computer: %v", err)
	}
}
