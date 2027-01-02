// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/pricelist"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// The card, for one person.
//
// A shop's door says what it is called, what it sells, when it is open and how
// to reach it. Somebody who makes a web app was asked for these a second and a
// third time, on each page that says one, among questions about sentences. Here
// they are on one screen, the page beside it fills in while they write, and
// every page shows them from there: the details are internal/business, which
// nothing else may say again, what is sold are records (deskgoods.go), and what
// work costs is the list on the page that has it (internal/pricelist).
//
// A card asks only what the web app shows. One for somebody's paintings has no
// opening hours and no prices on it.

// cardAt is where it is: the address of the same facts on a server, so that a
// part of a page that shows them leads here.
const cardAt = "/found"

// The words of the pages that ask for what stands on the card, by what it is
// there. A web app that was written by an assistant, or brought in, has them
// on its pages.
var cardAsks = map[string][]string{
	"phone": {"your phone number, with the country's code", "your phone number"},
	"email": {"an email address people can reach you at", "your email address"},
	"owner": {"the name of the person or organisation that runs this site"},
	"where": {"your address"},
	"hours": {asksHours},
}

// cardLater are the questions nobody has to answer on the first day, each with
// why somebody wants to know.
var cardLater = []struct{ part, label, why string }{
	{"step-free access", "Getting in without steps", "Somebody in a wheelchair or with a pram looks for this before they come. Say how many steps there are, or that there are none."},
	{"your data protection authority", "Where people can complain about their data", "In the European Union, in the United Kingdom and in Switzerland the law asks for it. Write the name of the office in your country, such as the ICO in the United Kingdom. Elsewhere leave it empty."},
}

// cardLast is one of them that is still open.
type cardLast struct{ What, Label, Why string }

// cardDays is one day or several that are not as the week says.
type cardDays struct {
	From string `json:"from"`
	To   string `json:"to"`
	Then string `json:"then"`
}

// cardHas is what the web app shows, which is what the card asks for.
type cardHas struct {
	// Sells is a shop, and Does a list of prices that is words on a page.
	Sells, Does, Hours, Reach, Owner, Goes bool
	// On is the page beside each.
	On map[string]string
}

// cardNow is the card as it stands.
type cardNow struct {
	Name string
	Is   map[string]string
	Has  cardHas
	Does pricelist.List
	// Words is whether what stands in Does are things that could be sold one by
	// one, each with a page of its own.
	Words bool
	// Shop is what is sold from and Goods what is in it, in Money where a
	// price does not say, "" where nobody knows it yet.
	Shop  ShopKept
	Goods []goods.Product
	Money string
	Days  []foundDay
	// Alike is whether the days from Monday to Friday are, and Weekdays is how.
	Alike    bool
	Weekdays string
	Special  []cardDays
	Last     []cardLast
	// Still are pages that say something else than the card, in words of theirs.
	Still []cardStill
	Undo  string
}

// cardStill is a page that says what the card said before.
type cardStill struct{ Page, What string }

// cardStep is one thing done on the card, to be taken back.
type cardStep struct {
	called string
	// was are the details before, with every one of them named, and set whether
	// there were any.
	was map[string]string
	set bool
	// name is what the web app was called, and from and to the pages before
	// and after: the same where none changed.
	name, from, to string
	// goods is where the things for sale are, and maker and made who makes
	// them, before and after.
	goods, maker, made string
}

// cardStepsMost is how many can be taken back.
const cardStepsMost = 30

