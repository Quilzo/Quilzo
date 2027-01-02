// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/phrase"
)

// plainPage is what the site says where it has no page of its owner's to
// show: nothing here, not open yet, thank you, not just now. One page for
// all of them, in the site's colours and type, since each was its own and
// two were lines of plain text on a site that is otherwise designed.
//
// It repeats nothing of what was asked for. Reflecting an address is the
// standard way such a page becomes a cross-site scripting hole.
type plainPage struct {
	title, text string
	// own is set when the text is the site's words and not this program's,
	// which are English whatever the site's language.
	own bool
	// link is where to go from here and what that is called; no words leave
	// it out, and no address is the one the page is at.
	link, linkText string
	// more is markup this program made, under the text.
	more string
	// again has the page look again by itself, after that many seconds.
	again int
}

func (st *Site) plain(w http.ResponseWriter, r *http.Request, code int, p plainPage) {
	lang, dir := st.language()
	// This program's words in the site's language, or marked as English where
	// it has none for them; the site's own words as they are.
	say := func(text string, own bool) (is, en string) {
		if own {
			return text, ""
		}
		is, have := phrase.Say(lang, text)
		if !have {
			en = ` lang="en" dir="ltr"`
		}
		return is, en
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	head := st.iconLink()
	if st.Stylesheet != "" {
		head = `<link rel="stylesheet" href="/site.css">` + "\n" + head
	}
	if p.again > 0 {
		head += fmt.Sprintf(`<meta http-equiv="refresh" content="%d">`+"\n", p.again)
	}
	name, called := st.siteName(), ""
	if strings.TrimSpace(st.Name) != "" {
		called = `<p class="qz-plain-site">` + escape(name) + "</p>\n"
	}
	link := ""
	if p.linkText != "" {
		words, en := say(p.linkText, false)
		link = fmt.Sprintf(`<p><a href="%s"%s>%s</a></p>`+"\n", escape(p.link), en, escape(words))
	}
	title, titled := say(p.title, p.own && p.more != "")
	text := ""
	if p.text != "" {
		words, en := say(p.text, p.own)
		text = "<p" + en + ">" + escape(words) + "</p>\n"
	}
	page := fmt.Sprintf(`<!doctype html>
<html lang="%s" dir="%s">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>%s — %s</title>
%s<style>
.qz-plain{max-width:34rem;margin:0 auto;padding:18vh 1.5rem 4rem;line-height:1.6}
body{font-family:system-ui,sans-serif}
.qz-plain h1{margin:0 0 .75rem;font-size:clamp(1.75rem,5vw,2.5rem);line-height:1.15}
.qz-plain p{margin:0 0 1.25rem}
.qz-plain-site{opacity:.75}
</style>
</head>
<body>
<main class="qz-plain">
%s<h1%s>%s</h1>
%s%s%s</main>
</body>
</html>
`, escape(lang), escape(dir), escape(title), escape(name), head, called, titled, escape(title), text, p.more, link)
	_, _ = io.WriteString(w, InItsWords(st.native(r, page, r.URL.Path, false)))
}

// language is the one of the site, for a page that is not its owner's: the
// first of those it is published in, or the one its front page is in.
func (st *Site) language() (lang, dir string) {
	is := i18n.Locale("")
	if st.Locales != nil {
		is = st.Locales.Default
	} else if st.Store == nil {
		return "en", "ltr"
	} else if pages, _, err := st.pages(); err == nil {
		front, _ := pages[st.indexName()].(map[string]any)
		said, _ := front["lang"].(string)
		is, _ = i18n.ParseLocale(strings.TrimSpace(said))
	}
	if is == "" {
		return "en", "ltr"
	}
	return string(is), is.Dir()
}

// NotOpen is the header, and what it says, by which an update of a Quilzo
// online knows a site that has published nothing from one that is broken: both
// answer 503 (cloudput's serves).
const NotOpen, NotOpenYet = "Site-Status", "not-open-yet"

// nothingToShow answers a page of a site none of whose content is there: it has
// published nothing, or what it published cannot be read, and somebody who
// comes to a shop that broke is not told that it never opened.
func (st *Site) nothingToShow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "60")
	if st.served() != "" {
		st.plain(w, r, http.StatusServiceUnavailable, plainPage{title: "Not just now",
			text: "This site cannot be shown at the moment. Please try again in a few minutes.", again: 60})
		return
	}
	// It looks again by itself, so somebody who has just pressed Publish finds
	// the site in the tab they opened it in.
	w.Header().Set(NotOpen, NotOpenYet)
	st.plain(w, r, http.StatusServiceUnavailable, plainPage{title: "Not open yet",
		text: "Nothing is published here so far. Once it is, this page shows it.", again: 15})
}

// whyNothing says the same to who asked for something that is no page.
func (st *Site) whyNothing() string {
	if st.served() != "" {
		return "what is published cannot be read just now"
	}
	return "nothing is published"
}
