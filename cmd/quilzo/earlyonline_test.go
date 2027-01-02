// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// earlyShop is a bakery with one line written and everything else still open,
// and what is in its store.
func earlyShop(t *testing.T) (r *oneDeskRun, dir string, s *store.Store) {
	t.Helper()
	humanOut(t)
	dir = t.TempDir()
	r = insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Hill Bakery"}})
	(&sellingDesk{oneDeskRun: r}).puts("name", "Plum cake", "price", "£4.50")
	s, err := store.Open(filepath.Join(dir, ".quilzo"))
	if err != nil {
		t.Fatal(err)
	}
	return r, dir, s
}

// menuHours is a question on the pages of earlyShop that nobody answered.
const menuHours = "[[when this menu is served]]"

// saysAll is every page of a version and all that is sold, as words.
func saysAll(t *testing.T, s *store.Store, commit string) string {
	t.Helper()
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	said, _ := goodsAt(t, s, commit)
	return string(b) + said
}

// goodsAt is what is sold in a version, as words and as it is.
func goodsAt(t *testing.T, s *store.Store, commit string) (string, []goods.Product) {
	t.Helper()
	c, err := s.GetCommit(cmp.Or(s.GetRef(commit), commit))
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := collection.List(s, c.Tree, goods.Collection, collection.Query{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(recs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), goods.In(recs)
}

// Whoever puts an unfinished web app before visitors, and however, loses none
// of it: the pages they work on keep every question and what is sold, and
// visitors see neither a bracket nor an empty line.
func TestPuttingItOnlineEarlyLosesNothing(t *testing.T) {
	ways := map[string]func(t *testing.T, r *oneDeskRun, root, templates string, s *store.Store){
		"the button": func(t *testing.T, r *oneDeskRun, _, _ string, _ *store.Store) {
			if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
				t.Fatalf("%d %.400s", code, said)
			}
		},
		"the command line": func(t *testing.T, r *oneDeskRun, root, templates string, _ *store.Store) {
			r.end(t)
			if err := publishAs(root, nil, theOwner(t, root), publishFlags{tplDir: templates}); err != nil {
				t.Fatal(err)
			}
		},
		"Claude": func(t *testing.T, r *oneDeskRun, root, templates string, s *store.Store) {
			r.end(t)
			if said, err := callTool(t, buildMCP(root, s, theOwner(t, root), templates), "quilzo_publish", "publish", nil); err != nil {
				t.Fatal(err, said)
			}
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			r, dir, s := earlyShop(t)
			root := filepath.Join(dir, ".quilzo")
			draft := s.GetRef(site.RefDraft)
			before := saysAll(t, s, draft)
			if !strings.Contains(before, menuHours) || !strings.Contains(before, "Plum cake") {
				t.Fatalf("it does not begin as it should: %.300s", before)
			}
			way(t, r, root, filepath.Join(dir, "templates"), s)
			if got := s.GetRef(site.RefDraft); got != draft {
				t.Errorf("their own pages are another version now: %.400s", saysAll(t, s, got))
			}
			live := s.GetRef(site.RefLive)
			theirs := saysAll(t, s, live)
			if live == "" || strings.Contains(theirs, "[[") || !strings.Contains(theirs, "Plum cake") || strings.Contains(theirs, `"cells":["",""]`) {
				t.Errorf("visitors get %.600s", theirs)
			}
			if site.MadeFrom(s, live) != draft {
				t.Error("what visitors get does not say which pages it was made from")
			}
			if list, err := loadAsItWas(root); err != nil || !slices.ContainsFunc(list, func(w asItWas) bool { return w.Public && w.Commit == draft }) {
				t.Errorf("there is nothing to come back to: %+v %v", list, err)
			}
		})
	}
}

