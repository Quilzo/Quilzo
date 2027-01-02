// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pricelist"
	"github.com/quilzo/quilzo/internal/section"
)

// The rules about what is sold, about words, pages and looks. Those about days
// and the card are in days.go and card.go.

const (
	the     = `(?:(?:the|our|my|your|a|an) )?`
	numbers = `one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	coins   = `(?:` + pricelist.Coins + `)`
	// amountIs is a price in a sentence.
	amountIs = `(?:(?:` + coins + ` ?)?(?:` + pricelist.Number + `)(?: ?` + coins + `)?(?: (?:each|per \pL+|a (?:piece|slice|cup|loaf|kilo|kg|litre|box|dozen|person|hour)))?|free|(?:` + numbers + `)(?: ` + coins + `)?)`
	price1   = `(?P<price>` + amountIs + `)`
	was1     = `(?:from (?P<was>` + amountIs + `) )?`
	onList   = `(?: (?:on|in|from|off|to) ` + the + `(?:menu|list|price list|pricelist|card|shop|page|prices|menu card))?`
	nowIs    = `(?:(?:now )?(?:costs?|is|are|goes for|go for|sells? for|sell at|should cost|should be|must be|has to be|have to be|must cost|has to cost|will be|will cost|is going to be|is going to cost)(?: now)?(?: only| just)?|now|for|at|=)`
)

var (
	rePrice = []*lazyre.Regexp{
		lazyre.New(`^(?:change|set|make|update|raise|lower|increase|reduce|drop|put|correct|fix) ` + the + `(?:price|cost) (?:of|for) ` + the + `(?P<item>.+?)` + onList + ` ` + was1 + `(?:up |down )?(?:to|at|=) ` + price1 + `$`),
		lazyre.New(`^` + the + `(?:new )?(?:price|cost) (?:of|for) ` + the + `(?P<item>.+?) (?:` + nowIs + `|goes (?:up|down) to|went (?:up|down) to|changes? to|has changed to|changed to|has gone (?:up|down) to|to) ` + price1 + `$`),
		lazyre.New(`^(?:change|set|make|update|raise|lower|increase|reduce|drop|put|correct|fix) ` + the + `(?P<item>.+?)` + onList + ` ` + was1 + `(?:up |down )?(?:to |at |for )?` + price1 + `$`),
		lazyre.New(`^` + the + `(?:new )?price(?: :)? ` + the + `(?P<item>.+?)(?: :| now| is)? ` + price1 + `$`),
		lazyre.New(`^` + the + `(?P<item>.+?)(?:'s)?(?: new)? (?:price|cost)(?: :)? ` + price1 + `$`),
		lazyre.New(`^` + the + `(?P<item>.+?)(?:'s)?(?: new)? (?:price|cost) (?:` + nowIs + `|goes (?:up|down) to|changes to|to) ` + price1 + `$`),
		lazyre.New(`^(?:we|i)(?: have|'ve)?(?: now)? (?:put|raised|lowered|changed|set) ` + the + `(?:price of ` + the + `)?(?P<item>.+?) ` + was1 + `(?:up |down )?to ` + price1 + `$`),
		lazyre.New(`^` + the + `(?P<item>.+?) (?P<was>` + amountIs + `) to ` + price1 + `$`),
		lazyre.New(`^(?:we |i )?(?:now )?(?:charge|ask|want|take) ` + price1 + ` for ` + the + `(?P<item>.+?)(?: now)?$`),
		lazyre.New(`^(?:we |i )?(?:now )?sell ` + the + `(?P<item>.+?) (?:for|at) ` + price1 + `(?: now)?$`),
		lazyre.New(`^` + the + `(?P<item>.+?)` + onList + ` (?:goes|go|went|has gone|is going|are going) (?:up|down) ` + was1 + `to ` + price1 + `$`),
		lazyre.New(`^` + the + `(?P<item>.+?)(?: fee| charge)?` + onList + ` ` + nowIs + ` ` + price1 + `(?: now)?(?: instead of (?P<was>` + amountIs + `))?$`),
		lazyre.New(`^` + the + `(?P<item>.+?) ` + was1 + `to ` + price1 + `$`),
		lazyre.New(`^` + the + `(?P<item>.+?)(?: fee| charge)? ` + price1 + `$`),
	}
	reAdds = []*lazyre.Regexp{
		lazyre.New(`^(?:(?:add|put in|put on|put|include|insert|write)(?: also)? )` + newOne + sort + ` : (?P<item>.+?)` + asks + price1 + onList + `$`),
		lazyre.New(`^(?:add|put in|put on|include|insert)(?: also)? ` + newOne + `(?:` + sort + `(?: (?:it's|its|it is|that is|which is))? (?:called|named) )?(?P<item>.+?)` + onList + asks + price1 + onList + `$`),
		lazyre.New(`^(?:a )?new(?: ` + sort + `)? : (?P<item>.+?)` + asks + price1 + `$`),
		lazyre.New(`^(?:a )?new ` + sort + ` (?:called |named )?(?P<item>.+?)` + asks + price1 + `$`),
		lazyre.New(`^there is a new ` + sort + `(?: (?:,|:|called|named))? (?P<item>.+?)` + asks + price1 + `$`),
		lazyre.New(`^(?:we|i) (?:(?:now|also) )?have (?:a )?new ` + sort + `(?: :| called| named)? (?P<item>.+?)` + asks + price1 + `$`),
		lazyre.New(`^(?:we|i) (?:(?:now|also|now also|also now) )(?:sell|have|offer|make|do|bake) ` + newOne + `(?P<item>.+?)` + asks + price1 + `$`),
	}
	reAddsNoPrice = lazyre.New(`^(?:add|put in|include|insert) ` + newOne + `(?:` + sort + ` : )?(?P<item>.+?)` + onList + `$`)
	reDrops       = []*lazyre.Regexp{
		lazyre.New(`^(?:take away|take out|take off|take down|remove|delete|drop|get rid of|strike|cross out) ` + the + `(?P<item>.+?)` + onList + `$`),
		lazyre.New(`^take ` + the + `(?P<item>.+?) (?:away|out|off|down)` + onList + `$`),
		lazyre.New(`^(?:we|i) (?:do not|don't|not|no longer|will no longer|have stopped|stopped) (?:sell|have|make|offer|do|bake|selling|making|baking) ` + the + `(?P<item>.+?)(?: any ?more| any longer)?$`),
		lazyre.New(`^` + the + `(?P<item>.+?) (?:is|are|goes|comes) off ` + the + `(?:menu|list|price list|card)(?: now)?$`),
		lazyre.New(`^no more (?P<item>.+?)(?: any ?more)?$`),
	}
	rePage = []*lazyre.Regexp{
		lazyre.New(`^(?:(?:make|add|create|start|write|give me|have|need|want|i want|i need|we want|we need|(?:i|we) (?:would|should) like) )?` + the + `(?:another )?(?:(?:new|extra|second|separate) )?(?P<is>page)(?: :)? (?P<by>about|for|called|named|with|on|:) (?P<title>.+)$`),
		lazyre.New(`^(?:(?:make|add|create|start|write|give me|have|need|want|i want|i need|we want|we need|(?:i|we) (?:would|should) like) )` + the + `(?:another )?(?:new )?(?P<is>page) (?P<by>)(?P<title>" .+ ")$`),
	}
	reHeadline = []*lazyre.Regexp{
		lazyre.New(`^(?:change|set|make|write) ` + the + `(?:big )?(?:headline|heading)(?: (?:of|on|at) ` + the + `(?:first|home|front|main) ?page)? (?:to|into|:)(?: say)? (?P<new>.+)$`),
		lazyre.New(`^` + the + `(?:big )?(?:headline|heading)(?: (?:of|on) ` + the + `(?:first|home|front|main) ?page)? (?:should|must|has to) (?:be|say|read)(?: :)? (?P<new>.+)$`),
	}
	reWrites = []*lazyre.Regexp{
		lazyre.New(`^(?:it should say |it must say |write |say |use )(?P<new>.+?) (?:instead of|in place of|rather than|and not|not) (?P<old>.+)$`),
		lazyre.New(`^instead of (?P<old>.+?)(?: ,)? (?:write|say|use|it should say) (?P<new>.+)$`),
		lazyre.New(`^(?:replace|substitute) (?:the words? )?(?P<old>.+?) (?:with|by) (?P<new>.+)$`),
		lazyre.New(`^(?:change|correct|rename|turn|fix) (?:the words? )?(?P<old>.+?) (?:to|into) (?P<new>.+)$`),
		lazyre.New(`^(?P<old>.+?) should (?:be|say|read)(?: :)? (?P<new>.+)$`),
	}
	reColour = []*lazyre.Regexp{
		lazyre.New(`^(?:make|turn|paint|do|have) (?:it|` + the + wholeOf + `|everything|all|all of it)(?: (?:all|in|to|into))? (?:a )?(?P<colour>.+)$`),
		lazyre.New(`^(?:make|have) ` + the + `(?:main )?colou?rs? (?P<colour>.+)$`),
		lazyre.New(`^(?:change|set) ` + the + `(?:main )?colou?rs?(?: of ` + the + wholeOf + `)? to (?P<colour>.+)$`),
		lazyre.New(`^(?:change|turn) ` + the + wholeOf + ` (?:in)?to (?P<colour>.+)$`),
		lazyre.New(`^` + the + `(?:(?:main )?colou?r|` + wholeOf + `) should be (?P<colour>.+)$`),
		lazyre.New(`^(?:i|we) (?:want|would like|like|prefer) (?:it|` + the + wholeOf + `)(?: (?:in|to be))? (?P<colour>.+)$`),
	}
)

