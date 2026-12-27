// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"sync"
)

// A picture somebody keeps in an app: what it shows, and nothing it says
// about them.
//
// Optimise is for a site's own library, where somebody chose the picture and
// may want its credit and its provenance kept. A photograph a member puts in
// a record is shown to the people the record is, and what a phone writes in
// one is where its owner was standing. So this one keeps the pixels alone,
// always: it is drawn again from them, a signed history and anything put
// after the picture's end included in what goes.

// Drawn is a picture after Plain.
type Drawn struct {
	Body          []byte
	Format        string
	Width, Height int
}

// ErrSaysMore is a picture that says more than it shows, in a format this
// cannot take it out of.
var ErrSaysMore = errors.New("holds details beside the picture, such as where it was taken, that cannot be taken out here: " +
	"save it as a JPEG and send that")

// drawing lets one picture be drawn again at a time: one of fifty million
// pixels takes a few hundred megabytes while it is.
var drawing sync.Mutex

// Plain is a picture the right way up, no wider or higher than side, with
// nothing in the file but the picture. A moving one is kept as its first
// frame. One that is not a picture is an error.
func Plain(format string, body []byte, side int) (Drawn, error) {
	switch format {
	case "jpeg", "png", "gif":
	case "webp":
		out, err := plainWebP(body)
		if err != nil {
			return Drawn{}, err
		}
		d := Drawn{Body: out, Format: format}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(out)); err == nil {
			d.Width, d.Height = cfg.Width, cfg.Height
		}
		return d, nil
	case "avif":
		for _, mark := range []string{"Exif", "application/rdf+xml", "http://ns.adobe.com"} {
			if bytes.Contains(body, []byte(mark)) {
				return Drawn{}, ErrSaysMore
			}
		}
		w, h, ok := avifSize(body)
		if !ok || w <= 0 || h <= 0 {
			return Drawn{}, errors.New("cannot be read as a picture: it does not say how large it is")
		}
		return Drawn{Body: body, Format: format, Width: w, Height: h}, nil
	default:
		return Drawn{}, fmt.Errorf("%s is not a picture", format)
	}
	drawing.Lock()
	defer drawing.Unlock()
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return Drawn{}, fmt.Errorf("cannot be read as a picture: %w", err)
	}
	// Made smaller before it is turned: the box is square, so either order
	// is the same picture, and this one turns far fewer pixels.
	img, _, _, _ = fit(img, side, side)
	img = applyOrientation(img, orientationOf(format, body))
	if format == "gif" {
		// Sixteen million colours made smaller do not go back into 256.
		format = "png"
	}
	out, format, err := encode(img, format, Options{JPEGQuality: 85})
	if err != nil {
		return Drawn{}, err
	}
	b := img.Bounds()
	return Drawn{Body: out, Format: format, Width: b.Dx(), Height: b.Dy()}, nil
}

// webpParts are the parts of a WebP file that are the picture. Any other,
// EXIF and XMP among them, says something about it.
var webpParts = map[string]bool{"VP8 ": true, "VP8L": true, "VP8X": true, "ALPH": true, "ANIM": true, "ANMF": true, "ICCP": true}

// plainWebP is a WebP file with only those parts, which nothing here can
// draw again.
func plainWebP(body []byte) ([]byte, error) {
	broken := errors.New("is not a whole WebP file")
	if len(body) < 12 || string(body[:4]) != "RIFF" || string(body[8:12]) != "WEBP" {
		return nil, broken
	}
	out := append([]byte(nil), body[:12]...)
	for at := 12; at < len(body); {
		if at+8 > len(body) {
			return nil, broken
		}
		n := int(binary.LittleEndian.Uint32(body[at+4 : at+8]))
		end := at + 8 + n
		if n < 0 || end < at || end > len(body) {
			return nil, broken
		}
		if name := string(body[at : at+4]); webpParts[name] {
			from := len(out)
			out = append(out, body[at:end]...)
			if name == "VP8X" && n > 0 {
				// Its first byte says which other parts there are: these
				// two bits are EXIF and XMP.
				out[from+8] &^= 0x0C
			}
			if n%2 == 1 {
				out = append(out, 0)
			}
		}
		at = end + n%2
	}
	if len(out) == 12 {
		return nil, broken
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out, nil
}

// IsPicture reports whether a format is one a browser draws.
func IsPicture(format string) bool { return formats[format].Kind == Image }
