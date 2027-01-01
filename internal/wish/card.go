// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"strings"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// How to reach it, where it is and what it is called, in a sentence, and the
// questions that have an answer.

const (
	phoneWord = `(?:(?:tele)?phone|mobile|cell|tel|call)(?: ?(?:number|no|nr))?`
	mailWord  = `(?:e-?mail|mail)(?: ?address)?`
	isNow     = `(?:(?: has| is)? ?(?:changed|now)? ?(?:to|is|:|=|should be|will be|has to be)(?: now)?)`
	dialled   = `(?P<phone>[+(]?\d[\d ()/.-]{4,}\d)`
	written   = `(?P<mail>[^\s@:,]+@[^\s@]+\.[a-z]{2,})`
)

var (
	rePhone = []*lazyre.Regexp{
		lazyre.New(`^` + the + `(?:new )?(?:` + phoneWord + `|number)` + isNow + `? ` + dialled + `$`),
		lazyre.New(`^(?:change|set|update|put|write|add|correct) ` + the + `(?:new )?(?:` + phoneWord + `|number)(?: (?:to|:|is|in))? ` + dialled + `$`),
		lazyre.New(`^(?:(?:you|people|customers) can )?(?:call|ring|phone|reach|telephone) (?:us|me) (?:on|at|under|by)(?: :)? ` + dialled + `$`),
		lazyre.New(`^(?:we|i) have a new ` + phoneWord + `(?: (?:number))?(?: :)? ` + dialled + `$`),
	}
	reMail = []*lazyre.Regexp{
		lazyre.New(`^` + the + `(?:new )?` + mailWord + isNow + `? ` + written + `$`),
		lazyre.New(`^(?:change|set|update|put|write|add|correct) ` + the + `(?:new )?` + mailWord + `(?: (?:to|:|is|in))? ` + written + `$`),
		lazyre.New(`^(?:(?:you|people|customers) can )?(?:write|mail|email|reach)(?: to)? (?:us|me) (?:on|at|under|to)(?: :)? ` + written + `$`),
	}
	reNoReach = lazyre.New(`^(?:take away|take out|remove|delete) ` + the + `(?:(?P<phone>` + phoneWord + `)|(?P<mail>` + mailWord + `))$`)
	reWhere   = []*lazyre.Regexp{
		lazyre.New(`^` + the + `(?:new )?address` + isNow + ` (?P<at>.+)$`),
		lazyre.New(`^(?:we|i|the shop|the bakery)(?: (?:have|are|'ve))? (?:moved|moving|move)(?: now)? to (?P<at>.+)$`),
		lazyre.New(`^(?:change|set|update|correct) ` + the + `address (?:to|:) (?P<at>.+)$`),
		lazyre.New(`^(?:we are|find us|you find us)(?: now)? at (?P<at>.+)$`),
	}
	reCalled = []*lazyre.Regexp{
		lazyre.New(`^(?:change|set) ` + the + `name(?: of ` + the + `(?:` + wholeOf + `|shop|bakery|business|company))? (?:to|:) (?P<name>.+)$`),
		lazyre.New(`^(?:our|my|the)(?: new)? (?:name|shop name|business name)(?: of ` + the + `(?:` + wholeOf + `|shop|bakery|business|company))?(?: is(?: now)?| should be| :|) (?P<name>.+)$`),
		lazyre.New(`^(?:we are|it is|the shop is|the bakery is)(?: now)? called(?: now)? (?P<name>.+)$`),
		lazyre.New(`^(?:rename|call) (?:it|` + the + `(?:` + wholeOf + `|shop|bakery|business|company))(?: to)?(?: :)? (?P<name>.+)$`),
	}
	rePostcode = lazyre.New(`(?i)^(?:(?P<before>[A-Z]{1,2}\d[A-Z\d]? ?\d[A-Z]{2}|\d{4,6}|\d{4} ?[A-Z]{2}|\d{2}-\d{3}|\d{3} \d{2}) (?P<town>\p{L}[\p{L} .'-]*)|(?P<town2>\p{L}[\p{L} .'-]*?) (?P<after>[A-Z]{1,2}\d[A-Z\d]? ?\d[A-Z]{2}|\d{4,6}|\d{4} ?[A-Z]{2}|\d{2}-\d{3}|\d{3} \d{2}))$`)
	reTown     = lazyre.New(`^\p{L}[\p{L} .'-]*$`)
	reStreet   = lazyre.New(`\d`)
)

func toReach(label string) Place { return Place{Label: label, On: OnReach} }

// reach is the telephone, the email address and where it is.
func reach(s Site, t text) Reply {
	if m, ok := t.first(true, rePhone...); ok && digits(m["phone"].low) >= 6 {
		return s.piece("phone", "Telephone", m["phone"].own)
	}
	if m, ok := t.first(true, reMail...); ok {
		at, err := mailaddr.Parse(m["mail"].own)
		if err != nil {
			return look("That is no email address that works. Write it on your card.", toReach("Email"))
		}
		return s.piece("email", "Email", at)
	}
	if m, ok := t.match(reNoReach, false); ok {
		if m["phone"].low != "" {
			return s.piece("phone", "Telephone", "")
		}
		return s.piece("email", "Email", "")
	}
	m, ok := t.first(true, reWhere...)
	if !ok {
		return Reply{}
	}
	return s.moves(strings.Trim(m["at"].own, " .,"))
}

