// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

var (
	dayIn    = regexp.MustCompile(`\b(20[0-9]{2})(-[0-9]{2}-[0-9]{2}T)`)
	secondIn = regexp.MustCompile(`\b1[789][0-9]{8}\b`)
)

// A computer's clock was years ahead for a while, or years behind, as one is
// whose small battery is empty, and then it was put right. What was made
// meanwhile is there, can be changed, published and gone back to, and no
// screen says a word about it that is not true.
func TestTheClockWasWrong(t *testing.T) {
	for _, years := range []int{11, -20} {
		t.Run(strconv.Itoa(years), func(t *testing.T) {
			r, m, root := withAModel(t)
			dir := filepath.Dir(root)
			words := func(w string) {
				r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {w}})
			}
			publish := func(what string) {
				t.Helper()
				if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
					t.Fatalf("%s: %d %.400s", what, code, said)
				}
			}
			r.asksWith(url.Values{"label": {"Order"}, "notice": {"We use it to answer you."}, "field_label": {"Name"}, "field_kind": {"line"}})
			words("The second.")
			publish("the second")
			words("The third, not published.")
			m.will(func(_ int, w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(modelSays("It is good as it is.")))
			})
			_, talk := r.talk("Is my web app good?")
			r.end(t)
			// Ended once; what ends it with the test finds it so.
			over := make(chan error)
			close(over)
			r.ended = over

			shiftClock(t, root, years)

			r = insideStudio(t, dir)
			lead := func() string {
				hero, _ := pagesNow(t, mustStore(t, root))["index"].(map[string]any)["hero"].(map[string]any)
				s, _ := hero["lead"].(string)
				return s
			}
			if got := lead(); got != "The third, not published." {
				t.Fatalf("it opens with %q", got)
			}
			for _, at := range []string{"/", "/change?page=index", "/history", "/review", "/media", "/forms", "/settings", "/assist", "/online"} {
				code, _, page := r.get(at)
				if said := wordsIn(page); code != http.StatusOK || strings.Contains(page, `role="alert"`) || negative.MatchString(said) {
					t.Errorf("%s: %d %.400s", at, code, said)
				}
			}
			if code, _, said := r.press("/change", url.Values{"page": {"index"}, "do": {"undo"}}); code != http.StatusOK || lead() != "The second." {
				t.Errorf("taken back: %d %q %.300s", code, lead(), wordsIn(said))
			}
			words("The fourth.")
			if got := lead(); got != "The fourth." {
				t.Errorf("changed: %q", got)
			}
			publish("the fourth")
			if _, _, page := r.get(talk); !strings.Contains(page, "It is good as it is.") {
				t.Errorf("what was said is gone: %.300s", wordsIn(page))
			}
			if said, _ := r.talk("And now?"); !strings.Contains(said, "It is good as it is.") {
				t.Errorf("asked again: %.300s", said)
			}

			// The one before it, which the list may have under another day.
			went := false
			for _, form := range r.toGoBackTo() {
				if code, _, page := r.press("/rollback", form); code != http.StatusOK || !strings.Contains(wordsIn(page), "Your web app is that one again.") {
					t.Fatalf("%v: %d %.400s", form, code, wordsIn(page))
				}
				went = went || lead() == "The second."
			}
			if !went {
				t.Error("the second is nowhere to go back to")
			}
			r.end(t)
		})
	}
}

var negative = regexp.MustCompile(`-[0-9]+ (second|minute|hour|day|week|month|year)`)

// shiftClock makes everything that is written down of another year.
func shiftClock(t *testing.T, root string, years int) {
	t.Helper()
	by := int64(years) * 365 * 86400
	s := mustStore(t, root)
	heads := map[string]string{}
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		heads[ref] = s.GetRef(ref)
	}
	// The changes themselves, from the first on, each on the one before it.
	moved := map[string]string{}
	var move func(id string) string
	move = func(id string) string {
		if to, ok := moved[id]; ok || id == "" {
			return to
		}
		c, err := s.GetCommit(id)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range c.Parents {
			c.Parents[i] = move(p)
		}
		c.At += by
		to, err := s.PutCommit(c)
		if err != nil {
			t.Fatal(err)
		}
		moved[id] = to
		return to
	}
	for _, id := range heads {
		move(id)
	}
	n := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			// A package is called by what is in it, and is never changed.
			if d != nil && (d.Name() == "objects" || d.Name() == "packages") {
				return filepath.SkipDir
			}
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out := dayIn.ReplaceAllFunc(b, func(m []byte) []byte {
			y, _ := strconv.Atoi(string(m[:4]))
			return append([]byte(strconv.Itoa(y+years)), m[4:]...)
		})
		out = secondIn.ReplaceAllFunc(out, func(m []byte) []byte {
			sec, _ := strconv.ParseInt(string(m), 10, 64)
			return []byte(strconv.FormatInt(sec+by, 10))
		})
		for from, to := range moved {
			out = bytes.ReplaceAll(out, []byte(from), []byte(to))
		}
		if bytes.Equal(out, b) {
			return nil
		}
		n++
		if err := os.WriteFile(path, out, 0o600); err != nil {
			return err
		}
		then := time.Now().AddDate(years, 0, 0)
		return os.Chtimes(path, then, then)
	})
	if err != nil || n < 4 {
		t.Fatalf("%d files were of another year: %v", n, err)
	}
	for ref, id := range heads {
		if got := mustStore(t, root).GetRef(ref); got != moved[id] {
			t.Fatalf("%s is %s, not %s", ref, got, moved[id])
		}
	}
}

func mustStore(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
