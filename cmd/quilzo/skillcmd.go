// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/skill"
)

// How kinds of work are done here (internal/skill):
//
//	quilzo skill list                    what there is, and when each is used
//	quilzo skill show NAME               the whole of one, and its fingerprint
//	quilzo skill add WHAT                a folder, a zip, a SKILL.md or an address
//	quilzo skill on NAME --read HASH     let the assistant pick it, having read it
//	quilzo skill asked NAME --read HASH  only when somebody names it
//	quilzo skill off NAME
//	quilzo skill remove NAME

// skillStore is where the site's skills are kept.
func skillStore(root string) *skill.Store {
	return &skill.Store{Dir: filepath.Join(root, "skills"), State: filepath.Join(root, "skills.json")}
}

// withSkills is a declaration told how its work is done, from the skills it
// names as they are now. One that is off, has changed since it was turned on
// or is gone stops it, and says which: work done some other way than somebody
// asked for looks the same until it is read.
func withSkills(root string, m agent.Manifest) (agent.Manifest, error) {
	for _, name := range m.Skills {
		says, err := skillStore(root).Open(name)
		if errors.Is(err, skill.ErrNone) {
			err = fmt.Errorf("there is no skill called %s here", name)
		}
		if err != nil {
			return m, fmt.Errorf("%s works by a skill it cannot use: %w (quilzo skill list)", m.Name, err)
		}
		m.Instructions = strings.TrimSpace(m.Instructions + "\n\n" + skill.Told(name, says))
	}
	if len(m.Skills) > 0 && len(m.Instructions) > maxTold {
		return m, fmt.Errorf("%s is told %d KB of how to work with every decision it makes, and the most is %d KB: name fewer skills, or shorter ones",
			m.Name, len(m.Instructions)>>10, maxTold>>10)
	}
	return m, nil
}

// skillsAsTheyWere is the skills a declaration works by, each with the short
// fingerprint of what it says now, for the record of a run.
func skillsAsTheyWere(root string, m agent.Manifest) string {
	var out []string
	for _, name := range m.Skills {
		if h, err := skillStore(root).Get(name); err == nil {
			out = append(out, name+" "+seckit.Short(h.Digest))
		}
	}
	return strings.Join(out, ", ")
}

// maxTold bounds what a declaration and its skills say together: it is sent,
// and paid for, with every decision of a run.
const maxTold = 2 * skill.MaxBody

// workingBy names the agents that work by a skill, which do not run while it
// is off.
func workingBy(root, name string) []string {
	set, err := loadAgents(root)
	if err != nil {
		return nil
	}
	var out []string
	for n, m := range set.Agents {
		if slices.Contains(m.Skills, name) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// sayWorkingBy says which agents stop, when a skill they work by is no
// longer in use.
func sayWorkingBy(root, name string) {
	if _, err := skillStore(root).Open(name); err == nil {
		return
	}
	if who := workingBy(root, name); len(who) > 0 {
		w.Human("%s%s works by it, and does not run until it is in use again%s\n", yellow, strings.Join(who, ", "), reset)
	}
}

// skillHooks is the skills as the admin shows them.
func skillHooks(root string) *admin.Skills {
	return &admin.Skills{Store: skillStore(root), Fetch: fetchSkills}
}

// fetchSkills reads the skills at an address: a zip, a SKILL.md, or the page
// of a repository or a folder of one.
func fetchSkills(ctx context.Context, address string) ([]skill.Brought, error) {
	from, within, err := skill.Address(address)
	if err != nil {
		return nil, err
	}
	c := fetch.For("import")
	c.Limits.MaxBytes = skill.MaxZip
	res, err := c.Get(ctx, from)
	if err != nil {
		return nil, err
	}
	got, err := skill.Unpack(res.Body, within)
	if err != nil {
		return nil, fmt.Errorf("what is there is not a skill: %w", err)
	}
	return got, nil
}

func cmdSkill(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["skill"]}
	}
	st, rest := skillStore(root), args[1:]
	switch args[0] {
	case "list":
		if _, err := positionals(rest, 0); err != nil {
			return err
		}
		return skillList(st)
	case "show":
		return skillShow(st, rest)
	case "add", "on", "asked", "off", "remove", "rm":
		return teach(root, st, resolveCaller(root, flagToken), args[0], rest)
	}
	return errMisused{fmt.Errorf("unknown skill command %q; try list, show, add, on, asked, off or remove", args[0])}
}

