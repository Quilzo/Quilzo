// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"errors"
	"html"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/site"
)

// document is a step a person takes in their window, and not a script's.
func (b *deskBrowser) document(method, path string, form url.Values) *httptest.ResponseRecorder {
	r := b.request(method, path, form)
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	return b.send(r)
}

// led is a step and the screen it leads to.
func (b *deskBrowser) led(method, path string, form url.Values) string {
	w := b.document(method, path, form)
	for range 4 {
		to := w.Header().Get("Location")
		if to == "" {
			break
		}
		w = b.document(http.MethodGet, to, nil)
	}
	return html.UnescapeString(w.Body.String())
}

func saveAs(t *testing.T, srv *Server, pages map[string]any, publish bool) string {
	t.Helper()
	id, err := site.SaveDraft(srv.Store, pages, "write", "editor")
	if err != nil {
		t.Fatal(err)
	}
	if publish {
		if _, err := site.Publish(srv.Store, ""); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func onlyPages(words ...string) map[string]any {
	out := map[string]any{}
	for i := 0; i+1 < len(words); i += 2 {
		out[words[i]] = map[string]any{"title": words[i], "body": words[i+1]}
	}
	return out
}

// What a computer does to its owner is said in their words, with what became
// of their work and what comes next, and never with a path or a number.
func TestATroubleOfTheComputerIsSaidPlainly(t *testing.T) {
	for _, said := range []string{
		"cannot store blob: write /home/me/.quilzo/store/objects/.tmp-1: " + syscall.ENOSPC.Error(),
		`open C:\Users\me\draft: Access is denied.`,
		"open /home/me/.quilzo/config: permission denied",
		"mkdir /x: read-only file system",
		`read D:\q: Data error (cyclic redundancy check).`,
		`the feature tea-house cannot be read to see what it left blank: this is not a feature package: json: unknown field "from_later"`,
		"object 00db7f09c47dca59ce2c8b792611c65c22a230b4eb10386cc8dc05aec784db00 does not hash to its own id; the store has been corrupted or altered",
		"no object 00db7f09c47dca59ce2c8b792611c65c22a230b4eb10386cc8dc05aec784db00",
		"the feature tea-house cannot be read to see what it left blank: the stored copy of tea-house 30c99411dbf1 no longer has the digest it was kept under",
	} {
		plain := deskSaid(said)
		if strings.ContainsAny(plain, `/\:`) || strings.Contains(plain, ".tmp") || !regexp.MustCompile(`^[A-Z].*\.$`).MatchString(plain) {
			t.Errorf("%q is said as %q", said, plain)
		}
		if !regexp.MustCompile(`once more|try again|open it again|Make a copy|newest Quilzo`).MatchString(plain) {
			t.Errorf("%q leaves nobody a next step", plain)
		}
	}
	for said, want := range map[string]string{
		"that page is not there": "That page is not there.",
		"Is that right?":         "Is that right?",
		"“momo” is still used":   "“momo” is still used.",
		"कृपया फेरि प्रयास गर्नुहोस्": "कृपया फेरि प्रयास गर्नुहोस्.",
		"": "",
	} {
		if got := deskSaid(said); got != want {
			t.Errorf("%q is said as %q", said, got)
		}
	}
}

// Whatever address a person opens, and whatever a handler answers with, there
// is a screen with the menu on it and a way on.
func TestAPlainAnswerIsAScreenForOnePerson(t *testing.T) {
	srv, b := atTheDesk(t)
	saveAs(t, srv, onlyPages("index", "Hello"), true)
	for _, c := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "/preview/gone", nil}, {http.MethodGet, "/page/", nil}, {http.MethodGet, "/change?page=gone", nil},
		{http.MethodGet, "/rollback", nil}, {http.MethodPost, "/rollback", url.Values{}}, {http.MethodGet, "/media/" + strings.Repeat("a", 64), nil},
		{http.MethodGet, "/media/file/nonsense", nil}, {http.MethodGet, "/nowhere", nil}, {http.MethodGet, "/media/delete", nil},
	} {
		w := b.document(c.method, c.path, c.form)
		body := w.Body.String()
		if w.Code < 400 {
			continue // it leads somewhere of its own
		}
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(body, "<h1>") || !strings.Contains(body, `href="/build"`) {
			t.Errorf("%s %s answers %d with %q", c.method, c.path, w.Code, body[:min(len(body), 200)])
		}
	}
	// A script, and a picture on a page, hear the answer as it is.
	r := b.request(http.MethodGet, "/preview/gone", nil)
	r.Header.Set("Sec-Fetch-Dest", "empty")
	if w := b.send(r); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<h1>") {
		t.Errorf("a script is answered with a screen: %d", w.Code)
	}
	// What failed underneath is not a blank page either.
	broken := srv.asScreens(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "write /x/.tmp-1: "+syscall.ENOSPC.Error(), http.StatusInternalServerError)
	}))
	w := httptest.NewRecorder()
	req := b.request(http.MethodGet, "/build", nil)
	req.Header.Set("Sec-Fetch-Dest", "document")
	srv.Desk.Guard(broken).ServeHTTP(w, req)
	if body := w.Body.String(); w.Code != http.StatusInternalServerError || !strings.Contains(body, "There is no room left on the disk of this computer") || strings.Contains(body, ".tmp") {
		t.Errorf("a full disk is said as %d %.300s", w.Code, body)
	}
}

