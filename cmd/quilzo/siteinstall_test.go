// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/render"
)

// shotPNG is a plain picture of the given size.
func shotPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The Design screen reads the settings and the library the site reads, by
// the manifest's own rules: a picture the manifest would leave out is said
// to be left out there, with why.
func TestTheDesignScreenReadsTheInstallAsTheSiteServesIt(t *testing.T) {
	root := demoStore(t)
	lib, err := openMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, w, h int) string {
		body := shotPNG(t, w, h)
		f, err := media.Accept(name, body, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		f.Alt = "The site, " + name
		if err := lib.Put(f, body); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	wide, small := put("home.png", 1280, 720), put("thumb.png", 300, 200)

	c, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"site.screenshots": wide + ", " + small,
		"site.offline": "true", "site.base_url": "https://gram.example"} {
		if err := c.Set(k, v, "the install dialog", "dana"); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}

	design := &Design{Layouts: render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body></body></html>`)}
	in := siteInstall(root, func() *Design { return design })()
	if in.BaseURL != "https://gram.example" {
		t.Errorf("the address is %q", in.BaseURL)
	}
	if !in.Offline || len(in.Shots) != 1 || in.Shots[0].ID != wide || !in.Shots[0].Wide ||
		in.Shots[0].File.Width != 1280 {
		t.Fatalf("%+v", in)
	}
	if len(in.Problems) != 1 || in.Problems[0].ID != small ||
		!strings.Contains(in.Problems[0].Why, "between 320 and 3840") {
		t.Errorf("the small picture was not said to be left out: %+v", in.Problems)
	}
	// It is the site's own check, so a left-out picture is a thing to change,
	// and the shortcuts are the demo's menu.
	if f := in.Findings; len(f) == 0 || !strings.Contains(in.Summary(), "quilzo site check") {
		t.Errorf("%q %+v", in.Summary(), f)
	}
	left := false
	for _, f := range in.Findings {
		left = left || (f.Setting == "site.screenshots" && strings.Contains(f.Says, "between 320 and 3840"))
	}
	if !left || len(in.Manifest.Shortcuts) == 0 {
		t.Errorf("the left-out picture or the shortcuts are missing: %+v %+v", in.Findings, in.Manifest.Shortcuts)
	}
}
