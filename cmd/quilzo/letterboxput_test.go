// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/site"
)

// boxDesk is a small web app that people can write to and book in, with the
// account of its owner.
type boxDesk struct {
	*testing.T
	o    *pagesOnline
	sky  *pretend.Cloudflare
	root string
	by   admin.Actor
}

// smallApp is a folder with one in it: three pages, a form and a calendar.
func smallApp(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := storeFolder(t)
	root, was := filepath.Join(dir, "st"), featureDesignDir
	featureDesignDir = filepath.Join(dir, "tpl")
	t.Cleanup(func() { featureDesignDir = was })
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"})
	builtAndInstalled(t, root, feature.SiteBrief{Kind: "business", Name: "Sample", Description: "A small place by the lake", PagesOnly: true}, false)
	publishNow(t, root)
	// Its icon is a small picture, for a letter would be drawn anew in all
	// sizes each time the pages are made, and that is most of the work.
	if err := cmdConfig(root, []string{"set", "site.icon", addIcon(t, root, 64)}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(saveBookingSetup(root, allDay(), asAdmin("dana"), "test"), saveForms(root, &form.Set{Forms: []form.Form{contactForm()}})); err != nil {
		t.Fatal(err)
	}
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := site.SaveDraft(s, map[string]any{"index": map[string]any{"title": "Home", "sections": []any{map[string]any{"prose": map[string]any{"body": "First words"}}}},
		"contact": map[string]any{"title": "Write to us", "form": "contact"}, "visit": map[string]any{"title": "Visit", "sections": []any{bookingOf("cut")}}}, "three pages", "dana")
	if err == nil {
		_, err = site.Publish(s, c)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// from is that folder in a place of its own, with an account that is empty,
// connected.
func (d boxDesk) from(app string) *boxDesk {
	d.Helper()
	dir, err := os.MkdirTemp(d.TempDir(), "app")
	if err == nil {
		err = os.CopyFS(dir, os.DirFS(app))
	}
	if err != nil {
		d.Fatal(err)
	}
	key := filepath.Join(dir, "k", "cloudflare.key")
	cloudKeyFile = func() (string, error) { return key, nil }
	d.sky, d.root, d.by = pretend.New(d.T), filepath.Join(dir, "st"), admin.Actor{Name: "dana", Role: "admin"}
	d.sky.Key = strings.Repeat("k", 40)
	boxHTTP = &http.Client{Transport: d.sky}
	d.again()
	if err := d.o.token(d.Context(), d.sky.Key, d.by); err != nil {
		d.Fatal(err)
	}
	return &d
}

// again is the program started once more.
func (d *boxDesk) again() {
	d.Helper()
	o, err := newPagesOnline(d.root, filepath.Join(filepath.Dir(d.root), "tpl"))
	if err != nil {
		d.Fatal(err)
	}
	o.keep.HTTP = &http.Client{Transport: d.sky}
	d.o = o
}

func newBoxDesk(t *testing.T) *boxDesk {
	t.Helper()
	return deskWith(t, smallApp(t))
}

// deskWith is the desk with the app in that folder.
func deskWith(t *testing.T, app string) *boxDesk {
	t.Helper()
	quickly(t)
	was, http, waits := cloudKeyFile, boxHTTP, cloudput.Waits
	t.Cleanup(func() { cloudKeyFile, boxHTTP, cloudput.Waits = was, http, waits })
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 300*time.Millisecond, time.Millisecond
	return boxDesk{T: t}.from(app)
}

func (d *boxDesk) is(err error) {
	d.Helper()
	if err != nil {
		d.Fatal(err)
	}
}

// ends waits for what a press began.
func (d *boxDesk) ends() admin.PagesRun {
	d.Helper()
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		d.o.mu.Lock()
		run := d.o.run
		d.o.mu.Unlock()
		if run != nil && !d.o.working() {
			d.o.seen()
			return *run
		}
		if run == nil {
			return admin.PagesRun{Over: true}
		}
	}
	d.Fatal("it never ends")
	return admin.PagesRun{}
}

func (d *boxDesk) puts() admin.PagesRun {
	d.Helper()
	l, err := d.o.look()
	d.is(err)
	d.is(d.o.put("my-shop", l.Seen, d.by))
	return d.ends()
}

func (d *boxDesk) takesDown() admin.PagesRun {
	d.Helper()
	d.is(d.o.down(d.by))
	return d.ends()
}

func (d *boxDesk) kept() *pagesKept {
	d.Helper()
	k, err := loadPages(d.root)
	d.is(err)
	return k
}

var reSentTo = regexp.MustCompile(`data-box="form" data-name="([a-z]+)" data-ver="([0-9a-f]{16})"`)

// page is what somebody sees there now, "" where nothing is.
func (d *boxDesk) page(name string) string {
	it := d.sky.Scripts["my-shop"]
	if it == nil || !it.Open || len(it.Versions) == 0 {
		return ""
	}
	return string(d.sky.Files[it.Versions[it.Live][name]])
}

// people counts who wrote: a letterbox takes only so much from one address.
var people int

// writes has somebody fill in the form as it is online now.
func (d *boxDesk) writes() (id string, said pretend.Said, there bool) {
	d.Helper()
	m := reSentTo.FindStringSubmatch(d.page("/contact/index.html"))
	if m == nil {
		return "", said, false
	}
	k := d.kept()
	keys, err := loadBoxKeys(d.root, k.App)
	d.is(err)
	people++
	v := &pretend.Visitor{From: fmt.Sprintf("10.9.%d.%d", people/250, people%250), Sky: d.sky, At: "https://my-shop-letterbox." + d.sky.Home + ".workers.dev", Origin: "https://my-shop." + d.sky.Home + ".workers.dev", Keys: keys}
	id, said = v.Write(m[1], m[2], map[string]string{"name": "Maya", "message": "Do you bake on Sunday?"})
	return id, said, true
}

// works holds it to it that what is online can be written to, and that it
// arrives.
func (d *boxDesk) works(when string) {
	d.Helper()
	id, said, there := d.writes()
	if !there || !said.OK {
		d.Errorf("%s: nobody can write there: %v, %+v", when, there, said)
		return
	}
	_, err := fetchLetters(d.Context(), d.root)
	subs, serr := openSubmissions(d.root)
	d.is(serr)
	ids, serr := subs.IDs("contact")
	if err != nil || serr != nil || !ids[id] {
		d.Errorf("%s: a message does not come: %v, %v", when, err, serr)
	}
}

func TestALetterboxGoesThereWithThePages(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" || run.Done != "It is online" || run.Note != "" {
		t.Fatalf("%+v", run)
	}
	k := d.kept()
	box := d.sky.Box("my-shop-letterbox")
	if box == nil || len(d.sky.Scripts) != 2 || k.Box == nil || k.Going != nil || k.Unsure {
		t.Fatalf("there: %d programs; here: %+v", len(d.sky.Scripts), k)
	}
	live := k.live()
	if live.Box == nil || live.Box.Forms["contact"] == "" || len(live.Box.Services) != 1 || live.Box.Key != 1 || len(live.Proof) != 4 || live.Proof["/"] == "" {
		t.Errorf("what is remembered of it: %+v, %v", live.Box, live.Proof)
	}
	if st, err := loadBox(d.root, k.App); err != nil || !st.Tested || st.Problem != "" {
		t.Errorf("the message of its own did not come back: %+v %v", st, err)
	}
	if got := slices.Sorted(maps.Keys(box.Offer.Forms)); !slices.Equal(got, []string{"-test", "contact"}) || box.Offer.Services["cut"].Minutes != 30 || !slices.Equal(box.Offer.Origins, []string{strings.TrimSuffix(k.Site, "/")}) {
		t.Errorf("it takes %+v", box.Offer)
	}
	d.works("the first time")
	// The same again sends nothing anew, and another look asks once.
	if run := d.puts(); run.Problem != "" {
		t.Errorf("once more: %+v", run)
	}
	if it := d.sky.Scripts["my-shop-letterbox"]; len(it.Programs) != 1 {
		t.Errorf("the letterbox went there %d times", len(it.Programs))
	}
	d.works("after that")

	// What was fetched is here, and nothing is left when it is down.
	id, _, _ := d.writes()
	if run := d.takesDown(); run.Problem != "" || len(d.sky.Scripts) != 0 {
		t.Fatalf("down: %+v, and %d are left", run, len(d.sky.Scripts))
	}
	subs, err := openSubmissions(d.root)
	d.is(err)
	if ids, err := subs.IDs("contact"); err != nil || !ids[id] {
		t.Error("the last message went with it")
	}
	file, _, err := boxKeysAt(k.App)
	d.is(err)
	if now := d.kept(); now.App != "" || now.Box != nil || fileExists(file) || fileExists(boxStatePath(d.root)) {
		t.Errorf("what is left here: %+v", now)
	}
	if run := d.puts(); run.Problem != "" {
		t.Fatalf("online once more: %+v", run)
	}
	d.works("the second time")
}

// looked is how the last look went, for what a test says.
func (d *boxDesk) looked() string {
	st, err := loadBox(d.root, d.kept().App)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("the last look: %q", st.Problem)
}

// cutAt has the line go down at the nth request, before it gets there or with
// its answer lost, and stay down. It gives how each of them asked.
func (d *boxDesk) cutAt(n int, when pretend.When) *[]string {
	var asked []string
	d.sky.Cut = func(r *http.Request) pretend.When {
		switch asked = append(asked, r.Method); {
		case len(asked) < n:
			return pretend.Never
		case len(asked) == n:
			return when
		}
		return pretend.Before
	}
	return &asked
}

// cutEverywhere does something with the line going down at each request in turn,
// and then once more with the line there again. A question that changes nothing
// there is as good as one that never came, when its answer is lost.
func cutEverywhere(t *testing.T, begin func() *boxDesk, do func(d *boxDesk) admin.PagesRun, holds func(d *boxDesk, when string), after func(d *boxDesk, when string)) {
	t.Helper()
	reads := map[int]bool{}
	for _, when := range []pretend.When{pretend.Before, pretend.After} {
		for n := 1; ; n++ {
			if when == pretend.After && reads[n] {
				continue
			}
			d := begin()
			d.T = t
			asked := d.cutAt(n, when)
			run := do(d)
			d.sky.Cut = nil
			at := fmt.Sprintf("the line went down at request %d (%d): %q", n, when, run.Problem)
			if len(*asked) < n {
				if run.Problem != "" {
					t.Errorf("with the line there all the time: %+v", run)
				}
				if n < 10 {
					t.Errorf("only %d requests", n-1)
				}
				break
			}
			reads[n] = (*asked)[n-1] == http.MethodGet
			holds(d, at)
			d.again() // and the program was ended too
			if run := do(d); run.Problem != "" {
				t.Errorf("%s, and after it %+v, and %s", at, run, d.looked())
				continue
			}
			after(d, at)
			if t.Failed() {
				return // one of them is enough to read
			}
		}
	}
}

// fits holds what is online to what the letterbox takes: whoever opens a page
// that is there can write, whatever was cut off, unless the letterbox itself
// is not there yet.
func (d *boxDesk) fits(when string) {
	d.Helper()
	box := d.sky.Box("my-shop-letterbox")
	if d.page("/contact/index.html") == "" || box == nil || box.Offer == nil {
		return
	}
	if _, said, there := d.writes(); there && !said.OK && !box.Shut {
		d.Errorf("%s: a page is online that nobody can write from: %+v", when, said)
	}
}

func TestPuttingOnlineIsCutOffAnywhere(t *testing.T) {
	d := newBoxDesk(t)
	app := filepath.Dir(d.root)
	cutEverywhere(t, func() *boxDesk { return d.from(app) }, (*boxDesk).puts, (*boxDesk).fits, func(d *boxDesk, when string) {
		k := d.kept()
		if len(d.sky.Scripts) != 2 || k.Unsure || k.Going != nil || k.live() == nil {
			d.Errorf("%s: there are %d, and here %+v", when, len(d.sky.Scripts), k)
		}
		d.works(when)
	})
}

// onlineTwice is an app that is online in its second version, whose form asks
// something else than in the first.
func (d *boxDesk) onlineTwice() {
	d.Helper()
	if run := d.puts(); run.Problem != "" {
		d.Fatal(run.Problem)
	}
	d.asks("Your dog's name")
	if run := d.puts(); run.Problem != "" {
		d.Fatal(run.Problem)
	}
}

// asks has the form ask with other words, which makes it another version.
func (d *boxDesk) asks(words string) {
	d.Helper()
	set, err := loadForms(d.root)
	d.is(err)
	f, _ := set.Get("contact")
	f.Fields[0].Label = words
	d.is(saveForms(d.root, set))
}

func TestAChangeIsCutOffAnywhere(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.asks("Your dog's name")
	cutEverywhere(t, d.likeThis(), (*boxDesk).puts, (*boxDesk).fits, func(d *boxDesk, when string) {
		if !strings.Contains(d.page("/contact/index.html"), "Your dog&#39;s name") {
			d.Errorf("%s: the change is not there", when)
		}
		d.works(when)
	})
}

// sameAccount is an account with the same in it.
func sameAccount(t *testing.T, sky *pretend.Cloudflare) *pretend.Cloudflare {
	t.Helper()
	n := pretend.New(t)
	n.Key, n.Home = sky.Key, sky.Home
	maps.Copy(n.Files, sky.Files)
	maps.Copy(n.Kinds, sky.Kinds)
	for name, it := range sky.Scripts {
		c := *it
		c.Versions, c.Build, c.Programs = slices.Clip(it.Versions), slices.Clip(it.Build), slices.Clip(it.Programs)
		if it.Box != nil {
			box := *it.Box
			box.Letters, box.Erased, box.Books, box.Seen = slices.Clone(box.Letters), slices.Clone(box.Erased), map[string]*letterbox.Booked{}, maps.Clone(box.Seen)
			for number, x := range it.Box.Books {
				same := *x
				box.Books[number] = &same
			}
			c.Box = &box
		}
		n.Scripts[name] = &c
	}
	return n
}

// likeThis gives the same app and the same account again and again.
func (d *boxDesk) likeThis() func() *boxDesk {
	app, sky := filepath.Dir(d.root), sameAccount(d.T, d.sky)
	return func() *boxDesk {
		n := d.from(app)
		n.sky = sameAccount(d.T, sky)
		boxHTTP = &http.Client{Transport: n.sky}
		n.again()
		return n
	}
}

func TestGoingBackIsCutOffAnywhere(t *testing.T) {
	d := newBoxDesk(t)
	d.onlineTwice()
	first := d.kept().Sets[0]
	cutEverywhere(t, d.likeThis(), func(d *boxDesk) admin.PagesRun {
		d.is(d.o.back(first.Build, d.by))
		return d.ends()
	}, (*boxDesk).fits, func(d *boxDesk, when string) {
		if k := d.kept(); k.Live != first.Build || k.Auto || strings.Contains(d.page("/contact/index.html"), "Your dog&#39;s name") {
			d.Errorf("%s: it is not the earlier one", when)
		}
		d.works(when)
	})
}

func TestTakingDownIsCutOffAnywhere(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	id, _, _ := d.writes()
	has := func(d *boxDesk, when string) {
		subs, err := openSubmissions(d.root)
		d.is(err)
		ids, err := subs.IDs("contact")
		if d.is(err); !ids[id] && d.sky.Box("my-shop-letterbox") == nil {
			d.Errorf("%s: the last message is nowhere", when)
		}
	}
	cutEverywhere(t, d.likeThis(), (*boxDesk).takesDown, has, func(d *boxDesk, when string) {
		has(d, when)
		if k := d.kept(); len(d.sky.Scripts) != 0 || k.Site != "" || k.Box != nil || k.App != "" {
			d.Errorf("%s: there are %d left, and here %+v", when, len(d.sky.Scripts), k)
		}
	})
}

// A letterbox that cannot be made keeps no page back. It is made ready later,
// by itself.
func TestPagesGoWithoutTheirLetterbox(t *testing.T) {
	d := newBoxDesk(t)
	d.sky.Meanwhile = func(r *http.Request) int {
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "-letterbox") {
			return http.StatusBadRequest
		}
		return 0
	}
	run := d.puts()
	if run.Problem != "" || !strings.Contains(run.Note, "getting ready") || d.page("/index.html") == "" {
		t.Fatalf("%+v", run)
	}
	if !strings.Contains(d.page("/contact/index.html"), "my-shop-letterbox.") {
		t.Error("its pages do not know where it will be")
	}
	d.is(d.o.mendBox(d.by))
	if run := d.ends(); run.Problem == "" {
		t.Errorf("it is not there, and is said to be: %+v", run)
	}
	d.sky.Meanwhile = nil
	if !d.kept().boxLeft() {
		t.Error("nobody tries again")
	}
	d.is(d.o.mendBox(d.by))
	if run := d.ends(); run.Problem != "" || d.kept().boxLeft() {
		t.Errorf("made ready: %+v", run)
	}
	d.works("after that")
	// Somebody deletes it at Cloudflare. The next press makes another.
	delete(d.sky.Scripts, "my-shop-letterbox")
	if run := d.puts(); run.Problem != "" || d.sky.Box("my-shop-letterbox") == nil {
		t.Errorf("%+v", run)
	}
	d.works("with another one")
}

