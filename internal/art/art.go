// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package art is the pictures that come with the program: scenes in studio
// light, painted in the colours of the site they are on.
//
// A new site has no photographs, and a page without a picture looks
// unfinished whatever is done to its type. These are for until it has its
// own. Each is kept without colour (gen/main.go draws them), so changing a
// site's colour changes its pictures with it.
package art

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/theme"
)

//go:embed shelf/*.jpg
var shelf embed.FS

// Prefix is where a site serves them.
const Prefix = "/art/"

// Scene is one picture.
type Scene struct {
	Name string
	// Alt is what it shows, and For what it suits.
	Alt, For string
}

// Scenes is every one there is.
var Scenes = []Scene{
	{"blocks", "Beams of wood stacked across one another, with a ball resting on top", "building, making, furniture, craft"},
	{"arches", "Two arches, a flight of steps and a ball in the sun", "architecture, property, places to stay, advice, learning"},
	{"ribbon", "Broad ribbons folding over one another like a wave", "software, finance, music, anything that moves"},
	{"spheres", "Balls of different sizes gathered together", "communities, teams, apps, health"},
	{"dunes", "Sand dunes under a low sun", "travel, wellbeing, outdoors, calm"},
	{"table", "A bowl, a plate and a cup laid on a table, seen from above", "food, restaurants, cafés, homes"},
	{"stage", "A ring standing on a round stage, small balls floating about it", "events, launches, shows, awards"},
	{"layers", "Thin sheets floating one above another, small tiles on the top one", "software, data, documents, tools"},
	{"petals", "A flower opening, seen from above", "beauty, charity, weddings, health, gardens"},
}

// Widths are the sizes each is served in, the widest first.
var Widths = []int{1600, 1000, 640}

// Named is the scene of that name.
func Named(name string) (Scene, bool) {
	for _, s := range Scenes {
		if s.Name == name {
			return s, true
		}
	}
	return Scene{}, false
}

// Ref is what an address under Prefix asks for: NAME.jpg, with .bright or
// .night after the name for a mood, and -640 or -1000 for a narrower copy.
type Ref struct {
	Scene, Mood string
	Width       int
}

// Parse reads such an address, or its last part.
func Parse(address string) (Ref, bool) {
	s, ok := strings.CutSuffix(strings.TrimPrefix(address, Prefix), ".jpg")
	if !ok {
		return Ref{}, false
	}
	r := Ref{Mood: "day", Width: Widths[0]}
	if name, w, cut := strings.Cut(s, "-"); cut {
		for _, have := range Widths[1:] {
			if w == strconv.Itoa(have) {
				r.Width = have
			}
		}
		if r.Width == Widths[0] {
			return Ref{}, false
		}
		s = name
	}
	if name, mood, cut := strings.Cut(s, "."); cut {
		if mood != "bright" && mood != "night" {
			return Ref{}, false
		}
		s, r.Mood = name, mood
	}
	_, ok = Named(s)
	r.Scene = s
	return r, ok
}

func (r Ref) String() string {
	s := Prefix + r.Scene
	if r.Mood != "day" {
		s += "." + r.Mood
	}
	if r.Width != Widths[0] {
		s += "-" + strconv.Itoa(r.Width)
	}
	return s + ".jpg"
}

// SrcSet is the narrower copies of a picture at such an address, for a
// browser to choose from; empty for any other address.
func SrcSet(address string) string {
	if !strings.HasPrefix(address, Prefix) {
		return ""
	}
	r, ok := Parse(address)
	if !ok || r.Width != Widths[0] {
		return ""
	}
	var out []string
	for i := len(Widths) - 1; i >= 0; i-- {
		r.Width = Widths[i]
		out = append(out, r.String()+" "+strconv.Itoa(r.Width)+"w")
	}
	return strings.Join(out, ", ")
}

// Small is the narrowest copy of a picture at such an address, for a screen
// that shows several in little; any other address stays as it is.
func Small(address string) string {
	r, ok := Parse(address)
	if !ok || !strings.HasPrefix(address, Prefix) {
		return address
	}
	r.Width = Widths[len(Widths)-1]
	return r.String()
}

// Palette is the colours a picture is painted in.
type Palette struct{ Page, First, Second string }

