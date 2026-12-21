// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package mailaddr is the one judgement of whether text is an email
// address a visitor could be written to.
//
// A public form, a booking, the newsletter's sign-up and a record's email
// field each had a rule, and no two agreed. The same visitor sent the
// wholesale form from an address the newsletter would not take (a local
// part of 70 characters), joined the newsletter from one no record could
// hold ("x4quote"@example.org), and put on the list an address nothing can
// deliver to that the form refused (x4dot@.example.org). Each surface
// keeps its own words for a refusal; what it refuses is this.
//
// It is a scan, not a pattern, and it is the strictest rule the four had
// in common rather than RFC 5322's: quoted local parts, comments and
// display names are things a person types into a mail client, not into a
// form, and every one of them is a way for an address that reads one way
// to be something else in a header.
package mailaddr

import (
	"strings"
	"unicode"
)

// Bounds from RFC 5321: a mailbox's local part is at most 64 octets and a
// path at most 256, which leaves 254 for the address.
const (
	MaxLocal = 64
	MaxLen   = 254
)

// Valid reports whether addr is an address: one @, a local part of 1 to
// 64 bytes, a domain whose first label is not empty and which has a dot
// with something after it, at most 254 bytes in all, and no space, control,
// angle bracket or double quote anywhere.
func Valid(addr string) bool {
	if len(addr) > MaxLen {
		return false
	}
	at := strings.IndexByte(addr, '@')
	if at < 1 || at > MaxLocal {
		return false
	}
	domain := addr[at+1:]
	if strings.IndexByte(domain, '@') >= 0 {
		return false
	}
	if dot := strings.IndexByte(domain, '.'); dot < 1 || dot == len(domain)-1 {
		return false
	}
	return !strings.ContainsFunc(addr, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '<' || r == '>' || r == '"'
	})
}

// Normal is an address in the one form it is kept and compared in, trimmed
// and in lower case, so that one inbox is one entry; and whether it is an
// address at all (Valid). The newsletter keeps its list in this form, and
// a person is found by it in every store that holds them (quilzo person).
func Normal(addr string) (string, bool) {
	addr = strings.ToLower(strings.TrimSpace(addr))
	return addr, Valid(addr)
}

// In reports whether text holds addr, an address in its Normal form, as an
// address of its own: the whole of a field, or a word in a sentence, in any
// case. An address inside a longer one is not it: ana@example.com is not
// in joana@example.com, nor in ana@example.com.au. Finding a person by
// their address finds what they sent and what names them, and nothing of
// somebody else whose address happens to end the same way, which a search
// for the words alone found and an erasure would then have deleted.
func In(text, addr string) bool {
	if addr == "" || len(text) < len(addr) {
		return false
	}
	lower := strings.ToLower(text)
	for from := 0; from < len(lower); {
		i := strings.Index(lower[from:], addr)
		if i < 0 {
			return false
		}
		i += from
		j := i + len(addr)
		if (i == 0 || !inLocal(lower[i-1])) && (j == len(lower) || !domainGoesOn(lower[j:])) {
			return true
		}
		from = i + 1
	}
	return false
}

// inLocal reports whether c can be part of an address's local part, so an
// address after it is the end of a longer one.
func inLocal(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80 ||
		strings.IndexByte("!#$%&'*+/=?^_`{|}~.-", c) >= 0
}

// domainGoesOn reports whether what follows an address makes its domain a
// longer one: a letter, a digit or a hyphen, or a dot with one of those
// after it. A dot that ends a sentence does not.
func domainGoesOn(rest string) bool {
	label := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c >= 0x80 }
	if label(rest[0]) {
		return true
	}
	return rest[0] == '.' && len(rest) > 1 && label(rest[1])
}
