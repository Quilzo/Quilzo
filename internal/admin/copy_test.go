// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Whoever may let others in takes a copy with a key of its own, which is on
// the page and in no address; one that breaks off is not taken for a whole one.
func TestACopyIsTakenByWhoMay(t *testing.T) {
	srv, tok := admins(t, "dana")
	var fails error
	keys := []string{}
	srv.Copy = &Copy{Key: func() (string, error) { return "key-1", nil }, Name: func(time.Time) string { return "quilzo-2026-12-27.qzb" },
		Write: func(w io.Writer, key string, by Actor) error {
			keys = append(keys, key+" "+by.Name)
			if key != "key-1" {
				return errors.New("this is no key")
			}
			_, _ = w.Write([]byte("sealed"))
			return fails
		}}
	if page := get(t, srv, "/transfer", tok["dana"]).Body.String(); !strings.Contains(page, `action="/transfer/copy"`) {
		t.Error("it is not offered")
	}
	w := postForm(t, srv, "/transfer/copy", tok["dana"], "")
	if body := w.Body.String(); !strings.Contains(body, `value="key-1"`) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || len(keys) != 0 {
		t.Errorf("the page: %d %v", w.Code, w.Header())
	}
	w = postForm(t, srv, "/transfer/copy", tok["dana"], "key=key-1")
	if w.Body.String() != "sealed" || !strings.Contains(w.Header().Get("Content-Disposition"), "quilzo-2026-12-27.qzb") || keys[0] != "key-1 dana" {
		t.Errorf("the file: %d %v %v", w.Code, w.Header(), keys)
	}
	if w = postForm(t, srv, "/transfer/copy", tok["dana"], "key=mine"); w.Code != http.StatusSeeOther || strings.Contains(w.Header().Get("Location"), "mine") {
		t.Errorf("another key: %d %v", w.Code, w.Header())
	}
	if w = get(t, srv, "/transfer/copy", tok["dana"]); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("asked for by a link: %d", w.Code)
	}
	fails = errors.New("the disk")
	func() {
		defer func() {
			if recover() != http.ErrAbortHandler {
				t.Error("half a copy ends as a whole one")
			}
		}()
		postForm(t, srv, "/transfer/copy", tok["dana"], "key=key-1")
	}()
}
