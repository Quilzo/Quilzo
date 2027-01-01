// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pricelist"
	"github.com/quilzo/quilzo/internal/search"
)

// A sentence as the rules read it.
//
// The rules read small letters without marks above them, with the words they
// know spelled right. What somebody wants written is taken from the sentence as
// they wrote it, so a name keeps its capitals and its spelling.

// tok is a word, or a mark between words.
type tok struct {
	low      string // as the rules read it
	from, to int    // in the sentence
	mark     bool   // a comma, a colon or a quotation mark
}

type text struct {
	said string
	toks []tok
	// asks is whether it is a question.
	asks bool
}

// words takes a sentence apart.
func (s Site) words(said string) text {
	t := text{said: said}
	known := s.names()
	for i := 0; i < len(said); {
		r, n := utf8.DecodeRuneInString(said[i:])
		if unicode.IsSpace(r) {
			i += n
			continue
		}
		end := i
		for end < len(said) {
			r, n := utf8.DecodeRuneInString(said[end:])
			if unicode.IsSpace(r) {
				break
			}
			end += n
		}
		t.word(i, end)
		i = end
	}
	for len(t.toks) > 0 && t.toks[len(t.toks)-1].low == "?" {
		t.asks, t.toks = true, t.toks[:len(t.toks)-1]
	}
	for i := range t.toks {
		if !t.toks[i].mark && !known[t.toks[i].low] {
			t.toks[i].low = mend(t.toks[i].low)
		}
	}
	t.manners()
	if !t.asks && len(t.toks) > 0 {
		t.asks = reAsks.MatchString(t.words())
	}
	return t
}

// word adds one, with the marks that stand before and after it on their own.
func (t *text) word(from, to int) {
	var after []tok
	for from < to {
		r, n := utf8.DecodeRuneInString(t.said[from:to])
		if strings.ContainsRune("\"“”„«»‘(", r) || r == '\'' || r == ',' || r == ':' {
			if r != '(' {
				t.toks = append(t.toks, tok{low: markOf(r), from: from, to: from + n, mark: true})
			}
			from += n
			continue
		}
		break
	}
	for from < to {
		r, n := utf8.DecodeLastRuneInString(t.said[from:to])
		switch {
		case strings.ContainsRune("\"“”„«»’'", r), r == ',', r == ':':
			after = append(after, tok{low: markOf(r), from: to - n, to: to, mark: true})
		case r == '?':
			after = append(after, tok{low: "?", from: to - n, to: to, mark: true})
		case r == '.' && reShort.MatchString(strings.ToLower(t.said[from:to])):
			r = 0
		case strings.ContainsRune(".!;)…", r):
		default:
			r = 0
		}
		if r == 0 {
			break
		}
		to -= n
	}
	if from < to {
		low := search.FoldLetters(strings.NewReplacer("’", "'", "‘", "'", "–", "-", "—", "-", "−", "-").Replace(t.said[from:to]))
		t.toks = append(t.toks, tok{low: low, from: from, to: to})
	}
	slices.Reverse(after)
	t.toks = append(t.toks, after...)
}

// reShort is a word whose full stop belongs to it.
var reShort = lazyre.New(`^(?:[ap]\.m\.|rs\.|no\.|st\.)$`)

func markOf(r rune) string {
	switch r {
	case ',', ':', '?':
		return string(r)
	}
	return `"`
}

// words is the sentence without its marks, and marked with them.
func (t text) words() string  { w, _ := t.join(false); return w }
func (t text) marked() string { w, _ := t.join(true); return w }

func (t text) join(marks bool) (string, []int) {
	var b strings.Builder
	var at []int // for each byte, which word it is of
	for i, k := range t.toks {
		if k.mark && !marks {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
			at = append(at, i)
		}
		b.WriteString(k.low)
		for range len(k.low) {
			at = append(at, i)
		}
	}
	return b.String(), at
}

// found is what the groups of a rule hold: as the rules read it, and as it was
// written.
type found map[string]struct{ low, own string }

