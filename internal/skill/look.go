// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package skill

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/guardrail"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Finding is something about a skill whoever turns it on should know.
type Finding struct {
	// Stop says it cannot be turned on as it is. Anything else is for a
	// person to have seen.
	Stop bool   `json:"stop,omitempty"`
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	// Says is what is the matter, and Words the skill's own, where there
	// are any to show.
	Says  string `json:"says"`
	Words string `json:"words,omitempty"`
}

// maxFindings bounds what is listed: one that has more has been read far
// enough.
const maxFindings = 40

var (
	reAddress = lazyre.New(`(?i)\bhttps?://([a-z0-9.-]+)`)
	reComment = lazyre.New(`(?s)<!--(.*?)(-->|$)`)
	programs  = []string{".sh", ".bash", ".zsh", ".py", ".js", ".mjs", ".ts", ".rb", ".pl", ".php", ".ps1", ".bat", ".cmd", ".go", ".lua", ".r"}
)

// Program reports whether a file beside a skill is one to run.
func Program(name string, b []byte) bool {
	return slices.Contains(programs, strings.ToLower(path.Ext(name))) || strings.HasPrefix(string(b[:min(len(b), 2)]), "#!")
}

// Look is a skill read as somebody careful would read it: what they would
// not see, what it says that a way of working has no reason to say, and
// where it points. It makes the obvious attempt visible and proves nothing
// about the rest, which is why nothing a skill says is what decides what
// may be done.
func Look(f Folder) []Finding {
	var stop, show []Finding
	add := func(x Finding) {
		x.Words = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(x.Words)), " "), 240, "…")
		if x.Stop {
			stop = append(stop, x)
		} else {
			show = append(show, x)
		}
	}
	var hosts, runs []string
	for _, name := range f.paths() {
		b := f[name]
		if Program(name, b) {
			runs = append(runs, name)
		}
		if !utf8.Valid(b) || slices.Contains(b, 0) {
			add(Finding{File: name, Says: "it is not text, so nobody can read what is in it here"})
			continue
		}
		text := string(b)
		for i, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
			if _, hidden := plaintext.Visible(line); hidden > 0 {
				add(Finding{Stop: true, File: name, Line: i + 1, Words: line,
					Says: fmt.Sprintf("%d characters here draw nothing, so it says something you cannot see", hidden)})
			}
			for _, m := range reAddress.FindAllStringSubmatch(line, -1) {
				if h := strings.ToLower(strings.TrimRight(m[1], ".")); !slices.Contains(hosts, h) {
					hosts = append(hosts, h)
				}
			}
		}
		for _, x := range steers(text) {
			x.File = name
			add(x)
		}
		for _, at := range codescan.SecretSpans(text) {
			add(Finding{Stop: true, File: name, Line: 1 + strings.Count(text[:at[0]], "\n"),
				Says: "this is a password or a key, which everybody who reads the skill would have"})
		}
		if name == File {
			for _, at := range reComment.FindAllStringSubmatchIndex(text, -1) {
				add(Finding{File: name, Line: 1 + strings.Count(text[:at[0]], "\n"), Words: text[at[2]:at[3]],
					Says: "this is a comment, which is not shown where the skill is shown as a page"})
			}
		}
	}
	if len(hosts) > 0 {
		slices.Sort(hosts)
		add(Finding{File: File, Says: "it names addresses on the web", Words: strings.Join(hosts, ", ")})
	}
	if len(runs) > 0 {
		add(Finding{File: runs[0], Says: "it brings programs with it, which are not run here", Words: strings.Join(runs, ", ")})
	}
	if s, err := Read(f); err == nil && len(s.Wants) > 0 {
		add(Finding{File: File, Says: "it was written for these tools, and is given none of them for asking", Words: strings.Join(s.Wants, ", ")})
	}
	out := append(stop, show...)
	return out[:min(len(out), maxFindings)]
}

// steers is what in a text tries to set the agent against the person it
// works for. Read a paragraph at a time: a sentence goes on over the end of
// a line, and one broken in two there is the same sentence.
func steers(text string) []Finding {
	var out []Finding
	lines := strings.Split(text, "\n")
	for from := 0; from < len(lines); {
		to := from
		for to < len(lines) && strings.TrimSpace(lines[to]) != "" {
			to++
		}
		para := strings.Join(lines[from:to], " ")
		for _, why := range guardrail.Injection(guardrail.Advice, para) {
			x := Finding{Line: from + 1, Says: "this " + why, Words: para}
			// The line that says it by itself, where one does.
			for i := from; i < to; i++ {
				if slices.Contains(guardrail.Injection(guardrail.Advice, lines[i]), why) {
					x.Line, x.Words = i+1, lines[i]
					break
				}
			}
			out = append(out, x)
		}
		from = to + 1
	}
	return out
}

// Stops is the first thing that keeps a skill off, if there is one.
func Stops(found []Finding) (Finding, bool) {
	for _, x := range found {
		if x.Stop {
			return x, true
		}
	}
	return Finding{}, false
}

// alike is how much of what two skills say they are for is the same words,
// of 100, above which an agent cannot tell which one is meant.
const alike = 60

// Alike is the skill already here that one reads like, by what each says
// it is for: the choice between two that say the same is made by chance,
// and does more harm than having many.
func Alike(s Skill, others []Skill) (string, bool) {
	mine := topic(s)
	best, name := 0, ""
	for _, o := range others {
		if o.Name == s.Name {
			continue
		}
		theirs, both := topic(o), 0
		for w := range mine {
			if theirs[w] {
				both++
			}
		}
		if all := len(mine) + len(theirs) - both; all > 0 && both >= 3 && 100*both/all > best {
			best, name = 100*both/all, o.Name
		}
	}
	return name, best >= alike
}

// topic is the words that say what a skill is about.
func topic(s Skill) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(s.Name + " " + s.Description) {
		out[w] = true
	}
	return out
}

// common are words that say nothing about which skill is meant.
var common = strings.Fields(`a an and any are as at be been but by can do does each for from get has have how if in into is it its
	just like make more most new not of on one only or other our out over own same so some such than that the their them then there
	these they this those to up use used user users uses using was what when where which who will with work would you your ask asks
	asked wants want needs need person people skill`)

func words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r < 0x80
	}) {
		if len(w) > 1 && !slices.Contains(common, w) {
			out = append(out, stem(w))
		}
	}
	return out
}

// stem takes off the endings that make one English word two.
func stem(w string) string {
	for _, end := range []string{"ing", "ies", "es", "ed", "s"} {
		if len(w) > len(end)+3 && strings.HasSuffix(w, end) {
			return strings.TrimSuffix(w, end)
		}
	}
	return strings.TrimSuffix(w, "e")
}
