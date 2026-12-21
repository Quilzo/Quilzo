// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"net/http"
	"testing"
)

// A store app's statement is served exactly as Digital Asset Links reads
// it while one is named, and nothing is served while none is.
func TestAssetlinksAreServedOnlyForAStoreApp(t *testing.T) {
	st, _ := setup(t)
	if w := get(st, AssetLinksPath, nil); w.Code != http.StatusNotFound {
		t.Fatalf("no store app is named, and %s answers %d", AssetLinksPath, w.Code)
	}
	fp := "14:6D:E9:83:C5:73:06:50:D8:EE:B9:95:2F:34:FC:64:16:A0:83:42:E6:1D:BE:A8:8A:04:96:B2:3F:CF:44:E5"
	st.Android = &AndroidApp{Package: "com.example.app", Fingerprints: []string{fp}}
	w := get(st, AssetLinksPath, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Content-Type"))
	}
	var got []struct {
		Relation []string `json:"relation"`
		Target   struct {
			Namespace    string   `json:"namespace"`
			PackageName  string   `json:"package_name"`
			Fingerprints []string `json:"sha256_cert_fingerprints"`
		} `json:"target"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Relation) != 1 || got[0].Relation[0] != "delegate_permission/common.handle_all_urls" ||
		got[0].Target.Namespace != "android_app" || got[0].Target.PackageName != "com.example.app" ||
		len(got[0].Target.Fingerprints) != 1 || got[0].Target.Fingerprints[0] != fp {
		t.Errorf("%s", w.Body.String())
	}
	// A package with no fingerprint is no statement.
	st.Android = &AndroidApp{Package: "com.example.app"}
	if w := get(st, AssetLinksPath, nil); w.Code != http.StatusNotFound {
		t.Errorf("a statement with no certificate is served: %d", w.Code)
	}
}
