// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

// Put it online, for one person at their own computer: the finished pages go
// to their own account at Cloudflare, with a small letterbox that keeps what
// people send until this computer fetches it. This program and all it keeps
// stay where they are.
//
// Before the press the screen says what everybody will see, what stays
// behind, and what was found that somebody might not want to show.

// PagesOnline puts the finished pages online.
type PagesOnline struct {
	Now func() (PagesNow, error)
	// Brief is Now for a screen that only says where it is: without LookWaits,
	// and with Changed told by the version alone. To find those out to the last
	// byte, the whole web app is made. Nil is Now.
	Brief func() (PagesNow, error)
	// Look is what would go now, made for it.
	Look func() (PagesLook, error)

	// Connect waits for the person to sign in at Cloudflare and answers with
	// the address, which Browse opens in their own browser. Token is the other way: a key they
	// made there. Choose is which of several accounts.
	Browse     func(url string)
	Connect    func(by Actor) (string, error)
	Token      func(ctx context.Context, token string, by Actor) error
	Choose     func(ctx context.Context, account string, by Actor) error
	Cancel     func()
	Disconnect func(ctx context.Context, by Actor) error

	// Put begins sending what Look showed, which seen names. Back has an
	// earlier one answer again, and Down takes it off the internet.
	Put func(name, seen string, by Actor) error
	// Mine is Put in the place of one of that name that was put there with
	// Quilzo before, which the person says is this one.
	Mine func(seen string, by Actor) error
	Back func(build string, by Actor) error
	Down func(by Actor) error
	// DownUnread is Down where what waits there could not be fetched, and may
	// be deleted unread. Nil where nothing ever waits.
	DownUnread func(by Actor) error
	// Stay keeps online what stopped half way down (PagesNow.HalfDown).
	Stay func(by Actor) error
	// Auto has each publishing go online by itself.
	Auto func(on bool, by Actor) error
	// Published is told after each publishing, and says what comes of it.
	Published func(by Actor) (AfterPublish, error)
	Stop      func()
	Seen      func()
}

// AfterPublish is what becomes of something just published.
type AfterPublish string

const (
	// NotOnline is a web app that is on this computer only, ItGoes one whose
	// change is on its way, ItWaits one that somebody has to look at and
	// send, and ItIsThere one that is online as it was published.
	NotOnline AfterPublish = ""
	ItGoes    AfterPublish = "goes"
	ItWaits   AfterPublish = "waits"
	ItIsThere AfterPublish = "there"
)

// sentByItself says what publishing does to what is online: ItGoes where it
// is sent at once, ItWaits where a press sends it, and NotOnline where there
// is nothing.
func (s *Server) sentByItself() AfterPublish {
	switch now := s.pagesNow(); {
	case now.Site == "":
		return NotOnline
	case now.Auto && now.Connected:
		return ItGoes
	}
	return ItWaits
}

// putWord is what the one button of one person is called just now: they have a
// web app that is on this computer only, or one that people see as it was.
func (s *Server) putWord() string {
	if s.sentByItself() == NotOnline {
		return "Put it online"
	}
	return "Put the change online"
}

// stillSeen is said after something was taken away, of a web app that other
// people have open.
func (s *Server) stillSeen() string {
	if s.sentByItself() == NotOnline {
		return ""
	}
	return " People see it until you press " + s.putWord() + "."
}

// stillOld is said after something was changed that other people see as it was.
func (s *Server) stillOld() string {
	if s.sentByItself() == NotOnline {
		return ""
	}
	return " People see it after you press " + s.putWord() + "."
}

// sendMyself has what is published next wait for a press before it goes
// online: another web app is about to take the place of the one there.
func (s *Server) sendMyself(p principal) {
	on := s.PagesOnline
	if on == nil || on.Now == nil || on.Auto == nil {
		return
	}
	if now, err := on.Now(); err == nil && !now.Auto {
		return
	}
	if err := on.Auto(false, p.actor()); err != nil {
		s.audit("pages.auto", "/", map[string]string{"by": p.Name, "outcome": "failed", "detail": err.Error()})
	}
}