// Another web app's letterbox of that name stays as it is, and no page goes.
func TestALetterboxOfSomebodyElseStays(t *testing.T) {
	d := newBoxDesk(t)
	d.sky.Scripts["my-shop-letterbox"] = &pretend.Script{Tags: []string{"other"}}
	if run := d.puts(); run.Problem == "" || len(d.sky.Scripts) != 1 || d.kept().Site != "" {
		t.Errorf("%+v, %d there", run, len(d.sky.Scripts))
	}
}

// Hundreds of messages that do not open do not keep it from being taken down,
// and one that cannot be reached is taken down when that is pressed.
func TestTakingDownWithMuchInIt(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	box := d.sky.Box("my-shop-letterbox")
	const many = 900
	for range many {
		if _, said, _ := d.writes(); !said.OK {
			t.Fatalf("%+v", said)
		}
	}
	for _, l := range box.Letters[len(box.Letters)-many:] {
		l.Sealed[90] ^= 1
	}
	if run := d.takesDown(); run.Problem != "" || len(d.sky.Scripts) != 0 {
		t.Fatalf("%+v, %d there, and %s", run, len(d.sky.Scripts), d.looked())
	}
	kept, err := os.ReadDir(unreadableDir(d.root))
	if err != nil || len(kept) != many {
		t.Errorf("%d of them are kept: %v", len(kept), err)
	}

	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.sky.UsedUp = true
	run := d.takesDown()
	if n, err := d.o.now(); err != nil || !n.Unread {
		t.Errorf("nothing offers to delete them unread: %v", err)
	}
	if !strings.Contains(run.Problem, "may still wait") || len(d.sky.Scripts) != 2 || d.page("/index.html") == "" {
		t.Errorf("with something in it that cannot be fetched: %+v, %d there", run, len(d.sky.Scripts))
	}
	d.is(d.o.downUnread(d.by))
	if run := d.ends(); run.Problem != "" || len(d.sky.Scripts) != 0 {
		t.Errorf("as it is: %+v, %d there", run, len(d.sky.Scripts))
	}
}