func digits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// piece is one piece of the card that becomes another.
func (s Site) piece(key, label, now string) Reply {
	if !s.Reach {
		return look("Your pages do not say how to reach you.", Place{Label: "Change the pages", On: OnPage, Page: "index"})
	}
	was := s.Card[key]
	if was == now {
		return Reply{Kind: Answer, Say: "Your card says so already."}
	}
	if now != "" {
		with := map[string]string{"kind": "other", "reach": business.Online, key: now}
		d, err := business.Details{}.With(with)
		if err != nil {
			return look(capital(strings.TrimSuffix(err.Error(), "."))+".", toReach(label))
		}
		now = d.Texts()[key]
	}
	return Reply{Kind: Change, Say: "Change it on your card, and on every page that shows it?", Changes: []Difference{{label, was, now}}, Card: map[string]string{key: now}}
}

// moves is another address. It is read only where it is plain which part is the
// street and which the town.
func (s Site) moves(said string) Reply {
	there := look("Write your address on your card: the street, the town and the postcode each have their own box.", Place{Label: "Where it is", On: OnWhere})
	if r := s.Card["reach"]; !s.Reach || r == business.Come || r == business.Online {
		return there
	}
	parts := strings.Split(said, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	now := map[string]string{"street": parts[0]}
	if !reStreet.MatchString(parts[0]) || len(parts[0]) > 120 || len(parts) > 3 {
		return there
	}
	for _, p := range parts[1:] {
		m := rePostcode.FindStringSubmatch(p)
		switch {
		case m != nil && now["town"] == "":
			at := func(name string) string { return m[rePostcode.SubexpIndex(name)] }
			now["postcode"], now["town"] = at("before")+at("after"), at("town")+at("town2")
		case reTown.MatchString(p) && now["town"] == "":
			now["town"] = p
		case reStreet.MatchString(p) && now["postcode"] == "" && len(p) < 12:
			now["postcode"] = p
		default:
			return there
		}
	}
	r := Reply{Kind: Change, Say: "Change your address?", Card: map[string]string{}}
	for _, k := range []struct{ key, label string }{{"street", "Street"}, {"town", "Town"}, {"postcode", "Postcode"}} {
		v, said := now[k.key]
		if !said && k.key == "postcode" && now["town"] != "" && s.Card["postcode"] != "" {
			said = true // another town has another postcode
		}
		if said && v != s.Card[k.key] {
			r.Card[k.key] = v
			r.Changes = append(r.Changes, Difference{k.label, s.Card[k.key], v})
		}
	}
	if len(r.Changes) == 0 {
		return Reply{Kind: Answer, Say: "Your card says so already."}
	}
	return r
}

// called is another name for the whole of it.
func called(s Site, t text) Reply {
	m, ok := t.first(true, reCalled...)
	if !ok {
		return Reply{}
	}
	name, _ := spoken(m["name"].own)
	if name == "" || len([]rune(name)) > 80 || anyOf(plainly(name), notAName) && !strings.HasPrefix(m["name"].own, "“") {
		return look("Its name is on your card.", Place{Label: "What it is called", On: OnName})
	}
	if name == s.Name {
		return Reply{Kind: Answer, Say: "It is called that already."}
	}
	return Reply{Kind: Change, Say: "Call it “" + name + "” from now on?", Changes: []Difference{{"Its name", s.Name, name}}, Called: name}
}

var (
	reHowMuch = lazyre.New(`^(?:how much (?:is|are|does|do)|what (?:is|are) the prices? (?:of|for)|what (?:does|do|is|are)) ` + the + `(?P<item>.+?)(?: cost| costs| now)?$`)
	reCalls   = lazyre.New(`^(?:what is|what's) (?:our|my|the) (?:name|web ?app called|shop called)$|^what (?:are we|is it) called$`)
)

// answer answers a question from the card and the list, and leads to where a
// thing is done for any other. It never comes to a change.
func (s Site) answer(t text) Reply {
	if m, ok := t.match(reHowMuch, false); ok {
		if l, has := s.list(); has {
			if at := sold(l.Lines, m["item"].low); len(at) == 1 {
				n := l.Lines[at[0]]
				return Reply{Kind: Answer, Say: "“" + n.Name + "” costs " + orNothing(n.Price) + ".", Places: []Place{s.toList("What you sell")}}
			}
		}
	}
	if _, ok := t.match(reCalls, false); ok && s.Name != "" {
		return Reply{Kind: Answer, Say: "It is called “" + s.Name + "”."}
	}
	d, err := business.Details{}.With(s.Card)
	if err == nil && len(s.Card) > 0 {
		if said := d.Asked(strings.NewReplacer(" our ", " your ", " my ", " your ", " we ", " you ").Replace(" "+t.words()+" "), s.Name, s.Now); said != "" {
			return Reply{Kind: Answer, Say: said}
		}
	}
	r := s.nearest(t.said, Reply{Foreign: t.foreign()})
	if len(r.Places) > 0 && !r.Foreign {
		r.Kind, r.Say = Look, "You do that here:"
	}
	return r
}
