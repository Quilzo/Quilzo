// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"strings"
	"testing"
)

// A page kept for members by a word instead of a true is not served to
// everybody, and no list of pages names it.
func TestAPageKeptForMembersByAWordIsClosed(t *testing.T) {
	st := published(t, map[string]any{
		"index": map[string]any{"title": "Home", "body": "Hello."},
		"staff": map[string]any{"title": "Staff", "body": "The key is under the third pot.", MembersOnlyField: "True"},
		"open":  map[string]any{"title": "Open", "body": "Come in.", MembersOnlyField: "no"},
	})
	for path, want := range map[string]bool{"/staff": false, "/open": true} {
		w := get(st, path, nil)
		if (w.Code == http.StatusOK) != want || strings.Contains(w.Body.String(), "third pot") {
			t.Errorf("%s answers %d", path, w.Code)
		}
	}
	if s := get(st, "/sitemap.xml", nil).Body.String(); strings.Contains(s, "/staff") || !strings.Contains(s, "/open") {
		t.Errorf("the sitemap: %s", s)
	}
}