// teach changes the skills there are, or when one is used. A person's:
// an agent that could would be deciding how it is to work.
func teach(root string, st *skill.Store, caller *Caller, what string, args []string) error {
	if caller.Kind == audit.KindAI {
		return errors.New("a person decides how an agent works: it brings, turns on and takes away no skill")
	}
	switch what {
	case "add":
		return skillAdd(root, st, caller, args)
	case "on", "asked", "off":
		return skillUse(root, st, caller, what, args)
	}
	return skillRemove(root, st, caller, args)
}

// skillWhen is when a skill is used, in words.
func skillWhen(h skill.Held) string {
	switch {
	case h.Broken != "":
		return red + "cannot be read" + reset
	case h.Changed:
		return yellow + "changed since it was turned on, so off" + reset
	case h.When == skill.On:
		return green + "picked when it fits" + reset
	case h.When == skill.Asked:
		return "used when it is named"
	}
	return dim + "off" + reset
}

func skillList(st *skill.Store) error {
	all, err := st.List()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"skills": all}) {
		return nil
	}
	for _, h := range all {
		w.Human("%s%s%s  %s\n    %s\n", bold, h.Name, reset, skillWhen(h), onOneLine(clip(h.Description, 160)))
	}
	w.Human("%sthe whole of one: quilzo skill show NAME%s\n", dim, reset)
	return nil
}

func oneSkill(args []string, usage string) (string, error) {
	pos, err := positionals(args, 1)
	if err != nil {
		return "", err
	}
	if len(pos) != 1 {
		return "", errMisused{errors.New("usage: quilzo skill " + usage)}
	}
	return pos[0], nil
}

func getSkill(st *skill.Store, name string) (skill.Held, error) {
	h, err := st.Get(name)
	if errors.Is(err, skill.ErrNone) {
		return h, errNotFound{fmt.Errorf("there is no skill called %q: quilzo skill list", clip(onOneLine(name), 80))}
	}
	return h, err
}

func skillShow(st *skill.Store, args []string) error {
	name, err := oneSkill(args, "show NAME")
	if err != nil {
		return err
	}
	h, err := getSkill(st, name)
	if err != nil {
		return err
	}
	if w.JSON(h) {
		return nil
	}
	sayskill(h)
	return nil
}

// sayskill prints a skill whole, with what to know before it is used.
func sayskill(h skill.Held) {
	w.Human("%s%s%s  %s\n", bold, h.Name, reset, skillWhen(h))
	if h.Broken != "" {
		w.Human("  %s\n", h.Broken)
		return
	}
	w.Human("%s\n\n%s\n\n", h.Description, h.Body)
	for _, name := range h.Beside {
		w.Human("  %sbeside it: %s%s\n", dim, onOneLine(name), reset)
	}
	for _, x := range h.Found {
		where, colour := "", yellow
		if x.Line > 0 {
			where = fmt.Sprintf("%s line %d: ", onOneLine(x.File), x.Line)
		}
		if x.Stop {
			colour = red
		}
		w.Human("  %s%s%s%s\n", colour, where, x.Says, reset)
		if x.Words != "" {
			w.Human("      %s\n", x.Words)
		}
	}
	w.Human("  %sfingerprint %s%s\n", dim, seckit.Short(h.Digest), reset)
}

