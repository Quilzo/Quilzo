// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/quilzo/quilzo/internal/search"
)

// Which beginning somebody means by what they say, read from the words in it.
// It knows trades, clubs and occasions by the names people use, and a word
// that is written as it sounds. Where that says too little or two things, it
// names the few that are near and somebody chooses.

// What a word is worth: one that names the thing, one that is nearly written
// like it, one that says what the thing is for, and one that only leans that
// way.
const (
	worthName = 4
	worthLike = 3
	worthFor  = 2
	worthHint = 1
	// enough is how far the first has to be ahead to be meant without a doubt.
	enough = 3
)

// toThem are the words for who it is, or who it is for. Any number of them
// leans as much as one: a mother who makes pickles for people is a shop, and a
// group of mothers says that it is a group.
var toThem = wordSet("we our us mother father family people friends town together children child baby woman women man men school")

// nearMost is how many are offered when it is not sure.
const nearMost = 3

// sayNothing are what a web app is called everywhere, and the small words
// around it. Two words that stand for one are written as one.
var sayNothing = wordSet("webapp website webpage websites webpages homepage homepages internetpage internetsite onlinepage onlineapp " +
	"webapplication web site sites page pages online internet app apps www")

// before are the words that end what is named and begin what it is for, or
// where it is: a room above a restaurant is a room.
var before = wordSet("for with in at of about that who which from by on where when so above below beside behind near opposite inside")

// doesSomething is what stands between an app and what it does.
var doesSomething = wordSet("that which to")

// smallWords are those that name nothing. Any other word that is not known is
// a thing this does not know.
var smallWords = wordSet("i my a an the this that these it its is am are was be been do does did have has had can could will would should " +
	"want wants need needs like get gets got give put show make made making create build start open let say says please hi hello " +
	"and or but not no to too also as up out now new small little big good best nice old very really just only some any all every each both " +
	"something someone somebody anything thing one two three his her he she they them their your you me i'm own what how there here")

// NearKinds is the beginnings near to what somebody said, the nearest first
// and no more than three, and whether the first is the one that is meant.
func NearKinds(said string) (near []SiteKind, sure bool) {
	type scored struct {
		kind SiteKind
		n    int
	}
	var all []scored
	worth, named := worthOf(said)
	for i, n := range worth {
		if n > 0 && siteKinds[i].Name != "app" {
			all = append(all, scored{siteKinds[i], n})
		}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(b.n, a.n) })
	if named && len(all) > 0 && all[0].n >= enough && (len(all) == 1 || all[0].n-all[1].n >= enough) {
		return []SiteKind{all[0].kind}, true
	}
	for _, s := range all[:min(len(all), nearMost)] {
		near = append(near, s.kind)
	}
	return near, false
}

// GuessSiteKind is the one nearest to a description, for where nobody can be
// asked. A description that names none is a business.
func GuessSiteKind(description string) SiteKind {
	worth, _ := worthOf(description)
	best := 0
	for i, n := range worth {
		if n > worth[best] {
			best = i
		}
	}
	return siteKinds[best]
}

