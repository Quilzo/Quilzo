// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/throttle"
)

// How it was: what a customer says about what they booked or bought, by the
// link they were sent for it, and what every page with a reviews section
// shows of it (internal/rated).
//
// There is no form for it on any page. A form anybody can fill in is one
// anybody fills in, and what it collects is worth nothing to the next
// customer.

// Reviews is what the site needs to take and show them.
type Reviews struct {
	Store rated.Store
	// Answers are the owner's, which this process can read and not write.
	Answers func() (rated.Answers, error)
	// Limit bounds tries from one address.
	Limit *throttle.Limiter
	// Audit records that something was said, changed or taken back, never
	// by whom.
	Audit func(action, of, source string, ok bool)
	// Notify tells the owner's side that something was said.
	Notify func(of, id string)
	Now    func() time.Time

	mu   sync.Mutex
	all  []rated.Entry
	read time.Time
}

// reviewsHeld is how long what was read is shown for. It is read from a file
// each, so not for every visitor.
const reviewsHeld = 20 * time.Second

func (rv *Reviews) now() time.Time {
	if rv.Now != nil {
		return rv.Now()
	}
	return time.Now()
}

func (rv *Reviews) said() []rated.Entry {
	rv.mu.Lock()
	defer rv.mu.Unlock()
	if now := rv.now(); rv.read.IsZero() || now.Sub(rv.read) >= reviewsHeld || now.Before(rv.read) {
		if all, err := rv.Store.All(); err == nil {
			rv.all, rv.read = all, now
		}
	}
	return rv.all
}

func (rv *Reviews) changed() {
	rv.mu.Lock()
	rv.read = time.Time{}
	rv.mu.Unlock()
}

// reviewsData is what a section shows.
func (st *Site) reviewsData(of string, most int) map[string]any {
	if st.Reviews == nil {
		return nil
	}
	var answers rated.Answers
	if st.Reviews.Answers != nil {
		a, err := st.Reviews.Answers()
		if err != nil {
			// Words an owner kept off the page for a good reason are not put
			// back because a file would not open.
			return nil
		}
		answers = a
	}
	name := st.Name
	if d, ok := st.business(); ok && d.Name != "" {
		name = d.Name
	}
	return rated.Shown(st.Reviews.said(), answers, of, most, name, time.UTC)
}

// SaidPath is where somebody says how it was: this, and what rated.Store.Ask
// answers.
const SaidPath = "/how-was-it/"

type saidView struct {
	Site, Title, Problem, Done string
	E                          rated.Entry
	What, When, Self           string
	// Form shows the form, and Stop the button that asks for no more.
	Form, Stop bool
	Stars      int
	Words      string
	Name       string
	// Map is where else it can be said, and MapName what that is called.
	Map, MapName string
	Choices      []starChoice
}

type starChoice struct {
	N          int
	Drawn, Say string
	On         bool
}

func (st *Site) howWasIt(w http.ResponseWriter, r *http.Request) {
	rv := st.Reviews
	if rv == nil {
		st.notFound(w, r)
		return
	}
	id, token, now := r.PathValue("id"), r.PathValue("token"), rv.now()
	e, err := rv.Store.Open(id, token, now)
	if err != nil {
		st.howWasItOut(w, http.StatusNotFound, saidView{Title: "This link no longer works", Problem: "It may be incomplete, or older than three months. Copy the whole of it from the letter."})
		return
	}
	v := st.saidView(e, token)
	shut := func() {
		v.Title, v.Problem = "This visit is not asked about", "It was written down that nobody came. If that is wrong, tell whoever you booked with, and this link works again."
		st.howWasItOut(w, http.StatusOK, v)
	}
	if e.Shut && r.Method != http.MethodPost && !r.URL.Query().Has("stop") {
		shut()
		return
	}
	if r.Method != http.MethodPost {
		v.Form = !r.URL.Query().Has("stop")
		if v.Stop = !v.Form; v.Stop {
			v.Title = "No more letters asking how it was"
		}
		st.howWasItOut(w, http.StatusOK, v)
		return
	}
	source := sourceOf(r)
	if rv.Limit != nil {
		if d := rv.Limit.Take(throttle.Subject{Source: source}); !d.Allowed {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(d.RetryAfter.Seconds()))))
			http.Error(w, "too many tries from here, try again shortly", http.StatusTooManyRequests)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseMultipartForm(32 << 10); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	audit := func(action string, ok bool) {
		if rv.Audit != nil {
			rv.Audit(action, e.Of, source, ok)
		}
	}
	// A mail program's own unsubscribe button posts this, with no page.
	if r.PostFormValue("List-Unsubscribe") == "One-Click" || r.PostFormValue("do") == "stop" {
		if err := rv.Store.Stop(id, token, now); err != nil {
			http.Error(w, "that could not be kept, try again", http.StatusInternalServerError)
			return
		}
		audit("review.stopped", true)
		v.Title, v.Done = "No more letters asking how it was", "You are not asked again. Letters about what you book still come."
		st.howWasItOut(w, http.StatusOK, v)
		return
	}
	if e.Shut {
		shut()
		return
	}
	if r.PostFormValue("do") == "back" {
		if e, err = rv.Store.TakeBack(id, token, now); err != nil {
			http.Error(w, "that could not be kept, try again", http.StatusInternalServerError)
			return
		}
		rv.changed()
		audit("review.taken-back", true)
		v = st.saidView(e, token)
		v.Form, v.Done = true, "What you said is gone from the site."
		st.howWasItOut(w, http.StatusOK, v)
		return
	}
	stars, _ := strconv.Atoi(r.PostFormValue("stars"))
	said := rated.Said{Stars: stars, Words: r.PostFormValue("words"), Name: r.PostFormValue("name")}
	e, first, err := rv.Store.Say(id, token, said, now)
	if err != nil {
		audit("review.refused", false)
		if !errors.Is(err, rated.ErrStars) && !errors.Is(err, rated.ErrLong) {
			http.Error(w, "that could not be kept, try again", http.StatusInternalServerError)
			return
		}
		v.Form, v.Problem = true, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+"."
		v.Stars, v.Words, v.Name = stars, said.Words, said.Name
		st.howWasItOut(w, http.StatusUnprocessableEntity, v)
		return
	}
	rv.changed()
	action := "review.changed"
	if first {
		action = "review.left"
	}
	if rv.Notify != nil && (first || v.Stars != e.Said.Stars || v.Words != e.Said.Words || v.Name != e.Said.Name) {
		// Changed too: kind words that were answered may be anything now.
		rv.Notify(e.Of, e.ID)
	}
	audit(action, true)
	v = st.saidView(e, token)
	v.Title, v.Done = "Thank you", "It is on the site now, as you wrote it. This page stays yours: come back to it to change what you said."
	st.howWasItOut(w, http.StatusOK, v)
}

