// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/menu"
)

// pictures is a media library of real PNGs, so a copy made of one is made
// from its pixels.
type pictures map[string]struct {
	f    media.File
	body []byte
}

func (p pictures) add(t *testing.T, c byte, format string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat(string(c), 64)
	p[id] = struct {
		f    media.File
		body []byte
	}{media.File{ID: id, Format: format, Kind: media.Image, Width: w, Height: h, Alt: "A picture"}, b.Bytes()}
	return id
}

func (p pictures) wire(st *Site) {
	st.Media = func(id string) (media.File, []byte, error) {
		if e, ok := p[id]; ok {
			return e.f, e.body, nil
		}
		return media.File{}, nil, http.ErrMissingFile
	}
	st.MediaStat = func(id string) (media.File, error) {
		f, _, err := st.Media(id)
		return f, err
	}
}

func manifestIcons(t *testing.T, st *Site) []AppIcon {
	t.Helper()
	var m AppManifest
	if err := json.Unmarshal(get(st, "/manifest.webmanifest", nil).Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m.Icons
}

// whole is the icons shown as they are, without those made to be shaped or
// coloured by the phone.
func whole(icons []AppIcon) []AppIcon {
	return slices.DeleteFunc(slices.Clone(icons), func(ic AppIcon) bool { return ic.Purpose != "any" })
}

// One picture is offered at the sizes installing asks for: Chrome's
// criteria name an icon of 192 pixels and one of 512, and a site has one
// picture. Each copy is made from it, smaller and never larger, and served.
func TestTheIconIsOfferedAtTheSizesInstallingAsksFor(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	lib := pictures{}
	big := lib.add(t, 'a', "png", 600, 600)
	exact := lib.add(t, 'b', "png", 512, 512)
	wide := lib.add(t, 'c', "png", 800, 600)
	small := lib.add(t, 'd', "png", 100, 100)
	webp := lib.add(t, 'e', "webp", 1024, 1024)
	mask := lib.add(t, 'f', "png", 512, 512)
	lib.wire(st)

	st.Icon = big
	icons := whole(manifestIcons(t, st))
	var srcs []string
	for _, ic := range icons {
		srcs = append(srcs, ic.Src+" "+ic.Sizes+" "+ic.Purpose)
	}
	if strings.Join(srcs, "|") != "/media/"+big+" 600x600 any|/icon-192.png 192x192 any|/icon-512.png 512x512 any" {
		t.Fatalf("icons %v", srcs)
	}
	for _, size := range IconSizes {
		w := get(st, iconPath(size), nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("%s: %d %s", iconPath(size), w.Code, w.Header().Get("Content-Type"))
		}
		img, err := png.Decode(w.Body)
		if err != nil || img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Fatalf("%s is not %d square: %v %v", iconPath(size), size, img.Bounds(), err)
		}
	}

	// A picture of 512 is the 512 itself; only the smaller copy is made.
	st.Icon = exact
	if icons := whole(manifestIcons(t, st)); len(icons) != 2 || icons[1].Src != "/icon-192.png" {
		t.Errorf("a 512-pixel icon: %+v", icons)
	}
	if get(st, "/icon-512.png", nil).Code != 404 {
		t.Error("a copy as large as the picture was made")
	}
	// Not square, too small or WebP: no copies, and nothing served.
	for _, id := range []string{wide, small, webp} {
		st.Icon = id
		if icons := whole(manifestIcons(t, st)); len(icons) != 1 {
			t.Errorf("%.1s: %+v", id, icons)
		}
		if get(st, "/icon-192.png", nil).Code != 404 {
			t.Errorf("%.1s: a copy was served", id)
		}
	}

	// A static copy carries the copies the manifest names, and none it
	// does not.
	for _, c := range []struct {
		icon string
		want []int
	}{{big, []int{192, 512}}, {exact, []int{192}}, {small, nil}} {
		st.Icon = c.icon
		files, err := st.Bundle()
		if err != nil {
			t.Fatalf("%.1s: %v", c.icon, err)
		}
		for _, size := range IconSizes {
			body, ok := files[strings.TrimPrefix(iconPath(size), "/")]
			if ok != slices.Contains(c.want, size) {
				t.Errorf("%.1s: the copy of %d is bundled: %v", c.icon, size, ok)
				continue
			}
			if img, err := png.Decode(bytes.NewReader(body)); ok && (err != nil || img.Bounds().Dx() != size) {
				t.Errorf("%.1s: the bundled copy of %d: %v", c.icon, size, err)
			}
		}
	}

	// The maskable icon is declared as such.
	st.Icon, st.IconMaskable = big, mask
	icons = manifestIcons(t, st)
	if last := icons[len(icons)-1]; last.Src != "/media/"+mask || last.Purpose != "maskable" || last.Sizes != "512x512" {
		t.Errorf("maskable: %+v", icons)
	}
	// Not one the library does not hold, nor one that is not an id, even
	// where a library answers for it, since the manifest makes its address:
	// those made from the icon itself take its place.
	lib["../"+mask] = lib[mask]
	for _, id := range []string{strings.Repeat("9", 64), "../" + mask} {
		st.IconMaskable = id
		for _, ic := range manifestIcons(t, st) {
			if ic.Purpose == "maskable" && !strings.HasPrefix(ic.Src, "/icon-maskable-") {
				t.Errorf("%q was declared as the maskable icon", id)
			}
		}
	}
}

