// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package appicon draws an icon for an app that has none: the first letter
// of its name, on its own colour.
//
// A browser installs a site only when it has a square picture of 144 pixels
// or more to put on the launcher, so an app with no picture could not be
// installed at all, and finding one was a step before the first try. The
// letters are drawn here, as strokes with round ends, because the standard
// library has no font to draw one with; a picture somebody chooses takes the
// place of all of this.
package appicon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Shape is what is cut away from the square.
type Shape int

const (
	// Rounded has round corners and nothing behind them: a browser's tab,
	// and a computer's launcher.
	Rounded Shape = iota
	// Square fills the whole of it, for a phone that cuts its own shape.
	Square
	// Letter is the letter alone with nothing behind it, for a phone that
	// colours every icon to match its wallpaper: only where it is matters.
	Letter
)

// Icon is a letter on a colour.
type Icon struct {
	glyph string
	bg    color.NRGBA
}

// fallback is the colour of an icon whose app names none that can be read.
var fallback = color.NRGBA{R: 0x0b, G: 0x57, B: 0xd0, A: 0xff}

// For is the icon of an app called name whose colour is colour, as #rgb or
// #rrggbb.
func For(name, colour string) Icon {
	bg, ok := Hex(colour)
	if !ok {
		bg = fallback
	}
	return Icon{glyph: glyphOf(name), bg: bg}
}

// glyphOf is the strokes of a name's first letter or digit, and a plain mark
// for one in a script that is not drawn here.
func glyphOf(name string) string {
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			continue
		}
		r = unicode.ToUpper(r)
		for base, same := range alike {
			if strings.ContainsRune(same, r) {
				r = base
				break
			}
		}
		if g, ok := glyphs[r]; ok {
			return g
		}
		break
	}
	return mark
}

// alike is the letters drawn as another: those with an accent, and those of
// Greek and Cyrillic that have the shape of a Latin one.
var alike = map[rune]string{
	'A': "ÀÁÂÃÄÅĀĂĄǍΑА", 'B': "ΒВ", 'C': "ÇĆĈĊČС", 'D': "ĎĐ", 'E': "ÈÉÊËĒĔĖĘĚΕЕЁ", 'G': "ĜĞĠĢ",
	'H': "ĤĦΗН", 'I': "ÌÍÎÏĨĪĬĮİΙІЇ", 'J': "ĴЈ", 'K': "ĶΚК", 'L': "ĹĻĽŁ", 'M': "ΜМ", 'N': "ÑŃŅŇΝ",
	'O': "ÒÓÔÕÖØŌŎŐΟО", 'P': "ΡР", 'R': "ŔŖŘ", 'S': "ŚŜŞŠȘЅ", 'T': "ŢŤŦȚΤТ", 'U': "ÙÚÛÜŨŪŬŮŰŲ",
	'W': "ŴẀẂẄ", 'X': "ΧХ", 'Y': "ÝŶŸΥ", 'Z': "ŹŻŽΖ",
}

// mark is what an app whose name starts in another script is given.
const mark = "M5,0 C7.761,0 10,2.239 10,5 C10,7.761 7.761,10 5,10 C2.239,10 0,7.761 0,5 C0,2.239 2.239,0 5,0 M5,5 L5,5"