// showsOnCard is what the pages show of what stands on a card.
func showsOnCard(pages map[string]any) cardHas {
	has := cardHas{On: map[string]string{"name": "index"}}
	on := func(what, page string, mark *bool) {
		if !*mark {
			*mark, has.On[what] = true, page
		}
	}
	names := slices.Sorted(maps.Keys(pages))
	// The page that is there for it, before one that says it among others.
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(len(partsIn(pages[a])), len(partsIn(pages[b]))) })
	for _, name := range names {
		for _, show := range cardParts(pages[name]) {
			switch show {
			case business.OnlyHours:
				on("hours", name, &has.Hours)
			case business.OnlyOwner:
				on("owner", name, &has.Owner)
			case business.OnlyReach:
				on("reach", name, &has.Reach)
			}
		}
		for _, b := range section.Unfilled(pages[name]) {
			switch what := b.What; {
			case slices.Contains(cardAsks["phone"], what), slices.Contains(cardAsks["email"], what), slices.Contains(cardAsks["where"], what):
				on("reach", name, &has.Reach)
			case slices.Contains(cardAsks["owner"], what):
				on("owner", name, &has.Owner)
			case what == asksHours, slices.ContainsFunc(hourRows, func(r struct{ asks, days string }) bool { return r.asks == what }):
				on("hours", name, &has.Hours)
			}
		}
	}
	for _, name := range names {
		if slices.Contains(cardParts(pages[name]), "") {
			on("reach", name, &has.Reach)
			on("hours", name, &has.Hours)
		}
	}
	if l, ok := pricelist.Find(pages); ok {
		has.Does, has.On["does"] = true, l.Page
	}
	// Somebody who goes to their customers has a list of what they do, and no
	// page on where to find them.
	_, visit := pages["visit"]
	_, services := pages["services"]
	has.Goes = services && !visit
	if has.Goes && has.On["reach"] != "" {
		has.On["where"] = has.On["reach"]
	}
	return has
}

// cardParts is what the parts of a page that show the card show of it.
func cardParts(page any) []string {
	var out []string
	for _, part := range partsIn(page) {
		if b, _ := part["business"].(map[string]any); b != nil {
			show, _ := b["show"].(string)
			out = append(out, show)
		}
	}
	return out
}

func partsIn(page any) []map[string]any {
	m, _ := page.(map[string]any)
	list, _ := m[section.Field].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		if part, _ := p.(map[string]any); part != nil {
			out = append(out, part)
		}
	}
	return out
}

// cardOf is the card as it stands on some pages.
func (s *Server) cardOf(pages map[string]any) (cardNow, error) {
	if s.Found == nil || s.Found.Look == nil {
		return cardNow{}, errors.New("the card cannot be read here")
	}
	found, err := s.Found.Look()
	if err != nil {
		return cardNow{}, err
	}
	if found.Broken != "" {
		return cardNow{}, fmt.Errorf("what stands on your card cannot be read: %s", found.Broken)
	}
	now := cardNow{Is: found.Texts, Has: showsOnCard(pages), Name: cmp.Or(s.siteName(), found.Site)}
	if now.Is == nil {
		now.Is = map[string]string{}
	}
	now.Does, _ = pricelist.Find(pages)
	_, now.Words = wordsForGoods(pages)
	if now.Shop, now.Goods, err = s.shopNow(); err != nil {
		return cardNow{}, fmt.Errorf("what you sell cannot be read: %w", err)
	}
	now.Money = cmp.Or(goods.Money(now.Goods), now.Shop.Home)
	if now.Shop.Listing != "" {
		all, _ := goodsShow(pages, now.Shop.Listing)
		now.Has.Sells = all != "" || len(now.Goods) > 0
		now.Has.On["sells"] = cmp.Or(all, "index")
	}
	if now.Words && now.Has.Sells {
		// A shop has one list of what it sells. These are words on a page.
		now.Words = false
	}
	now.Days = daysTyped(now.Is)
	now.Weekdays, now.Alike = now.Days[0].Hours, true
	for _, d := range now.Days[:5] {
		now.Alike = now.Alike && d.Hours == now.Days[0].Hours
	}
	if now.Is["hours"] != "" {
		for i := range now.Days {
			now.Days[i].Hours = cmp.Or(now.Days[i].Hours, "closed")
		}
		now.Weekdays = now.Days[0].Hours
	}
	for _, line := range strings.Split(now.Is["special"], "\n") {
		if when, then, ok := strings.Cut(line, ": "); ok {
			from, to, _ := strings.Cut(when, " to ")
			if then == "closed" {
				then = ""
			}
			now.Special = append(now.Special, cardDays{from, to, then})
		}
	}
	for _, l := range cardLater {
		if what := asksStill(pages, l.part); what != "" {
			now.Last = append(now.Last, cardLast{what, l.label, l.why})
		}
	}
	s.Desk.mu.Lock()
	if n := len(s.Desk.cardSteps); n > 0 {
		now.Undo = s.Desk.cardSteps[n-1].called
	}
	s.Desk.mu.Unlock()
	return now, nil
}

