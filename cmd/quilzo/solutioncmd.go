// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/profile"
)

// What an installation is for (internal/profile's solutions): the command,
// the question a first setup asks, and the one switch the command, the
// admin and the API all go through.

func declareSolutioncmd() {
	registerCLI(cliModule{
		module:  "profile",
		command: "solution",
		heading: whatRunsHeading,
		help: "  quilzo solution list                     what this installation is for: websites, agents, a security programme\n" +
			"  quilzo solution show NAME                what switching it on or off would change, and the packages that suit it\n" +
			"  quilzo solution on NAME... [--packages LIST|none] [--reason WHY]   run what it uses too, and ask for\n" +
			"                                           its ready-made packages\n" +
			"  quilzo solution off NAME... --reason WHY   stop running what only it uses; what it stored stays\n",
		run: cmdSolution,
		needs: map[string]need{
			"solution":      {action: auth.ActGrant},
			"solution list": {action: auth.ActView},
			"solution show": {action: auth.ActView},
		},
		area:       auth.AreaCompliance,
		bare:       "list",
		reads:      [][]string{{"solution", "list"}, {"solution", "show", profile.Agents}},
		absent:     []string{"solution", "show", "nowhere"},
		notForRuns: "an administrator's decision: what the installation is for",
	})
}

// ready is a feature package this program ships, for a person to install as
// they would any other.
type ready struct {
	p *feature.Package
	// about is what it gives them, where its purpose is what an approver
	// reads.
	about string
}

// readyMade is every ready-made package, in the order they are offered: on
// the Make screen, by quilzo feature ready, and with the solutions they
// suit. A variable, so a test can ship one that needs two approvals.
var readyMade = func() []ready {
	agents := feature.FirstAgentsPackage()
	return []ready{
		{blogPackage(), "Posts, newest first: a page for each, older ones a page at a time, a feed " +
			"readers follow, and when each went out and who wrote it for search engines."},
		{eventsPackage(), "What is on: a page of events still to come, a page for each with when " +
			"and where for search engines, and a calendar visitors subscribe to. Events leave the list " +
			"when they are over."},
		{agents, agents.Purpose},
	}
}

func readyNamed(name string) (ready, bool) {
	all := readyMade()
	i := slices.IndexFunc(all, func(r ready) bool { return r.p.Name == name })
	if i < 0 {
		return ready{}, false
	}
	return all[i], true
}

// offeredPackage is a ready-made package that suits a solution, and whether
// this store has it.
type offeredPackage struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	About string `json:"about"`
	// Brought is one the solution comes with unless a person says not.
	Brought bool `json:"brought,omitempty"`
	// State is "installed", "waiting" for a second person, or empty.
	State string `json:"state,omitempty"`
}

// solutionView is a solution as every surface shows it.
type solutionView struct {
	profile.Solution
	On bool `json:"on"`
	// Chosen is the decision that chose it, when it runs.
	Chosen *profile.Chosen `json:"chosen,omitempty"`
	// Offers are the ready-made packages that suit it.
	Offers []offeredPackage `json:"offers,omitempty"`
	// Would is what switching it the other way would change, and Refused
	// why it cannot be.
	Would   *profile.Difference `json:"would,omitempty"`
	Refused string              `json:"refused,omitempty"`
}

