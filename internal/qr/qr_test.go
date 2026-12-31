// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package qr

import (
	"bytes"
	"encoding/hex"
	"image/png"
	"strings"
	"testing"
)

// read is a reader written apart from the maker: it finds the version by the
// size and the mask by what is written beside the corner, takes the squares
// in order, checks every block's correction and gives the text back.
func read(t *testing.T, c *Code) string {
	t.Helper()
	n := (c.Size - 17) / 4
	v := versions[n-1]
	var bits int
	for i, at := range [][2]int{{8, 0}, {8, 1}, {8, 2}, {8, 3}, {8, 4}, {8, 5}, {8, 7}, {8, 8}, {7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8}} {
		if c.Dark[at[1]][at[0]] {
			bits |= 1 << i
		}
	}
	bits ^= 0x5412
	if bits>>13 != 0 {
		t.Fatalf("the level is %b, and not the middle one", bits>>13)
	}
	mask := bits >> 10 & 7
	fixed := blank(n).fixed
	var raw []byte
	k := 0
	up := true
	for right := c.Size - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for v := range c.Size {
			y := v
			if up {
				y = c.Size - 1 - v
			}
			for _, x := range []int{right, right - 1} {
				if fixed[y][x] {
					continue
				}
				if k%8 == 0 {
					raw = append(raw, 0)
				}
				if c.Dark[y][x] != masks[mask](x, y) {
					raw[k/8] |= 0x80 >> (k % 8)
				}
				k++
			}
		}
		up = !up
	}
	blocks := make([][]byte, len(v.blocks))
	i := 0
	for at := range v.blocks[len(v.blocks)-1] {
		for b, size := range v.blocks {
			if at < size {
				blocks[b] = append(blocks[b], raw[i])
				i++
			}
		}
	}
	var data []byte
	for _, b := range blocks {
		data = append(data, b...)
	}
	for range v.ecc {
		for b := range blocks {
			blocks[b] = append(blocks[b], raw[i])
			i++
		}
	}
	if left := len(raw) - i; left > 1 {
		t.Errorf("version %d has %d bytes nobody reads", n, left)
	}
	for b, block := range blocks {
		root := byte(1)
		for range v.ecc {
			sum := byte(0)
			for _, x := range block {
				sum = mul(sum, root) ^ x
			}
			if sum != 0 {
				t.Fatalf("version %d: block %d does not correct to itself", n, b)
			}
			root = mul(root, 2)
		}
	}
	get := func(at, n int) int {
		out := 0
		for i := at; i < at+n; i++ {
			out = out<<1 | int(data[i/8]>>(7-i%8)&1)
		}
		return out
	}
	if get(0, 4) != 4 {
		t.Fatalf("not bytes: %04b", get(0, 4))
	}
	long := get(4, lengthBits(n))
	var out []byte
	for i := range long {
		out = append(out, byte(get(4+lengthBits(n)+8*i, 8)))
	}
	return string(out)
}

func TestWhatIsDrawnIsReadBack(t *testing.T) {
	sizes := map[int]bool{}
	for n := 1; n <= MaxBytes; n++ {
		text := ("https://harts.example/go/" + strings.Repeat("poster-0123456789", 12))[:n]
		c, err := Encode(text)
		if err != nil {
			t.Fatal(n, err)
		}
		sizes[c.Size] = true
		if got := read(t, c); got != text {
			t.Fatalf("%d characters came back as %q", n, got)
		}
	}
	if len(sizes) != len(versions) {
		t.Errorf("%d sizes were made of %d", len(sizes), len(versions))
	}
	if _, err := Encode(strings.Repeat("x", MaxBytes+1)); err != ErrLong {
		t.Errorf("one too many: %v", err)
	}
	if _, err := Encode(""); err == nil {
		t.Error("nothing was drawn")
	}
}

// The standard's own worked figures: the correction of "HELLO WORLD" at 1-M,
// and the words that say the mask and the version.
func TestTheStandardsOwnFigures(t *testing.T) {
	data, _ := hex.DecodeString("205b0b78d172dc4d4340ec11ec11ec11")
	if got := hex.EncodeToString(correction(data, 10)); got != "c4232777ebd7e7e25d17" {
		t.Errorf("correction %s", got)
	}
	c := blank(7)
	// Version 7 is written 000111110010010100, the lowest first.
	want := 0b000111110010010100
	for i := range 18 {
		if c.Dark[i/3][c.Size-11+i%3] != (want>>i&1 == 1) || c.Dark[c.Size-11+i%3][i/3] != (want>>i&1 == 1) {
			t.Fatalf("the version's square %d", i)
		}
	}
	// The middle level with mask 5 is 100000011001110.
	c.format(5)
	mask := 0b100000011001110
	for i := range 8 {
		if c.Dark[8][c.Size-1-i] != (mask>>i&1 == 1) {
			t.Fatalf("the mask's square %d", i)
		}
	}
}

func TestPictures(t *testing.T) {
	c, err := Encode("https://harts.example/go/window")
	if err != nil {
		t.Fatal(err)
	}
	svg := c.SVG(`The "window" <code>`)
	if !strings.Contains(svg, `aria-label="The &quot;window&quot; &lt;code&gt;"`) || strings.Count(svg, "<path") != 2 {
		t.Error("the drawing does not say what it is, or lets what it is called into its markup")
	}
	b, err := c.PNG(600)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() < 600 || img.Bounds().Dx() != img.Bounds().Dy() {
		t.Fatalf("the picture: %v %v", img.Bounds(), err)
	}
	each := img.Bounds().Dx() / (c.Size + 2*Quiet)
	for y, row := range c.Dark {
		for x, dark := range row {
			r, _, _, _ := img.At((x+Quiet)*each+each/2, (y+Quiet)*each+each/2).RGBA()
			if (r == 0) != dark {
				t.Fatalf("the square at %d,%d", x, y)
			}
		}
	}
}
