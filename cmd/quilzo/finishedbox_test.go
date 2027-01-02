// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/booking"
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
	for _, want := range []string{`data-box="form" data-name="wholesale"`, "To reach Sample:", pub, "<script>" + js.Page + "</script>"} {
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