// asksStill is the question on some pages that begins like this, "" when nobody
// is asked it.
func asksStill(pages map[string]any, begins string) string {
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, b := range section.Unfilled(pages[name]) {
			if strings.HasPrefix(b.What, begins) {
				return b.What
			}
		}
	}
	return ""
}

// showCard draws it.
func (s *Server) showCard(w http.ResponseWriter, r *http.Request, p principal, problem string) {
	_, pages, _, err := s.draftFor(p)
	if err == nil && len(pages) == 0 {
		s.render(w, r, "message.html", map[string]any{"Title": "Your card", "Nav": "found", "Principal": p,
			"Heading": "There is no web app yet", "Body": "Make one first. Then its card is here, to fill in."})
		return
	}
	var now cardNow
	if err == nil {
		now, err = s.cardOf(pages)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	lines := now.Does.Lines
	if len(lines) == 0 {
		lines = []pricelist.Line{{At: -1}}
	}
	q := r.URL.Query()
	_, each := goodsShow(pages, now.Shop.Listing)
	s.render(w, r, "deskcard.html", map[string]any{"Title": "Your card", "Nav": "found", "Principal": p, "Error": problem, "Message": q.Get("m"),
		"Now": now, "Lines": lines, "Countries": business.Countries(), "Script": "/card.js", "Online": s.sentByItself(), "New": q.Get("new") == "1",
		"Blank": pricelist.Line{At: -1}, "NoDay": cardDays{}, "Goods": s.goodsLines(now), "NoGood": goodsLine{Key: "KEY"}, "Opened": q.Get("more"),
		"Sum": goodsSum(now.Goods), "Sign": signOf(now.Money), "Each": each, "CanSell": s.Shop != nil && s.Shop.Open != nil})
}

// cardSaid is what a press on the card comes to.
type cardSaid struct {
	Say string `json:"say,omitempty"`
	// Error is why it could not be written down, and Field the box it is about.
	Error string `json:"error,omitempty"`
	Field string `json:"field,omitempty"`
	// Lines are what a pasted list says, Places where each line that was sent
	// stands now, and Hours each day as it was understood.
	Lines  []pricelist.Line `json:"lines,omitempty"`
	Places []int            `json:"places,omitempty"`
	// Goods is each thing for sale that was sent, as it is kept.
	Goods []goodsKept `json:"goods,omitempty"`
	// Sum is what is still to be said of all of them, Sign the sign of their
	// money, and Sells whether there are any.
	Sum     string            `json:"sum,omitempty"`
	Sign    string            `json:"sign,omitempty"`
	Sells   bool              `json:"sells,omitempty"`
	Hours   map[string]string `json:"hours,omitempty"`
	Undo    string            `json:"undo"`
	Changed bool              `json:"changed"`
}

// wrongBox is a value that cannot be kept, and the box it stands in.
type wrongBox struct {
	field string
	err   error
}

func (w wrongBox) Error() string { return w.err.Error() }
func (w wrongBox) Unwrap() error { return w.err }

func boxed(field string, err error) error {
	if err == nil {
		return nil
	}
	return wrongBox{field, err}
}

// cardDo writes down what was written on the card, or takes the last of it back.
func (s *Server) cardDo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	p, ok := s.postFrom(w, r, auth.ActPublish)
	if !ok {
		return
	}
	asked := r.Header.Get("X-Quilzo-Change") != ""
	var said cardSaid
	var err error
	if r.PostForm.Get("do") == "read" {
		// A list somebody pasted, to be looked at before it is kept.
		writeJSON(w, cardSaid{Lines: pricelist.Read(r.PostForm.Get("text"))})
		return
	}
	switch r.PostForm.Get("do") {
	case "undo":
		said, err = s.cardBack(p)
	case "sell":
		said, err = s.shopOpen(p, false)
	case "take":
		said, err = s.shopOpen(p, true)
	default:
		said, err = s.cardSave(p, r.PostForm)
	}
	if err != nil {
		var box wrongBox
		said = cardSaid{Error: strings.TrimSuffix(sentenceCase(err.Error()), ".") + "."}
		if errors.As(err, &box) {
			said.Field = box.field
		}
	}
	switch {
	case asked && err != nil:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(said)
	case asked:
		writeJSON(w, said)
	case err != nil:
		s.showCard(w, r, p, said.Error)
	default:
		http.Redirect(w, r, cardAt+"?"+url.Values{"m": {cmp.Or(said.Say, "Saved.")}}.Encode(), http.StatusSeeOther)
	}
}

