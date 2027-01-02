// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
)

// What only the person knows, asked for where it is needed.
//
// A page is built with [[your opening hours]] in it rather than hours
// somebody made up, and is not published while it says that. Publish said so
// on a page of its own, with the field each was in, and where to go to fill
// it in was the fourth thing it said. Review asks beside the button instead:
// what is written in goes live with the rest, in the one press.

// fillBlank is one thing to write in, and the pages it goes on.
type fillBlank struct {
	What, Label string
	On          []string
	// Leaves are the sentences that lose a part of themselves when it is left
	// out, as they would read then.
	Leaves []string
	// Value is what they wrote for it already, when it could not be taken.
	Value string
}

// blanksFor is what the draft still needs, for somebody who may write it
// in, and nothing for anybody else.
func (s *Server) blanksFor(p principal) ([]fillBlank, error) {
	if s.Features == nil || s.Features.Blanks == nil || s.Features.Fill == nil || !s.allows(p, auth.ActEditDraft, "/") {
		return nil, nil
	}
	whats, on, err := s.Features.Blanks()
	if err != nil {
		return nil, err
	}
	var list []fillBlank
	_, bodies, _, err := s.draftFor(p)
	if err != nil {
		return nil, err
	}
	for _, what := range whats {
		label := what
		if r, size := utf8.DecodeRuneInString(label); size > 0 {
			label = string(unicode.ToUpper(r)) + label[size:]
		}
		pages, _ := s.readablePages(p, on[what])
		var leaves []string
		for _, page := range pages {
			for _, l := range looseOn(page, page, bodies, what) {
				if says := plaintext.Clip(l.Says, 160, "…"); len(leaves) < 3 && !slices.Contains(leaves, says) {
					leaves = append(leaves, says)
				}
			}
		}
		list = append(list, fillBlank{What: what, Label: label, On: pages, Leaves: leaves})
	}
	return list, nil
}

// pageAsks is what a page somebody just made asks them for: by its name, so
// that two new pages are two things to write.
func pageAsks(title string) string {
	return "what the page “" + strings.Map(func(r rune) rune {
		if strings.ContainsRune("[]“”\n", r) {
			return -1
		}
		return r
	}, title) + "” says"
}

// AsksByHand is whether a blank is a new page's own (pageAsks), stands in a part
// that was added to one (ownWords) or asks what is in a photo that was put on
// one (askPicture). No package was built with it, so
// nothing else knows that somebody was to write there, and a page would be
// published with its brackets for everybody to read.
func AsksByHand(what string) bool {
	return strings.HasPrefix(what, "what the page “") && strings.HasSuffix(what, "” says") ||
		strings.HasPrefix(what, asksPicture) || partsAsk()[what]
}

// partsAsk is everything a part that was just added asks for.
var partsAsk = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, kind := range section.Names() {
		for _, b := range section.Unfilled(ownWords(kind)) {
			out[b.What] = true
		}
	}
	return out
})

// AskedFirst is a blank as it was asked for the first time: a second one like it
// is asked as “the first step (2)” (askedAnew).
func AskedFirst(what string) string { return reCounted.ReplaceAllString(what, "") }

// maxFill bounds one form of them: far past any site the builder makes.
const maxFill = 500

// writtenIn is what a form gives for them: a value, or "" for one to be
// left out. What was neither written nor ticked is not in it.
func writtenIn(r *http.Request) map[string]string {
	whats := r.PostForm["what"]
	if len(whats) > maxFill {
		whats = whats[:maxFill]
	}
	values := map[string]string{}
	for i, what := range whats {
		idx := strconv.Itoa(i)
		switch v := strings.TrimSpace(r.PostForm.Get("value" + idx)); {
		case r.PostForm.Get("leave"+idx) == "1":
			values[what] = ""
		case v != "":
			values[what] = v
		}
	}
	return values
}

// stillBlank says how many are left.
func stillBlank(n int) string {
	if n == 1 {
		return "One thing only you know is still to be written in. Write it, or leave it out, and press once more."
	}
	return strconv.Itoa(n) + " things only you know are still to be written in. Write them, or leave them out, and press once more."
}

// siteAddress is where the site is, to go and look at what was published.
func (s *Server) siteAddress() string {
	if s.SiteAddress == nil {
		return ""
	}
	return s.SiteAddress()
}
