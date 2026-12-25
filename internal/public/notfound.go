// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "net/http"

// notFound serves a 404 that belongs to the site.
//
// Go's http.NotFound writes "404 page not found" as plain text. On a CMS whose
// entire visible surface is otherwise designed, that is the one page a visitor
// is most likely to reach from a stale link or a search result, rendered as a
// debugging string.
//
// It carries no content from the request. Reflecting the path a visitor asked
// for is the standard way a 404 page becomes a cross-site scripting hole, and
// the path is already in their address bar — showing it back adds nothing they
// cannot see.
func (st *Site) notFound(w http.ResponseWriter, r *http.Request) {
	switch {
	case IsAdminPath(r.URL.Path):
		st.signal(AdminHunt, huntedPath(r.URL.Path), r)
	case IsForeignProbe(r.URL.Path):
		st.signal(ForeignProbe, huntedPath(r.URL.Path), r)
	}
	st.notFoundPage(w, r)
}

// notFoundPage writes the site's own 404 and counts nothing: for an address
// that is the site's own to answer for, its agent interface asked for as a
// page among them (page), where the same answer is no sign of anybody
// hunting for the admin.
func (st *Site) notFoundPage(w http.ResponseWriter, r *http.Request) {
	st.plain(w, r, http.StatusNotFound, plainPage{title: "Page not found",
		text: "There is nothing at this address. It may have been moved or removed.",
		link: "/", linkText: "Go to the home page"})
}