// wentBack is what is said after going back to an earlier one.
var wentBack = map[AfterPublish]string{
	NotOnline: "Your web app is that one again.",
	ItIsThere: "Your web app is that one again.",
	ItGoes:    "Your web app is that one again, and it is on its way online.",
	ItWaits:   "Your web app is that one again. People still see the other one, until you press Put the change online.",
}

// thenOnline tells what goes online that something was published just now.
func (s *Server) thenOnline(p principal) AfterPublish {
	if s.PagesOnline == nil || s.PagesOnline.Published == nil {
		return NotOnline
	}
	what, err := s.PagesOnline.Published(p.actor())
	if err != nil {
		s.audit("pages.online", "/", map[string]string{"by": p.Name, "outcome": "failed", "detail": err.Error()})
	}
	return what
}

// PagesNow is how things stand.
type PagesNow struct {
	// Connected is a key to an account kept here, called Account. Again is
	// why it has to be done once more.
	Connected      bool
	Account, Again string
	// CanSignIn is that a press is enough; TokenLink is where a key is made.
	CanSignIn bool
	TokenLink string
	// Waiting is where the browser was sent, while its answer is waited for.
	Waiting string
	Several []OnlineAccount

	// Site is where it is, "" while it is not. Name is its name there, or
	// would be.
	Site, Name string
	Since      time.Time
	Auto       bool
	// Changed is that something was published since. LookWaits is that the look
	// was changed and is not published.
	Changed, LookWaits bool
	// Unsure is that something was begun there and nobody knows how it ended:
	// the line was cut, or the program ended meanwhile.
	Unsure bool
	// Pasted is that the key was made at Cloudflare and pasted, so it goes on
	// working there until it is deleted there. Said with Several too, one that
	// opens more accounts than it should.
	Pasted bool
	// NotMine is that what answers at the address is not what was sent from
	// here: somebody else can change it there.
	NotMine bool
	// Unread is that taking it down stopped, because what waits there could
	// not be fetched, and Waits how many messages that may be, 0 where nobody
	// knows.
	Unread bool
	Waits  int
	// HalfDown is that taking it down stopped before anything went. It stays so
	// until it is taken down once more or the person keeps it.
	HalfDown bool
	// Other is the name of a web app that was put there with Quilzo before,
	// which may be this one (Mine).
	Other   string
	Earlier []PagesSet
	// Back is that somebody went back: one that was sent later is not the one
	// that is online.
	Back bool
	Run  *PagesRun
}

// PagesSet is one set that was put there.
type PagesSet struct {
	Build string
	When  time.Time
	Pages int
	Live  bool
	// Close is that another was sent in the same minute, so that the time is
	// told to the second.
	Close bool
	// NoBooking is that it has no page to see or cancel a booking, where the
	// one that is online has.
	NoBooking bool
}

// said is when it was sent, as the list of the earlier ones says it.
func (p PagesSet) said() string {
	if p.Close {
		return p.When.Format("2 January, 15:04:05")
	}
	return p.When.Format("2 January, 15:04")
}

// noBookingThere is what going back to one without a page for bookings does,
// in the words of the list (pagesonline.html).
const noBookingThere = "Links to see or cancel a booking will not open there."

// PagesLook is what would go.
type PagesLook struct {
	// Seen names it, so that what goes is what was looked at.
	Seen  string
	Pages []PagesPage
	Files int
	Bytes int64
	Left  []PagesSay
	Looks []PagesSay
	Stops []PagesSay
}

// Size is how much that is, as a person says it.
func (l PagesLook) Size() string { return humanBytes(l.Bytes) }

// PagesPage is one address everybody can open.
type PagesPage struct{ At, Title string }

// PagesSay is something about one page.
type PagesSay struct{ At, What string }

// PagesRun is one piece of work while it goes on, and until its end was read.
type PagesRun struct {
	Doing string
	// Percent is of this step, -1 where nobody can say.
	Percent int
	// Slow is that nothing has moved for a while: Cloudflare, or the line to
	// it, does not answer.
	Slow bool
	Over bool
	// Done is what came of it, with a Note where there is more to say, and
	// Problem why nothing did.
	Done, Note, Problem string
}

