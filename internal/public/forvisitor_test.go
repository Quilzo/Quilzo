// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// unwritable makes a folder, and all in it, one nothing can be added to, as
// a full disk does, until the test ends.
func unwritable(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder nobody may write to is not one here")
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
			_ = os.Chmod(path, 0o500)
		}
		return nil
	})
}

// Whatever a page says of an error goes through forVisitor, so that none of
// them says where on the owner's computer something is.
func TestEveryErrorAPageSaysIsForVisitors(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		for n, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, "err.Error()") &&
				(strings.Contains(line, "http.Error(") || strings.Contains(line, "refuse(") || strings.Contains(line, "Result(w")) {
				t.Errorf("%s:%d says an error as it is: use forVisitor", name, n+1)
			}
		}
	}
}

// A visitor whose words could not be kept is told so, and not where on the
// owner's computer the site is.
func TestAVisitorIsNotToldWhereTheSiteIsKept(t *testing.T) {
	quiet := func(t *testing.T, w *httptest.ResponseRecorder, dir string) {
		t.Helper()
		body := w.Body.String()
		if w.Code < 400 || !strings.Contains(body, "could not be kept just now") {
			t.Errorf("answered %d without saying it was not kept: %s", w.Code, body)
		}
		if strings.Contains(body, filepath.Dir(dir)) {
			t.Errorf("the visitor was told where the site is kept: %s", body)
		}
	}

	t.Run("a conversation", func(t *testing.T) {
		st, store, _ := handoffSite(t)
		loc := start(t, st, "hello")
		unwritable(t, store.Dir)
		quiet(t, send(st, http.MethodPost, "/ask/help/handoff", url.Values{"q": {"x"}, "message": {"y"}}), store.Dir)
		// Appending needs the file itself.
		_ = filepath.WalkDir(store.Dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				_ = os.Chmod(path, 0o400)
			}
			return nil
		})
		quiet(t, send(st, http.MethodPost, loc, url.Values{"message": {"more"}}), store.Dir)
	})
	t.Run("a name", func(t *testing.T) {
		st, store := memberSite(t, "open")
		ada := &visitor{t: t, st: st, site: "same-origin"}
		signUp(t, ada, newDevice(t), "Ada", "")
		unwritable(t, store.Dir)
		quiet(t, ada.form("/account/name", url.Values{"name": {"Grace"}}), store.Dir)
	})
	t.Run("a post", func(t *testing.T) {
		st, _, posts := boardSite(t, "post")
		ada := &visitor{t: t, st: st, site: "same-origin"}
		signUp(t, ada, newDevice(t), "Ada", "")
		unwritable(t, posts.Dir)
		quiet(t, say(ada, "index", "hello"), posts.Dir)
	})
	t.Run("a record", func(t *testing.T) {
		st, store := memberDataSite(t)
		ada := &visitor{t: t, st: st, site: "same-origin"}
		signUp(t, ada, newDevice(t), "Ada", "")
		page := ada.do(http.MethodGet, "/my/claims", nil, "").Body.String()
		one, _, _ := strings.Cut(sendFrom(t, ada, page, "/my/claims", url.Values{"subject": {"rain"}, "details": {"a wet cellar"}}).Header().Get("Location"), "?")
		unwritable(t, store.Dir)
		quiet(t, sendFrom(t, ada, page, "/my/claims", url.Values{"subject": {"rain"}}), store.Dir)
		// A change that was not kept is in the form, and what is kept is
		// shown as it is.
		w := sendFrom(t, ada, ada.do(http.MethodGet, one, nil, "").Body.String(), one, url.Values{"details": {"a dry attic"}})
		quiet(t, w, store.Dir)
		if kept := "<dd>a wet cellar</dd>"; !strings.Contains(w.Body.String(), kept) || strings.Count(w.Body.String(), "a dry attic") != 1 {
			t.Errorf("a change that was not kept is shown as if it was:\n%s", w.Body)
		}
	})
	t.Run("an app", func(t *testing.T) {
		_, store, ana, _, _ := appSite(t, nil)
		unwritable(t, store.Dir)
		quiet(t, ana.form("/app/tasks", fromPlan(url.Values{"what": {"paint"}, "status": {"To do"}})), store.Dir)
	})
}

// A disk that is full costs somebody joining nothing they have: not their
// invitation, and not the recovery codes they wrote down.
func TestAFullDiskCostsNobodyTheirInvitationOrTheirCodes(t *testing.T) {
	st, store := memberSite(t, "invite")
	code, _, err := store.NewInvite("staff", "")
	if err != nil {
		t.Fatal(err)
	}
	full := func() func() {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("a folder nobody may write to is not one here")
		}
		_ = os.Chmod(store.Dir, 0o500)
		open := func() { _ = os.Chmod(store.Dir, 0o700) }
		t.Cleanup(open)
		return open
	}
	ada, laptop := &visitor{t: t, st: st, site: "same-origin"}, newDevice(t)
	open := full()
	if w, out := signUp(t, ada, laptop, "Ada", code); w.Code < 400 || ada.cookie != "" {
		t.Fatalf("an account was made with the disk full: %d %v", w.Code, out)
	}
	open()
	w, out := signUp(t, ada, laptop, "Ada", code)
	if w.Code != http.StatusOK {
		t.Fatalf("the invitation after that: %d %v", w.Code, out)
	}
	old, _ := out["codes"].([]any)

	open = full()
	page := ada.form("/account/codes", nil).Body.String()
	open()
	if !strings.Contains(page, "The codes you have still work") {
		t.Errorf("the page does not say her codes still work: %s", page)
	}
	if w := ada.form("/account/recover", url.Values{"code": {fmt.Sprint(old[0])}}); w.Code != http.StatusSeeOther {
		t.Errorf("a code she wrote down after that: %d", w.Code)
	}
}
