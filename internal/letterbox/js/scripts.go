// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package js

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"slices"
	"strings"
)

// A page's scripts are files whose names carry their sums, so a browser keeps
// each for good and asks for it once, however many pages somebody opens. A
// page names only those it has a use for: every page the first, one that
// somebody writes on the second, and one with something of a part that part's.

//go:embed page.js write.js people-page.js side-page.js letters-page.js ask-page.js money-page.js bell-page.js later-page.js
var scripts embed.FS

// Script is one of them as it is served.
type Script struct {
	// Path is where, /qz-SUM.js, and Sum how a page knows it, "sha256-…".
	Path, Sum string
	Body      []byte
}

// Tag is how a page names it. With the sum in the page the browser runs no
// other file in its place, and whoever looks whether the page is still the one
// that was sent (cmd/quilzo, stillOurs) has looked at its scripts as well.
func (s Script) Tag() string {
	return `<script defer src="` + s.Path + `" integrity="` + s.Sum + `"></script>` + "\n"
}

// First and Write are page.js and write.js, and ForPart the script of a part by
// the word that the page says it with (data-qz).
var (
	First   = script("page.js", "")
	Write   = script("write.js", Bring)
	ForPart = map[string]Script{
		"people":  script("people-page.js", ""),
		"side":    script("side-page.js", ""),
		"letters": script("letters-page.js", ""),
		"ask":     script("ask-page.js", ""),
		"money":   script("money-page.js", ""),
		"bell":    script("bell-page.js", ""),
		"later":   script("later-page.js", ""),
	}
)

// PathIs is what every one of them is served at, for a rule about them all.
const PathIs = "/qz-"

// Scripts are all of them. Two that say the same are one: an address is the sum
// of what is at it.
func Scripts() []Script {
	out := []Script{First, Write}
	for _, name := range []string{"people", "side", "letters", "ask", "money", "bell", "later"} {
		if s := ForPart[name]; !slices.ContainsFunc(out, func(o Script) bool { return o.Path == s.Path }) {
			out = append(out, s)
		}
	}
	return out
}

func script(name, before string) Script {
	b, err := scripts.ReadFile(name)
	if err != nil {
		panic(err) // it is named above
	}
	body := lean(before + string(b))
	sum := sha256.Sum256([]byte(body))
	return Script{Path: PathIs + hex.EncodeToString(sum[:8]) + ".js", Sum: knownBy(sum), Body: []byte(body)}
}

// lean is a script without the lines that only say something to whoever reads
// it, and without what stands before a line: a third of it. Nothing in them is
// a text that goes over a line (test/source.test.mjs).
func lean(text string) string {
	var b strings.Builder
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" && (!strings.HasPrefix(line, "//") || strings.HasPrefix(line, "// SPDX-")) {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}
