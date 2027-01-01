// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/site"
)

// Pictures and files, for one person at their own computer.

// whys are the reasons one person may show a picture, as they would give them.
// Each is kept as the short name the record of it wants.
var whys = []choice{{"own-work", "I made it"}, {"bought", "I paid for it"}, {"permission", "Whoever made it said yes"}, {"free-to-use", "Everybody may use it"}}

// whyKnown is what each says.
var whyKnown = func() map[string]string {
	out := map[string]string{}
	for _, w := range whys {
		out[w.Value] = w.Label
	}
	return out
}()

// deskStored is what is said after a file was brought in: what it is called
// now, and what was done to it that they would otherwise wonder about.
func deskStored(upload, was, now media.File, here, stripped bool, sound string) string {
	if here {
		msg := fmt.Sprintf("“%s” is here already, under the name “%s”, so there is still one of it.", upload.Name, was.Name)
		switch {
		case now.Alt != was.Alt:
			msg += " Its description is now the one you wrote, everywhere it is used."
		case upload.Alt != was.Alt:
			msg += " It keeps the description it had. To have yours instead, bring it in once more and tick “Replace the description it has”."
		}
		return msg
	}
	msg := fmt.Sprintf("“%s” is here now.", now.Name)
	if stripped {
		msg += " Where and when it was taken is removed from it."
	}
	if now.Kind == media.Video && sound != "no" {
		msg += " If somebody speaks in it, add the words below, under Captions, before a page with it is published: not everybody can hear."
	}
	return msg
}

// mostLooked is how many versions are looked through for a picture.
const mostLooked = 200

// shownIn are the pages and lists of one version that show any of these files.
func (s *Server) shownIn(commit string, ids []string) []string {
	if commit == "" {
		return nil
	}
	holds := func(v any) bool {
		b, err := json.Marshal(v)
		return err == nil && slices.ContainsFunc(ids, func(id string) bool { return strings.Contains(string(b), id) })
	}
	var out []string
	pages, err := site.PagesAt(s.Store, commit)
	if err != nil {
		return nil
	}
	for name, body := range pages {
		if holds(body) {
			out = append(out, calledIn(pages, name))
		}
	}
	if c, err := s.Store.GetCommit(commit); err == nil && c.Tree != "" && s.Records != nil {
		names, _ := s.Records.Names(s.Store, c.Tree)
		for _, name := range names {
			if idx, err := s.Records.For(s.Store, c.Tree, name); err == nil && holds(idx.Records) {
				out = append(out, wordsOf(name))
			}
		}
	}
	slices.Sort(out)
	return out
}

// goesWith is a file and the ones that a page shows with it, or it with them:
// the picture a narrower copy was made from, the film whose captions it is.
func goesWith(lib *medialib.Library, f media.File) []string {
	ids := []string{f.ID}
	if f.RenditionOf != "" {
		ids = append(ids, f.RenditionOf)
	}
	if f.PosterOf != "" {
		ids = append(ids, f.PosterOf)
	}
	if f.Kind == media.Caption {
		if all, err := lib.List(); err == nil {
			for _, v := range all {
				if slices.ContainsFunc(v.Tracks, func(t media.Track) bool { return t.ID == f.ID }) {
					ids = append(ids, v.ID)
				}
			}
		}
	}
	return ids
}

// deskMayDelete is whether a file goes, and answers where it does not yet.
//
// A deleted file does not come back, and one press did it. One that a page
// shows is not deleted, whether that page is public or still being written:
// only what is public was looked at, so a picture on a page being made left a
// hole there that was published next. One that only an earlier web app shows is
// deleted when they say so with that in front of them: a photograph somebody
// wants gone has to be able to go.
func (s *Server) deskMayDelete(w http.ResponseWriter, r *http.Request, p principal, lib *medialib.Library, id string) bool {
	f, err := lib.Stat(id)
	if err != nil {
		s.mediaRedirect(w, r, "", "That file is not here any more.")
		return false
	}
	ids := goesWith(lib, f)
	if on := s.shownIn(s.Store.GetRef(site.RefDraft), ids); len(on) > 0 {
		s.mediaRedirect(w, r, "", fmt.Sprintf("“%s” is on %s. Take it off there first, and then delete it here.", f.Name, namedPages(on)))
		return false
	}
	if on := s.shownIn(s.Store.GetRef(site.RefLive), ids); len(on) > 0 {
		s.mediaRedirect(w, r, "", fmt.Sprintf("Your web app still shows “%s”. Publish what you changed first, and then delete it here.", f.Name))
		return false
	}
	if r.FormValue("sure") != "" {
		return true
	}
	earlier := false
	if pubs, err := site.Publications(s.Store); err == nil {
		slices.Reverse(pubs)
		earlier = slices.ContainsFunc(pubs[:min(len(pubs), mostLooked)], func(c string) bool { return len(s.shownIn(c, ids)) > 0 })
	}
	// And one that a new web app took the place of before it was published.
	if s.AsItWas != nil && !earlier {
		if was, err := s.AsItWas.List(); err == nil {
			earlier = slices.ContainsFunc(was, func(w Was) bool { return !w.Public && len(s.shownIn(w.Commit, ids)) > 0 })
		}
	}
	s.render(w, r, "deskdelete.html", map[string]any{"Title": "Delete a file", "Principal": p, "Nav": "media", "File": f, "Earlier": earlier})
	return false
}

// namedPages is some pages in a sentence.
func namedPages(on []string) string {
	first := on[:min(len(on), 3)]
	said := "“" + strings.Join(first, "”, “") + "”"
	if more := len(on) - len(first); more > 0 {
		said += fmt.Sprintf(" and %d more", more)
	}
	return said
}
