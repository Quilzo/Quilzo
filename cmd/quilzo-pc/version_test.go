// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestWhichOfTwoVersionsIsNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.5.1", "0.5.0", true}, {"v0.5.0", "v0.5.0", false}, {"0.5.0", "0.5.1", false}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.0", true},
		{"0.5.0", "", true}, {"dev", "0.5.0", true}, {"0.5.0", "dev", false}, {"0.5", "0.4.0", true}, {"v0.6.0-rc1", "0.5.0", true}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("%q comes after %q: %v", c.a, c.b, got)
		}
	}
}