const (
	wholeOf = `(?:page|pages|site|website|web site|web ?app|app|whole thing|design|look|home ?page|shop)`
	newOne  = `(?:(?:a|an|the|another|one more|some|our|my) )?(?:new )?`
	// sort is a word for what is sold that is no name of one.
	sort = `(?:cake|cakes|dish|dishes|drink|drinks|product|thing|item|line|service|bread|pastry|article|meal|starter|dessert|main|pizza|soup|job|one)`
	asks = `(?: (?:for|at|:|,|=|costing|costs|that costs|which costs|it costs|and it costs|and costs|price|priced at|cost))* `
)

// notSold are words of things a web app has that nobody sells by it: with one
// of them, a sentence is not about the list.
var notSold = words(`picture pictures photo photos image page pages form forms button buttons map video link links logo text texts word words heading headline title
	colour color colours colors look font letters menu menus telephone phone mobile number email mail address street town postcode hours times opening closing
	booking bookings message messages name price prices list table row column day days monday tuesday wednesday thursday friday saturday sunday
	everything all nothing it this that them these those both half twice double ones cents cent pence percent online internet website site app`)

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

func anyOf(said string, of map[string]bool) bool {
	return slices.ContainsFunc(strings.Fields(said), func(w string) bool { return of[w] })
}

