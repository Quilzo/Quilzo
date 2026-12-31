// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/store"
)

// A shop whose content cannot be read does not say that it never opened, to a
// visitor or to an update that asks whether the new release works.
func TestASiteThatCannotBeReadIsNotSaidToBeEmpty(t *testing.T) {
	get := func(st *Site, at string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		st.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, at, nil))
		return rec
	}
	empty, err := store.Open(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	st := &Site{Store: empty, Index: "index"}
	if r := get(st, "/"); r.Code != 503 || r.Header().Get(NotOpen) != NotOpenYet || !strings.Contains(r.Body.String(), "Not open yet") {
		t.Errorf("an empty one: %d %q %s", r.Code, r.Header().Get(NotOpen), r.Body)
	}

	st = published(t, map[string]any{"index": map[string]any{"title": "Marginalia"}})
	if r := get(st, "/"); r.Code != 200 {
		t.Fatalf("it is not served: %d", r.Code)
	}
	live := st.served()
	broken := filepath.Join(st.Store.Root(), "objects", live[:2], live[2:])
	_ = os.Chmod(broken, 0o600)
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	st.pageSet = nil // As a program that has just started.
	for _, at := range []string{"/", "/search?q=x", "/llms.txt"} {
		r := get(st, at)
		if r.Code < 500 || r.Header().Get(NotOpen) != "" || strings.Contains(strings.ToLower(r.Body.String()), "nothing is published") {
			t.Errorf("%s: %d %q %s", at, r.Code, r.Header().Get(NotOpen), r.Body)
		}
	}
}
