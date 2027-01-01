// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/site"
)

// What went wrong is one plain sentence, in any alphabet, and a full disk is
// told of by what to do about it.
func TestTheStudioSaysAnErrorAsASentence(t *testing.T) {
	for said, want := range map[string]string{
		"éa is not  here\nnow": "Éa is not here now.",
		"जय: not found":        "जय: not found.",
		"Is it there?":         "Is it there?",
		"":                     "Something went wrong.",
	} {
		if got := plainly(errors.New(said)); got != want {
			t.Errorf("%q is said as %q", said, got)
		}
	}
	got := plainly(&os.PathError{Op: "write", Path: "/home/x/.quilzo/desk.json", Err: syscall.ENOSPC})
	if strings.Contains(got, "desk.json") || !strings.Contains(got, "no room left") {
		t.Errorf("a full disk is said as %q", got)
	}
}

// localhost is two addresses. Both are held, for as long as the studio runs,
// so nobody else on this computer answers at one of them.
func TestTheStudioHoldsBothAddressesOfThisComputer(t *testing.T) {
	probe, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("this computer has one address for itself")
	}
	_ = probe.Close()
	ln, err := deskListen(0)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if other, err := net.Listen("tcp", net.JoinHostPort("::1", port)); err == nil {
		_ = other.Close()
		t.Error("another program can answer at ::1")
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })}
	over := make(chan error, 1)
	go func() { over <- srv.Serve(ln) }()
	for _, at := range []string{"127.0.0.1", "::1"} {
		c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		res, err := c.Get("http://" + net.JoinHostPort(at, port) + "/")
		if err != nil {
			t.Errorf("%s does not answer: %v", at, err)
			continue
		}
		_ = res.Body.Close()
	}
	_ = srv.Close()
	select {
	case err := <-over:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it does not end")
	}
	for _, at := range []string{"127.0.0.1", "::1"} {
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(at, port), time.Second); err == nil {
			_ = c.Close()
			t.Errorf("%s answers after the end", at)
		}
	}

	// Somebody who waits at the remembered port, at the address a browser asks
	// first, is not given the way in.
	squat, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer squat.Close()
	had := portIn(squat)
	moved, err := deskListen(had)
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close()
	if portIn(moved) == had {
		t.Error("it opens where somebody else answers")
	}
}

// aCopyWaits is a store that says "The second", with a copy beside it that
// says "The first" and waits to be opened.
func aCopyWaits(t *testing.T) (root, templates string, says func() string) {
	t.Helper()
	at := t.TempDir()
	root, templates = filepath.Join(at, ".quilzo"), filepath.Join(at, "templates")
	if _, err := deskStore(root, templates); err != nil {
		t.Fatal(err)
	}
	home := func(title string) {
		s, err := open(root)
		if err != nil {
			t.Fatal(err)
		}
		c, err := site.SaveDraft(s, map[string]any{"index": map[string]any{"title": title}}, title, "me")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := site.Publish(s, c); err != nil {
			t.Fatal(err)
		}
	}
	home("The first")
	by := admin.Actor{Name: "me", Role: "admin"}
	c := deskCopyHooks(root, copyHooks(root, templates), nil)
	key, err := c.Key()
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := c.Write(&file, key, by); err != nil {
		t.Fatal(err)
	}
	home("The second")
	if err := c.Restore(&file, key, by); err != nil {
		t.Fatal(err)
	}
	return root, templates, func() string {
		s, err := open(root)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := site.PagesAt(s, s.GetRef(site.RefLive))
		if err != nil {
			t.Fatal(err)
		}
		title, _ := pages["index"].(map[string]any)["title"].(string)
		return title
	}
}

// A start that was cut off while a copy took the place of what was here is
// finished by the next one, from wherever it stopped. What was here is kept,
// and the copy is never set aside in its turn.
func TestAStartThatWasCutOffFinishesOpeningACopy(t *testing.T) {
	for name, cut := range map[string]func(t *testing.T, root, templates string){
		"nothing was moved": func(*testing.T, string, string) {},
		"the store is out of its place": func(t *testing.T, root, _ string) {
			putAt(t, root, filepath.Join(filepath.Dir(root), "before-1", ".quilzo"))
		},
		"the copy's store is in, and its design is not": func(t *testing.T, root, _ string) {
			putAt(t, root, filepath.Join(filepath.Dir(root), "before-1", ".quilzo"))
			putAt(t, filepath.Join(nextFolder(root), "store"), root)
		},
		"all but the last step": func(t *testing.T, root, templates string) {
			putAt(t, root, filepath.Join(filepath.Dir(root), "before-1", ".quilzo"))
			putAt(t, filepath.Join(nextFolder(root), "store"), root)
			putAt(t, templates, filepath.Join(filepath.Dir(root), "before-1", "templates"))
			putAt(t, filepath.Join(nextFolder(root), "templates"), templates)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, templates, says := aCopyWaits(t)
			cut(t, root, templates)
			if why, err := openWaitingCopy(root, templates); why != "" || err != nil {
				t.Fatal(why, err)
			}
			if got := says(); got != "The first" {
				t.Errorf("the copy is opened, and it says %q", got)
			}
			if !fileExists(filepath.Join(templates, "page.html")) {
				t.Error("its design is not there")
			}
			if kept, _ := filepath.Glob(filepath.Join(filepath.Dir(root), "before-*", ".quilzo")); len(kept) != 1 {
				t.Errorf("what was here is kept %d times", len(kept))
			}
			if _, err := os.Stat(nextFolder(root)); !errors.Is(err, os.ErrNotExist) {
				t.Error("the copy still waits")
			}
		})
	}
}