// figures writes one to twelve as a number.
func figures(s string) string {
	for i, w := range strings.Split(numbers, "|") {
		if s == w || strings.HasPrefix(s, w+" ") {
			return itoa(i+1) + s[len(w):]
		}
	}
	return s
}

// --- What is sold ---

// sold is which lines a name in a sentence can be: the one of that name, those
// that have all its words, or one that is a slip of the pen away, and then it
// says that it is not sure.
func sold(lines []pricelist.Line, said string) (at []int, unsure bool) {
	said = plainly(said)
	if said == "" {
		return nil, false
	}
	var whole, part, near []int
	asked := strings.Fields(said)
	for i, n := range lines {
		name := plainly(n.Name)
		if name == "" {
			continue
		}
		has := strings.Fields(name)
		switch {
		case name == said || sameWords(asked, has, false):
			whole = append(whole, i)
		case within(asked, has):
			part = append(part, i)
		case sameWords(asked, has, true) || sameRun(strings.Join(asked, ""), strings.Join(has, "")):
			near = append(near, i)
		}
	}
	switch {
	case len(whole) > 0:
		return whole, false
	case len(part) > 0:
		return part, false
	}
	return near, true
}

// sameRun is whether two names are one but for where the words end: "plumcake",
// and "plum cke", whose second word is too short to be looked at alone.
func sameRun(a, b string) bool {
	if a == b {
		return true
	}
	return min(len(a), len(b)) >= 6 && a[0] == b[0] && sameFigures(a, b) && apart(a, b, 1) <= 1
}

// sameWords is whether two names are one: "buns" for Bun, and with slips "carot
// cake" for Carrot cake.
func sameWords(a, b []string, slips bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameWord(a[i], b[i], slips) {
			return false
		}
	}
	return true
}

func sameWord(a, b string, slips bool) bool {
	if a == b || a+"s" == b || a == b+"s" || a+"es" == b || a == b+"es" {
		return true
	}
	n := min(utf8.RuneCountInString(a), utf8.RuneCountInString(b))
	if !slips || n < 4 || !sameFigures(a, b) || a[0] != b[0] && a[0] != 'c' && a[0] != 'k' {
		return false
	}
	most := 1
	if n >= 7 {
		most = 2
	}
	return apart(a, b, most) <= most
}

// sameFigures is whether two names have the same figures in them: "plum cake 2"
// is no slip of the pen in "plum cake".
func sameFigures(a, b string) bool {
	only := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return r
			}
			return -1
		}, s)
	}
	return only(a) == only(b)
}

