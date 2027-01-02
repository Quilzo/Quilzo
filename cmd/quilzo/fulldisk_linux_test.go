// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// onASmallDisk runs this test again with a disk of its own, of so many MB, and
// answers with its folder there and "" here. It needs to be allowed to make
// one, which a computer that runs tests may be by one of two ways.
func onASmallDisk(t *testing.T, mb int) string {
	t.Helper()
	if at := os.Getenv("QUILZO_TEST_SMALL_DISK"); at != "" {
		return at
	}
	at := t.TempDir()
	script := fmt.Sprintf(`mount -t tmpfs -o size=%dm,mode=0777 small "$1" && mkdir -m 0777 "$1/tmp" && shift && exec "$@"`, mb)
	run := []string{"env", "QUILZO_TEST_SMALL_DISK=" + at, "TMPDIR=" + at + "/tmp", os.Args[0], "-test.run=^" + t.Name() + "$", "-test.v"}
	var out []byte
	for _, with := range [][]string{{"unshare", "-Urm"}, {"sudo", "-n", "-E", "unshare", "-m"}} {
		if exec.Command(with[0], append(with[1:], "true")...).Run() != nil {
			continue
		}
		args := append(append(append([]string{}, with[1:]...), "sh", "-c", script, "sh", at), run...)
		var err error
		if out, err = exec.Command(with[0], args...).CombinedOutput(); err != nil || !bytes.Contains(out, []byte("--- PASS: "+t.Name())) {
			t.Fatalf("%v\n%s", err, out)
		}
		return ""
	}
	t.Skip("no disk can be made here")
	return ""
}

// fills leaves so much room on the disk of this folder, and answers with what
// gives the room back.
func fills(t *testing.T, disk string, left int64) func() {
	t.Helper()
	var at syscall.Statfs_t
	if err := syscall.Statfs(disk, &at); err != nil {
		t.Fatal(err)
	}
	room := int64(at.Bavail)*int64(at.Bsize) - left
	name := filepath.Join(disk, "ballast")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	block := make([]byte, 1<<16)
	for room > 0 {
		n, err := f.Write(block[:min(room, int64(len(block)))])
		if err != nil {
			break
		}
		room -= int64(n)
	}
	_ = f.Close()
	return func() { _ = os.Remove(name) }
}

