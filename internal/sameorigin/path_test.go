// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sameorigin

import "testing"

func TestAnotherSitesAddressIsNoPath(t *testing.T) {
	for v, want := range map[string]bool{
		"/": true, "/about": true, "/a//b": true, "/a\\b": true,
		"": false, "about": false, "//other.example": false, "/\\other.example": false,
		"https://other.example/": false, "\\/other.example": false,
	} {
		if got := Path(v); got != want {
			t.Errorf("Path(%q) is %v", v, got)
		}
	}
}
