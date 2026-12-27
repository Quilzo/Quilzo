// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"fmt"
	"image/color"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/appicon"
	"github.com/quilzo/quilzo/internal/media"
)

// The site's icon: the picture in a browser tab, a bookmark and an
// installed app.
//
// # Why
//
// A published site had none. Every page of every site asked for
// /favicon.ico and got a 404, the tab showed a blank square, and the
// manifest that makes a site installable declared an empty list of icons —
// so an installed site got a letter on a coloured tile, chosen by the
// platform.
//
// # How
//
// One picture from the media library, named by its id in site.icon, so it
// passes the same checks as every other picture on the site and is served
// the same way. Pages link it in their head, the manifest declares it with
// its real size, and /favicon.ico answers with it for the requests a
// browser makes before it has read a page — and for the static copy, which
// carries it as a file.
//
// A site nobody chose a picture for is given one: the first letter of its
// name on its own colour (internal/appicon). A phone also asks for pictures
// of its own kind, which an owner should not have to know about, so each of
// those is made here from the one picture, or drawn with the letter.

// iconFile is the configured icon, when it names a picture the library has.
func (st *Site) iconFile() (media.File, bool) {
	if st.Icon == "" || !reID.MatchString(st.Icon) || st.Media == nil {
		return media.File{}, false
	}
	f, err := st.stat(st.Icon)
	if err != nil || f.Kind != media.Image {
		return media.File{}, false
	}
	return f, true
}

// iconLink is the head markup for the icon, or nothing.
func (st *Site) iconLink() string {
	if _, ok := st.iconFile(); !ok {
		return ""
	}
	return `<link rel="icon" href="/media/` + st.Icon + `">` + "\n"
}

// IconSizes are the sizes the manifest offers the icon at, beside the
// picture itself: Chrome's install criteria ask for an icon of 192 pixels
// and one of 512, and a site has one picture. Each is made from it, smaller
// and never larger, at /icon-192.png and /icon-512.png.
var IconSizes = []int{192, 512}

// madeIcon is a picture made for one place that asks for one.
type madeIcon struct {
	Path    string
	size    int
	purpose string
}

const (
	// iconAny is the picture as it is, for a tab, a window and a launcher
	// that shows it whole.
	iconAny = "any"
	// iconMaskable fills its square, for an Android phone that cuts its own
	// shape out of it.
	iconMaskable = "maskable"
	// iconMonochrome is a shape alone, which Android colours to match the
	// wallpaper and shows in the status bar beside a notification.
	iconMonochrome = "monochrome"
	// iconApple is the one an iPhone, an iPad and a Mac look for in a page's
	// head, and not in the manifest. It too is filled: they put black behind
	// what is clear.
	iconApple = "apple"
)

func iconPath(size int) string { return fmt.Sprintf("/icon-%d.png", size) }

const (
	appleIconPath  = "/apple-touch-icon.png"
	monochromePath = "/icon-monochrome-512.png"
)

// madeIcons is every one of them.
var madeIcons = func() []madeIcon {
	out := []madeIcon{{appleIconPath, 180, iconApple}, {monochromePath, 512, iconMonochrome}}
	for _, size := range IconSizes {
		out = append(out, madeIcon{iconPath(size), size, iconAny},
			madeIcon{fmt.Sprintf("/icon-maskable-%d.png", size), size, iconMaskable})
	}
	return out
}()

// iconManifest is the manifest's icon list: the picture at its real size and
// each of madeIcons there is for it, or the letter at each.
func (st *Site) iconManifest() []map[string]any {
	out := []map[string]any{}
	theirs := func(id string, f media.File, purpose string) {
		icon := map[string]any{"src": "/media/" + id, "type": f.MIME(), "purpose": purpose}
		if f.Width > 0 && f.Height > 0 {
			icon["sizes"] = fmt.Sprintf("%dx%d", f.Width, f.Height)
		}
		out = append(out, icon)
	}
	if f, ok := st.iconFile(); ok {
		theirs(st.Icon, f, iconAny)
	}
	m, masked := st.maskableFile()
	for _, purpose := range []string{iconAny, iconMaskable, iconMonochrome} {
		if purpose == iconMaskable && masked {
			theirs(st.IconMaskable, m, purpose)
			continue
		}
		for _, ic := range madeIcons {
			if ic.purpose == purpose && st.makes(ic) {
				out = append(out, map[string]any{"src": ic.Path, "type": "image/png",
					"sizes": fmt.Sprintf("%dx%d", ic.size, ic.size), "purpose": purpose})
			}
		}
	}
	return out
}