func findingFor(in Install, setting string) (AppFinding, bool) {
	for _, f := range in.Findings {
		if f.Setting == setting {
			return f, true
		}
	}
	return AppFinding{}, false
}

// The check says what stops an install, and what would make it better,
// each with the setting that changes it; and what each platform gives.
func TestTheInstallCheckSaysWhatStopsItAndWhatToChange(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	lib := pictures{}
	icon := lib.add(t, 'a', "png", 512, 512)
	mask := lib.add(t, 'b', "png", 512, 512)
	small := lib.add(t, 'c', "png", 256, 256)
	webp := lib.add(t, 'd', "webp", 1024, 1024)
	tiny := lib.add(t, '1', "png", 100, 100)
	oblong := lib.add(t, '2', "png", 800, 600)
	wideShot := lib.add(t, 'e', "png", 1280, 720)
	tallShot := lib.add(t, 'f', "png", 720, 1280)
	lib.wire(st)

	// Nothing set: no name, an address served over http, and no icon, for
	// which the letter stands in and stops nothing.
	st.Name, st.BaseURL = "", "http://shop.example"
	in := st.Install()
	if !in.Stops() || !strings.HasPrefix(in.Summary(), "not installable in Chrome, Edge or Android") {
		t.Fatalf("a site with no name installs: %q", in.Summary())
	}
	for _, setting := range []string{"site.name", "site.base_url"} {
		if f, ok := findingFor(in, setting); !ok || !f.Stops {
			t.Errorf("%s does not stop the install: %+v", setting, in.Findings)
		}
	}
	if f, ok := findingFor(in, "site.icon"); !ok || f.Stops || !strings.Contains(f.Says, "the first letter of its name") {
		t.Errorf("no icon: %+v", in.Findings)
	}
	for i, f := range in.Findings {
		if i > 0 && f.Stops && !in.Findings[i-1].Stops {
			t.Errorf("what stops it is not said first: %+v", in.Findings)
		}
	}
	if !strings.HasPrefix(in.Platforms[0].Gets, "no install offered") ||
		!strings.HasPrefix(in.Platforms[1].Gets, "no install offered") {
		t.Errorf("%+v", in.Platforms)
	}

	// On the machine it runs on, http is enough to try it.
	st.BaseURL = "http://localhost:8090"
	if f, ok := findingFor(st.Install(), "site.base_url"); ok {
		t.Errorf("localhost: %+v", f)
	}
	// No address at all: not known, so said, and not counted as stopping.
	st.BaseURL = ""
	if f, ok := findingFor(st.Install(), "site.base_url"); !ok || f.Stops || !strings.Contains(f.Says, "not known") {
		t.Errorf("no address: %+v", f)
	}

	// An icon Chromium will not install with stops it, and says why: none
	// square, or none of 144 pixels, which is Chromium's own rule.
	st.Name, st.BaseURL = "Gram", "https://gram.example"
	for id, says := range map[string]string{
		tiny:   "its icon is 100 pixels square, and installing needs one of 144 or more: use a picture at least 512 pixels square",
		oblong: "its icon is 800×600, and installing needs a square one",
	} {
		st.Icon = id
		if f, ok := findingFor(st.Install(), "site.icon"); !ok || f.Says != says || !f.Stops {
			t.Errorf("%.1s: %+v", id, f)
		}
	}
	// One it installs with, that cannot give both sizes Chrome asks for,
	// is a thing to improve, and says why.
	for id, says := range map[string]string{
		small: "Chrome asks for icons of 192 and 512 pixels, and its icon is 256 pixels square, so there is none of 512 pixels: use a picture at least 512 pixels square",
		webp:  "Chrome asks for icons of 192 and 512 pixels, and its icon is WEBP, of which no copy of 192 or 512 pixels can be made here: use a PNG",
	} {
		st.Icon = id
		in := st.Install()
		if f, ok := findingFor(in, "site.icon"); !ok || f.Says != says || f.Stops || in.Stops() {
			t.Errorf("%.1s: %+v", id, f)
		}
	}

	// Everything set: it installs, and nothing is left to change.
	st.Icon, st.IconMaskable, st.Description, st.Offline = icon, mask, "A small press.", true
	st.Screenshots = []string{wideShot, tallShot}
	in = st.Install()
	if in.Stops() || len(in.Findings) != 0 || in.Summary() != "installs as an app that reads offline" {
		t.Fatalf("%q %+v", in.Summary(), in.Findings)
	}
	for _, want := range []string{"the larger install dialog, with 1 screenshot", "in the launcher's own shape"} {
		if !strings.Contains(in.Platforms[0].Gets+in.Platforms[1].Gets, want) {
			t.Errorf("platforms lack %q: %+v", want, in.Platforms)
		}
	}
	if len(in.Platforms) != 5 {
		t.Errorf("%d platforms", len(in.Platforms))
	}

	// Each thing to improve, one at a time, names its setting.
	for _, c := range []struct {
		setting    string
		undo, redo func()
	}{
		{"site.description", func() { st.Description = "" }, func() { st.Description = "A small press." }},
		{"site.offline", func() { st.Offline = false }, func() { st.Offline = true }},
		{"site.screenshots", func() { st.Screenshots = []string{wideShot} }, func() { st.Screenshots = []string{wideShot, tallShot} }},
		{"site.screenshots", func() { st.Screenshots = []string{tallShot} }, func() { st.Screenshots = []string{wideShot, tallShot} }},
	} {
		c.undo()
		in := st.Install()
		f, ok := findingFor(in, c.setting)
		if !ok || f.Stops || in.Stops() || len(in.Findings) != 1 ||
			!strings.Contains(in.Summary(), "1 thing to improve, which quilzo site check names") {
			t.Errorf("%s: %+v %q", c.setting, in.Findings, in.Summary())
		}
		c.redo()
	}

	// Android's shapes are cut from the one picture, unless no copy of it
	// can be made here.
	st.IconMaskable = ""
	if in := st.Install(); len(in.Findings) != 0 {
		t.Errorf("one picture is not enough: %+v", in.Findings)
	}
	st.Icon = webp
	if f, ok := findingFor(st.Install(), "site.icon_maskable"); !ok || f.Stops {
		t.Errorf("a WebP icon alone: %+v", f)
	}
	st.Icon, st.IconMaskable = icon, mask

	// Shortcuts and the share sheet are what the manifest carries.
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "a", Label: "About", Kind: menu.Page, Target: "about"}}}); err != nil {
		t.Fatal(err)
	}
	st.Menus = func() (*menu.Set, error) { return set, nil }
	if in := st.Install(); len(in.Manifest.Shortcuts) != 1 || !strings.Contains(in.Platforms[0].Gets, "1 shortcut on its icon") {
		t.Errorf("%+v %+v", in.Manifest.Shortcuts, in.Platforms[0])
	}
}
