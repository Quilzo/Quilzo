// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	errNoSuchLink = errors.New("nothing is found there. Write the name of a page of yours, a website like example.com, a telephone number, or a mail address")
	errNoPhone    = errors.New("that is not a telephone number. Write one number, with nothing beside it, like +44 20 7946 0123")
	errTwoPhones  = errors.New("that is more than one telephone number, and a button calls one. Write one of them")
	errNoMail     = errors.New("that is not a mail address. Write one, like hello@example.com")
	errNoWebsite  = errors.New("that is not the whole address of a website, and no page of yours is called that. Write all of it, like facebook.com/yourname")
)

// website is an address of a website written without its https.
var website = lazyre.New(`(?i)^[\p{L}\p{M}\p{N}-]+(\.[\p{L}\p{M}\p{N}-]+)*\.[\p{L}\p{M}]{2,24}(:\d+)?([/?#]\S*)?$`)

// aFile is what looks like one and is a page of an old site.
var aFile = lazyre.New(`(?i)^[^/]*\.(html?|php|aspx?|pdf)$`)

// linkOf is a link as a page keeps it, from what somebody wrote. A page is meant
// by its name however it is written: Contact, contact and Our prices.
func linkOf(value string, pages map[string]any) (string, error) {
	// A page there is comes before anything it could be read as: one named by
	// a year is no telephone number.
	value = strings.TrimSpace(value)
	if name := pageNamed(pages, value); !strings.ContainsAny(value, ":/#?") && pages[name] != nil {
		if name == "index" {
			return "/", nil
		}
		return "/" + name, nil
	}
	scheme, rest, _ := strings.Cut(value, ":")
	switch strings.ToLower(scheme) {
	case "tel":
		return phoneOf(rest)
	case "mailto":
		return mailOf(rest)
	}
	switch {
	case !strings.ContainsAny(value, ":/ ") && strings.Contains(value, "@"):
		return mailOf(value)
	case !strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "#") && !strings.ContainsFunc(value, notOfPhone) && countDigits(value) >= 6:
		return phoneOf(value)
	case value == "":
		return "", nil
	}
	if website.MatchString(value) && !aFile.MatchString(value) {
		value = "https://" + value
	}
	if u, err := url.Parse(value); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		switch host := u.Hostname(); {
		case u.User != nil && strings.Trim(u.Path, "/") == "":
			return mailOf(u.User.String() + "@" + host)
		case u.User != nil || !strings.ContainsAny(host, ".:") && host != "localhost":
			return "", errNoWebsite
		}
	}
	// Words that are the name of no page would lead to one that is not there.
	if tmpl.Linkable(value) && !strings.ContainsAny(value, ":/#?. ") {
		return "", errNoWebsite
	}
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
	case digits > mostDigits || strings.Count(value, "+") > 1 || twoPhones(value):
		return "", errTwoPhones
	}
	return "tel:" + strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || strings.ContainsRune("+*#", r) {
			return r
		}
		return -1
	}, plaintext.Digits(value)), nil
}

// twoPhones is whether a stroke stands between two numbers. In one it stands
// after the few digits of the place: 030/123456.
func twoPhones(value string) bool {
	for _, part := range strings.Split(value, "/") {
		if countDigits(part) < 6 {
			return false
		}
	}
	return strings.Contains(value, "/")
}

func mailOf(value string) (string, error) {
	// Copied text brings marks nobody sees, and no address has them.
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u00a0' {
			return -1
		}
		return r
	}, strings.TrimSpace(value))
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
		return linkOf(value, pages)
	case "icon":
		if value != "" && !icons.Has(value) {
			return "", errors.New("there is no small picture of that name. Choose one of those there are")
		}
	}
	return value, nil
}

// leadsTo says where a link goes when that is not how it was written, "" when
// it is: somebody who wrote a word sees that it was taken for a page of theirs.
func leadsTo(wrote, kept string) string {
	if kept == "" {
		return " The button goes nowhere yet."
	}
	if wrote = strings.TrimSpace(wrote); wrote == "" || strings.ContainsAny(wrote, ":/#?") {
		return ""
	}
	switch scheme, rest, _ := strings.Cut(kept, ":"); {
	case kept == "/":
		return " It goes to your first page."
	case strings.HasPrefix(kept, "/"):
		return " It goes to your page “" + kept[1:] + "”."
	case scheme == "tel":
		return " It calls " + rest + "."
	case scheme == "mailto":
		return " It writes to " + rest + "."
	}
	return ""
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
// book or a list, by the name it is kept under, or what there is to choose from instead.
func (s *Server) oneOfOurs(at section.Spot, value string) (string, error) {
	there := s.choicesFor(at.Kind, at.Field, "")
	if len(there) == 0 || value == "" {
		return value, nil
	}
	var names []string
	for _, c := range there[1:] {
		names = append(names, c.Label)
	}
	if at.Kind == "listing" {
		if slices.ContainsFunc(there, func(c fieldChoice) bool { return c.Value == value }) {
			return value, nil
		}
		return "", fmt.Errorf("there is no such list. There is: %s", strings.Join(names, ", "))
	}
	if svc, ok := s.bookable().Called(value); ok {
		return svc.Name, nil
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
