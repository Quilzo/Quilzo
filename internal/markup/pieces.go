// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package markup takes a drawn page apart into its tags and the words between
// them, for what is done to a page after its layout has drawn it.
package markup

import (
	"iter"
	"strings"

	"github.com/quilzo/quilzo/internal/asciifold"
)

// Kind is what a piece of a page is.
type Kind byte

const (
	Text  Kind = iota // words between tags
	Open              // a start tag
	Close             // an end tag
	Held              // what is not read as words: a script, a style, a comment, what is in a box
)

// Piece is one of a page's tags, or what is between two of them. Name is the
// element's, in small letters.
type Piece struct {
	Kind     Kind
	Name     string
	From, To int
}

// empty are the elements with nothing in them and no end tag.
var empty = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// Empty reports whether an element has nothing in it and no end tag.
func Empty(name string) bool { return empty[name] }

// held are the elements whose contents are not markup, or not words.
var held = map[string]bool{"script": true, "style": true, "textarea": true, "svg": true, "template": true, "pre": true, "code": true}

// Pieces is a page in order, piece by piece, and every byte of it in one.
func Pieces(page string) iter.Seq[Piece] {
	return func(yield func(Piece) bool) {
		at := 0
		for at < len(page) {
			i := strings.IndexByte(page[at:], '<')
			if i < 0 {
				yield(Piece{Kind: Text, From: at, To: len(page)})
				return
			}
			from := at + i
			if from > at && !yield(Piece{Kind: Text, From: at, To: from}) {
				return
			}
			end := from + 1
			p := Piece{Kind: Held, From: from}
			switch {
			case strings.HasPrefix(page[from:], "<!--"):
				if i := strings.Index(page[from:], "-->"); i >= 0 {
					end = from + i + 3
				} else {
					end = len(page)
				}
			default:
				e, ok := TagEnd(page, from)
				if !ok {
					yield(Piece{Kind: Held, From: from, To: len(page)})
					return
				}
				end = e
				name := page[from+1 : end]
				if strings.HasPrefix(name, "/") {
					p.Kind, name = Close, name[1:]
				} else if name != "" && letter(name[0]) {
					p.Kind = Open
				}
				if j := strings.IndexAny(name, " \t\r\n\f/>"); j >= 0 {
					name = name[:j]
				}
				p.Name = strings.ToLower(name)
			}
			p.To = end
			if !yield(p) {
				return
			}
			at = end
			if p.Kind == Open && held[p.Name] {
				stop := asciifold.Index(page[at:], "</"+p.Name)
				if stop < 0 {
					stop = len(page) - at
				}
				if stop > 0 && !yield(Piece{Kind: Held, Name: p.Name, From: at, To: at + stop}) {
					return
				}
				at += stop
			}
		}
	}
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// TagEnd is where the tag beginning at at is over, past its closing bracket,
// honouring quoted values, which may hold one.
func TagEnd(s string, at int) (int, bool) {
	var quote byte
	for i := at + 1; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1, true
		}
	}
	return 0, false
}