// For is a site's palette for a mood.
func For(t *theme.Theme, mood string) Palette {
	dark := false
	if v, ok := t.Value("scheme", false); ok && v == "dark" {
		dark = true
	}
	get := func(name string) string { v, _ := t.Value(name, dark); return v }
	first := theme.Vivid(get("primary"), .15, .30)
	second := theme.Clear(get("tertiary-container"), .13, .34)
	p := Palette{Page: get("surface-container"), First: first, Second: second}
	switch mood {
	case "bright":
		p.Page = theme.Vivid(first, .58, .45)
	case "night":
		p.Page, p.First = theme.Vivid(first, .008, .35), theme.Vivid(first, .24, .42)
	}
	return p
}

func (p Palette) key() string { return p.Page + p.First + p.Second }

// Tag changes when a picture would: with its palette.
func (r Ref) Tag(p Palette) string {
	return `"` + strings.TrimSuffix(strings.TrimPrefix(r.String(), Prefix), ".jpg") + strings.ReplaceAll(p.key(), "#", "-") + `"`
}

func linear(hex string) (out [3]float64) {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	for i := range out {
		out[i] = math.Pow(float64(v>>(16-8*i)&255)/255, 2.2)
	}
	return out
}

// The last few painted, since a page asks for the same ones again and again.
var (
	mu   sync.Mutex
	kept = map[string][]byte{}
	late []string
)

const keep = 24

// Paint is the picture as a JPEG.
func Paint(r Ref, p Palette) ([]byte, error) {
	mu.Lock()
	defer mu.Unlock() // one at a time: each takes tens of megabytes while it is made
	key := r.Tag(p)
	if b, ok := kept[key]; ok {
		return b, nil
	}
	b, err := paint(r, p)
	if err != nil {
		return nil, err
	}
	if len(late) == keep {
		delete(kept, late[0])
		late = late[1:]
	}
	kept[key], late = b, append(late, key)
	return b, nil
}

func paint(r Ref, p Palette) ([]byte, error) {
	raw, err := shelf.ReadFile("shelf/" + r.Scene + ".jpg")
	if err != nil {
		return nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	src, ok := img.(*image.YCbCr)
	if !ok {
		return nil, fmt.Errorf("%s is not kept as it should be", r.Scene)
	}
	W, H := src.Rect.Dx(), src.Rect.Dy()
	w, h := r.Width, r.Width*H/W
	page, first, second := linear(p.Page), linear(p.First), linear(p.Second)

	// Light: how much of a colour is left in shade, and what a highlight adds.
	var shade, shine [256]float64
	for i := range 256 {
		l := float64(i) / 255
		k := math.Min(l/.88, 1)
		shade[i] = math.Pow(k, 1.45) + .10*(1-k)
		shine[i] = math.Max(l-.93, 0) * 3.2
	}
	var gamma [4097]uint8
	for i := range gamma {
		gamma[i] = uint8(math.Pow(float64(i)/4096, 1/2.2)*255 + .5)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	sumY, sumA, sumB := 0, 0, 0
	for y := range h {
		y0, y1 := y*H/h, max((y+1)*H/h, y*H/h+1)
		row := out.Pix[y*out.Stride:]
		for x := range w {
			x0, x1 := x*W/w, max((x+1)*W/w, x*W/w+1)
			sumY, sumA, sumB = 0, 0, 0
			for yy := y0; yy < y1; yy++ {
				at, c := yy*src.YStride, yy*src.CStride
				for xx := x0; xx < x1; xx++ {
					sumY += int(src.Y[at+xx])
					sumA += int(src.Cb[c+xx])
					sumB += int(src.Cr[c+xx])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			l := (sumY + n/2) / n
			a := min(max((float64(sumA)/float64(n)-16)/224, 0), 1)
			b := min(max((float64(sumB)/float64(n)-16)/224, 0), 1)
			sh, hi := shade[l], shine[l]*max(a, b)
			for c := range 3 {
				base := page[c] + (first[c]-page[c])*a
				base += (second[c] - base) * b
				v := base*sh + (1-base)*hi
				row[x*4+c] = gamma[int(min(max(v, 0), 1)*4096+.5)]
			}
			row[x*4+3] = 255
		}
	}
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 88})
	return buf.Bytes(), err
}
