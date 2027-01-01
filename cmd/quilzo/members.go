// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/upkeep"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// Accounts for a site's visitors, wired into the site and the admin. See
// internal/member and internal/public/members.go.

func membersDir(root string) string { return filepath.Join(root, "members") }

func openMembers(root string) (*member.Store, error) {
	return member.Open(membersDir(root))
}

// membersMode is site.members, or "off" for anything it does not recognise:
// a typo must not open sign-up to the world.
func membersMode(cfg *config.Config) string {
	switch m := strings.TrimSpace(cfg.Raw("site.members")); m {
	case "open", "invite":
		return m
	}
	return "off"
}

// memberParty is the site as a passkey relying party, from its address.
//
// A passkey is bound to a domain, and a browser offers one only to a page
// served from it over HTTPS — or from localhost, for trying it out. So
// accounts need site.base_url, and refuse one they cannot work with rather
// than starting and failing at every sign-in.
func memberParty(base string) (webauthn.Party, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return webauthn.Party{}, fmt.Errorf("accounts need site.base_url, the address the site is served at")
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return webauthn.Party{}, fmt.Errorf("a passkey belongs to a domain, and %s is an address; use a domain name, or localhost to try it", host)
	}
	if u.Scheme != "https" && host != "localhost" {
		return webauthn.Party{}, fmt.Errorf("browsers offer passkeys only over HTTPS, and %s is not", u.Scheme+"://"+u.Host)
	}
	return webauthn.Party{ID: host, Origin: u.Scheme + "://" + u.Host}, nil
}

// memberLockout is where members' failing sign-ins are counted, and which
// networks each signs in from.
func memberLockout(root string) *lockout.Store {
	return &lockout.Store{Path: filepath.Join(membersDir(root), "lockout.json")}
}

// siteMembers is the public site's accounts, or nil when there are none.
func siteMembers(root string, cfg *config.Config, base string) *public.Members {
	mode := membersMode(cfg)
	if mode == "off" {
		return nil
	}
	party, err := memberParty(base)
	if err != nil {
		fmt.Fprintf(os.Stderr, "accounts are off: %v\n", err)
		return nil
	}
	store, err := openMembers(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "accounts are off: %v\n", err)
		return nil
	}
	store.Sweep()
	return &public.Members{
		Store: store, Mode: mode, Party: party,
		Limit: throttle.New(throttlePolicy(cfg)),
		// Beside the accounts, as private as they are.
		Lockout: memberLockout(root),
		Audit: func(action, id, source string, ok bool) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Denied
			}
			// The account's random id and where the request came from.
			// Never the name, which an erased account must not leave here.
			principal := source
			if id != "" {
				principal = "member:" + id
			}
			record(root, audit.Record{Action: action, Resource: "/account",
				Outcome: outcome, Principal: principal, Kind: audit.KindUnknown,
				Detail: map[string]string{"source": source}})
			if action == "member.deleted" && ok {
				// By themselves, here. What is online hears of it as well.
				if err := noteErased(root, id); err != nil {
					fmt.Fprintf(os.Stderr, "an account was deleted, and may come back from an old copy: %v\n", err)
				}
			}
		},
	}
}

// membersJob sweeps away members' sessions and invitations past their time,
// a store without accounts having none. They were swept only when the site
// started, so one left running kept each session it ever began.
func membersJob(root string) upkeep.Job {
	return upkeep.Job{Name: "members", Do: func(time.Time) (int, error) {
		if _, err := os.Stat(membersDir(root)); err != nil {
			return 0, nil
		}
		store, err := openMembers(root)
		if err != nil {
			return 0, err
		}
		return store.Sweep(), nil
	}}
}

// membersHooks is the admin's Members screen, over the same store and the
// same audit records as `quilzo member`.
func membersHooks(root string) *admin.MembersAdmin {
	store, err := openMembers(root)
	if err != nil {
		return nil
	}
	note := func(action, by, id string) error {
		return recordE(root, audit.Record{Action: action, Resource: "/account",
			Outcome: audit.Success, Principal: by, Kind: audit.KindHuman,
			Detail: map[string]string{"member": id}})
	}
	return &admin.MembersAdmin{
		Mode: func() string {
			if cfg, err := loadConfig(root); err == nil {
				return membersMode(cfg)
			}
			return "off"
		},
		Problem: func() string {
			cfg, err := loadConfig(root)
			if err == nil {
				_, err = memberParty(cfg.Raw("site.base_url"))
			}
			if err != nil {
				return err.Error()
			}
			return ""
		},
		List:     store.List,
		Sessions: store.Sessions,
		SetDisabled: func(id string, disabled bool, by string) error {
			if err := blockMember(root, store, id, disabled); err != nil {
				return err
			}
			action := "member.enabled"
			if disabled {
				action = "member.disabled"
			}
			return note(action, by, id)
		},
		Remove: func(id, by string) error {
			return removeMember(root, store, id, func(id string) error { return note("member.removed", by, id) })
		},
		Link: func(code string) string { return inviteLink(root, code) },
		Invite: func(by, why string, people int, roles []string) (string, member.Invite, error) {
			code, inv, err := store.NewInviteFor(by, why, people, roles)
			if err != nil {
				return "", inv, err
			}
			return code, inv, note("member.invited", by, inv.Hash[:12])
		},
		Invites:  store.Invites,
		Roles:    func() []string { return rolesNamed(root) },
		SetRoles: func(id string, roles []string, by string) error { return giveRoles(root, store, id, roles, note, by) },
		Revoke: func(hash, by string) error {
			if err := store.RevokeInvite(hash); err != nil {
				return err
			}
			return note("member.invite-revoked", by, hash[:min(12, len(hash))])
		},
	}
}

