// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// where is a place a phone writes into its photos.
const where = "27.7172N 85.3240E"

// fromAPhone is a photo as a phone keeps it: lying on its side, with a tag
// that says how to turn it, and the place where it was taken.
func fromAPhone(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 90, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	tags := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00"), where...)
	seg := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(tags)+2))
	return append(append(append(bytes.Clone(b.Bytes()[:2]), seg...), tags...), b.Bytes()[2:]...)
}

// noise is a picture that cannot be made smaller, as a photo cannot.
func noise(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.IntN(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// aHugePNG says that it is this large and holds next to nothing.
func aHugePNG(w, h uint32) []byte {
	head := append([]byte("IHDR"), binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)...)
	head = append(head, 8, 2, 0, 0, 0)
	out := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), head...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(head))
	return append(out, "\x00\x00\x00\x00IEND\xaeB`\x82"...)
}

var (
	goodNotice = regexp.MustCompile(`(?s)<p class="notice" role="status">(.*?)</p>`)
	badNotice  = regexp.MustCompile(`(?s)<p class="notice bad" role="alert">(.*?)</p>`)
	keptAt     = regexp.MustCompile(`"id":"([0-9a-f]{64})"`)
)

// Whatever file somebody brings in, it is taken or it is said in plain words
// why not and what to do, and nothing of one that was not taken stays.
func TestEveryFileSomebodyBringsIn(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	moving := &gif.GIF{}
	for i := range 3 {
		p := image.NewPaletted(image.Rect(0, 0, 12, 12), color.Palette{color.White, color.RGBA{uint8(i * 100), 0, 0, 255}})
		p.SetColorIndex(i, i, 1)
		moving.Image, moving.Delay = append(moving.Image, p), append(moving.Delay, 10)
	}
	var moves bytes.Buffer
	if err := gif.EncodeAll(&moves, moving); err != nil {
		t.Fatal(err)
	}
	avif, err := os.ReadFile("../../internal/media/testdata/sample.avif")
	if err != nil {
		t.Fatal(err)
	}
	small := func(n uint8) []byte { return aPhoto(t, 9, 9, color.RGBA{n, 0, 0, 255}) }
	long := strings.Repeat("मोमो", 75) + ".png"
	for _, c := range []struct {
		name string
		body []byte
		says string
	}{
		{"चिया पसल.png", small(1), "is here now"},
		{"شاي.png", small(2), "is here now"},
		{"茶馆 🍵.png", small(3), "is here now"},
		{long, small(4), "is here now"},
		{"CON.png", small(5), "is here now"},
		{"my.photo.of.the.shop.png", small(6), "is here now"},
		{"no ending", small(7), "is here now"},
		{"<b>bold</b> & \"quoted\".png", small(8), "is here now"},
		{"it is a png.jpg", small(9), "is here now"},
		{"moves.gif", moves.Bytes(), "is here now"},
		{"photo.jpg", fromAPhone(t, 60, 40), "is here now"},
		{"new kind.avif", avif, "is here now"},
		{"empty.png", nil, "is empty"},
		{"photo.heic", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "iPhone"},
		{"logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "Save it as a PNG"},
		{"logo.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "is no kind of file that a web page can show"},
		{"half.png", aPhoto(t, 300, 300, color.White)[:200], "a part of the file is missing"},
		{"huge.png", aHugePNG(30000, 30000), "50 million dots"},
		{"zero.png", aHugePNG(0, 5), "cannot be read"},
		{"film.avi", []byte("RIFF\x00\x00\x00\x00AVI LIST"), "Save it as an MP4"},
		{"menu.docx", []byte("PK\x03\x04"), "Save it as a PDF"},
		{"setup.exe", []byte("MZ"), "is a program"},
		{"photo.png.exe", small(10), "is a program"},
		{"large.png", append(small(11), make([]byte, 30<<20)...), "too large"},
		{"film.mp4", append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), make([]byte, 100<<20)...), "too large"},
	} {
		code, at, page := r.sendsFile("/media/upload", url.Values{"alt": {"What is in the picture"}}, "file", map[string][]byte{c.name: c.body})
		good, bad := goodNotice.FindStringSubmatch(page), badNotice.FindStringSubmatch(page)
		said := ""
		for _, m := range [][]string{good, bad} {
			if m != nil {
				said = wordsIn("<main>" + m[1] + "</main>")
			}
		}
		if code != http.StatusOK || (c.says == "is here now") != (good != nil) || !strings.Contains(said, c.says) || techWords.MatchString(said) {
			t.Errorf("%.40q: %d %.60s, it says %.300s", c.name, code, at, said)
		}
	}

	// Nothing written beside it, and no file at all.
	for says, c := range map[string]struct {
		alt   string
		files map[string][]byte
	}{
		"Say in one sentence what is in the picture": {"", map[string][]byte{"bare.png": small(12)}},
		"Choose a file first":                        {"x", nil},
		"is here already, under the name":            {"Another word for it", map[string][]byte{"again.png": small(1)}},
	} {
		if _, _, page := r.sendsFile("/media/upload", url.Values{"alt": {c.alt}}, "file", c.files); !strings.Contains(wordsIn(page), says) {
			t.Errorf("it does not say %q: %.300s", says, wordsIn(page))
		}
	}
	if _, _, page := r.get("/media"); !strings.Contains(wordsIn(page), "12 files") || strings.Contains(page, "<b>bold") {
		t.Errorf("of 12 that were taken it lists %.300s", wordsIn(page))
	}
	r.end(t)
}