// within is whether every word of a is one of b's.
func within(a, b []string) bool {
	return len(a) < len(b) && !slices.ContainsFunc(a, func(w string) bool {
		return !slices.ContainsFunc(b, func(x string) bool { return sameWord(w, x, false) })
	})
}

func (s Site) list() (pricelist.List, bool) { return pricelist.Find(s.Pages) }

func (s Site) toList(label string) Place { return Place{Label: label, On: OnSells} }

// named are the places of several lines a name can be.
func (s Site) named(l pricelist.List, at []int) Reply {
	var names []string
	for _, i := range at {
		if len(names) < 3 {
			names = append(names, "“"+l.Lines[i].Name+"”")
		}
	}
	if len(names) == 1 {
		return look("Do you mean "+names[0]+"? Say its whole name, or change it on your card.", s.toList("What you sell"))
	}
	return look("That can be "+orList(names)+". Say which one, or change it on your card.", s.toList("What you sell"))
}

func price(s Site, t text) Reply {
	l, has := s.list()
	nothing := Reply{}
	for _, re := range rePrice {
		m, ok := t.match(re, false)
		if !ok {
			continue
		}
		at, unsure := sold(l.Lines, m["item"].low)
		if len(at) == 1 && allOf(l.Lines[at[0]].Name, m["item"].low, false) {
			return s.named(l, at)
		}
		if len(at) == 0 {
			// A slip in the name of what is sold is theirs to put right, and a
			// sentence about something else is another rule's.
			if item := plainly(m["item"].low); has && nothing.Kind == Unknown && !anyOf(item, notSold) && len(strings.Fields(item)) <= 4 && costs(re) && !anyOf(item, notAName) {
				nothing = missed("I do not find “"+m["item"].own+"” among what you sell.", s.toList("What you sell"))
				nothing.weak = true
			}
			continue
		}
		if len(at) > 1 {
			return s.named(l, at)
		}
		n := l.Lines[at[0]]
		said := figures(m["price"].low)
		next, ok := like(n.Price, said)
		if was := m["was"].low; ok && was != "" {
			a, one := readAmount(n.Price)
			b, two := readAmount(figures(was))
			ok = one && two && sameNumber(a.number, b.number)
		}
		switch {
		case !ok:
			return look("“"+n.Name+"” says “"+orNothing(n.Price)+"” now. Write its new price on your card.", s.toList("What you sell"))
		case next == n.Price:
			return Reply{Kind: Answer, Say: "“" + n.Name + "” costs " + n.Price + " already."}
		}
		lines := slices.Clone(l.Lines)
		lines[at[0]].Price = next
		return Reply{Kind: Change, Say: meant(unsure, n.Name) + "Change the price of “" + n.Name + "”?", Changes: []Difference{{n.Name, n.Price, next}}, Lines: lines}
	}
	return nothing
}

// notAName are words that no name of something sold begins a sentence with.
var notAName = words(`do not don't dont never if when should would could might maybe was were had think believe guess suppose perhaps than less more about nearly almost
	tomorrow yesterday next last week month year only unless until except by off extra plus minus times`)

// costs is whether a rule says by its words that it is about a price.
func costs(re *lazyre.Regexp) bool {
	return slices.Index(rePrice, re) < len(rePrice)-2
}

func sameNumber(a, b string) bool {
	plain := func(s string) string {
		s = strings.TrimRight(strings.ReplaceAll(s, ",", "."), "-.")
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return s
	}
	return plain(a) == plain(b)
}

// allOf is whether a word is for everything of a sort, where the list has one
// thing that has the word in its name: "the cakes" beside Plum cake, and, where
// something would go, "the cake" too.
func allOf(name, said string, one bool) bool {
	said, name = plainly(said), plainly(name)
	return said != name && reSort.MatchString(said) && (one || strings.HasSuffix(said, "s") && !strings.Contains(name, said))
}

// meant begins the question about a name that was a slip away.
func meant(unsure bool, name string) string {
	if unsure {
		return "I take it that you mean “" + name + "”. "
	}
	return ""
}

