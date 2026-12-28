// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command gen draws the pictures on internal/art's shelf.
//
// Each is a small scene of plain solids in studio light, marched through its
// distance field. What is written holds no colour: how light each point is,
// and how much of the scene's first and second colour it has, which art.Paint
// turns into a site's own palette.
//
//	go run ./internal/art/gen [-w 1600] [-only blocks] DIR
//
// It writes DIR/NAME.png, with those three in its red, green and blue. The
// shelf keeps them as JPEGs without subsampling, at quality 90: the first as
// Y, and the others as Cb and Cr from 16 to 240.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

type v3 struct{ x, y, z float64 }

func (a v3) add(b v3) v3            { return v3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a v3) sub(b v3) v3            { return v3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a v3) mul(s float64) v3       { return v3{a.x * s, a.y * s, a.z * s} }
func (a v3) dot(b v3) float64       { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a v3) len() float64           { return math.Sqrt(a.dot(a)) }
func (a v3) unit() v3               { return a.mul(1 / a.len()) }
func (a v3) cross(b v3) v3          { return v3{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x} }
func hyp(a, b float64) float64      { return math.Sqrt(a*a + b*b) }
func clamp(x, a, b float64) float64 { return math.Max(a, math.Min(b, x)) }
func mix(a, b, t float64) float64   { return a + (b-a)*t }
func step(a, b, x float64) float64 {
	t := clamp((x-a)/(b-a), 0, 1)
	return t * t * (3 - 2*t)
}
func smin(a, b, k float64) float64 {
	h := math.Max(k-math.Abs(a-b), 0) / k
	return math.Min(a, b) - h*h*k/4
}
func turnY(p v3, a float64) v3 {
	s, c := math.Sincos(a)
	return v3{c*p.x - s*p.z, p.y, s*p.x + c*p.z}
}
func turnX(p v3, a float64) v3 {
	s, c := math.Sincos(a)
	return v3{p.x, c*p.y - s*p.z, s*p.y + c*p.z}
}
func turnZ(p v3, a float64) v3 {
	s, c := math.Sincos(a)
	return v3{c*p.x - s*p.y, s*p.x + c*p.y, p.z}
}

// Solids.
func box(p, b v3, r float64) float64 {
	q := v3{math.Abs(p.x) - b.x + r, math.Abs(p.y) - b.y + r, math.Abs(p.z) - b.z + r}
	o := v3{math.Max(q.x, 0), math.Max(q.y, 0), math.Max(q.z, 0)}
	return o.len() + math.Min(math.Max(q.x, math.Max(q.y, q.z)), 0) - r
}
func ball(p v3, r float64) float64 { return p.len() - r }
func drum(p v3, r, h, e float64) float64 {
	dx, dy := hyp(p.x, p.z)-r+e, math.Abs(p.y)-h+e
	return math.Min(math.Max(dx, dy), 0) + hyp(math.Max(dx, 0), math.Max(dy, 0)) - e
}
func ring(p v3, R, r float64) float64 { return hyp(hyp(p.x, p.y)-R, p.z) - r }

// bowl is the lower part of a hollow ball, its lip rounded.
func bowl(p v3, r, t, cut float64) float64 {
	q := hyp(p.x, p.z)
	w := math.Sqrt(r*r - cut*cut)
	if cut*q < w*(p.y) {
		return hyp(q-w, p.y-cut) - t
	}
	return math.Abs(hyp(q, p.y)-r) - t
}

// arch is a slab with a round-headed opening through it.
func arch(p v3, w, h, d, in float64) float64 {
	out := math.Max(box(v3{p.x, p.y - h/2, p.z}, v3{w, h / 2, d}, .02), -1e9)
	top := hyp(p.x, math.Max(p.y-(h-w), 0)) - w
	out = math.Max(out, top)
	hole := hyp(p.x, math.Max(p.y-(h-w), 0)) - in
	return math.Max(out, -hole)
}

// what a point of a scene is: how far, how much of the first and second
// colour, how glossy, and what its grain does to its light.
type hit struct{ d, a, b, gloss, grain float64 }

func (h *hit) put(d, a, b, gloss, grain float64) {
	if d < h.d {
		*h = hit{d, a, b, gloss, grain}
	}
}

