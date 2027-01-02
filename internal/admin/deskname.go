// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

// DeskName is what a screen is called in one person's window, and "" when the
// window has none at that address.
//
// The command line names screens in what it says next, and named those of a
// server's admin to somebody whose window calls them otherwise or has not got
// them: "the Records screen", "/found in the admin".
func DeskName(path string) string {
	// Everybody who wrote is in one list on a server, with those a chatbot
	// handed over. A window has the messages of the forms.
	if path == "/inbox" {
		path = "/forms"
	}
	for _, d := range deskDestinations() {
		if d.Path == path {
			return d.Label
		}
	}
	return ""
}