func adds(s Site, t text) Reply {
	l, has := s.list()
	m, ok := t.first(true, reAdds...)
	if !ok {
		if m, no := t.match(reAddsNoPrice, true); no && has && !anyOf(plainly(m["item"].low), notSold) && !strings.Contains(m["item"].low, `"`) {
			return look("Say what it costs as well, such as: add "+m["item"].own+" 3.50. Or write it on your card.", s.toList("What you sell"))
		}
		return Reply{}
	}
	if !has {
		return look("Your pages have no list of what you sell yet. Add one on a page first.", Place{Label: "Change the pages", On: OnPage, Page: "index"})
	}
	name := strings.Trim(strings.Join(strings.Fields(m["item"].own), " "), `"“”', `)
	low := plainly(name)
	if low == "" || len(name) > 120 || anyOf(low, notSold) || anyOf(low, notAName) || reLong.MatchString(low) || reTwo.MatchString(low) {
		return Reply{}
	}
	// "Add a cake carrot cake 3.50" begins with the sort of thing it is.
	if first, rest, more := strings.Cut(low, " "); more && reSort.MatchString(first) && strings.Contains(" "+rest+" ", " "+first+" ") {
		_, name, _ = strings.Cut(name, " ")
	}
	if at, _ := sold(l.Lines, name); len(at) == 1 && sameWords(strings.Fields(plainly(name)), strings.Fields(plainly(l.Lines[at[0]].Name)), true) {
		n := l.Lines[at[0]]
		return Reply{Kind: Look, Say: "“" + n.Name + "” is there already, for " + orNothing(n.Price) + ".", Places: []Place{s.toList("What you sell")}}
	}
	beside, capitals, lines := "", true, slices.Clone(l.Lines)
	for _, n := range l.Lines {
		if beside == "" {
			beside = n.Price
		}
		if r, _ := utf8.DecodeRuneInString(n.Name); n.Name != "" && !unicode.IsUpper(r) {
			capitals = false
		}
	}
	costs, ok := like(beside, figures(m["price"].low))
	if !ok {
		costs = m["price"].own
	}
	if capitals {
		name = capital(name)
	}
	// The first line that is still empty is the one it is for.
	at := slices.IndexFunc(lines, func(n pricelist.Line) bool { return n.Name == "" && n.Price == "" })
	if at >= 0 {
		lines[at].Name, lines[at].Price = name, costs
	} else {
		lines = append(lines, pricelist.Line{At: -1, Name: name, Price: costs})
	}
	return Reply{Kind: Change, Say: "Add “" + name + "” to what you sell?", Changes: []Difference{{name, "", costs}}, Lines: lines}
}

var (
	reLong = lazyre.New(`\d{4}`)
	// reTwo is a name that is two things, or the beginning of a sentence.
	reTwo  = lazyre.New(`\d .*\band\b|^(?:it|its|that|thats|which|called|is|and|but|also)\b`)
	reSort = lazyre.New(`^` + sort + `$`)
)

func drops(s Site, t text) Reply {
	l, has := s.list()
	m, ok := t.first(false, reDrops...)
	if !ok {
		return Reply{}
	}
	item := plainly(m["item"].low)
	if at, unsure := sold(l.Lines, item); len(at) > 1 {
		return s.named(l, at)
	} else if len(at) == 1 && allOf(l.Lines[at[0]].Name, item, true) {
		return s.named(l, at)
	} else if len(at) == 1 {
		n := l.Lines[at[0]]
		return Reply{Kind: Change, Say: meant(unsure, n.Name) + "Take “" + n.Name + "” away?", Changes: []Difference{{n.Name, orNothing(n.Price), ""}}, Lines: slices.Delete(slices.Clone(l.Lines), at[0], at[0]+1)}
	}
	if has && !anyOf(item, notSold) && !anyOf(item, notAName) && len(strings.Fields(item)) <= 4 {
		return missed("I do not find “"+m["item"].own+"” among what you sell.", s.toList("What you sell"))
	}
	return Reply{}
}

// --- Words on the pages ---

// notWords are words that name a thing of the web app and not what stands on
// it: "change the picture to a dog" wants a picture.
var notWords = words(`picture pictures photo photos image images page pages form forms button buttons map video link links logo text texts word words heading headline title
	titles colour color colours colors look font fonts letters letter menu menus telephone phone mobile number numbers email mail address hours times opening closing
	booking bookings message messages name price prices list table background language order size position sentence paragraph everything all nothing it this that
	them these those something anything here there monday tuesday wednesday thursday friday saturday sunday today tomorrow`)

