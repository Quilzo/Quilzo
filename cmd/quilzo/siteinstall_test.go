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

	in, base := siteInstall(root)()
	if base != "https://gram.example" {
		t.Errorf("the address is %q", base)
	}
	if !in.Offline || len(in.Shots) != 1 || in.Shots[0].ID != wide || !in.Shots[0].Wide ||
		in.Shots[0].File.Width != 1280 {
		t.Fatalf("%+v", in)
	}
	if len(in.Problems) != 1 || in.Problems[0].ID != small ||
		!strings.Contains(in.Problems[0].Why, "between 320 and 3840") {
		t.Errorf("the small picture was not said to be left out: %+v", in.Problems)
	}
	if s := in.Summary(); !strings.Contains(s, "reads offline") || !strings.Contains(s, "1 screenshot for a desktop") {
		t.Errorf("the summary is %q", s)
	}
}