type scene struct {
	name      string
	at        func(p v3) hit
	eye, look v3
	lens      float64
	sun       v3
	soft      float64
	floor     bool
	horizon   float64
}

// wood is the rings and pores of a plank cut along x.
func wood(p v3, seed float64) float64 {
	r := hyp(p.y*1.0+seed*.31+.05*math.Sin(p.x*1.7+seed), p.z*.8+seed*.7+.04*math.Sin(p.x*2.3))
	rings := math.Sin(r*46 + 3*math.Sin(p.x*.9+seed) + seed*5)
	pore := math.Sin(p.x*9+seed*3) * math.Sin(p.y*170+p.z*150+4*math.Sin(p.x*3))
	return 1 - .10*step(.1, 1, rings) - .035*step(.3, 1, pore)
}

func scenes() []scene {
	soft := v3{-.55, .8, .45}.unit()
	return []scene{
		{name: "blocks", eye: v3{4.3, 3.0, 6.0}, look: v3{.05, 1.15, 0}, lens: 3.05, sun: v3{-.7, .8, .45}.unit(), soft: 5, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			beam := func(at, size v3, ay, a, b, seed float64) {
				q := turnY(p.sub(at), ay)
				g := q
				if size.z > size.x {
					g = v3{q.z, q.y, q.x}
				}
				if size.y > size.x && size.y > size.z {
					g = v3{q.y, q.x, q.z}
				}
				h.put(box(q, size, .035), a, b, .25, wood(g, seed))
			}
			// A frame of three beams, halved into one another.
			beam(v3{0, .28, 0}, v3{2.1, .28, .32}, .0, 1, 0, 1)
			beam(v3{-.95, .84, 0}, v3{.32, .28, 1.5}, .0, .75, 0, 2)
			beam(v3{.95, .84, 0}, v3{.32, .28, 1.5}, .0, .9, 0, 3)
			beam(v3{0, 1.4, -.75}, v3{2.1, .28, .32}, .0, .8, 0, 4)
			beam(v3{0, 1.4, .72}, v3{1.55, .28, .32}, .0, 0, 1, 5)
			beam(v3{.95, 2.15, -.75}, v3{.3, .55, .3}, .0, 1, 0, 6)
			h.put(ball(p.sub(v3{-.75, 2.12, -.72}), .44), .15, 0, .7, 1)
			return h
		}},
		{name: "arches", eye: v3{4.2, 2.3, 7.4}, look: v3{.1, 1.5, -.2}, lens: 3.1, sun: v3{-.72, .72, .6}.unit(), soft: 5, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			h.put(arch(p.sub(v3{-1.15, 0, -.9}), 1.25, 3.5, .42, .78), 1, 0, .1, 1)
			h.put(arch(p.sub(v3{1.35, 0, -1.7}), 1.0, 2.6, .42, .58), .45, 0, .1, 1)
			for i := range 4 {
				f := float64(i)
				h.put(box(p.sub(v3{1.55, .16 + f*.32, .75 - f*.36}), v3{1.0, .17, .36 + (3-f)*.0 + .18}, .03), .7-.12*f, 0, .1, 1)
			}
			h.put(ball(p.sub(v3{-.98, .52, .75}), .52), 0, 1, .6, 1)
			h.put(drum(p.sub(v3{-2.35, .3, .55}), .42, .3, .03), .25, 0, .2, 1)
			return h
		}},
		{name: "ribbon", eye: v3{0, 2.3, 7.5}, look: v3{0, .2, 0}, lens: 1.75, sun: v3{-.6, .75, .3}.unit(), soft: 12, at: func(p v3) hit {
			h := hit{d: 1e9}
			for i := range 7 {
				f := float64(i)
				x := p.x + .25*f
				y := 1.1*math.Sin(x*.62+f*.16) + .42*math.Sin(x*1.35-f*.3+1) - .36*(f-3)
				tilt := .55 * math.Sin(x*.5+f*.12)
				d := hyp(math.Max(math.Abs(p.z-(f-3)*.34+tilt*(p.y-y))-.82, 0), math.Abs(p.y-y-tilt*(p.z-(f-3)*.34))) - .022
				t := f / 6
				h.put(d*.42, mix(1, .25, t), step(.55, 1, t), .65, 1)
			}
			return h
		}},
		{name: "spheres", eye: v3{0, 1.5, 8.2}, look: v3{.1, 1.3, 0}, lens: 3.0, sun: soft, soft: 4.5, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			for _, s := range [][6]float64{{0, 1.25, 0, 1.25, 1, 0}, {1.95, .72, .55, .72, 0, 1}, {-1.78, .62, .8, .62, .35, 0}, {-2.35, 1.55, -1.0, .85, .6, .25},
				{1.25, 2.55, -.9, .55, .15, 0}, {.98, .3, 1.55, .3, .8, 0}, {-.75, .24, 1.75, .24, 0, 1}, {2.85, .38, -.3, .38, .55, 0}} {
				h.put(ball(p.sub(v3{s[0], s[1], s[2]}), s[3]), s[4], s[5], .9, 1)
			}
			return h
		}},
		{name: "dunes", eye: v3{0, 2.6, 9}, look: v3{0, 1.05, 0}, lens: 1.7, sun: v3{.86, .30, -.25}.unit(), soft: 10, horizon: 1, at: func(p v3) hit {
			ridge := func(u float64) float64 {
				u -= math.Floor(u)
				if u < .68 {
					return step(0, .68, u)
				}
				return 1 - step(.68, 1, u)
			}
			w := p.x*.16 + .22*math.Sin(p.z*.22+.4)
			y := 1.5*ridge(w+p.z*.055+.18) + .55*ridge(w*1.7-p.z*.09+.45) - .4
			fine := .006 * math.Sin(p.x*13+3*math.Sin(p.z*.7)+p.z*5) * step(-9, 2, p.z)
			far := step(3, -14, p.z)
			h := hit{d: (p.y - y - fine) * .4, a: mix(1, .5, far), b: 0, gloss: .05, grain: 1}
			h.put(ball(p.sub(v3{-3.4, 4.9, -19}), 2.3), 0, 1, 0, 1.9)
			return h
		}},
		{name: "table", eye: v3{0, 6.3, 5.4}, look: v3{.05, 0, .1}, lens: 3.0, sun: v3{-.75, .75, -.35}.unit(), soft: 5, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			plate := func(x, z, r, a, b float64) {
				q := p.sub(v3{x, 0, z})
				rr := hyp(q.x, q.z)
				h.put(box(v3{math.Max(rr-r, 0), q.y - .06 - .10*step(r*.62, r, rr), 0}, v3{.03, .035, .03}, .03)*.8, a, b, .55, 1)
			}
			plate(-.35, .15, 1.45, .12, 0)
			q := p.sub(v3{-.35, .95, .15})
			h.put(bowl(q, .88, .045, -.12), 1, 0, .6, 1)
			h.put(math.Max(drum(p.sub(v3{-.35, .62, .15}), .74, .03, .02), 0), 0, 1, .35, 1)
			for _, s := range [][3]float64{{-.62, .1, .17}, {-.2, .36, .14}, {-.12, -.08, .19}, {-.5, .42, .11}, {-.42, -.22, .12}} {
				h.put(ball(p.sub(v3{s[0], .68, s[1]}), s[2]), .55, .1, .5, 1)
			}
			plate(2.35, -.75, .72, .3, 0)
			c := p.sub(v3{2.35, .42, -.75})
			cup := math.Max(drum(c, .42, .34, .05), -drum(c.sub(v3{0, .12, 0}), .36, .34, .04))
			h.put(cup, .2, 0, .6, 1)
			h.put(ring(turnY(c.sub(v3{.46, 0, .12}), .3), .17, .045), .2, 0, .6, 1)
			h.put(drum(c.sub(v3{0, .16, 0}), .37, .02, .01), .95, .0, .8, .55)
			h.put(box(turnY(p.sub(v3{1.75, .05, 1.35}), -.35), v3{.045, .03, 1.0}, .03), .5, 0, .9, 1)
			h.put(ball(v3{(p.x - 1.42) * .75, (p.y - .07) * 2.6, (p.z - .43)}, .2)*.38, .5, 0, .9, 1)
			for i := range 7 {
				a := float64(i)*.42 - .9
				l := turnY(p.sub(v3{-2.75 + .16*float64(i%2), .08 + .02*float64(i), -1.15 + float64(i)*.36}), a)
				h.put(ball(v3{l.x * .42, l.y * 4, l.z}, .17)*.25, .8, .0, .2, .8)
			}
			return h
		}},
		{name: "stage", eye: v3{0, 2.15, 8.4}, look: v3{0, 1.75, 0}, lens: 2.75, sun: v3{-.45, .85, .55}.unit(), soft: 4, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			h.put(drum(p.sub(v3{0, .2, 0}), 2.5, .2, .04), .35, 0, .3, 1)
			h.put(drum(p.sub(v3{0, .58, 0}), 1.75, .2, .04), .6, 0, .3, 1)
			h.put(drum(p.sub(v3{0, .96, 0}), 1.05, .2, .04), .85, 0, .3, 1)
			h.put(ring(turnY(p.sub(v3{0, 2.42, 0}), .5), .98, .27), 0, 1, .85, 1)
			for i := range 6 {
				a := float64(i)/6*2*math.Pi + .45
				h.put(ball(p.sub(v3{2.6 * math.Cos(a), 2.5 + .9*math.Sin(a*2+.6), 2.6*math.Sin(a) - 1.2}), .13+.07*math.Abs(math.Sin(a*3))), .8, .1, .9, 1)
			}
			return h
		}},
		{name: "layers", eye: v3{5.2, 4.6, 6.6}, look: v3{-.1, 1.15, 0}, lens: 3.3, sun: v3{-.55, .9, .4}.unit(), soft: 5, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			for i := range 4 {
				f := float64(i)
				q := turnY(p.sub(v3{-.12 * f, .2 + f*.62, -.10 * f}), .12)
				h.put(box(q, v3{1.95 - .16*f, .07, 1.35 - .1*f}, .06), mix(.2, 1, f/3), 0, .5, 1)
				if i == 3 {
					h.put(box(q.sub(v3{-.62, .12, -.25}), v3{.62, .06, .72}, .05), .2, 0, .5, 1)
					h.put(box(q.sub(v3{.62, .12, -.62}), v3{.5, .06, .3}, .05), 0, 1, .5, 1)
					h.put(box(q.sub(v3{.62, .12, .15}), v3{.5, .06, .3}, .05), .45, 0, .5, 1)
					h.put(drum(q.sub(v3{-.62, .22, -.25}), .33, .07, .04), 0, 1, .6, 1)
				}
			}
			return h
		}},
		{name: "petals", eye: v3{0, 5.6, 5.0}, look: v3{0, .45, .05}, lens: 2.9, sun: v3{-.7, .7, .1}.unit(), soft: 22, floor: true, at: func(p v3) hit {
			h := hit{d: 1e9}
			for r := range 3 {
				n, f := 9-2*r, float64(r)
				for i := range n {
					a := (float64(i) + f*.5) / float64(n) * 2 * math.Pi
					q := turnY(p.sub(v3{0, .22 + f*.13, 0}), a)
					q = turnZ(q, -.20-f*.34).sub(v3{1.18 - f*.27, 0, 0})
					cup := .22 * (q.x*q.x*.8 + q.z*q.z*1.6)
					h.put(ball(v3{q.x * .62, (q.y - cup) * 5.2, q.z * 1.05}, .56-f*.07)*.17, mix(1, .45, f/2), 0, .35, 1)
				}
			}
			h.put(ball(v3{p.x, (p.y - .62) * 1.35, p.z}, .34)*.75, 0, 1, .4, 1)
			return h
		}},
	}
}