func viewSolutions(root string, st *profile.State) ([]solutionView, error) {
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil, err
	}
	waiting, err := pendingFeatures(root)
	if err != nil {
		return nil, err
	}
	var out []solutionView
	for _, sol := range profile.Solutions() {
		v := solutionView{Solution: sol, On: st.Runs(sol.Name)}
		if i := slices.IndexFunc(st.Chosen(), func(c profile.Chosen) bool { return c.Name == sol.Name }); i >= 0 {
			c := st.Chosen()[i]
			v.Chosen = &c
		}
		if d, err := st.If([]string{sol.Name}, !v.On); err != nil {
			v.Refused = err.Error()
		} else {
			v.Would = &d
		}
		for _, name := range sol.Packages {
			r, ok := readyNamed(name)
			if !ok {
				return nil, fmt.Errorf("the %s solution offers %s, which this version does not ship", sol.Name, name)
			}
			o := offeredPackage{Name: name, Title: r.p.Title, About: r.about, Brought: slices.Contains(sol.Brings, name)}
			switch {
			case installed[name] != nil:
				o.State = "installed"
			case slices.ContainsFunc(waiting, func(p feature.Pending) bool { return p.Name == name }):
				o.State = "waiting"
			}
			v.Offers = append(v.Offers, o)
		}
		out = append(out, v)
	}
	return out, nil
}

// solutionSwitch is one decision about what the installation is for.
type solutionSwitch struct {
	Names []string
	On    bool
	// Packages are the ready-made packages to ask for with them. Nil is
	// the ones they come with, and empty is none.
	Packages []string
	Reason   string
	Surface  string
}

// solutionSwitched is what the decision did.
type solutionSwitched struct {
	Solutions []string `json:"solutions"`
	On        bool     `json:"on"`
	Runs      string   `json:"runs"`
	profile.Difference
	Manifest string `json:"manifest"`
	Key      string `json:"key"`
	// Packages is what became of each package asked for.
	Packages []packageAsked `json:"packages,omitempty"`
	// Stay are the installed packages a solution switched off came with:
	// what they made is content, and stays until somebody removes it.
	Stay []string `json:"stay,omitempty"`
}

// packageAsked is a package a solution was switched on with: installed, or
// waiting for a second person under a request, or not installed and why.
type packageAsked struct {
	profile.PackageRef
	Title   string `json:"title"`
	State   string `json:"state"`
	Request string `json:"request,omitempty"`
	Alone   bool   `json:"alone,omitempty"`
	Why     string `json:"why,omitempty"`
}

