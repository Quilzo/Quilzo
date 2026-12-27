// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	pngenc "image/png"
)

// ErrNotResizable is a picture in a format this cannot decode and encode
// again (WebP: the standard library reads none).
var ErrNotResizable = errors.New("not a PNG, JPEG or GIF, so it cannot be made smaller here")

// Resizable says whether IconAt can make smaller copies of a picture in
// this format.
func Resizable(format string) bool {
	switch format {
	case "png", "jpeg", "gif":
		return true
	}
	return false
}

// IconAt is a square picture made size pixels on each side, as PNG.
//
// For the sizes a platform asks an installed site's icon at: Chrome's
// install criteria name an icon of 192 pixels and one of 512, and the site
// has one picture. Smaller copies only: a picture narrower than size is
// refused rather than enlarged, since an enlarged icon is a blurred one.
// PNG whatever the source, because an icon keeps its transparency.
func IconAt(format string, body []byte, size int) ([]byte, error) {
	if !Resizable(format) {
		return nil, ErrNotResizable
	}
	img, err := upright(format, body)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx() != b.Dy() {
		return nil, fmt.Errorf("it is %d×%d, not square", b.Dx(), b.Dy())
	}
	if b.Dx() < size {
		return nil, fmt.Errorf("it is %d pixels wide, narrower than %d", b.Dx(), size)
	}
	if resized, _, _, did := fit(img, size, size); did {
		img = resized
	}
	return iconPNG(img)
}

// iconShare is how much of a phone's icon the picture takes, in hundredths of
// its side: what the smallest shape a phone cuts, a circle, leaves whole of a
// square.
const iconShare = 60

// Framed says whether IconOn can make an icon of size from a picture this
// large without enlarging it.
func Framed(f File, size int) bool {
	return Resizable(f.Format) && max(f.Width, f.Height) >= size*iconShare/100
}

// IconOn is a picture in the middle of a square of size pixels, with nothing
// to see through: for a phone, which cuts its own shape out of an icon and
// puts black behind what is clear. The square is the colour of the picture's
// own corner, and behind where the corner is clear.
func IconOn(format string, body []byte, size int, behind color.Color) ([]byte, error) {
	if !Resizable(format) {
		return nil, ErrNotResizable
	}
	img, err := upright(format, body)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if _, _, _, a := img.At(b.Min.X, b.Min.Y).RGBA(); a == 0xffff {
		behind = img.At(b.Min.X, b.Min.Y)
	}
	if resized, _, _, did := fit(img, size*iconShare/100, size*iconShare/100); did {
		img, b = resized, resized.Bounds()
	}
	on := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(on, on.Bounds(), image.NewUniform(behind), image.Point{}, draw.Src)
	at := image.Pt((size-b.Dx())/2, (size-b.Dy())/2)
	draw.Draw(on, b.Sub(b.Min).Add(at), img, b.Min, draw.Over)
	return iconPNG(on)
}

// upright is the picture with its rotation, which a camera only notes, in
// the pixels, as a rendition's is.
func upright(format string, body []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("cannot decode the picture: %w", err)
	}
	if turn := orientationOf(format, body); turn.Transforms() {
		img = applyOrientation(img, turn)
	}
	return img, nil
}

func iconPNG(img image.Image) ([]byte, error) {
	var out bytes.Buffer
	enc := pngenc.Encoder{CompressionLevel: pngenc.BestCompression}
	if err := enc.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
