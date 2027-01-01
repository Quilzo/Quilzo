// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/marking"
)

// Putting the banner where a template cannot forget it.
//
// # Why not in the templates
//
// Because a template can omit it, and the one that does is the one nobody
// checks. Marking is a control whose entire value is that it is never absent:
// a page without a banner does not look broken, it looks unclassified, and a
// reader treats it accordingly. Asking every template to include a variable
// makes the control depend on the least careful template in the deployment.
//
// So it is written into the response instead, after the page has rendered and
// before it is sent, on every HTML response this server produces -- pages,
// search results, the catalogue, an error. Templates cannot opt out because
// they are not consulted.
//
// # A page that cannot be marked is not served
//
// If the response has no body element to put the banner in, this refuses to
// send it. That is the correct direction for this particular failure: an
// unmarked page reaching a reader is the outcome the control exists to
// prevent, and a 500 that says so is recoverable in a way that a quietly
// unmarked page is not.

// bannerWriter holds an HTML response back so the banner can be put in it.
//
// Holding it is a real cost and is accepted here: a marking deployment is not
// optimising for throughput, and streaming a page whose banner is decided
// after the body would mean deciding it before the body, which is the
// arrangement that lets a template omit it.
//
// Only what may be a page is held. A response that says it is something else
// goes straight on: held until its handler ended, a film was in memory whole
// for each person watching it, and a stream of changes, which ends when the
// reader leaves, never arrived at all.
type bannerWriter struct {
	http.ResponseWriter
	// mark is what is done to the page before it goes.
	mark func(page []byte) ([]byte, error)
	buf  bytes.Buffer
	code int
	// wroteHeader records that the handler set a status, so it is preserved
	// rather than replaced with 200 when the body is flushed.
	wroteHeader bool
	// through says the response is no page and is on its way already.
	through bool
}

// WriteHeader decides whether the response is held. It is the last moment the
// headers can change, so a type declared by now is the type it is sent as.
//
// One that is not declared is held, and decided at the end from its first
// bytes. A handler that writes HTML and sets no Content-Type is served as HTML
// anyway -- Go sniffs the bytes and fills the header in -- so letting it pass
// here would send the page unmarked, and the browser would still render it as
// one. That is the exact failure this control exists to prevent, arrived at
// from the one direction nobody watches: not a template omitting the banner,
// but a handler omitting a header.
func (b *bannerWriter) WriteHeader(code int) {
	if b.wroteHeader {
		return
	}
	if code >= 100 && code < 200 {
		// On the way to an answer, and not the answer.
		b.ResponseWriter.WriteHeader(code)
		return
	}
	b.code, b.wroteHeader = code, true
	if b.Header().Get("Content-Type") != "" && !b.isHTML() {
		b.through = true
		b.ResponseWriter.WriteHeader(code)
	}
}

func (b *bannerWriter) Write(p []byte) (int, error) {
	if !b.wroteHeader {
		b.WriteHeader(http.StatusOK)
	}
	if b.through {
		return b.ResponseWriter.Write(p)
	}
	return b.buf.Write(p)
}

// FlushError sends what has been written, unless it may be a page: that is
// sent whole, with its banner, when the handler is done. It is answered here
// because http.ResponseController would otherwise unwrap to the connection and
// send the headers of a page that has not been marked.
func (b *bannerWriter) FlushError() error {
	if !b.wroteHeader {
		b.WriteHeader(http.StatusOK)
	}
	if !b.through {
		return nil
	}
	return http.NewResponseController(b.ResponseWriter).Flush()
}

// Unwrap gives http.ResponseController the writer underneath.
//
// Without it, everything a handler can only do through the connection — set a
// write deadline, take the socket — returns ErrNotSupported the moment
// marking is switched on, because this wrapper is in the way and says nothing
// about it. The media route sets a write deadline sized to the file it is
// about to send; a deployment with a classification banner would have had
// that silently do nothing.
func (b *bannerWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }

// isHTML reports whether this response will be rendered as a page.
func (b *bannerWriter) isHTML() bool {
	declared := b.ResponseWriter.Header().Get("Content-Type")
	if declared == "" {
		// What Go itself will put there.
		declared = http.DetectContentType(b.buf.Bytes())
	}
	return strings.HasPrefix(declared, "text/html")
}

