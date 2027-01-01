// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

const letterboxAt = "https://sample-letterbox.example.workers.dev"

func aLetterbox(t *testing.T) *public.Letterbox {
	t.Helper()
	k, err := letterbox.NewKeys("0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	_, pub, err := k.Public()
	if err != nil {
		t.Fatal(err)
	}
	return &public.Letterbox{At: letterboxAt, App: "0123456789abcdef", Key: 2, Pub: pub,
		Shop: "Sample", Phone: "+977 1 5550100", Email: "hello@example.org"}
}

// theReady are the ready beginnings as finished pages, as somebody makes them.
func theReady(t *testing.T, writes bool, do func(t *testing.T, kind, root, tpl string)) {
	for _, k := range feature.SiteKinds() {
		if k.Name == "app" {
			continue
		}
		t.Run(k.Name, func(t *testing.T) {
			root, tpl := siteStore(t)
			builtAndInstalled(t, root, feature.SiteBrief{Kind: k.Name, Name: "Sample", Description: "A small place by the lake",
				PagesOnly: true, Writes: writes}, false)
			publishNow(t, root)
			do(t, k.Name, root, tpl)
		})
	}
}

// boxless is the sum of each file of a ready beginning as it went online when
// nothing was there to write to. The day in the list for search engines is the
// only part of it that is another tomorrow.
const boxless = "testdata/finished-without-letterbox.txt"

var reLastmod = regexp.MustCompile(`<lastmod>[^<]*</lastmod>`)

func sumsOf(kind string, fin *finishedSite) string {
	var b strings.Builder
	line := func(name string, body []byte) {
		sum := sha256.Sum256(reLastmod.ReplaceAll(body, nil))
		fmt.Fprintf(&b, "%s %s %s\n", kind, name, hex.EncodeToString(sum[:8]))
	}
	for _, name := range slices.Sorted(maps.Keys(fin.Files)) {
		line(name, fin.Files[name])
	}
	line("_headers", []byte(fin.Headers))
	line("_redirects", []byte(fin.Redirects))
	line("_says", []byte(fmt.Sprintf("%v\n%v\n%v\n%v\n", fin.Pages, fin.Stops, fin.Looks, fin.Left)))
	return b.String()
}

// An app with nothing to write to is, file for file and letter for letter,
// what it was before there was a letterbox.
//
// Where the looks or a layout are changed on purpose, this test says which
// files are other ones. Look whether they should be, and run it once with
// QUILZO_SUMS=write.
func TestWithoutALetterboxEveryFileIsAsItWas(t *testing.T) {
	var got strings.Builder
	theReady(t, false, func(t *testing.T, kind, root, tpl string) {
		fin, err := finishSite(root, tpl, "https://sample.example")
		if err != nil {
			t.Fatal(err)
		}
		if fin.Box.Key != 0 || fin.Box.Forms != nil || fin.Box.Pages != nil {
			t.Errorf("it has a part of a letterbox: %+v", fin.Box)
		}
		got.WriteString(sumsOf(kind, fin))
	})
	if os.Getenv("QUILZO_SUMS") == "write" {
		if err := os.WriteFile(filepath.FromSlash(boxless), []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(filepath.FromSlash(boxless))
	if err != nil {
		t.Fatal(err)
	}
	was := strings.Split(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n")
	is := strings.Split(got.String(), "\n")
	for _, l := range is {
		if !slices.Contains(was, l) {
			t.Errorf("another file than it was: %s", l)
		}
	}
	if len(was) != len(is) {
		t.Errorf("%d files, and there were %d", len(is), len(was))
	}
}

// Somebody says that people should be able to write to them, and what they get
// goes online and writes to the letterbox.
func TestAReadyBeginningWithAFormWritesToTheLetterbox(t *testing.T) {
	theReady(t, true, func(t *testing.T, kind, root, tpl string) {
		box := aLetterbox(t)
		fin, err := finishSiteWith(root, tpl, "https://sample.example", box)
		if err != nil {
			t.Fatal(err)
		}
		if len(fin.Stops) > 0 {
			t.Errorf("it may not go online: %+v", fin.Stops)
		}
		for _, l := range fin.Looks {
			if strings.Contains(l.What, "nothing there") || strings.Contains(l.What, "left out") || strings.Contains(l.What, "no page of yours") {
				t.Errorf("%s: %s", l.At, l.What)
			}
		}
		if len(fin.Left) > 0 {
			t.Errorf("it is made with something that stays behind: %+v", fin.Left)
		}
		if _, ok := fin.Box.Forms["contact"]; !ok || fin.Box.Key != 2 || !slices.Contains(fin.Box.Pages, "/") || !slices.Contains(fin.Box.Pages, "/contact") {
			t.Errorf("the letterbox is told of %+v", fin.Box)
		}
		page := string(fin.Files["contact/index.html"])
		for _, want := range []string{`data-box="form" data-name="contact"`, `<p data-box-else>To reach Sample: <a href="tel:+97715550100">`, "connect-src 'self' " + letterboxAt + ";"} {
			if !strings.Contains(page, want) {
				t.Errorf("the contact page has no %s", want)
			}
		}
		says := string(fin.Files["privacy/index.html"])
		for _, want := range []string{"What you write in a form is locked in your browser. Sample opens it on its own computer.", "We count how often each page is opened", "The Send a message form on the Contact page asks for your name"} {
			if !strings.Contains(says, want) {
				t.Errorf("the privacy page does not say %q", want)
			}
		}
		for _, no := range []string{"asks you for nothing", "does not count who reads it", "The time and the service of a booking"} {
			if strings.Contains(says, no) {
				t.Errorf("the privacy page says %q", no)
			}
		}
		nothingPrivate(t, fin, root, tpl)
		// The same thing twice is the same files, or it would be sent again.
		again, err := finishSiteWith(root, tpl, "https://sample.example", box)
		if err != nil || !maps.EqualFunc(fin.Files, again.Files, bytes.Equal) || fin.Headers != again.Headers {
			t.Errorf("it is not the same the second time: %v", err)
		}
		// Without the letterbox the form stays, and its owner is told.
		if kind == "business" {
			if fin, err = finishSite(root, tpl, "https://sample.example"); err != nil || len(fin.Left) == 0 || strings.Contains(string(fin.Files["contact/index.html"]), "<form") {
				t.Errorf("%v %+v", err, fin.Left)
			}
			if says = string(fin.Files["privacy/index.html"]); strings.Contains(says, "locked in your browser") || !strings.Contains(says, "asks you for nothing") {
				t.Error("its privacy page speaks of a letterbox there is none of")
			}
		}
	})
}

// nothingPrivate looks through every file for what belongs to this computer,
// and for a form that is sent to nobody.
func nothingPrivate(t *testing.T, fin *finishedSite, root, tpl string) {
	t.Helper()
	for name, body := range fin.Files {
		if path.Ext(name) == ".html" && regexp.MustCompile(`(?i)<form\b[^>]*\bmethod\s*=\s*["']?post`).Match(body) {
			t.Errorf("%s has a form nothing answers", name)
		}
		for _, private := range []string{root, tpl, "localhost", ".invalid", "Quilzo-Copy", "PRIVATE KEY"} {
			if bytes.Contains(body, []byte(private)) {
				t.Errorf("%s says %q", name, private)
			}
		}
	}
}

// Somebody who tries their new app on their own computer writes to nobody and
// takes no time from their calendar, and where a server serves it the same
// form is as it always was.
func TestOnItsOwnersComputerTheAppIsATrial(t *testing.T) {
	root, tpl := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Kind: "business", Name: "Sample", Description: "A small place by the lake",
		PagesOnly: true, Writes: true}, false)
	publishNow(t, root)
	design, err := loadDesign(tpl)
	if err != nil {
		t.Fatal(err)
	}
	contact := func() string {
		run := testRun(t, root)
		if run.box, err = deskBox(root); err != nil {
			t.Fatal(err)
		}
		st, err := run.build(design, nil)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		st.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/contact", nil))
		return w.Body.String()
	}
	const tries, sends = "This is a trial on this computer. Nothing is kept.", `action="/form/contact"`
	if page := contact(); strings.Contains(page, tries) || !strings.Contains(page, sends) {
		t.Error("what a server serves is a trial")
	}
	if err := os.WriteFile(deskFile(root), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if page := contact(); !strings.Contains(page, tries) || strings.Contains(page, sends) || !strings.Contains(page, `data-box="form" data-name="contact"`) {
		t.Error("on its owner's computer it is no trial")
	}
}

// What somebody tries on their own computer is answered word for word as it is
// online: the same yes, the same no, with the same number, in the same order.
func TestATrialAnswersAsTheLetterboxDoes(t *testing.T) {
	root, tpl := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Kind: "business", Name: "Sample", Description: "A small place by the lake", PagesOnly: true}, false)
	withBookings(t, root, []form.Field{{Name: "name", Label: "Your name", Kind: form.Line, Required: true}}, 0)
	set, err := loadForms(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := set.Add(form.Form{Name: "shut", Label: "Shut", Notice: "Nobody.", Closed: true, Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line}}}); err != nil {
		t.Fatal(err)
	}
	if err := saveForms(root, set); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deskFile(root), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	design, err := loadDesign(tpl)
	if err != nil {
		t.Fatal(err)
	}
	run := testRun(t, root)
	if run.box, err = deskBox(root); err != nil {
		t.Fatal(err)
	}
	st, err := run.build(design, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The letterbox is told what the web app has, as this computer tells it.
	const shop = "https://sample.example"
	offer := &letterbox.Offer{Rev: 1, Origins: []string{shop}, Forms: map[string]letterbox.FormOffer{}, Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Haircut", Minutes: 45}}}
	ver := map[string]string{}
	for _, name := range []string{"asks", "shut"} {
		f, _ := set.Get(name)
		ver[name] = f.Version()
		offer.Forms[name] = letterbox.FormOffer{Ver: []string{f.Version()}, Max: 64 << 10}
	}
	sky := pretend.New(t)
	sky.Soon = 2 * time.Second
	keys, err := letterbox.NewKeys("0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tell := func(b *pretend.Box) {
		t.Helper()
		setup, err := loadBookingSetup(root)
		if err != nil {
			t.Fatal(err)
		}
		h, err := letterbox.HoursOf(setup, []string{"shut"}, 1, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		b.Hours = sky.HoursFrom(h)
	}
	at, box := sky.Put("sample-letterbox", keys, offer, nil)
	tell(box)

	type says map[string]any
	sides := map[string]func(*http.Request) *http.Response{
		"here": func(r *http.Request) *http.Response {
			w := httptest.NewRecorder()
			st.Handler().ServeHTTP(w, r)
			return w.Result()
		},
		"there": func(r *http.Request) *http.Response {
			r.Header.Set("Origin", shop)
			r.Header.Set("Cf-Connecting-Ip", "192.0.2.1")
			w, err := sky.RoundTrip(r)
			if err != nil {
				t.Fatal(err)
			}
			return w
		},
	}
	// What each side gave out, which the other does not know.
	stamp, number := map[string]string{}, map[string]string{}
	ask := func(name, method, path, line string, sealed int) (out says) {
		t.Helper()
		got, status := map[string]says{}, map[string]int{}
		for side, send := range sides {
			said := strings.NewReplacer("STAMP", stamp[side], "NUMBER", number[side]).Replace(line)
			r := httptest.NewRequest(method, at+path, strings.NewReader(said+"\n"+strings.Repeat("s", sealed)))
			w := send(r)
			is := says{}
			if err := json.NewDecoder(w.Body).Decode(&is); err != nil {
				t.Fatalf("%s, %s: %d, %v", name, side, w.StatusCode, err)
			}
			if s, ok := is["stamp"].(string); ok && stamp[side] == "" {
				stamp[side] = s
			}
			if n, ok := is["number"].(string); ok {
				number[side] = n
			}
			for _, own := range []string{"stamp", "number", "heard"} {
				if _, ok := is[own]; ok {
					is[own] = "its own"
				}
			}
			got[side], status[side] = is, w.StatusCode
		}
		if status["here"] != status["there"] || !reflect.DeepEqual(got["here"], got["there"]) {
			t.Errorf("%s:\nhere  %d %v\nthere %d %v", name, status["here"], got["here"], status["there"], got["there"])
		}
		return got["there"]
	}
	const whole = 1<<10 + letterbox.Over
	letter := func(id int, name, ver string) string {
		return fmt.Sprintf(`{"id":"%032x","name":%q,"ver":%q,"key":1,"stamp":"STAMP"}`, id, name, ver)
	}
	code := letterbox.CodeHash("a private code")
	book := func(id int, service, code string, start int64) string {
		return fmt.Sprintf(`{"id":"%032x","service":%q,"code":%q,"start":%d,"key":1,"stamp":"STAMP"}`, id, service, code, start)
	}
	ask("hello", "POST", "/1/hello", `{"page":"/","count":false}`, 0)
	ask("too soon", "POST", "/1/put", letter(1, "asks", ver["asks"]), whole)
	time.Sleep(3 * time.Second)
	ask("a letter", "POST", "/1/put", letter(1, "asks", ver["asks"]), whole)
	ask("the same again", "POST", "/1/put", letter(1, "asks", ver["asks"]), whole)
	ask("another version", "POST", "/1/put", letter(2, "asks", ver["shut"]), whole)
	ask("no such form", "POST", "/1/put", letter(3, "nothing", "0"), whole)
	ask("a closed form", "POST", "/1/put", letter(4, "shut", ver["shut"]), whole)
	ask("not locked", "POST", "/1/put", letter(5, "asks", ver["asks"]), 7)
	ask("no key", "POST", "/1/put", strings.Replace(letter(6, "asks", ver["asks"]), `"key":1,`, "", 1), whole)
	ask("no number", "POST", "/1/put", letter(7, "asks", ver["asks"])[:20]+`"}`, whole)
	ask("no time", "POST", "/1/put", strings.Replace(letter(8, "asks", ver["asks"]), "STAMP", "17.x", 1), whole)
	ask("no line", "POST", "/1/put", "hello", whole)
	ask("a long line", "POST", "/1/put", `{"id":"`+strings.Repeat("x", 3000)+`"}`, whole)

	free := ask("free times", "GET", "/1/free?s=cut", "", 0)
	next, _ := free["next"].(string)
	days, _ := free["days"].([]any)
	if len(days) != 7 || next == "" {
		t.Fatalf("there is %v", free)
	}
	ask("later times", "GET", "/1/free?s=cut&from="+next, "", 0)
	ask("times after the last", "GET", "/1/free?s=cut&from=2099-01-01", "", 0)
	ask("no such service", "GET", "/1/free?s=nothing", "", 0)
	first := int64(days[0].(map[string]any)["times"].([]any)[0].([]any)[0].(float64))
	ask("a booking", "POST", "/1/book", book(11, "cut", code, first), whole)
	ask("the same booking again", "POST", "/1/book", book(11, "cut", code, first), whole)
	ask("its number with another code", "POST", "/1/book", book(11, "cut", letterbox.CodeHash("x"), first), whole)
	ask("the time is taken", "POST", "/1/book", book(12, "cut", code, first), whole)
	ask("a time that is not offered", "POST", "/1/book", book(13, "cut", code, first+60), whole)
	ask("a booking of nothing", "POST", "/1/book", book(14, "nothing", code, first), whole)
	ask("a booking with no code", "POST", "/1/book", book(15, "cut", "x", first), whole)
	ask("a booking as long as a book", "POST", "/1/book", book(16, "cut", code, first), 16<<10+letterbox.Over)
	ask("free times after that", "GET", "/1/free?s=cut", "", 0)
	ask("their booking", "POST", "/1/mine", `{"number":"NUMBER","code":"a private code"}`, 0)
	ask("somebody else's", "POST", "/1/mine", `{"number":"NUMBER","code":"another"}`, 0)
	ask("cancelling somebody else's", "POST", "/1/cancel", `{"number":"NUMBER","code":"another"}`, 0)
	ask("cancelling", "POST", "/1/cancel", `{"number":"NUMBER","code":"a private code"}`, 0)
	ask("cancelling twice", "POST", "/1/cancel", `{"number":"NUMBER","code":"a private code"}`, 0)
	ask("their booking after that", "POST", "/1/mine", `{"number":"NUMBER","code":"a private code"}`, 0)
	ask("the time is free again", "GET", "/1/free?s=cut", "", 0)

	setup, err := loadBookingSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	setup.Paused = true
	if err := saveBookingSetup(root, setup, asAdmin("dana"), "a holiday"); err != nil {
		t.Fatal(err)
	}
	tell(box)
	ask("hello while it is paused", "POST", "/1/hello", `{"page":"/","count":false}`, 0)
	ask("free times while it is paused", "GET", "/1/free?s=cut", "", 0)
	ask("a booking while it is paused", "POST", "/1/book", book(17, "cut", code, first), whole)
}

// withBookings is a ready beginning whose first page takes bookings and has a
// form that asks what it is given.
func withBookings(t *testing.T, root string, fields []form.Field, deposit int64) {
	t.Helper()
	if err := saveBookingSetup(root, &booking.Setup{Zone: "Asia/Kathmandu", Week: map[string][]booking.Span{"tue": {{From: "09:00", To: "12:00"}}},
		Currency: "GBP", DepositTerms: "It comes back if you cancel a day before.",
		Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45, Deposit: deposit}}}, asAdmin("dana"), "set up"); err != nil {
		t.Fatal(err)
	}
	set, err := loadForms(root)
	if err != nil {
		t.Fatal(err)
	}
	set.Forms = slices.DeleteFunc(set.Forms, func(f form.Form) bool { return f.Name == "asks" })
	if err := set.Add(form.Form{Name: "asks", Label: "Tell us", Notice: "We use it only to answer you.", Fields: fields}); err != nil {
		t.Fatal(err)
	}
	if err := saveForms(root, set); err != nil {
		t.Fatal(err)
	}
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["asks"] = map[string]any{"title": "Tell us", "form": "asks", "sections": []any{
		map[string]any{"booking": map[string]any{"title": "Book a time", "service": "cut"}}}}
	if _, err := site.SaveDraft(s, pages, "a page", "dana"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
}

// What may not or does not yet go online so stops the app, with what to do in
// its place; and nothing else does.
func TestWhatMayNotBeAskedOnlineStopsTheApp(t *testing.T) {
	root, tpl := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Kind: "business", Name: "Sample", Description: "A small place by the lake", PagesOnly: true}, false)
	publishNow(t, root)
	plain := []form.Field{{Name: "name", Label: "Your name", Kind: form.Line, Required: true}}
	stops := func(deposit int64, f ...form.Field) []string {
		t.Helper()
		withBookings(t, root, append(slices.Clone(plain), f...), deposit)
		fin, err := finishSiteWith(root, tpl, "https://sample.example", aLetterbox(t))
		if err != nil {
			t.Fatal(err)
		}
		if len(fin.Box.Services) != 1 || fin.Box.Services[0].Title != "Haircut" || len(fin.Box.Forms) != 1 {
			t.Errorf("the letterbox is told of %+v", fin.Box)
		}
		var out []string
		for _, s := range fin.Stops {
			if s.At != "/asks" {
				t.Errorf("it is said of %s: %s", s.At, s.What)
			}
			out = append(out, s.What)
		}
		return out
	}
	if got := stops(0, form.Field{Name: "allergies", Label: "Anything you cannot eat?", Kind: form.Line}); len(got) > 0 {
		t.Errorf("an ordinary form is stopped: %q", got)
	}
	for _, c := range []struct {
		field   form.Field
		deposit int64
		want    []string
	}{
		{form.Field{Name: "photo", Label: "Your photo", Kind: form.File}, 0, []string{"“Tell us”", "“Your photo”", "ask for the file by email"}},
		{form.Field{Name: "card", Label: "Card number", Kind: form.Line}, 0, []string{"“Card number”", "Buy button"}},
		{form.Field{Name: "health", Label: "Your medical history", Kind: form.Para}, 0, []string{"health", "on the telephone"}},
		{form.Field{Name: "more", Label: "More", Kind: form.Line}, 500, []string{"Haircut asks for a deposit", "Take the deposit off"}},
	} {
		got := stops(c.deposit, c.field)
		if len(got) != 1 {
			t.Errorf("%s, %d: %q", c.field.Label, c.deposit, got)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(got[0], w) {
				t.Errorf("%q does not say %q", got[0], w)
			}
		}
	}
}

