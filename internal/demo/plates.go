// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"slices"
	"sync"
)

// The shop's pictures. They are drawn when the example is put in rather than
// carried in every copy of the program, where they were a twentieth of what
// people download. Drawings, and said to be: a shop full of convincing pictures
// of things nobody made would be a demonstration that lies about what it is.
//
// Each is a few shapes on a table lit from the upper left. A shape is the
// distance from a point to its edge, so an edge is smooth and a shadow is soft
// at any size.

const plateSize = 800

type (
	rgb   [3]float64
	point struct{ x, y float64 }
	// shape is how far outside a point is; less than nothing is inside.
	shape func(point) float64
)

func box(cx, cy, w, h, round float64) shape {
	return func(p point) float64 {
		dx, dy := math.Abs(p.x-cx)-w/2+round, math.Abs(p.y-cy)-h/2+round
		return math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - round
	}
}

func circle(cx, cy, r float64) shape {
	return func(p point) float64 { return math.Hypot(p.x-cx, p.y-cy) - r }
}

// taper is a line from a to b, ra thick at one end and rb at the other.
func taper(a, b point, ra, rb float64) shape {
	return func(p point) float64 {
		dx, dy := b.x-a.x, b.y-a.y
		t := min(max(((p.x-a.x)*dx+(p.y-a.y)*dy)/(dx*dx+dy*dy), 0), 1)
		return math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy) - ra - t*(rb-ra)
	}
}

func without(a, b shape) shape { return func(p point) float64 { return max(a(p), -b(p)) } }

// turned is a shape turned about a point, in degrees.
func turned(s shape, cx, cy, by float64) shape {
	sin, cos := math.Sincos(by * math.Pi / 180)
	return func(p point) float64 {
		x, y := p.x-cx, p.y-cy
		return s(point{cx + x*cos + y*sin, cy - x*sin + y*cos})
	}
}

// layer is one shape and how it looks: from one colour at the top to another at
// the bottom, and how high it stands, which is how far its shadow falls.
type layer struct {
	at       shape
	from, to rgb
	high     float64
}

func hsl(h, s, l float64) rgb {
	f := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		return l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1))
	}
	return rgb{f(0), f(8), f(4)}
}

func (a rgb) to(b rgb, t float64) rgb {
	t = min(max(t, 0), 1)
	return rgb{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, a[2] + (b[2]-a[2])*t}
}

// plates are the pictures by name: the hue of the table, and what lies on it.
var plates = map[string]struct {
	hue   float64
	drawn func(hue float64) []layer
}{
	"notebook-linen":       {28, notebook(330, 450, 26)},
	"notebook-pocket":      {186, notebook(270, 370, 186)},
	"pen-brass":            {44, pen},
	"pen-copper":           {16, pen},
	"cards-correspondence": {152, cards(true)},
	"cards-plain":          {214, cards(false)},
	"box-archive":          {128, carton(true)},
	"box-desk":             {264, carton(false)},
	"tape-gummed":          {352, roll},
	"ink-walnut":           {24, bottle},
	"ink-indigo":           {234, bottle},
	"blotter-desk":         {88, blotter},
}

var paper, shade = rgb{0.985, 0.975, 0.955}, rgb{0.90, 0.885, 0.86}

func notebook(w, h, hue float64) func(float64) []layer {
	return func(float64) []layer {
		cover, dark := hsl(hue, 0.42, 0.40), hsl(hue, 0.45, 0.30)
		at := func(s shape) shape { return turned(s, 400, 400, -7) }
		left, top := 400-w/2, 400-h/2
		return []layer{
			{at(box(408, 408, w, h, 14)), shade, paper, 26},                   // the pages, under the cover
			{at(box(400, 400, w, h, 16)), cover, hsl(hue, 0.44, 0.35), 5},     // the cover
			{at(box(left+22, 400, 44, h, 14)), dark, dark, 0},                 // the spine
			{at(box(400+22, top+h*0.27, w*0.52, h*0.20, 6)), paper, shade, 2}, // a label
			{at(box(400+22, top+h*0.25, w*0.34, 5, 2)), dark, dark, 0},
			{at(box(400+22, top+h*0.29, w*0.24, 5, 2)), dark, dark, 0},
			{at(box(400+w/2-34, 400, 9, h, 2)), dark, dark, 2}, // the band
		}
	}
}