// cardSave writes down the parts of the card that were sent: those that are not
// named stay as they are.
func (s *Server) cardSave(p principal, form url.Values) (cardSaid, error) {
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	base, pages, _, err := s.draftFor(p)
	if err != nil {
		return cardSaid{}, err
	}
	now, err := s.cardOf(pages)
	if err != nil {
		return cardSaid{}, err
	}
	pieces, err := cardPieces(form, now)
	if err != nil {
		return cardSaid{}, err
	}
	var lines []pricelist.Line
	if _, given := form["row-name"]; given {
		lines = cardLines(form)
		if len(lines) > pricelist.Most {
			return cardSaid{}, boxed("row-name", fmt.Errorf("that is more than %d lines", pricelist.Most))
		}
	}
	name, named := "", form.Has("name")
	if named {
		if name, err = cardName(form.Get("name")); err != nil {
			return cardSaid{}, boxed("name", err)
		}
	}
	if c := strings.TrimSpace(form.Get("shop-country")); c != "" && pieces["country"] == "" {
		pieces["country"] = c
	}
	do := cardDoing{p: p, base: base, pages: pages, was: now, pieces: pieces, lines: lines, name: name, answers: map[string]string{}}
	if asked := goodsFrom(form); asked != nil || pieces["country"] != "" && pieces["country"] != now.Is["country"] && len(now.Goods) > 0 {
		if asked == nil {
			asked = &goodsAsked{}
		}
		if asked.used() && !now.Shop.Whole {
			if now.Shop, err = s.Shop.Open(p.actor()); err != nil {
				return cardSaid{}, err
			}
			do.was = now
		}
		if do.goods, err = s.goodsNext(now, asked, pieces["country"]); err != nil {
			return cardSaid{}, err
		}
	}
	if form.Has("maker") && form.Get("maker") != now.Shop.Goods {
		do.maker, do.asked = form.Get("maker"), true
	}
	for i, what := range form["ask"] {
		if i < len(form["answer"]) {
			if says := plaintext.Clean(strings.TrimSpace(form["answer"][i])); says != "" {
				do.answers[what] = says
			}
		}
	}
	said, err := s.cardChange(do)
	if err == nil && lines != nil {
		said.Places = now.Does.Places(lines)
	}
	if err == nil && do.goods != nil {
		said.Goods = s.goodsSaid(do.goods, now)
	}
	return said, err
}

// cardDoing is one change of the card, from the screen, from the publishing one
// or from a sentence somebody wrote (wish.go).
type cardDoing struct {
	p       principal
	base    string
	pages   map[string]any
	was     cardNow
	pieces  map[string]string
	lines   []pricelist.Line // nil leaves the list as it is
	name    string           // "" leaves it
	answers map[string]string
	called  string
	goods   *goodsChange // nil leaves what is sold
	// maker is who makes what is sold, where asked says it was answered.
	maker string
	asked bool
}