// rolesNamed is every role a rule of the site's apps names: those that mean
// something here.
func rolesNamed(root string) []string {
	set, err := memberdata.Load(root)
	if err != nil {
		return nil
	}
	return set.Roles()
}

// giveRoles sets which roles an account has, and records which it was given
// and which it lost.
func giveRoles(root string, store *member.Store, id string, roles []string, note func(action, by, id string) error, by string) error {
	was, err := store.SetRoles(id, roles)
	if err != nil {
		return err
	}
	now, err := store.Get(id)
	if err != nil {
		return err
	}
	for _, r := range now.Roles {
		if !slices.Contains(was, r) {
			err = errors.Join(err, note("member.role-given", by, id+" "+r))
		}
	}
	for _, r := range was {
		if !slices.Contains(now.Roles, r) {
			err = errors.Join(err, note("member.role-taken", by, id+" "+r))
		}
	}
	return err
}

// inviteLink is the address that opens the site's sign-up with a code in
// it, and goes on to the app the person is invited to; empty while nobody
// could sign in at the address the site has. The code is after the #, which is sent to no server and
// so is in nobody's log.
func inviteLink(root, code string) string {
	cfg, err := loadConfig(root)
	if err != nil {
		return ""
	}
	base := strings.TrimSpace(cfg.Raw("site.base_url"))
	if _, err := memberParty(base); err != nil {
		return ""
	}
	next := ""
	if s, err := open(root); err == nil {
		if pages, err := site.PagesAt(s, site.RefLive); err == nil {
			for _, name := range slices.Sorted(maps.Keys(pages)) {
				if len(public.AppsOn(pages[name])) > 0 {
					next = "?next=" + url.QueryEscape(public.PagePath(name))
					break
				}
			}
		}
	}
	return base + "/account" + next + "#invite=" + url.QueryEscape(code)
}

// blockMember keeps an account from signing in, or lets it again, and writes
// that down where no old copy takes it back.
func blockMember(root string, store *member.Store, id string, off bool) error {
	if err := store.SetDisabled(id, off); err != nil {
		return err
	}
	return noteBlocked(root, id, off)
}

// removeMember deletes an account with everything that pointed at it, its
// posts and the records it kept first, and records that it did with done.
// It is the one way an account is removed by the site's staff: `quilzo member remove`, the
// Members screen and `quilzo person erase` all come here.
func removeMember(root string, store *member.Store, id string, done func(id string) error) error {
	// What they wrote first: an erased account's posts go with it, and
	// the records it kept. Those must go, or the account is kept for
	// another try: a record left behind would belong to nobody who could
	// ask for it.
	posts, err := openPosts(root)
	if err == nil {
		_, err = posts.RemoveAuthor(id)
	}
	// One that cannot be read may be anybody's: no reason to keep the
	// account, and said once it is gone.
	var damaged *board.UnreadError
	if err != nil && !errors.As(err, &damaged) {
		return fmt.Errorf("the account's posts could not be erased, so the account is kept: %w", err)
	}
	// Erased before the account goes, and again after: a record the site
	// wrote as the account went is not left behind (forgetMembersRecords).
	called, deleted := false, false
	err = forgetMembersRecords(root, id, func() error {
		called = true
		if err := store.Delete(id); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	switch {
	case !called:
		return fmt.Errorf("the account's records could not be erased, so the account is kept: %w", err)
	case !deleted:
		return err
	}
	places := memberLockout(root).Forget(id)
	if derr := errors.Join(done(id), noteErased(root, id)); derr != nil {
		return derr
	}
	if places != nil {
		return fmt.Errorf("the account is removed, and the networks it was signed in to from could not be "+
			"erased after it: %w", places)
	}
	if err != nil {
		return fmt.Errorf("the account is removed, and a record written as it went could not be erased "+
			"after it; quilzo memberdata records names it: %w", err)
	}
	if damaged != nil {
		return fmt.Errorf("the account is removed, and something it wrote may be left: %w. "+
			"The Boards screen and quilzo board delete ID take one away", damaged)
	}
	return nil
}
