// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/store"
)

// What a page is called on a screen.
//
// A page is kept under its address, which is in Latin letters. A title in
// Nepali, Arabic or Chinese has no spelling there, so its page is page-7, and
// every list called it "Page 7": somebody who made five pages had five of
// those to guess among. So a page is called by its title, and by its address
// where it has none (Server.called).

// calledIn is what a page is called, going by these pages.
func calledIn(pages map[string]any, name string) string {
	if name != "index" {
		if t := titleOf(pages[name]); t != "" {
			return t
		}
	}
	return wordsOf(name)
}

// windowsOwn are names that Windows keeps for itself: no file can be called
// that, whatever it ends in, and each page is a file when it is taken out.
var windowsOwn = lazyre.New(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

// addressFor is the address of a new page with this title, and "" for a title
// that has no spelling in Latin letters. One that no page can have gets a
// word more: a page called Offline was made, and then nothing at all could be
// published, because the site answers there itself.
func addressFor(title string) string {
	name := sheet.Slug(title)
	if name == "" {
		return ""
	}
	if public.OwnAddress(name, false, false, false) != "" || windowsOwn.MatchString(name) ||
		store.CheckPath(name) != nil || !store.ValidPageName(name) {
		name += "-page"
	}
	return name
}