// glyphs are the letters and digits, ten units high from the top, as lines
// (M, L) and curves (C).
var glyphs = map[rune]string{
	'A': "M0,10 L4,0 L8,10 M1.5,6.7 L6.5,6.7",
	'B': "M0,0 L0,10 M0,0 L3.6,0 C5.2,0 6.2,1 6.2,2.4 C6.2,3.8 5.2,4.8 3.6,4.8 L0,4.8 M3.6,4.8 C5.7,4.8 6.9,5.8 6.9,7.4 C6.9,9 5.7,10 3.6,10 L0,10",
	'C': "M8.536,1.464 C7.598,0.527 6.326,0 5,0 C2.239,0 0,2.239 0,5 C0,7.761 2.239,10 5,10 C6.326,10 7.598,9.473 8.536,8.536",
	'D': "M0,0 L0,10 M0,0 L3,0 C5.9,0 8,2.1 8,5 C8,7.9 5.9,10 3,10 L0,10",
	'E': "M6,0 L0,0 L0,10 L6,10 M0,5 L5.2,5",
	'F': "M6,0 L0,0 L0,10 M0,5 L5.2,5",
	'G': "M8.536,1.464 C7.598,0.527 6.326,0 5,0 C2.239,0 0,2.239 0,5 C0,7.761 2.239,10 5,10 C7.761,10 9.8,7.9 9.8,5.4 L5.8,5.4",
	'H': "M0,0 L0,10 M7.4,0 L7.4,10 M0,4.9 L7.4,4.9",
	'I': "M0,0 L0,10",
	'J': "M5,0 L5,7 C5,8.9 3.9,10 2.4,10 C1.2,10 0.4,9.4 0,8.4",
	'K': "M0,0 L0,10 M6.6,0 L0,6.4 M2.4,4.2 L6.9,10",
	'L': "M0,0 L0,10 L5.6,10",
	'M': "M0,10 L0,0 L4.6,6.6 L9.2,0 L9.2,10",
	'N': "M0,10 L0,0 L7.4,10 L7.4,0",
	'O': "M5,0 C7.761,0 10,2.239 10,5 C10,7.761 7.761,10 5,10 C2.239,10 0,7.761 0,5 C0,2.239 2.239,0 5,0",
	'P': "M0,10 L0,0 L3.6,0 C5.5,0 6.7,1.2 6.7,2.9 C6.7,4.6 5.5,5.8 3.6,5.8 L0,5.8",
	'Q': "M5,0 C7.761,0 10,2.239 10,5 C10,7.761 7.761,10 5,10 C2.239,10 0,7.761 0,5 C0,2.239 2.239,0 5,0 M6.4,6.6 L9.8,10",
	'R': "M0,10 L0,0 L3.6,0 C5.5,0 6.7,1.2 6.7,2.9 C6.7,4.6 5.5,5.8 3.6,5.8 L0,5.8 M3.6,5.8 L6.9,10",
	'S': "M6.3,1.6 C5.7,0.6 4.6,0 3.3,0 C1.5,0 0.3,1 0.3,2.5 C0.3,4 1.5,4.5 3.4,4.9 C5.4,5.3 6.7,6 6.7,7.5 C6.7,9 5.4,10 3.4,10 C1.8,10 0.6,9.3 0,8.2",
	'T': "M0,0 L7.4,0 M3.7,0 L3.7,10",
	'U': "M0,0 L0,6.3 C0,8.6 1.5,10 3.7,10 C5.9,10 7.4,8.6 7.4,6.3 L7.4,0",
	'V': "M0,0 L4,10 L8,0",
	'W': "M0,0 L2.9,10 L5.8,1.4 L8.7,10 L11.6,0",
	'X': "M0,0 L7,10 M7,0 L0,10",
	'Y': "M0,0 L3.7,5.2 L7.4,0 M3.7,5.2 L3.7,10",
	'Z': "M0,0 L6.8,0 L0,10 L6.8,10",
	'0': "M3.4,0 C5.5,0 6.8,1.9 6.8,5 C6.8,8.1 5.5,10 3.4,10 C1.3,10 0,8.1 0,5 C0,1.9 1.3,0 3.4,0",
	'1': "M0,1.8 L2.6,0 L2.6,10",
	'2': "M0.2,2.6 C0.3,1 1.5,0 3.2,0 C5,0 6.2,1.1 6.2,2.7 C6.2,4 5.4,5 4.2,6.2 L0,10 L6.4,10",
	'3': "M0.3,1.3 C0.9,0.5 1.9,0 3.1,0 C4.9,0 6,1 6,2.5 C6,3.9 4.9,4.8 3.2,4.8 L2.4,4.8 M3.2,4.8 C5.1,4.8 6.4,5.8 6.4,7.4 C6.4,9 5.1,10 3.1,10 C1.6,10 0.5,9.4 0,8.3",
	'4': "M4.8,10 L4.8,0 L0,7 L6.6,7",
	'5': "M5.8,0 L1,0 L0.5,4.6 C1.2,4 2.1,3.7 3.1,3.7 C5.1,3.7 6.4,4.9 6.4,6.8 C6.4,8.7 5,10 3,10 C1.6,10 0.5,9.4 0,8.5",
	'6': "M5.2,0 C3,1.6 0,4 0,6.8 C0,8.7 1.3,10 3.2,10 C5.1,10 6.4,8.7 6.4,6.9 C6.4,5.1 5.1,3.9 3.3,3.9 C2,3.9 0.8,4.6 0.3,5.7",
	'7': "M0,0 L6.4,0 L2.4,10",
	'8': "M3.3,4.7 C1.6,4.7 0.5,3.8 0.5,2.35 C0.5,0.9 1.6,0 3.3,0 C5,0 6.1,0.9 6.1,2.35 C6.1,3.8 5,4.7 3.3,4.7 C1.3,4.7 0,5.7 0,7.35 C0,9 1.3,10 3.3,10 C5.3,10 6.6,9 6.6,7.35 C6.6,5.7 5.3,4.7 3.3,4.7",
	'9': "M1.2,10 C3.4,8.4 6.4,6 6.4,3.2 C6.4,1.3 5.1,0 3.2,0 C1.3,0 0,1.3 0,3.1 C0,4.9 1.3,6.1 3.1,6.1 C4.4,6.1 5.6,5.4 6.1,4.3",
}

type point struct{ x, y float64 }

type line struct{ a, b point }