// A command and Claude say what they did, and count as new what is: the pages
// somebody works on have questions that visitors never see, and those are no
// change.
func TestACommandSaysThatItIsKeptAndNotOnline(t *testing.T) {
	r, dir, s := earlyShop(t)
	r.end(t)
	root, templates := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
	me := theOwner(t, root)
	// Somebody at the command line, with the key the press in Settings makes,
	// which is kept among their own files.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := letCommands(root, true, admin.Actor{Name: me.Name, Role: auth.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	says := func(what string, run func() error, want string, never ...string) {
		t.Helper()
		said, err := quietly(t, run)
		if err != nil || !strings.Contains(said, want) {
			t.Errorf("%s says %q, %v", what, said, err)
		}
		for _, no := range append(never, "publish", "draft", "live") {
			if strings.Contains(strings.ToLower(said), no) {
				t.Errorf("%s says %q: %q", what, no, said)
			}
		}
	}
	publish := func() error { return publishAs(root, nil, me, publishFlags{tplDir: templates}) }
	says("quilzo diff", func() error { return cmdDiff(root) }, "nothing was put online yet")
	says("quilzo publish", publish, "Other people see it after you press Put it online in the Quilzo window.")
	says("quilzo publish again", publish, "Nothing is new.")
	says("quilzo diff after it", func() error { return cmdDiff(root) }, "Nothing is new since you kept it last.")
	tool := func(tool, op string) string {
		t.Helper()
		said, err := callTool(t, buildMCP(root, s, me, templates), tool, op, nil)
		if err != nil {
			t.Fatal(err)
		}
		return said
	}
	if said := tool("quilzo_read", "diff"); said != "no differences" {
		t.Errorf("Claude reads of %q", said)
	}
	// What the tools say of themselves is in the same words.
	words := regexp.MustCompile(`(?i)\b(publish(es|ed|ing)?|live)\b`)
	for _, about := range buildMCP(root, s, me, templates).Tools() {
		if said := strings.ReplaceAll(about.Description, "quilzo_publish", ""); words.MatchString(said) {
			t.Errorf("%s says of itself: %s", about.Name, said)
		}
	}

	if err := changePages(root, nil, func(k *pagesKept) { k.Site = "https://my-shop.me.workers.dev" }); err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["index"].(map[string]any)["description"] = "Bread every morning."
	if _, err := site.SaveDraft(s, pages, "a change", "me"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(t, root, "provenance", "set", "index", "--source", "humanEdits", "--author", "me"); err != nil {
		t.Fatal(err)
	}
	says("quilzo diff of a change", func() error { return cmdDiff(root) }, "1 change since you kept it last")
	if said := tool("quilzo_read", "diff"); !strings.Contains(said, "modified index") || strings.Contains(said, "menu") {
		t.Errorf("Claude reads of %q", said)
	}
	if said := tool("quilzo_publish", "publish"); !strings.Contains(said, "after you press Put the change online in the Quilzo window") || strings.Contains(said, "live") {
		t.Errorf("Claude is told %q", said)
	}

	// And back: their own pages go along, questions and all.
	says("quilzo rollback", func() error { return cmdRollback(root, nil) }, "It is the one from before again.")
	if got := saysAll(t, s, site.RefDraft); strings.Contains(got, "Bread every morning.") || !strings.Contains(got, menuHours) {
		t.Errorf("gone back, their pages are %.500s", got)
	}
	if theirs := saysAll(t, s, site.RefLive); strings.Contains(theirs, "Bread every morning.") || strings.Contains(theirs, "[[") {
		t.Errorf("gone back, visitors get %.500s", theirs)
	}
	if _, err := quietly(t, func() error { return cmdRollback(root, []string{"-steps", "9"}) }); err == nil {
		t.Error("it goes back further than there is")
	}
}

// One that was kept before the whole of it was written down has its pages
// alone. Those are the ones with the questions, and not what visitors got.
func TestGoingBackToPagesAloneKeepsTheQuestions(t *testing.T) {
	r, dir, s := earlyShop(t)
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Bread every morning."}}) {
		t.Fatal("it is not kept")
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	if err := os.Remove(asItWasPath(filepath.Join(dir, ".quilzo"))); err != nil {
		t.Fatal(err)
	}
	list := r.toGoBackTo()
	if len(list) == 0 {
		t.Fatal("there is nothing to go back to")
	}
	if code, _, page := r.press("/rollback", list[len(list)-1]); code != http.StatusOK {
		t.Fatalf("back: %d %.300s", code, wordsIn(page))
	}
	if got := saysAll(t, s, site.RefDraft); strings.Contains(got, "Bread every morning.") || !strings.Contains(got, menuHours) {
		t.Errorf("gone back, their pages are %.500s", got)
	}
	if theirs := saysAll(t, s, site.RefLive); strings.Contains(theirs, "[[") {
		t.Errorf("gone back, visitors get %.500s", theirs)
	}
}

// theOwner is the one person of a store.
func theOwner(t *testing.T, root string) *Caller {
	t.Helper()
	pol, err := loadPolicy(root)
	if err != nil || len(pol.Bindings) == 0 {
		t.Fatal(pol, err)
	}
	return asAdmin(pol.Bindings[0].Principal)
}