func putAt(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// A copy that cannot take the place of what is here leaves it as it was, and
// the studio opens on it and says so. It is not tried again at each start.
func TestACopyThatCannotBeOpenedLeavesWhatIsHere(t *testing.T) {
	root, templates, says := aCopyWaits(t)
	letGo := heldFolder(t, root)
	why, err := openWaitingCopy(root, templates)
	letGo()
	if err != nil || !strings.Contains(why, "What was here is as it was") {
		t.Fatalf("%q, %v", why, err)
	}
	if got := says(); got != "The second" {
		t.Errorf("what was here says %q", got)
	}
	if kept, _ := filepath.Glob(filepath.Join(filepath.Dir(root), "before-*")); len(kept) != 0 {
		t.Errorf("folders that keep nothing are left: %v", kept)
	}
	if why, err := openWaitingCopy(root, templates); why != "" || err != nil || says() != "The second" {
		t.Errorf("the next start: %q, %v", why, err)
	}
}

// heldFolder has a folder be one that cannot be moved, as it is while another
// program has a file in it open, until the answer is called.
func heldFolder(t *testing.T, dir string) func() {
	t.Helper()
	if runtime.GOOS == "windows" {
		f, err := os.Open(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		return func() { _ = f.Close() }
	}
	if os.Geteuid() == 0 {
		t.Skip("nothing stops an administrator here")
	}
	if err := os.Chmod(filepath.Dir(dir), 0o500); err != nil { // #nosec G302 -- a folder nothing can be moved out of
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(filepath.Dir(dir), 0o700) } // #nosec G302 -- as it was
}

// A button pressed again on a slow computer, or two or three times at once,
// makes one web app, and every answer says that it is made.
func TestAWebAppIsMadeOnceHoweverOftenItIsAskedFor(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	ask := url.Values{"kind": {"restaurant"}, "name": {"Momo [[House]]"}, "say": {""}}
	var wg sync.WaitGroup
	said := make([]string, 4)
	for i := range said {
		wg.Go(func() { _, at, page := r.press("/build", ask); said[i] = at + " " + wordsIn(page) })
	}
	wg.Wait()
	for _, s := range said {
		if !strings.HasPrefix(s, "/build?") || !strings.Contains(s, "Momo [House] is made.") {
			t.Errorf("one of them was told %.300s", s)
		}
	}
	// The same words again, when something was changed since, are a new wish:
	// it asks whether what is here may go.
	r.press("/pages/new", url.Values{"title": {"Our story"}})
	if _, _, page := r.press("/build", ask); !strings.Contains(wordsIn(page), "takes the place of what is here") {
		t.Errorf("what was changed since: %.300s", wordsIn(page))
	}
	r.end(t)
}

// What could not be saved as it started is said on the first screen, once.
func TestWhatWentWrongAtTheStartIsSaidOnce(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.end(t)
	root := filepath.Join(dir, ".quilzo")
	// A folder by the name of the note of the ports: it cannot be written.
	if err := os.Remove(deskFile(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(deskFile(root), "in", "the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	r = insideStudio(t, dir)
	_, _, page := r.get("/build")
	if !strings.Contains(page, `role="alert"`) {
		t.Errorf("nothing is said of it: %.300s", wordsIn(page))
	}
	if _, _, page := r.get("/build"); strings.Contains(page, `role="alert"`) {
		t.Error("it is said again")
	}
	if code, _ := r.publish(nil); code != http.StatusOK {
		t.Errorf("and nothing can be done: %d", code)
	}
	r.end(t)
}

// The window may ask for an address as long as any it has.
func TestALongAddressDoesNotEndTheStudio(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	if said := r.ask(t, `{"open":"/change?page=`+strings.Repeat(`\u0916`, 20_000)+`"}`); said.Open == "" && said.Error == "" {
		t.Error("it does not answer")
	}
	if said := r.ask(t, `{"open":"/build"}`); said.Open == "" {
		t.Errorf("and then it says %+v", said)
	}
	r.end(t)
}