// A whole shop with a letterbox: its form writes there, its printed codes
// lead on, and every file is as clean as without.
func TestAWholeShopWritesToTheLetterbox(t *testing.T) {
	if w == nil {
		demoStore(t)
	}
	root, tpl := storeFolder(t)+"/st", t.TempDir()+"/tpl"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"-templates", tpl}); err != nil {
		t.Fatal(err)
	}
	if err := changeGoLinks(root, func(s *golink.Set) error {
		s.Links = append(s.Links, golink.Link{Name: "poster", Title: "Poster", To: "/shop"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	box := aLetterbox(t)
	fin, err := finishSiteWith(root, tpl, "https://marginalia.example", box)
	if err != nil {
		t.Fatal(err)
	}
	if len(fin.Stops) > 0 {
		t.Errorf("the shop may not go online: %+v", fin.Stops)
	}
	if _, ok := fin.Box.Forms["wholesale"]; !ok || !slices.Equal(fin.Box.Codes, []string{"poster"}) {
		t.Errorf("the letterbox is told of %+v", fin.Box)
	}
	if !strings.Contains(fin.Redirects, "/go/poster /shop?c=poster 302\n") {
		t.Errorf("the lines are %q", fin.Redirects)
	}
	page := string(fin.Files["wholesale/index.html"])
	pub := base64.StdEncoding.EncodeToString(box.Pub)
	for _, want := range []string{`data-box="form" data-name="wholesale"`, "To reach Sample:", pub, `<script defer src="` + js.Write.Path + `"></script>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of the form has no %.60s", want)
		}
	}
	for _, l := range fin.Looks {
		if strings.Contains(l.What, "nothing there") || strings.Contains(l.What, "form is left out") {
			t.Errorf("%s: %s", l.At, l.What)
		}
	}
	nothingPrivate(t, fin, root, tpl)
}