// Publish says there is nothing to publish while nothing is made, and what is
// pressed twice is published once and said to be.
func TestPublishPressedTwiceSaysThatItIsPublished(t *testing.T) {
	srv, b := atTheDesk(t)
	saveAs(t, srv, onlyPages("index", "First"), false)
	shown := srv.Store.GetRef(site.RefDraft)
	press := url.Values{"shown": {shown}, "reason": {"The owner read what was found and chose to publish"}}

	var all sync.WaitGroup
	said := make([]string, 6)
	for i := range said {
		all.Go(func() { said[i] = b.document(http.MethodPost, "/publish", press).Body.String() })
	}
	all.Wait()
	first := 0
	for i, s := range said {
		if !strings.Contains(s, "<h1>Your web app is ready</h1>") {
			t.Errorf("press %d is told %s", i, said1(s))
		}
		if !strings.Contains(s, "There is nothing new since the last time.") {
			first++
		}
	}
	if first != 1 {
		t.Errorf("it was published %d times", first)
	}
	if srv.Store.GetRef(site.RefLive) != shown {
		t.Error("what was shown is not public")
	}
	// One that saw something older than what there is now is told so.
	saveAs(t, srv, onlyPages("index", "Second"), false)
	if w := b.document(http.MethodPost, "/publish", press); w.Code != http.StatusConflict {
		t.Errorf("a press on what is no longer there answers %d", w.Code)
	}
	if srv.Store.GetRef(site.RefLive) != shown {
		t.Error("something nobody was shown went public")
	}
}

// Going back takes the pages one works on back too, forward again as well,
// and what was not published yet is written down before it goes.
func TestGoingBackTakesTheDraftAlong(t *testing.T) {
	srv, b := atTheDesk(t)
	kept, full := map[string]bool{}, false
	srv.AsItWas = &AsItWas{List: func() ([]Was, error) { return nil, nil }, Keep: func() (Was, error) {
		if full {
			return Was{}, syscall.ENOSPC
		}
		kept[srv.Store.GetRef(site.RefDraft)] = true
		return Was{}, nil
	}}
	var versions []string
	for _, w := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven"} {
		versions = append(versions, saveAs(t, srv, onlyPages("index", w, "page-"+w, w), true))
	}
	at := func(want string) {
		t.Helper()
		for _, ref := range []string{site.RefLive, site.RefDraft} {
			pages, err := site.PagesAt(srv.Store, srv.Store.GetRef(ref))
			if err != nil {
				t.Fatal(err)
			}
			if index, _ := pages["index"].(map[string]any); index["body"] != want {
				t.Errorf("%s is %v, not %s", ref, index["body"], want)
			}
		}
		if s := b.led(http.MethodGet, "/review", nil); !strings.Contains(s, "There is nothing new") {
			t.Error("Publish offers what they went back from as new")
		}
	}
	for _, to := range []struct {
		n    int
		want string
	}{{9, "ten"}, {0, "one"}, {10, "eleven"}, {0, "one"}, {5, "six"}} {
		said := b.led(http.MethodPost, "/rollback", url.Values{"commit": {versions[to.n]}})
		if !strings.Contains(said, "Your web app is that one again.") {
			t.Errorf("going back says %.600s", said)
		}
		at(to.want)
	}
	// Something not published is kept, and nothing is done where it cannot be.
	mine := saveAs(t, srv, onlyPages("index", "not yet"), false)
	full = true
	if said := b.led(http.MethodPost, "/rollback", url.Values{"commit": {versions[2]}}); srv.Store.GetRef(site.RefDraft) != mine || !strings.Contains(said, "no room left") {
		t.Errorf("with a full disk it says %.600s", said)
	}
	full = false
	if b.led(http.MethodPost, "/rollback", url.Values{"commit": {versions[2]}}); !kept[mine] {
		t.Error("what was not published is gone")
	}
	// Pressed again on the one that is there.
	if said := b.led(http.MethodPost, "/rollback", url.Values{"commit": {versions[2]}}); !strings.Contains(said, "that one again") {
		t.Errorf("%.300s", said)
	}
	// And one that nobody published, or that is none.
	for _, no := range []string{mine, "", strings.Repeat("a", 64), "../../policy"} {
		live := srv.Store.GetRef(site.RefLive)
		if said := b.led(http.MethodPost, "/rollback", url.Values{"commit": {no}}); srv.Store.GetRef(site.RefLive) != live || !strings.Contains(said, "That one is not in the list any more. Choose another one.") {
			t.Errorf("back to %q: %.600s", no, said)
		}
	}
}

