// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package logo is the word Quilzo, drawn: one family of strokes, with the Q
// of the mark. The point is the end of the Q's tail and the dot of the i,
// and it is what moves to tell of something. The site's own screens draw the
// same word from internal/admin/assets; a test holds the two together.
package logo

import _ "embed"

// CSS is how the word looks and moves: "hello" when somebody arrives, "work"
// while something is done, "done" when it is, "look" when something wants
// looking at. With less movement asked for, it stands still.
//
//go:embed logo.css
var CSS string

const parts = `<g class="s"><path class="q" pathLength="1" d="M15.29 16.55A7.3 7.3 0 1 1 17.57 8.07"/><path class="t" pathLength="1" d="M13.6 13.6L21.2 21.2"/></g><g class="s s2"><path class="u" pathLength="1" d="M24.6 8.65V14.25A4.1 4.1 0 0 0 32.8 14.25V8.65"/></g><g class="s s3"><path class="i" pathLength="1" d="M38.4 8.65V18.05"/></g><g class="s s4"><path class="l" pathLength="1" d="M44 2.4V18.05"/></g><g class="s s5"><path class="z" pathLength="1" d="M49.2 8.65H57.2L49.2 18.05H57.4"/></g><g class="s s6"><path class="o" pathLength="1" d="M66.85 8.65A4.85 4.85 0 1 1 66.84 8.65Z"/></g><g class="d"><g class="dx"><g class="dy"><circle class="r" cx="38.4" cy="3.7" r="2.1"/><circle cx="38.4" cy="3.7" r="2.1"/></g></g></g>`

// Word is the word as a drawing that a reader is told is called Quilzo. The
// mood is one of those CSS names, or none.
func Word(mood string) string {
	class := "word"
	switch mood {
	case "hello", "work", "done", "look":
		class += " " + mood
	}
	return `<svg class="` + class + `" viewBox="0 0 75 24" role="img" aria-label="Quilzo" focusable="false">` + parts + `</svg>`
}
