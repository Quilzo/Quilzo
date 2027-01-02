// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package privacy is what an app that is online says of what happens with
// what people do there.
//
// Each sentence stands only where it is true of that very app, so they are
// made from what the app has, each time its pages are made. An app begins
// with them on its privacy page, and somebody puts a form on a page a month
// later: the page said "It asks you for nothing" from then on.
//
// What the owner wrote is theirs. Only a sentence that is, word for word, one
// of this program's own is put in place of another.
package privacy

import (
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// App is what somebody has to know of an app that is online with a letterbox.
type App struct {
	// Shop is who runs it, as it is called.
	Shop string
	// Forms is that people can write there, and Bookings that they can book.
	Forms, Bookings bool
	// Others is that something on its pages comes from somebody else, or runs
	// a script of the owner's: whether that sets a cookie is not known here.
	Others bool
}

// The sentences. SHOP stands for who runs the app.
const (
	noCookies = "This site sets no cookies."
	counted   = "We count how often each page is opened and which site a visit came from. We keep only the totals of a day. " +
		"If your browser says it does not want to be counted, we do not."
	locked   = "What you write in WHERE is locked in your browser. SHOP opens it on its own computer."
	openTime = "The time and the service of a booking are not locked, so that nobody else can book the same time."
	deleted  = "The locked message is deleted online 14 days after SHOP has fetched it, and after 180 days if it never does."
	restored = "Cloudflare can restore deleted data for up to 30 more days. It is still locked then."
	kept     = "Cloudflare keeps these pages and sees the internet address of your device while it gives them to you."
	mark     = "To see how much one connection sends, we keep a mark made from its address for two days. The address itself is not kept."
)

// Before are the sentences for finished pages with nothing behind them.
var Before = []string{
	"This site is finished pages. It asks you for nothing, sets no cookies and does not count who reads it.",
	"The company that keeps these pages and gives them to you sees the internet address of your device while it does so, " +
		"as it does for any website.",
}

// Served is the sentence for an app that a program of its owner's serves.
const Served = "Reading this site sets no cookies. Visits are counted on the server as daily totals for each page, " +
	"and nothing that identifies you is kept."

// Sentences are what is true of an app, in the order they are read.
func Sentences(a App) []string {
	var out []string
	say := func(when bool, s string) {
		if when {
			out = append(out, strings.ReplaceAll(s, "SHOP", a.Shop))
		}
	}
	where := "a form or a booking"
	switch {
	case !a.Bookings:
		where = "a form"
	case !a.Forms:
		where = "a booking"
	}
	sends := a.Forms || a.Bookings
	say(!a.Others, noCookies)
	say(true, counted)
	say(sends, strings.Replace(locked, "WHERE", where, 1))
	say(a.Bookings, openTime)
	say(sends, deleted)
	say(sends, restored)
	say(true, kept)
	say(sends, mark)
	return out
}

var ofLetterbox = []string{noCookies, counted, locked, openTime, deleted, restored, kept, mark}

// ours and boxed are any of them, whoever ran the app when it was written.
var (
	ours  = lazyre.New(oneOf(append(append([]string{Served}, Before...), ofLetterbox...)))
	boxed = lazyre.New(oneOf(ofLetterbox))
)

func oneOf(list []string) string {
	var all []string
	for _, s := range list {
		s = strings.ReplaceAll(strings.ReplaceAll(s, ".", `\.`), "SHOP", ".{1,200}?")
		all = append(all, strings.Replace(s, "WHERE", "a (?:form|booking|form or a booking)", 1))
	}
	return `^(?:` + strings.Join(all, "|") + `)$`
}

// Ours says whether a paragraph is one of this program's own sentences, just
// as it wrote it.
func Ours(paragraph string) bool { return ours.MatchString(strings.TrimSpace(paragraph)) }

// OfLetterbox says whether it is one that is true only with a letterbox.
func OfLetterbox(paragraph string) bool { return boxed.MatchString(strings.TrimSpace(paragraph)) }

// Said says whether pages have one of those.
func Said(v any) bool {
	switch t := v.(type) {
	case string:
		return OfLetterbox(t)
	case map[string]any:
		for _, e := range t {
			if Said(e) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(t, Said)
	}
	return false
}

// Retold is a page with what was says of its sentences put in place by now, and
// whether it had any. What else is on it is left alone, and the page that was
// given is not changed.
func Retold(v any, was func(string) bool, now []string) (any, bool) {
	switch t := v.(type) {
	case map[string]any:
		var out map[string]any
		for k, e := range t {
			if is, told := Retold(e, was, now); told {
				if out == nil {
					out = make(map[string]any, len(t))
					for k, e := range t {
						out[k] = e
					}
				}
				out[k] = is
			}
		}
		if out != nil {
			return out, true
		}
	case []any:
		out, any := make([]any, 0, len(t)+len(now)), false
		said := false
		for _, e := range t {
			if s, ok := e.(string); ok && was(s) {
				if !said {
					for _, n := range now {
						out = append(out, n)
					}
				}
				said, any = true, true
				continue
			}
			is, told := Retold(e, was, now)
			out, any = append(out, is), any || told
		}
		if any {
			return out, true
		}
	}
	return v, false
}