// Every version that was public can be reached, however many there are, and
// says when it became public.
func TestEveryVersionIsInTheList(t *testing.T) {
	srv, b := atTheDesk(t)
	first := ""
	for i := range PageSize + 7 {
		id := saveAs(t, srv, onlyPages("index", strings.Repeat("x", i+1)), true)
		if first == "" {
			first = id
		}
	}
	page := b.led(http.MethodGet, "/history", nil)
	if strings.Contains(page, first) {
		t.Fatal("the first is on the first screen, so this proves nothing")
	}
	next := regexp.MustCompile(`<a class="btn tonal" href="([^"]+)">Older ones`).FindStringSubmatch(page)
	if next == nil {
		t.Fatal("nothing leads to the older ones")
	}
	older := b.led(http.MethodGet, next[1], nil)
	if !strings.Contains(older, first) || !strings.Contains(older, "Newer ones") {
		t.Error("the first one cannot be reached")
	}
	if said := b.led(http.MethodPost, "/rollback", url.Values{"commit": {first}}); !strings.Contains(said, "that one again") {
		t.Errorf("%.300s", said)
	}
	if !strings.Contains(page, time.Now().Format("2 January 2006")) {
		t.Error("the list does not say when")
	}
}

// withPictures gives an admin a library.
func withPictures(t *testing.T, srv *Server) *medialib.Library {
	t.Helper()
	lib, err := medialib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv.Media = &Media{Library: func() (*medialib.Library, error) { return lib, nil }, Options: func() media.Options { return media.Options{} }}
	return lib
}