// switchSolutions makes the decision, as c, who must administer the store:
// what runs changes in one write, with one record and one signed manifest,
// and the packages asked for with it are then installed as any package is,
// each with its own approval. What would stop a package is found before
// anything is written.
func switchSolutions(root string, c *Caller, in solutionSwitch) (solutionSwitched, error) {
	out := solutionSwitched{Solutions: in.Names, On: in.On}
	if err := authorise(root, c, auth.ActGrant, "/"); err != nil {
		return out, err
	}
	if c.Kind == audit.KindAI {
		return out, errBlocked{errors.New("what an installation is for is a person's to say. A model may read it and not change it")}
	}
	asked, refs, err := solutionPackages(root, c, in)
	if err != nil {
		return out, err
	}
	detail := map[string]string{"solution": strings.Join(in.Names, " "), "reason": in.Reason}
	if in.Surface != "" {
		detail["surface"] = in.Surface
	}
	if len(asked) > 0 {
		detail["packages"] = namesAsked(asked)
	}
	action := "profile.solution.off"
	if in.On {
		action = "profile.solution.on"
	}
	sm, err := changeProfile(root, c, action, detail, func(st *profile.State, now time.Time) error {
		for _, ch := range st.Chosen() {
			if in.On || !slices.Contains(in.Names, ch.Name) {
				continue
			}
			for _, p := range ch.Packages {
				out.Stay = append(out.Stay, p.Name)
			}
		}
		var err error
		if out.Difference, err = st.SwitchSolutions(in.Names, in.On, refs, in.Reason, c.Name, now); err != nil {
			return err
		}
		out.Runs = st.InForce()
		on, off, kept := out.Difference.Record()
		for k, v := range map[string]string{"features_on": on, "features_off": off, "features_kept": kept} {
			if v != "" {
				detail[k] = v
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Manifest, out.Key = sm.Digest, sm.Signature.KeyID
	if len(out.Stay) > 0 {
		installed, err := loadInstalledFeatures(root)
		if err != nil {
			return out, err
		}
		out.Stay = slices.DeleteFunc(out.Stay, func(name string) bool { return installed[name] == nil })
	}
	out.Packages = installAsked(root, c, asked)
	return out, nil
}

// installAsked installs the packages a decision asked for as any package
// is, and says what became of each.
func installAsked(root string, c *Caller, asked []askedPackage) []packageAsked {
	var out []packageAsked
	for _, a := range asked {
		one := packageAsked{PackageRef: a.ref, Title: a.p.Title, State: "installed"}
		switch o, err := requestFeature(root, a.p, a.body, c, false, false, nil); {
		case err != nil:
			one.State, one.Why = "not installed", err.Error()
		case o.Waiting != nil:
			one.State, one.Request = "waiting", o.Waiting.ID
		default:
			one.Alone = o.Alone
		}
		out = append(out, one)
	}
	return out
}

// namesAsked is the packages asked for, as the record of a decision has them.
func namesAsked(asked []askedPackage) string {
	var names []string
	for _, a := range asked {
		names = append(names, a.p.Name+" "+a.p.Version)
	}
	return strings.Join(names, ", ")
}

// printAsked is what became of each package asked for, at the terminal.
func printAsked(asked []packageAsked) {
	for _, p := range asked {
		switch p.State {
		case "waiting":
			w.Human("  %s needs a second person: quilzo feature approve %s\n", p.Name, p.Request)
		case "installed":
			w.Human("  installed %s %s%s\n", p.Name, p.Version, map[bool]string{true: ", approved alone, and the record says so"}[p.Alone])
		default:
			w.Human("  %s%s was not installed: %s%s\n", yellow, p.Name, p.Why, reset)
		}
	}
}

// packagesInWords is what became of the packages asked for, and of those a
// solution switched off had brought, for the screen that asked.
func (d solutionSwitched) packagesInWords() string {
	var said strings.Builder
	for _, p := range d.Packages {
		switch p.State {
		case "waiting":
			said.WriteString(p.Title + " waits for a second person to approve it. ")
		case "installed":
			said.WriteString(p.Title + " is installed. ")
		default:
			said.WriteString(p.Title + " was not installed: " + p.Why + ". ")
		}
	}
	if len(d.Stay) > 0 {
		said.WriteString("What it brought stays, with everything in it: " + strings.Join(d.Stay, ", ") + ". ")
	}
	return said.String()
}

// askedPackage is a ready-made package on its way in.
type askedPackage struct {
	p    *feature.Package
	body []byte
	ref  profile.PackageRef
}

// solutionPackages is the packages a decision asks for, each read, checked
// and found to be one its caller may install, before anything is written.
// One that is installed or waiting already is not asked for again.
func solutionPackages(root string, c *Caller, in solutionSwitch) ([]askedPackage, map[string][]profile.PackageRef, error) {
	if !in.On {
		if len(in.Packages) > 0 {
			return nil, nil, errMisused{errors.New("packages are asked for with a solution switched on; what one brought stays until quilzo feature remove takes it out")}
		}
		return nil, nil, nil
	}
	st, err := profile.Load(profilePath(root))
	if err != nil {
		return nil, nil, err
	}
	views, err := viewSolutions(root, st)
	if err != nil {
		return nil, nil, err
	}
	left := map[string]bool{}
	for _, name := range in.Packages {
		left[name] = true
	}
	var asked []askedPackage
	refs := map[string][]profile.PackageRef{}
	for _, v := range views {
		if !slices.Contains(in.Names, v.Name) {
			continue
		}
		for _, o := range v.Offers {
			want := left[o.Name] || in.Packages == nil && o.Brought
			delete(left, o.Name)
			if !want || o.State != "" {
				continue
			}
			r, _ := readyNamed(o.Name)
			a, err := askFor(root, c, r.p)
			if err != nil {
				return nil, nil, err
			}
			asked = append(asked, a)
			refs[v.Name] = append(refs[v.Name], a.ref)
		}
	}
	for _, name := range in.Packages {
		if left[name] {
			return nil, nil, errNotFound{fmt.Errorf("%q is not a package that suits %s; quilzo solution show NAME says which do",
				name, strings.Join(in.Names, " or "))}
		}
	}
	return asked, refs, nil
}

// askFor reads and checks a ready-made package as its installer will.
func askFor(root string, c *Caller, ready *feature.Package) (askedPackage, error) {
	if err := authorise(root, c, auth.ActInstall, "/"); err != nil {
		return askedPackage{}, fmt.Errorf("%s is installed by whoever may install one: %w", ready.Name, err)
	}
	body, err := readyPackage(root, ready)
	if err != nil {
		return askedPackage{}, err
	}
	p, body, err := readFeatureBytes(root, body, "")
	if err != nil {
		return askedPackage{}, err
	}
	if err := featureNeeds(root, c, p); err != nil {
		return askedPackage{}, err
	}
	st, _, err := featureState(root)
	if err != nil {
		return askedPackage{}, err
	}
	if plan := p.MakePlan(st, nil); len(plan.Conflicts) > 0 {
		return askedPackage{}, errBlocked{fmt.Errorf("%s cannot be installed here: %s. Leave it out with "+
			"quilzo solution on NAME --packages none, or name the others", p.Name, strings.Join(plan.Conflicts, "; "))}
	}
	digest, err := p.Digest()
	if err != nil {
		return askedPackage{}, err
	}
	return askedPackage{p: p, body: body, ref: profile.PackageRef{Name: p.Name, Version: p.Version, Digest: digest}}, nil
}

// cmdSolution is `quilzo solution [list] | show NAME | on NAME... | off
// NAME...`.
func cmdSolution(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return solutionList(root)
	case "show":
		return solutionShow(root, args[1:])
	case "on", "off":
		return solutionChange(root, args[0] == "on", args[1:])
	}
	return errMisused{fmt.Errorf("unknown solution command %q; try list, show, on or off", args[0])}
}

// solutionsNow is every solution, for whoever may read what runs here.
func solutionsNow(root string) ([]solutionView, *profile.State, error) {
	if err := authorise(root, resolveCaller(root, ""), auth.ActView, auth.AreaCompliance); err != nil {
		return nil, nil, err
	}
	st, err := profile.Load(profilePath(root))
	if err != nil {
		return nil, nil, err
	}
	v, err := viewSolutions(root, st)
	return v, st, err
}

func solutionList(root string) error {
	views, st, err := solutionsNow(root)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"runs": st.InForce(), "solutions": views}) {
		return nil
	}
	if len(st.Chosen()) == 0 {
		w.Human("%snobody has said what this installation is for%s, so everything runs\n", bold, reset)
	} else {
		w.Human("%sthis installation runs %s%s\n", bold, st.InForce(), reset)
	}
	for _, v := range views {
		w.Human("\n  %s  %-10s %s%s\n", map[bool]string{true: "on ", false: "off"}[v.On], v.Name, v.Title,
			map[bool]string{true: " (preview)"}[v.Preview != ""])
		w.Human("       %s%s%s\n", dim, v.Summary, reset)
	}
	w.Human("\n  %squilzo solution show NAME says what switching one would change%s\n", dim, reset)
	return nil
}

func solutionShow(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo solution show NAME")}
	}
	views, _, err := solutionsNow(root)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(views, func(v solutionView) bool { return v.Name == args[0] })
	if i < 0 {
		return errNotFound{fmt.Errorf("%q is not a solution; there are %s", args[0], strings.Join(profile.SolutionNames(), ", "))}
	}
	v := views[i]
	if w.JSON(v) {
		return nil
	}
	w.Human("%s%s%s, which is %s\n  %s\n", bold, v.Title, reset, onOff(v.On), v.Summary)
	if v.Preview != "" {
		w.Human("  %sA preview. %s%s\n", yellow, v.Preview, reset)
	}
	if v.Chosen != nil && !v.Chosen.At.IsZero() {
		w.Human("  %sswitched on %s by %s%s%s\n", dim, v.Chosen.At.Format("2 January 2006"), v.Chosen.By,
			map[bool]string{true: ": " + v.Chosen.Reason}[v.Chosen.Reason != ""], reset)
	}
	if v.Refused != "" {
		w.Human("\n  %s\n", v.Refused)
	} else {
		w.Human("\n  switching it %s\n", onOff(!v.On))
		printDifference(*v.Would)
	}
	if len(v.Offers) > 0 {
		w.Human("\n  ready-made packages that suit it\n")
		for _, o := range v.Offers {
			said := o.State
			if said == "" && o.Brought {
				said = "comes with it"
			}
			w.Human("    %-14s %s%s\n", o.Name, o.Title, map[bool]string{true: ": " + said}[said != ""])
		}
	}
	return nil
}