// What goes online by itself takes nothing away either, and what was before
// visitors comes back with its questions.
func TestGoingOnlineByItselfAndBackKeepTheQuestions(t *testing.T) {
	r, dir, s := earlyShop(t)
	root := filepath.Join(dir, ".quilzo")
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	first := s.GetRef(site.RefDraft)
	r.end(t)

	waits := cloudput.Waits
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 2*time.Second, time.Millisecond
	t.Cleanup(func() { cloudput.Waits = waits })
	keysIn(t, filepath.Join(t.TempDir(), "k"))
	quickly(t)
	o, err := newPagesOnline(root, filepath.Join(dir, "templates"))
	if err != nil {
		t.Fatal(err)
	}
	sky := pretend.New(t)
	sky.Key = strings.Repeat("k", 40)
	o.keep.HTTP = &http.Client{Transport: sky}
	through(t, sky)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	goes(t, o, "my-shop", by)
	if run := over(t, o); run.Problem != "" {
		t.Fatal(run.Problem)
	}

	// Another price, kept by a command: nobody pressed for it in the window.
	templates := filepath.Join(dir, "templates")
	_, sold := goodsAt(t, s, site.RefDraft)
	tree, err := draftTree(s)
	if err != nil {
		t.Fatal(err)
	}
	dearer := sold[0]
	dearer.Price = 600
	if tree, _, err = collection.PutMany(s, tree, goods.Collection, []collection.Record{dearer.Record()}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := commitTreeNoLock(s, tree, "another price", "me"); err != nil {
		t.Fatal(err)
	}
	second := s.GetRef(site.RefDraft)
	if err := publishAs(root, nil, theOwner(t, root), publishFlags{tplDir: templates}); err != nil {
		t.Fatal(err)
	}
	o.goOnAfter(by)
	if n := isNow(t, o); n.Run != nil || isSaying(t, sky, "£6.00") || !n.Changed {
		t.Errorf("a command sent it: %+v", n)
	}
	// Then they press, and the line is cut before it gets there.
	sky.Cut = noLine
	if _, err := o.published(by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem == "" {
		t.Errorf("with no line: %+v", run)
	}
	sky.Cut = nil
	o.goOnAfter(by)
	if run := over(t, o); run.Problem != "" || !isSaying(t, sky, "£6.00") || isSaying(t, sky, "[[") {
		t.Errorf("by itself: %+v", run)
	}
	if got := s.GetRef(site.RefDraft); got != second || !strings.Contains(saysAll(t, s, got), menuHours) {
		t.Error("going online by itself took something out of their own pages")
	}

	// Back to the first one: it is the pages with their questions that are
	// worked on, and not what visitors saw of them.
	again := insideStudio(t, dir)
	list := again.toGoBackTo()
	if len(list) != 1 {
		t.Fatalf("there are %d to go back to", len(list))
	}
	form := list[0]
	if code, _, page := again.press("/rollback", form); code != http.StatusOK {
		t.Fatalf("back: %d %.300s", code, wordsIn(page))
	}
	got := saysAll(t, s, site.RefDraft)
	if strings.Contains(got, `"price":600`) || got != saysAll(t, s, first) {
		t.Errorf("gone back, their pages are %.500s", got)
	}
	if theirs := saysAll(t, s, site.RefLive); strings.Contains(theirs, "[[") {
		t.Errorf("gone back, visitors get %.500s", theirs)
	}
}

// What somebody changed is there to look at on this computer at once, with
// nothing kept and nothing online.
func TestAChangeIsSeenOnThisComputerAtOnce(t *testing.T) {
	r, _, s := earlyShop(t)
	visitor := newTab(t, r.ready.Site)
	code, _, menu := visitor.get("/menu")
	if code != http.StatusOK || !strings.Contains(menu, "Plum cake") || strings.Contains(menu, "[[") || s.GetRef(site.RefLive) != "" {
		t.Errorf("before anything was put online: %d %.400s", code, wordsIn(menu))
	}
	(&sellingDesk{oneDeskRun: r}).sets("Plum cake", "price", "£5")
	r.press("/found/do", url.Values{"phone": {"+44 113 496 0000"}})
	// So does a browser that stays on one connection.
	_, _, menu = visitor.get("/menu")
	_, _, contact := visitor.get("/contact")
	if !strings.Contains(menu, ">£5.00<") || !strings.Contains(contact, "+44 113 496 0000") {
		t.Fatalf("a price and a telephone number were written, and it says %.400s and %.400s", wordsIn(menu), wordsIn(contact))
	}
}