// worthOf is how much of what is said leans to each kind, in their order, and
// whether any word of it names one.
func worthOf(said string) (worth []int, names bool) {
	worth = make([]int, len(siteKinds))
	seen := map[string]bool{}
	words := wordsSaid(said)
	// head is the last word before what it is for, the one that says what it
	// is: a wedding photographer takes photographs, and cakes for weddings are
	// cakes.
	var head []leaning
	rest, them, unknown := false, false, false
	for i := 0; i < len(words); i++ {
		w := words[i]
		if before[w] {
			rest = rest || head != nil || unknown
			continue
		}
		var kinds []leaning
		if i+1 < len(words) && len(w) > 2 {
			if pair := w + words[i+1]; sayNothing[pair] || len(kindWords().exact(pair)) > 0 {
				kinds, w, i = kindWords().exact(pair), pair, i+1
			}
		}
		if seen[w] || sayNothing[w] && w != "app" && w != "apps" {
			continue
		}
		seen[w] = true
		if kinds == nil {
			kinds = kindWords().like(w)
		}
		// An app that does something is one, and an app for a bakery is a
		// bakery's.
		if (w == "app" || w == "apps") && i+1 < len(words) && doesSomething[words[i+1]] {
			kinds = []leaning{{kindAt("product"), worthName}}
		}
		if toThem[w] {
			if them {
				continue
			}
			them = true
		}
		// A wedding says what sort of films somebody makes, and an evening when
		// the class is: what it is comes after it.
		// So does a kitchen of the tables that are made for it.
		ahead := i+1 < len(words) && !before[words[i+1]] && (isOccasion(kinds) && kindWords().trade(words[i+1]) || isGoods(words[i+1]))
		unknown = unknown || len(kinds) == 0 && isThing(w)
		for _, k := range kinds {
			switch {
			case k.worth < worthLike:
			case rest || ahead:
				k.worth = worthFor
			default:
				names = true
			}
			worth[k.kind] += k.worth
		}
		switch {
		case rest || ahead || len(kinds) == 0:
		case loudest(kinds) >= worthLike || loudest(head) < worthLike:
			head = kinds
		default:
			// A wedding cake may be a cake after all, so it is asked.
			for _, k := range kinds {
				worth[k.kind] += worthFor
			}
		}
	}
	for _, k := range head {
		if k.worth == loudest(head) {
			worth[k.kind]++
		}
	}
	return worth, names
}

// kindAt is where a kind is among them.
func kindAt(name string) int {
	return slices.IndexFunc(siteKinds, func(k SiteKind) bool { return k.Name == name })
}

// isThing is whether a word nobody knows here names something.
func isThing(w string) bool {
	return len(w) > 2 && !smallWords[w] && !before[w] && !toThem[w] && !sayNothing[w] && !strings.ContainsFunc(w, unicode.IsDigit)
}

// isGoods is whether a word is more than one of a thing, and not itself a
// trade or what one is for.
func isGoods(w string) bool {
	return len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && isThing(w) && loudest(kindWords().like(w)) < worthFor
}

// isOccasion is whether a word names an event and nothing besides.
func isOccasion(kinds []leaning) bool {
	return len(kinds) > 0 && loudest(kinds) >= worthLike && !slices.ContainsFunc(kinds, func(l leaning) bool { return siteKinds[l.kind].Name != "event" })
}

// trade is whether a word is work that somebody does, or a thing they have: one
// that speaks for another kind than an event, and not only leans to it.
func (v *vocabulary) trade(w string) bool {
	return slices.ContainsFunc(v.like(w), func(l leaning) bool { return l.worth >= worthFor && siteKinds[l.kind].Name != "event" })
}

func loudest(kinds []leaning) int {
	most := 0
	for _, k := range kinds {
		most = max(most, k.worth)
	}
	return most
}

// maxWords is how many words of a description are read.
const maxWords = 400

func wordsSaid(said string) []string {
	words := strings.FieldsFunc(search.FoldLetters(strings.ToLower(said)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’'
	})
	for i, w := range words {
		w, _, _ = strings.Cut(strings.ReplaceAll(w, "’", "'"), "'")
		words[i] = w
	}
	return words[:min(len(words), maxWords)]
}

// A leaning is a kind a word speaks for, and how loudly.
type leaning struct{ kind, worth int }

// vocabulary is every word the kinds are known by, by how it sounds.
type vocabulary struct {
	words map[string][]leaning
	// long are those that are long enough to be told when a letter is wrong.
	long []string
}

var kindWords = sync.OnceValue(func() *vocabulary {
	v := &vocabulary{words: map[string][]leaning{}}
	add := func(words string, kind, worth int) {
		for _, w := range strings.Fields(words) {
			key := soundOf(strings.ReplaceAll(search.FoldLetters(strings.ToLower(w)), "-", ""))
			if slices.ContainsFunc(v.words[key], func(l leaning) bool { return l.kind == kind }) {
				continue
			}
			if v.words[key] = append(v.words[key], leaning{kind, worth}); len(key) >= likeLetters && !slices.Contains(v.long, key) {
				v.long = append(v.long, key)
			}
		}
	}
	for i, k := range siteKinds {
		for _, name := range k.Names {
			add(strings.ReplaceAll(name, " ", ""), i, worthName)
		}
		add(k.words, i, worthName)
		add(k.signs, i, worthFor)
		add(k.hints, i, worthHint)
	}
	return v
})

