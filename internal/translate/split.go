// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package translate

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// piece is a part of one string: a sentence to translate, or what is kept
// as it is around and between sentences (whitespace, a heading's #, a
// list's bullet, a code block). Joined in order they are the string.
type piece struct {
	text  string
	words bool
}

type pieces []piece

// keep adds text that is not translated, joined to the kept text before
// it.
func (p *pieces) keep(s string) {
	if s == "" {
		return
	}
	if n := len(*p); n > 0 && !(*p)[n-1].words {
		(*p)[n-1].text += s
		return
	}
	*p = append(*p, piece{text: s})
}

// sentence adds one sentence: its whitespace either side is kept, and
// what has no letter in it is kept whole.
func (p *pieces) sentence(s string) {
	core := strings.TrimLeftFunc(s, unicode.IsSpace)
	p.keep(s[:len(s)-len(core)])
	trimmed := strings.TrimRightFunc(core, unicode.IsSpace)
	if strings.ContainsFunc(trimmed, unicode.IsLetter) {
		*p = append(*p, piece{text: trimmed, words: true})
	} else {
		p.keep(trimmed)
	}
	p.keep(core[len(trimmed):])
}

// reLinePrefix is the mark a Markdown line opens with: an indent of up to
// three spaces, quote marks, and a heading's hashes, a bullet with or
// without a box, or a number.
var reLinePrefix = lazyre.New(`^[ \t]{0,3}(?:>[ \t]?)*(?:#{1,6}[ \t]+|[-*+][ \t]+(?:\[[ xX]\][ \t]+)?|\d{1,9}[.)][ \t]+)?`)

// reTableRule is a table's line under its heading: |---|:---:|.
var reTableRule = lazyre.New(`^[\s|:\-]+$`)

// split takes a string apart into sentences and what is kept around them.
func split(text string) []piece {
	var p pieces
	fenced := false
	for _, line := range strings.SplitAfter(text, "\n") {
		fenced = p.line(line, fenced)
	}
	return p
}

// line adds one line, with its end, and says whether the line after it is
// in a block of code; fenced says whether this one is.
func (p *pieces) line(line string, fenced bool) bool {
	body, end := line, ""
	switch {
	case strings.HasSuffix(line, "\r\n"):
		body, end = line[:len(line)-2], "\r\n"
	case strings.HasSuffix(line, "\n"):
		body, end = line[:len(line)-1], "\n"
	}
	trimmed := strings.TrimSpace(body)
	switch {
	case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
		p.keep(line)
		return !fenced
	case fenced || strings.HasPrefix(body, "\t") || strings.HasPrefix(body, "    "):
		// Code, in a block or indented: kept, every character.
		p.keep(line)
		return fenced
	}
	prefix := reLinePrefix.FindString(body)
	p.keep(prefix)
	rest := body[len(prefix):]
	if strings.HasPrefix(strings.TrimSpace(rest), "|") {
		cells(rest, p)
	} else {
		sentences(rest, p)
	}
	p.keep(end)
	return fenced
}

// cells splits a table's row at its pipes, each cell its own sentences.
func cells(row string, p *pieces) {
	if reTableRule.MatchString(row) {
		p.keep(row)
		return
	}
	for i, cell := range strings.Split(row, "|") {
		if i > 0 {
			p.keep("|")
		}
		sentences(cell, p)
	}
}

// closers may follow a sentence's last mark and belong to the sentence:
// quotes, brackets, emphasis.
const closers = "\"'”’»)]*_"