// spoken is a text somebody wants written or found, without the quotation marks
// round it, and whether it had them.
func spoken(own string) (string, bool) {
	for _, q := range [][2]string{{"“", "”"}, {`"`, `"`}, {"„", "“"}, {"„", "”"}, {"«", "»"}, {"‘", "’"}, {"'", "'"}} {
		if strings.HasPrefix(own, q[0]) && strings.HasSuffix(own, q[1]) && len(own) > len(q[0])+len(q[1]) {
			return strings.TrimSpace(own[len(q[0]) : len(own)-len(q[1])]), true
		}
	}
	return own, false
}

// stands is one place where words stand.
type stands struct {
	page, path, text string
	from, to         int
}

// where is every place on the pages that has some words, letter for letter but
// for capitals, and as whole words.
func (s Site) where(old string) []stands {
	var out []stands
	low := strings.ToLower(old)
	for _, name := range s.pageNames() {
		section.Texts(s.Pages[name], func(path, text string) {
			if section.IsLook(path) || notRead(path, text) {
				return
			}
			lower := strings.ToLower(text)
			if len(lower) != len(text) {
				return
			}
			for at := 0; ; {
				i := strings.Index(lower[at:], low)
				if i < 0 {
					return
				}
				from, to := at+i, at+i+len(low)
				if whole(text, from, to) && !inBlank(text, from) {
					out = append(out, stands{name, path, text, from, to})
				}
				at = to
			}
		})
	}
	return out
}

// notRead is whether a text is an address or a name of something, which nobody
// reads on the page.
func notRead(path, text string) bool {
	last := path[strings.LastIndexByte(path, '.')+1:]
	switch last {
	case "href", "image", "src", "id", "layout", "type", "kind", "form", "file", "lang", "published", "updated", "date", "start", "end":
		return true
	}
	return strings.HasSuffix(last, "href") || strings.HasPrefix(text, "/") || strings.Contains(text, "://")
}

func whole(text string, from, to int) bool {
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(text[:from])
	after, _ := utf8.DecodeRuneInString(text[to:])
	first, _ := utf8.DecodeRuneInString(text[from:])
	last, _ := utf8.DecodeLastRuneInString(text[:to])
	return !(from > 0 && letter(before) && letter(first)) && !(to < len(text) && letter(after) && letter(last))
}

func inBlank(text string, at int) bool {
	return strings.LastIndex(text[:at], "[[") > strings.LastIndex(text[:at], "]]")
}

var (
	reThe   = lazyre.New(`(?i)^(?:the|our|my|a|an) `)
	reNames = lazyre.New(`^(?:change|correct|rename|replace|call)\b`)
)

// writes replaces words that stand on the pages once.
func writes(s Site, t text) Reply {
	type reading struct {
		old, now string
		at       []stands
	}
	var found []reading
	missed := ""
	for _, re := range reWrites {
		for _, m := range t.cuts(re) {
			old, quoted := spoken(m["old"].own)
			now, said := spoken(m["new"].own)
			if old == "" || now == "" || len(now) > 200 || !quoted && anyOf(plainly(old), notWords) || !said && (anyOf(plainly(now), notWords) || anyOf(plainly(now), notAName)) {
				continue
			}
			if l, ok := s.list(); ok && reNames.MatchString(t.words()) {
				// What is sold is called so in one place, and follows from there.
				is := plainly(reThe.ReplaceAllString(old, ""))
				if at, unsure := sold(l.Lines, is); len(at) == 1 && !unsure && sameWords(strings.Fields(is), strings.Fields(plainly(l.Lines[at[0]].Name)), false) {
					return s.renamed(l, at[0], reThe.ReplaceAllString(now, ""))
				}
			}
			at := s.where(old)
			if bare := reThe.ReplaceAllString(old, ""); len(at) == 0 && !quoted && bare != old {
				old, now = bare, reThe.ReplaceAllString(now, "")
				at = s.where(old)
			}
			if _, price := readAmount(now); price && !strings.ContainsAny(old, "0123456789") {
				continue // "change the bread to 5" wants a price, and not a word
			}
			if len(at) > 0 {
				found = append(found, reading{old, now, at})
			} else if missed == "" && (quoted || len(strings.Fields(old)) < 4) {
				missed = old
			}
		}
	}
	if len(found) == 0 {
		if missed == "" {
			return Reply{}
		}
		return s.almost(missed)
	}
	if len(found) > 1 {
		return look("I am not sure which words you mean. Put them in quotation marks, such as: write “Easter” instead of “Christmas”.", s.standing(found[0].at)...)
	}
	f := found[0]
	if len(f.at) > 1 {
		return look("“"+f.old+"” stands in "+count(len(f.at))+" places. Choose one:", s.standing(f.at)...)
	}
	if l, ok := s.list(); ok && f.at[0].page == l.Page {
		// A name on the list goes with it to every page that says it.
		if at, _ := sold(l.Lines, f.old); len(at) == 1 && plainly(l.Lines[at[0]].Name) == plainly(f.old) {
			return s.renamed(l, at[0], f.now)
		}
	}
	return s.write(f.at[0], f.now)
}

