// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/search"
)

// Rule says which files go to one folder. A file fits it by a word in its
// name, by enough of the words that stand inside it, or, for a rule with
// neither kind of word, by its kind alone.
type Rule struct {
	Name string `json:"name"`
	// Kinds the rule is for; none means every kind.
	Kinds []string `json:"kinds,omitempty"`
	// Called are words, any one of which in the name is enough.
	Called []string `json:"called,omitempty"`
	// Says are words to look for inside, and Enough how many different
	// ones make it fit. One word proves little, so none said means two.
	Says   []string `json:"says,omitempty"`
	Enough int      `json:"enough,omitempty"`
	// To is the folder, inside the one being sorted. {year} and {month}
	// in it are the file's own.
	To string `json:"to"`
}

// Bounds on rules, so a set of them stays something a person reads.
const (
	MaxRules = 60
	maxWords = 80
	maxWord  = 60
)

func (r Rule) enough() int {
	if r.Enough > 0 {
		return r.Enough
	}
	return min(2, len(r.Says))
}

// Validate refuses a rule that could not do what it says.
func (r Rule) Validate() error {
	if strings.TrimSpace(r.Name) == "" || utf8.RuneCountInString(r.Name) > maxPart {
		return fmt.Errorf("a rule needs a name of at most %d letters", maxPart)
	}
	for _, k := range r.Kinds {
		known := k == Other
		for _, have := range ends {
			known = known || have == k
		}
		if !known {
			return fmt.Errorf("%s: there is no kind of file called %q", r.Name, k)
		}
	}
	if len(r.Kinds)+len(r.Called)+len(r.Says) == 0 {
		return fmt.Errorf("%s: say which files it is for", r.Name)
	}
	for _, list := range [][]string{r.Called, r.Says} {
		if len(list) > maxWords {
			return fmt.Errorf("%s: at most %d words", r.Name, maxWords)
		}
		for _, w := range list {
			if len(tokens(w, false)) == 0 || utf8.RuneCountInString(w) > maxWord {
				return fmt.Errorf("%s: %q is not a word to look for", r.Name, w)
			}
		}
	}
	if r.Enough < 0 || r.Enough > len(r.Says) {
		return fmt.Errorf("%s: it asks for %d of %d words", r.Name, r.Enough, len(r.Says))
	}
	if _, err := r.to(time.Unix(0, 0)); err != nil {
		return fmt.Errorf("%s: %w", r.Name, err)
	}
	return nil
}

// to is the folder for a file of that time.
func (r Rule) to(when time.Time) (string, error) {
	t := strings.NewReplacer("{year}", strconv.Itoa(when.Year()),
		"{month}", when.Format("2006-01")).Replace(r.To)
	if strings.ContainsAny(t, "{}") {
		return "", fmt.Errorf("%q has something in braces that is neither {year} nor {month}", r.To)
	}
	return place(t)
}

