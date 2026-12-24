// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package profile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The solutions built with the platform: what an installation is for.
const (
	// Websites is sites that install as apps, made by people and agents.
	Websites = "websites"
	// Agents is the control plane for agents, Quilzo's own and others'.
	Agents = "agents"
	// Security, the security programme, is named as its profile is: the
	// profile was the solution before there were others, and what it
	// switches off is what the solution does not use.
)

// ErrUnknown is a feature or a solution there is none of.
var ErrUnknown = errors.New("there is no such thing here")

// Solution is one thing an installation can be for. It is the features of
// the catalogue it uses, and the ready-made packages that suit it: nothing
// else, so choosing one changes what runs and no more.
type Solution struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Summary is what it is for, in a sentence.
	Summary string `json:"summary"`
	// Preview is what is not in it yet, for one that is a preview.
	Preview string `json:"preview,omitempty"`
	// Uses are the features of the catalogue it uses. Every other feature
	// is off unless another chosen solution uses it; what is not in the
	// catalogue is part of every installation.
	Uses []string `json:"uses,omitempty"`
	// Packages are the ready-made feature packages that suit it, by name,
	// offered when it is switched on, and Brings those it comes with unless
	// the person says otherwise.
	Packages []string `json:"packages,omitempty"`
	Brings   []string `json:"brings,omitempty"`
}

// solutions is every solution, in the order they are offered.
var solutions = []Solution{
	{Name: Websites, Title: "Websites and apps",
		Summary: "Sites that install as apps, made by people and agents and published by people: pages, forms, " +
			"bookings, members, a newsletter, chatbots and payments.",
		Uses:     []string{"commerce", "social", "experiments", "personalisation", "boards", "scripts"},
		Packages: []string{"blog", "events"}},
	{Name: Agents, Title: "Agents",
		Summary: "Agents that do real work under one gate, Quilzo's own and other vendors': what each may do, on " +
			"what budget, which steps a person decides, and a receipt for every action.",
		Uses:     []string{"browser-hands", "desktop"},
		Packages: []string{"first-agents"}, Brings: []string{"first-agents"}},
	{Name: Security, Title: "Security programme",
		Summary: "The governed record of a security programme: controls, evidence, tests, sources and approvals, " +
			"with nothing running that the record has no use for.",
		Preview: "The register, evidence, control tests, sources, approvals, risks, exceptions, decisions, metrics and " +
			"the auditor's package are here. The board pack, the trust centre, incidents and vendors are not yet."},
}

// Solutions is every solution, a copy.
func Solutions() []Solution {
	out := make([]Solution, len(solutions))
	for i, s := range solutions {
		s.Uses, s.Packages, s.Brings = slices.Clone(s.Uses), slices.Clone(s.Packages), slices.Clone(s.Brings)
		out[i] = s
	}
	return out
}

// SolutionNamed is one solution by name.
func SolutionNamed(name string) (Solution, bool) {
	for _, s := range Solutions() {
		if s.Name == name {
			return s, true
		}
	}
	return Solution{}, false
}

// SolutionNames is every solution's name, for a message that says what
// there is.
func SolutionNames() []string {
	var out []string
	for _, s := range solutions {
		out = append(out, s.Name)
	}
	return out
}