// printDifference is what switching a solution changes, in words.
func printDifference(d profile.Difference) {
	line := func(label string, fs []profile.Feature) {
		if len(fs) == 0 {
			return
		}
		var titles []string
		for _, f := range fs {
			titles = append(titles, f.Title)
		}
		w.Human("    %-22s %s\n", label, strings.Join(titles, ", "))
	}
	line("switches on", d.On)
	line("switches off", d.Off)
	line("leaves as somebody set", d.Kept)
	if len(d.On)+len(d.Off) == 0 {
		w.Human("    changes no feature that runs\n")
	}
}

func solutionChange(root string, on bool, args []string) error {
	word := onOff(on)
	fs := flag.NewFlagSet("solution "+word, flag.ContinueOnError)
	reason := fs.String("reason", "", "why: kept in the record and in the signed manifest")
	packages := fs.String("packages", "", "the ready-made packages to ask for with it, or none; without it, the ones it comes with")
	var pos []string
	if err := parseFlags(fs, args, &pos, len(profile.SolutionNames())); err != nil {
		return err
	}
	if len(pos) == 0 {
		return errMisused{fmt.Errorf("usage: quilzo solution %s NAME [--reason WHY]; there are %s", word, strings.Join(profile.SolutionNames(), ", "))}
	}
	in := solutionSwitch{Names: commaNames(pos...), On: on, Reason: *reason}
	if *packages != "" {
		if in.Packages = commaNames(*packages); slices.Equal(in.Packages, []string{"none"}) {
			in.Packages = []string{}
		}
	}
	did, err := switchSolutions(root, resolveCaller(root, ""), in)
	if err != nil {
		return err
	}
	if w.JSON(did) {
		return nil
	}
	w.Human("%sthis installation runs %s now%s\n", bold, did.Runs, reset)
	printDifference(did.Difference)
	printAsked(did.Packages)
	if len(did.Stay) > 0 {
		w.Human("  what it brought stays, with everything in it: %s. quilzo feature remove NAME takes one out\n", strings.Join(did.Stay, ", "))
	}
	w.Human("  %sthe signed feature manifest is now %s%s\n", dim, did.Manifest, reset)
	return nil
}

