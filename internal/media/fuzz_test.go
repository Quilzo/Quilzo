// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"image"
	jpegenc "image/jpeg"
	pngenc "image/png"
	"testing"
	"time"
)

// Every accepted format is decoded rather than sniffed, which means image
// decoders, container parsers and a PDF scanner all see attacker bytes.
func FuzzAccept(f *testing.F) {
	f.Add("photo.png", png(4, 4, true))
	f.Add("doc.pdf", pdf(""))
	f.Add("a.mp4", append([]byte{0, 0, 0, 0x18}, []byte("ftypisom")...))
	f.Add("x.wav", []byte("RIFF\x00\x00\x00\x00WAVE"))
	f.Add("x.txt", []byte("hello"))
	f.Add("x.csv", []byte("a,b\n1,2\n"))
	f.Add("", []byte{})

	now := time.Unix(1786000000, 0)
	f.Fuzz(func(t *testing.T, name string, body []byte) {
		fl, err := Accept(name, body, now)
		if err != nil {
			return
		}
		// Anything accepted must have a usable identity and a bounded name.
		if len(fl.ID) != 64 {
			t.Errorf("accepted %q with id %q", name, fl.ID)
		}
		if fl.Name == "" {
			t.Errorf("accepted %q with an empty display name", name)
		}
		d := fl.DownloadName()
		for _, bad := range []string{"/", "\\", "..", "\x00", "\n", "\r", `"`} {
			if contains(d, bad) {
				t.Errorf("download name %q contains %q", d, bad)
			}
		}
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A picture that was taken can be asked for smaller, turned and cut, in
// whatever shape its bytes have: made, and no larger than was asked for, or
// refused.
func FuzzEdit(f *testing.F) {
	picture := image.NewRGBA(image.Rect(0, 0, 9, 7))
	var asJPEG, asPNG bytes.Buffer
	if err := errors.Join(jpegenc.Encode(&asJPEG, picture, nil), pngenc.Encode(&asPNG, picture)); err != nil {
		f.Fatal(err)
	}
	f.Add(asPNG.Bytes(), 0.1, 0.1, 0.5, 0.5, 90, "16:9", "across", 5, 5)
	f.Add(asJPEG.Bytes(), -1.0, 0.0, 1e300, 1e300, 180, "1:0", "down", 0, 3)
	f.Add(asPNG.Bytes(), 0.999, 0.0, 1e-9, 1.0, 45, "99999999999:1", "", 1, 1)
	now := time.Unix(1786000000, 0)
	f.Fuzz(func(t *testing.T, body []byte, x, y, w, h float64, turn int, aspect, flip string, mw, mh int) {
		fl, err := Accept("a", body, now)
		if err != nil || fl.Kind != Image || len(body) > 1<<20 || fl.Width*fl.Height > 1<<20 {
			return
		}
		_, _, _ = Probe(fl.Format, body)
		_ = CarriesProvenance(fl.Format, body)
		if out, err := IconAt(fl.Format, body, min(max(mw, 1), 512)); err == nil && len(out) == 0 {
			t.Error("an icon of nothing")
		}
		opt := Options{MaxWidth: max(mw, 0) % 4096, MaxHeight: max(mh, 0) % 4096}
		edits := []Edit{{Turn: turn, Flip: flip, Aspect: aspect}, {Crop: &Box{X: x, Y: y, W: w, H: h}, Grey: true}}
		for _, e := range edits {
			out, err := Derive(fl.Format, body, e, nil, opt)
			if err != nil {
				continue
			}
			if opt.MaxWidth > 0 && out.Width > opt.MaxWidth || opt.MaxHeight > 0 && out.Height > opt.MaxHeight || out.Width < 1 || out.Height < 1 {
				t.Errorf("%dx%d for %+v", out.Width, out.Height, opt)
			}
			if got, err := Accept("a", out.Body, now); err != nil || got.Width != out.Width || got.Height != out.Height {
				t.Errorf("what was made is not a picture of %dx%d: %+v %v", out.Width, out.Height, got, err)
			}
		}
		_, _ = Optimise(fl.Format, body, opt)
	})
}

// Whatever a member's photograph is, it is kept as a picture no larger than
// asked for that says nothing beside what it shows, or refused.
func FuzzPlain(f *testing.F) {
	f.Add(0, png(4, 4, true))
	f.Add(1, []byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II*\x00\xff\xd9"))
	f.Add(2, []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"))
	f.Add(3, []byte("RIFF\x1a\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00EXIF\x04\x00\x00\x00home"))
	f.Add(4, []byte("\x00\x00\x00\x1cftypavif"))
	formats := []string{"png", "jpeg", "gif", "webp", "avif"}
	f.Fuzz(func(t *testing.T, n int, body []byte) {
		if len(body) > 1<<20 {
			return
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(body)); err == nil && cfg.Width*cfg.Height > 4_000_000 {
			return // a large one is only slow here
		}
		format := formats[(n%len(formats)+len(formats))%len(formats)]
		d, err := Plain(format, body, 64)
		if err != nil {
			return
		}
		if len(d.Body) == 0 || format != "webp" && format != "avif" && (d.Width > 64 || d.Height > 64) {
			t.Fatalf("a %s of %d by %d in %d bytes", d.Format, d.Width, d.Height, len(d.Body))
		}
		if format == "webp" && (bytes.Contains(d.Body, []byte("EXIF")) || bytes.Contains(d.Body, []byte("XMP "))) && !bytes.Contains(body, []byte("VP8")) {
			t.Fatal("it still says more than it shows")
		}
	})
}
