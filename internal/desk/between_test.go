// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestWhatIsShownWhileTheStudioIsNotThere(t *testing.T) {
	again := 0
	b := &Between{Again: func() { again++ }, Why: func() string { return "Windows said <no>." }}
	h := b.Handler()
	get := func(at string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", at, nil))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s: %d %v", at, w.Code, w.Header())
		}
		return w.Body.String()
	}
	for at, want := range map[string]string{Coming: "Opening your web app…", Stopped: "What you saved is still there.", Wrong: "Windows said &lt;no&gt;."} {
		if s := get("/" + at); !strings.Contains(s, want) {
			t.Errorf("%s does not say %q: %s", at, want, s)
		}
	}
	for _, m := range regexp.MustCompile(`(?:href|src)="(/[^"]*)"`).FindAllStringSubmatch(get("/wait"), -1) {
		get(m[1])
	}
	press := func(key string) int {
		r := httptest.NewRequest("POST", "/again", strings.NewReader(url.Values{"key": {key}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := press("guessed"); code != 403 || again != 0 {
		t.Errorf("a stranger's press: %d, %d", code, again)
	}
	key := regexp.MustCompile(`name="key" value="([^"]+)"`).FindStringSubmatch(get("/stopped"))
	if code := press(key[1]); code != 303 || again != 1 {
		t.Errorf("a press: %d, %d", code, again)
	}
}
