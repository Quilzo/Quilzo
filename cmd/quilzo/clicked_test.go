// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A program opened with two clicks starts Quilzo, opens the one that is
// already running, and keeps the window until what went wrong has been read.
func TestAProgramOpenedWithTwoClicksStartsQuilzo(t *testing.T) {
	serve := func(page string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/signin" {
				t.Errorf("asked for %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(page))
		}))
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://")
	}
	free := httptest.NewServer(nil)
	nobody := strings.TrimPrefix(free.URL, "http://")
	free.Close()

	for _, c := range []struct {
		name, at      string
		fails         error
		starts, opens bool
		code, left    int
		says          string
	}{
		{"nothing is running", nobody, nil, true, false, 0, 1, ""},
		{"Quilzo is running", serve("<title>Sign in - Quilzo</title>"), nil, false, true, 0, 1, "already running"},
		{"another program is there", serve("<title>Something else</title>"), errors.New("8080 is taken"), true, false, 1, 0, "Press Enter"},
		{"it would not start", nobody, errors.New("no"), true, false, 1, 0, "Press Enter"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var say bytes.Buffer
			in := strings.NewReader("\n")
			started, opened := false, ""
			code := clicked(c.at, in, &say, func(u string) { opened = u }, func() error { started = true; return c.fails })
			if started != c.starts || (opened != "") != c.opens || code != c.code {
				t.Errorf("started %v, opened %q, left with %d", started, opened, code)
			}
			if !strings.Contains(say.String(), c.says) {
				t.Errorf("said %q", say.String())
			}
			if in.Len() != c.left {
				t.Errorf("waited for Enter: %v, wanted %v", in.Len() == 0, c.left == 0)
			}
		})
	}
}