// flush writes the marked body, or refuses.
func (b *bannerWriter) flush() {
	if b.through {
		return
	}
	if !b.isHTML() {
		// Passed through exactly as the handler wrote it. Nothing is added,
		// removed or re-encoded: a stylesheet has nowhere to put a banner and
		// this wrapper is not the place to change what a response says.
		b.ResponseWriter.WriteHeader(b.code)
		_, _ = b.ResponseWriter.Write(b.buf.Bytes())
		return
	}
	marked, err := b.mark(b.buf.Bytes())
	if err != nil {
		// Deliberately not the unmarked page. See the note above.
		b.ResponseWriter.Header().Set("Content-Type", "text/plain; charset=utf-8")
		b.ResponseWriter.Header().Set("Content-Length", "")
		b.ResponseWriter.WriteHeader(http.StatusInternalServerError)
		_, _ = b.ResponseWriter.Write([]byte(
			"this page could not be marked, so it has not been sent.\n\n" +
				err.Error() + "\n\nA page without its banner does not look " +
				"broken, it looks unclassified, and a reader treats it " +
				"accordingly.\n"))
		return
	}
	// The handler's was of the body before the banner went round it.
	b.ResponseWriter.Header().Set("Content-Length", strconv.Itoa(len(marked)))
	b.ResponseWriter.WriteHeader(b.code)
	_, _ = b.ResponseWriter.Write(marked)
}

// insertBanner puts the marking immediately inside the body and immediately
// before it closes.
//
// Both ends, always: a banner at the top of a long page is one a reader has
// scrolled past by the time they reach the part that matters, which is why
// every marking standard asks for it twice.
func insertBanner(body []byte, banner string) ([]byte, error) {
	open := bytes.Index(body, []byte("<body"))
	if open < 0 {
		return nil, errNoBody
	}
	openEnd := bytes.IndexByte(body[open:], '>')
	if openEnd < 0 {
		return nil, errNoBody
	}
	openEnd += open + 1

	closeAt := bytes.LastIndex(body, []byte("</body>"))
	if closeAt < 0 || closeAt < openEnd {
		return nil, errNoBody
	}

	// role="note" rather than a heading: it is not part of the document's
	// outline, and a screen reader announcing it as a section every time
	// would be worse than useless. aria-label names what it is, because
	// "SECRET//NOFORN" read aloud with no context is a puzzle.
	top := []byte(`<div class="classification-banner classification-top" ` +
		`role="note" aria-label="Classification banner">` +
		escapeBanner(banner) + `</div>`)
	bottom := []byte(`<div class="classification-banner classification-bottom" ` +
		`role="note" aria-label="Classification banner">` +
		escapeBanner(banner) + `</div>`)

	var out []byte
	out = append(out, body[:openEnd]...)
	out = append(out, top...)
	out = append(out, body[openEnd:closeAt]...)
	out = append(out, bottom...)
	out = append(out, body[closeAt:]...)
	return out, nil
}

// escapeBanner escapes a marking for HTML.
//
// A marking is configuration and should never contain markup, so this is belt
// and braces — but it is configuration somebody types, and the one time it
// does contain a stray character is not the time to discover the banner is an
// injection point.
func escapeBanner(s string) string { return bannerReplacer.Replace(s) }

// Built once. The banner is escaped twice on every marked page.
var bannerReplacer = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

var errNoBody = errNoBodyError{}

type errNoBodyError struct{}

func (errNoBodyError) Error() string {
	return "this response has no body element for the banner to go in"
}

// marked wraps a handler so every HTML response carries the banner.
func (st *Site) marked(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		policy := st.markingPolicy()
		if !policy.Enabled() {
			next.ServeHTTP(w, r)
			return
		}
		top, _ := policy.BannerHTML()
		bw := &bannerWriter{ResponseWriter: w, code: http.StatusOK,
			mark: func(page []byte) ([]byte, error) { return insertBanner(page, top) }}
		next.ServeHTTP(bw, r)
		if !bw.wroteHeader {
			bw.WriteHeader(http.StatusOK)
		}
		bw.flush()
	})
}

// markingPolicy is the deployment's scheme, or the zero policy.
func (st *Site) markingPolicy() marking.Policy {
	if st.Marking == nil {
		return marking.Policy{}
	}
	return *st.Marking
}
