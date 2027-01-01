// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"regexp"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// What a page is called on a screen.
//
// A page is kept under its address, which is in Latin letters, and a screen
// reads the name from that: our-story is "Our story". A title in Nepali,
// Arabic or Chinese has no spelling there, so its page is page-7, and every
// list called it "Page 7": somebody who made five pages had five of those to
// guess among. Such a page is called by its title.

// saysNothing is an address that was given for want of a better one.
var saysNothing = regexp.MustCompile(`^page-[0-9]+$`)

// calledIn is what a page is called, going by these pages.
func calledIn(pages map[string]any, name string) string {
	if saysNothing.MatchString(name) {
		page, _ := pages[name].(map[string]any)
		if title, _ := page["title"].(string); strings.TrimSpace(title) != "" {
			return plaintext.Clip(strings.TrimSpace(title), 80, "…")
		}
	}
	return wordsOf(name)
}

// titles are the pages of one version that are called by their title.
type titles struct {
	mu sync.Mutex
	at map[string]map[string]string
}

// pageSaid is what a page is called, in what is being worked on, or in what
// is public when it is only there.
func (s *Server) pageSaid(name string) string {
	if !saysNothing.MatchString(name) || s.Store == nil {
		return wordsOf(name)
	}
	s.titles.mu.Lock()
	defer s.titles.mu.Unlock()
	kept := map[string]map[string]string{}
	said := ""
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		commit := s.Store.GetRef(ref)
		if commit == "" {
			continue
		}
		of, known := s.titles.at[commit]
		if !known {
			of = map[string]string{}
			pages := site.PagesOf(s.Store, commit)
			for page := range pages {
				if saysNothing.MatchString(page) {
					of[page] = calledIn(pages, page)
				}
			}
		}
		kept[commit] = of
		if said == "" {
			said = of[name]
		}
	}
	s.titles.at = kept
	if said == "" {
		return wordsOf(name)
	}
	return said
}

// windowsOwn are names that Windows keeps for itself: no file can be called
// that, whatever it ends in, and each page is a file when it is taken out.
var windowsOwn = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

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