func (s *Server) handlePagesOnline(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.firstLook(s.pagesNow()) && r.URL.Query().Get("e") == "" {
		http.Redirect(w, r, "/review", http.StatusSeeOther)
		return
	}
	s.showPagesOnline(w, r, p, "", "")
}

// firstLook is whether something has to be looked at before there is anything
// to put online, and nothing is going on there meanwhile.
func (s *Server) firstLook(now PagesNow) bool {
	return s.Desk != nil && now.Site == "" && now.Run == nil && now.Waiting == "" && len(now.Several) == 0 && !now.Unsure &&
		now.Other == "" && (s.Store.GetRef(site.RefLive) == "" || !s.nothingNew() || s.lookWaits())
}

func (s *Server) showPagesOnline(w http.ResponseWriter, r *http.Request, p principal, problem, name string) {
	now, err := s.PagesOnline.Now()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data := map[string]any{"Nav": "online", "Title": "Put it online", "Principal": p, "Now": now, "Error": problem, "Name": now.Name}
	if problem == "" {
		data["Message"], data["Error"] = r.URL.Query().Get("m"), r.URL.Query().Get("e")
	}
	if name != "" {
		data["Name"] = name
	}
	// What was changed here and not looked at yet goes by the first half of the
	// press (deskreview.go).
	data["New"], data["Kept"] = !s.nothingNew() || s.lookWaits() || now.LookWaits, r.URL.Query().Get("kept") == "1"
	card := s.answersFor(p, "online", freshNow{none: true})
	data["Card"], data["Letterbox"] = card, s.Answers != nil && s.Answers.Now != nil
	// A letterbox that is full, or that cannot be reached, has the page say how
	// else somebody is reached. Before the first one goes, the other half of
	// the press asks for it (deskreview.go).
	reach := s.reached()
	data["Reach"], data["To"], data["AskReach"] = reach, "online", now.Site != "" && reach.Can && !reach.Known() && s.takesAnswers()
	working := now.Run != nil && !now.Run.Over
	switch {
	case working:
		data["Refresh"] = "1"
	case now.Waiting != "":
		data["Refresh"] = "2"
	case now.Connected:
		look, err := s.PagesOnline.Look()
		if err != nil {
			data["NoLook"] = asNotice(err.Error())
		} else {
			data["Look"] = look
		}
	}
	s.render(w, r, "pagesonline.html", data)
}

func (s *Server) handlePagesOnlineDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	on, by := s.PagesOnline, p.actor()
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	var err error
	switch v("do") {
	case "connect":
		var at string
		if at, err = on.Connect(by); err == nil && on.Browse != nil {
			// The window this is shown in is no browser, and holds no sign-in
			// of anybody's.
			on.Browse(at)
		}
	case "token":
		err = on.Token(r.Context(), v("token"), by)
	case "choose":
		err = on.Choose(r.Context(), v("account"), by)
	case "cancel":
		on.Cancel()
	case "put":
		name := strings.ToLower(v("name"))
		if err = on.Put(name, v("seen"), by); err != nil {
			s.showPagesOnline(w, r, p, asNotice(err.Error()), name)
			return
		}
	case "mine":
		err = on.Mine(v("seen"), by)
	case "back":
		err = on.Back(v("build"), by)
	case "down":
		err = on.Down(by)
	case "unread":
		if on.DownUnread == nil {
			err = errors.New("nothing waits there")
			break
		}
		err = on.DownUnread(by)
	case "auto":
		err = on.Auto(v("on") == "1", by)
	case "stop":
		on.Stop()
	case "stay":
		if on.Stay == nil {
			err = errors.New("it is online, and stays there")
			break
		}
		err = on.Stay(by)
	case "seen":
		on.Seen()
	case "disconnect":
		err = on.Disconnect(r.Context(), by)
	default:
		err = errors.New("that is not something this screen does")
	}
	to := "/online"
	if err != nil {
		to += "?" + url.Values{"e": {asNotice(err.Error())}}.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