// cardChange makes it, everywhere it shows, as one thing that can be taken back
// as one. What is wrong is said before anything is written.
func (s *Server) cardChange(do cardDoing) (cardSaid, error) {
	pieces := map[string]string{}
	for k, v := range do.pieces {
		if do.was.Is[k] != v {
			pieces[k] = v
		}
	}
	if len(pieces) > 0 && do.was.Is["reach"] == "" && pieces["reach"] == "" {
		pieces["reach"] = business.Visit
		pieces["kind"] = business.KindIn(do.was.Name)
	}
	next, err := detailsFrom(do.was.Is, pieces)
	if err != nil {
		return cardSaid{}, err
	}
	named := do.name != "" && do.name != do.was.Name
	pages, err := s.cardPages(do, next, named)
	if err != nil {
		return cardSaid{}, err
	}
	sold := do.goods != nil && len(do.goods.put)+len(do.goods.gone) > 0
	if len(pieces) == 0 && len(pages) == 0 && !named && !sold && !do.asked {
		return s.cardAnswer(do.p, "", false)
	}
	called := cardCalledStep(pieces, do.lines != nil, named, do.answers)
	if sold && do.goods.called != "" {
		called = do.goods.called
	} else if do.asked {
		called = "say who makes them"
	}
	step := cardStep{called: cmp.Or(do.called, called), was: do.was.details(), set: do.was.Is["reach"] != "",
		name: do.was.Name, from: s.Store.GetRef(site.RefDraft), maker: do.was.Shop.Goods, made: do.was.Shop.Goods}
	if len(pages) > 0 {
		at := do.was.Has.On["does"]
		if _, ok := pages[at]; !ok {
			at = slices.Sorted(maps.Keys(pages))[0]
		}
		if _, err := s.saveChange(do.p, at, "", do.base, "fill", rand.Text(), do.pages, pages, changed{At: -1, Page: at, called: step.called}); err != nil {
			return cardSaid{}, err
		}
	}
	if sold {
		step.goods = do.was.Shop.Collection
		if err := s.goodsWrite(do.p, step.goods, do.goods.put, do.goods.gone, step.called); err != nil {
			return cardSaid{}, err
		}
	}
	step.to = s.Store.GetRef(site.RefDraft)
	if do.asked {
		if err := s.Shop.Say(do.maker, do.p.actor()); err != nil {
			return cardSaid{}, boxed("maker", err)
		}
		step.made = do.maker
	}
	if named {
		if err := s.nameSite(do.p, do.name); err != nil {
			return cardSaid{}, err
		}
	}
	if len(pieces) > 0 {
		if err := s.Found.Save(pieces, do.p.actor()); err != nil {
			return cardSaid{}, err
		}
	}
	s.cardDone(step)
	return s.cardAnswer(do.p, "Saved.", true)
}

// cardDone keeps a step, to be taken back.
func (s *Server) cardDone(step cardStep) {
	s.Desk.mu.Lock()
	defer s.Desk.mu.Unlock()
	s.Desk.cardSteps = append(s.Desk.cardSteps, step)
	if n := len(s.Desk.cardSteps); n > cardStepsMost {
		s.Desk.cardSteps = slices.Clone(s.Desk.cardSteps[n-cardStepsMost:])
	}
}

// details are all of them as they stand, those that are not said by name too.
func (now cardNow) details() map[string]string {
	out := map[string]string{}
	for _, f := range business.Fields {
		out[f.Key] = now.Is[f.Key]
	}
	return out
}

// cardAnswer is the card as it stands after a press.
func (s *Server) cardAnswer(p principal, say string, changed bool) (cardSaid, error) {
	_, pages, _, err := s.draftFor(p)
	if err != nil {
		return cardSaid{}, err
	}
	now, err := s.cardOf(pages)
	if err != nil {
		return cardSaid{}, err
	}
	out := cardSaid{Say: say, Undo: now.Undo, Hours: map[string]string{}, Changed: changed, Sum: goodsSum(now.Goods), Sign: signOf(now.Money), Sells: len(now.Goods) > 0}
	for _, d := range now.Days {
		out.Hours[d.Key] = d.Hours
	}
	if now.Alike {
		out.Hours["weekdays"] = now.Weekdays
	}
	if still := cardSays(pages, now.Is); len(still) > 0 && changed {
		out.Say += " " + still[0]
	}
	return out, nil
}

