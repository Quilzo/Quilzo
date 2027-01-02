// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// opensAlone opens a file as programs do that let nobody change or move it
// while they read: what looks for viruses, what makes copies, what searches.
func opensAlone(path string) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(`\\?\` + path)
	if err != nil {
		return 0, err
	}
	return syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
}

// Other programs on a PC read every file somebody has, all day, and hold each
// for a moment. In a folder whose files have names longer than the old
// Windows took, with letters of its person, a web app is made, changed, looked
// at, published and gone back to all the same.
func TestOtherProgramsReadEveryFileMeanwhile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "मेरो वेब app & más", strings.Repeat("long ", 18)+"folder", "here")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r := insideStudio(t, dir)
	over := make(chan struct{})
	var held atomic.Int64
	var readers sync.WaitGroup
	for range 3 {
		readers.Go(func() {
			for {
				_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
					select {
					case <-over:
						return fs.SkipAll
					default:
					}
					if err != nil || d.IsDir() {
						return nil
					}
					if h, err := opensAlone(p); err == nil {
						held.Add(1)
						time.Sleep(3 * time.Millisecond)
						_ = syscall.CloseHandle(h)
					}
					return nil
				})
				select {
				case <-over:
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		})
	}
	good := func(what string, code int, at string, page string) {
		t.Helper()
		if code != http.StatusOK || strings.Contains(at, "e=") || strings.Contains(page, `role="alert"`) {
			t.Errorf("%s: %d %.200s %.400s", what, code, at, wordsIn(page))
		}
	}
	code, at, page := r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	good("made", code, at, page)
	code, at, page = r.sendsFile("/media/upload", url.Values{"alt": {"A picture"}}, "file", map[string][]byte{"photo.jpg": fromAPhone(t, 60, 40)})
	good("a picture", code, at, page)
	var was []map[string]string
	for n := range 4 {
		for i := range 5 {
			if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("Words %d of %d.", i, n)}}) {
				t.Errorf("words %d of %d are not saved", i, n)
			}
		}
		code, at, page = r.press("/settings/save", url.Values{"key": {"site.description"}, "value": {fmt.Sprint("Number ", n)}})
		good("a setting", code, at, page)
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
			t.Errorf("number %d: %d %.400s", n, code, said)
		}
		was = append(was, r.seen(t))
	}
	list := r.toGoBackTo()
	if len(list) != 3 {
		t.Fatalf("%d can be gone back to", len(list))
	}
	code, at, page = r.press("/rollback", list[len(list)-1])
	good("back", code, at, page)
	r.same("back to the first", was[0])
	close(over)
	readers.Wait()
	r.end(t)
	t.Logf("files were held %d times", held.Load())
	if held.Load() < 200 {
		t.Error("that is too few to say anything")
	}
}

// Each of the files that every press writes in is held for a moment, as what
// looks for viruses does with a file that was just written. What was pressed is
// done, and no line of what happened is missing because of it.
func TestAFileThatIsHeldForAMomentIsWaitedFor(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	logs := []string{"audit.jsonl", "events/admin/events.jsonl", "reflogs/draft", "reflogs/live"}
	at := func(file string) string { return filepath.Join(dir, ".quilzo", filepath.FromSlash(file)) }
	n := 0
	var want [4]int
	press := func(what string) (wrote [4]int) {
		t.Helper()
		lines := func() (out [4]int) {
			for i, file := range logs {
				b, err := os.ReadFile(at(file))
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				out[i] = strings.Count(string(b), "\n")
			}
			return out
		}
		was := lines()
		n++
		if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("Number %d.", n)}}) {
			t.Errorf("%s: the words are not saved", what)
		}
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
			t.Errorf("%s: %d %.300s", what, code, said)
		}
		// What is told to other programs is written beside the press, and may
		// come a little after it.
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && (wrote != want || want[0] == 0); time.Sleep(20 * time.Millisecond) {
			for i, now := range lines() {
				wrote[i] = now - was[i]
			}
		}
		return wrote
	}
	press("the first")
	want = press("nothing held")
	if want[0] == 0 || want[1] == 0 || want[2] == 0 || want[3] == 0 {
		t.Fatalf("a press writes %v lines in %v", want, logs)
	}
	for _, file := range append([]string{"refs.lock", "refs/draft", "refs/live"}, logs...) {
		h, err := opensAlone(at(file))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		let := make(chan struct{})
		time.AfterFunc(400*time.Millisecond, func() {
			_ = syscall.CloseHandle(h)
			close(let)
		})
		if got := press(file + " held"); got != want {
			t.Errorf("%s held: %v lines in %v, and not %v", file, got, logs, want)
		}
		<-let
	}
	r.end(t)
}

// The file by which one look online waits for another is read by other programs
// too, which is no reason to tell somebody that they cannot see their letters.
func TestALookOnlineWaitsForAFileThatIsHeld(t *testing.T) {
	root := t.TempDir()
	over, err := holdBox(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	over()
	h, err := opensAlone(filepath.Join(boxDir(root), "letterbox.lock"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(400*time.Millisecond, func() { _ = syscall.CloseHandle(h) })
	if over, err = holdBox(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	over()
}

// One file that a program does not let go of: it is said, in words, that it
// is not saved, and nothing that was there is lost. Let go, it is saved.
func TestAnotherProgramKeepsAFile(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	want := r.seen(t)
	for file, press := range map[string]func() (int, string, string){
		"config.json": func() (int, string, string) {
			return r.press("/settings/save", url.Values{"key": {"site.description"}, "value": {"Momo by the lake"}})
		},
		"menus.json": func() (int, string, string) {
			return r.press("/structure/menu", url.Values{"menu": {"main"}, "item_label": {"Come by"}, "kind": {"page"}, "target": {"index"}})
		},
		"forms.json": func() (int, string, string) {
			return r.press("/forms/save", url.Values{"label": {"Order"}, "notice": {"We answer you."}, "field_label": {"Name"}, "field_kind": {"line"}})
		},
		"refs/draft": func() (int, string, string) {
			code, _, page := r.press("/pages/new", url.Values{"title": {"Our story"}})
			return code, "", page
		},
		"as-it-was.json": func() (int, string, string) {
			r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Hot momo."}})
			code, said := r.publish(nil)
			return code, "", said
		},
	} {
		h, err := opensAlone(filepath.Join(dir, ".quilzo", filepath.FromSlash(file)))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		began := time.Now()
		code, _, page := press()
		took := time.Since(began)
		said := wordsIn(page)
		if said == "" {
			said = page
		}
		_ = syscall.CloseHandle(h)
		t.Logf("%s, held, after %v: %d %.420s", file, took.Round(time.Millisecond), code, said)
		if techWords.MatchString(said) || strings.Contains(said, ".json") || strings.Contains(said, `\`) || took > 30*time.Second {
			t.Errorf("%s: it took %v and says %.400s", file, took, said)
		}
		if file != "as-it-was.json" && file != "refs/draft" {
			if got := r.seen(t); len(got) != len(want) {
				t.Errorf("%s: visitors see %d pages, not %d", file, len(got), len(want))
			}
		}
		if code, at, page := press(); code != http.StatusOK || strings.Contains(at, "e=") || strings.Contains(page, `role="alert"`) {
			t.Errorf("%s, let go: %d %.200s %.400s", file, code, at, wordsIn(page))
		}
	}
	r.end(t)
	insideStudio(t, dir).end(t)
}
