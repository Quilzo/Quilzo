// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"crypto/sha256"
	"encoding/hex"
)

// shipped is every layout this program has ever written into a site, by the
// start of its SHA-256, and the file it is now. The test of the same name
// fails with the line to add when a layout changes.
var shipped = map[string]string{
	"ee85074377e85b34": "article.html",
	"aefac99b36536cb9": "article.html",
	"81b2b22eb98f8166": "article.html",
	"7f3f795f52f54704": "catalogue.html",
	"0a329ee31542b72d": "catalogue.html",
	"ba431caf7bc27fe8": "catalogue.html",
	"8054a7cf5a6ef9c9": "catalogue.html",
	"85c4e02830c9fd24": "catalogue.html",
	"339341459a32aa9c": "docs.html",
	"af175a0e48ba1311": "docs.html",
	"0d84aadf10b79467": "docs.html",
	"1cf3a7f31e860f58": "docs.html",
	"a3446840031afc9b": "docs.html",
	"832d566c025ae1fa": "landing.html",
	"82e459ba651b8b71": "landing.html",
	"9aea354eb8279d1b": "landing.html",
	"e63eaa2224c6cd04": "page.html",
	"a8c724ac19680308": "page.html",
	"dd3ef62c76008576": "page.html",
	"35850ac6860dd3b8": "page.html",
	"261cf28b540a05fb": "page.html",
	"1068c1d10c1c14dc": "page.html",
	"6b1137746ada958c": "page.html",
	"7792867b49d5b01a": "page.html",
	"a7e45e5e26e30a98": "page.html",
	"5588c137e1eeea15": "page.html",
	"dfd58c1403fedd37": "page.html",
	"6c86314fa33d112f": "portfolio.html",
	"f05bfebbf3d774f6": "portfolio.html",
	"e411363bfb10973e": "portfolio.html",
}

// Refreshed is the layout a site draws with, given the one in its folder: the
// one there, unless that is one this program wrote and nobody has changed
// since. Then it is that layout as it is now.
//
// A site keeps a copy of its layout from the day it was made, and the
// stylesheet beside it comes from the program, so a mend to what a page says
// to a screen reader, or to how a form is filled in, reached new sites only.
// The file itself is left as it is.
func Refreshed(src string) string {
	sum := sha256.Sum256([]byte(src))
	if name, ok := shipped[hex.EncodeToString(sum[:8])]; ok {
		if b, err := assets.ReadFile("assets/" + name); err == nil {
			return string(b)
		}
	}
	return src
}