// sentences splits one line's text at the ends of its sentences.
//
// A full stop, an exclamation or a question mark ends a sentence when
// whitespace follows and the next word does not start with a small
// letter, so "e.g. this" stays one sentence. The marks Chinese and
// Japanese end a sentence with need no space after them. Nothing inside a
// protected span (an address, code) ends a sentence.
func sentences(s string, p *pieces) {
	spans := protectedSpans(s)
	start, i, next := 0, 0, 0
	for i < len(s) {
		if next < len(spans) && i >= spans[next][0] {
			i = max(i, spans[next][1])
			next++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		end := -1
		switch r {
		case '.', '!', '?', '…':
			j := skipClosers(s, i+w)
			k := j
			for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			switch {
			case j == len(s):
				end = j
			case k > j:
				if n, _ := utf8.DecodeRuneInString(s[k:]); k == len(s) || !unicode.IsLower(n) {
					end = j
				}
			}
		case '。', '！', '？':
			end = skipClosers(s, i+w)
		}
		if end < 0 {
			i += w
			continue
		}
		p.sentence(s[start:end])
		start, i = end, end
	}
	p.sentence(s[start:])
}

func skipClosers(s string, j int) int {
	for j < len(s) {
		r, w := utf8.DecodeRuneInString(s[j:])
		if !strings.ContainsRune(closers, r) {
			break
		}
		j += w
	}
	return j
}

// reProtect is what a model is never given to translate: inline code, a
// link's address, a tag or an address in angle brackets, a web address,
// an email address, and a [[blank]] still to be filled in. A blank in other
// words was one nothing knew of: it was not filled in with the rest, and the
// page was published with it.
var reProtect = lazyre.New("`[^`]+`" +
	`|\[\[[^\[\]\n]{1,120}\]\]` +
	`|\]\([^()\s]*(?:\s+"[^"]*")?\)` +
	`|<[^<>\s][^<>]*>` +
	`|https?://[^\s<>()\[\]"']+` +
	`|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// protectedSpans are where in s what reProtect matches is, as byte ranges
// in order: a link's address without the bracket before it, a web address
// without the full stop after it.
func protectedSpans(s string) [][2]int {
	var out [][2]int
	for _, m := range reProtect.FindAllStringIndex(s, -1) {
		a, b := m[0], m[1]
		switch {
		case s[a] == ']':
			a++
		case strings.HasPrefix(s[a:], "http"):
			for b > a && strings.ContainsRune(".,;:!?", rune(s[b-1])) {
				b--
			}
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

// marker is what stands for the nth protected span in what a model is
// sent. Brackets nothing writes, so a sentence that already holds one is
// sent as it is (protect).
func marker(n int) string { return fmt.Sprintf("⟦%d⟧", n) }

// protect is a sentence with each protected span replaced by a marker,
// and the spans in order.
func protect(s string) (string, []string) {
	if strings.ContainsAny(s, "⟦⟧") {
		return s, nil
	}
	idx := protectedSpans(s)
	if len(idx) == 0 {
		return s, nil
	}
	var b strings.Builder
	spans := make([]string, 0, len(idx))
	last := 0
	for n, sp := range idx {
		b.WriteString(s[last:sp[0]])
		b.WriteString(marker(n + 1))
		spans = append(spans, s[sp[0]:sp[1]])
		last = sp[1]
	}
	b.WriteString(s[last:])
	return b.String(), spans
}

// restore puts the spans back where a model left their markers in s, its
// translation of masked, and says whether every one was there exactly once
// and nothing of their kind was added. A translation that lost a link, or
// doubled one, is not used; nor is one with a link, an address, a tag or
// code the source has not got, which is how a model that was talked into
// it by the page would put its own address on it.
func restore(s, masked string, spans []string) (string, bool) {
	if len(protectedSpans(s)) > len(protectedSpans(masked)) {
		return "", false
	}
	if len(spans) == 0 {
		return s, strings.ContainsAny(masked, "⟦⟧") || !strings.ContainsAny(s, "⟦⟧")
	}
	for n, sp := range spans {
		m := marker(n + 1)
		if strings.Count(s, m) != 1 {
			return "", false
		}
		s = strings.Replace(s, m, sp, 1)
	}
	return s, !strings.ContainsAny(s, "⟦⟧")
}

// join is the string the pieces make, with each sentence replaced by what
// said gives for it.
func join(ps []piece, said func(i int, sentence string) string) string {
	var b strings.Builder
	n := 0
	for _, pc := range ps {
		if !pc.words {
			b.WriteString(pc.text)
			continue
		}
		b.WriteString(said(n, pc.text))
		n++
	}
	return b.String()
}

// Sentences are the sentences of a string, in order.
func Sentences(text string) []string { return slices.Concat(sentencesByLine(text)...) }

// sentencesByLine are the sentences of each line of a string that has any.
func sentencesByLine(text string) [][]string {
	var out [][]string
	fenced := false
	for _, line := range strings.SplitAfter(text, "\n") {
		var p pieces
		fenced = p.line(line, fenced)
		var said []string
		for _, pc := range p {
			if pc.words {
				said = append(said, pc.text)
			}
		}
		if said != nil {
			out = append(out, said)
		}
	}
	return out
}