// The first web app needs little room: there is none to go back to, so none is
// kept for that. What was not made leaves nothing half there, and the same
// press makes it once there is room.
func TestTheFirstWebAppNeedsLittleRoom(t *testing.T) {
	disk := onASmallDisk(t, 60)
	if disk == "" {
		return
	}
	dir := filepath.Join(disk, "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := insideStudio(t, dir)
	said := ""
	made := func() bool {
		_, _, page := r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
		said = wordsIn(page)
		s := storeOf(t, dir)
		if _, err := s.Verify(); err != nil {
			t.Fatalf("the store does not check: %v", err)
		}
		at := s.GetRef(site.RefDraft)
		if at == "" {
			return false
		}
		pages, err := site.PagesAt(s, at)
		if err != nil {
			t.Fatal(err)
		}
		return len(pages) > 0
	}
	for _, left := range []int64{0, 16 << 10, 1 << 20} {
		empty := fills(t, disk, left)
		is := made()
		empty()
		if want := left == 1<<20; is != want {
			t.Fatalf("with %d bytes left: made %v, want %v; it says %s", left, is, want, said)
		}
		if !is && !strings.Contains(said, "no room left on the disk") {
			t.Fatalf("with %d bytes left it says %s", left, said)
		}
	}
}

// On a disk with no room, and on one with a little, whatever somebody presses
// is done or it is not, and the screen says which and what to do. Nothing that
// was there is less for it, visitors read what they read before, and with room
// again everything goes on.
func TestNothingIsLostOnAFullDisk(t *testing.T) {
	disk := onASmallDisk(t, 60)
	if disk == "" {
		return
	}
	dir := filepath.Join(disk, "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	s := storeOf(t, dir)
	pages := func(ref string) string {
		t.Helper()
		if _, err := s.Verify(); err != nil {
			t.Fatalf("the store does not check: %v", err)
		}
		p, err := site.PagesAt(s, s.GetRef(ref))
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		b, _ := json.Marshal(p)
		return string(b)
	}
	visitors := func() string {
		_, _, page := newTab(t, r.ready.Site).get("/")
		return wordsIn(page)
	}
	photo := noise(t, 500, 400)
	// What is beside the pages: the menus, the name and the look.
	beside := func() string {
		t.Helper()
		k, err := readKeptApp(filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates"))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(k)
		return string(b)
	}
	n := 0
	var copies [][2]string
	said, done := map[string]int{}, map[string]int{}
	for _, left := range []int64{0, 4 << 10, 12 << 10, 40 << 10, 150 << 10, 600 << 10} {
		for name, does := range map[string]func() (int, string, string){
			"words": func() (int, string, string) {
				return r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("Number %d.", n)}})
			},
			"new page": func() (int, string, string) {
				return r.press("/pages/new", url.Values{"title": {fmt.Sprintf("Page number %d", n)}, "menu": {"1"}})
			},
			"picture": func() (int, string, string) {
				return r.sendsFile("/media/upload", url.Values{"alt": {"A photo"}}, "file", map[string][]byte{fmt.Sprintf("p%d.jpg", n): append(photo, byte(n))})
			},
			"publish": func() (int, string, string) {
				_, _, page := r.get("/review")
				m := shownNow.FindStringSubmatch(page)
				if m == nil {
					return http.StatusTeapot, "", page
				}
				form := url.Values{"shown": {m[1]}, "reason": {"The owner read what was found and chose to publish"}}
				for i, w := range leftOpen.FindAllStringSubmatch(page, -1) {
					form.Add("what", html.UnescapeString(w[1]))
					form.Set("value"+strconv.Itoa(i), "known@example.org")
				}
				return r.press("/publish", form)
			},
			"settings": func() (int, string, string) {
				return r.press("/settings/save", url.Values{"key": {"site.name"}, "value": {fmt.Sprintf("Momo House %d", n)}})
			},
			"copy": func() (int, string, string) {
				_, _, page := r.press("/transfer/copy", nil)
				key := copysKey.FindStringSubmatch(page)
				if key == nil {
					return http.StatusOK, "", page
				}
				code, at, file := r.press("/transfer/copy", url.Values{"key": {html.UnescapeString(key[1])}})
				if !strings.Contains(file, "<main") {
					copies = append(copies, [2]string{file, html.UnescapeString(key[1])})
				}
				return code, at, page
			},
			"pages in": func() (int, string, string) {
				return r.sendsFile("/transfer/import", nil, "file", map[string][]byte{fmt.Sprintf("in%d.txt", n): []byte(fmt.Sprintf("# Brought %d\n\nHello.", n))})
			},
			"new app": func() (int, string, string) {
				return r.press("/build", url.Values{"kind": {"portfolio"}, "name": {fmt.Sprintf("Studio %d", n)}, "replace": {"1"}})
			},
		} {
			n++
			if name == "publish" {
				r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("New for %d.", n)}})
			}
			draft, live, read, had := pages(site.RefDraft), pages(site.RefLive), visitors(), beside()
			back := fills(t, disk, left)
			code, _, page := does()
			words := page
			if strings.Contains(page, "<main") {
				words = wordsIn(page)
			}
			told := strings.Contains(words, "no room left on the disk")
			for _, no := range []string{"no space left", "/tmp/", dir, ".quilzo", "panic", "errno", "ENOSPC", "<nil>"} {
				if strings.Contains(words, no) {
					t.Errorf("%s with %d bytes: it says %q: %.500s", name, left, no, words)
				}
			}
			now, out := pages(site.RefDraft), pages(site.RefLive)
			if told {
				said[name]++
			} else {
				done[name]++
				if code >= 400 {
					t.Errorf("%s with %d bytes: %d and no word of the disk: %.500s", name, left, code, words)
				}
			}
			switch {
			case name != "publish" && out != live:
				t.Errorf("%s with %d bytes: what goes online is something else", name, left)
			case told && name != "publish" && visitors() != read:
				t.Errorf("%s with %d bytes: it says that it was not saved, and it is seen", name, left)
			case told && name != "publish" && (now != draft || beside() != had):
				t.Errorf("%s with %d bytes: it says that it was not saved, and it was", name, left)
			case told && out != live:
				t.Errorf("%s with %d bytes: it says that it was not published, and it was", name, left)
			}
			if code, _, page := r.get("/"); code != http.StatusOK || !strings.Contains(page, "<main") {
				t.Errorf("%s with %d bytes: after it the pages answer %d", name, left, code)
			}
			if code, _, page := newTab(t, r.ready.Site).get("/"); code != http.StatusOK || !strings.Contains(page, "<main") {
				t.Errorf("%s with %d bytes: after it visitors get %d", name, left, code)
			}
			back()
			// And what it said it did, it did.
			all := now + beside()
			for of, want := range map[string]string{"words": "Number %d.", "new page": "Page number %d", "settings": "Momo House %d", "pages in": "Brought %d", "new app": "Studio %d"} {
				if name == of && !told && !strings.Contains(all, fmt.Sprintf(want, n)) && !strings.Contains(all, base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(want, n)))) {
					t.Errorf("%s with %d bytes: it does not say that it was not saved, and it was not: %d %.400s", name, left, code, words)
				}
			}
			// What is still asked for is not in what goes online, so the two
			// are not the same; but there is nothing new to put online.
			if name == "publish" && !told {
				if _, at, _ := r.get("/review"); code >= 400 || !strings.HasPrefix(at, "/online") {
					t.Errorf("publish with %d bytes: it does not go online: %d %.400s", left, code, words)
				}
			}
		}
	}
	t.Logf("no room was said of %v, and these were done: %v", said, done)
	for _, name := range []string{"words", "new page", "picture", "publish", "pages in", "new app"} {
		if said[name] == 0 {
			t.Errorf("%s was never met by a full disk, which proves nothing", name)
		}
	}

	// A copy that was handed out is a whole one.
	for i, c := range copies {
		if i%3 > 0 {
			continue
		}
		fresh := insideStudio(t, t.TempDir()).opens([]byte(c[0]), c[1])
		if _, _, page := fresh.get("/"); !strings.Contains(wordsIn(page), "Momo House") && !strings.Contains(wordsIn(page), "Studio ") {
			t.Errorf("copy %d opens as %.300s", i, wordsIn(page))
		}
		fresh.end(t)
		_ = os.RemoveAll(fresh.dir)
	}

	// It is closed and opened again while the disk is full, and after.
	back := fills(t, disk, 0)
	draft, live := pages(site.RefDraft), pages(site.RefLive)
	r.end(t)
	again := runDesk(t, dir)
	if !again.ready.Ready {
		t.Logf("with no room it does not open, and says %q", again.ready.Error)
		if !strings.Contains(again.ready.Error, "no room left on the disk") {
			t.Errorf("it does not open, and says %q: %s", again.ready.Error, again.err)
		}
	} else if code, _, _ := newTab(t, again.ready.Site).get("/"); code != http.StatusOK {
		t.Errorf("opened with no room, visitors get %d", code)
	}
	_ = again.in.Close()
	<-again.ended
	back()
	r = insideStudio(t, dir)
	if pages(site.RefDraft) != draft || pages(site.RefLive) != live {
		t.Error("something is another one after it was opened with no room")
	}
	if code, _, page := r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.title"}, "value": {"The last word"}}); code != http.StatusOK {
		t.Errorf("%d %.300s", code, page)
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.500s", code, said)
	}
	if said := visitors(); !strings.Contains(said, "The last word") {
		t.Errorf("visitors read %.300s", said)
	}
	r.end(t)
}