// match holds a rule against the whole sentence.
func (t text) match(re *lazyre.Regexp, marks bool) (found, bool) {
	line, at := t.join(marks)
	all := re.FindAllStringSubmatchIndex(line, 1)
	if len(all) == 0 {
		return nil, false
	}
	m, out := all[0], found{}
	for i, name := range re.Std().SubexpNames() {
		if name == "" || m[2*i] < 0 {
			continue
		}
		from, to := m[2*i], m[2*i+1]
		if low := strings.TrimSpace(line[from:to]); low != "" {
			for line[from] == ' ' {
				from++
			}
			for line[to-1] == ' ' {
				to--
			}
			out[name] = struct{ low, own string }{low, strings.TrimSpace(t.said[t.toks[at[from]].from:t.toks[at[to-1]].to])}
		}
	}
	return out, true
}

// first is the first rule of several that holds.
func (t text) first(marks bool, rules ...*lazyre.Regexp) (found, bool) {
	for _, re := range rules {
		if m, ok := t.match(re, marks); ok {
			return m, true
		}
	}
	return nil, false
}

var (
	reAsks = lazyre.New(`^(?:how|what|when|where|why|who|which|whose|is|are|do|does|did|can i|can we|may i|may we|should i|should we|could i|am i|is there|will it|will they) `)
	// reManners are words of greeting and asking that change nothing.
	reBefore = lazyre.New(`^(?:(?:please(?: to)?|hi|hello|hey|quilzo|ok|okay|so|and|also|then|now|well|sorry|thanks|thank you|dear quilzo|good (?:morning|afternoon|evening|day)|(?:can|could|would|will) you(?: please)?|(?:i|we)(?: would| should|'d) like (?:you )?to|tell me|i (?:want|need)(?: you)? to|we (?:want|need|have) to|you (?:can|should|must|have to)|i have to|let us|let's|from (?:now|today)(?: on)?|as of (?:now|today)) )+`)
	reAfter  = lazyre.New(`(?: (?:please|thanks|thank you|thx|from now on|from today(?: on)?|as of (?:now|today)|starting (?:now|today)|for me|quilzo))+$`)
	reYou    = lazyre.New(`^(?:(?:please|hi|hello|hey|quilzo|ok|okay|so|good (?:morning|afternoon|evening|day)) )*(?:can|could|would|will) you `)
)

// manners takes greetings and thanks off both ends. "Can you make the plum cake
// 5?" is a wish, with a question mark.
func (t *text) manners() {
	line, at := t.join(false)
	if reYou.MatchString(line) {
		t.asks = false
	}
	if m := reBefore.FindStringIndex(line); m != nil && m[1] < len(line) {
		t.toks = t.toks[at[m[1]]:]
	}
	line, at = t.join(false)
	if m := reAfter.FindStringIndex(line); m != nil && m[0] > 0 {
		t.toks = t.toks[:at[m[0]-1]+1]
	}
	for len(t.toks) > 0 && (t.toks[0].low == "," || t.toks[0].low == ":") {
		t.toks = t.toks[1:]
	}
	for n := len(t.toks); n > 0 && (t.toks[n-1].low == "," || t.toks[n-1].low == ":"); n-- {
		t.toks = t.toks[:n-1]
	}
}

// ruleWords are the words the rules are made of, for a slip of the pen in one.
var ruleWords = strings.Fields(`change changes changed replace write instead should costs price prices closed close closing open opening hours
	telephone phone mobile number address street email online internet publish website holiday holidays monday tuesday wednesday thursday friday
	saturday sunday mondays tuesdays wednesdays thursdays fridays saturdays sundays weekdays weekend weekends every january february march april june july august
	september october november december christmas colour color green orange yellow purple violet brown remove delete longer headline heading called
	about page pages from until tomorrow today please morning evening moved everything without undo picture photo boxing day sell selling year's`)

// plainWords are words that are right as they are, and near to one above.
var plainWords = strings.Fields(`cost must most lost post host cast coast past last next less never more than then that this they there their where were when what with
	not now new was has had may might maybe only except before after under over half double other another lose loose clothes chosen cloud clouds
	stage cage wage paper party marsh match much such sunny sundae rolls call calls calm come comes home house hour your ours four five fries fried frosty
	tell sells sale sales cell offline charge charges hanged charged chance chances cause worth without-it others shelf oven often pen opens rise rose price priced great grey gray red blue pink gold teal black white cream free
	street sweet tea team item them these those some same name names made make table tables apple people purple plum`)