func (s *scene) all(p v3) hit {
	h := s.at(p)
	if s.floor {
		h.put(p.y, 0, 0, .12, 1)
	}
	return h
}

func (s *scene) normal(p v3) v3 {
	const e = .0009
	d := func(q v3) float64 { return s.all(q).d }
	k1, k2, k3, k4 := v3{1, -1, -1}, v3{-1, -1, 1}, v3{-1, 1, -1}, v3{1, 1, 1}
	return k1.mul(d(p.add(k1.mul(e)))).add(k2.mul(d(p.add(k2.mul(e))))).add(k3.mul(d(p.add(k3.mul(e))))).add(k4.mul(d(p.add(k4.mul(e))))).unit()
}

func (s *scene) shadow(p v3) float64 {
	res, t := 1.0, .02
	for range 48 {
		d := s.all(p.add(s.sun.mul(t))).d
		res = math.Min(res, s.soft*d/t)
		if t += clamp(d, .02, .35); res < .004 || t > 11 {
			break
		}
	}
	res = clamp(res, 0, 1)
	return res * res * (3 - 2*res)
}

// ray is a point's light and its two colours.
func (s *scene) ray(o, d v3) (l, a, b float64) {
	t := 0.0
	var h hit
	found := false
	for range 200 {
		h = s.all(o.add(d.mul(t)))
		if h.d < .0006*(1+t*.3) {
			found = true
			break
		}
		if t += h.d; t > 42 {
			break
		}
	}
	back := .88 - .10*clamp(d.y*1.2+.15, 0, 1)
	if s.horizon > 0 {
		back = .88 - .22*clamp(d.y*1.5, 0, 1)
	}
	if !found {
		return back, 0, 0
	}
	p := o.add(d.mul(t))
	n := s.normal(p)
	occ, w := 0.0, 1.0
	for i := 1; i <= 5; i++ {
		e := .02 + .13*float64(i)
		occ += w * (e - s.all(p.add(n.mul(e))).d)
		w *= .7
	}
	ao := clamp(1-.85*occ, 0, 1)
	sun := clamp(n.dot(s.sun), 0, 1)
	if sun > 0 {
		sun *= s.shadow(p.add(n.mul(.004)))
	}
	sky := .5 + .5*n.y
	bounce := clamp(.5-.5*n.y, 0, 1)
	light := .74*sun + (.27*sky+.13*bounce)*ao
	half := s.sun.sub(d).unit()
	spec := math.Pow(clamp(n.dot(half), 0, 1), 12+90*h.gloss) * h.gloss * sun
	rim := math.Pow(1-clamp(-n.dot(d), 0, 1), 4) * h.gloss * .35 * ao
	light = light*h.grain + .55*spec + rim
	l = 1 - math.Exp(-1.75*light) // a film's shoulder, so nothing burns out
	l = clamp(l*1.09, 0, 1)
	fog := step(9, 26, t)
	if s.horizon > 0 {
		fog = .75 * step(12, 40, t)
	}
	return mix(l, back, fog), h.a * (1 - fog), h.b * (1 - fog*.5)
}