func (st *Site) saidView(e rated.Entry, token string) saidView {
	v := saidView{E: e, Title: "How was it?", What: e.What, When: e.Day.Format("2 January 2006"), Self: SaidPath + e.ID + "/" + token}
	if e.Said != nil {
		v.Stars, v.Words, v.Name = e.Said.Stars, e.Said.Words, e.Said.Name
	}
	if d, ok := st.business(); ok && d.Map != "" {
		v.Map, v.MapName = d.Map, d.MapName()
	}
	return v
}

func (st *Site) howWasItOut(w http.ResponseWriter, status int, v saidView) {
	v.Site = st.siteLabel()
	for _, c := range []struct {
		n   int
		say string
	}{{5, "Excellent"}, {4, "Good"}, {3, "All right"}, {2, "Poor"}, {1, "Bad"}} {
		v.Choices = append(v.Choices, starChoice{N: c.n, Drawn: rated.Stars(c.n), Say: c.say, On: v.Stars == c.n})
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	// The address is the customer's own, and goes nowhere else.
	h.Set("Referrer-Policy", "no-referrer")
	st.writeNative(w, status, "/how-was-it", false, saidTemplate, map[string]any{"V": v, "MaxWords": rated.MaxWords, "MaxName": rated.MaxName,
		"Icon": template.HTML(st.iconLink())})
}

var saidTemplate = template.Must(template.New("said").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.V.Title}} — {{.V.Site}}</title>
<meta name="robots" content="noindex">
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{.Icon}}</head>
<body class="qz-ask qz-account"><main>
<p class="qz-home"><a href="/">{{.V.Site}}</a></p>
<h1>{{.V.Title}}</h1>
{{with .V.Problem}}<p class="qz-problem" role="alert">{{.}}</p>{{end}}
{{with .V.Done}}<p class="qz-notice" role="status">{{.}}</p>{{end}}
{{if .V.Form}}<p>{{.V.What}}, {{.V.When}}.</p>
<form method="post" action="{{.V.Self}}" class="qz-turn qz-said">
<fieldset><legend>How was it?</legend>
{{range .V.Choices}}<label><input type="radio" name="stars" value="{{.N}}" required{{if .On}} checked{{end}}> <span aria-hidden="true">{{.Drawn}}</span> {{.Say}}<span class="qz-hidden">, {{.N}} out of 5</span></label>
{{end}}</fieldset>
<p><label for="said-words">What would you tell the next person? You can leave this empty.</label>
<textarea id="said-words" name="words" rows="5" maxlength="{{.MaxWords}}">{{.V.Words}}</textarea></p>
<p><label for="said-name">The name to show</label>
<input id="said-name" name="name" value="{{.V.Name}}" maxlength="{{.MaxName}}" autocomplete="given-name" aria-describedby="said-name-help">
<span id="said-name-help" class="qz-hint">A first name is enough. Leave it empty and it says “A customer”.</span></p>
<p><button type="submit" class="qz-button">{{if .V.E.Said}}Change it{{else}}Send it{{end}}</button></p>
<p class="qz-small">What you write is shown on {{.V.Site}} with your stars, for what and in which month. It cannot be taken off for being a bad one.</p>
</form>
{{if .V.E.Said}}<form method="post" action="{{.V.Self}}"><p><button type="submit" name="do" value="back" class="qz-button-quiet">Take back what I said</button></p></form>{{end}}
{{else if .V.Stop}}{{if not .V.Done}}<form method="post" action="{{.V.Self}}" class="qz-turn"><p>{{.V.Site}} asks how it was after a visit or an order. Press the button and you are not asked again. Letters about what you book still come.</p>
<p><button type="submit" name="do" value="stop" class="qz-button">Do not ask me again</button></p></form>{{end}}
{{else if .V.E.Said}}<p class="qz-actions"><a class="qz-button-quiet" href="{{.V.Self}}">See or change what you said</a></p>{{end}}
{{if and .V.Map (or .V.Form .V.E.Said)}}<p class="qz-actions"><a class="qz-button-quiet" href="{{.V.Map}}" rel="noopener noreferrer">Say it on {{.V.MapName}} too</a></p>{{end}}
<p class="qz-small"><a href="/">Back to {{.V.Site}}</a></p>
</main></body></html>
`))
