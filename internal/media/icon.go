// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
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
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("cannot decode the picture: %w", err)
	}
	// As a rendition is: the rotation goes into the pixels.
	if turn := orientationOf(format, body); turn.Transforms() {
		img = applyOrientation(img, turn)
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
	var out bytes.Buffer
	enc := pngenc.Encoder{CompressionLevel: pngenc.BestCompression}
	if err := enc.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