// cuts are the ways a sentence can be cut by a rule that has one word between
// two free texts: "change a to b to c" has two.
func (t text) cuts(re *lazyre.Regexp) []found {
	m, ok := t.match(re, true)
	if !ok {
		return nil
	}
	out := []found{m}
	if strings.HasPrefix(re.String(), `^(?:change`) && strings.Count(" "+t.marked()+" ", " to ")+strings.Count(" "+t.marked()+" ", " into ") > 1 && !strings.Contains(t.marked(), `"`) {
		return nil
	}
	return out
}

// almost leads to words that are nearly those that were not found.
func (s Site) almost(old string) Reply {
	return missed("I do not find “"+old+"” on your pages.", Place{Label: "Change the words on a page", On: OnPage, Page: "index"})
}

func (s Site) renamed(l pricelist.List, at int, now string) Reply {
	if same, _ := sold(l.Lines, now); len(same) > 0 && same[0] != at {
		n := l.Lines[at]
		return look("“"+now+"” is on your list already, beside “"+n.Name+"”.", s.toList("What you sell"))
	}
	lines := slices.Clone(l.Lines)
	was := lines[at].Name
	if r, _ := utf8.DecodeRuneInString(was); unicode.IsUpper(r) {
		now = capital(now)
	}
	lines[at].Name = now
	return Reply{Kind: Change, Say: "Call it “" + now + "”?", Changes: []Difference{{"What you sell", was, now}}, Lines: lines}
}

// standing are places to press, three at most, each once.
func (s Site) standing(at []stands) []Place {
	var out []Place
	for _, p := range at {
		one := Place{Label: "On “" + s.called(p.page) + "”: " + around(p), On: OnPage, Page: p.page, Path: p.path}
		if len(out) < 3 && !slices.Contains(out, one) {
			out = append(out, one)
		}
	}
	return out
}

// around is a place with a few words before and after it.
func around(p stands) string {
	from, to := p.from, p.to
	for n := 0; from > 0 && n < 24; n++ {
		_, k := utf8.DecodeLastRuneInString(p.text[:from])
		from -= k
	}
	for n := 0; to < len(p.text) && n < 24; n++ {
		_, k := utf8.DecodeRuneInString(p.text[to:])
		to += k
	}
	out := strings.TrimSpace(p.text[from:to])
	if from > 0 {
		out = "…" + out
	}
	if to < len(p.text) {
		out += "…"
	}
	return out
}

// write is the page with other words in one place.
func (s Site) write(p stands, now string) Reply {
	if r, _ := utf8.DecodeRuneInString(p.text[p.from:]); unicode.IsUpper(r) {
		now = capital(now)
	}
	after := p.text[:p.from] + now + p.text[p.to:]
	page, err := section.Set(s.Pages[p.page], p.path, after)
	if err != nil || after == p.text {
		return Reply{}
	}
	return Reply{Kind: Change, Say: "Change it on “" + s.called(p.page) + "”?", Changes: []Difference{{"On “" + s.called(p.page) + "”", p.text, after}}, Pages: map[string]map[string]any{p.page: page}}
}

// headline changes the large words at the top of the first page.
func headline(s Site, t text) Reply {
	m, ok := t.first(true, reHeadline...)
	if !ok {
		return Reply{}
	}
	now, _ := spoken(m["new"].own)
	home, _ := s.Pages["index"].(map[string]any)
	hero, _ := home["hero"].(map[string]any)
	was, _ := hero["title"].(string)
	if was == "" || now == "" || len(now) > 200 {
		return look("The large words are at the top of your first page. Press them and write.", Place{Label: "Open the first page", On: OnPage, Page: "index"})
	}
	now = capital(now)
	page, err := section.Set(home, "hero.title", now)
	if err != nil || now == was {
		return Reply{}
	}
	return Reply{Kind: Change, Say: "Change the large words on your first page?", Changes: []Difference{{"At the top of “" + s.called("index") + "”", was, now}}, Pages: map[string]map[string]any{"index": page}}
}

// --- A new page, a colour, the last change, and the way online ---

