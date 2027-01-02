// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
)

// onDesk is a store with a published shop in it, and a Cloudflare that is not
// one behind the buttons of its Put it online.
func onDesk(t *testing.T) (*pagesOnline, *pretend.Cloudflare, string) {
	t.Helper()
	root, tpl := storeFolder(t)+"/st", t.TempDir()+"/tpl"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"-templates", tpl}); err != nil {
		t.Fatal(err)
	}
	waits := cloudput.Waits
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 2*time.Second, time.Millisecond
	t.Cleanup(func() { cloudput.Waits = waits })
	keysIn(t, filepath.Join(t.TempDir(), "k"))
	quickly(t)
	o, err := newPagesOnline(root, tpl)
	if err != nil {
		t.Fatal(err)
	}
	sky := pretend.New(t)
	sky.Key = strings.Repeat("k", 40)
	o.keep.HTTP = &http.Client{Transport: sky}
	through(t, sky)
	return o, sky, root
}

// noLine is that nothing gets anywhere.
func noLine(*http.Request) pretend.When { return pretend.Before }

// homeIs has the first page say something, and publishes it.
func homeIs(t *testing.T, root, says string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "home.json")
	b, err := json.Marshal(map[string]any{"title": says, "sections": []any{map[string]any{"prose": map[string]any{"body": says}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(t, root, "add", "index="+file, "-m", "x"); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
}

// over waits for what a press began.
func over(t *testing.T, o *pagesOnline) admin.PagesRun {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		n, err := o.now()
		if err != nil {
			t.Fatal(err)
		}
		if n.Run != nil && n.Run.Over {
			o.seen()
			return *n.Run
		}
	}
	t.Fatal("it never ends")
	return admin.PagesRun{}
}

func TestAWebAppGoesOnlineChangesGoesBackAndComesDown(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	state := func() admin.PagesNow {
		t.Helper()
		n, err := o.now()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := state(); n.Connected || n.Site != "" || n.Name == "" || !strings.HasPrefix(n.TokenLink, "https://dash.cloudflare.com/") {
		t.Errorf("before anything: %+v", n)
	}
	look, err := o.look()
	if err != nil || look.Seen == "" || len(look.Pages) < 10 || len(look.Stops) > 0 {
		t.Fatalf("what would go: %+v %v", look, err)
	}
	// Not connected: the press says so, and nothing goes.
	if err := o.put("my-shop", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); !strings.Contains(run.Problem, "not connected") || len(sky.Scripts) > 0 {
		t.Errorf("with no key: %+v", run)
	}
	if err := o.token(t.Context(), "words that are no key", by); err == nil {
		t.Error("words were taken for a key")
	}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	if n := state(); !n.Connected || n.Account != "My account" || n.Again != "" {
		t.Errorf("connected: %+v", n)
	}
	for _, name := range []string{"", "My Shop", "a.b", strings.Repeat("x", 41)} {
		if o.put(name, look.Seen, by) == nil {
			t.Errorf("%q is a name", name)
		}
	}
	if o.put("my-shop", "what was there yesterday", by) == nil {
		t.Error("something went that nobody looked at")
	}

	if err := o.put("my-shop", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || run.Done != "It is online" {
		t.Fatalf("the first time: %+v", run)
	}
	n := state()
	if !strings.HasPrefix(n.Site, "https://my-shop.") || n.Changed || !n.Auto || len(n.Earlier) != 1 || !n.Earlier[0].Live {
		t.Errorf("online: %+v", n)
	}
	page := func() string {
		s := sky.Scripts["my-shop"]
		return string(sky.Files[s.Versions[s.Live]["/index.html"]])
	}
	first := page()
	if !strings.Contains(first, n.Site) || strings.Contains(first, "before-it-is-online") {
		t.Error("the pages do not say their own address")
	}

	// A change is seen, and goes by itself with the publishing.
	sent := sky.Sent
	change := func(title string) {
		t.Helper()
		homeIs(t, root, title)
	}
	change("Second words")
	if n := state(); !n.Changed {
		t.Error("nobody sees that something was published since")
	}
	if what, err := o.published(by); err != nil || what != admin.ItGoes {
		t.Fatal(what, err)
	}
	if run := over(t, o); run.Done != "The changes are online" {
		t.Errorf("a change: %+v", run)
	}
	if !strings.Contains(page(), "Second words") || sky.Sent-sent > 12 {
		t.Errorf("the change is not there, or %d files went for one page", sky.Sent-sent)
	}
	if what, err := o.published(by); err != nil || what != admin.ItIsThere || state().Run != nil {
		t.Error("the same thing went twice")
	}

	// A line that is cut leaves what was there, and the next press mends it.
	change("Third words")
	sky.Cut = noLine
	look, _ = o.look()
	if err := o.put("", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem == "" || !strings.Contains(page(), "Second words") {
		t.Errorf("with the line cut: %+v", run)
	}
	sky.Cut = nil
	if err := o.put("another-name", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || !strings.Contains(page(), "Third words") || len(sky.Scripts) != 2 {
		t.Errorf("after it: %+v", run)
	}

	// Back to the first, which then stays until somebody sends another.
	n = state()
	if len(n.Earlier) != 3 {
		t.Fatalf("%d earlier ones", len(n.Earlier))
	}
	if err := o.back(n.Earlier[2].Build, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || page() != first {
		t.Errorf("back: %+v", run)
	}
	if n := state(); n.Auto || !n.Changed || !n.Back || !n.Earlier[2].Live {
		t.Errorf("after going back: auto %v, changed %v", n.Auto, n.Changed)
	}

	if err := o.down(by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || len(sky.Scripts) != 0 {
		t.Errorf("down: %+v", run)
	}
	if n := state(); n.Site != "" || n.Name != "my-shop" || len(n.Earlier) != 0 {
		t.Errorf("after it is down: %+v", n)
	}
	if err := o.disconnect(t.Context(), by); err != nil {
		t.Error(err)
	}
	if n := state(); n.Connected {
		t.Error("still connected")
	}
	if at, _ := cloudKeyFile(); strings.HasPrefix(at, root) {
		t.Error("the key is kept with the web app")
	}

	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range events {
		seen[e.Action]++
		for _, v := range e.Detail {
			if strings.Contains(v, sky.Key) {
				t.Errorf("%s has the key in the record", e.Action)
			}
		}
	}
	for _, a := range []string{"cloudflare.connected", "pages.online", "pages.back", "pages.down", "cloudflare.disconnected"} {
		if seen[a] == 0 {
			t.Errorf("no record of %s: %v", a, seen)
		}
	}
}

// A program of that name that is somebody else's is never written over, and
// what has to be mended does not go.
func TestWhatIsNotOursAndWhatIsSecretStays(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	sky.Scripts["theirs"] = &pretend.Script{Tags: []string{"other"}}
	look, err := o.look()
	if err != nil {
		t.Fatal(err)
	}
	if err := o.put("theirs", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem == "" || len(sky.Scripts["theirs"].Versions) > 0 {
		t.Errorf("somebody else's: %+v", run)
	}
	if n, _ := o.now(); n.Site != "" {
		t.Errorf("it says it is online at %s", n.Site)
	}
	homeIs(t, root, "the key is AKIAIOSFODNN7EXAMPLQ")
	look, err = o.look()
	if err != nil || len(look.Stops) == 0 {
		t.Fatalf("a key on a page: %+v %v", look.Stops, err)
	}
	if o.put("my-shop", look.Seen, by) == nil {
		t.Error("a key went online")
	}
}

// online is a web app that is online, connected and all.
func isOnline(t *testing.T) (o *pagesOnline, sky *pretend.Cloudflare, root string, by admin.Actor) {
	t.Helper()
	o, sky, root = onDesk(t)
	by = admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	goes(t, o, "my-shop", by)
	if run := over(t, o); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	return o, sky, root, by
}

func goes(t *testing.T, o *pagesOnline, name string, by admin.Actor) {
	t.Helper()
	look, err := o.look()
	if err != nil {
		t.Fatal(err)
	}
	if err := o.put(name, look.Seen, by); err != nil {
		t.Fatal(err)
	}
}

func isNow(t *testing.T, o *pagesOnline) admin.PagesNow {
	t.Helper()
	n, err := o.now()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// until waits for the work to come to a step.
func until(t *testing.T, o *pagesOnline, doing string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if n := isNow(t, o); n.Run != nil && n.Run.Doing == doing {
			return
		}
	}
	t.Fatalf("it never comes to %q", doing)
}

func isSaying(t *testing.T, sky *pretend.Cloudflare, words string) bool {
	t.Helper()
	return sky.Says("my-shop", words)
}

// The power goes, or the window is closed, while the pages are becoming
// public. The next time it is known here that they may be there, and they can
// be finished or taken down, under the name they have.
func TestWhatWasCutOffIsKnownTheNextTime(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	again := func() *pagesOnline {
		t.Helper()
		n, err := newPagesOnline(root, o.templates)
		if err != nil {
			t.Fatal(err)
		}
		n.keep.HTTP = o.keep.HTTP
		return n
	}
	// Another program looks at the same folder at the very moment Cloudflare
	// has the pages: that is what is left of a program that was ended there.
	var left []byte
	sky.Meanwhile = func(r *http.Request) int {
		if r.Method == http.MethodPut {
			left, _ = os.ReadFile(pagesPath(root))
		}
		return 0
	}
	goes(t, o, "my-shop", by)
	if run := over(t, o); run.Problem != "" || len(left) == 0 {
		t.Fatal(run, len(left))
	}
	sky.Meanwhile = nil
	if err := os.WriteFile(pagesPath(root), left, 0o600); err != nil {
		t.Fatal(err)
	}
	p := again()
	n := isNow(t, p)
	if !strings.HasPrefix(n.Site, "https://my-shop.") || !n.Unsure {
		t.Fatalf("nobody knows of it: %+v", n)
	}
	if what, err := p.published(by); err != nil || what != admin.ItWaits {
		t.Errorf("published over what is not known: %s %v", what, err)
	}
	goes(t, p, "another-name", by)
	if run := over(t, p); run.Done != "It is online" || len(sky.Scripts) != 2 {
		t.Errorf("finished: %+v, %d there", run, len(sky.Scripts))
	}
	if n := isNow(t, p); n.Unsure || n.Changed || len(n.Earlier) != 1 {
		t.Errorf("after it is finished: %+v", n)
	}
	if err := os.WriteFile(pagesPath(root), left, 0o600); err != nil {
		t.Fatal(err)
	}
	if p = again(); p.down(by) != nil {
		t.Fatal("it cannot be taken down")
	}
	if run := over(t, p); run.Problem != "" || len(sky.Scripts) != 0 || isNow(t, p).Site != "" {
		t.Errorf("taken down: %+v", run)
	}
}

// Somebody may be let into an account and not be allowed to make anything
// there. They are told that, and the record says at which step.
func TestAnAccountThatAllowsNothingNewIsSaid(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	homeIs(t, root, "First words")
	sky.Editor = true
	goes(t, o, "my-shop", by)
	if run := over(t, o); !strings.Contains(run.Problem, "does not allow this") || strings.Contains(run.Problem, "connect it again") {
		t.Errorf("not allowed: %q", run.Problem)
	}
	if n := isNow(t, o); n.Site != "" || n.Unsure || len(sky.Scripts) != 0 {
		t.Errorf("something is there: %+v", n)
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if why := evs[len(evs)-1].Detail["reason"]; !strings.Contains(why, "/workers/scripts/my-shop") || !strings.Contains(why, ": 403, code 0. No access to the specified resource.") {
		t.Errorf("the record says %q", why)
	}
	// What is there already may be changed, and not taken away.
	sky.Editor = false
	goes(t, o, "my-shop", by)
	over(t, o)
	sky.Editor = true
	homeIs(t, root, "Second words")
	goes(t, o, "", by)
	if run := over(t, o); run.Problem != "" {
		t.Errorf("a change: %q", run.Problem)
	}
	if err := o.down(by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); !strings.Contains(run.Problem, "does not allow this") || isNow(t, o).Site == "" {
		t.Errorf("taken down by somebody who may not: %+v", run)
	}
	// A key that ended is another thing: there, to connect again does help, and
	// that is what the screen then offers.
	sky.Editor, sky.Key = false, "another-key"
	goes(t, o, "", by)
	n := isNow(t, o)
	for end := time.Now().Add(20 * time.Second); n.Again == "" && time.Now().Before(end); n = isNow(t, o) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(n.Again, "connect again") || n.Run != nil || n.Site == "" || n.Unsure {
		t.Errorf("an ended key: %+v", n)
	}
}

// Whatever Cloudflare refuses did not happen, and is not left as a doubt.
func TestARefusalLeavesNoDoubt(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	refuse := func(method, end string, status int) {
		sky.Meanwhile = func(r *http.Request) int {
			if r.Method == method && strings.HasSuffix(r.URL.Path, end) {
				return status
			}
			return 0
		}
	}
	refuse(http.MethodPut, "/my-shop", 400)
	goes(t, o, "my-shop", by)
	if run := over(t, o); run.Problem == "" {
		t.Error("a refusal is a success")
	}
	if n := isNow(t, o); n.Site != "" || n.Unsure {
		t.Errorf("refused the first time: %+v", n)
	}
	sky.Meanwhile = nil
	goes(t, o, "my-shop", by)
	over(t, o)
	homeIs(t, root, "Second words")
	refuse(http.MethodPut, "/my-shop", 403)
	goes(t, o, "", by)
	if run := over(t, o); !strings.Contains(run.Problem, "Or disconnect Cloudflare below") {
		t.Errorf("not allowed: %+v", run)
	}
	if n := isNow(t, o); n.Site == "" || n.Unsure || !n.Changed {
		t.Errorf("refused at a change: %+v", n)
	}
	// The address does not open: it is there, and not to be seen. A press
	// finishes it.
	refuse(http.MethodPost, "/my-shop/subdomain", 500)
	goes(t, o, "", by)
	if run := over(t, o); !strings.Contains(run.Problem, "their address was not opened") {
		t.Errorf("the address does not open: %+v", run)
	}
	if n := isNow(t, o); !n.Unsure {
		t.Errorf("an address that is shut is taken for open: %+v", n)
	}
	// And while Cloudflare is out of order, nobody knows.
	refuse(http.MethodPut, "/my-shop", 502)
	goes(t, o, "", by)
	if run := over(t, o); !strings.Contains(run.Problem, "busy or being mended") {
		t.Errorf("Cloudflare out of order: %+v", run)
	}
	if n := isNow(t, o); !n.Unsure {
		t.Error("a doubt is forgotten")
	}
	sky.Meanwhile = nil
	goes(t, o, "", by)
	if run := over(t, o); run.Problem != "" || !isSaying(t, sky, "Second words") || isNow(t, o).Unsure {
		t.Errorf("finished: %+v", run)
	}
}

// Stop does not say that nothing happened when it did.
func TestStopSaysWhatIsTrue(t *testing.T) {
	o, sky, root, by := isOnline(t)
	cloudput.Waits.Look = 20 * time.Second
	stopAt := func(method, end string) {
		sky.Meanwhile = func(r *http.Request) int {
			if r.Method == method && strings.HasSuffix(r.URL.Path, end) {
				o.halt()
			}
			return 0
		}
	}
	homeIs(t, root, "Second words")
	stopAt(http.MethodPost, "/assets-upload-session")
	goes(t, o, "", by)
	if run := over(t, o); !strings.Contains(run.Problem, "What was online before is online still") || isSaying(t, sky, "Second words") {
		t.Errorf("stopped before: %+v", run)
	}
	stopAt(http.MethodPut, "/my-shop")
	goes(t, o, "", by)
	if run := over(t, o); !strings.Contains(run.Problem, "halfway") || !isNow(t, o).Unsure {
		t.Errorf("stopped halfway: %+v", run)
	}
	sky.Meanwhile = nil
	// While it looks whether it is there, it is.
	sky.Slow = true
	goes(t, o, "", by)
	until(t, o, cloudput.PagesLooking)
	o.halt()
	if run := over(t, o); run.Problem != "" || run.Done != "The changes are online" || !strings.Contains(run.Note, "To undo it") {
		t.Errorf("stopped while it looks: %+v", run)
	}
	sky.Slow = false
	if n := isNow(t, o); n.Unsure || n.Changed || !isSaying(t, sky, "Second words") {
		t.Errorf("after it: %+v", n)
	}
	stopAt(http.MethodPost, "/my-shop/subdomain")
	if err := o.down(by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); !strings.Contains(run.Problem, "halfway") || !isNow(t, o).Unsure {
		t.Errorf("stopped while it is taken down: %+v", run)
	}
	if sky.Scripts["my-shop"].Open {
		t.Error("the rehearsal is not what it says")
	}
	stopAt(http.MethodPost, "/my-shop/deployments")
	if err := o.back(isNow(t, o).Earlier[1].Build, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); !strings.Contains(run.Problem, "halfway") || !isNow(t, o).Unsure {
		t.Errorf("stopped while it goes back: %+v", run)
	}
	sky.Meanwhile = nil
	if err := o.back(isNow(t, o).Earlier[1].Build, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || isNow(t, o).Unsure || !sky.Scripts["my-shop"].Open || isSaying(t, sky, "Second words") {
		t.Errorf("gone back after all: %+v", run)
	}
}

// What is published while another is on its way goes after it, and what came
// of the first is not said of the second.
func TestTwoPublishingsInARow(t *testing.T) {
	o, sky, root, by := isOnline(t)
	first := true
	sky.Meanwhile = func(r *http.Request) int {
		if first && r.Method == http.MethodPut {
			first = false
			homeIs(t, root, "Third words")
			if what, err := o.published(by); err != nil || what != admin.ItGoes {
				t.Error(what, err)
			}
		}
		return 0
	}
	homeIs(t, root, "Second words")
	if what, err := o.published(by); err != nil || what != admin.ItGoes {
		t.Fatal(what, err)
	}
	for end := time.Now().Add(20 * time.Second); !isSaying(t, sky, "Third words"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the second never goes")
		}
	}
	for n := isNow(t, o); n.Run != nil && !n.Run.Over; n = isNow(t, o) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := isNow(t, o); n.Changed || n.Run == nil || n.Run.Done == "" {
		t.Errorf("after both: %+v %+v", n, n.Run)
	}
	homeIs(t, root, "Write to sita@somewhere.org")
	if what, err := o.published(by); err != nil || what != admin.ItWaits {
		t.Errorf("an address nobody was shown: %s %v", what, err)
	}
	if n := isNow(t, o); n.Run != nil || !n.Changed {
		t.Errorf("what waits is said to be online: %+v", n)
	}
	goes(t, o, "", by)
	over(t, o)
	homeIs(t, root, "Write to sunil@somewhere.org or sita@somewhere.org")
	if what, err := o.published(by); err != nil || what != admin.ItWaits {
		t.Errorf("a second person's address went by itself: %s %v", what, err)
	}
}

// A setting changed while one is on its way stays changed when that ends.
func TestAnotherWebAppBegunMeanwhileStaysHere(t *testing.T) {
	o, sky, root, by := isOnline(t)
	sky.Meanwhile = func(r *http.Request) int {
		if r.Method == http.MethodPut {
			if err := o.auto(false, by); err != nil {
				t.Error(err)
			}
		}
		return 0
	}
	homeIs(t, root, "Second words")
	if what, _ := o.published(by); what != admin.ItGoes {
		t.Fatal(what)
	}
	over(t, o)
	if n := isNow(t, o); n.Auto {
		t.Error("the end of the one before put it back")
	}
	homeIs(t, root, "Another web app")
	if what, _ := o.published(by); what != admin.ItWaits || isSaying(t, sky, "Another web app") {
		t.Errorf("another web app: %s", what)
	}
}

// A copy from before it was online, on a new computer: the pages there are
// this person's own, and they can say so. Nobody else's are ever offered.
func TestAnOlderCopyMayHaveItsOwnBack(t *testing.T) {
	o, sky, root, by := isOnline(t)
	if err := os.Remove(pagesPath(root)); err != nil {
		t.Fatal(err)
	}
	goes(t, o, "my-shop", by)
	if run := over(t, o); !strings.Contains(run.Problem, "put there with Quilzo before") {
		t.Errorf("its own: %+v", run)
	}
	if n := isNow(t, o); n.Other != "my-shop" || n.Site != "" {
		t.Errorf("it is not asked: %+v", n)
	}
	homeIs(t, root, "Words of the copy")
	look, err := o.look()
	if err != nil {
		t.Fatal(err)
	}
	if err := o.mine(look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || !isSaying(t, sky, "Words of the copy") || len(sky.Scripts) != 2 {
		t.Errorf("taken over: %+v", run)
	}
	if o.mine(look.Seen, by) == nil || isNow(t, o).Other != "" {
		t.Error("it is still asked")
	}
	sky.Scripts["theirs"] = &pretend.Script{Tags: []string{"quilzo", "quilzo-app-<b>"}}
	if err := changePages(root, nil, func(k *pagesKept) { *k = pagesKept{Auto: true} }); err != nil {
		t.Fatal(err)
	}
	goes(t, o, "theirs", by)
	if run := over(t, o); !strings.Contains(run.Problem, "Choose another name") || isNow(t, o).Other != "" {
		t.Errorf("somebody else's is offered: %+v", run)
	}
}

// What is said when there is no line is for a person, and what belongs to
// another account is said to.
func TestWhatIsSaidIsPlain(t *testing.T) {
	o, sky, root, by := isOnline(t)
	homeIs(t, root, "Second words")
	sky.Cut = noLine
	goes(t, o, "", by)
	if run := over(t, o); run.Problem != "Cloudflare was not reached. Look whether this computer is online, and try again." {
		t.Errorf("no line: %q", run.Problem)
	}
	sky.Cut = nil
	if err := changePages(root, nil, func(k *pagesKept) { k.Account = strings.Repeat("9", 32) }); err != nil {
		t.Fatal(err)
	}
	n := isNow(t, o)
	if !n.Pasted {
		t.Error("nobody is told that the key goes on working")
	}
	if err := o.back(n.Earlier[0].Build, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); !strings.Contains(run.Problem, "at another Cloudflare account") {
		t.Errorf("back with another account: %q", run.Problem)
	}
	// Nothing can be made ready, so it is not said that all of it is online.
	if err := os.Rename(o.templates, o.templates+"-gone"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.templates, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if n := isNow(t, o); !n.Changed {
		t.Error("what cannot be looked at is said to be online")
	}
}

// A press where there was no line, or just before the program ended: it goes
// the next time, as the press said it would. Nothing else does.
func TestWhatDidNotGetThereGoesTheNextTime(t *testing.T) {
	o, sky, root, by := isOnline(t)
	var mu sync.Mutex
	var heard []bool
	o.busy = func(on bool) { mu.Lock(); defer mu.Unlock(); heard = append(heard, on) }
	// hears is what the window heard of one piece of work.
	hears := func() []bool {
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			mu.Lock()
			all := slices.Clone(heard)
			if len(all) > 1 || time.Now().After(end) {
				heard = nil
				mu.Unlock()
				return all
			}
			mu.Unlock()
		}
	}
	o.goOnAfter(by)
	if n := isNow(t, o); n.Run != nil && !n.Run.Over {
		t.Error("what is there already goes again")
	}
	homeIs(t, root, "Second words")
	o.goOnAfter(by)
	if n := isNow(t, o); n.Run != nil || isSaying(t, sky, "Second words") {
		t.Error("what a command kept goes online, and nobody pressed for it")
	}
	sky.Cut = noLine
	if what, err := o.published(by); err != nil || what != admin.ItGoes {
		t.Fatalf("the press: %v, %v", what, err)
	}
	if run := over(t, o); run.Problem == "" {
		t.Errorf("with no line: %+v", run)
	}
	hears()
	sky.Cut = nil
	o.goOnAfter(by)
	if run := over(t, o); run.Done != "The changes are online" || !isSaying(t, sky, "Second words") {
		t.Errorf("it did not go: %+v", run)
	}
	if heard := hears(); !slices.Equal(heard, []bool{true, false}) {
		t.Errorf("the window hears %v", heard)
	}
	homeIs(t, root, "Third words")
	kept, err := o.keptLast()
	if err != nil {
		t.Fatal(err)
	}
	if err := changePages(root, nil, func(k *pagesKept) { k.Pressed = kept }); err != nil {
		t.Fatal(err)
	}
	if err := o.auto(false, by); err != nil {
		t.Fatal(err)
	}
	o.goOnAfter(by)
	if err := o.auto(true, by); err != nil {
		t.Fatal(err)
	}
	if err := changePages(root, nil, func(k *pagesKept) { k.Unsure = true }); err != nil {
		t.Fatal(err)
	}
	o.goOnAfter(by)
	if isSaying(t, sky, "Third words") || o.working() {
		t.Error("it goes though somebody wants to send it, or nobody knows what is there")
	}
}
