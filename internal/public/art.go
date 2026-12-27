// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/etag"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// artFile serves one of the pictures that come with the program, painted in
// this site's colours. There are a few dozen addresses and no others, and
// what was painted is kept, so asking again and again costs nothing.
func (st *Site) artFile(w http.ResponseWriter, r *http.Request) {
	ref, ok := art.Parse(r.URL.Path)
	if !ok || st.ArtColours == nil || ref.String() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	colours := st.ArtColours(ref.Mood)
	tag := ref.Tag(colours)
	w.Header().Set("ETag", tag)
	// Its address stays when the site's colours change, so it is asked again.
	w.Header().Set("Cache-Control", "public, max-age=600, stale-while-revalidate=86400")
	if etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	b, err := art.Paint(ref, colours)
	if err != nil {
		http.Error(w, "this picture could not be made", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(b)
}

var reArtAddress = lazyre.New(regexp.QuoteMeta(art.Prefix) + `[a-z]+(?:\.[a-z]+)?(?:-[0-9]+)?\.jpg`)

// artIn is every such picture a file of the site names.
func artIn(b []byte, seen map[string]bool) {
	for _, a := range reArtAddress.FindAll(b, -1) {
		if _, ok := art.Parse(string(a)); ok {
			seen[strings.Clone(string(a))] = true
		}
	}
}