// exact is what a word written right speaks for, or one that sounds the same.
// An event is one of them: somebody who bakes for weddings and plays at
// parties has a trade, and was given a programme and a page to register on.
func (v *vocabulary) exact(w string) []leaning {
	if kinds := v.words[soundOf(w)]; kinds != nil {
		return kinds
	}
	for _, end := range []string{"s", "es"} {
		one, many := strings.CutSuffix(w, end)
		if !many {
			continue
		}
		if kinds := v.words[soundOf(one)]; kinds != nil {
			return slices.DeleteFunc(slices.Clone(kinds), func(l leaning) bool { return siteKinds[l.kind].Name == "event" })
		}
	}
	if one, many := strings.CutSuffix(w, "ies"); many {
		return v.exact(one + "y")
	}
	return nil
}

// likeLetters is how long a word has to be to be told by most of its letters.
// What somebody wrote may have lost one of them.
const likeLetters = 6

// like is exact, and for a longer word the one it is made from, or nearly
// written like.
func (v *vocabulary) like(w string) []leaning {
	if kinds := v.exact(w); kinds != nil {
		return kinds
	}
	if kinds := v.from(w); kinds != nil {
		return kinds
	}
	key := soundOf(strings.TrimSuffix(w, "s"))
	if len(key) < likeLetters-1 {
		return nil
	}
	off, best := 2, ""
	if len(key) >= 9 {
		off = 3
	}
	for _, one := range v.long {
		// Whoever writes by ear has the beginning right: ginger is no singer.
		if d := lettersOff(key, one, off); d < off && one[0] == key[0] {
			off, best = d, one
		}
	}
	var out []leaning
	for _, l := range v.words[best] {
		if l.worth == worthName {
			out = append(out, leaning{l.kind, worthLike})
		}
	}
	return out
}

// from is what the word speaks for that another is made from: whoever does the
// repairing repairs.
func (v *vocabulary) from(w string) []leaning {
	for _, end := range []string{"ing", "ings", "er", "ers"} {
		stem, ends := strings.CutSuffix(w, end)
		if !ends || len(stem) < 4 {
			continue
		}
		for _, whole := range []string{stem, stem + "e"} {
			if kinds := v.words[soundOf(whole)]; kinds != nil {
				out := slices.Clone(kinds)
				for i := range out {
					out[i].worth = min(out[i].worth, worthLike)
				}
				return out
			}
		}
	}
	return nil
}

// SoundsLike is whether somebody who wrote one word may have meant the other:
// it sounds the same, or a letter of a longer one is wrong.
func SoundsLike(a, b string) bool {
	x, y := soundOf(strings.TrimSuffix(a, "s")), soundOf(strings.TrimSuffix(b, "s"))
	return x == y || min(len(x), len(y)) >= likeLetters-1 && lettersOff(x, y, 2) < 2
}

// soundOf is a word as it sounds to somebody who writes it by ear: a
// photographer and a fotografer are the same.
func soundOf(w string) string {
	w = sounds.Replace(w)
	var b strings.Builder
	last := rune(0)
	for _, r := range w {
		if r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

var sounds = strings.NewReplacer("ph", "f", "ck", "k", "qu", "kw", "c", "k", "q", "k", "z", "s", "y", "i", "ght", "t", "wh", "w", "mb", "m")

// lettersOff is how many letters are wrong, missing, too many or the wrong way
// round between two words, or most when it is that many or more.
func lettersOff(a, b string, most int) int {
	if d := len(a) - len(b); d >= most || -d >= most {
		return most
	}
	two, one := make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range one {
		one[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row := make([]int, len(b)+1)
		row[0] = i
		for j := 1; j <= len(b); j++ {
			wrong := 1
			if a[i-1] == b[j-1] {
				wrong = 0
			}
			row[j] = min(one[j]+1, row[j-1]+1, one[j-1]+wrong)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], two[j-2]+1)
			}
		}
		two, one = one, row
	}
	return min(one[len(b)], most)
}
