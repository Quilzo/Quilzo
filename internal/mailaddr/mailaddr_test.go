// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mailaddr

import (
	"strings"
	"testing"
)

func TestAnAddressIsJudgedOneWay(t *testing.T) {
	for addr, want := range map[string]bool{
		"you@example.com":                        true,
		"First.Last+tag@shop.example.co.uk":      true,
		"a@b.c":                                  true,
		"x@a.b.":                                 true,
		strings.Repeat("a", 64) + "@x.org":       true,
		strings.Repeat("a", 65) + "@x.org":       false,
		"a@" + strings.Repeat("d", 248) + ".org": true,
		"a@" + strings.Repeat("d", 249) + ".org": false,
		"":                                       false,
		"you":                                    false,
		"@example.com":                           false,
		"you@":                                   false,
		"you@example":                            false,
		"you@example.":                           false,
		"you@.example.com":                       false,
		"you@ex@ample.com":                       false,
		`"you"@example.com`:                      false,
		"<you@example.com>":                      false,
		"You <you@example.com>":                  false,
		"you @example.com":                       false,
		"you@example.com\n":                      false,
		"you@exa mple.com":                       false,
		"you\x00@example.com":                    false,
	} {
		if got := Valid(addr); got != want {
			t.Errorf("Valid(%q) = %v, want %v", addr, got, want)
		}
	}
}

// One address is one person, however it was typed: Ana@Example.COM is
// ana@example.com.
func TestAnAddressHasOneForm(t *testing.T) {
	for in, want := range map[string]string{
		"Ana@Example.COM":     "ana@example.com",
		"  ana@example.com\t": "ana@example.com",
	} {
		if got, ok := Normal(in); !ok || got != want {
			t.Errorf("Normal(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := Normal("not an address"); ok {
		t.Error("Normal took what is not an address")
	}
}

// An address is found in a field or a sentence as itself, and not inside
// somebody else's that ends or begins the same way.
func TestAnAddressIsFoundAsItself(t *testing.T) {
	const ana = "ana@example.com"
	for text, want := range map[string]bool{
		"ana@example.com":                       true,
		"Ana@Example.COM":                       true,
		"please write to ana@example.com.":      true,
		"<ana@example.com>, or call":            true,
		"mailto:ana@example.com":                true,
		"joana@example.com":                     false,
		"ana.ana@example.com":                   false,
		"ana@example.com.au":                    false,
		"ana@example.community":                 false,
		"ana@example.com-mail.org":              false,
		"joana@example.com and ana@example.com": true,
		"nothing here":                          false,
		"":                                      false,
	} {
		if got := In(text, ana); got != want {
			t.Errorf("In(%q) = %v, want %v", text, got, want)
		}
	}
}
