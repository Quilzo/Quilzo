// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// The first screen of one person at their own computer, /build: what would
// you like to make?
//
// A ready beginning needs no model and is there in seconds, so somebody who
// has connected none makes a whole web app all the same. Their own words go to
// the chat when there is one, and otherwise to the nearest beginnings, which
// say that this is what they are.

// buildNext is what the screen offers somebody who has made something: their
// web app by its name, as a picture of its first page.
type buildNext struct {
	Name string
	// Draft is which draft the picture is of, and Shown whether there is a
	// first page to have one of.
	Draft   string
	Shown   bool
	Pages   int
	Blanks  int
	Changed int
	Live    bool
	Site    string
}

// needsAnswers is the ready beginning that is nothing without somebody to
// sign people in, which does not work online yet (deskmenu.go, deskWaits).
const needsAnswers = "app"

// kindsInOrder is what is offered first: what most people have, and last what
// needs a word of explanation.
var kindsInOrder = []string{"shop", "business", "restaurant", "portfolio", "community", "event", "product"}

// deskKinds are the ready beginnings that work as they are once online.
func deskKinds() []feature.SiteKind {
	kinds := slices.DeleteFunc(slices.Clone(feature.SiteKinds()), func(k feature.SiteKind) bool { return k.Name == needsAnswers })
	at := func(k feature.SiteKind) int {
		if i := slices.Index(kindsInOrder, k.Name); i >= 0 {
			return i
		}
		return len(kindsInOrder)
	}
	slices.SortStableFunc(kinds, func(a, b feature.SiteKind) int { return cmp.Compare(at(a), at(b)) })
	return kinds
}

