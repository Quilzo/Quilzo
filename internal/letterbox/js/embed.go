// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package js holds the letterbox's program and the script of the pages that
// write to it.
package js

import _ "embed"

// Version is the letterbox's own, raised with every change of what it
// answers. It only goes forward.
const Version = 1

var (
	// Box is the program and Times what it works free times out with.
	//go:embed box.js
	Box string
	//go:embed times.js
	Times string

	//go:embed seal.js
	seal string
	//go:embed page.js
	page string

	// Page is the script of a page with a form, a calendar or a count.
	Page = seal + page
)
