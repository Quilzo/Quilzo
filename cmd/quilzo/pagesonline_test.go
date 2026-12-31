// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	key, was := filepath.Join(t.TempDir(), "k", "cloudflare.key"), cloudKeyFile
	waits := cloudput.Waits
	cloudKeyFile = func() (string, error) { return key, nil }
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 2*time.Second, time.Millisecond
	t.Cleanup(func() { cloudKeyFile, cloudput.Waits = was, waits })
	o, err := newPagesOnline(root, tpl)
	if err != nil {
		t.Fatal(err)
	}
	sky := pretend.New(t)
	sky.Key = strings.Repeat("k", 40)
	o.keep.HTTP = &http.Client{Transport: sky}
	return o, sky, root
}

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
	if err != nil || look.Seen == "" || len(look.Pages) < 10 || len(look.Left) == 0 || len(look.Stops) > 0 {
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
	for i := range 12 {
		sky.LostBefore[sky.Calls+1+i] = true
	}
	look, _ = o.look()
	if err := o.put("", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem == "" || !strings.Contains(page(), "Second words") {
		t.Errorf("with the line cut: %+v", run)
	}
	clear(sky.LostBefore)
	if err := o.put("another-name", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" || !strings.Contains(page(), "Third words") || len(sky.Scripts) != 1 {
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
	if n := state(); n.Auto || !n.Changed || !n.Earlier[2].Live {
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
