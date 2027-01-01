// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/phrase"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// pagePart is one thing a web app can have on its pages once they are files
// with a letterbox beside them: accounts, comments, a chatbot, a deposit. Each
// is in a file of its own and says itself whether it is switched on. Where it
// is not, it changes nothing: a page comes out byte for byte as without it.
type pagePart interface {
	// Into puts what it has into a finished page: marks that its script looks
	// for (data-qz, whose first word is a name of js.ForPart), and what is drawn
	// once as a <template> for the script to fill in. lang is the page's.
	Into(st *Site, page, lang string) (string, error)
	// Files are more files for the site, by their path without the first /.
	// They go up as they are: a page that looks like the others is one of
	// Pages (partPages).
	Files(st *Site) (map[string][]byte, error)
	// Tells says what of a visitor's it needs, for the page about that. It is
	// asked while the pages are made, so it reads what is published
	// (st.published) and not st.pages, which waits for it.
	Tells(st *Site, a *privacy.App)
}

// partPages is for a part with pages of its own.
type partPages interface {
	Pages(st *Site) []ownPage
}

// ownPage is a page of this program's own in the look of a web app, such as
// the one somebody sees their booking on. Where the owner has a page of that
// name theirs is shown, and Into puts there what it has to have.
type ownPage struct {
	// At is its address, which never changes, for it is in letters and on
	// telephones: "/booking". Title is a text of internal/phrase.
	At, Title string
	// Body is what stands on it below its title, in the page's language.
	Body func(st *Site, lang string) string
}

// partTries is for a part that answers on the owner's own computer, where
// somebody tries their web app and nothing is kept (trial.go): the letterbox's
// addresses and its own files.
type partTries interface {
	Tries(st *Site, add func(pattern string, h http.HandlerFunc))
}

// partSays is for a part whose script says something. kind is the word of
// data-qz it stands with on the page. What it says is in internal/phrase in
// every language there, and a test holds that.
type partSays interface {
	Says(kind string) []boxWord
}

// partHeads is for a part whose files need headers of their own: lines as they
// stand in _headers, each rule ending in a line break.
type partHeads interface {
	Heads(st *Site) string
}

// pageParts are all of them.
var pageParts = []pagePart{peoplePages{}, sidesPart{}, lettersPages{}, askPages{}, moneyPages{}, bellPages{}, laterPages{}, newsPages{}, doorPages{}}

func (st *Site) partsInto(page, lang string) (string, error) {
	var err error
	for _, p := range pageParts {
		if page, err = p.Into(st, page, lang); err != nil {
			return "", err
		}
	}
	return page, nil
}

// partFiles are their files, each once.
func (st *Site) partFiles() (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, p := range pageParts {
		files, err := p.Files(st)
		if err != nil {
			return nil, err
		}
		for name, body := range files {
			if _, have := out[name]; have {
				return nil, fmt.Errorf("two parts of the web app want to write %s", name)
			}
			out[name] = body
		}
	}
	return out, nil
}

// partHeaders are the lines of _headers they need.
func (st *Site) partHeaders() string {
	var b strings.Builder
	for _, p := range pageParts {
		if p, ok := p.(partHeads); ok {
			b.WriteString(p.Heads(st))
		}
	}
	return b.String()
}

// ownPages are the pages of this program's own that the web app has now.
func (st *Site) ownPages() []ownPage {
	out := []ownPage{{At: BookingPath, Title: "Your booking", Body: (*Site).boxOpen}}
	for _, p := range pageParts {
		if p, ok := p.(partPages); ok {
			out = append(out, p.Pages(st)...)
		}
	}
	return out
}

// partPatterns are the addresses they answer at. Each goes before what this
// program serves there otherwise, as with /account.
func (st *Site) partPatterns() []Pattern {
	var out []Pattern
	add := func(pattern string, h http.HandlerFunc) { out = append(out, Pattern{Pattern: pattern, Handler: h}) }
	for _, p := range st.ownPages() {
		add(p.At, func(w http.ResponseWriter, r *http.Request) { st.ownHere(w, r, p) })
	}
	if st.Letterbox.trial != nil {
		st.trialPatterns(add)
		for _, p := range pageParts {
			if p, ok := p.(partTries); ok {
				p.Tries(st, add)
			}
		}
	}
	return out
}

// ownHere answers the address of such a page: with the owner's own page of that
// name, or one drawn as the web app's other pages are.
func (st *Site) ownHere(w http.ResponseWriter, r *http.Request, p ownPage) {
	pages, _, err := st.pages()
	if err != nil || pages[p.At[1:]] != nil || p.At == BookingPath && !st.takes("booking") {
		st.page(w, r)
		return
	}
	title := p.Title
	if st.Locales != nil {
		title, _ = phrase.Say(string(st.Locales.Default), title)
	}
	page, err := st.drawOwn(w, r, p, title)
	if err != nil {
		st.plain(w, r, http.StatusOK, plainPage{title: title, more: p.Body(st, langOf(""))})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Robots-Tag", "noindex")
	_, _ = w.Write([]byte(page))
}

func (st *Site) drawOwn(w http.ResponseWriter, r *http.Request, p ownPage, title string) (string, error) {
	name, body := p.At[1:], map[string]any{"title": title, seo.NoIndexField: true}
	ctx, err := st.sourcesFor(r).For(name, body, nil)
	if err != nil {
		return "", err
	}
	_, layout, err := st.Layouts.For(body)
	if err != nil {
		return "", err
	}
	page, err := tmpl.Render(layout, ctx)
	if err != nil {
		return "", err
	}
	page = st.injectHead(st.languageOf(name, name, nil).in(page), name, "", body)
	end := asciifold.LastIndex(page, "</main")
	if end < 0 {
		return "", errors.New("the layout has no main part to put it in")
	}
	head := ""
	if asciifold.Index(page, "<h1") < 0 {
		head = "<h1>" + html.EscapeString(title) + "</h1>\n"
	}
	page = page[:end] + `<section class="section"><div class="wrap">` + "\n" + head + p.Body(st, langOf(page)) + "</div></section>\n" + page[end:]
	return InItsWords(st.native(r, page, p.At, st.ownTabs(w, r))), nil
}

// patternPath is a pattern without the way it is asked.
func patternPath(pattern string) string {
	return pattern[strings.IndexByte(pattern, '/'):]
}

func servedBy(list []Pattern, pattern string) bool {
	return slices.ContainsFunc(list, func(p Pattern) bool { return patternPath(p.Pattern) == patternPath(pattern) })
}