// commaNames is names given as words, or as one word with commas.
func commaNames(words ...string) []string {
	var out []string
	for _, word := range words {
		for _, name := range strings.Split(word, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

// applySolutionsAtInit has a store run the solutions `quilzo init` was told
// or its question was answered with, when nobody has used it yet. A store
// already in use is an administrator's to change, with a reason.
//
// Its packages are not installed here. They are content and agents, which a
// person installs, and at init nobody has signed in; the starting screen
// offers them.
func applySolutionsAtInit(root string, names []string, created bool) error {
	st, err := profile.Load(profilePath(root))
	if err != nil {
		return err
	}
	same := len(st.Chosen()) == len(names) && !slices.ContainsFunc(names, func(name string) bool { return !st.Runs(name) })
	if same && st.Profile != "" {
		w.Human("  %s%s: in force already%s\n", dim, st.InForce(), reset)
		return nil
	}
	if !created && !nobodyHasBeenHere(root) {
		return errBlocked{errors.New("this store is in use, so what it is for is an administrator's to change: " +
			"quilzo solution on NAME --reason WHY, or quilzo profile apply security|standard --reason WHY")}
	}
	byInit := &Caller{Name: "quilzo init", Kind: audit.KindService, Verified: true}
	reason := ""
	if st.Profile != "" {
		reason = "quilzo init"
	}
	// The packages they come with are installed too, by the person at the
	// keyboard: an agent is answered for by somebody, and that is them
	// until there is an administrator (firstAnswersForAgents).
	person := resolveCaller(root, "")
	asked, refs, err := solutionPackages(root, person, solutionSwitch{On: true,
		Names: slices.DeleteFunc(slices.Clone(names), st.Runs)})
	if err != nil {
		return err
	}
	detail := map[string]string{"by": "init"}
	if len(asked) > 0 {
		detail["packages"] = namesAsked(asked)
	}
	if _, err := writeProfile(root, byInit, "profile.applied", detail,
		func(now *profile.State, at time.Time) error {
			if err := now.StartWith(names, refs, reason, byInit.Name, at); err != nil {
				return err
			}
			st = now
			return nil
		}); err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	off := "every feature runs"
	if n := len(st.Off()); n > 0 {
		off = count(n, "feature") + " it has no use for " + map[bool]string{true: "is", false: "are"}[n == 1] + " switched off"
	}
	w.Human("  %s%s: %s, and the signed manifest is CM-7 evidence (quilzo profile)%s\n", dim, st.InForce(), off, reset)
	printAsked(installAsked(root, person, asked))
	return nil
}

// asksWhatFor reports whether `quilzo init` asks what the installation is
// for: there is a person at both ends, the store is new and the line did not
// say. Everybody else is told how to say it, by the help and the starting
// screen, and a script's init does what it always has.
func asksWhatFor(root string, created bool) bool {
	return created && w.Mode != out.JSON && stdinIsTerminal() && out.IsTerminal(os.Stdout) && !fileExists(profilePath(root))
}

// askWhatFor asks it, and answers the solutions named, none for a person who
// decides later. An answer it cannot read is asked again and not guessed.
func askWhatFor(in io.Reader) ([]string, error) {
	all := profile.Solutions()
	w.Human("\n%sWhat is this installation for?%s It runs what that uses and leaves the rest off, and\n"+
		"  quilzo solution changes it at any time.\n\n", bold, reset)
	for i, s := range all {
		w.Human("  %d  %s%s\n     %s%s%s\n", i+1, s.Title, map[bool]string{true: " (preview)"}[s.Preview != ""], dim, s.Summary, reset)
	}
	lines := bufio.NewReader(in)
	for {
		w.Human("\nNumbers or names, with commas between, or Enter to decide later: ")
		line, err := lines.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			w.Human("\n")
			if errors.Is(err, io.EOF) {
				return nil, nil
			}
			return nil, err
		}
		names := commaNames(strings.Fields(line)...)
		wrong := ""
		for i, name := range names {
			if n, err := strconv.Atoi(name); err == nil && n >= 1 && n <= len(all) {
				names[i] = all[n-1].Name
			}
			if _, ok := profile.SolutionNamed(names[i]); !ok {
				wrong = name
			}
		}
		if wrong == "" {
			slices.Sort(names)
			return slices.Compact(names), nil
		}
		w.Human("  %q is none of them\n", wrong)
		if err != nil {
			return nil, nil // the input ended with an answer nobody can read
		}
	}
}