// Taking it down can stop half way: before the letterbox heard of it, or after
// it was told to take nothing more. Either way it is said for as long as it is
// so, what people send is fetched, and one press keeps all of it online.
func TestTakingDownThatStopsHalfWay(t *testing.T) {
	for when, stops := range map[string]func(d *boxDesk){
		"before it heard": func(d *boxDesk) { d.sky.UsedUp = true },
		"after it heard": func(d *boxDesk) {
			d.sky.Meanwhile = func(r *http.Request) int {
				if r.Method == http.MethodDelete {
					return http.StatusBadGateway
				}
				return 0
			}
		},
	} {
		t.Run(when, func(t *testing.T) {
			d := newBoxDesk(t)
			if run := d.puts(); run.Problem != "" {
				t.Fatal(run.Problem)
			}
			stops(d)
			if run := d.takesDown(); run.Problem == "" {
				t.Fatal("it came down, and was to stop")
			}
			d.sky.UsedUp, d.sky.Meanwhile = false, nil
			shut := d.sky.Box("my-shop-letterbox").Shut
			if shut != (when == "after it heard") {
				t.Fatalf("shut: %v", shut)
			}
			id, said, _ := d.writes()
			if said.OK == shut {
				t.Fatalf("%+v", said)
			}

			d.again() // Quilzo is closed and opened
			b := &boxKeeper{root: d.root, o: d.o, owner: d.by}
			now, err := b.now()
			if d.is(err); !now.On || !strings.Contains(now.Problem, "was not finished") {
				t.Errorf("Messages says %+v", now)
			}
			if n, err := d.o.brief(); err != nil || !n.HalfDown {
				t.Errorf("Put it online says nothing of it: %+v %v", n, err)
			}
			if !b.due(d.kept(), time.Now().Add(time.Hour), false) {
				t.Error("what people send is not fetched any more")
			}

			d.is(d.o.stay(d.by))
			if run := d.ends(); run.Problem != "" || run.Note != "" || run.Done != "It stays online" {
				t.Errorf("%+v", run)
			}
			if now, err = b.now(); err != nil || now.Problem != "" || d.sky.Box("my-shop-letterbox").Shut {
				t.Errorf("kept online, and it says %+v %v", now, err)
			}
			if n, err := d.o.brief(); err != nil || n.HalfDown || n.Unread {
				t.Errorf("%+v %v", n, err)
			}
			subs, err := openSubmissions(d.root)
			d.is(err)
			if ids, err := subs.IDs("contact"); err != nil || !shut && !ids[id] {
				t.Errorf("what somebody wrote meanwhile did not come: %v", err)
			}
			d.works("kept online")
			if run := d.takesDown(); run.Problem != "" || len(d.sky.Scripts) != 0 {
				t.Errorf("down after all: %+v, %d there", run, len(d.sky.Scripts))
			}
			d.is(d.o.stay(d.by))
			if run := d.ends(); run.Problem != "" || len(d.sky.Scripts) != 0 {
				t.Errorf("what is down is kept online: %+v", run)
			}
		})
	}
}

