// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package qr draws an address as a QR code (ISO/IEC 18004), for a poster, a
// card or a counter.
//
// It is here and not asked of a service on the web because such a service
// often gives back its own address, which sends everybody who scans the
// poster through somebody else, for as long as they like. One drawn here
// holds the address that was given and nothing more.
//
// Bytes only, at the middle level of correction (about 15 in 100 of it can
// be dirty or torn), in the sizes an address needs.
package qr

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// MaxBytes is the longest text it draws.
const MaxBytes = 213

// ErrLong is said of a text there is no room for.
var ErrLong = fmt.Errorf("a code holds at most %d characters of an address", MaxBytes)

// Quiet is the white margin around it, in squares, without which a phone
// does not find it.
const Quiet = 4

// Code is one, as squares: Dark[y][x].
type Code struct {
	Size int
	Dark [][]bool
	// fixed marks what is not data: the corners, the lines between them and
	// what says how it is made.
	fixed [][]bool
}

// version is what a size holds at the middle level: how many bytes of
// correction each block has, and how the data is shared between blocks.
type version struct {
	ecc    int
	blocks []int
	align  []int
}

var versions = []version{
	{10, []int{16}, nil},
	{16, []int{28}, []int{6, 18}},
	{26, []int{44}, []int{6, 22}},
	{18, []int{32, 32}, []int{6, 26}},
	{24, []int{43, 43}, []int{6, 30}},
	{16, []int{27, 27, 27, 27}, []int{6, 34}},
	{18, []int{31, 31, 31, 31}, []int{6, 22, 38}},
	{22, []int{38, 38, 39, 39}, []int{6, 24, 42}},
	{22, []int{36, 36, 36, 37, 37}, []int{6, 26, 46}},
	{26, []int{43, 43, 43, 43, 44}, []int{6, 28, 50}},
}

func (v version) data() int {
	n := 0
	for _, b := range v.blocks {
		n += b
	}
	return n
}

// Encode is the code for a text.
func Encode(text string) (*Code, error) {
	if text == "" {
		return nil, errors.New("there is nothing to draw")
	}
	if len(text) > MaxBytes {
		return nil, ErrLong
	}
	n := 0
	for ; n < len(versions); n++ {
		if len(text)*8+4+lengthBits(n+1) <= versions[n].data()*8 {
			break
		}
	}
	if n == len(versions) {
		return nil, ErrLong
	}
	c := blank(n + 1)
	c.place(interleave(versions[n], pack(text, n+1)))
	best, least := 0, -1
	for mask := range 8 {
		c.mask(mask)
		c.format(mask)
		if p := c.penalty(); least < 0 || p < least {
			best, least = mask, p
		}
		c.mask(mask)
	}
	c.mask(best)
	c.format(best)
	return c, nil
}

func lengthBits(version int) int {
	if version < 10 {
		return 8
	}
	return 16
}

// pack is the text as the data bytes of a version, filled out.
func pack(text string, version int) []byte {
	var out []byte
	bits := 0
	put := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			if bits%8 == 0 {
				out = append(out, 0)
			}
			if v>>i&1 == 1 {
				out[bits/8] |= 0x80 >> (bits % 8)
			}
			bits++
		}
	}
	put(4, 4)
	put(len(text), lengthBits(version))
	for i := range len(text) {
		put(int(text[i]), 8)
	}
	room := versions[version-1].data() * 8
	put(0, min(4, room-bits))
	if bits%8 != 0 {
		put(0, 8-bits%8)
	}
	for pad := 0xec; bits < room; pad ^= 0xec ^ 0x11 {
		put(pad, 8)
	}
	return out
}