func pen(hue float64) []layer {
	metal, light, dark := hsl(hue, 0.55, 0.50), hsl(hue, 0.65, 0.76), hsl(hue, 0.50, 0.28)
	at := func(x, y float64) point { return point{400 + x, 400 + y} }
	return []layer{
		{taper(at(-196, 196), at(150, -150), 21, 21), metal, dark, 26},                           // the barrel
		{taper(at(-196, 188), at(146, -154), 6, 6), light, light, 0},                             // the light along it
		{taper(at(150, -150), at(212, -212), 17, 7), dark, hsl(hue, 0.4, 0.2), 0},                // the grip
		{taper(at(212, -212), at(246, -246), 7, 1.5), light, metal, 0},                           // the nib
		{taper(at(-26, 0), at(0, 26), 5, 5), dark, dark, 0},                                      // the ring
		{taper(at(-176, 150), at(-62, 36), 5, 5), light, metal, 6},                               // the clip
		{taper(at(-204, 204), at(-196, 196), 22, 22), dark, hsl(hue, 0.45, 0.22), 0},             // the end
		{taper(at(-206, 192), at(-198, 184), 5, 5), light.to(dark, 0.4), light.to(dark, 0.4), 0}, // its light
	}
}

func cards(ruled bool) func(float64) []layer {
	return func(hue float64) []layer {
		ink, l := hsl(hue, 0.40, 0.38), []layer{
			{turned(box(414, 436, 420, 280, 8), 400, 420, 9), hsl(hue, 0.30, 0.62), hsl(hue, 0.32, 0.52), 20}, // an envelope
			{turned(box(400, 412, 410, 270, 6), 400, 400, 3), shade, shade, 10},
		}
		at := func(s shape) shape { return turned(s, 400, 400, -5) }
		l = append(l, layer{at(box(396, 390, 410, 270, 6)), paper, rgb{0.96, 0.945, 0.92}, 10},
			layer{at(without(box(396, 390, 378, 238, 4), box(396, 390, 370, 230, 3))), ink, ink, 0})
		if ruled {
			l = append(l, layer{at(box(396, 370, 290, 4, 2)), ink, ink, 0}, layer{at(box(396, 412, 290, 4, 2)), ink, ink, 0})
		}
		return l
	}
}

func carton(slot bool) func(float64) []layer {
	return func(hue float64) []layer {
		l := []layer{
			{box(400, 452, 420, 270, 10), hsl(hue, 0.28, 0.46), hsl(hue, 0.32, 0.36), 34},
			{box(400, 336, 444, 96, 10), hsl(hue, 0.28, 0.56), hsl(hue, 0.28, 0.48), 12}, // the lid
		}
		if slot {
			return append(l, layer{box(400, 470, 168, 84, 6), hsl(hue, 0.30, 0.26), hsl(hue, 0.30, 0.26), 0},
				layer{box(400, 471, 152, 68, 3), paper, shade, 0},
				layer{box(400, 462, 96, 5, 2), hsl(hue, 0.2, 0.55), hsl(hue, 0.2, 0.55), 0},
				layer{box(400, 480, 64, 5, 2), hsl(hue, 0.2, 0.55), hsl(hue, 0.2, 0.55), 0})
		}
		return append(l, layer{box(400, 400, 92, 40, 20), paper, shade, 4}) // a ribbon to lift it by
	}
}

func roll(hue float64) []layer {
	tape := hsl(hue, 0.55, 0.36)
	return []layer{
		{turned(box(540, 520, 300, 104, 4), 400, 400, 8), tape.to(rgb{1, 1, 1}, 0.10), tape, 14}, // the loose end
		{without(circle(380, 380, 188), circle(380, 380, 92)), tape.to(rgb{1, 1, 1}, 0.16), hsl(hue, 0.58, 0.28), 30},
		{without(circle(380, 380, 150), circle(380, 380, 147)), hsl(hue, 0.5, 0.27), hsl(hue, 0.5, 0.27), 0},
		{without(circle(380, 380, 122), circle(380, 380, 119)), hsl(hue, 0.5, 0.27), hsl(hue, 0.5, 0.27), 0},
		{without(circle(380, 380, 96), circle(380, 380, 78)), hsl(34, 0.36, 0.68), hsl(34, 0.36, 0.56), 0}, // the core
	}
}