// cardSays are sentences on the pages that say another telephone number than
// the card does. Nobody can change a sentence of somebody else's without
// reading it, so they are told where it is.
func cardSays(pages map[string]any, is map[string]string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		section.Texts(pages[name], func(path, text string) {
			if at, ok := strings.CutPrefix(text, "tel:"); ok && is["phone"] != "" && len(section.Unfilled(at)) == 0 && digits(at) != digits(is["phone"]) {
				out = append(out, "The page “"+name+"” still says another telephone number.")
			}
		})
	}
	return slices.Compact(out)
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// detailsFrom are the details with some pieces changed, and which box is wrong
// where they cannot be kept.
func detailsFrom(was, pieces map[string]string) (business.Details, error) {
	start := maps.Clone(was)
	if start == nil {
		start = map[string]string{}
	}
	if start["reach"] == "" {
		start["reach"] = cmp.Or(pieces["reach"], business.Visit)
	}
	now, err := business.Details{}.With(start)
	if err != nil {
		return now, err
	}
	for _, f := range business.Fields {
		v, ok := pieces[f.Key]
		if !ok {
			continue
		}
		if now, err = now.With(map[string]string{f.Key: v}); err != nil {
			return now, boxed(f.Key, err)
		}
	}
	return now, nil
}

// cardPages are the pages that change with the card: the list of what is sold,
// the questions it answers, and what said exactly what the card said before.
func (s *Server) cardPages(do cardDoing, next business.Details, named bool) (map[string]map[string]any, error) {
	now := maps.Clone(do.pages)
	out := map[string]map[string]any{}
	put := func(name string, page map[string]any) { now[name], out[name] = page, page }
	if do.lines != nil {
		for i := range do.lines {
			if at := do.lines[i].Image; at != "" {
				addr, alt, err := s.libraryFile(at, "image")
				if err != nil {
					return nil, boxed("row-image", err)
				}
				do.lines[i].Image, do.lines[i].Alt = addr, cmp.Or(alt, do.lines[i].Alt)
			}
		}
		if l, ok := pricelist.Find(now); ok {
			for name, page := range l.With(now, do.lines) {
				put(name, page)
			}
		}
	}
	answers := map[string]string{}
	maps.Copy(answers, do.answers)
	is := next.Texts()
	for what, v := range map[string]string{"phone": is["phone"], "email": is["email"], "owner": is["owner"], "where": next.Where()} {
		for _, asks := range cardAsks[what] {
			if v != "" {
				answers[asks] = v
			}
		}
	}
	if next.Hours != nil {
		maps.Copy(answers, hoursAnswered(next))
	}
	alike := map[string]string{}
	for _, k := range []string{"phone", "email", "owner"} {
		if was := do.was.Is[k]; was != "" && is[k] != "" && was != is[k] {
			alike[was] = is[k]
		}
	}
	if named {
		alike[do.was.Name] = do.name
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		page, _ := now[name].(map[string]any)
		if page == nil {
			continue
		}
		changed := false
		if len(answers) > 0 && slices.ContainsFunc(section.Unfilled(page), func(b section.Blank) bool { return answers[b.What] != "" }) {
			if filled, n := section.Fill(page, answers); n > 0 {
				page, changed = filled.(map[string]any), true
			}
		}
		for was, says := range alike {
			if other, n := saidElsewhere(page, was, says); n > 0 {
				page, changed = other, true
			}
		}
		if changed {
			put(name, page)
		}
	}
	return out, nil
}

// hoursAnswered is the week in the words of pages that ask for it row by row.
func hoursAnswered(d business.Details) map[string]string {
	w := *d.Hours
	out := map[string]string{"Saturday hours": cmp.Or(d.Said(w[5]), "Closed"), "Sunday hours": cmp.Or(d.Said(w[6]), "Closed")}
	for _, day := range w[1:5] {
		if day != w[0] {
			return nil // three rows cannot say it
		}
	}
	out["weekday hours"] = d.Said(w[0])
	var says []string
	for _, r := range d.Shown("", time.Now())["week"].([]any) {
		m := r.(map[string]any)
		says = append(says, m["days"].(string)+": "+m["hours"].(string))
	}
	out[asksHours] = strings.Join(says, ". ") + "."
	return out
}