func smallPNG(t *testing.T, n int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{uint8(n), uint8(n >> 8), 7, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (b *deskBrowser) bring(name string, body []byte, alt string) string {
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	_ = m.WriteField("alt", alt)
	part, err := m.CreateFormFile("file", name)
	if err != nil {
		b.t.Fatal(err)
	}
	_, _ = part.Write(body)
	_ = m.Close()
	r := b.request(http.MethodPost, "/media/upload", nil)
	r = r.Clone(r.Context())
	r.Body = http.NoBody
	n := httptest.NewRequest(http.MethodPost, "/media/upload", &buf)
	n.Header = r.Header
	n.Host, n.RemoteAddr = r.Host, r.RemoteAddr
	n.Header.Set("Content-Type", m.FormDataContentType())
	n.Header.Set("Sec-Fetch-Dest", "document")
	w := b.send(n)
	if to := w.Header().Get("Location"); to != "" {
		w = b.document(http.MethodGet, to, nil)
	}
	return html.UnescapeString(w.Body.String())
}

// A picture that a page shows is not deleted, whether the page is public or
// not; one that is deleted is asked about first, and what an earlier web app
// loses by it is said.
func TestAPictureSomewhereInUseIsNotDeleted(t *testing.T) {
	srv, b := atTheDesk(t)
	lib := withPictures(t, srv)
	if said := b.bring("mum.png", smallPNG(t, 1), "Mum at the stove"); !strings.Contains(said, "“mum.png” is here now.") {
		t.Fatalf("it is not here: %.500s", said)
	}
	files, err := lib.List()
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	id := files[0].ID
	shows := map[string]any{"index": map[string]any{"title": "Home", "image": "/media/" + id}}
	without := onlyPages("index", "none")
	there := func() bool { _, err := lib.Stat(id); return err == nil }
	gone := func(form ...string) string {
		v := url.Values{"id": {id}}
		for _, f := range form {
			v.Set(f, "1")
		}
		return b.led(http.MethodPost, "/media/delete", v)
	}
	// On a page that is still being written.
	saveAs(t, srv, without, true)
	saveAs(t, srv, shows, false)
	if said := gone("sure"); !strings.Contains(said, "is on “The first page”") || !there() {
		t.Errorf("a picture on a page that is being written: %.400s", said)
	}
	// Public, and taken off since.
	saveAs(t, srv, shows, true)
	saveAs(t, srv, without, false)
	if said := gone("sure"); !strings.Contains(said, "Press Put it online first") || !there() {
		t.Errorf("a picture people still see: %.400s", said)
	}
	// Nowhere now, and in an earlier one.
	saveAs(t, srv, without, true)
	if said := gone(); !strings.Contains(said, "Delete “mum.png”?") || !strings.Contains(said, "An earlier web app of yours shows it") || !there() {
		t.Errorf("it is not asked about: %.600s", said)
	}
	if said := gone("sure"); !strings.Contains(said, "It is deleted.") || there() {
		t.Errorf("it cannot be deleted: %.400s", said)
	}
	if said := gone("sure"); !strings.Contains(said, "not here any more") {
		t.Errorf("deleted twice: %.400s", said)
	}
}

// A thousand pictures are screens of fifty, and each can be found.
func TestManyPicturesStayQuick(t *testing.T) {
	srv, b := atTheDesk(t)
	lib := withPictures(t, srv)
	var last string
	for i := range 230 {
		body := smallPNG(t, i)
		f, err := media.Accept("picture "+strings.Repeat("i", i%9+1)+".png", body, time.Unix(int64(1000+i), 0))
		if err != nil {
			t.Fatal(err)
		}
		if f.Alt = "Number"; i == 0 {
			f.Alt = "The very first"
			last = f.ID
		}
		if err := lib.Put(f, body); err != nil {
			t.Fatal(err)
		}
	}
	page := b.led(http.MethodGet, "/media", nil)
	if n := strings.Count(page, `class="media-card"`); n != PageSize {
		t.Errorf("%d cards on one screen", n)
	}
	if len(page) > 1<<20 {
		t.Errorf("the screen is %d KB", len(page)>>10)
	}
	if !strings.Contains(page, "230 files") {
		t.Error("it does not say how many there are")
	}
	if found := b.led(http.MethodGet, "/media?find=very+FIRST", nil); strings.Count(found, `class="media-card"`) != 1 || !strings.Contains(found, last) {
		t.Error("the first one is not found by its description")
	}
	if none := b.led(http.MethodGet, "/media?find=nothing+like+it", nil); !strings.Contains(none, "None of your files is called that.") {
		t.Error("nothing says that none was found")
	}
	if led := b.led(http.MethodGet, "/media?show="+last, nil); !strings.Contains(led, `id="mf-`+last) {
		t.Error("a screen that leads to a file does not reach it")
	}
}

// What is said to a person is the same whichever way an error comes.
func TestPlainOrKeepsWhatIsTheComputers(t *testing.T) {
	if got := plainOr(errors.New("write x: no space left on device"), "Other."); !strings.Contains(got, "disk") {
		t.Error(got)
	}
	if got := plainOr(errors.New("unexpected EOF"), "Other."); got != "Other." {
		t.Error(got)
	}
}

// said1 is what a screen says, without how it is drawn.
func said1(page string) string {
	page = regexp.MustCompile(`(?s)<main.*</main>`).FindString(page)
	return strings.Join(strings.Fields(regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(page, " ")), " ")
}