// A copy for which there is no room is not opened, at the press or at the
// next start, and what is here stays. With room it opens.
func TestACopyWithNoRoomForItLeavesWhatIsHere(t *testing.T) {
	disk := onASmallDisk(t, 60)
	if disk == "" {
		return
	}
	dir := filepath.Join(disk, "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	for i := range 3 {
		if code, _, page := r.sendsFile("/media/upload", url.Values{"alt": {"A photo"}}, "file", map[string][]byte{fmt.Sprintf("p%d.jpg", i): noise(t, 900+i, 700)}); code != http.StatusOK {
			t.Fatalf("%d %.300s", code, wordsIn(page))
		}
	}
	file, key := r.copied()
	s := storeOf(t, dir)
	had := func() string {
		b, _ := json.Marshal(pagesNow(t, storeOf(t, dir)))
		return string(b)
	}
	copied := had()
	r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Written after the copy."}})
	here := had()
	draft := s.GetRef(site.RefDraft)
	size, opened := int64(len(file)), false
	for _, left := range []int64{0, 64 << 10, size / 2, size + 32<<10, size * 5 / 4, size * 7 / 4, 2 * size, 9 * size / 4, 3 * size, 6 * size} {
		back := fills(t, disk, left)
		code, _, page := r.sendsFile("/transfer/restore", url.Values{"key": {key}}, "file", map[string][]byte{"copy.qzb": file})
		words := wordsIn(page)
		t.Logf("with %d bytes for a copy of %d: %d %.220s", left, len(file), code, words)
		if strings.Contains(words, "no space left") || strings.Contains(words, dir) {
			t.Errorf("with %d bytes it says %.400s", left, words)
		}
		if strings.Contains(words, "no room left on the disk") {
			if s.GetRef(site.RefDraft) != draft {
				t.Errorf("with %d bytes what was here is another one", left)
			}
			back()
			continue
		}
		// It was taken in: the studio ends, and the next start puts it in the
		// place, or says why it cannot, with what was here still there.
		select {
		case <-r.ended:
		default:
			_ = r.in.Close()
			<-r.ended
		}
		next := insideStudio(t, dir)
		_, _, screen := next.get("/")
		t.Logf("the next start says %.300s", wordsIn(screen))
		now := had()
		if now != copied && now != here {
			t.Errorf("with %d bytes what is here is neither the copy nor what was here", left)
		}
		if now == here && !strings.Contains(wordsIn(screen), "no room left on the disk") {
			t.Errorf("with %d bytes the copy was not opened, and it says %.400s", left, wordsIn(screen))
		}
		r = next
		back()
		if now == copied {
			opened = true
			break
		}
	}
	if !opened {
		t.Error("the copy was never opened")
	}
	r.end(t)
}