// interleave gives each block its correction and deals them out in turn, so
// that a torn corner takes a little of each and not all of one.
func interleave(v version, data []byte) []byte {
	var blocks, ecc [][]byte
	for _, n := range v.blocks {
		blocks = append(blocks, data[:n])
		ecc = append(ecc, correction(data[:n], v.ecc))
		data = data[n:]
	}
	var out []byte
	for i := range v.blocks[len(v.blocks)-1] {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := range v.ecc {
		for _, b := range ecc {
			out = append(out, b[i])
		}
	}
	return out
}

// mul multiplies in the field QR codes correct in (0x11d).
func mul(a, b byte) byte {
	p := 0
	for i := 7; i >= 0; i-- {
		p = p<<1 ^ p>>7*0x11d
		p ^= int(b>>i&1) * int(a)
	}
	return byte(p)
}

// correction is n Reed-Solomon bytes for a block.
func correction(data []byte, n int) []byte {
	gen := make([]byte, n)
	gen[n-1] = 1
	root := byte(1)
	for range n {
		for j := range gen {
			gen[j] = mul(gen[j], root)
			if j+1 < n {
				gen[j] ^= gen[j+1]
			}
		}
		root = mul(root, 2)
	}
	rem := make([]byte, n)
	for _, b := range data {
		f := b ^ rem[0]
		copy(rem, rem[1:])
		rem[n-1] = 0
		for i := range rem {
			rem[i] ^= mul(gen[i], f)
		}
	}
	return rem
}

// blank is a version's fixed squares.
func blank(version int) *Code {
	size := version*4 + 17
	c := &Code{Size: size}
	for range size {
		c.Dark, c.fixed = append(c.Dark, make([]bool, size)), append(c.fixed, make([]bool, size))
	}
	for i := range size {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	for _, at := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := at[0]+dx, at[1]+dy
				if d := max(abs(dx), abs(dy)); x >= 0 && x < size && y >= 0 && y < size {
					c.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	align := versions[version-1].align
	for i, x := range align {
		for j, y := range align {
			if last := len(align) - 1; i == 0 && (j == 0 || j == last) || i == last && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	c.format(0)
	if version >= 7 {
		rem := version
		for range 12 {
			rem = rem<<1 ^ rem>>11*0x1f25
		}
		bits := version<<12 | rem
		for i := range 18 {
			a, b := size-11+i%3, i/3
			c.set(a, b, bits>>i&1 == 1)
			c.set(b, a, bits>>i&1 == 1)
		}
	}
	return c
}

func (c *Code) set(x, y int, dark bool) { c.Dark[y][x], c.fixed[y][x] = dark, true }

// format writes how it is masked and corrected, twice.
func (c *Code) format(mask int) {
	// The middle level is 00.
	rem := mask
	for range 10 {
		rem = rem<<1 ^ rem>>9*0x537
	}
	bits := (mask<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		c.set(8, i, bit(i))
	}
	c.set(8, 7, bit(6))
	c.set(8, 8, bit(7))
	c.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, bit(i))
	}
	for i := range 8 {
		c.set(c.Size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, c.Size-15+i, bit(i))
	}
	c.set(8, c.Size-8, true)
}

// place lays the bytes in, two columns at a time from the right, up and down.
func (c *Code) place(data []byte) {
	i := 0
	for right := c.Size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for v := range c.Size {
			for j := range 2 {
				x, y := right-j, v
				if (right+1)&2 == 0 {
					y = c.Size - 1 - v
				}
				if !c.fixed[y][x] && i < len(data)*8 {
					c.Dark[y][x] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

// mask turns over the squares a pattern names; twice is not at all.
func (c *Code) mask(m int) {
	for y := range c.Size {
		for x := range c.Size {
			if !c.fixed[y][x] && masks[m](x, y) {
				c.Dark[y][x] = !c.Dark[y][x]
			}
		}
	}
}

var masks = [8]func(x, y int) bool{
	func(x, y int) bool { return (x+y)%2 == 0 },
	func(x, y int) bool { return y%2 == 0 },
	func(x, y int) bool { return x%3 == 0 },
	func(x, y int) bool { return (x+y)%3 == 0 },
	func(x, y int) bool { return (x/3+y/2)%2 == 0 },
	func(x, y int) bool { return x*y%2+x*y%3 == 0 },
	func(x, y int) bool { return (x*y%2+x*y%3)%2 == 0 },
	func(x, y int) bool { return ((x+y)%2+x*y%3)%2 == 0 },
}

// penalty is how hard it is to read: runs, blocks, false corners and too
// much of either colour.
func (c *Code) penalty() int {
	p, dark := 0, 0
	line := func(at func(i int) bool) {
		run := 0
		for i := range c.Size {
			if i > 0 && at(i) == at(i-1) {
				run++
			} else {
				run = 1
			}
			switch {
			case run == 5:
				p += 3
			case run > 5:
				p++
			}
		}
		// A corner's own pattern, with four white on either side.
		for i := 0; i+7 <= c.Size; i++ {
			if !(at(i) && !at(i+1) && at(i+2) && at(i+3) && at(i+4) && !at(i+5) && at(i+6)) {
				continue
			}
			white := func(from int) bool {
				for j := from; j < from+4; j++ {
					if j >= 0 && j < c.Size && at(j) {
						return false
					}
				}
				return true
			}
			if white(i-4) || white(i+7) {
				p += 40
			}
		}
	}
	for k := range c.Size {
		line(func(i int) bool { return c.Dark[k][i] })
		line(func(i int) bool { return c.Dark[i][k] })
	}
	for y := range c.Size {
		for x := range c.Size {
			if c.Dark[y][x] {
				dark++
			}
			if x > 0 && y > 0 && c.Dark[y][x] == c.Dark[y-1][x] && c.Dark[y][x] == c.Dark[y][x-1] && c.Dark[y][x] == c.Dark[y-1][x-1] {
				p += 3
			}
		}
	}
	return p + abs(dark*20-c.Size*c.Size*10)/(c.Size*c.Size)*10
}

func abs(n int) int { return max(n, -n) }

// SVG is it as a picture that prints at any size, black on white whatever
// the page around it: a phone reads the difference between the two.
func (c *Code) SVG(says string) string {
	full := c.Size + 2*Quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" role="img" aria-label="%s" shape-rendering="crispEdges">`, full, full, escape(says))
	fmt.Fprintf(&b, `<path fill="#fff" d="M0 0h%dv%dH0z"/><path fill="#000" d="`, full, full)
	for y, row := range c.Dark {
		for x := 0; x < c.Size; x++ {
			if !row[x] {
				continue
			}
			n := 1
			for x+n < c.Size && row[x+n] {
				n++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+Quiet, y+Quiet, n, n)
			x += n
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// PNG is it as a picture at least wide across.
func (c *Code) PNG(wide int) ([]byte, error) {
	full := c.Size + 2*Quiet
	each := max(1, (wide+full-1)/full)
	img := image.NewPaletted(image.Rect(0, 0, full*each, full*each), color.Palette{color.White, color.Black})
	for y := range full * each {
		for x := range full * each {
			if cx, cy := x/each-Quiet, y/each-Quiet; cx >= 0 && cy >= 0 && cx < c.Size && cy < c.Size && c.Dark[cy][cx] {
				img.SetColorIndex(x, y, 1)
			}
		}
	}
	var b bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img)
	return b.Bytes(), err
}