// PackageRef is a feature package as it was asked for with a solution: the
// digest is what its installer approves, and the record of that approval is
// the package's own (internal/feature).
type PackageRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// Chosen is a solution an installation runs, and the decision that chose
// it.
type Chosen struct {
	Name   string    `json:"name"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
	// Packages are the ones asked for with it.
	Packages []PackageRef `json:"packages,omitempty"`
}

// Chosen is every solution the installation runs, in the order they are
// offered; none is an installation nobody has said the purpose of, which
// runs everything.
func (s *State) Chosen() []Chosen {
	if s == nil {
		return nil
	}
	if len(s.Solutions) == 0 && s.Profile == Security {
		// A profile written before solutions, and the one Closed stands
		// for.
		return []Chosen{{Name: Security, By: s.By, At: s.Since, Reason: s.Reason}}
	}
	return s.Solutions
}

// Runs reports whether a solution is one the installation runs.
func (s *State) Runs(name string) bool {
	return slices.ContainsFunc(s.Chosen(), func(c Chosen) bool { return c.Name == name })
}

// names is the chosen solutions' names, in the order they are offered.
func (s *State) names() []string {
	var out []string
	for _, c := range s.Chosen() {
		out = append(out, c.Name)
	}
	return out
}

// usedBy reports whether the solutions named use a feature. With none
// named, everything is used.
func usedBy(names []string, feature string) bool {
	if len(names) == 0 {
		return true
	}
	for _, name := range names {
		if s, ok := SolutionNamed(name); ok && slices.Contains(s.Uses, feature) {
			return true
		}
	}
	return false
}

// UsedBy is the solutions that use a feature, by name.
func (f Feature) UsedBy() []string {
	var out []string
	for _, s := range solutions {
		if slices.Contains(s.Uses, f.Name) {
			out = append(out, s.Name)
		}
	}
	return out
}

// Difference is what switching solutions changes in what runs.
type Difference struct {
	// On and Off are the features that change.
	On  []Feature `json:"on"`
	Off []Feature `json:"off"`
	// Kept are those a person set themselves, with a reason, that the
	// solutions would now have otherwise. A person's decision about one
	// feature stands until a person takes it back.
	Kept []Feature `json:"kept,omitempty"`
}

func names(fs []Feature) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out
}

// Record is the difference as the audit log holds it.
func (d Difference) Record() (on, off, kept string) {
	return strings.Join(names(d.On), " "), strings.Join(names(d.Off), " "), strings.Join(names(d.Kept), " ")
}

// If is what switching solutions on or off would change, without changing
// anything: what a person reads before they decide, and what the decision
// then does. It refuses what SwitchSolutions refuses, but for the reason
// and the person, who has not decided yet.
func (s *State) If(which []string, on bool) (Difference, error) {
	next, err := s.with(which, on)
	if err != nil {
		return Difference{}, err
	}
	d := Difference{On: []Feature{}, Off: []Feature{}}
	for _, f := range Catalogue() {
		will := usedBy(next, f.Name)
		if ch, ok := s.Last(f.Name); ok {
			if ch.On != will {
				d.Kept = append(d.Kept, f)
			}
			continue
		}
		switch is := s.On(f.Name); {
		case will && !is:
			d.On = append(d.On, f)
		case is && !will:
			d.Off = append(d.Off, f)
		}
	}
	return d, nil
}

// with is the solutions there would be with some switched on or off.
func (s *State) with(which []string, on bool) ([]string, error) {
	word := "off"
	if on {
		word = "on"
	}
	if len(which) == 0 {
		return nil, fmt.Errorf("name the solution to switch %s: %s", word, strings.Join(SolutionNames(), ", "))
	}
	for i, name := range which {
		if _, ok := SolutionNamed(name); !ok {
			return nil, fmt.Errorf("%w: %q is not a solution; there are %s", ErrUnknown, name, strings.Join(SolutionNames(), ", "))
		}
		if slices.Contains(which[:i], name) {
			return nil, fmt.Errorf("%s is named twice", name)
		}
		if s.Runs(name) == on {
			return nil, fmt.Errorf("the %s solution is %s already", name, word)
		}
	}
	var next []string
	for _, sol := range solutions {
		if s.Runs(sol.Name) != slices.Contains(which, sol.Name) {
			next = append(next, sol.Name)
		}
	}
	if len(next) == 0 {
		return nil, fmt.Errorf("an installation that runs no solution runs everything, which is not what switching %s off "+
			"asks for. Switch another on first, or have every feature run: quilzo profile apply standard --reason WHY",
			strings.Join(which, ", "))
	}
	return next, nil
}

// SwitchSolutions turns solutions on or off as one decision, and returns
// what it changed. packages are the feature packages asked for with each.
//
// The first says what an installation is for, and needs no reason beyond
// itself; anything after it changes what somebody chose, and says why.
func (s *State) SwitchSolutions(which []string, on bool, packages map[string][]PackageRef, reason, by string, now time.Time) (Difference, error) {
	d, err := s.If(which, on)
	if err != nil {
		return d, err
	}
	if strings.TrimSpace(by) == "" {
		return d, errors.New("a solution is switched by somebody: nobody was named")
	}
	reason = strings.TrimSpace(reason)
	if s.Profile != "" && reason == "" {
		return d, fmt.Errorf("a reason is required: switching %s changes what this installation runs, and the record has to say why",
			strings.Join(which, " and "))
	}
	next, err := s.with(which, on)
	if err != nil {
		return d, err
	}
	s.run(next, packages, reason, by, now)
	return d, nil
}

// InForce is what the installation runs, in words: the standard profile,
// the security profile, or the solutions it is for.
func (s *State) InForce() string {
	switch s.Name() {
	case Standard, Security:
		return "the " + s.Name() + " profile"
	}
	return said(s.names())
}

func said(names []string) string {
	if len(names) == 1 {
		return "the " + names[0] + " solution"
	}
	return "the " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " solutions"
}

// Because is why a feature that is off is off, as one sentence: what
// refuses it says so, and a refusal nobody can act on is one they route
// around. It names nobody, since the admin answers it to anybody.
func (s *State) Because(f Feature) string {
	if ch, ok := s.Last(f.Name); ok && !ch.On {
		return "An administrator switched it off on " + ch.At.Format("2 January 2006") + ", with a reason the record keeps."
	}
	if s.Name() == Security || s.Name() == Standard {
		return "This installation runs the security profile, which switches it off, because " + f.Why + "."
	}
	why := "This installation runs " + s.InForce() + ", and " + map[bool]string{true: "none of them uses it", false: "it does not use it"}[len(s.names()) > 1] + "."
	if by := f.UsedBy(); len(by) > 0 {
		why += " The " + strings.Join(by, " and ") + " solution does."
	}
	return why
}
