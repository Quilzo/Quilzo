// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
)

// A page is drawn from the site's own answers and nothing else: its styles
// arrive, another host's do not, and nothing it sends is taken, though the
// browser here has a network.
func TestAPictureOfAPageReachesNothingElse(t *testing.T) {
	path := localChromium(t)
	var mu sync.Mutex
	outside := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		outside++
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}))
	defer other.Close()
	asked := map[string]int{}
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.Method+" "+r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/s.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `body{margin:0;background:#f00}@media(max-width:500px){body{background:#00f}} .tall{height:3000px} .end{height:100px;background:#0f0}`)
		case "/shop":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><meta name=viewport content="width=device-width"><link rel=stylesheet href="/s.css"><img src="`+other.URL+`/spy.png"><div class=tall></div><div class=end></div>
				<script>fetch("`+other.URL+`/x");navigator.sendBeacon("/kept","x");fetch("/kept",{method:"POST"});try{new WebSocket("ws`+other.URL[4:]+`/")}catch(e){}</script>`)
		default:
			http.NotFound(w, r)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := cdp.Launch(ctx, cdp.Options{Path: path, Profile: filepath.Join(t.TempDir(), "p"), Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	base, _ := url.Parse("https://site.invalid")
	shoot := func(phone bool, part int) (Shot, image.Image) {
		t.Helper()
		s, err := Shoot(ctx, b, site, base, "/shop", phone, part)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(s.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		return s, img
	}
	is := func(img image.Image, x, y int, want color.RGBA) {
		t.Helper()
		r, g, bl, _ := img.At(x, y).RGBA()
		near := func(a uint32, b uint8) bool { d := int(a>>8) - int(b); return d < 40 && d > -40 }
		if !near(r, want.R) || !near(g, want.G) || !near(bl, want.B) {
			t.Errorf("at %d,%d it is %d %d %d, not %v", x, y, r>>8, g>>8, bl>>8, want)
		}
	}
	s, img := shoot(false, 0)
	if s.Part != 1 || s.Parts != 3 || img.Bounds().Dx() != cdp.DefaultWidth || img.Bounds().Dy() != ShotHeight {
		t.Errorf("part %d of %d, %v", s.Part, s.Parts, img.Bounds())
	}
	is(img, 600, 600, color.RGBA{R: 255})
	s, img = shoot(true, 9)
	if s.Part != 3 || img.Bounds().Dx() != PhoneWidth {
		t.Errorf("part %d of %d, %v", s.Part, s.Parts, img.Bounds())
	}
	is(img, 200, 20, color.RGBA{B: 255})
	is(img, 200, img.Bounds().Dy()-20, color.RGBA{G: 255})
	mu.Lock()
	defer mu.Unlock()
	if outside != 0 {
		t.Errorf("another host was asked %d times", outside)
	}
	if asked["GET /shop"] != 2 || asked["GET /s.css"] == 0 || asked["POST /kept"] != 0 {
		t.Errorf("the site was asked for %v", asked)
	}
	if _, err := Shoot(ctx, b, site, base, "https://elsewhere.example/", false, 1); err == nil {
		t.Error("another site's page was drawn")
	}
}
