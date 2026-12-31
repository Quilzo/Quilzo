// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	pngs "image/png"
	"strings"
	"testing"
)

const private = "Rajesh house 27.7172N"

func patterned() image.Image {
	m := image.NewPaletted(image.Rect(0, 0, 40, 24), color.Palette{color.Black, color.White, color.RGBA{200, 40, 40, 255}})
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7 % 3)
	}
	return m
}

func same(t *testing.T, a, b []byte) {
	t.Helper()
	x, _, err := image.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	y, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("it cannot be drawn any more: %v", err)
	}
	if x.Bounds() != y.Bounds() {
		t.Fatalf("%v became %v", x.Bounds(), y.Bounds())
	}
	for j := range x.Bounds().Dy() {
		for i := range x.Bounds().Dx() {
			if x.At(i, j) != y.At(i, j) {
				t.Fatalf("the picture changed at %d, %d", i, j)
			}
		}
	}
}

func TestAPictureGoesWithoutWhatItsFileSays(t *testing.T) {
	var j, p, g bytes.Buffer
	if err := jpeg.Encode(&j, patterned(), nil); err != nil {
		t.Fatal(err)
	}
	if err := pngs.Encode(&p, patterned()); err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(&g, &gif.GIF{Image: []*image.Paletted{patterned().(*image.Paletted), patterned().(*image.Paletted)}, Delay: []int{5, 5}}); err != nil {
		t.Fatal(err)
	}
	seg := func(mark byte, s string) []byte {
		return append([]byte{0xFF, mark, byte((len(s) + 2) >> 8), byte(len(s) + 2)}, s...)
	}
	loud := append([]byte{0xFF, 0xD8}, seg(0xE1, "http://ns.adobe.com/xap/1.0/\x00"+private)...)
	loud = append(loud, seg(0xEB, "JP"+private)...)
	loud = append(loud, seg(0xED, private)...)
	loud = append(loud, seg(0xFE, private)...)
	loud = append(loud, seg(0xE2, "ICC_PROFILE\x00\x01\x01colours")...)
	loud = append(append(loud, j.Bytes()[2:]...), private...)

	chunk := func(name, s string) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(s)))
		b = append(append(b, name...), s...)
		return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE([]byte(name+s)))
	}
	at := 33 // after the header
	loudPNG := append([]byte(nil), p.Bytes()[:at]...)
	for _, n := range []string{"tEXt", "zTXt", "iTXt", "eXIf", "caBX", "tIME", "prVt"} {
		loudPNG = append(loudPNG, chunk(n, private)...)
	}
	loudPNG = append(append(loudPNG, p.Bytes()[at:]...), private...)

	head := 13
	if g.Bytes()[10]&0x80 != 0 {
		head += 3 << (g.Bytes()[10]&7 + 1)
	}
	loudGIF := append([]byte(nil), g.Bytes()[:head]...)
	loudGIF = append(append(append(loudGIF, 0x21, 0xFE, byte(len(private))), private...), 0)
	loudGIF = append(append(append(append(append(loudGIF, 0x21, 0xFF, 11), "XMP DataXMP"...), byte(len(private))), private...), 0)
	loudGIF = append(loudGIF, g.Bytes()[head:]...)

	for format, body := range map[string][]byte{"jpeg": loud, "png": loudPNG, "gif": loudGIF} {
		if !bytes.Contains(body, []byte(private)) {
			t.Fatalf("%s: the test says nothing", format)
		}
		out, err := Bare(format, body, "")
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if bytes.Contains(out, []byte(private)) {
			t.Errorf("%s still says it", format)
		}
		same(t, body, out)
		twice, err := Bare(format, out, "")
		if err != nil || !bytes.Equal(twice, out) {
			t.Errorf("%s: a second time is another file: %v", format, err)
		}
		for _, n := range []int{3, len(body) / 3, len(body) / 2} {
			if out, err := Bare(format, body[:n], ""); err == nil && format != "jpeg" {
				t.Errorf("%s cut at %d went through as %d bytes", format, n, len(out))
			}
		}
		if format == "gif" {
			if n, err := gif.DecodeAll(bytes.NewReader(out)); err != nil || len(n.Image) != 2 || n.LoopCount != 0 {
				t.Errorf("the moving picture stopped: %v", err)
			}
			continue
		}
		marked, err := Bare(format, body, "http://cv.iptc.org/newscodes/digitalsourcetype/trainedAlgorithmicMedia")
		if err != nil || !strings.Contains(string(marked), "digitalsourcetype/trainedAlgorithmicMedia") || bytes.Contains(marked, []byte(private)) {
			t.Errorf("%s made by a model does not say so, or says more: %v", format, err)
		}
		same(t, body, marked)
	}
	if !bytes.Contains(must(Bare("jpeg", loud, "")), []byte("ICC_PROFILE")) {
		t.Error("the colours' own profile went with the rest")
	}
	if s := sayMade(`x"/><script>AlgorithmicMedia`); s != "" {
		t.Errorf("a source type wrote %q", s)
	}
}

func must(b []byte, _ error) []byte { return b }

func FuzzBare(f *testing.F) {
	for _, format := range []string{"jpeg", "png", "gif", "webp", "avif"} {
		f.Add(format, []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xda\x00\x02\x00\xff\xd9"))
		f.Add(format, []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"))
		f.Add(format, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x00IEND\xaeB`\x82"))
	}
	f.Fuzz(func(t *testing.T, format string, body []byte) {
		if out, err := Bare(format, body, "trainedAlgorithmicMedia"); err == nil && len(out) == 0 {
			t.Error("nothing came back and nothing was said")
		}
	})
}
