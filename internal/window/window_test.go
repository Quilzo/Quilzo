// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyAServerOnThisPCIsNamed(t *testing.T) {
	for s, want := range map[string]bool{
		"http://localhost:8080": true, "http://localhost:1": true, "http://localhost": false, "http://localhost:0": false,
		"https://localhost:8080": false, "http://127.0.0.1:8080": false, "http://localhost:8080/": false, "http://localhost:808080": false,
		"http://localhost:8080.example.com": false, "http://example.com:80": false, "": false, "http://localhost:80\n": false,
	} {
		if got := validSites([]string{s}) == nil; got != want {
			t.Errorf("%q is taken: %v", s, got)
		}
	}
	if validSites(nil) == nil {
		t.Error("no site at all is taken")
	}
}

func TestWhatIsAmongTheSites(t *testing.T) {
	sites := []string{"http://localhost:4100", "http://localhost:4101"}
	for s, want := range map[string]bool{
		"http://localhost:4100": true, "http://localhost:4100/": true, "http://localhost:4101/a?b=c#d": true,
		"blob:http://localhost:4100/9f0c": true, "blob:https://example.com/9f0c": false,
		"http://localhost:4102/": false, "http://localhost/": false, "https://localhost:4100/": false, "http://127.0.0.1:4100/": false,
		"http://localhost:4100@example.com/": false, "http://me@localhost:4100/": false, "http://localhost:4100.example.com/": false,
		"javascript:alert(1)": false, "about:blank": false, "": false, "file:///C:/x": false, "%": false,
	} {
		if got := among(sites, s); got != want {
			t.Errorf("%q is among them: %v", s, got)
		}
	}
	if among(nil, "://") || among([]string{}, "") {
		t.Error("nothing is among none")
	}
}

func TestWhatStandsForThePartFromTheInternet(t *testing.T) {
	s := elsewhere(`https://films.example/<script>alert(1)</script>?a="`)
	if !strings.Contains(s, "comes from films.example.") || strings.Contains(s, "<script") {
		t.Error(s)
	}
	if !strings.Contains(elsewhere("%"), "comes from the internet.") {
		t.Error(elsewhere("%"))
	}
}

func TestABoxFitsOnTheScreen(t *testing.T) {
	for _, s := range []string{"", "Shall I?", "What goes?\n\nAll of it."} {
		if brief(s) != s {
			t.Errorf("%q became %q", s, brief(s))
		}
	}
	for _, s := range []string{strings.Repeat("ज", 5000), strings.Repeat("a\n", 500)} {
		got := brief(s)
		if len([]rune(got)) > 1001 || strings.Count(got, "\n") > 15 || !strings.HasSuffix(got, "…") {
			t.Errorf("%d letters in %d lines", len([]rune(got)), strings.Count(got, "\n")+1)
		}
	}
}

func TestASecondFileOfOneName(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "My list.csv")
	for _, want := range []string{"My list.csv", "My list (1).csv", "My list (2).csv"} {
		got := free(at)
		if filepath.Base(got) != want {
			t.Fatalf("%q, want %q", got, want)
		}
		if err := os.WriteFile(got, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWhyAFileDidNotCome(t *testing.T) {
	for why, full := range map[int32]bool{3: false, 1: true, 7: true, 12: true} { // 3 is FILE_NO_SPACE
		if err := cutOff(why, full); err != ErrFull {
			t.Error(why, full, err)
		}
	}
	for _, why := range []int32{0, 1, 2, 4, 12, 26} {
		if err := cutOff(why, false); !errors.Is(err, ErrCutOff) {
			t.Error(why, err)
		}
	}
	if err := cutOff(26, true); !errors.Is(err, ErrCutOff) { // the person stopped it
		t.Error(err)
	}
}

func TestAWindowNeedsAName(t *testing.T) {
	for _, id := range []string{"", "-a", "a-", "A", "a b", "a.b", strings.Repeat("a", 41)} {
		if (Options{ID: id}).validate() == nil {
			t.Errorf("%q is taken for an ID", id)
		}
	}
}