func skillAdd(root string, st *skill.Store, caller *Caller, args []string) error {
	from, err := oneSkill(args, "add FOLDER | FILE.zip | SKILL.md | https://...")
	if err != nil {
		return err
	}
	var got []skill.Brought
	if strings.HasPrefix(from, "https://") || strings.HasPrefix(from, "http://") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		got, err = fetchSkills(ctx, from)
	} else {
		got, err = readSkills(from)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return err // nothing was refused: there is no such folder (fileNotThere)
	}
	if err != nil {
		return errBlocked{err}
	}
	var kept []skill.Held
	failed, lastWhy := 0, error(nil)
	for _, b := range got {
		why := b.Not
		if why == "" {
			h, err := st.Put(b.Folder, caller.Name, from, time.Now().UTC())
			if err == nil {
				record(root, caller.auditRecord("skill.bring", "/", audit.Success, map[string]string{"skill": h.Name, "digest": h.Digest, "from": from}))
				kept = append(kept, h)
				continue
			}
			why, lastWhy = err.Error(), err
		}
		failed++
		w.Human("  %snot kept%s %s: %s\n", red, reset, onOneLine(b.At), why)
	}
	if len(kept) == 0 {
		// A disk that is full refused nobody.
		if lastWhy != nil && reNoRoom.MatchString(lastWhy.Error()) {
			return noRoomLeft(lastWhy)
		}
		return errBlocked{errors.New("nothing was kept")}
	}
	if w.JSON(map[string]any{"skills": kept, "not_kept": failed}) {
		return nil
	}
	if len(kept) == 1 {
		sayskill(kept[0])
	}
	w.Human("kept, and off until somebody has read it:\n")
	for _, h := range kept {
		w.Human("  quilzo skill on %s --read %s\n", h.Name, seckit.Short(h.Digest))
	}
	return nil
}

// readSkills reads a folder, or a file as it would be read from the web.
func readSkills(from string) ([]skill.Brought, error) {
	fi, err := os.Stat(from)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		f, err := skill.ReadDir(from)
		if err != nil {
			return nil, err
		}
		return []skill.Brought{{Folder: f}}, nil
	}
	file, err := atomicfile.Open(from)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, skill.MaxZip+1))
	if err != nil {
		return nil, err
	}
	return skill.Unpack(b, "")
}

func skillUse(root string, st *skill.Store, caller *Caller, when string, args []string) error {
	fs := flag.NewFlagSet("skill "+when, flag.ContinueOnError)
	read := new(string)
	if when != skill.Off {
		read = fs.String("read", "", "the fingerprint of the skill as you read it, from quilzo skill show")
	}
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo skill %s NAME", when)}
	}
	h, err := getSkill(st, pos[0])
	if err != nil {
		return err
	}
	if short := seckit.Short(h.Digest); when != skill.Off && !h.BuiltIn && h.When == skill.Off && *read != h.Digest && *read != short {
		sayskill(h)
		if *read != "" {
			return errBlocked{errors.New("that is not the fingerprint of what is there: it has changed since you read it")}
		}
		return errBlocked{fmt.Errorf("read it, then: quilzo skill %s %s --read %s", when, h.Name, short)}
	}
	if err := st.Set(h.Name, when, h.Digest, caller.Name, time.Now().UTC()); err != nil {
		return errBlocked{err}
	}
	record(root, caller.auditRecord("skill.use", "/", audit.Success, map[string]string{"skill": h.Name, "when": when, "digest": h.Digest}))
	if h, err = getSkill(st, h.Name); err != nil {
		return err
	}
	if w.JSON(h) {
		return nil
	}
	w.Human("%s%s%s  %s\n", bold, h.Name, reset, skillWhen(h))
	sayWorkingBy(root, h.Name)
	return nil
}

func skillRemove(root string, st *skill.Store, caller *Caller, args []string) error {
	name, err := oneSkill(args, "remove NAME")
	if err != nil {
		return err
	}
	if _, err := getSkill(st, name); err != nil {
		return err
	}
	if err := st.Remove(name); err != nil {
		return errBlocked{err}
	}
	record(root, caller.auditRecord("skill.remove", "/", audit.Success, map[string]string{"skill": name}))
	if w.JSON(map[string]any{"removed": name}) {
		return nil
	}
	w.Human("removed %s\n", name)
	sayWorkingBy(root, name)
	return nil
}
