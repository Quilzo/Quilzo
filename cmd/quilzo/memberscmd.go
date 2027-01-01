// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/member"
)

// quilzo member: the site's accounts, from a terminal.
//
// The same operations as the Members screen, on the same store. Staff can
// see that an account exists, disable it, delete it, and invite somebody;
// they cannot sign in as a member or read a passkey, because there is
// nothing stored that would let anybody do either.

func memberUsage() error {
	return errMisused{fmt.Errorf("usage: quilzo member list | show ID | disable ID | enable ID | " +
		"again ID | remove ID | roles ID [ROLE,ROLE | none] | invite [--note TEXT] [--people N] [--role ROLE] | invites | revoke-invite HASH")}
}

func cmdMember(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	store, err := openMembers(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	done := func(action, id string) error {
		return recordE(root, caller.auditRecord(action, "/account", audit.Success,
			map[string]string{"member": id}))
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		// Those that can be read are listed when another cannot, and the
		// error names that one.
		all, err := store.List()
		if err != nil && len(all) == 0 {
			return err
		}
		if w.JSON(map[string]any{"members": memberRows(store, all)}) {
			return err
		}
		if cfg, cerr := loadConfig(root); cerr == nil {
			w.Human("  accounts are %s\n", membersMode(cfg))
		}
		if len(all) == 0 {
			w.Human("  no members\n")
			return nil
		}
		for _, m := range all {
			state := ""
			if m.Disabled {
				state = "  disabled"
			}
			w.Human("  %s  %-20s %s, joined %s%s\n", m.ID, onOneLine(m.Name), memberSignsIn(m), m.Created.Format("2 Jan 2006"), state)
		}
		return err
	case "show":
		if len(args) != 2 {
			return memberUsage()
		}
		m, err := store.Get(args[1])
		if err != nil {
			return err
		}
		if w.JSON(memberRows(store, []member.Member{m})[0]) {
			return nil
		}
		w.Human("%s%s%s  %s\n", bold, onOneLine(m.Name), reset, m.ID)
		if m.LastSeen.IsZero() {
			w.Human("  joined %s, %s\n", m.Created.Format("2 Jan 2006 15:04 UTC"), memberSignsIn(m))
		} else {
			w.Human("  joined %s, last seen %s, %d session(s), %d unused recovery code(s)\n",
				m.Created.Format("2 Jan 2006 15:04 UTC"), m.LastSeen.Format("2 Jan 2006 15:04 UTC"),
				store.Sessions(m.ID), m.Recovery)
		}
		for _, c := range m.Passkeys {
			used := "never used"
			if c.LastUsed > 0 {
				used = "last used " + time.Unix(c.LastUsed, 0).UTC().Format("2 Jan 2006")
			}
			w.Human("  passkey  %s, added %s, %s\n", onOneLine(c.Label),
				time.Unix(c.CreatedAt, 0).UTC().Format("2 Jan 2006"), used)
		}
		if len(m.Roles) > 0 {
			w.Human("  roles    %s\n", strings.Join(m.Roles, ", "))
		}
		if m.Disabled {
			w.Human("  %sdisabled: cannot sign in%s\n", dim, reset)
		}
		return nil
	case "disable", "enable":
		if len(args) != 2 {
			return memberUsage()
		}
		if err := blockMember(root, store, args[1], args[0] == "disable"); err != nil {
			return err
		}
		w.Human("%sd %s; %s\n", args[0], args[1], map[string]string{
			"disable": "its sessions are ended and it cannot sign in",
			"enable":  "it can sign in again"}[args[0]])
		goesUp(root)
		return done("member."+args[0]+"d", args[1])
	case "again":
		if len(args) != 2 {
			return memberUsage()
		}
		link, err := letInAgain(context.Background(), root, args[1], caller)
		if err != nil {
			return err
		}
		if !w.JSON(map[string]any{"id": args[1], "link": link}) {
			w.Human("%s\n", link)
			n := w.Notes()
			n.Human("  %sgive it to them alone: it opens their account on a new device, once, for 14 days; "+
				"their old devices no longer do%s\n", n.Dim(), n.Reset())
		}
		return nil
	case "roles":
		if len(args) != 2 && len(args) != 3 {
			return memberUsage()
		}
		if len(args) == 3 {
			roles := strings.Split(args[2], ",")
			if args[2] == "none" {
				roles = nil
			}
			if err := giveRoles(root, store, args[1], roles, func(action, _, id string) error { return done(action, id) }, caller.Name); err != nil {
				return err
			}
			goesUp(root)
		}
		m, err := store.Get(args[1])
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"id": m.ID, "roles": append([]string{}, m.Roles...), "named_by_apps": append([]string{}, rolesNamed(root)...)}) {
			return nil
		}
		w.Human("%s is %s\n", onOneLine(m.Name), rolesOr(m.Roles, "no role here"))
		if named := rolesNamed(root); len(named) > 0 {
			w.Human("  %sthe apps here have rules for %s%s\n", dim, strings.Join(named, ", "), reset)
		}
		return nil
	case "remove":
		fs := flag.NewFlagSet("member remove", flag.ContinueOnError)
		yes := fs.Bool("yes", false, "erase it; at a terminal, without this, only say what would go")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 {
			return memberUsage()
		}
		args = []string{args[0], pos[0]}
		if erasureHeld(*yes, fmt.Sprintf("this would erase %s, with its passkeys, recovery codes, sessions, posts and records",
			onOneLine(args[1]))) {
			return nil
		}
		if err := removeMember(root, store, args[1], func(id string) error { return done("member.removed", id) }); err != nil {
			return err
		}
		w.Human("removed %s, with its passkeys, recovery codes, sessions, posts and records\n", args[1])
		goesUp(root)
		return nil
	case "invite":
		fs := flag.NewFlagSet("member invite", flag.ContinueOnError)
		note := fs.String("note", "", "who it is for, to recognise it in the list")
		people := fs.Int("people", 1, "how many people it is for: each makes one account with it")
		roles := fs.String("role", "", "what they are here, which an app's rules may name, such as manager; several with commas")
		if err := parseFlags(fs, args[1:], nil, 0); err != nil {
			return err
		}
		code, inv, err := store.NewInviteFor(caller.Name, *note, *people, strings.Split(*roles, ","))
		if err != nil {
			return err
		}
		link := inviteLink(root, code)
		if !w.JSON(map[string]any{"code": code, "link": link, "people": *people, "hash": inv.Hash, "expires": inv.Expires}) {
			// The code alone on stdout, shown once, and its note on stderr.
			w.Human("%s\n", code)
			n := w.Notes()
			n.Human("  %s%s, until %s; shown once, kept only as a hash%s\n",
				n.Dim(), count(*people, "account"), inv.Expires.Format("2 Jan 2006"), n.Reset())
			if link != "" {
				n.Human("  as a link: %s\n", link)
			}
		}
		return done("member.invited", inv.Hash[:12])
	case "invites":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		all := store.Invites()
		if w.JSON(map[string]any{"invites": all}) {
			return nil
		}
		if len(all) == 0 {
			w.Human("  no unused invitations\n")
		}
		for _, inv := range all {
			w.Human("  %s  by %s, until %s  %s\n", inv.Hash[:12], onOneLine(inv.By),
				inv.Expires.Format("2 Jan 2006"), onOneLine(inv.Note))
		}
		return nil
	case "revoke-invite":
		if len(args) != 2 || len(strings.TrimSpace(args[1])) < 6 {
			return errMisused{fmt.Errorf("usage: quilzo member revoke-invite HASH (at least six characters of it)")}
		}
		if err := store.RevokeInvite(args[1]); err != nil {
			return err
		}
		w.Human("revoked\n")
		return done("member.invite-revoked", args[1])
	}
	return memberUsage()
}

