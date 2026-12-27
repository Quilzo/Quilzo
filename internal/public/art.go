// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// artFile serves one of the pictures that come with the program, painted in
// this site's colours. Its address stays when those change, so it is asked
// again.
func (st *Site) artFile(w http.ResponseWriter, r *http.Request) {
	art.Serve(w, r, st.ArtColours, "public, max-age=600, stale-while-revalidate=86400")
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