func bottle(hue float64) []layer {
	ink := hsl(hue, 0.55, 0.20)
	return []layer{
		{box(400, 462, 300, 270, 44), hsl(hue, 0.24, 0.80), hsl(hue, 0.26, 0.66), 36}, // the glass
		{box(400, 482, 262, 212, 30), hsl(hue, 0.52, 0.30), ink, 0},                   // the ink in it
		{box(400, 318, 128, 40, 8), hsl(hue, 0.24, 0.76), hsl(hue, 0.24, 0.62), 0},    // the neck
		{box(400, 262, 172, 96, 14), rgb{0.22, 0.21, 0.21}, rgb{0.11, 0.105, 0.11}, 10},
		{box(400, 500, 188, 118, 6), paper, shade, 2}, // the label
		{box(400, 484, 108, 7, 3), ink, ink, 0}, {box(400, 510, 72, 5, 2), ink, ink, 0},
		{box(276, 450, 9, 170, 4), rgb{1, 1, 1}, hsl(hue, 0.20, 0.84), 0}, // the light on it
	}
}

func blotter(hue float64) []layer {
	cloth, dark := hsl(hue, 0.26, 0.44), hsl(hue, 0.30, 0.30)
	return []layer{
		{box(400, 410, 560, 380, 12), dark, dark, 26},
		{box(400, 410, 520, 356, 4), cloth, hsl(hue, 0.26, 0.38), 0},
		{turned(box(410, 400, 250, 190, 3), 410, 400, -4), paper, shade, 8}, // a sheet on it
		{turned(box(410, 372, 170, 4, 2), 410, 400, -4), dark, dark, 0},
		{turned(box(392, 394, 134, 4, 2), 410, 400, -4), dark, dark, 0},
		{box(136, 410, 32, 380, 8), hsl(hue, 0.34, 0.24), hsl(hue, 0.34, 0.20), 4}, // its corners
		{box(664, 410, 32, 380, 8), hsl(hue, 0.34, 0.24), hsl(hue, 0.34, 0.20), 4},
	}
}

// plate draws one of them, as a JPEG.
func plate(name string) []byte {
	p, ok := plates[name]
	if !ok {
		panic("demo: no plate is called " + name) // which the test in this package would find
	}
	layers := p.drawn(p.hue)
	near, far := hsl(p.hue, 0.34, 0.95), hsl(p.hue, 0.26, 0.82)
	img := image.NewRGBA(image.Rect(0, 0, plateSize, plateSize))
	for y := range plateSize {
		for x := range plateSize {
			at := point{float64(x) + 0.5, float64(y) + 0.5}
			c := near.to(far, math.Hypot(at.x-240, at.y-180)/900)
			for _, l := range layers {
				if l.high > 0 {
					d := l.at(point{at.x - l.high*0.5, at.y - l.high*0.8})
					if in := 0.5 - d/(l.high*2.4); in > 0 {
						in = min(in, 1)
						c = c.to(rgb{0.10, 0.08, 0.09}, 0.30*in*in*(3-2*in))
					}
				}
				if in := 0.5 - l.at(at); in > 0 {
					c = c.to(l.from.to(l.to, (at.y-180)/440), in)
				}
			}
			// Less than one step of colour, set by the place, so that the
			// table does not show bands.
			grain := (math.Mod(52.9829189*math.Mod(0.06711056*at.x+0.00583715*at.y, 1), 1) - 0.5)
			b := func(v float64) uint8 { return uint8(min(max(v*255+0.5+grain, 0), 255)) }
			img.SetRGBA(x, y, color.RGBA{b(c[0]), b(c[1]), b(c[2]), 255})
		}
	}
	var out bytes.Buffer
	_ = jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}) // a Buffer does not fail
	return out.Bytes()
}

var drawn sync.Map // a plate's name to the func() []byte that has it

// drawnOnce is plate for a program that makes several demonstrations, as the
// tests do: drawing takes most of the time one takes to make, and a picture
// is the same every time.
func drawnOnce(name string) []byte {
	have, ok := drawn.Load(name)
	if !ok {
		have, _ = drawn.LoadOrStore(name, sync.OnceValue(func() []byte { return plate(name) }))
	}
	return slices.Clone(have.(func() []byte)())
}
