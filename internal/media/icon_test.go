// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"image"
	"strings"
	"testing"
)

// An icon is made at a size from a square picture at least that large,
// as a PNG; a picture that is not square, too small or not one this can
// read is refused with why.
func TestAnIconIsMadeAtASizeFromASquarePicture(t *testing.T) {
	for _, c := range []struct {
		w, h, size int
		says       string
	}{
		{600, 600, 192, ""},
		{512, 512, 512, ""},
		{800, 600, 192, "800×600, not square"},
		{100, 100, 144, "100 pixels wide, narrower than 144"},
	} {
		b, err := IconAt("png", markedPNG(t, c.w, c.h), c.size)
		if c.says != "" {
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%dx%d at %d: %v, want %q", c.w, c.h, c.size, err, c.says)
			}
			continue
		}
		img, format, err := image.Decode(bytes.NewReader(b))
		if err != nil || format != "png" || img.Bounds().Dx() != c.size || img.Bounds().Dy() != c.size {
			t.Errorf("%dx%d at %d: %s %v %v", c.w, c.h, c.size, format, img.Bounds(), err)
		}
	}
	if _, err := IconAt("webp", markedPNG(t, 600, 600), 192); !errors.Is(err, ErrNotResizable) {
		t.Errorf("a WebP was made smaller: %v", err)
	}
	if _, err := IconAt("png", []byte("not a picture"), 192); err == nil {
		t.Error("what is not a picture was made an icon")
	}
}