// strokes is a glyph as straight lines, its curves cut into short ones.
func strokes(d string) []line {
	var out []line
	var at point
	fields := strings.Fields(d)
	read := func(s string) point {
		x, y, _ := strings.Cut(strings.TrimLeft(s, "MLC"), ",")
		px, _ := strconv.ParseFloat(x, 64)
		py, _ := strconv.ParseFloat(y, 64)
		return point{px, py}
	}
	for i := 0; i < len(fields); i++ {
		p := read(fields[i])
		switch fields[i][0] {
		case 'M':
			at = p
		case 'L':
			out = append(out, line{at, p})
			at = p
		case 'C':
			c1, c2, to := p, read(fields[i+1]), read(fields[i+2])
			i += 2
			const cuts = 16
			from := at
			for k := 1; k <= cuts; k++ {
				t := float64(k) / cuts
				u := 1 - t
				a, b, c, e := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
				q := point{float64(a*from.x) + float64(b*c1.x) + float64(c*c2.x) + float64(e*to.x),
					float64(a*from.y) + float64(b*c1.y) + float64(c*c2.y) + float64(e*to.y)}
				out = append(out, line{at, q})
				at = q
			}
		}
	}
	return out
}

// distance is how far p is from the line.
func (l line) distance(p point) float64 {
	dx, dy := l.b.x-l.a.x, l.b.y-l.a.y
	t := 0.0
	if n := float64(dx*dx) + float64(dy*dy); n > 0 {
		t = math.Max(0, math.Min(1, (float64((p.x-l.a.x)*dx)+float64((p.y-l.a.y)*dy))/n))
	}
	return math.Hypot(p.x-l.a.x-float64(t*dx), p.y-l.a.y-float64(t*dy))
}

// PNG is the icon, size pixels square.
func (ic Icon) PNG(size int, shape Shape) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ls := strokes(ic.glyph)
	var wide float64
	for _, l := range ls {
		wide = math.Max(wide, math.Max(l.a.x, l.b.x))
	}
	// The letter is 46 parts in 100 high, which leaves it whole inside the
	// middle four fifths, whatever shape a phone cuts.
	n := float64(size)
	unit := n * 0.046
	left, top := (n-float64(wide*unit))/2, (n-float64(10*unit))/2
	half := unit * 0.92
	ink := ic.ink()
	corner := n * 0.225
	if shape != Rounded {
		corner = 0
	}
	light, dark := mix(ic.bg, 0xff, 0.14), mix(ic.bg, 0x00, 0.14)
	for y := range size {
		for x := range size {
			px, py := float64(x)+0.5, float64(y)+0.5
			c := between(light, dark, (px+py)/(2*n))
			on := 0.0
			// Near the letter only: the rest is the plain colour.
			if px > left-2*half && px < n-left+2*half && py > top-2*half && py < n-top+2*half {
				p := point{(px - left) / unit, (py - top) / unit}
				near := math.Inf(1)
				for _, l := range ls {
					near = math.Min(near, l.distance(p))
				}
				if on = cover(half - float64(near*unit)); on > 0 && shape != Letter {
					c = between(c, ink, on)
				}
			}
			if shape == Letter {
				c = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: uint8(math.Round(255 * on))}
			} else {
				c.A = uint8(math.Round(255 * cover(-outside(px, py, n, corner))))
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img) // a bytes.Buffer takes everything
	return b.Bytes()
}

// cover is how much of a pixel is inside an edge d pixels away from its
// middle, d counted positive on the inside.
func cover(d float64) float64 { return math.Max(0, math.Min(1, d+0.5)) }

// outside is how far a pixel is outside a square of n with round corners,
// and less than nothing inside it.
func outside(x, y, n, corner float64) float64 {
	qx, qy := math.Abs(x-n/2)-(n/2-corner), math.Abs(y-n/2)-(n/2-corner)
	if corner == 0 {
		return -1
	}
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - corner
}

// ink is white, or near black on a colour too light for it.
func (ic Icon) ink() color.NRGBA {
	if 1.05/(luminance(mix(ic.bg, 0xff, 0.14))+0.05) >= 3 {
		return color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	}
	return color.NRGBA{R: 0x1f, G: 0x1f, B: 0x1f, A: 0xff}
}

// luminance is WCAG's relative luminance.
func luminance(c color.NRGBA) float64 {
	f := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
}

func mix(c color.NRGBA, to uint8, part float64) color.NRGBA {
	return between(c, color.NRGBA{R: to, G: to, B: to, A: 0xff}, part)
}

// between mixes two colours. The product is rounded by itself, here and above:
// some processors multiply and add in one step with other last digits, and an
// icon made on them had other bytes.
func between(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + float64((float64(y)-float64(x))*t))) }
	return color.NRGBA{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 0xff}
}

// Hex is a colour written as #rgb or #rrggbb.
func Hex(s string) (color.NRGBA, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if len(s) != 6 || err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 0xff}, true
}