// cardPieces are the details a form names, and which box is wrong.
func cardPieces(form url.Values, now cardNow) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range []string{"owner", "phone", "email", "street", "town", "region", "postcode", "country", "area", "reach", "map", "links"} {
		if form.Has(k) {
			out[k] = strings.TrimSpace(strings.ReplaceAll(form.Get(k), "\r\n", "\n"))
		}
	}
	if form.Has("day-sat") || form.Has("weekdays") {
		week, err := cardWeek(form)
		if err != nil {
			return nil, err
		}
		out["hours"] = week
	}
	if from, given := form["from"]; given {
		var lines []string
		for i, f := range from {
			at := func(key string) string {
				if list := form[key]; i < len(list) {
					return strings.TrimSpace(list[i])
				}
				return ""
			}
			if f = strings.TrimSpace(f); f == "" {
				if at("to") != "" {
					return nil, boxed("from", errors.New("say the first day too"))
				}
				continue
			}
			line := f
			if to := at("to"); to != "" && to != f {
				line += " to " + to
			}
			then := cmp.Or(at("then"), "closed")
			if _, err := business.Hours(then); err != nil {
				return nil, boxed("then", err)
			}
			lines = append(lines, line+": "+then)
		}
		out["special"] = strings.Join(lines, "\n")
		if _, err := detailsFrom(now.Is, map[string]string{"special": out["special"]}); err != nil {
			return nil, boxed("from", err)
		}
	}
	return out, nil
}

// cardWeek is the week as the boxes have it: one for Monday to Friday, or five.
func cardWeek(form url.Values) (string, error) {
	var out []string
	said := false
	for i, d := range daysTyped(nil) {
		key := "day-" + d.Key
		if i < 5 && !form.Has(key) {
			key = "weekdays"
		}
		typed := strings.TrimSpace(form.Get(key))
		said = said || typed != ""
		h, err := business.Hours(typed)
		if err != nil {
			return "", boxed(key, err)
		}
		if h != "" {
			out = append(out, d.Label+": "+h)
		}
	}
	if !said {
		return "", nil
	}
	return strings.Join(out, "\n"), nil
}

func cardLines(form url.Values) []pricelist.Line {
	out := make([]pricelist.Line, 0, len(form["row-name"]))
	at := func(key string, i int) string {
		if list := form[key]; i < len(list) {
			return strings.Join(strings.Fields(plaintext.Clean(list[i])), " ")
		}
		return ""
	}
	for i := range form["row-name"] {
		n := pricelist.Line{At: -1, Name: at("row-name", i), Price: at("row-price", i), Image: at("row-image", i), Alt: at("row-alt", i)}
		if _, err := fmt.Sscan(at("row-at", i), &n.At); err != nil {
			n.At = -1
		}
		out = append(out, n)
	}
	return out
}

// cardName is a name as a page prints it, on one line.
func cardName(typed string) (string, error) {
	name := strings.Join(strings.Fields(plaintext.Clean(typed)), " ")
	if name == "" || len([]rune(name)) > feature.MaxSiteName {
		return "", fmt.Errorf("your web app needs a name, of at most %d letters", feature.MaxSiteName)
	}
	return name, nil
}

// cardCalled is what a detail is called to one person.
func cardCalled(key string) string {
	return cmp.Or(map[string]string{"name": "The name", "owner": "Who runs it", "phone": "The telephone number", "email": "The email address",
		"street": "The street", "town": "The town", "region": "The region", "postcode": "The postcode", "country": "The country", "area": "Where you go",
		"hours": "When you are open", "special": "The days that are different", "map": "The map", "links": "Your other pages"}[key], key)
}

// cardCalledStep is what a change of the card is called on Undo.
func cardCalledStep(pieces map[string]string, lines, named bool, answers map[string]string) string {
	switch {
	case named:
		return "change the name"
	case lines:
		return "change what you sell"
	}
	for _, f := range business.Fields {
		if v, ok := pieces[f.Key]; ok && f.Key != "reach" && f.Key != "kind" {
			if v == "" {
				return "take out " + lowerFirst(cardCalled(f.Key))
			}
			return "change " + lowerFirst(cardCalled(f.Key))
		}
	}
	if len(answers) > 0 {
		return changeWords["fill"]
	}
	return "change your card"
}