func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	if s.Desk == nil {
		http.NotFound(w, r)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if strings.HasPrefix(r.URL.Path, samplePath) {
		s.handleSample(w, r)
		return
	}
	if r.URL.Path != "/build" {
		http.Redirect(w, r, "/build", http.StatusSeeOther)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	card := s.answersFor(p, "build", freshNow{none: true})
	data := map[string]any{"Title": "Make a web app", "Nav": "build", "Principal": p, "Card": card,
		"Kinds": deskKinds(), "Say": plaintext.Clip(r.URL.Query().Get("say"), feature.MaxBrief, ""),
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"Most": feature.MaxBrief}
	if s.Forms != nil {
		data["Writes"] = canWrite
	}
	data["Model"] = s.hasModel(p)
	if s.Features == nil || s.Features.Site == nil || s.Features.Install == nil {
		data["Error"] = "The ready beginnings are not here. Close Quilzo and open it again."
		s.render(w, r, "build.html", data)
		return
	}
	made := !s.nothingMade()
	if r.Method != http.MethodPost {
		if data["Error"] == "" {
			data["Error"] = s.Desk.told()
		}
		if made {
			data["Next"] = s.buildNextFor(p)
		}
		if k, ok := feature.SiteKindNamed(r.URL.Query().Get("kind")); ok {
			s.askName(w, r, data, k, made)
			return
		}
		// Words that came from Quilzo's first window, where somebody has
		// pressed Enter on them once already.
		if say, _ := data["Say"].(string); strings.TrimSpace(say) != "" && !made && data["Model"] == false && r.URL.Query().Get("choose") == "" {
			s.nearest(w, r, data, strings.TrimSpace(plainBrackets(say)), made)
			return
		}
		s.render(w, r, "build.html", data)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		data["Error"] = "That was too long. Say it in a few sentences."
		data["Status"] = http.StatusRequestEntityTooLarge
		s.render(w, r, "build.html", data)
		return
	}
	say := strings.TrimSpace(plainBrackets(r.PostFormValue("say")))
	kind, known := feature.SiteKindNamed(r.PostFormValue("kind"))
	if !known {
		if say == "" {
			data["Error"], data["Status"] = "Say what you would like to make, or choose a picture.", http.StatusUnprocessableEntity
			s.render(w, r, "build.html", data)
			return
		}
		s.nearest(w, r, data, say, made)
		return
	}
	data["Say"], data["Nearest"] = say, say != ""
	name := strings.TrimSpace(plainBrackets(r.PostFormValue("name")))
	data["Name"] = name
	// One at a time. A button pressed again on a slow computer asked for the
	// same web app twice, and the screen that stayed was the second answer:
	// that every page of it is there already.
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	made = !s.nothingMade()
	asked := strings.Join([]string{kind.Name, name, say, r.PostFormValue("write")}, "\x00")
	done := func() {
		if kind.Sells() {
			// What a shop needs first is what it sells, and that is written on
			// its card.
			http.Redirect(w, r, cardAt+"?new=1", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/build?m="+url.QueryEscape(name+" is made. Press the picture and write in what only you know."), http.StatusSeeOther)
	}
	if made && s.Desk.made == [2]string{asked, s.Store.GetRef(site.RefDraft)} {
		done()
		return
	}
	problem := ""
	switch {
	case name == "":
		problem = "Give it a name first. You can change it later."
	case made && r.PostFormValue("replace") != "1":
		problem = "Tick the box to say that the new one takes the place of what is here."
	}
	if problem == "" {
		b := feature.SiteBrief{Description: say, Name: name, Kind: kind.Name, PagesOnly: s.Desk != nil, Writes: s.Forms != nil && r.PostFormValue("write") == "yes"}
		if b.Description == "" {
			b.Description = name
		}
		err := s.startFrom(r, p, b)
		if err == nil {
			s.Desk.made = [2]string{asked, s.Store.GetRef(site.RefDraft)}
			done()
			return
		}
		problem = err.Error()
	}
	data["Error"], data["Status"] = problem, http.StatusUnprocessableEntity
	s.askName(w, r, data, kind, made)
}

// nearest goes on from somebody's own words: to the name of what they mean,
// when there is no doubt, and otherwise to the few it could be.
func (s *Server) nearest(w http.ResponseWriter, r *http.Request, data map[string]any, say string, made bool) {
	near, sure := feature.NearKinds(say)
	data["Say"] = say
	if sure {
		data["Nearest"] = true
		s.askName(w, r, data, near[0], made)
		return
	}
	data["Which"], data["Near"] = true, near
	data["Kinds"] = slices.DeleteFunc(deskKinds(), func(k feature.SiteKind) bool {
		return slices.ContainsFunc(near, func(n feature.SiteKind) bool { return n.Name == k.Name })
	})
	s.render(w, r, "build.html", data)
}

// plainBrackets is what somebody wrote with each pair of square brackets made
// one: a pair marks what a page still waits for.
func plainBrackets(s string) string {
	for strings.Contains(s, "[[") || strings.Contains(s, "]]") {
		s = strings.NewReplacer("[[", "[", "]]", "]").Replace(s)
	}
	return s
}

// askName is the second question: what it is called.
func (s *Server) askName(w http.ResponseWriter, r *http.Request, data map[string]any, k feature.SiteKind, made bool) {
	data["Kind"], data["Made"] = k, made
	data["AskWrite"], data["Write"] = s.Forms != nil, r.PostFormValue("write")
	s.render(w, r, "build.html", data)
}

// hasModel is whether there is a model to ask.
func (s *Server) hasModel(p principal) bool {
	m, err := s.assistModelFor(p)
	return err == nil && m != nil
}

// startFrom builds a ready beginning and puts it in the draft, in the place of
// the one that is there.
//
// A site is one package's. Given the name of the one that is there, the new one
// is its next version: what the old one made goes, and what is new comes, in
// one step, and an answer that fails its checks leaves the old one whole.
func (s *Server) startFrom(r *http.Request, p principal, b feature.SiteBrief) (err error) {
	defer func() {
		if err == nil && b.InPlaceOf != "" {
			s.sendMyself(p)
		}
	}()
	if s.Features.Installed != nil {
		installed, err := s.Features.Installed()
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(installed, func(in feature.Installed) bool { return slices.Contains(in.Owns, feature.SiteRef) }); i >= 0 {
			b.InPlaceOf = installed[i].Name
		}
	}
	built, err := s.Features.Site(r.Context(), b, false, p.actor())
	if err != nil {
		return err
	}
	if s.Desk != nil && s.AsItWas != nil {
		// What is there is written down whole first, to go back to, and is
		// there again when the new one stops halfway.
		was, kerr := s.AsItWas.Keep()
		give := func() {}
		if kerr == nil && was.ID != "" { // the first one has none to go back to
			give, kerr = s.AsItWas.Room()
		}
		if kerr != nil {
			return errors.New(plainOr(kerr, "What you have could not be put under Go back first, so nothing was changed. Do it once more."))
		}
		defer func() {
			give()
			if err == nil {
				// What was done on the card of the last one is no step of this.
				s.Desk.mu.Lock()
				s.Desk.cardSteps = nil
				s.Desk.mu.Unlock()
			}
			if err != nil && was.ID != "" {
				if uerr := s.AsItWas.Undo(was.ID, p.actor()); uerr != nil {
					s.audit("version.undo", "/", map[string]string{"by": p.Name, "outcome": "failed", "detail": uerr.Error()})
				}
			}
		}()
	}
	if s.Desk != nil && s.AsItWas != nil {
		if err := s.shopCleared(p); err != nil {
			return err
		}
	}
	if s.Features.Check != nil {
		if err := s.makeRoomFor(p, built.Body); err != nil {
			return err
		}
	}
	waiting, _, err := s.Features.Install(built.Body, "", true, p.actor())
	if err != nil {
		return err
	}
	if waiting == "" {
		return nil
	}
	// It takes a second yes elsewhere, for what it holds of people. Here the
	// one person has just said it.
	if s.Features.Decision == nil || s.Features.Approve == nil {
		return errors.New("it was not added; try again")
	}
	d, _, err := s.Features.Decision(waiting, p.actor())
	if err != nil {
		return err
	}
	_, err = s.Features.Approve(waiting, s.approver(p), deskProof(d.Digest()), p.actor())
	return err
}

// makeRoomFor takes away the pages somebody wrote by hand that have the names
// of the ones to come: they said that the new one takes the place of what is
// here. It keeps everything when anything else is in the way. One person's
// other pages go as well, and are under Go back: a page about the restaurant
// stayed in the portfolio that took its place, public, with nothing leading to
// it.
func (s *Server) makeRoomFor(p principal, body []byte) error {
	_, _, plan, err := s.Features.Check(body, true)
	if err != nil || len(plan.Taken) == 0 && s.AsItWas == nil {
		// What Check has against it, Install says.
		return nil
	}
	var pages, forms []string
	var left []feature.Ref
	taken := func(r feature.Ref) error {
		return fmt.Errorf("something here is already called %s, and it is not part of a web app that can be replaced. Give that another name first, or ask your assistant to", wordsOf(r.Name))
	}
	for _, r := range plan.Taken {
		if r.Kind == "form" && s.Desk != nil && s.AsItWas != nil && s.Forms != nil {
			forms = append(forms, r.Name)
			continue
		}
		if (r.Kind == "type" || r.Kind == "collection" || r.Kind == "listing") && s.Desk != nil && s.AsItWas != nil && s.Features.Free != nil {
			left = append(left, r)
			continue
		}
		if r.Kind != "page" {
			return taken(r)
		}
		pages = append(pages, r.Name)
	}
	if len(left) > 0 {
		if busy, err := s.Features.Free(left); err != nil {
			return err
		} else if busy != nil {
			return taken(*busy)
		}
	}
	if err := s.makeRoomForForms(forms); err != nil {
		return err
	}
	read := s.Store.GetRef(site.RefDraft)
	if read == "" {
		read = s.Store.GetRef(site.RefLive)
	}
	if read == "" {
		return nil
	}
	now, err := site.PagesAt(s.Store, read)
	if err != nil {
		return err
	}
	if s.Desk != nil && s.AsItWas != nil && s.Features.Installed != nil {
		installed, err := s.Features.Installed()
		if err != nil {
			return err
		}
		for name := range now {
			page := feature.Ref{Kind: "page", Name: name}
			if !slices.Contains(pages, name) && !slices.ContainsFunc(installed, func(in feature.Installed) bool { return slices.Contains(in.Owns, page) }) {
				pages = append(pages, name)
			}
		}
	}
	if len(pages) == 0 {
		return nil
	}
	was := map[string]bool{}
	if s.CheckTypes != nil {
		was = failingPages(s.CheckTypes(now))
	}
	for _, name := range pages {
		delete(now, name)
	}
	if s.CheckTypes != nil {
		for _, f := range s.CheckTypes(now) {
			if !was[f.Page] {
				return fmt.Errorf("%s needs a page that would go, so nothing was changed. Take that one away first", s.called(f.Page))
			}
		}
	}
	_, _, err = site.SaveDraftOver(s.Store, now, madeRoom, p.Name, read)
	return err
}

// makeRoomForForms takes away the forms somebody made by hand that have the
// names of the ones to come. They are written down with the web app they are of
// (AsItWas), and are there again with it: a form called Contact kept every
// beginning with a form from being made, and nobody could give it another name.
func (s *Server) makeRoomForForms(names []string) error {
	if len(names) == 0 {
		return nil
	}
	set, err := s.Forms.Load()
	if err != nil {
		return err
	}
	set.Forms = slices.DeleteFunc(slices.Clone(set.Forms), func(f form.Form) bool { return slices.Contains(names, f.Name) })
	return s.Forms.Save(set)
}

// called is a page as the person knows it: by the title they gave it, and by
// its address where it has none. An address has Latin letters only, and
// somebody who called a page "खुल्ने समय" read "Page 6" on every list but one.
func (s *Server) called(name string) string {
	if s.Desk != nil && name != "index" {
		if t := s.titlesNow()[name]; t != "" {
			return t
		}
	}
	return wordsOf(name)
}

// titlesNow are the titles of every page there is, by its address: of the
// draft, and for one that is taken away, of what is published.
func (s *Server) titlesNow() map[string]string {
	at := [2]string{s.Store.GetRef(site.RefLive), s.Store.GetRef(site.RefDraft)}
	d := s.Desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.titles != nil && d.titlesAt == at {
		return d.titles
	}
	d.titles, d.titlesAt = map[string]string{}, at
	for _, commit := range at {
		if commit == "" {
			continue
		}
		pages, err := site.PagesAt(s.Store, commit)
		if err != nil {
			continue
		}
		for name, body := range pages {
			if t := titleOf(body); t != "" {
				d.titles[name] = t
			}
		}
	}
	return d.titles
}

// titleOf is a page's title, when it is one somebody wrote.
func titleOf(body any) string {
	fields, _ := body.(map[string]any)
	t, _ := fields["title"].(string)
	if t = strings.Join(strings.Fields(t), " "); strings.Contains(t, "[[") {
		return ""
	}
	return plaintext.Clip(t, 80, "…")
}

// wordsOf is an address as somebody would say it: "opening-hours" is Opening
// hours, and "index" the first page.
func wordsOf(name string) string {
	if name == "index" {
		return "The first page"
	}
	said := strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ", "/", ", ").Replace(name))
	first, size := utf8.DecodeRuneInString(said)
	if size == 0 {
		return name
	}
	return string(unicode.ToUpper(first)) + said[size:]
}

// lookWaits is whether the look was changed and is not published.
func (s *Server) lookWaits() bool {
	return s.DesignSet != nil && s.DesignSet.Waits != nil && s.Store.GetRef(site.RefLive) != "" && s.DesignSet.Waits()
}

// buildNextFor is what is made, and what is left to do with it.
func (s *Server) buildNextFor(p principal) buildNext {
	draft, live := s.Store.GetRef(site.RefDraft), s.Store.GetRef(site.RefLive)
	n := buildNext{Name: "Your web app", Live: live != "", Site: s.siteAddress()}
	if s.Settings != nil && s.Settings.Load != nil {
		if cfg, err := s.Settings.Load(); err == nil {
			n.Name = cmp.Or(cfg.Raw("site.name"), n.Name)
		}
	}
	n.Draft, n.Shown = s.firstPage()
	at := draft
	if at == "" {
		at = live
	}
	if pages, err := site.PageIDsAt(s.Store, at); err == nil {
		n.Pages = len(pages)
	}
	if draft != "" && draft != live {
		changes, _ := s.changesTo(p, draft)
		n.Changed = len(changes)
	}
	if n.Changed == 0 && s.lookWaits() {
		n.Changed = 1
	}
	if blanks, err := s.blanksFor(p); err == nil {
		n.Blanks = len(blanks)
	}
	return n
}

// windowsOwn are names that Windows keeps for itself: no file can be called
// that, whatever it ends in, and each page is a file when it is taken out.
var windowsOwn = lazyre.New(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

// addressFor is the address of a new page with this title, and "" for a title
// that has no spelling in Latin letters. One that no page can have gets a
// word more: a page called Offline was made, and then nothing at all could be
// published, because the site answers there itself.
func addressFor(title string) string {
	name := sheet.Slug(title)
	if name == "" {
		return ""
	}
	if addressTaken(name) {
		name += "-page"
	}
	return name
}

// addressTaken is whether no page can have this address.
func addressTaken(name string) bool {
	return public.OwnAddress(name, false, false, false) != "" || windowsOwn.MatchString(name) ||
		store.CheckPath(name) != nil || !store.ValidPageName(name)
}

// deskNewPage makes a page by what it is called, puts it in the menu and
// opens it. The team's screen asks for an address and opens an empty editor on
// it; the address here is made from the name, and is a plain one where the
// name has no Latin letter to make it of.
func (s *Server) deskNewPage(w http.ResponseWriter, r *http.Request, p principal) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	no := func(e string) { http.Redirect(w, r, "/?e="+url.QueryEscape(e), http.StatusSeeOther) }
	title := strings.TrimSpace(plaintext.Clean(r.PostFormValue("title")))
	if title == "" || len([]rune(title)) > 80 {
		no("Give the page a name, of at most 80 letters.")
		return
	}
	read := s.Store.GetRef(site.RefDraft)
	if read == "" {
		read = s.Store.GetRef(site.RefLive)
	}
	pages := map[string]any{}
	if read != "" {
		var err error
		if pages, err = site.PagesAt(s.Store, read); err != nil {
			no("Your pages could not be read: " + err.Error())
			return
		}
	}
	// By its name and not by its address, which two names may share and which
	// a name without a Latin letter has none of.
	for at, body := range pages {
		if at != "index" && strings.EqualFold(titleOf(body), strings.Join(strings.Fields(title), " ")) {
			no("There is a page called " + title + " already. Give this one another name, or change that one.")
			return
		}
	}
	name := addressFor(title)
	if name == "" {
		for n := len(pages) + 1; name == "" || pages[name] != nil; n++ {
			name = "page-" + strconv.Itoa(n)
		}
	}
	if pages[name] != nil {
		no("There is a page called " + s.called(name) + " already. Give this one another name, or change that one.")
		return
	}
	if store.CheckPath(name) != nil || !store.ValidPageName(name) {
		no("That name cannot be used for a page. Give it a shorter one.")
		return
	}
	pages[name] = map[string]any{"title": title, "hero": map[string]any{"title": title},
		"sections": []any{map[string]any{"prose": map[string]any{"paragraphs": []any{section.Mark(pageAsks(title))}}}}}
	if s.CheckTypes != nil {
		for _, f := range s.CheckTypes(map[string]any{name: pages[name]}) {
			for _, problem := range f.Problems {
				no("The page could not be saved: " + problem.String())
				return
			}
		}
	}
	now, _, err := site.SaveDraftOver(s.Store, pages, "add the page "+name, p.Name, read)
	if err != nil {
		no("The page could not be saved: " + err.Error())
		return
	}
	s.byHand(p, read, now)
	s.audit("content.save", pageResource(name), map[string]string{"by": p.Name, "commit": shortHash(now), "message": "add the page"})
	if r.PostFormValue("menu") == "1" {
		if err := s.inMenu(p, name, title, pages); err != nil {
			no("The page is made. " + plainOr(err, "It could not be put in the menu. Put it in yourself, under Links at the top."))
			return
		}
	}
	http.Redirect(w, r, "/change?page="+url.QueryEscape(name), http.StatusSeeOther)
}

// menuTries is how often a menu that somebody else changed meanwhile is read
// again and changed once more.
const menuTries = 40

// inMenu puts a page at the end of the menu at the top. A menu changed in
// another window in the same moment is no reason not to: the page was made,
// and was missing from the menu.
func (s *Server) inMenu(p principal, name, label string, pages map[string]any) error {
	if s.Structure == nil || s.Structure.Menus == nil || s.Structure.SaveMenus == nil {
		return errors.New("there is no menu here")
	}
	var err error
	for try := range menuTries {
		if err = s.inMenuOnce(p, name, label, pages); !errors.Is(err, atomicfile.ErrChanged) {
			return err
		}
		time.Sleep(time.Duration(try) * time.Millisecond)
	}
	return err
}

func (s *Server) inMenuOnce(p principal, name, label string, pages map[string]any) error {
	set, err := s.Structure.Menus()
	if err != nil {
		return err
	}
	// Read after the menu: what is in it may be a page that was made since.
	if now := site.PagesOf(s.Store, site.RefDraft); now != nil {
		pages = now
	}
	const top = "main"
	m, ok := set.Get(top)
	if !ok {
		if err := set.Add(menu.Menu{Name: top, Label: "Main"}); err != nil {
			return err
		}
		m, _ = set.Get(top)
	}
	order := 0
	for _, it := range m.Items {
		order = max(order, it.Order+1)
	}
	// A line that leads nowhere already is told of when it is published, and
	// keeps no other page out.
	broken := m.Validate(pages) != nil
	m.Items = append(m.Items, menu.Item{ID: nextID(m), Label: label, Kind: menu.Page, Target: name, Order: order})
	if err := m.Validate(pages); err != nil && !broken {
		return err
	}
	if err := s.Structure.SaveMenus(set); err != nil {
		return err
	}
	s.auditPub(p, "menu.save", "/", map[string]string{"menu": top, "item": label})
	return nil
}

// outOfMenus takes pages that are going out of the menus, for one person: a
// team is told which menus lead to them, and here the answer was always to go
// and take them out by hand first. Nothing is taken out for a page that
// something else still needs, which is refused next. back puts the menus as
// they were, for a page that did not go after all.
func (s *Server) outOfMenus(p principal, names []string, remaining map[string]any) (back func(), err error) {
	back = func() {}
	if s.Desk == nil || s.Structure == nil || s.Structure.Menus == nil || s.Structure.SaveMenus == nil {
		return back, nil
	}
	var types *schema.Store
	if s.Types != nil && s.Types.Load != nil {
		types, _ = s.Types.Load()
	}
	going := map[string]bool{}
	for _, name := range names {
		if len(site.PointingAt(name, remaining, nil, types)) > 0 {
			return back, nil
		}
		going[name] = true
	}
	set, err := s.Structure.Menus()
	if err != nil {
		return back, err
	}
	changed := false
	was := slices.Clone(set.Menus)
	for i := range set.Menus {
		m := &set.Menus[i]
		m.Items = slices.Clone(m.Items)
		out := map[string]bool{}
		for _, it := range m.Items {
			out[it.ID] = it.Kind == menu.Page && going[it.Target]
		}
		m.Items = slices.DeleteFunc(m.Items, func(it menu.Item) bool { changed = changed || out[it.ID]; return out[it.ID] })
		for j := range m.Items {
			if out[m.Items[j].Parent] {
				m.Items[j].Parent = ""
			}
		}
	}
	if !changed {
		return back, nil
	}
	if err := s.Structure.SaveMenus(set); err != nil {
		return back, err
	}
	s.auditPub(p, "menu.save", "/", map[string]string{"without": strings.Join(names, " ")})
	return func() {
		if set, err := s.Structure.Menus(); err == nil {
			set.Menus = was
			_ = s.Structure.SaveMenus(set)
		}
	}, nil
}

// stillUsed is why a page cannot go.
func (s *Server) stillUsed(name string, by []string, team string) string {
	return s.says(team, "“"+s.called(name)+"” is still used by "+strings.Join(by, ", ")+". Take it out there first, so that nobody presses something that leads nowhere.")
}

// Publishing, for one person.
//
// The screen shows what will be public and asks for what only they know. The
// press is their yes to all of it, a model's work included: where a team has a
// second person agree to what a model wrote, there is one person here, and
// they have it in front of them. What a check finds is still asked about, and
// what was approved is still written down, over the exact content.

// deskFills is what a form gives for the blanks when the screen says that an
// empty one is left out.
func deskFills(r *http.Request) map[string]string {
	values := writtenIn(r)
	for what, v := range values {
		values[what] = asWritten(v)
	}
	for i, what := range r.PostForm["what"] {
		if _, given := values[what]; !given && i < maxFill {
			values[what] = ""
		}
	}
	return values
}

// asWritten is what somebody wrote or pasted, as a page can hold it. A letter
// of Word's ends its lines with a sign of its own and a row of a spreadsheet
// has tabs in it, and both were refused for "a control character". Two square
// brackets are how a blank is written, and one says the same.
func asWritten(v string) string {
	v = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u2028", "\n", "\u2029", "\n", "\t", " ").Replace(v)
	for _, b := range []string{"[", "]"} {
		for strings.Contains(v, b+b) {
			v = strings.ReplaceAll(v, b+b, b)
		}
	}
	return strings.TrimSpace(plaintext.Clean(v))
}

// deskApproves writes down the one person's yes to a draft a model wrote some
// of, as the approval publishing asks for. It does nothing for a draft that
// needs none.
func (s *Server) deskApproves(p principal, draft string) error {
	st := s.approvalFor(p, draft)
	if st.Unreadable != "" || !st.Configured || st.Proposed && st.Matches && st.Allowed {
		return nil
	}
	if s.Approvals.Decide == nil || s.Approvals.Save == nil {
		return errors.New("your yes could not be written down, so it was not published; close Quilzo and open it again")
	}
	author, kind, message := p.Name, "human", ""
	if m := machineChange(s, draft); m != nil {
		// The part that needs a yes, by whoever wrote it.
		kind = "ai"
		if c, err := s.Store.GetCommit(m.Commit); err == nil {
			author, _ = collab.WrittenFor(c.Message, c.Author)
			message = c.Message
		}
	}
	prop, err := s.Approvals.Current()
	if err != nil {
		return err
	}
	if prop == nil {
		prop = &collab.Proposal{Content: draft, CreatedAt: time.Now().Unix()}
	} else {
		prop.Rebase(draft, author, time.Now())
	}
	prop.Author, prop.AuthorKind, prop.Message = author, kind, message
	if err := s.Approvals.Save(prop); err != nil {
		return err
	}
	prop, d, alone, err := s.reviewToApprove(p)
	if err != nil {
		return err
	}
	decided, err := s.Approvals.Decide(d, s.approver(p), deskProof(d.Digest()), p.actor())
	if err != nil {
		return err
	}
	return s.keepApproval(p, prop, decided, alone, "")
}

// keepApproval puts an approval that was given on its proposal, and marks the
// pages it covers as read by a person.
func (s *Server) keepApproval(p principal, prop *collab.Proposal, decided *approval.Decided, alone bool, note string) error {
	if err := prop.Approve(p.Name, note, collab.Signature{
		Surface: string(decided.Surface), Evidence: string(decided.Evidence)}, time.Now()); err != nil {
		return errNotTheirs{err}
	}
	if err := s.Approvals.Save(prop); err != nil {
		return err
	}
	marked := s.markReviewed(prop.Content, p.Name)
	// review.approve, as `quilzo review approve` writes it.
	s.auditPub(p, "review.approve", "/", map[string]string{
		"commit": shortHash(prop.Content), "alone": strconv.FormatBool(alone), "surface": string(decided.Surface),
		"reviewed": strconv.Itoa(len(marked))})
	return nil
}

// errNotTheirs is an approval that was not this person's to give.
type errNotTheirs struct{ error }

// deskVersion is a version that was published, for one person to go back to.
type deskVersion struct {
	ID, When, Message string
	Live, WasLive     bool
	// Was is what it is written down as, whole (aswas.go), and OnlyPages that
	// it is not. Yours is the one there is now, when it is not public.
	Was              string
	OnlyPages, Yours bool
	at               time.Time
}

// unreadList is said when what was published cannot be listed.
const unreadList = "The list of what you published could not be read. Close Quilzo and open it again: what is broken is mended then, where it can be."

// deskHistory lists what was published, the newest first. The team's history
// lists every save, and the last thirty of those can be one afternoon's: what
// was public before that afternoon was not in it to go back to.
func (s *Server) deskHistory(w http.ResponseWriter, r *http.Request, p principal, live string) {
	pubs, err := site.Publications(s.Store)
	data := map[string]any{"Nav": "history", "Title": "Go back", "Principal": p, "CanRollback": true, "AnyLive": len(pubs) > 0,
		"Message": r.URL.Query().Get("m")}
	if e := r.URL.Query().Get("e"); e != "" {
		data["Error"] = e
	}
	if err != nil {
		data["Error"] = plainOr(err, unreadList)
	}
	// When each became public, and not when it was last worked on: somebody
	// who publishes on Friday what they wrote on Monday looks for Friday.
	since := map[string]time.Time{}
	if log, err := s.Store.RefLog(site.RefLive); err == nil {
		for _, e := range log {
			if _, before := since[e.Commit]; !before && !e.At.IsZero() {
				since[e.Commit] = e.At
			}
		}
	}
	var all []deskVersion
	if s.AsItWas != nil {
		if all, err = s.wholeVersions(pubs, since, live); err != nil {
			data["Error"] = plainOr(err, unreadList)
		}
		data["Whole"] = true
		data["Apart"] = len(all) > 0 && !slices.ContainsFunc(all, func(v deskVersion) bool { return v.Live || v.Yours })
	}
	if all == nil {
		for _, id := range slices.Backward(pubs) {
			all = append(all, deskVersion{ID: id, at: since[id], Live: id == live, WasLive: true})
		}
	}
	pg := paginate(r, len(all), PageSize)
	data["Paging"] = pg
	var list []deskVersion
	start, end := pg.slice(len(all))
	for _, v := range all[start:end] {
		c, err := s.Store.GetCommit(v.ID)
		if err != nil {
			continue
		}
		if v.at.IsZero() {
			v.at = time.Unix(c.At, 0)
		}
		v.When = v.at.Local().Format("2 January 2006, 15:04")
		if pages, err := site.PageIDsAt(s.Store, v.ID); err == nil {
			n := strconv.Itoa(len(pages)) + " page" + plural(len(pages))
			if v.Message != "" {
				n = v.Message + ", " + n
			}
			v.Message = n
		}
		list = append(list, v)
	}
	data["Entries"] = list
	s.render(w, r, "history.html", data)
}
