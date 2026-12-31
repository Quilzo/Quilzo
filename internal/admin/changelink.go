// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// Where a button goes, as people write it: a telephone number with its spaces,
// a mail address, a website without https, the name of a page. A button that
// calls nobody or leads to a page that is not there says nothing of it to its
// owner, so what cannot be meant is refused with what to write instead.

var (
	errNoSuchLink = errors.New("that address cannot be linked to. A link goes to a page of yours, like /contact, to a website, like https://example.com, or to tel: or mailto:")
	errNoPhone    = errors.New("that is not a telephone number. Write one number, with nothing beside it, like +44 20 7946 0123")
	errTwoPhones  = errors.New("that is more than one telephone number, and a button calls one. Write one of them")
	errNoMail     = errors.New("that is not a mail address. Write one, like hello@example.com")
)

// website is an address of a website written without its https.
var website = lazyre.New(`(?i)^[a-z0-9-]+(\.[a-z0-9-]+)*\.[a-z]{2,24}(:\d+)?([/?#]\S*)?$`)

// aFile is what looks like one and is a page of an old site.
var aFile = lazyre.New(`(?i)^[^/]*\.(html?|php|aspx?|pdf)$`)

// linkOf is a link as a page keeps it, from what somebody wrote. has is
// whether there is a page of a name.
func linkOf(value string, has func(string) bool) (string, error) {
	value = strings.TrimSpace(value)
	scheme, rest, _ := strings.Cut(value, ":")
	switch strings.ToLower(scheme) {
	case "tel":
		return phoneOf(rest)
	case "mailto":
		return mailOf(rest)
	}
	switch {
	case value == "":
		return "", nil
	case !strings.ContainsAny(value, ":/ ") && strings.Contains(value, "@"):
		return mailOf(value)
	case !strings.ContainsFunc(value, notOfPhone) && countDigits(value) >= 6:
		return phoneOf(value)
	case value == "index":
		return "/", nil
	case has(value):
		return "/" + value, nil
	case website.MatchString(value) && !aFile.MatchString(value):
		value = "https://" + value
	}
	// Words that are the name of no page would lead to one that is not there.
	if !tmpl.Linkable(value) || !strings.ContainsAny(value, ":/#?") {
		return "", errNoSuchLink
	}
	return value, nil
}

// notOfPhone is what no telephone number is written with.
func notOfPhone(r rune) bool {
	return !unicode.IsDigit(r) && !unicode.IsSpace(r) && !unicode.Is(unicode.Pd, r) && !unicode.Is(unicode.Cf, r) && !strings.ContainsRune("+().*#/", r)
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// mostDigits is the longest a telephone number is anywhere, with its country.
const mostDigits = 15

func phoneOf(value string) (string, error) {
	digits := countDigits(value)
	switch {
	case strings.TrimSpace(value) == "" || digits < 2 || strings.ContainsFunc(value, notOfPhone):
		return "", errNoPhone
	case digits > mostDigits || strings.Count(value, "+") > 1:
		return "", errTwoPhones
	}
	return "tel:" + strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || strings.ContainsRune("+*#", r) {
			return r
		}
		return -1
	}, plaintext.Digits(value)), nil
}

func mailOf(value string) (string, error) {
	value = strings.TrimSpace(value)
	addr, _, _ := strings.Cut(value, "?")
	name, host, ok := strings.Cut(addr, "@")
	if !ok || name == "" || !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.ContainsAny(value, " ,;<>\"") || strings.Contains(host, "@") {
		return "", errNoMail
	}
	return "mailto:" + value, nil
}

// asKept is a value as its place on a page keeps it: a link as linkOf has it, a
// small picture there is, and anything else as it was written.
func asKept(path, value string, pages map[string]any) (string, error) {
	switch kindOf(section.Editable{Path: path}) {
	case "link":
		return linkOf(value, func(name string) bool { _, ok := pages[name]; return ok })
	case "icon":
		if value != "" && !icons.Has(value) {
			return "", errors.New("there is no small picture of that name. Choose one of those there are")
		}
	}
	return value, nil
}

// valueFor is asKept, and a name of something of the site's own as it is kept.
func (s *Server) valueFor(at touched, value string, pages map[string]any) (string, error) {
	value, err := asKept(at.path, value, pages)
	if err != nil {
		return "", err
	}
	return s.oneOfOurs(at.where, value)
}

// oneOfOurs is a value that names something of the site's own, a service to
// book, by the name it is kept under, or what there is to choose from instead.
func (s *Server) oneOfOurs(at section.Spot, value string) (string, error) {
	there := s.choicesFor(at.Kind, at.Field, "")
	if len(there) == 0 || value == "" {
		return value, nil
	}
	if svc, ok := s.bookable().Called(value); ok {
		return svc.Name, nil
	}
	var names []string
	for _, c := range there[1:] {
		names = append(names, c.Label)
	}
	return "", fmt.Errorf("that is none of the services people can book. There is: %s. Others are added under Bookings", strings.Join(names, ", "))
}

// leadTo sends the buttons of a part just added to pages there are. A sample
// names a page many sites have, and one that has it not gets a button that goes
// nowhere yet, which the screen says, and not one to an error.
func leadTo(page map[string]any, at int, pages map[string]any) map[string]any {
	fields, _ := section.Fields(page, at)
	kind, _ := section.KindAt(page, at)
	for _, f := range fields {
		to, own := strings.CutPrefix(f.Value, "/")
		if to, _, _ = strings.Cut(to, "?"); !own || to == "" || kindOf(f) != "link" {
			continue
		}
		if _, there := pages[to]; there {
			continue
		}
		if next, err := section.Set(page, section.Field+"."+strconv.Itoa(at)+"."+kind+"."+f.Path, ""); err == nil {
			page = next
		}
	}
	return page
}