// Who sends the web app once more after that, in place of keeping it, has a
// letterbox that answers too.
func TestSendingAfterItStoppedHalfWayDown(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.sky.Meanwhile = func(r *http.Request) int {
		if r.Method == http.MethodDelete {
			return http.StatusBadGateway
		}
		return 0
	}
	if run := d.takesDown(); run.Problem == "" {
		t.Fatal("it came down, and was to stop")
	}
	d.sky.Meanwhile = nil
	d.writesPages(map[string]any{"index": map[string]any{"title": "My shop"}, "contact": map[string]any{"title": "Write to us", "form": "contact"}}, true)
	if run := d.puts(); run.Problem != "" || run.Note != "" {
		t.Errorf("%+v", run)
	}
	d.works("sent once more")
}

// A letterbox may have heard that it is to take nothing more while its answer
// was lost. Who sends the web app again then has one that takes what people
// send, also where that is cut off, or is told that it does not.
func TestALetterboxThatWasShutUnheardOpensAgain(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.sky.Cut = func(r *http.Request) pretend.When {
		if r.URL.Path == "/pc" {
			return pretend.After
		}
		return pretend.Never
	}
	if run := d.takesDown(); run.Problem == "" || !d.sky.Box("my-shop-letterbox").Shut {
		t.Fatalf("it was to hear it, and its answer to be lost: %+v", run)
	}
	d.sky.Cut = nil
	cutEverywhere(t, d.likeThis(), (*boxDesk).puts, func(d *boxDesk, when string) {
		_, err := fetchLetters(t.Context(), d.root)
		if k := d.kept(); !k.Closing && d.sky.Box("my-shop-letterbox").Shut {
			d.Errorf("%s: it takes nothing, and nobody is told: %v", when, err)
		}
	}, (*boxDesk).works)
}