// cardBack takes the last thing done on the card back, on the pages too.
func (s *Server) cardBack(p principal) (cardSaid, error) {
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	s.Desk.mu.Lock()
	n := len(s.Desk.cardSteps)
	if n == 0 {
		s.Desk.mu.Unlock()
		return cardSaid{}, errors.New("there is nothing on your card to take back")
	}
	step := s.Desk.cardSteps[n-1]
	s.Desk.mu.Unlock()
	if step.from != step.to {
		if s.Store.GetRef(site.RefDraft) != step.to {
			return cardSaid{}, errors.New("you changed a page since then. Take that back first, under Change it by hand")
		}
		pages, err := site.PagesAt(s.Store, step.from)
		if err != nil {
			return cardSaid{}, err
		}
		if err := s.goodsBack(p, step.goods, step.from, step.to, step.called); err != nil {
			return cardSaid{}, err
		}
		if err := s.cardPagesBack(p, step, pages); err != nil {
			return cardSaid{}, err
		}
	}
	if step.maker != step.made {
		if err := s.Shop.Say(step.maker, p.actor()); err != nil {
			return cardSaid{}, err
		}
	}
	if step.name != s.siteName() && step.name != "" {
		if err := s.nameSite(p, step.name); err != nil {
			return cardSaid{}, err
		}
	}
	var err error
	if step.set {
		err = s.Found.Save(step.was, p.actor())
	} else {
		err = s.Found.Off(p.actor())
	}
	if err != nil {
		return cardSaid{}, err
	}
	s.Desk.mu.Lock()
	s.Desk.cardSteps = s.Desk.cardSteps[:n-1]
	// What came before it was made on the pages as they are again now.
	if to := s.Store.GetRef(site.RefDraft); n > 1 && s.Desk.cardSteps[n-2].to == step.from {
		s.Desk.cardSteps[n-2].to = to
	}
	s.Desk.mu.Unlock()
	return s.cardAnswer(p, "Taken back: "+step.called+".", true)
}

// cardPagesBack writes the pages as they were before a step, as a change of its
// own, so that the history has both.
func (s *Server) cardPagesBack(p principal, step cardStep, was map[string]any) error {
	// What was sold is back by now, which made a version after the step's.
	read := s.Store.GetRef(site.RefDraft)
	now, err := site.PagesAt(s.Store, read)
	if err != nil {
		return err
	}
	changes := map[string]map[string]any{}
	for name, page := range was {
		if m, _ := page.(map[string]any); m != nil && !reflect.DeepEqual(page, now[name]) {
			changes[name] = m
		}
	}
	if len(changes) > 0 {
		at := slices.Sorted(maps.Keys(changes))[0]
		if _, err := s.saveChange(p, at, "", read, "fill", rand.Text(), now, changes, changed{At: -1, Page: at, called: takenBack + step.called}); err != nil {
			return err
		}
	}
	var added []string
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if _, had := was[name]; !had {
			added = append(added, name)
		}
	}
	if len(added) == 0 {
		return nil
	}
	for name, page := range was {
		if fault := s.newFault(name, now[name], page); fault != "" {
			return errors.New("that cannot be taken back, because the page as it was would be refused now: " + fault)
		}
	}
	back, err := s.outOfMenus(p, added, was)
	if err != nil {
		return err
	}
	read = s.Store.GetRef(site.RefDraft)
	at, _, err := site.SaveDraftOver(s.Store, was, takenBack+step.called, p.Name, read)
	if err != nil {
		back()
		return err
	}
	s.byHand(p, read, at)
	for _, name := range added {
		s.auditPub(p, "content.delete", "/"+name, map[string]string{"by": p.Name, "message": takenBack + step.called})
	}
	return nil
}

// siteName is what the web app is called.
func (s *Server) siteName() string {
	if s.Settings != nil && s.Settings.Load != nil {
		if cfg, err := s.Settings.Load(); err == nil {
			return cfg.Raw("site.name")
		}
	}
	return s.SiteName
}

func (s *Server) nameSite(p principal, name string) error {
	if s.Settings == nil || s.Settings.Load == nil || s.Settings.Save == nil {
		return errors.New("the name cannot be changed here")
	}
	cfg, err := s.Settings.Load()
	if err != nil {
		return err
	}
	before := cfg.Raw("site.name")
	if err := cfg.Set("site.name", name, "", p.Name); err != nil {
		return err
	}
	if err := s.Settings.Save(cfg); err != nil {
		return err
	}
	s.audit("config.set", "/", map[string]string{"setting": "site.name", "from": before, "to": name, "by": p.Name})
	return nil
}
