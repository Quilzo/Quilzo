// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webfont

import (
	"embed"

	"github.com/quilzo/quilzo/internal/material"
	"github.com/quilzo/quilzo/internal/theme"
)

// The typefaces that come with the program, for a site that has none of its
// own. A site is sent only those its design names, from its own address, as
// it would be a face somebody put in its fonts folder. shelf/README.md says
// where each is from and under what licence.
//
//go:embed shelf
var shelf embed.FS

type shelved struct{ stack, family, file, weight, style string }

var shelves = []shelved{
	{"flex", theme.FaceFlex, "quilzo-ui.woff2", "300 700", "normal"},
	{"quilzo-display", theme.FaceDisplay, "quilzo-display.woff2", "400 800", "normal"},
	{"quilzo-serif", theme.FaceSerif, "quilzo-serif.woff2", "400 700", "normal"},
	{"quilzo-serif", theme.FaceSerif, "quilzo-serif-italic.woff2", "400 700", "italic"},
	{"quilzo-sans", theme.FaceSans, "quilzo-sans.woff2", "100 700", "normal"},
	{"quilzo-mono", theme.FaceMono, "quilzo-mono.woff2", "400", "normal"},
}

// Shelf is one of those files by its name, as the admin serves its own. The
// interface's typeface is internal/material's.
func Shelf(file string) ([]byte, error) {
	if file == "quilzo-ui.woff2" {
		return material.Font, nil
	}
	return shelf.ReadFile("shelf/" + file)
}

// WithShelf is s with the shelf's faces for the stacks named, and whether
// any was added. A file or family of the site's own by the same name wins.
func (s *Set) WithShelf(stacks []string) (*Set, bool) {
	out := &Set{}
	taken := map[string]bool{}
	if s != nil {
		out.faces, out.Warnings = append(out.faces, s.faces...), s.Warnings
		for _, f := range s.faces {
			taken[f.File], taken[f.Family] = true, true
		}
	}
	had := len(out.faces)
	for _, name := range stacks {
		for _, f := range shelves {
			if f.stack != name || taken[f.file] || taken[f.family] {
				continue
			}
			b, err := Shelf(f.file)
			if err != nil {
				continue // in the program, so it cannot happen
			}
			taken[f.file] = true
			out.faces = append(out.faces, Face{File: f.file, Family: f.family, Weight: f.weight, Style: f.style, Format: "woff2", Bytes: b})
		}
	}
	if len(out.faces) == had {
		return s, false
	}
	return out, true
}