// Sets from before there was a letterbox go back and come down as they did,
// and a new one beside them brings its letterbox.
func TestSetsFromBeforeTheLetterbox(t *testing.T) {
	d := newBoxDesk(t)
	d.onlineTwice()
	d.is(changePages(d.root, nil, func(k *pagesKept) {
		k.Box, k.Before, k.Moved = nil, nil, time.Time{}
		for i := range k.Sets {
			k.Sets[i].Box, k.Sets[i].Proof, k.Sets[i].Buys = nil, nil, nil
		}
	}))
	delete(d.sky.Scripts, "my-shop-letterbox")
	first, second := d.kept().Sets[0], d.kept().Sets[1]
	d.is(d.o.back(first.Build, d.by))
	if run := d.ends(); run.Problem != "" || len(d.sky.Scripts) != 1 || d.kept().Live != first.Build {
		t.Errorf("back to one of them: %+v", run)
	}
	if _, err := fetchLetters(t.Context(), d.root); err == nil {
		t.Error("there is no letterbox, and it was looked into")
	}
	d.asks("Something new")
	if run := d.puts(); run.Problem != "" {
		t.Fatalf("a new one: %+v", run)
	}
	d.works("beside old ones")
	d.is(d.o.back(second.Build, d.by))
	if run := d.ends(); run.Problem != "" || d.kept().Live != second.Build || d.sky.Box("my-shop-letterbox") == nil {
		t.Errorf("back to an old one with a letterbox there: %+v", run)
	}
	if run := d.takesDown(); run.Problem != "" || len(d.sky.Scripts) != 0 {
		t.Errorf("%+v", run)
	}
}