// A photo put on a page is turned the right way up for visitors and says
// nowhere where it was taken. On a page it cannot be deleted; taken off and
// published it can, and who goes back to a web app with it is told before.
func TestAPhotoGoesOnAPageAndAwayAgain(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	req := func() string {
		_, _, answer := r.sendsFileAs("/media/upload", url.Values{"alt": {"The shop, from the street"}}, "file", map[string][]byte{"shop.jpg": fromAPhone(t, 60, 40)})
		if m := keptAt.FindStringSubmatch(answer); m != nil {
			return m[1]
		}
		t.Fatalf("it was not kept: %.300s", answer)
		return ""
	}
	id := req()
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"picture"}, "path": {"hero.image"}, "value": {"/media/" + id}}) {
		t.Fatal("it does not go on the page")
	}
	deletes := func() string {
		_, _, page := r.press("/media/delete", url.Values{"id": {id}})
		return wordsIn(page)
	}
	if said := deletes(); !strings.Contains(said, "Take it off there first") {
		t.Errorf("on a page that is not published: %.300s", said)
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	visitor := newTab(t, r.ready.Site)
	_, _, home := visitor.get("/")
	if !strings.Contains(home, "/media/"+id) || !strings.Contains(home, "The shop, from the street") {
		t.Errorf("visitors do not see it: %.300s", wordsIn(home))
	}
	for _, m := range regexp.MustCompile(`/media/[0-9a-f]{64}`).FindAllString(home, -1) {
		code, _, file := visitor.get(m)
		if code != http.StatusOK || strings.Contains(file, where) || strings.Contains(file, "Exif") {
			t.Errorf("%s answers %d, and says where it was taken: %v", m, code, strings.Contains(file, where))
		}
		if img, _, err := image.Decode(strings.NewReader(file)); strings.HasSuffix(m, id) && (err != nil || img.Bounds().Dx() != 40 || img.Bounds().Dy() != 60) {
			t.Errorf("it is not turned: %v", err)
		}
	}
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"picture"}, "path": {"hero.image"}, "value": {""}}) {
		t.Fatal("it does not come off the page")
	}
	if said := deletes(); !strings.Contains(said, "Your web app still shows") {
		t.Errorf("on a page visitors see: %.300s", said)
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	if said := deletes(); !strings.Contains(said, "An earlier web app of yours shows it.") || !strings.Contains(said, "Delete it") {
		t.Errorf("before it is deleted: %.300s", said)
	}
	if _, _, page := r.press("/media/delete", url.Values{"id": {id}, "sure": {"1"}}); !strings.Contains(wordsIn(page), "It is deleted.") {
		t.Errorf("deleted, it says %.300s", wordsIn(page))
	}
	if code, _, _ := visitor.get("/media/" + id); code != http.StatusNotFound {
		t.Errorf("deleted, it answers %d", code)
	}
	if said := deletes(); !strings.Contains(said, "not here any more") {
		t.Errorf("deleted again: %.300s", said)
	}
	// Brought in once more it is there again, and the earlier web app whole.
	if again := req(); again != id {
		t.Errorf("the same photo is another one: %s", again)
	}
	r.end(t)
}

// Many at once are all there, each with its own words, and the screen that
// lists them still opens.
func TestManyPicturesAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("a thousand pictures")
	}
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	const many = 1000
	next, wrong := make(chan int), make(chan string, many)
	done := make(chan struct{})
	for range 8 {
		go func() {
			defer func() { done <- struct{}{} }()
			for n := range next {
				body := aPhoto(t, 20, 20, color.RGBA{uint8(n), uint8(n >> 8), 7, 255})
				code, _, said := r.sendsFileAs("/media/upload", url.Values{"alt": {fmt.Sprint("Picture number ", n)}}, "file", map[string][]byte{fmt.Sprintf("p%d.png", n): body})
				if code != http.StatusOK || !keptAt.MatchString(said) {
					wrong <- fmt.Sprintf("%d: %d %.200s", n, code, said)
				}
			}
		}()
	}
	for n := range many {
		next <- n
	}
	close(next)
	for range 8 {
		<-done
	}
	close(wrong)
	for w := range wrong {
		t.Error(w)
	}
	_, _, page := r.get("/media")
	if said := wordsIn(page); !strings.Contains(said, "1000 files") {
		t.Errorf("it lists %.300s", said)
	}
	for _, n := range []int{0, 517, 999} {
		if _, _, page := r.get(fmt.Sprintf("/media?find=Picture+number+%d", n)); !strings.Contains(page, fmt.Sprintf("p%d.png", n)) {
			t.Errorf("number %d is not found", n)
		}
	}
	r.end(t)
}