func main() {
	w := flag.Int("w", 1600, "how many points across")
	only := flag.String("only", "", "one scene by name")
	flag.Parse()
	for _, s := range scenes() {
		if *only != "" && *only != s.name {
			continue
		}
		W, H := *w, *w*5/8
		img := image.NewNRGBA(image.Rect(0, 0, W, H))
		f := s.look.sub(s.eye).unit()
		r := f.cross(v3{0, 1, 0}).unit()
		u := r.cross(f)
		var wg sync.WaitGroup
		rows := make(chan int)
		for range max(1, runtime.GOMAXPROCS(0)) {
			wg.Go(func() {
				for y := range rows {
					for x := range W {
						var l, a, b float64
						for i := range 4 {
							px := (float64(x)+.25+.5*float64(i&1)+.12*float64(i>>1))/float64(H)*2 - float64(W)/float64(H)
							py := 1 - (float64(y)+.25+.5*float64(i>>1))/float64(H)*2
							d := f.mul(s.lens).add(r.mul(px)).add(u.mul(py)).unit()
							dl, da, db := s.ray(s.eye, d)
							l, a, b = l+dl/4, a+da/4, b+db/4
						}
						img.SetNRGBA(x, y, color.NRGBA{uint8(l*255 + .5), uint8(clamp(a, 0, 1)*255 + .5), uint8(clamp(b, 0, 1)*255 + .5), 255})
					}
				}
			})
		}
		for y := range H {
			rows <- y
		}
		close(rows)
		wg.Wait()
		out, err := os.Create(filepath.Join(flag.Arg(0), s.name+".png"))
		if err == nil {
			err = png.Encode(out, img)
		}
		if err == nil {
			err = out.Close()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(s.name)
	}
}
