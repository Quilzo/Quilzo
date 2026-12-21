// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/public"
)

const testFingerprint = "14:6d:e9:83:c5:73:06:50:d8:ee:b9:95:2f:34:fc:64:16:a0:83:42:e6:1d:be:a8:8a:04:96:b2:3f:cf:44:e5"

// The store app's package and fingerprints are checked when they are set,
// the statement is served once both are, and site check says it is set up
// once the site is on https.
func TestAssetlinksAreValidatedServedAndChecked(t *testing.T) {
	root, design := builtSite(t)
	for _, bad := range [][2]string{
		{"app.android.package", "example"},
		{"app.android.package", "com.9example.app"},
		{"app.android.package", "com.example-app.x"},
		{"app.android.sha256_fingerprints", "14:6D:E9"},
		{"app.android.sha256_fingerprints", strings.ReplaceAll(testFingerprint, ":", "")},
		{"app.android.sha256_fingerprints", strings.Replace(testFingerprint, "14", "1G", 1)},
	} {
		if err := cmdConfig(root, []string{"set", bad[0], bad[1]}); err == nil {
			t.Errorf("%s %q was taken", bad[0], bad[1])
		}
	}
	serve := func() *httptest.ResponseRecorder {
		t.Helper()
		d, err := loadDesign(design)
		if err != nil {
			t.Fatal(err)
		}
		st, err := siteFor(root, d, siteOpts{})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		st.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, public.AssetLinksPath, nil))
		return w
	}
	if w := serve(); w.Code != http.StatusNotFound {
		t.Fatalf("empty, the statement answers %d", w.Code)
	}
	feature := func() appFeature {
		t.Helper()
		c, err := checkSiteTouching(root, design, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range c.Features {
			if f.Setting == "app.android.package" {
				return f
			}
		}
		t.Fatal("site check says nothing of the store app")
		return appFeature{}
	}
	if f := feature(); f.On {
		t.Errorf("off, site check says %+v", f)
	}
	if err := cmdConfig(root, []string{"set", "app.android.package", "com.example.plumbing"}); err != nil {
		t.Fatal(err)
	}
	if w := serve(); w.Code != http.StatusNotFound {
		t.Errorf("a package with no fingerprint is served: %d", w.Code)
	}
	if f := feature(); !f.On || f.Ready || !strings.Contains(f.Says, "app.android.sha256_fingerprints is not") {
		t.Errorf("half set, site check says %+v", f)
	}
	if err := cmdConfig(root, []string{"set", "app.android.sha256_fingerprints", testFingerprint}); err != nil {
		t.Fatal(err)
	}
	w := serve()
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"package_name": "com.example.plumbing"`) ||
		!strings.Contains(w.Body.String(), strings.ToUpper(testFingerprint)) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if f := feature(); !f.On || f.Ready || !strings.Contains(f.Says, "only over https") {
		t.Errorf("served over http, site check says %+v", f)
	}
	if err := cmdConfig(root, []string{"set", "site.base_url", "https://leeds.example"}); err != nil {
		t.Fatal(err)
	}
	if f := feature(); !f.On || !f.Ready || !strings.Contains(f.Says, "com.example.plumbing, signed with a certificate") {
		t.Errorf("set up, site check says %+v", f)
	}
}
