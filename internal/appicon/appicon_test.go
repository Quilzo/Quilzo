// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package appicon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func drawn(t *testing.T, ic Icon, size int, shape Shape) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(ic.PNG(size, shape)))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
		t.Fatalf("%v, not %d square", b, size)
	}
	return img
}

// Every letter and digit is drawn, reads against its colour, and is whole
// inside the circle a phone may cut the icon to.
func TestEveryLetterIsDrawnInsideWhatAPhoneKeeps(t *testing.T) {
	const size = 96
	for r := range glyphs {
		img := drawn(t, For(string(r), "#0b57d0"), size, Square)
		ink := 0
		for y := range size {
			for x := range size {
				red, _, _, _ := img.At(x, y).RGBA()
				if red>>8 < 200 {
					continue
				}
				ink++
				if math.Hypot(float64(x)+0.5-size/2, float64(y)+0.5-size/2) > 0.4*size {
					t.Fatalf("%c leaves the middle four fifths at %d,%d", r, x, y)
				}
			}
		}
		if ink < size*size/50 {
			t.Errorf("%c is %d pixels, which is hardly there", r, ink)
		}
	}
}

func TestWhichLetterAndWhichInk(t *testing.T) {
	for name, want := range map[string]rune{"harbour café": 'H', "  «Élan»": 'E', "7 Seas": '7', "Ōkami": 'O', "Ресторан": 'P'} {
		if glyphOf(name) != glyphs[want] {
			t.Errorf("%q is not drawn as %c", name, want)
		}
	}
	for _, name := range []string{"", "!!", "नमस्ते", "東京"} {
		if glyphOf(name) != mark {
			t.Errorf("%q has letters that are not drawn here, and is given one", name)
		}
	}
	white, black := color.NRGBA{255, 255, 255, 255}, color.NRGBA{0x1f, 0x1f, 0x1f, 255}
	for colour, want := range map[string]color.NRGBA{"#0b57d0": white, "#000": white, "#ffe14d": black, "#fff": black, "not one": white} {
		ic := For("a", colour)
		if got := ic.ink(); got != want {
			t.Errorf("on %s the letter is %v", colour, got)
		}
		hi, lo := luminance(ic.ink()), luminance(ic.bg)
		if hi < lo {
			hi, lo = lo, hi
		}
		if ratio := (hi + 0.05) / (lo + 0.05); ratio < 3 {
			t.Errorf("on %s the letter has %.1f to 1", colour, ratio)
		}
	}
}

func TestCorners(t *testing.T) {
	alpha := func(shape Shape) uint32 {
		_, _, _, a := drawn(t, For("Q", "#123456"), 64, shape).At(0, 0).RGBA()
		return a
	}
	if alpha(Rounded) != 0 || alpha(Square) != 0xffff {
		t.Errorf("the corner is %d rounded and %d square", alpha(Rounded), alpha(Square))
	}
	if !bytes.Equal(For("Q", "#123456").PNG(64, Square), For("q", "123456").PNG(64, Square)) {
		t.Error("the same name and colour draw two pictures")
	}
}

// A phone that colours icons itself is given the letter and nothing else, in
// the place it has on the other shapes.
func TestTheLetterAloneIsWhereItIsOnItsColour(t *testing.T) {
	const size = 96
	ic := For("K", "#0b57d0")
	alone, whole := drawn(t, ic, size, Letter), drawn(t, ic, size, Square)
	for y := range size {
		for x := range size {
			_, _, _, a := alone.At(x, y).RGBA()
			r, _, _, _ := whole.At(x, y).RGBA()
			if (a == 0xffff) != (r == 0xffff) {
				t.Fatalf("at %d,%d the letter alone is %#x there and the whole icon %#x red", x, y, a, r)
			}
		}
	}
}