func page(s Site, t text) Reply {
	m, ok := t.first(true, rePage...)
	if !ok {
		return Reply{}
	}
	title, _ := spoken(m["title"].own)
	low := plainly(title)
	switch {
	case m["by"].low == "about" && (low == "us" || low == "me"):
		title = "About " + low
	case low == "" || utf8.RuneCountInString(title) > 60 || strings.Contains(title, "://"):
		return Reply{}
	}
	if first, _, _ := strings.Cut(low, " "); anyOf(first, words("it this that them something anything everything and")) {
		return Reply{}
	}
	title = capital(title)
	for _, name := range s.pageNames() {
		if is := plainly(s.called(name)); is == plainly(title) || is == plainly(strings.TrimPrefix(plainly(title), "about ")) && is != "" || m["by"].low == "about" && is == "about" && (low == "us" || low == "me") {
			return look("There is a page “"+s.called(name)+"” already.", Place{Label: "Open “" + s.called(name) + "”", On: OnPage, Page: name})
		}
	}
	return Reply{Kind: Change, Say: "Make a new page?", Changes: []Difference{{"A new page", "", title}}, Page: title}
}

// shades are the colours people name, and the one in the row that is nearest.
var shades = map[string]string{"red": "Red", "dark red": "Red", "orange": "Orange", "gold": "Gold", "golden": "Gold", "yellow": "Gold", "green": "Green", "dark green": "Green",
	"sea green": "Sea green", "teal": "Sea green", "turquoise": "Sea green", "sky blue": "Sky blue", "light blue": "Sky blue", "blue": "Blue", "dark blue": "Blue",
	"violet": "Violet", "purple": "Violet", "pink": "Pink", "brown": "Brown", "grey": "Grey", "gray": "Grey"}

func colour(s Site, t text) Reply {
	m, ok := t.first(false, reColour...)
	if !ok {
		return Reply{}
	}
	said := m["colour"].low
	name, known := shades[said]
	if !known || !slices.Contains(s.Colours, name) {
		if first, _, _ := strings.Cut(said, " "); known || shades[first] != "" || anyOf(said, words("dark darker light lighter bright brighter black white colourful colorful prettier beautiful modern nicer")) {
			return look("Colours and looks are chosen here, on a picture of your own page.", Place{Label: "Colours and look", On: OnLook})
		}
		return Reply{}
	}
	return Reply{Kind: Change, Say: "Draw your web app in " + strings.ToLower(name) + "?", Changes: []Difference{{"Its colour", "", strings.ToLower(name)}}, Colour: name}
}

var (
	reUndo   = lazyre.New(`^(?:undo|undo (?:that|it|this|the last (?:change|one|thing|step))|(?:no )?(?:undo|take) (?:that|it|this|the last (?:change|one|thing|step)) back|take back (?:that|it|the last (?:change|one|thing|step))|put (?:that|it) back(?: (?:how|as|the way|like) it was)?|(?:go )?back(?: one| a)?(?: step)?|that's wrong|scrap (?:that|it)|go one step back|revert(?: (?:that|it))?|that was (?:wrong|a mistake)|(?:i )?made a mistake|oops|no undo that)$`)
	reOnline = lazyre.New(`^(?:(?:put|get|bring|send|take) (?:it|this|that|everything|all|` + the + `(?:change|changes|page|pages|site|website|web site|web ?app|app|shop|new version|prices|menu))(?: all)? (?:online|on line|live|on the internet|on the web|on the net|to the internet|out)(?: now| today)?|put online|publish(?: (?:it|this|that|everything|` + the + `(?:change|changes|page|pages|site|website|web ?app|app)))?(?: now| today)?|go (?:online|live)|send (?:it|` + the + `changes?)|make (?:it|` + the + wholeOf + `) public|(?:it|the page) should be online)$`)
)

func takesBack(_ Site, t text) Reply {
	if _, ok := t.match(reUndo, false); !ok {
		return Reply{}
	}
	return Reply{Kind: Undo, Say: "Take the last change back?"}
}

func goesOnline(_ Site, t text) Reply {
	if _, ok := t.match(reOnline, false); !ok {
		return Reply{}
	}
	return Reply{Kind: Online, Say: "You do that here. Nothing goes online before you press the button there.", Places: []Place{{Label: "Put it online", On: OnOnline}}}
}

// --- Small ones ---

func capital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func orNothing(price string) string {
	if price == "" {
		return "no price"
	}
	return price
}

func orList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func count(n int) string {
	if all := strings.Split(numbers, "|"); n <= len(all) {
		return all[n-1]
	}
	return itoa(n)
}
