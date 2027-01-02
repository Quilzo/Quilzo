// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/found"
)

// Get found: what stands between the site and the people who would buy from
// it (internal/found), and what the business says of itself once
// (internal/business), which is most of the answer.

// FoundHooks are what the screen asks for.
type FoundHooks struct {
	Look func() (FoundNow, error)
	// Save changes the pieces it is given, and Off forgets all of them.
	Save func(pieces map[string]string, by Actor) error
	Off  func(by Actor) error
	// Tell has search engines told when a page changes.
	Tell func(by Actor) error
	// Prove keeps the word that shows OpenAI the site is its owner's; ""
	// takes it away.
	Prove func(word string, by Actor) error
}

// FoundNow is how things stand.
type FoundNow struct {
	Points []found.Point
	// Set says there are details, Texts is them as the form has them, Broken
	// why those kept cannot be read, and Site the site's own name.
	Set          bool
	Texts        map[string]string
	Broken, Site string
	// Products is the lists shopping searches read.
	Products ProductsNow
	// Asked is what a visitor's own assistant can ask the site.
	Asked AskedNow
	// NoPlace says that the site's layout draws no business
	// section, and draws none.
	NoPlace bool
}

// AskedNow is where such an assistant asks, "" before the site has an https
// address, what it is told besides the pages, and the word that shows OpenAI
// whose the site is.
type AskedNow struct {
	At                 string
	Hours, Sells, Free bool
	Proof              string
}

// ProductsNow is what is in those lists and what is not. List is the address
// of the one Google and others read, "" before there is one, and Lines of
// ChatGPT's, "" where the shop does not sell in a country it serves.
type ProductsNow struct {
	List, Lines string
	Listed      int
	Unlisted    []found.Product
	// Unseen are fields the records have and Catalogue, the listing the lists
	// are made from, leaves out.
	Unseen    []string
	Catalogue string
}

type foundDay struct{ Key, Label, Hours string }

func (s *Server) handleFound(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Found == nil {
		s.unwired(w, r, p, "Get found", "what the business says of itself")
		return
	}
	q := r.URL.Query()
	if s.Desk != nil && q.Get("prices") == "1" {
		s.showPrices(w, r, p, nil, nil)
		return
	}
	if s.Desk != nil {
		s.showCard(w, r, p, q.Get("e"))
		return
	}
	s.showFound(w, r, p, nil, q.Get("m"), q.Get("e"))
}

// showFound draws the screen; typed is what somebody sent that could not be
// kept, to put right.
func (s *Server) showFound(w http.ResponseWriter, r *http.Request, p principal, typed map[string]string, message, problem string) {
	now, err := s.Found.Look()
	if err != nil && problem == "" {
		problem = asNotice(err.Error())
	}
	may := func(act auth.Action) bool { return s.PolicyNow().Evaluate(p.Name, act, "/").Allowed }
	var todo, done []found.Point
	for _, pt := range now.Points {
		if pt.Done {
			done = append(done, pt)
			continue
		}
		if pt.Do != "" && !may(auth.ActGrant) {
			pt.Do = ""
		}
		if !may(auth.ActUseModels) {
			pt.Ask = ""
		}
		todo = append(todo, pt)
	}
	is := now.Texts
	if typed != nil {
		is = typed
	}
	if is == nil {
		is = map[string]string{}
	}
	s.render(w, r, "found.html", map[string]any{"Title": "Get found", "Nav": "found", "Principal": p, "Message": message, "Error": problem,
		"Todo": todo, "Done": done, "Set": now.Set, "Is": is, "Broken": now.Broken, "Site": now.Site, "CanChange": may(auth.ActPublish),
		"Kinds": business.Kinds, "Countries": business.Countries(), "Days": daysTyped(is), "Typed": typed != nil, "Products": now.Products,
		"Asked": now.Asked, "NoPlace": now.NoPlace, "CanProve": may(auth.ActGrant)})
}

// daysTyped is a row for each day, from the lines the details have them in.
func daysTyped(is map[string]string) []foundDay {
	days := []foundDay{{"mon", "Monday", ""}, {"tue", "Tuesday", ""}, {"wed", "Wednesday", ""}, {"thu", "Thursday", ""}, {"fri", "Friday", ""},
		{"sat", "Saturday", ""}, {"sun", "Sunday", ""}}
	for i := range days {
		days[i].Hours = is["day-"+days[i].Key]
	}
	for _, line := range strings.Split(is["hours"], "\n") {
		name, h, ok := strings.Cut(line, ": ")
		for i := range days {
			if ok && name == days[i].Label {
				days[i].Hours = h
			}
		}
	}
	return days
}

// handleFoundDo keeps the details, forgets them, or has search engines told.
func (s *Server) handleFoundDo(w http.ResponseWriter, r *http.Request) {
	if s.Desk != nil {
		s.cardDo(w, r)
		return
	}
	act := auth.ActPublish
	if do := r.PostFormValue("do"); do == "tell" || do == "prove" {
		act = auth.ActGrant
	}
	p, ok := s.postFrom(w, r, act)
	if !ok {
		return
	}
	if s.Found == nil {
		http.NotFound(w, r)
		return
	}
	said, err := "", error(nil)
	switch r.PostFormValue("do") {
	case "save":
		pieces, typed := map[string]string{}, map[string]string{}
		for _, f := range business.Fields {
			if f.Key != "hours" {
				pieces[f.Key] = strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(f.Key), "\r\n", "\n"))
				typed[f.Key] = pieces[f.Key]
			}
		}
		var week []string
		for _, d := range daysTyped(nil) {
			h := strings.TrimSpace(r.PostFormValue("day-" + d.Key))
			typed["day-"+d.Key] = h
			if h != "" {
				week = append(week, d.Label+": "+h)
			}
		}
		pieces["hours"] = strings.Join(week, "\n")
		if err = s.Found.Save(pieces, p.actor()); err != nil {
			s.showFound(w, r, p, typed, "", asNotice(err.Error()))
			return
		}
		said = "Kept. Every page that shows your details has them now."
		if days := s.beyondHours(); days != "" {
			said += " People can still book on " + days + " at times when you are closed now: Bookings has its own hours each week, so change them there too."
		}
	case "off":
		if err = s.Found.Off(p.actor()); err == nil {
			said = "Your details are forgotten, and no page shows them."
		}
	case "tell":
		if err = s.Found.Tell(p.actor()); err == nil {
			said = "Search engines that take part are told from the next publish on."
		}
	case "prove":
		word := strings.TrimSpace(r.PostFormValue("word"))
		if err = s.Found.Prove(word, p.actor()); err == nil {
			said = "Kept. The site answers it now, so OpenAI can look."
			if word == "" {
				said = "Taken away."
			}
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	q := url.Values{"m": {said}}
	if err != nil {
		q = url.Values{"e": {asNotice(err.Error())}}
	}
	http.Redirect(w, r, "/found?"+q.Encode(), http.StatusSeeOther)
}
