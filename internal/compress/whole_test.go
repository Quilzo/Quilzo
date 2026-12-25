// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package compress

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func ask(t *testing.T, h http.Handler, method, path string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("%s was not compressed", path)
		return w, w.Body.String()
	}
	zr, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Error(err)
		return w, ""
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Error(err)
	}
	return w, string(b)
}

// What everybody is sent is compressed once, and every page comes back as
// itself; what one visitor is sent is not kept.
func TestTheCompressedCopyOfAPublicPageIsKept(t *testing.T) {
	copies := &kept{}
	page := func(path string) string { return strings.Repeat("this is "+path+". ", 200) }
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &writer{ResponseWriter: w, code: http.StatusOK, kept: copies}
		defer cw.close()
		body := page(r.URL.Path)
		cw.Header().Set("Content-Type", "text/html")
		cw.Header().Set("ETag", `"one"`)
		switch {
		case strings.HasPrefix(r.URL.Path, "/mine"):
			cw.Header().Set("Cache-Control", "private, max-age=0")
			cw.Header().Set("Content-Length", strconv.Itoa(len(body)))
		case strings.HasPrefix(r.URL.Path, "/says-nothing"):
			cw.Header().Set("Content-Length", strconv.Itoa(len(body)))
		case strings.HasPrefix(r.URL.Path, "/in-parts"):
			cw.Header().Set("Cache-Control", "public, max-age=0")
			cw.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = io.WriteString(cw, body[:MinSize+10])
			_, _ = io.WriteString(cw, body[MinSize+10:])
			return
		case strings.HasPrefix(r.URL.Path, "/failed"):
			cw.Header().Set("Cache-Control", "public, max-age=0")
			cw.Header().Set("Content-Length", strconv.Itoa(len(body)))
			cw.WriteHeader(http.StatusInternalServerError)
		default:
			cw.Header().Set("Cache-Control", "public, max-age=0")
			cw.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		_, _ = io.WriteString(cw, body)
	})
	for _, p := range []string{"/mine", "/says-nothing", "/in-parts", "/failed"} {
		if _, got := ask(t, h, "GET", p); got != page(p) {
			t.Errorf("%s came back as something else (%d bytes)", p, len(got))
		}
	}
	if n := len(copies.by); n != 0 {
		t.Errorf("%d copies are kept of answers that are not whole and everybody's", n)
	}
	for range 2 {
		for _, p := range []string{"/a", "/b"} {
			w, got := ask(t, h, "GET", p)
			if got != page(p) {
				t.Errorf("%s came back as something else", p)
			}
			if n := w.Header().Get("Content-Length"); n != strconv.Itoa(w.Body.Len()) {
				t.Errorf("%s says it is %s bytes and is %d", p, n, w.Body.Len())
			}
			if w.Header().Get("ETag") != `W/"one"` || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
				t.Errorf("%s: %v", p, w.Header())
			}
		}
	}
	if n := len(copies.by); n != 2 {
		t.Errorf("two pages are kept as %d copies", n)
	}
}

// A flood of different pages does not fill the memory, and nobody is given
// another page's bytes while it goes on.
func TestTheCopiesKeptAreBounded(t *testing.T) {
	var k kept
	// Bytes that do not compress, so each copy is about as long as its body.
	body := func(i int) []byte {
		b := make([]byte, 64<<10)
		x := uint32(i)*2654435761 + 1
		for j := range b {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			b[j] = byte(x)
		}
		return b
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			for i := range 100 {
				want := body(g*1000 + i)
				out, err := k.of(want)
				if err != nil {
					t.Error(err)
					return
				}
				zr, err := gzip.NewReader(bytes.NewReader(out))
				if err != nil {
					t.Error(err)
					return
				}
				if got, err := io.ReadAll(zr); err != nil || !bytes.Equal(got, want) {
					t.Error("a body came back as another", err)
				}
			}
		})
	}
	wg.Wait()
	held := 0
	for _, b := range k.by {
		held += len(b)
	}
	if held != k.size || held > keptMost || len(k.by) < 2 {
		t.Errorf("%d bytes are held in %d copies, counted as %d, and the most is %d", held, len(k.by), k.size, keptMost)
	}
	if out, err := k.of(bytes.Repeat(body(1), 40)); err != nil || len(out) < keptMost/8 {
		t.Fatal(fmt.Sprint("the large body this tests with is not large: ", len(out), " ", err))
	}
	if held2 := k.size; held2 != held {
		t.Errorf("one page took an eighth of what is kept (%d, then %d)", held, held2)
	}
}
