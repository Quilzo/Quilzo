// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// What a team needs beside a record's owner and everybody: the ones who
// manage, the ones who pay, the ones who decide.
//
// # Roles
//
// A role is a word staff give an account, and a rule may name it. It opens
// nothing by itself: a role no rule names is only a word, and a rule for a
// role nobody has lets nobody in. Whoever has several may do what each may.
//
// # Deciding
//
// Leave is asked for by one person and granted by another. A rule that lets a
// role approve names the fields that say the decision, and those are written
// by nobody else in the app: not by the one whose record it is, who may have
// the role themselves, and not by a job. A decision is about what was read,
// so it is taken only on what the record says now, and when its owner's part
// of it changes afterwards the decision goes, and the record waits again.

const (
	// Role is somebody signed in whom staff gave the role the rule names.
	Role = "role"
	// Approve is deciding on somebody else's record: writing the fields the
	// rule names, which nobody else writes.
	Approve = "approve"
)

var reRole = lazyre.New(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidRole reports whether a role may be called this.
func ValidRole(s string) error {
	if !reRole.MatchString(s) {
		return fmt.Errorf("%q is not a usable role: up to 40 lowercase letters, digits and dashes, such as manager", s)
	}
	return nil
}

// Reader is somebody looking: nobody this site knows, with no id, or somebody
// signed in, with the roles staff gave their account.
type Reader struct {
	ID    string
	Roles []string
}

// Visitor is somebody who has not signed in.
var Visitor = Reader{}

// are is who a reader is to a rule about a record that is not theirs.
func (w Reader) are() []Who {
	out := []Who{{Kind: Anyone}}
	if w.ID != "" {
		out = append(out, Who{Kind: Member})
		for _, r := range w.Roles {
			out = append(out, Who{Kind: Role, Name: r})
		}
	}
	return out
}

// String is somebody as a rule names them.
func (w Who) String() string {
	if w.Name == "" {
		return w.Kind
	}
	return w.Kind + ":" + w.Name
}

// Among is the fields a reader may do something with on somebody else's
// record.
func (c *Collection) Among(who Reader, may string) []string {
	var named []string
	for _, w := range who.are() {
		named = append(named, c.FieldsFor(w, may)...)
	}
	return c.ordered(named)
}

// ordered is fields once each, in the order they are declared.
func (c *Collection) ordered(fields []string) []string {
	var out []string
	for _, fl := range c.Fields {
		if slices.Contains(fields, fl.Name) {
			out = append(out, fl.Name)
		}
	}
	return out
}

// Creates is the fields a reader fills in for a record of their own; none
// when they may not add one. A role may add one where not everybody does.
func (c *Collection) Creates(who Reader) []string {
	if who.ID == "" {
		return nil
	}
	named := c.FieldsFor(Who{Kind: Owner}, Create)
	for _, r := range who.Roles {
		named = append(named, c.FieldsFor(Who{Kind: Role, Name: r}, Create)...)
	}
	return c.ordered(named)
}

// Creatable is the fields anybody who may add a record fills in.
func (c *Collection) Creatable() []string { return c.given(Create, Owner, Role) }

// Others is the fields any rule shows somebody who is neither the owner nor
// staff, whatever role they need for it.
func (c *Collection) Others() []string { return c.given(Read, Anyone, Member, Role) }

// Decided is the fields that say a decision.
func (c *Collection) Decided() []string { return c.given(Approve, Role) }

// given is the fields the rules of one sort name for these kinds.
func (c *Collection) given(may string, kinds ...string) []string {
	var out []string
	for _, r := range c.Rules {
		if w, err := r.whom(); err == nil && r.May == may && slices.Contains(kinds, w.Kind) {
			out = append(out, r.Fields...)
		}
	}
	return c.ordered(out)
}

// Roles is every role a rule names, in the order they come.
func (c *Collection) Roles() []string {
	var out []string
	for _, r := range c.Rules {
		if w, err := r.whom(); err == nil && w.Kind == Role && !slices.Contains(out, w.Name) {
			out = append(out, w.Name)
		}
	}
	return out
}

// Roles is every role a collection's rules name, sorted.
func (s *Set) Roles() []string {
	var out []string
	for i := range s.Collections {
		out = append(out, s.Collections[i].Roles()...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Waits reports whether a record waits for a decision this reader may take.
func (c *Collection) Waits(r Record, who Reader) bool {
	if who.ID == "" || r.Owner == who.ID || r.Held {
		return false
	}
	may := c.Changes(r, who)
	for _, f := range c.Among(who, Approve) {
		if slices.Contains(may, f) && c.choice(f) && r.Values[f] == "" {
			return true
		}
	}
	return false
}

func (c *Collection) choice(f string) bool {
	k, _ := c.Gives(f)
	return k == form.Choice || k == form.Agree
}

// weighed is what a decision is about: what the owner writes.
func (c *Collection) weighed() []string {
	return c.ordered(append(c.Creatable(), c.FieldsFor(Who{Kind: Owner}, Change)...))
}

// marked is the fields a reader's change is held to not having moved under
// them: those they change, and for a decision everything they were shown.
func (c *Collection) marked(r Record, who Reader, asked []string) []string {
	decided := c.Decided()
	if !slices.ContainsFunc(asked, func(f string) bool { return slices.Contains(decided, f) }) {
		return asked
	}
	return c.ordered(append(slices.Clone(asked), c.Reads(r, who)...))
}

// MarkFor is the record as a reader is shown it before they change these
// fields of it, in a word (Mark).
func (c *Collection) MarkFor(r Record, who Reader, asked []string) string {
	return r.Mark(c.marked(r, who, asked))
}

// validateTeam holds the rules for roles and for deciding to what works.
func (c *Collection) validateTeam() error {
	decided := c.Decided()
	owner := c.FieldsFor(Who{Kind: Owner}, Read)
	for i, r := range c.Rules {
		who, err := r.whom()
		if err != nil {
			return err
		}
		for _, f := range r.Fields {
			fl, _ := c.Field(f)
			why := ""
			switch {
			case r.May == Approve && !slices.Contains(owner, f):
				why = fmt.Sprintf("decides %s, which the one who asked is not shown; let the owner read it", f)
			case r.May == Approve && !slices.Contains(c.Among(Reader{ID: "x", Roles: []string{who.Name}}, Read), f):
				why = fmt.Sprintf("decides %s and is not shown it; let %s read it", f, r.Who)
			case r.May == Approve && (fl.Kind == form.File || fl.Kind == form.Formula || fl.Kind == form.Record):
				why = fmt.Sprintf("decides %s, which is a %s; a decision is a choice, a box, a number, a day or words", f, fl.Kind)
			case (r.May == Create || r.May == Change) && who.Kind != Staff && slices.Contains(decided, f):
				why = fmt.Sprintf("lets %s write %s, which a role decides; nobody else writes a decision", r.Who, f)
			case r.May == Create && who.Kind == Role && !slices.Contains(owner, f):
				why = fmt.Sprintf("lets %s fill in %s and not read it afterwards; let the owner read it", r.Who, f)
			}
			if why != "" {
				return fmt.Errorf("%s, rule %d %s", c.Name, i+1, why)
			}
		}
	}
	return nil
}

// RolesThat is every role that may do something with a record.
func (c *Collection) RolesThat(may string) []string {
	return slices.DeleteFunc(c.Roles(), func(r string) bool { return !c.Allows(Who{Kind: Role, Name: r}, may) })
}

// rolesSay is the sentence for each role: what they see, and what they decide.
func (c *Collection) rolesSay(named func([]string) string, open []string) []string {
	var out []string
	for _, role := range c.Roles() {
		w := Who{Kind: Role, Name: role}
		var sees []string
		for _, f := range c.FieldsFor(w, Read) {
			if !slices.Contains(open, f) {
				sees = append(sees, f)
			}
		}
		says := ""
		if len(sees) > 0 {
			says = fmt.Sprintf("People with the role %s can see %s", RoleSays(role), named(sees))
		}
		if d := c.FieldsFor(w, Approve); len(d) > 0 {
			if says == "" {
				says = fmt.Sprintf("People with the role %s", RoleSays(role))
			} else {
				says += ", and"
			}
			says += " decide " + named(d) + ", never on their own"
		}
		if says != "" {
			out = append(out, says+".")
		}
	}
	return out
}

// RoleSays is a role as somebody reads it: site-manager is site manager.
func RoleSays(role string) string { return strings.ReplaceAll(role, "-", " ") }
