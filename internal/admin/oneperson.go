// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

// Everything about one person: what every store keeps about them, to look at,
// to hand to them and to erase, as `quilzo person` does it and through the
// same functions. For a Quilzo that is online there is no other way, since
// nobody has a command line there.
//
// Who is asked about is sent with a form and never put in an address: an
// address is kept in the browser's history and in the log of whatever stands
// in front of this.

const personPage = "/person"

func declareOneperson() {
	registerScreens(screens{
		module: "person",
		routes: []screenRoute{{path: personPage, handle: (*Server).handlePerson}},
		nav: []navEntry{{
			destination: destination{Key: "person", Label: "One person", Path: personPage, Group: "People",
				Doc: "privacy", Needs: auth.ActGrant},
			icon: "visibility",
			also: []string{"everything about one person", "personal data", "gdpr", "privacy", "forget", "erase a customer", "delete a customer", "what do you keep about me",
				"subject access request", "export a person"},
		}},
	})
}

// OnePerson is what this store keeps about one person, as the admin reaches
// it. Each asks what the console asks, of the session that calls it, and is
// written down before it answers.
type OnePerson struct {
	// Named is whose address goes with a name or a telephone number.
	Named func(words string, by Actor) (PeopleNamed, error)
	// Kept is everything about whoever has the address, what it says included.
	Kept func(addr string, by Actor) (PersonKept, error)
	// Take is the same as a file to keep: a page to read, or data.
	Take  func(addr string, data bool, by Actor) ([]byte, error)
	Erase func(addr, basis string, by Actor) (PersonGone, error)
	// Link says an account on the site is theirs.
	Link func(addr, account string, by Actor) error
}

// PeopleNamed is who a name found.
type PeopleNamed struct {
	People []PersonNamed
	// Nameless is what goes by the name and has no address with it.
	Nameless []PersonThing
	// More is how many more people there are than are listed.
	More int
}

// PersonNamed is one of them.
type PersonNamed struct {
	Address string
	Names   []string
	Things  int
}

// PersonKept is what is kept about one person.
type PersonKept struct {
	Address string
	Stores  []PersonStore
	All     int
	// Accounts are those on the site that nobody was said to be yet, the ones
	// that go by the same name first.
	Accounts []PersonAccount
	Notes    []string
}

// PersonStore is what one store keeps about them.
type PersonStore struct {
	Key, Title string
	Things     []PersonThing
}

// PersonThing is one thing kept.
type PersonThing struct {
	What, Kept, Why string
	At, Until       time.Time
	Says            []PersonSaid
	Files           []string
	// Unread is one that could not be read, so whose it is nobody can say.
	Unread bool
	// Href is the screen it is on, for one with no address.
	Href, On string
}

// PersonSaid is one thing it says.
type PersonSaid struct{ Label, Text string }

// PersonAccount is an account that may be theirs.
type PersonAccount struct {
	ID, Name, Joined string
	Same             bool
}

// PersonGone is what an erasure did.
type PersonGone struct {
	Erased []PersonErased
	// Failed are the stores that could not, by their titles, and Unread what
	// was left because it could not be read.
	Failed []string
	Unread []PersonThing
	// Waits is where the last of it is decided by a second person, and Alone
	// says that the one who asked may decide it.
	Waits string
	Alone bool
}

// PersonErased is how many things went from one store.
type PersonErased struct {
	Title string
	N     int
}

// Whole is whether nothing about them is left but what waits.
func (g PersonGone) Whole() bool { return len(g.Failed) == 0 && len(g.Unread) == 0 }

// eraseReasons is each ground in the words of somebody asked by a customer.
// basisWords says the same to somebody who knows the regulation.
var eraseReasons = []struct{ Key, Words string }{
	{"request", "They asked me to"},
	{"consent-withdrawn", "They said yes once, and have changed their mind"},
	{"objection", "They do not want me to use it"},
	{"no-longer-needed", "I do not need it any more"},
	{"unlawful", "I should not have had it"},
	{"legal-obligation", "The law says it has to go"},
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.OnePerson == nil {
		s.unwired(w, r, p, "One person", "what is kept about people")
		return
	}
	data := map[string]any{"Title": "One person", "Nav": "person", "Principal": p}
	show := func(status int) {
		data["Status"] = status
		s.render(w, r, "person.html", data)
	}
	if r.Method != http.MethodPost {
		show(http.StatusOK)
		return
	}
	// Never for a program, whatever it holds: what is kept about somebody is
	// read, handed over and erased by a person who answers them.
	if !canReview(p) {
		data["Error"] = "This takes a person who signed in with a passkey. Sign in with yours, and look again."
		show(http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		data["Error"] = "That was not understood. Type it again."
		show(http.StatusBadRequest)
		return
	}
	who, do := strings.TrimSpace(r.PostFormValue("who")), r.PostFormValue("do")
	data["Who"] = who
	fail := func(err error) {
		data["Error"] = asNotice(err.Error())
		show(http.StatusUnprocessableEntity)
	}
	if do == "" || do == "look" {
		if who == "" {
			data["Error"] = "Type their mail address, their name or their telephone number."
			show(http.StatusUnprocessableEntity)
			return
		}
		if !strings.Contains(who, "@") {
			named, err := s.OnePerson.Named(who, p.actor())
			if err != nil {
				fail(err)
				return
			}
			data["Named"] = named
			show(http.StatusOK)
			return
		}
	}
	switch do {
	case "", "look", "ask":
		kept, err := s.OnePerson.Kept(who, p.actor())
		if err != nil {
			fail(err)
			return
		}
		data["Kept"], data["Ask"], data["Reasons"] = kept, do == "ask" && kept.All > 0, eraseReasons
	case "take", "take-data":
		body, err := s.OnePerson.Take(who, do == "take-data", p.actor())
		if err != nil {
			fail(err)
			return
		}
		// The file's name says nothing about whose it is.
		name, kind := "everything-about-one-person.html", "text/html; charset=utf-8"
		if do == "take-data" {
			name, kind = "everything-about-one-person.json", "application/json"
		}
		h := w.Header()
		h.Set("Content-Type", kind)
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
		return
	case "erase":
		basis := r.PostFormValue("basis")
		if !slices.Contains(register.ErasureBasis("").Values(), basis) {
			kept, err := s.OnePerson.Kept(who, p.actor())
			if err != nil {
				fail(err)
				return
			}
			data["Kept"], data["Ask"], data["Reasons"] = kept, kept.All > 0, eraseReasons
			data["Error"] = "Nothing was erased yet: say why it has to go."
			show(http.StatusUnprocessableEntity)
			return
		}
		gone, err := s.OnePerson.Erase(who, basis, p.actor())
		if err != nil {
			fail(err)
			return
		}
		data["Gone"] = gone
	case "link":
		if err := s.OnePerson.Link(who, r.PostFormValue("account"), p.actor()); err != nil {
			data["Error"] = asNotice(err.Error())
		} else {
			data["Message"] = "That account is theirs from now on, and is shown and erased with the rest."
		}
		kept, err := s.OnePerson.Kept(who, p.actor())
		if err != nil {
			fail(err)
			return
		}
		data["Kept"], data["Reasons"] = kept, eraseReasons
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	show(http.StatusOK)
}
