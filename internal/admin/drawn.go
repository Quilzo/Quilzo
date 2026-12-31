// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"html/template"
	"io/fs"
	stdpath "path"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// parseScreens reads the screens' templates into t. A box somebody writes in
// takes its direction from what is written: Arabic and Hebrew start at the
// right in the box as they do on the page, whatever language the screen is in.
// It is done to every box as the screens are read, so none can be forgotten.
func parseScreens(t *template.Template) (*template.Template, error) {
	files, err := fs.Glob(assets, "assets/*.html")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		b, err := fs.ReadFile(assets, f)
		if err != nil {
			return nil, err
		}
		if _, err := t.New(stdpath.Base(f)).Parse(withDirections(string(b))); err != nil {
			return nil, err
		}
	}
	return t, nil
}

var (
	reBox = lazyre.New(`<(?:textarea|input)\b(?:[^>"]|"[^"]*")*`)
	// reNoWords is a box no words go in, or one that has said its direction.
	reNoWords = lazyre.New(`\sdir=|\stype="?(?:hidden|checkbox|radio|file|number|date|time|datetime-local|month|week|color|range|password|submit|button|email|url|tel)\b`)
)

func withDirections(page string) string {
	return reBox.ReplaceAllStringFunc(page, func(tag string) string {
		if reNoWords.MatchString(tag) {
			return tag
		}
		return tag + ` dir="auto"`
	})
}

// reColour is a colour as a theme writes one, and nothing that could be more.
var reColour = lazyre.New(`^(?:#[0-9a-fA-F]{3,8}|(?:rgb|hsl|hwb|lab|lch|oklab|oklch)a?\([0-9a-z.,%/ -]{1,60}\))$`)

// swatch is a colour drawn beside its code: the code says nothing to most
// people, and the colour does.
func swatch(colour string) template.HTML {
	if !reColour.MatchString(colour) {
		return ""
	}
	return template.HTML(`<svg class="swatch" viewBox="0 0 20 20" aria-hidden="true" focusable="false"><rect width="20" height="20" rx="6" fill="` + colour + `"/></svg>`) // #nosec G203 -- reColour lets a colour through and nothing else
}
