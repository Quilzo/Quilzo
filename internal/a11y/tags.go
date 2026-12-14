// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package a11y

// Tag is one tag of a page, read by this package's scanner, for code
// elsewhere that reads pages too: the outline an agent is given of a page
// this program served (internal/browser) is built from the same reading as
// the checks, so the two never read one page two ways.
type Tag struct {
	Name string
	// Attrs are as written: a value's character references are not
	// decoded.
	Attrs   map[string]string
	Closing bool
	SelfEnd bool
	// Start is the offset of the tag's '<' and End the offset just past its
	// '>'. The text between two tags is the page between one's End and the
	// next one's Start; the source of a script or a style is never read as
	// tags.
	Start, End int
}

// Tags is every tag of a page in order. Comments, doctypes and what is
// inside a script or a style are not tags.
func Tags(page string) []Tag {
	scanned := scan(page)
	out := make([]Tag, len(scanned))
	for i, t := range scanned {
		out[i] = Tag{Name: t.name, Attrs: t.attrs, Closing: t.closing, SelfEnd: t.selfEnd, Start: t.start, End: t.end}
	}
	return out
}
