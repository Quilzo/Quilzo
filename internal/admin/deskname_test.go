// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import "testing"

// What the command line calls a screen is what stands in the window's menu.
func TestAScreenHasItsNameInTheWindow(t *testing.T) {
	for path, want := range map[string]string{"/records": "Lists", "/inbox": "Messages", "/forms": "Messages",
		"/analytics": "Visitors", "/found": "", "/mail": "", "/nothing": ""} {
		if got := DeskName(path); got != want {
			t.Errorf("%s is called %q, want %q", path, got, want)
		}
	}
}
