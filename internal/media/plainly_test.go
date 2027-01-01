// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"regexp"
	"strings"
	"testing"
)

func movingGIF(t *testing.T) []byte {
	t.Helper()
	var g bytes.Buffer
	if err := gif.EncodeAll(&g, &gif.GIF{Image: []*image.Paletted{patterned().(*image.Paletted), patterned().(*image.Paletted), patterned().(*image.Paletted)},
		Delay: []int{5, 5, 5}}); err != nil {
		t.Fatal(err)
	}
	return g.Bytes()
}

// A moving picture still moves after it was brought in: it came back as its
// first picture, standing still, and nobody was told.
func TestAMovingPictureKeepsMoving(t *testing.T) {
	body := movingGIF(t)
	// With somebody's remark in it, which goes.
	remark := append([]byte{0x21, 0xFE, byte(len(private))}, private...)
	loud := append(append(append([]byte(nil), body[:len(body)-1]...), append(remark, 0)...), 0x3B)
	for name, b := range map[string][]byte{"plain": body, "with a remark": loud} {
		out, err := Optimise("gif", b, Options{MaxWidth: 10, MaxHeight: 10})
		if err != nil {
			t.Fatal(name, err)
		}
		all, err := gif.DecodeAll(bytes.NewReader(out.Body))
		if err != nil || len(all.Image) != 3 {
			t.Errorf("%s: %v: of 3 pictures %d are left", name, err, len(all.Image))
		}
		if bytes.Contains(out.Body, []byte(private)) {
			t.Errorf("%s: what its file said is still in it", name)
		}
		if narrow, err := Renditions("gif", b, Options{}); err != nil || len(narrow) > 0 {
			t.Errorf("%s: a phone is given a copy that stands still: %v", name, err)
		}
	}
	var still bytes.Buffer
	if err := gif.Encode(&still, patterned(), nil); err != nil {
		t.Fatal(err)
	}
	if moves(still.Bytes()) || !moves(body) {
		t.Error("one picture moves, or three do not")
	}
	for n := range len(body) {
		moves(body[:n]) // cut anywhere, it answers
	}
}

// Whatever kind of picture it is, where it was taken does not stay in it.
func TestThePlaceGoesFromEveryKindThatCanHoldOne(t *testing.T) {
	part := func(name, s string) []byte {
		b := binary.LittleEndian.AppendUint32([]byte(name), uint32(len(s)))
		if b = append(b, s...); len(s)%2 == 1 {
			b = append(b, 0)
		}
		return b
	}
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBP"), part("VP8X", "\x0c\x00\x00\x00\x27\x00\x00\x17\x00\x00")...)
	webp = append(append(webp, part("VP8L", "drawing")...), part("EXIF", private)...)
	binary.LittleEndian.PutUint32(webp[4:8], uint32(len(webp)-8))

	// A JPEG browsers draw and nothing here can: its scan is of a kind that
	// is not read.
	var j bytes.Buffer
	if err := jpeg.Encode(&j, patterned(), nil); err != nil {
		t.Fatal(err)
	}
	odd := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(private) + 2)}, private...)
	odd = append(odd, j.Bytes()[2:]...)
	at := bytes.Index(odd, []byte{0xFF, 0xC0})
	odd[at+1] = 0xC9
	for format, body := range map[string][]byte{"webp": webp, "jpeg": odd} {
		out, err := Optimise(format, body, Options{})
		if err != nil {
			t.Fatal(format, err)
		}
		if bytes.Contains(out.Body, []byte(private)) || !out.StrippedMetadata || out.Now != len(out.Body) {
			t.Errorf("%s: where it was taken is still in it", format)
		}
		if kept, err := Optimise(format, body, Options{KeepMetadata: true}); err == nil && !bytes.Equal(kept.Body, body) {
			t.Errorf("%s: it was to be kept as it is", format)
		}
	}
}

// Half a picture is said to be half: it went in as "stored", and was grey
// from the middle down on the page.
func TestHalfAPictureIsNotTaken(t *testing.T) {
	for name, body := range map[string][]byte{"png": png(64, 64, true), "jpeg": asJPEG(t, photoImage(200, 200), 90)} {
		half := body[:len(body)*2/3]
		if _, err := Accept("a."+name, half, now); err != nil {
			t.Fatal(name, err) // its head is right, which is all Accept reads
		}
		if _, err := Optimise(name, half, Options{}); !errors.Is(err, ErrNotWhole) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Why a file was not taken is said to somebody who is no technician: what it
// is, and what to do next.
func TestAFileThatIsNotTakenIsSaidPlainly(t *testing.T) {
	jargon := regexp.MustCompile(`(?i)metadata|decod|parser|overflow|surface|entity|execut|magic|byte|xml\b|valid|brand|upload|megapixel|bomb|script`)
	big := png(30000, 30000, false)
	for name, c := range map[string]struct {
		body []byte
		says string
	}{
		"empty.png":       {nil, "empty"},
		"logo.svg":        {[]byte("<svg><script>1</script></svg>"), "PNG"},
		"letter.docx":     {[]byte("PK\x03\x04"), "PDF"},
		"letter.docx.pdf": {[]byte("%PDF-1.4\n%%EOF"), "one ending"},
		"all.zip":         {[]byte("PK\x03\x04"), "Open it first"},
		"game.exe":        {[]byte("MZ"), "program"},
		"page.html":       {[]byte("<html>"), "new page"},
		"old.bmp":         {[]byte("BM"), "JPG"},
		"IMG_1.HEIC":      {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "iPhone"},
		"IMG_2.jpg":       {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "iPhone"},
		"huge.png":        {big, "50 million"},
		"party.avi":       {[]byte("RIFF\x00\x00\x00\x00AVI LIST"), "MP4"},
		"party.WMV":       {[]byte("\x30\x26\xb2\x75\x8e\x66\xcf\x11"), "MP4"},
		"old phone":       {[]byte("\x00\x00\x00\x18ftyp3gp4\x00\x00\x00\x00"), "MP4"},
		"song.flac":       {[]byte("fLaC\x00\x00\x00\x22"), "MP3"},
		"words.png":       {[]byte("only words"), "no kind of file"},
		"torn.jpg":        {[]byte("\xff\xd8\xff\xe0nothing"), "broken"},
		"acts.pdf":        {[]byte("%PDF-1.4\n1 0 obj << /OpenAction 2 0 R /JavaScript (x) >>\n%%EOF"), "new PDF"},
		"heavy.png":       {append(png(4, 4, true), make([]byte, maxImage)...), "24 MB"},
	} {
		_, err := Accept(name, c.body, now)
		if err == nil {
			t.Errorf("%s was taken", name)
			continue
		}
		said := Plainly(name, c.body, err)
		if !strings.Contains(said, c.says) || !strings.HasSuffix(said, ".") {
			t.Errorf("%s: %q does not say %q (the reason is %v)", name, said, c.says, err)
		}
		if m := jargon.FindString(strings.ReplaceAll(said, "“"+name+"”", "")); m != "" {
			t.Errorf("%s: the word %q in %q", name, m, said)
		}
	}
	for ext := range refused {
		if said := refusedPlainly(ext); jargon.MatchString(said) {
			t.Errorf("%s: %s", ext, said)
		}
	}
	for _, err := range []error{ErrNotWhole, ErrSaysMore} {
		if said := Plainly("a.png", nil, err); jargon.MatchString(said) {
			t.Error(said)
		}
	}
}
