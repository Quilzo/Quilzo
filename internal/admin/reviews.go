// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/site"
)

// Reviews (internal/rated): what customers said, the owner's answer under
// each, and nothing by which one could be made to count for less.

// ReviewHooks are what the screen asks for.
type ReviewHooks struct {
	Now func() (ReviewsNow, error)
	// Answer keeps what the owner did about one: words answers it, hidden
	// keeps its words off the page. Nil leaves either as it is.
	Answer func(id string, words, hidden *string, by Actor) error
}

// ReviewsNow is everything said and answered.
type ReviewsNow struct {
	All     []rated.Entry
	Sum     rated.Summary
	Answers rated.Answers
	// Asking says customers are asked, and Map is where else they are sent.
	Asking bool
	Map    string
	// NoPlace says that the site's layout draws no reviews
	// section, and draws none.
	NoPlace bool
}

// reviewsShown is how many the screen lists, the newest first.
const reviewsShown = 200

type saidRow struct {
	rated.Entry
	Stars, Told, Who, When string
	Answer                 rated.Answer
	// Because is why the words are not shown, as the page says it, and
	// Problem what could not be kept.
	Because, Problem string
}

type starBar struct{ N, Count, Share int }

func (s *Server) handleReviews(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Reviews == nil {
		s.unwired(w, r, p, "Reviews", "what customers say")
		return
	}
	q := r.URL.Query()
	s.showReviews(w, r, p, "", "", q.Get("m"), q.Get("e"))
}

// showReviews draws the screen; id and typed are an answer that could not be
// kept, there to put right.
func (s *Server) showReviews(w http.ResponseWriter, r *http.Request, p principal, id, typed, message, problem string) {
	now, err := s.Reviews.Now()
	if err != nil && problem == "" {
		problem = asNotice(err.Error())
	}
	reasons := map[string]string{}
	for _, x := range rated.Reasons {
		reasons[x.Key] = x.Says
	}
	var rows []saidRow
	waiting := 0
	for _, e := range now.All {
		row := saidRow{Entry: e, Stars: rated.Stars(e.Said.Stars), Told: counted(e.Said.Stars, "star", "stars"), Who: e.Said.Name,
			When: e.Day.Format("2 January 2006"), Answer: now.Answers[e.ID]}
		if row.Who == "" {
			row.Who = "A customer"
		}
		row.Because = reasons[row.Answer.Hidden]
		if e.ID == id {
			row.Answer.Words, row.Problem = typed, problem
		}
		if row.Answer.Words == "" && e.Said.Stars <= 3 && e.Said.Words != "" {
			waiting++
		}
		if len(rows) < reviewsShown {
			rows = append(rows, row)
		}
	}
	var bars []starBar
	for n := 5; n >= 1 && now.Sum.Count > 0; n-- {
		c := now.Sum.Each[n-1]
		bars = append(bars, starBar{n, c, c * 100 / now.Sum.Count})
	}
	data := map[string]any{"Title": "Reviews", "Nav": "reviews", "Principal": p, "Message": message, "Error": problem,
		"Now": now, "Rows": rows, "Bars": bars, "Waiting": waiting, "More": len(now.All) - len(rows), "Reasons": rated.Reasons, "MaxAnswer": rated.MaxAnswer,
		"Shown":     s.liveSection("reviews"),
		"CanAnswer": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed}
	s.tellMe(data, r, p, "reviews")
	s.render(w, r, "reviews.html", data)
}

// liveSection says whether a page that visitors read has a section of a kind.
func (s *Server) liveSection(kind string) bool {
	pages, err := site.PagesAt(s.Store, site.RefLive)
	if err != nil {
		return false
	}
	for _, body := range site.Visible(pages, time.Now()) {
		m, _ := body.(map[string]any)
		list, _ := m["sections"].([]any)
		for _, sec := range list {
			if one, _ := sec.(map[string]any); one[kind] != nil {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleReviewsDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActPublish)
	if !ok {
		return
	}
	if s.Reviews == nil {
		http.NotFound(w, r)
		return
	}
	id, said := r.PostFormValue("id"), ""
	var words, hidden *string
	switch r.PostFormValue("do") {
	case "answer":
		v := strings.TrimSpace(r.PostFormValue("words"))
		words, said = &v, "Your answer is on the site, under what they said."
		if v == "" {
			said = "Your answer is gone from the site."
		}
	case "hide":
		v := r.PostFormValue("because")
		if v == "" {
			http.Redirect(w, r, "/reviews?"+url.Values{"e": {"Say why the words are not to be shown."}}.Encode(), http.StatusSeeOther)
			return
		}
		hidden, said = &v, "The words are off the page, which says why. The stars are counted as before."
	case "show":
		v := ""
		hidden, said = &v, "The words are on the page again."
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err := s.Reviews.Answer(id, words, hidden, p.actor()); err != nil {
		typed := ""
		if words != nil {
			typed = *words
		}
		s.showReviews(w, r, p, id, typed, "", asNotice(err.Error()))
		return
	}
	http.Redirect(w, r, "/reviews?"+url.Values{"m": {said}}.Encode(), http.StatusSeeOther)
}
