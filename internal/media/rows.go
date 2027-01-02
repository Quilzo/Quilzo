// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"image"
	"image/color"
	"runtime"
	"sync"
)

// A photo from a telephone has thirteen million points, and asking a picture
// for each of them by At makes something new in memory every time. These read
// a whole row at once from the kinds of picture that photos and screenshots
// are, and share the rows over the computer's cores. What comes out is the
// same to the last bit.

// rowOf gives what reads row y of src into to, four numbers of sixteen bits
// for each point as color.Color.RGBA answers them.
func rowOf(src image.Image) func(y int, to []uint32) {
	b := src.Bounds()
	put := func(to []uint32, i int, c color.Color) {
		to[i], to[i+1], to[i+2], to[i+3] = c.RGBA()
	}
	switch s := src.(type) {
	case *image.YCbCr:
		return func(y int, to []uint32) {
			line := s.Y[s.YOffset(b.Min.X, y):]
			for x := b.Min.X; x < b.Max.X; x++ {
				at, i := s.COffset(x, y), (x-b.Min.X)*4
				to[i], to[i+1], to[i+2], to[i+3] = color.YCbCr{Y: line[x-b.Min.X], Cb: s.Cb[at], Cr: s.Cr[at]}.RGBA()
			}
		}
	case *image.RGBA:
		return func(y int, to []uint32) {
			line := s.Pix[s.PixOffset(b.Min.X, y):][:b.Dx()*4]
			for i, v := range line {
				to[i] = uint32(v) * 0x101
			}
		}
	case *image.NRGBA:
		return func(y int, to []uint32) {
			line := s.Pix[s.PixOffset(b.Min.X, y):][:b.Dx()*4]
			for i := 0; i < len(line); i += 4 {
				to[i], to[i+1], to[i+2], to[i+3] = color.NRGBA{R: line[i], G: line[i+1], B: line[i+2], A: line[i+3]}.RGBA()
			}
		}
	case *image.Paletted:
		known := make([][4]uint32, 256)
		for i, c := range s.Palette {
			put(known[i][:], 0, c)
		}
		return func(y int, to []uint32) {
			for x, v := range s.Pix[s.PixOffset(b.Min.X, y):][:b.Dx()] {
				copy(to[x*4:], known[v][:])
			}
		}
	case image.RGBA64Image:
		return func(y int, to []uint32) {
			for x := b.Min.X; x < b.Max.X; x++ {
				c, i := s.RGBA64At(x, y), (x-b.Min.X)*4
				to[i], to[i+1], to[i+2], to[i+3] = uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
			}
		}
	}
	return func(y int, to []uint32) {
		for x := b.Min.X; x < b.Max.X; x++ {
			put(to, (x-b.Min.X)*4, src.At(x, y))
		}
	}
}

// shared has do work on the rows from 0 to n, a part of them on each core.
func shared(n int, do func(from, to int)) {
	parts := min(runtime.GOMAXPROCS(0), n)
	var all sync.WaitGroup
	for p := range parts {
		all.Go(func() { do(n*p/parts, n*(p+1)/parts) })
	}
	all.Wait()
}