// Somebody has a page open while the next one goes online, and sends what they
// wrote on it.
func TestAPageThatWasOpenCanStillSend(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	open := reSentTo.FindStringSubmatch(d.page("/contact/index.html"))
	for i := range 3 {
		d.asks(fmt.Sprint("Shop, asked another way ", i))
		if run := d.puts(); run.Problem != "" {
			t.Fatal(run.Problem)
		}
	}
	box := d.sky.Box("my-shop-letterbox")
	if !slices.Contains(box.Offer.Forms["contact"].Ver, open[2]) || len(box.Offer.Forms["contact"].Ver) != 4 {
		t.Errorf("it takes only %v", box.Offer.Forms["contact"].Ver)
	}
	tomorrow := time.Now().Add(stillOpen + time.Hour)
	d.sky.Now = func() time.Time { return tomorrow }
	_, err := lookInto(t.Context(), d.root, func(l *boxLook) { l.now, l.c.Now = d.sky.Now, d.sky.Now })
	d.is(err)
	if got := box.Offer.Forms["contact"].Ver; len(got) != 1 {
		t.Errorf("a day later it takes %v", got)
	}
}

// A new lock: pages go with the new key, what was locked with the old one
// opens still, and after a theft nobody goes back to a page with the old one.
func TestANewLock(t *testing.T) {
	d := newBoxDesk(t)
	d.onlineTwice()
	set, err := loadBookingSetup(d.root)
	d.is(err)
	_, err = makeBookingFeed(d.root, set, false, sessionCaller(d.by))
	d.is(err)
	id, _, _ := d.writes()
	before, err := loadBoxKeys(d.root, d.kept().App)
	d.is(err)
	d.is(d.o.renew(false, d.by))
	if run := d.ends(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	k := d.kept()
	if k.Box.Key != 2 || k.live().Box.Key != 2 || k.Box.Safe != 1 {
		t.Errorf("made with key %d, %+v", k.live().Box.Key, k.Box)
	}
	subs, err := openSubmissions(d.root)
	d.is(err)
	if ids, err := subs.IDs("contact"); err != nil || !ids[id] {
		t.Error("a message from before it does not open")
	}
	d.works("with a new lock")
	if got := d.sky.Box("my-shop-letterbox").Offer.Key; got != 1 {
		t.Errorf("a page that was open before is sent away: only keys from %d on are taken", got)
	}
	old := k.Sets[0].Build
	d.is(d.o.back(old, d.by))
	if run := d.ends(); run.Problem != "" {
		t.Errorf("back to one with the lock before: %+v", run)
	}

	d.is(d.o.renew(true, d.by))
	if run := d.ends(); run.Problem != "" {
		t.Fatalf("stolen: %+v", run)
	}
	if got := d.sky.Box("my-shop-letterbox").Offer.Key; got != 3 {
		t.Errorf("a page that was left open still locks with key %d, which somebody else has", got)
	}
	now, err := loadBoxKeys(d.root, k.App)
	d.is(err)
	if bytes.Equal(listening(now), listening(before)) || len(now.Letters) != 3 {
		t.Error("it listens to the key that was stolen")
	}
	if !bytes.Equal(d.sky.Box("my-shop-letterbox").PC, listening(now)) {
		t.Error("and was not told of the new one")
	}
	if set, err := loadBookingSetup(d.root); err != nil || set.Feed != "" {
		t.Error("the calendar can be read still")
	}
	d.works("after a theft")
	d.is(d.o.back(old, d.by))
	if run := d.ends(); run.Problem != errOldLock.Error() && !strings.Contains(strings.ToLower(run.Problem), "the old key") {
		t.Errorf("back to the lock that was stolen: %+v", run)
	}
}

// What is locked with a key that somebody else has is not taken, but never
// before the pages with the new one are there: until then people see the old
// ones and have to be able to write.
func TestAnOldKeyIsTakenUntilTheNewPagesAreThere(t *testing.T) {
	with := func(build string, key uint32) pagesSet {
		return pagesSet{Online: cloudput.Online{Build: build, Site: "https://" + build + ".example"}, Box: &boxSet{Key: key}}
	}
	old, next, bare := with("old", 2), with("new", 3), with("bare", 0)
	bare.Box = nil // from before there was a letterbox
	k := &pagesKept{Site: old.Site, Live: "old", Sets: []pagesSet{old}, Box: &pagesBox{Key: 3, Safe: 3}}
	takes := func(when string, want uint32) {
		t.Helper()
		if o, err := offerOf(t.TempDir(), k, time.Now()); err != nil || o.Key != want {
			t.Errorf("%s: keys from %d on are taken, and not from %d on: %v", when, o.Key, want, err)
		}
	}
	takes("before they go", 2)
	k.Going = &next
	takes("on their way", 2)
	k.Sets, k.Live, k.Going = append(k.Sets, next), "new", nil
	takes("when they are there", 3)
	k.Going = &bare
	takes("with pages on their way that write to nobody", 3)
	k.Box = nil
	takes("without a letterbox", 0)
}

// The key for what people send is lost, or damaged. That is said in words that
// help, a new lock has people write again, and with the key from a copy what
// waited meanwhile is read as well.
func TestAKeyThatIsLost(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	file, key := copied(t, d.root)
	id, _, _ := d.writes()
	at, _, err := boxKeysAt(d.kept().App)
	d.is(err)
	good, err := os.ReadFile(at)
	d.is(err)
	helps := func(when string) {
		t.Helper()
		_, err := fetchLetters(t.Context(), d.root)
		if err == nil || !strings.Contains(err.Error(), "renew the lock") || strings.Contains(err.Error(), filepath.Dir(at)) {
			t.Errorf("%s it says: %v", when, err)
		}
	}
	d.is(os.Remove(at))
	helps("gone")
	// One that another program has open is no lost one.
	d.is(os.Mkdir(at, 0o700))
	helps("not to be read just now")
	if err := d.o.renew(false, d.by); err == nil {
		d.ends()
		t.Error("the lock was renewed over a key that may be good")
	}
	d.is(os.Remove(at))
	d.is(os.WriteFile(at, good[:len(good)/2], 0o600))
	helps("damaged")
	if run := d.puts(); !strings.Contains(run.Problem, "renew the lock") {
		t.Errorf("put online: %+v", run)
	}
	d.is(d.o.renew(false, d.by))
	if run := d.ends(); run.Problem != "" || run.Note != "" {
		t.Fatalf("a new lock: %+v", run)
	}
	if k := d.kept(); k.Box.Key != 2 {
		t.Errorf("pages lock with key %d", k.Box.Key)
	}
	d.works("with a new lock")
	ids := func() map[string]bool {
		t.Helper()
		subs, err := openSubmissions(d.root)
		d.is(err)
		all, err := subs.IDs("contact")
		d.is(err)
		return all
	}
	if ids()[id] {
		t.Fatal("it was read without its key")
	}
	openedCopyOf(t, file, key)
	d.works("with both keys")
	if !ids()[id] {
		t.Error("the key is here again, and what waited is not read")
	}
	if run := d.takesDown(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	if left, err := filepath.Glob(at + "*"); err != nil || len(left) != 0 {
		t.Errorf("keys of a web app that is gone: %d, %v", len(left), err)
	}
}

// A computer whose disk broke opens a copy of an app that is online, and it
// goes on from there once its owner presses Put it online.
func TestANewComputerTakesOver(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	old, _, _ := d.writes()
	_, err := fetchLetters(t.Context(), d.root)
	d.is(err)
	file, key := copied(t, d.root)
	id, _, _ := d.writes()

	other := *d
	dir := t.TempDir()
	cloudKeyFile = func() (string, error) { return filepath.Join(dir, "k", "cloudflare.key"), nil }
	other.root, _ = openedCopyOf(t, file, key)
	d.is(os.CopyFS(filepath.Join(filepath.Dir(other.root), "tpl"), os.DirFS(filepath.Join(filepath.Dir(d.root), "tpl"))))
	other.again()
	d.is(other.o.token(t.Context(), d.sky.Key, d.by))
	if n, err := other.o.now(); err != nil || !n.Changed {
		t.Errorf("nothing says that it has to be put there from here: %+v %v", n, err)
	}
	if what, err := other.o.published(d.by); err != nil || what != admin.ItWaits {
		t.Errorf("an old copy went over what is online by itself: %v %v", what, err)
	}
	if run := other.puts(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	subs, err := openSubmissions(other.root)
	d.is(err)
	if ids, err := subs.IDs("contact"); err != nil || !ids[id] {
		t.Error("what was sent since the copy did not come")
	}
	other.works("on the new computer")
	if k := other.kept(); k.Copied || len(d.sky.Scripts) != 2 {
		t.Errorf("%+v", k)
	}

	// The first computer says so, and sends nothing by itself. Something is
	// written, and something is forgotten, on the second meanwhile.
	sits := func(there string) {
		cloudKeyFile = func() (string, error) { return filepath.Join(there, "k", "cloudflare.key"), nil }
	}
	sits(filepath.Dir(d.root))
	if _, err := fetchLetters(t.Context(), d.root); !errors.Is(err, letterbox.ErrOther) {
		t.Fatalf("the first one is let in still: %v", err)
	}
	d.asks("Another word")
	if what, err := d.o.published(d.by); err != nil || what != admin.ItWaits {
		t.Errorf("publishing on the first went over the pages of the second: %v %v", what, err)
	}
	ids := func(root string) map[string]bool {
		t.Helper()
		subs, err := openSubmissions(root)
		d.is(err)
		all, err := subs.IDs("contact")
		d.is(err)
		return all
	}
	sits(dir)
	since, _, _ := other.writes()
	d.is(subs.Delete("contact", old))
	_, err = fetchLetters(t.Context(), other.root)
	d.is(err)

	// And with a press it looks after it again.
	sits(filepath.Dir(d.root))
	if run := d.puts(); run.Problem != "" || run.Note != "" {
		t.Fatalf("taking it back: %+v", run)
	}
	if got := ids(d.root); !got[id] || !got[since] || got[old] {
		t.Errorf("here are %v; %s and %s came meanwhile, and %s was forgotten", got, id, since, old)
	}
	d.works("on the first computer once more")
	sits(dir)
	if _, err := fetchLetters(t.Context(), other.root); !errors.Is(err, letterbox.ErrOther) {
		t.Errorf("two computers look after it: %v", err)
	}
}

// Who somebody is appears in no name there, and a booking made on the telephone
// takes its time there too.
func TestTheCalendarOnlineIsTheOneHere(t *testing.T) {
	d := newBoxDesk(t)
	x, _, err := addBooking(d.root, booking.ByHand{Service: "cut", Start: tenIn(2), Who: booking.Details{Name: "Dev"}}, sessionCaller(d.by))
	d.is(err)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	box := d.sky.Box("my-shop-letterbox")
	if b := box.Books[x.ID]; b == nil || b.Own != 1 {
		t.Errorf("a booking from before it went online is not there: %+v", b)
	}
}

// A new price is published here before it is online. Until then people see the
// old button, which goes on selling, and nobody meets one that goes nowhere.
func TestAnOldPriceSellsUntilTheNewPagesAreOnline(t *testing.T) {
	d := newBoxDesk(t)
	root, shop := shopStore(t)
	d.root = root
	d.is(os.Rename(filepath.Join(root, "templates"), filepath.Join(filepath.Dir(root), "tpl")))
	d.again()
	if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe, ShipTo: []string{"GB"}}, "", asAdmin("dana")); err != nil || !on {
		t.Fatalf("turning payments on: %v %v", on, err)
	}
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	shows := func(url string) bool {
		it := d.sky.Scripts["my-shop"]
		for _, file := range it.Versions[it.Live] {
			if hasLinkTo(d.sky.Files[file], url) {
				return true
			}
		}
		return false
	}
	book, err := loadPayBook(root)
	d.is(err)
	i := slices.IndexFunc(book.Links, func(l pay.Link) bool { return shows(l.URL) })
	if i < 0 {
		t.Fatal("no page that is online sells anything")
	}
	old := book.Links[i]
	reprice(t, root, old.ID, int(old.Amount)+100)
	d.is(runPublish(t, root, "--no-a11y-check", "--reason", "a new price"))
	if _, _, err := syncPay(root, asAdmin("dana")); err != nil || len(shop.retired) != 0 {
		t.Errorf("the page online has a button that goes nowhere: %v %v", shop.retired, err)
	}
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	if shows(old.URL) || !slices.Contains(shop.retired, old.Ref) {
		t.Errorf("once the new one is there: shown still %v, closed %v", shows(old.URL), shop.retired)
	}
}
