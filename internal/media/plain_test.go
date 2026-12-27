// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"testing"
)

// A photograph from a phone keeps nothing but what it shows: not where it
// was taken, not what was put after its end, and it is the right way up.
func TestAPlainPictureSaysNothingButWhatItShows(t *testing.T) {
	photo := append(jpegWithEXIF(t, 300, 200), []byte("37.42N 122.08W")...)
	d, err := Plain("jpeg", photo, 100)
	if err != nil {
		t.Fatal(err)
	}
	if hasMetadata("jpeg", d.Body) || bytes.Contains(d.Body, []byte("122.08W")) {
		t.Error("what the camera wrote is still in it")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(d.Body))
	if err != nil || max(cfg.Width, cfg.Height) != 100 || cfg.Width != d.Width || cfg.Height != d.Height {
		t.Errorf("it is %dx%d, said to be %dx%d: %v", cfg.Width, cfg.Height, d.Width, d.Height, err)
	}
}

func riff(parts ...[]byte) []byte {
	out := []byte("RIFF\x00\x00\x00\x00WEBP")
	for _, p := range parts {
		out = append(out, p...)
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

func part(name string, data []byte) []byte {
	out := append([]byte(name), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// A WebP cannot be drawn again here, so what is not the picture is cut out
// of it, and the file no longer says it is there.
func TestAPlainWebPLosesWhatItSaysOfItself(t *testing.T) {
	flags := []byte{0x0C | 0x10, 0, 0, 0, 9, 0, 0, 9, 0, 0}
	body := riff(part("VP8X", flags), part("VP8L", []byte{1, 2, 3}), part("EXIF", []byte("51.5N 0.1W")), part("XMP ", []byte("<x:me/>")))
	d, err := Plain("webp", body, 100)
	if err != nil {
		t.Fatal(err)
	}
	flags[0] = 0x10
	if want := riff(part("VP8X", flags), part("VP8L", []byte{1, 2, 3})); !bytes.Equal(d.Body, want) {
		t.Errorf("got  %q\nwant %q", d.Body, want)
	}
	for _, bad := range [][]byte{body[:len(body)-20], riff(), []byte("RIFF")} {
		if _, err := Plain("webp", bad, 100); err == nil {
			t.Errorf("a broken WebP of %d bytes was taken", len(bad))
		}
	}
}

func TestAnAVIFThatSaysMoreIsRefused(t *testing.T) {
	body, err := os.ReadFile("testdata/sample.avif")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Plain("avif", body, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := Plain("avif", append(body, "infe\x00Exif"...), 100); !errors.Is(err, ErrSaysMore) {
		t.Errorf("want it refused, got %v", err)
	}
	for _, bad := range [][]byte{nil, []byte("\x00\x00\x00\x1cftypavif"), body[:40]} {
		if _, err := Plain("avif", bad, 100); err == nil {
			t.Errorf("%d bytes that show nothing were taken for a picture", len(bad))
		}
	}
}
