// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package oauthas

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A connection whose end could not be written goes on, and is not said to
// have ended: not to who asked, not to the app and not in the log.
func TestAnEndThatWasNotWrittenIsNotSaid(t *testing.T) {
	r := newRig(t)
	out, _ := r.connect(t)
	grants, err := r.Store.Grants()
	if err != nil || len(grants) != 1 {
		t.Fatal(grants, err)
	}
	id := grants[0].ID

	// Readable, and nothing can be written: as a full disk leaves it.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder nobody may write to is not one here")
	}
	if err := os.Chmod(r.Store.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Store.Dir, 0o700) })
	if err := r.End(id, "sam", "removed"); err == nil || errors.Is(err, ErrNoConnection) {
		t.Errorf("ending it: %v", err)
	}
	if n, err := r.EndWhere(FromHost("*"), "sam", "no longer allowed"); err == nil || n != 0 {
		t.Errorf("ending every one: %d, %v", n, err)
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(url.Values{
		"token": {out["refresh_token"].(string)}, "client_id": {appID}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.Revoke(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("the app ending it: %d", w.Code)
	}
	if slices.Contains(r.records, "oauth.disconnected") {
		t.Error("the log says it ended")
	}
}
