// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"strings"
	"testing"
)

// A name with a mark nobody sees is refused, and one spelt with a joiner
// its script needs is not.
func TestANameHasNoMarkNobodySees(t *testing.T) {
	for _, bad := range []string{"\u202eivar", "ra\u200bvi", "ravi\u200e", "\ufeffravi", "ra\u00advi"} {
		if err := ValidPrincipal(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for _, good := range []string{"ravi", "Ana María", "علی\u200cرضا", "श्री\u200dमान", "山田　太郎", "o'neil", "a@b.example"} {
		if err := ValidPrincipal(good); err != nil {
			t.Errorf("%q was refused: %v", good, err)
		}
	}
}

// Two names that read the same are said to, and nobody is said to read like
// themselves.
func TestNamesThatReadTheSameAreSaidTo(t *testing.T) {
	p := &Policy{}
	for _, who := range []string{"ravi", "anna", "Анна"} {
		if err := p.Grant(Binding{Principal: who, Role: RoleReader, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"rav\u0456": "ravi", "Ravi": "ravi", "ravi\u200d": "ravi", "ｒａｖｉ": "ravi",
		"ravi": "", "ravin": "", "anna": "", "ann": "",
	} {
		if got := p.ReadsLike(name); got != want {
			t.Errorf("%q reads like %q, want %q", name, got, want)
		}
	}
	if p.ReadsLikeWords("ravi") != "" || p.ReadsLikeWords("Ravi") == "" {
		t.Error("the words do not follow what was found")
	}
	// Drawn the same, so the words say which of the two is which.
	if said := p.ReadsLikeWords("rav\u0456"); !strings.Contains(said, "This one has a Cyrillic '\u0456' in it") {
		t.Errorf("what tells them apart is not said: %s", said)
	}
	if err := p.Grant(Binding{Principal: "rav\u0456", Role: RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if said := p.ReadsLikeWords("ravi"); !strings.Contains(said, "The other one has a Cyrillic") {
		t.Errorf("what tells them apart is not said: %s", said)
	}
}