// slips are those that are too short, or too near to two words, for mend to
// put right by counting.
var slips = map[string]string{"u": "you", "ur": "your", "pls": "please", "plz": "please", "closd": "closed", "cloced": "closed", "clozed": "closed", "opn": "open",
	"til": "till", "'til": "till", "untill": "until", "fone": "phone", "foned": "phone", "ad": "add", "mak": "make", "mayk": "make", "maek": "make", "rite": "write", "wright": "write",
	"tmrw": "tomorrow", "tmr": "tomorrow", "2moro": "tomorrow", "tomoro": "tomorrow", "pic": "picture", "pics": "pictures", "picher": "picture", "abowt": "about", "abot": "about",
	"undoo": "undo", "nr": "number", "cost's": "costs", "prise": "price", "prize": "price", "gren": "green", "blu": "blue", "webpage": "website", "&": "and", "dont": "don't", "+": "and"}

// mend puts a slip of the pen in one of the rules' own words right: "wensday",
// "telefone", "insted". It is not asked about a word that is on their pages.
func mend(low string) string {
	if right, ok := slips[low]; ok {
		return right
	}
	n := utf8.RuneCountInString(low)
	if n < 4 || strings.ContainsAny(low, "0123456789@./:") || slices.Contains(ruleWords, low) || slices.Contains(plainWords, low) {
		return low
	}
	most := 1
	if n >= 7 {
		most = 2
	}
	best, near, twice := "", most+1, false
	for _, w := range ruleWords {
		if d := apart(low, w, near); d < near {
			best, near, twice = w, d, false
		} else if d == near && w != best {
			twice = true
		}
	}
	if best == "" || twice {
		return low
	}
	return best
}

// apart is how many slips lie between two words: a letter more, a letter less,
// another one, or two that changed places. Past most it is not counted on.
func apart(a, b string, most int) int {
	x, y := []rune(a), []rune(b)
	if d := len(x) - len(y); d > most || -d > most {
		return most + 1
	}
	before, last, now := make([]int, len(y)+1), make([]int, len(y)+1), make([]int, len(y)+1)
	for j := range last {
		last[j] = j
	}
	for i := 1; i <= len(x); i++ {
		now[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			now[j] = min(last[j]+1, now[j-1]+1, last[j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				now[j] = min(now[j], before[j-2]+1)
			}
		}
		before, last, now = last, now, before
	}
	return last[len(y)]
}

// names are the words of what is sold and of the web app's name, which nobody
// puts right.
func (s Site) names() map[string]bool {
	out := map[string]bool{}
	add := func(t string) {
		for _, w := range strings.Fields(plainly(t)) {
			out[w] = true
		}
	}
	add(s.Name)
	if l, ok := pricelist.Find(s.Pages); ok {
		for _, n := range l.Lines {
			add(n.Name)
		}
	}
	return out
}

// plainly is a text as names are compared: small letters, and no marks.
func plainly(t string) string {
	return strings.Join(strings.FieldsFunc(search.FoldLetters(strings.NewReplacer("’", "", "'", "").Replace(t)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// otherWords are small words of other languages, two of which in one sentence
// are no accident.
var otherWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`el los las una por para está están cuesta cerrado abierto nuestro cambiar precio le les des est sont pour avec nous
		notre changer prix fermé fermée ouvert der die das und ist sind wir unser unsere kostet geschlossen öffnen ändern preis mit von il gli lo è sono
		per nostro chiuso aperto prezzo costa cambia o os uma é são para nosso fechado aberto preço custa mudar het een wij onze kost gesloten prijs
		verander jest są nasz cena kosztuje zamknięte zmień hai ka ki ko ho cha chha`) {
		otherWords[search.FoldLetters(w)] = true
	}
	for _, w := range []string{"o", "die", "per", "le", "lo", "para"} {
		delete(otherWords, w)
	}
}

// foreign is whether the sentence is in another language, as well as that can
// be told without knowing any.
func (t text) foreign() bool {
	other, latin, letters := 0, 0, 0
	for _, r := range t.said {
		if unicode.IsLetter(r) {
			letters++
			if unicode.Is(unicode.Latin, r) {
				latin++
			}
		}
	}
	for _, k := range t.toks {
		if otherWords[k.low] {
			other++
		}
	}
	return other >= 2 || letters > 0 && latin*2 < letters
}

// pageNames are the pages in the order of their names.
func (s Site) pageNames() []string { return slices.Sorted(maps.Keys(s.Pages)) }

func (s Site) called(page string) string {
	if s.Called != nil {
		if name := s.Called(page); name != "" {
			return name
		}
	}
	return page
}
