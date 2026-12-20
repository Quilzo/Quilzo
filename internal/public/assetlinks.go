// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"net/http"
)

// The store app's link (app.android.package, app.android.sha256_fingerprints).
//
// A site can be published in an app store as an Android app that shows it
// full screen (a Trusted Web Activity). The phone opens it so only when the
// site says the app is its own: a Digital Asset Links statement at
// /.well-known/assetlinks.json, naming the app's package and the SHA-256
// fingerprint of each certificate it may be signed with, and granting it
// delegate_permission/common.handle_all_urls. Without the statement the
// app still opens the site, under a browser's address bar.
//
// The values are checked when they are set (config.AndroidPackage and
// config.AndroidFingerprints); this serves what it is given.

// AssetLinksPath is where Digital Asset Links looks for the statement.
const AssetLinksPath = "/.well-known/assetlinks.json"

// AndroidApp is the store app that opens this site.
type AndroidApp struct {
	// Package is the app's package name, such as com.example.app.
	Package string
	// Fingerprints are the SHA-256 fingerprints of the certificates it is
	// signed with, in capitals, colon-separated.
	Fingerprints []string
}

// assetStatement is one Digital Asset Links statement.
type assetStatement struct {
	Relation []string    `json:"relation"`
	Target   assetTarget `json:"target"`
}

type assetTarget struct {
	Namespace    string   `json:"namespace"`
	PackageName  string   `json:"package_name"`
	Fingerprints []string `json:"sha256_cert_fingerprints"`
}

// AssetLinks is the statement the site serves, or nil when it serves none.
func (st *Site) AssetLinks() []byte {
	a := st.Android
	if a == nil || a.Package == "" || len(a.Fingerprints) == 0 {
		return nil
	}
	b, _ := json.MarshalIndent([]assetStatement{{
		Relation: []string{"delegate_permission/common.handle_all_urls"},
		Target:   assetTarget{Namespace: "android_app", PackageName: a.Package, Fingerprints: a.Fingerprints},
	}}, "", "  ")
	return append(b, '\n')
}

// assetLinks serves the statement, or 404 when there is no store app.
func (st *Site) assetLinks(w http.ResponseWriter, r *http.Request) {
	b := st.AssetLinks()
	if b == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}
