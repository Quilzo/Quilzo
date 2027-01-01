// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"
)

// phonePhoto is a photo as a phone makes one, w by h, with noise in it.
func phonePhoto(tb testing.TB, w, h int) []byte {
	tb.Helper()
	r := rand.New(rand.NewSource(1))
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			img.Y[img.YOffset(x, y)] = uint8((x*200/w + y*50/h + r.Intn(9)) & 255)
			c := img.COffset(x, y)
			img.Cb[c], img.Cr[c] = uint8(100+x*50/w), uint8(110+y*40/h)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func BenchmarkPhonePhoto(b *testing.B) {
	body := phonePhoto(b, 4160, 3120)
	img, _, _ := image.Decode(bytes.NewReader(body))
	b.Run("decode", func(b *testing.B) {
		for b.Loop() {
			image.Decode(bytes.NewReader(body))
		}
	})
	b.Run("fit", func(b *testing.B) {
		for b.Loop() {
			fit(img, 2000, 0)
		}
	})
	b.Run("turn", func(b *testing.B) {
		for b.Loop() {
			applyOrientation(img, Orientation(6))
		}
	})
	b.Run("optimise", func(b *testing.B) {
		for b.Loop() {
			if _, err := Optimise("jpeg", body, Options{MaxWidth: 2000}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("renditions", func(b *testing.B) {
		for b.Loop() {
			if _, err := Renditions("jpeg", body, Options{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// fitByPoint is fit as it was, a point at a time.
func fitByPoint(src image.Image, tw, th int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	xr, yr := float64(b.Dx())/float64(tw), float64(b.Dy())/float64(th)
	for y := range th {
		for x := range tw {
			x0, x1 := b.Min.X+int(float64(x)*xr), b.Min.X+int(float64(x+1)*xr)
			y0, y1 := b.Min.Y+int(float64(y)*yr), b.Min.Y+int(float64(y+1)*yr)
			var sum [4]uint64
			var n uint64
			for sy := y0; sy < max(y1, y0+1) && sy < b.Max.Y; sy++ {
				for sx := x0; sx < max(x1, x0+1) && sx < b.Max.X; sx++ {
					r, g, bl, a := src.At(sx, sy).RGBA()
					for i, v := range []uint32{r, g, bl, a} {
						sum[i] += uint64(v)
					}
					n++
				}
			}
			dst.Set(x, y, color.RGBA64{R: uint16(sum[0] / n), G: uint16(sum[1] / n), B: uint16(sum[2] / n), A: uint16(sum[3] / n)})
		}
	}
	return dst
}

// kinds is one picture as every kind there is, none of which begins at 0, 0.
func kinds(w, h int) map[string]image.Image {
	at := image.Rect(3, 5, 3+w, 5+h)
	r := rand.New(rand.NewSource(int64(w*h + 1)))
	some := func() color.NRGBA {
		return color.NRGBA{R: uint8(r.Intn(256)), G: uint8(r.Intn(256)), B: uint8(r.Intn(256)), A: uint8(r.Intn(256))}
	}
	pal := make(color.Palette, 17)
	for i := range pal {
		pal[i] = some()
	}
	all := map[string]image.Image{
		"rgba": image.NewRGBA(at), "nrgba": image.NewNRGBA(at), "gray": image.NewGray(at), "cmyk": image.NewCMYK(at),
		"rgba64": image.NewRGBA64(at), "nrgba64": image.NewNRGBA64(at), "gray16": image.NewGray16(at), "paletted": image.NewPaletted(at, pal),
	}
	for _, img := range all {
		for y := at.Min.Y; y < at.Max.Y; y++ {
			for x := at.Min.X; x < at.Max.X; x++ {
				img.(interface{ Set(x, y int, c color.Color) }).Set(x, y, some())
			}
		}
	}
	for name, ratio := range map[string]image.YCbCrSubsampleRatio{"444": image.YCbCrSubsampleRatio444, "422": image.YCbCrSubsampleRatio422, "420": image.YCbCrSubsampleRatio420, "440": image.YCbCrSubsampleRatio440} {
		img := image.NewYCbCr(at, ratio)
		for _, part := range [][]uint8{img.Y, img.Cb, img.Cr} {
			for i := range part {
				part[i] = uint8(r.Intn(256))
			}
		}
		all[name] = img
	}
	// Something that is only an image.Image.
	all["plain"] = struct{ image.Image }{all["nrgba"]}
	return all
}

// The rows of a picture, read at once and by several cores, give the picture
// that every point asked for by itself gives.
func TestAPictureIsTheSameHoweverItIsRead(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {7, 2}, {2, 9}, {64, 48}, {101, 67}} {
		for name, img := range kinds(size[0], size[1]) {
			for _, width := range []int{1, 2, 5, 33, 64, 100} {
				got, w, h, did := fit(img, width, 0)
				if !did {
					continue
				}
				if want := fitByPoint(img, w, h); !bytes.Equal(got.(*image.RGBA).Pix, want.Pix) {
					t.Errorf("%s of %v at %d wide is another picture", name, size, width)
				}
			}
			for turn := Orientation(2); turn <= 8; turn++ {
				got := applyOrientation(img, turn).(*image.RGBA)
				b := img.Bounds()
				for y := range b.Dy() {
					for x := range b.Dx() {
						w, h := b.Dx(), b.Dy()
						to := map[Orientation][2]int{2: {w - 1 - x, y}, 3: {w - 1 - x, h - 1 - y}, 4: {x, h - 1 - y}, 5: {y, x},
							6: {h - 1 - y, x}, 7: {h - 1 - y, w - 1 - x}, 8: {y, w - 1 - x}}[turn]
						if want := color.RGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)); got.At(to[0], to[1]) != want {
							t.Fatalf("%s of %v turned %d: %v at %d,%d, not %v", name, size, turn, got.At(to[0], to[1]), to[0], to[1], want)
						}
					}
				}
			}
		}
	}
}