// memberSignsIn is how somebody signs in: with passkeys that are kept here, or
// online, where theirs are.
func memberSignsIn(m member.Member) string {
	if m.LastSeen.IsZero() && len(m.Passkeys) == 0 {
		return "signs in online"
	}
	return fmt.Sprintf("%d passkey(s), seen %s", len(m.Passkeys), m.LastSeen.Format("2 Jan 2006"))
}

// goesUp says, after a change of what people share, when that is so online too.
// It says nothing of a web app that shares nothing there.
func goesUp(root string) {
	if sharesOnline(root) {
		n := w.Notes()
		n.Human("  %sonline this is so with the next look, within five minutes%s\n", n.Dim(), n.Reset())
	}
}

func rolesOr(roles []string, none string) string {
	if len(roles) == 0 {
		return none
	}
	return strings.Join(roles, ", ")
}

// memberRows is what a listing says about each account: never a passkey,
// only that it exists.
func memberRows(store *member.Store, ms []member.Member) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		out = append(out, map[string]any{
			"id": m.ID, "name": m.Name, "created": m.Created, "last_seen": m.LastSeen,
			"disabled": m.Disabled, "passkeys": len(m.Passkeys),
			"recovery_codes": m.Recovery, "sessions": store.Sessions(m.ID),
			"roles": append([]string{}, m.Roles...),
		})
	}
	return out
}