// maskableFile is the configured maskable icon, when it names a picture the
// library has.
func (st *Site) maskableFile() (media.File, bool) {
	if st.IconMaskable == "" || !reID.MatchString(st.IconMaskable) || st.Media == nil {
		return media.File{}, false
	}
	f, err := st.stat(st.IconMaskable)
	if err != nil || f.Kind != media.Image {
		return media.File{}, false
	}
	return f, true
}

// iconCopies says a copy of the icon is made at size: from a square
// picture larger than that, which can be made smaller here.
func iconCopies(f media.File, size int) bool {
	return f.Width == f.Height && f.Width > size && media.Resizable(f.Format)
}

// iconFrom is the picture ic is made from, and whether it is put on a square
// of colour. No picture is the letter. ok is false for one there is nothing
// to make from: a picture is never enlarged, and the shape alone cannot be
// told from a photograph. The manifest names an icon and the site serves one
// by this, so neither names what the other does not have.
func (st *Site) iconFrom(ic madeIcon) (id string, framed, ok bool) {
	if ic.purpose == iconApple || ic.purpose == iconMaskable {
		if m, masked := st.maskableFile(); masked && iconCopies(m, ic.size) {
			return st.IconMaskable, false, true
		}
	}
	own, has := st.iconFile()
	switch {
	case !has:
		return "", false, true
	case ic.purpose == iconAny:
		return st.Icon, false, iconCopies(own, ic.size)
	}
	return st.Icon, true, ic.purpose != iconMonochrome && media.Framed(own, ic.size)
}

func (st *Site) makes(ic madeIcon) bool {
	_, _, ok := st.iconFrom(ic)
	return ok
}

// makeIcon is ic, made once for each picture, or name and colour, and size.
func (st *Site) makeIcon(ic madeIcon) ([]byte, bool) {
	id, framed, ok := st.iconFrom(ic)
	if !ok {
		return nil, false
	}
	key := strings.Join([]string{ic.purpose, strconv.Itoa(ic.size), id, st.Background}, "\x00")
	if id == "" {
		key = strings.Join([]string{ic.purpose, strconv.Itoa(ic.size), "", st.ThemeColour, st.siteName()}, "\x00")
	}
	if b, ok := st.iconSized.Load(key); ok {
		return b.([]byte), true
	}
	b, err := st.drawIcon(ic, id, framed)
	if err != nil {
		return nil, false
	}
	st.iconSized.Store(key, b)
	return b, true
}

func (st *Site) drawIcon(ic madeIcon, id string, framed bool) ([]byte, error) {
	if id == "" {
		shape := appicon.Rounded
		switch ic.purpose {
		case iconApple, iconMaskable:
			shape = appicon.Square
		case iconMonochrome:
			shape = appicon.Letter
		}
		return appicon.For(st.siteName(), st.ThemeColour).PNG(ic.size, shape), nil
	}
	f, body, err := st.Media(id)
	if err != nil {
		return nil, err
	}
	if !framed {
		return media.IconAt(f.Format, body, ic.size)
	}
	behind, ok := appicon.Hex(st.Background)
	if !ok {
		behind = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	}
	return media.IconOn(f.Format, body, ic.size, behind)
}

// iconAt answers one of madeIcons. Not immutable as /media/ is: the address
// stays when site.icon names another picture.
func (st *Site) iconAt(ic madeIcon) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, ok := st.makeIcon(ic)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}
}

// favicon answers /favicon.ico with the site's icon, or with the letter: a
// browser asks for it on its own, before it has read a page.
func (st *Site) favicon(w http.ResponseWriter, r *http.Request) {
	if _, ok := st.iconFile(); !ok {
		st.iconAt(madeIcon{"/favicon.ico", 48, iconAny})(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/media/" + st.Icon
	st.mediaFile(w, r2)
}
