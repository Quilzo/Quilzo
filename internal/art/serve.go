// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package art

import (
	"net/http"

	"github.com/quilzo/quilzo/internal/etag"
)

// Serve answers with one of the pictures that come with the program, painted
// in the colours it is given: a site's own on the site, and a draft's in its
// preview. There are a few dozen addresses and no others, and what was
// painted is kept, so asking again and again costs nothing.
func Serve(w http.ResponseWriter, r *http.Request, colours func(mood string) Palette, cache string) {
	ref, ok := Parse(r.URL.Path)
	if !ok || colours == nil || ref.String() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	pal := colours(ref.Mood)
	tag := ref.Tag(pal)
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", cache)
	if etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	b, err := Paint(ref, pal)
	if err != nil {
		http.Error(w, "this picture could not be made", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(b)
}