func (r Rule) forKind(kind string) bool {
	if len(r.Kinds) == 0 {
		return true
	}
	for _, k := range r.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// CheckRules refuses a set of rules that is not one.
func CheckRules(rules []Rule) error {
	if len(rules) == 0 {
		return errors.New("there are no rules to sort by")
	}
	if len(rules) > MaxRules {
		return fmt.Errorf("at most %d rules", MaxRules)
	}
	seen := map[string]bool{}
	for _, r := range rules {
		if err := r.Validate(); err != nil {
			return err
		}
		if k := fold(r.Name); seen[k] {
			return fmt.Errorf("two rules are called %q", r.Name)
		} else {
			seen[k] = true
		}
	}
	return nil
}

// words is a text made ready to be searched for words: its words in small
// letters with one space round each.
type words string

// tokens takes a text into words. In a name, "InvoiceMarch2026" is three.
func tokens(s string, name bool) []string {
	var out []string
	var b strings.Builder
	end := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	var last rune
	for _, r := range s {
		letter, digit := unicode.IsLetter(r) || unicode.IsMark(r), unicode.IsDigit(r)
		switch {
		case !letter && !digit:
			end()
		case name && b.Len() > 0 && (unicode.IsUpper(r) && unicode.IsLower(last) ||
			digit != unicode.IsDigit(last)):
			end()
			fallthrough
		default:
			b.WriteRune(unicode.ToLower(r))
		}
		if !unicode.IsMark(r) { // which belongs to the letter before it
			last = r
		}
	}
	end()
	return out
}

func ready(s string, name bool) words {
	return words(" " + letters(s, name) + " ")
}

// letters are the words of a text with one space between, and without the
// marks on letters. A Mac writes "é" as two, and most people type it as "e".
func letters(s string, name bool) string {
	return search.FoldLetters(strings.Join(tokens(s, name), " "))
}

// has reports whether a word or a few words in a row stand in a text, also
// with an s at the end. Written without spaces or with endings joined on,
// as Chinese or Nepali is, a word is found inside another.
func (w words) has(word string) bool {
	t := letters(word, false)
	if t == "" {
		return false
	}
	for _, r := range t {
		if r >= 0x0900 {
			return strings.Contains(string(w), t)
		}
	}
	return strings.Contains(string(w), " "+t+" ") || strings.Contains(string(w), " "+t+"s ")
}

// which gives the words of a list that stand in a text.
func (w words) which(list []string) []string {
	var out []string
	for _, one := range list {
		if w.has(one) {
			out = append(out, one)
		}
	}
	return out
}

// choose finds the rule for a file and says why in words. The name counts
// first, in the order of the rules; then what stands inside, where the
// rule with the most of its words wins; then the kind.
func choose(rules []Rule, name, kind string, inside func() string) (Rule, string, bool) {
	stem, _ := split(name)
	called := ready(stem, true)
	for _, r := range rules {
		if !r.forKind(kind) {
			continue
		}
		if hit := called.which(r.Called); len(hit) > 0 {
			return r, fmt.Sprintf("its name says “%s”", hit[0]), true
		}
	}
	asks := false
	for _, r := range rules {
		asks = asks || len(r.Says) > 0 && r.forKind(kind)
	}
	if asks {
		if text := inside(); text != "" {
			said := ready(text, false)
			best, found := -1, []string(nil)
			for i, r := range rules {
				if len(r.Says) == 0 || !r.forKind(kind) {
					continue
				}
				if hit := said.which(r.Says); len(hit) >= r.enough() && len(hit) > len(found) {
					best, found = i, hit
				}
			}
			if best >= 0 {
				return rules[best], "inside it stands " + quoted(found), true
			}
		}
	}
	for _, r := range rules {
		if len(r.Called)+len(r.Says) == 0 && r.forKind(kind) {
			return r, "it is " + kindWords[kind], true
		}
	}
	return Rule{}, "", false
}

// quoted writes at most three words for a person.
func quoted(list []string) string {
	list = list[:min(3, len(list))]
	for i, w := range list {
		list[i] = "“" + w + "”"
	}
	if len(list) == 1 {
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

var kindWords = map[string]string{
	Picture: "a picture", Film: "a film", Sound: "music or sound", Document: "a document",
	Table: "a table", Slides: "a set of slides", Packed: "a packed file", Program: "a program",
	Code: "a file for a program or a web page", Other: "of no kind I know",
}

// KindInWords is a kind of file, as a person says it.
func KindInWords(kind string) string { return kindWords[kind] }

// Starter is a set of rules to begin with. They are the person's to change.
func Starter() []Rule {
	paper := []string{Document, Table, Slides}
	return []Rule{
		{Name: "Bills and receipts", Kinds: append(paper, Picture), To: "Bills and receipts/{year}",
			Called: []string{"invoice", "receipt", "bill", "payment", "purchase order", "बिल", "रसिद"},
			Says: []string{"invoice", "invoice number", "receipt", "amount due", "total due", "balance due",
				"bill to", "payment due", "due date", "subtotal", "amount paid", "order number", "vat", "बिल", "रसिद"},
			Enough: 3},
		{Name: "Bank and tax", Kinds: paper, To: "Bank and tax/{year}",
			Called: []string{"bank statement", "statement", "payslip", "pay slip", "salary", "tax", "loan"},
			Says: []string{"account number", "opening balance", "closing balance", "statement period",
				"bank statement", "tax return", "taxable income", "tax year", "payslip", "net pay", "gross pay",
				"interest rate", "iban"},
			Enough: 2},
		{Name: "Tickets and travel", Kinds: append(paper, Picture), To: "Tickets and travel",
			Called: []string{"ticket", "boarding pass", "boarding", "itinerary", "flight", "hotel", "e ticket"},
			Says: []string{"boarding pass", "passenger", "departure", "arrival", "flight", "itinerary",
				"booking reference", "check in", "check out", "seat", "gate"},
			Enough: 3},
		{Name: "Jobs and CVs", Kinds: paper, To: "Jobs and CVs",
			Called: []string{"cv", "resume", "résumé", "curriculum vitae", "cover letter", "offer letter", "job application"},
			Says: []string{"curriculum vitae", "work experience", "professional experience", "education",
				"skills", "references", "dear hiring manager", "responsibilities", "job description"},
			Enough: 3},
		{Name: "Certificates and forms", Kinds: append(paper, Picture), To: "Certificates and forms",
			Called: []string{"certificate", "passport", "licence", "license", "citizenship", "transcript", "form"},
			Says: []string{"this is to certify", "certificate of", "has successfully completed", "date of birth",
				"passport number", "signature of applicant"},
			Enough: 2},
		{Name: "Reports and manuals", Kinds: paper, To: "Reports and manuals",
			Called: []string{"report", "manual", "guide", "handbook", "whitepaper", "white paper"},
			Says: []string{"table of contents", "executive summary", "abstract", "introduction", "conclusion",
				"appendix", "chapter", "user manual", "user guide"},
			Enough: 3},
		{Name: "Pictures", Kinds: []string{Picture}, To: "Pictures"},
		{Name: "Films", Kinds: []string{Film}, To: "Films"},
		{Name: "Music and sound", Kinds: []string{Sound}, To: "Music and sound"},
		{Name: "Programs", Kinds: []string{Program}, To: "Programs"},
		{Name: "Packed files", Kinds: []string{Packed}, To: "Packed files"},
	}
}

// Learn makes a rule from where somebody put a file: the next one whose
// name says the same goes there too. The word is theirs to choose from
// what Words offers. A rule of theirs comes before all others.
func Learn(rules []Rule, word, to string) ([]Rule, error) {
	to, err := place(to)
	if err != nil {
		return nil, err
	}
	for i, r := range rules {
		if r.To == to && len(r.Called) > 0 && len(r.Says) == 0 && len(r.Kinds) == 0 {
			if ready(strings.Join(r.Called, " . "), false).has(word) {
				return rules, nil
			}
			out := append([]Rule(nil), rules...)
			out[i].Called = append(append([]string(nil), r.Called...), word)
			return out, CheckRules(out)
		}
	}
	name := to
	for n := 2; ; n++ {
		taken := false
		for _, r := range rules {
			taken = taken || fold(r.Name) == fold(name)
		}
		if !taken {
			break
		}
		name = fmt.Sprintf("%s (%d)", to, n)
	}
	out := append([]Rule{{Name: name, Called: []string{word}, To: to}}, rules...)
	return out, CheckRules(out)
}

// Words offers what a rule could look for in a file's name: its longest
// words first, together where they stand together, and no bare numbers.
func Words(name string) []string {
	stem, _ := split(name)
	var run, out []string
	end := func() {
		if len(run) > 1 && len(run) < 5 {
			out = append(out, strings.Join(run, " "))
		}
		for _, w := range run {
			if utf8.RuneCountInString(w) > 3 {
				out = append(out, w)
			}
		}
		run = nil
	}
	for _, w := range tokens(stem, true) {
		if r, n := utf8.DecodeRuneInString(w); unicode.IsDigit(r) || n == len(w) && r < 0x0900 {
			end() // a number, or a letter alone
			continue
		}
		run = append(run, w)
	}
	end()
	sort.SliceStable(out, func(i, j int) bool { return utf8.RuneCountInString(out[i]) > utf8.RuneCountInString(out[j]) })
	var once []string
	for _, w := range out {
		if !slices.Contains(once, w) && utf8.RuneCountInString(w) <= maxWord {
			once = append(once, w)
		}
	}
	return once[:min(6, len(once))]
}
