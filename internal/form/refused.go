// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Refused is a submission that was not taken because of what was written in
// it: everything that has to be put right, so that somebody puts it right
// once and not one box at a time.
type Refused struct {
	Problems []Problem
	// first is the first of them in one line, for whoever has no form to
	// show it beside.
	first error
}

// Problem is one answer that was not taken, and what to do about it, in words
// for the person who wrote it.
type Problem struct{ Field, Says string }

func (r *Refused) Error() string { return r.first.Error() }

func (r *Refused) Unwrap() error { return r.first }

// add keeps a problem, and the first one's words as well.
func (r *Refused) add(fl Field, says string, err error) {
	if r.first == nil {
		r.first = err
	}
	r.Problems = append(r.Problems, Problem{Field: fl.Name, Says: says})
}

// missing says that an answer is needed, for the kind of box it is.
func (fl Field) missing() string {
	switch fl.Kind {
	case Choice:
		return "Choose one."
	case Agree:
		return "Tick this box to send the form."
	case File:
		return "Choose a file."
	case Date:
		return "Choose a day."
	}
	return "Fill this in."
}

// wrong says how to write an answer that was not taken, with an example where
// one helps.
func (fl Field) wrong(raw string) string {
	for _, r := range raw {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return "There is a character here that cannot be read. Type it again."
		}
	}
	switch fl.Kind {
	case Email:
		return "This is not a whole email address. One looks like name@example.com."
	case Number:
		return "Write a number, such as 12 or 4.5."
	case Date:
		return "Write a day, such as 2026-05-31."
	case Choice, Agree:
		return fl.missing()
	}
	return "Write this on one line."
}

// tooLong says so with both numbers, since a box does not count for anybody.
func tooLong(n int) string {
	return fmt.Sprintf("This is %d letters long, and the most is %d. Make it shorter.", n, MaxValue)
}

// notThatFile says what is wrong with a file, from CheckUpload's words.
func notThatFile(err error) string {
	return "This " + strings.TrimRight(err.Error(), ".") + ". Choose another file."
}

// Autocomplete is what a browser may fill this field in with for the person
// (WCAG 1.3.5), from what the field is called: their own name, address or
// number, once and rightly, rather than typed again on every site. Empty
// where the words do not say it for certain: the name asked for may be a
// dog's.
func (fl Field) Autocomplete() string {
	if fl.Kind == Email {
		return "email"
	}
	if fl.Kind != Line && fl.Kind != Para {
		return ""
	}
	label := fl.Label
	if label == "" {
		label = strings.ReplaceAll(fl.Name, "_", " ")
	}
	label = strings.ToLower(strings.TrimFunc(label, func(r rune) bool { return !unicode.IsLetter(r) }))
	for _, before := range []string{"what is ", "what's ", "your ", "the "} {
		label = strings.TrimPrefix(label, before)
	}
	is := personal[label]
	if fl.Kind == Para && is != "street-address" || fl.Kind == Line && is == "street-address" {
		// The whole address is several lines, and a box of one line takes
		// its first.
		if is == "street-address" {
			return "address-line1"
		}
		return ""
	}
	return is
}

// personal is what a label asks for about the person, by the whole of it.
var personal = map[string]string{
	"name": "name", "full name": "name", "nombre": "name", "nombre completo": "name", "su nombre": "name", "tu nombre": "name",
	"nom": "name", "votre nom": "name", "nome": "name", "nome completo": "name", "il tuo nome": "name", "ihr name": "name",
	"naam": "name", "uw naam": "name", "imię i nazwisko": "name",
	"first name": "given-name", "last name": "family-name", "surname": "family-name", "family name": "family-name",
	"phone": "tel", "telephone": "tel", "phone number": "tel", "telephone number": "tel", "mobile": "tel", "mobile number": "tel",
	"mobile phone": "tel", "cell phone": "tel", "teléfono": "tel", "téléphone": "tel", "telefon": "tel", "telefono": "tel",
	"telefone": "tel", "telefoon": "tel", "telefoonnummer": "tel", "telefonnummer": "tel",
	"company": "organization", "company name": "organization", "organisation": "organization", "organization": "organization",
	"business": "organization", "business name": "organization", "empresa": "organization", "entreprise": "organization", "firma": "organization",
	"address": "street-address", "postal address": "street-address", "home address": "street-address", "dirección": "street-address",
	"adresse": "street-address", "indirizzo": "street-address", "adres": "street-address", "endereço": "street-address",
	"postcode": "postal-code", "post code": "postal-code", "zip": "postal-code", "zip code": "postal-code", "postal code": "postal-code",
	"town": "address-level2", "city": "address-level2", "town or city": "address-level2", "country": "country-name",
}

// Input is the input type of a field of one line: what brings up the right
// keyboard on a telephone, and a first check in the browser. The server
// checks the answer whatever it is.
func (fl Field) Input() string {
	switch {
	case fl.Kind == Email:
		return "email"
	case fl.Kind == Number:
		return "number"
	case fl.Kind == Date:
		return "date"
	case fl.Autocomplete() == "tel":
		return "tel"
	}
	return "text"
}

// Optional reports whether a form should say that a field can be left empty:
// where it can, and its label does not say so already.
func (fl Field) Optional() bool {
	return !fl.Required && !strings.Contains(strings.ToLower(fl.Label), "optional")
}

// Sentence is an error's words as something to read: a capital letter first
// and a full stop last.
func Sentence(s string) string {
	s = strings.TrimSpace(s)
	first, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return ""
	}
	s = string(unicode.ToUpper(first)) + s[n:]
	if last, _ := utf8.DecodeLastRuneInString(s); !strings.ContainsRune(".!?", last) {
		s += "."
	}
	return s
}
