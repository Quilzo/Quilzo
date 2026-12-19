// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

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

func iconPath(size int) string { return fmt.Sprintf("/icon-%d.png", size) }

// iconManifest is the manifest's icon list: the picture at its real size,
// a smaller copy at each of IconSizes it is larger than, and the maskable
// icon when there is one.
func (st *Site) iconManifest() []map[string]any {
	out := []map[string]any{}
	f, ok := st.iconFile()
	if !ok {
		return out
	}
	icon := map[string]any{"src": "/media/" + st.Icon, "type": f.MIME(), "purpose": "any"}
	if f.Width > 0 && f.Height > 0 {
		icon["sizes"] = fmt.Sprintf("%dx%d", f.Width, f.Height)
	}
	out = append(out, icon)
	for _, size := range IconSizes {
		if iconCopies(f, size) {
			out = append(out, map[string]any{"src": iconPath(size), "type": "image/png",
				"sizes": fmt.Sprintf("%dx%d", size, size), "purpose": "any"})
		}
	}
	if m, ok := st.maskableFile(); ok {
		icon := map[string]any{"src": "/media/" + st.IconMaskable, "type": m.MIME(), "purpose": "maskable"}
		if m.Width > 0 && m.Height > 0 {
			icon["sizes"] = fmt.Sprintf("%dx%d", m.Width, m.Height)
		}
		out = append(out, icon)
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
// picture larger than that, which can be made smaller here. The manifest
// names a copy and the site serves one by this, so neither names what the
// other does not have.
func iconCopies(f media.File, size int) bool {
	return f.Width == f.Height && f.Width > size && media.Resizable(f.Format)
}

// iconAt is the icon made size pixels square, once per picture and size.
func (st *Site) iconAt(size int) ([]byte, bool) {
	f, ok := st.iconFile()
	if !ok || !iconCopies(f, size) {
		return nil, false
	}
	key := fmt.Sprintf("%s/%d", st.Icon, size)
	if b, ok := st.iconSized.Load(key); ok {
		return b.([]byte), true
	}
	_, body, err := st.Media(st.Icon)
	if err != nil {
		return nil, false
	}
	b, err := media.IconAt(f.Format, body, size)
	if err != nil {
		return nil, false
	}
	st.iconSized.Store(key, b)
	return b, true
}

// iconAtSize answers /icon-SIZE.png. Not immutable as /media/ is: the
// address stays when site.icon names another picture.
func (st *Site) iconAtSize(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, ok := st.iconAt(size)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}
}

// favicon answers /favicon.ico with the site's icon.
func (st *Site) favicon(w http.ResponseWriter, r *http.Request) {
	if _, ok := st.iconFile(); !ok {
		http.NotFound(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/media/" + st.Icon
	st.mediaFile(w, r2)
}
