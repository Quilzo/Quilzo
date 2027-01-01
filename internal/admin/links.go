// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/golink"
)

// Links (internal/golink): one for each thing an owner prints or posts, with
// its code, and what came of it.

// LinkHooks are what the screen asks for.
type LinkHooks struct {
	Now func(days int) (LinksNow, error)
	// Add makes one, or changes the one named.
	Add    func(name, title, to string, by Actor) (golink.Link, error)
	Remove func(name string, by Actor) error
	// Code is a link's code as "svg" or "png".
	Code func(name, as string) ([]byte, error)
}

// LinksNow is every link, and where buyers came from.
type LinksNow struct {
	Links []LinkRow
	// Sources is where buyers came from, and Says one sentence of it.
	Sources []analytics.SourceRow
	Says    string
	// Missing is why there are no codes to print yet.
	Missing string
}

// LinkRow is one link and what came of it.
type LinkRow struct {
	golink.Link
	Address string
	// Came is its visitors, and Did those who booked, wrote or went to pay.
	Came, Did int
}

const linksDays = 90

func (s *Server) handleLinks(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Links == nil {
		s.unwired(w, r, p, "Links", "links of your own")
		return
	}
	q := r.URL.Query()
	s.showLinks(w, r, p, nil, q.Get("m"), q.Get("e"))
}

// showLinks draws the screen; typed is what could not be kept, to put right.
func (s *Server) showLinks(w http.ResponseWriter, r *http.Request, p principal, typed map[string]string, message, problem string) {
	now, err := s.Links.Now(linksDays)
	if err != nil && problem == "" {
		problem = asNotice(err.Error())
	}
	title, known := "Links", true
	if s.Desk != nil {
		title, known = "Codes to print", s.linksOnline(&now)
	}
	codes := map[string]template.HTML{}
	if now.Missing == "" {
		for _, l := range now.Links {
			if svg, err := s.linkCode(l.Link, "svg"); err == nil {
				// Drawn here, from squares and an escaped title (internal/qr).
				codes[l.Name] = template.HTML(svg) // #nosec G203
			}
		}
	}
	if typed == nil {
		typed = map[string]string{"to": "/"}
	}
	pages := s.livePages()
	opens := map[string][]pageChoice{"": pageChoices(pages, typed["to"])}
	for _, l := range now.Links {
		opens[l.Name] = pageChoices(pages, l.To)
	}
	s.render(w, r, "links.html", map[string]any{"Title": title, "Counted": known, "Opens": opens, "Nav": "links", "Principal": p, "Message": message, "Error": problem,
		"Now": now, "Codes": codes, "Typed": typed, "Days": linksDays, "Pages": pages, "MaxTitle": golink.MaxTitle, "MaxTo": golink.MaxTo,
		"CanChange": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed})
}

func (s *Server) handleLinksDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActPublish)
	if !ok {
		return
	}
	if s.Links == nil {
		http.NotFound(w, r)
		return
	}
	name, said := r.PostFormValue("name"), ""
	switch r.PostFormValue("do") {
	case "add":
		typed := map[string]string{"title": r.PostFormValue("title"), "to": r.PostFormValue("to")}
		l, err := s.Links.Add("", typed["title"], typed["to"], p.actor())
		if err != nil {
			s.showLinks(w, r, p, typed, "", asNotice(err.Error()))
			return
		}
		said = s.says("“"+l.Title+"” has its link.", "“"+l.Title+"” has its code. Send your web app again under Put it online before you print it.")
	case "change":
		if _, err := s.Links.Add(name, r.PostFormValue("title"), r.PostFormValue("to"), p.actor()); err != nil {
			http.Redirect(w, r, "/links?"+url.Values{"e": {asNotice(err.Error())}}.Encode(), http.StatusSeeOther)
			return
		}
		said = s.says("Changed. What is printed stays good.", "Changed. What is printed stays good, and opens the new page once you have sent your web app again.")
	case "remove":
		if err := s.Links.Remove(name, p.actor()); err != nil {
			http.Redirect(w, r, "/links?"+url.Values{"e": {asNotice(err.Error())}}.Encode(), http.StatusSeeOther)
			return
		}
		said = s.says("Removed. Whatever it is printed on leads nowhere now.", "Removed. Whatever it is printed on leads nowhere once you have sent your web app again.")
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/links?"+url.Values{"m": {said}}.Encode(), http.StatusSeeOther)
}

// linkCode is the code of a link, drawn for the address it leads to.
func (s *Server) linkCode(l golink.Link, as string) ([]byte, error) {
	if s.Desk != nil {
		return s.printedCode(l, as)
	}
	return s.Links.Code(l.Name, as)
}

// handleLinkCode is a link's code as a file to print.
func (s *Server) handleLinkCode(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	name, as := r.URL.Query().Get("name"), r.URL.Query().Get("as")
	if s.Links == nil || as != "svg" && as != "png" {
		http.NotFound(w, r)
		return
	}
	now, err := s.Links.Now(linksDays)
	i := slices.IndexFunc(now.Links, func(l LinkRow) bool { return l.Name == name })
	if err != nil || i < 0 {
		http.NotFound(w, r)
		return
	}
	b, err := s.linkCode(now.Links[i].Link, as)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	kind := "image/png"
	if as == "svg" {
		kind = "image/svg+xml"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+"."+as+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}
