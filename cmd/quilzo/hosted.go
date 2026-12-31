// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/enrol"
)

// Quilzo on somebody's own account at a platform, where there is no computer:
// what `quilzo start` does on one, for the owner's part (cloud/office.js).
//
// Nobody types a command there. Each time the program starts it makes what is
// not there yet and changes nothing else, so that a start is all an update, a
// restart and a first day have to be.

// hostedAt is where the platform serves the two parts, and the way in for the
// first person.
type hostedAt struct {
	Admin, Site string
	// Begin is the secret of the first sign-in link. Whoever set Quilzo up made
	// it and holds the link, so it is never printed. Without one, a link is
	// made and said in the platform's log, which only the account's owner reads.
	Begin string
	// For is who that is for, in a store that came from a computer with its
	// people. Without it, whoever may let others in.
	For string
}

// prepareHosted makes ready what the owner's part serves, and answers with
// the first person's link when there is one to say.
func prepareHosted(root, templates string, at hostedAt) (link string, err error) {
	made := !isStore(root)
	if _, err := makeStore(root); err != nil {
		return "", err
	}
	caller := resolveCaller(root, "")
	if put, err := putStandardDesign(templates); err != nil {
		return "", err
	} else if put {
		record(root, caller.auditRecord("template.use", "/", audit.Success,
			map[string]string{"starter": "sections", "dir": templates, "by": "quilzo start"}))
	}
	if made || nobodyHasBeenHere(root) {
		if err := twoFactorsFromNow(root); err != nil {
			return "", err
		}
	}
	if err := hostedSettings(root, at, caller); err != nil {
		return "", err
	}
	// What the public part needs made, and cannot make: its forms' and its
	// newsletter's keys, and the folders it writes to.
	var refused foldersRefused
	switch _, err := prepareSite(root, true); {
	case errors.As(err, &refused):
		// The public part keeps those folders, and is still the release before
		// this one, which knows nothing of one that is new. It makes them when
		// it starts anew, in a minute or two, and an owner who could not get in
		// until then would think the update had broken it.
		fmt.Fprintf(os.Stderr, "the site's part has yet to be this release: %v\n", err)
	case err != nil:
		return "", err
	}
	if err := wayBack(root, at, caller); err != nil {
		return "", err
	}
	secret := at.Begin
	if secret == "" {
		secret = enrol.NewSecret()
	}
	_, link, err = startingPerson(root, at.For, "", secret)
	if err != nil || at.Begin != "" {
		return "", err
	}
	return link, nil
}

// wayBack is for an owner who lost their passkey: there is no command to run
// where there is no computer. Whoever holds the platform's account can put
// another Quilzo there altogether, so a new Begin set by them makes a link for
// an administrator, once: each is remembered, by its digest. The first has a
// file that is never written again, and the later ones another: a release that
// is put back comes with the secret it was given then, and one from before this
// takes any but the one in the first file for new.
func wayBack(root string, at hostedAt, by *Caller) error {
	if at.Begin == "" {
		return nil
	}
	f, since := filepath.Join(root, begunFile), filepath.Join(root, begunSinceFile)
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(at.Begin)))
	was, err := atomicfile.Read(f)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	later, err := atomicfile.Read(since)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if string(was) == sum || slices.Contains(strings.Fields(string(later)), sum) {
		return nil
	}
	if len(was) > 0 && enteredBefore(root) {
		pol, err := loadPolicy(root)
		if err != nil {
			return err
		}
		who := administrator(pol, at.For)
		if who == "" {
			return errors.New("a new link was asked for, and there is no administrator to make it for")
		}
		if _, _, err := enrolmentWith(root, at.Begin, who, "whoever holds the account Quilzo runs on", "", enrol.MaxLife, by); err != nil {
			return err
		}
	}
	if len(was) == 0 {
		return atomicfile.Write(f, []byte(sum), 0o600)
	}
	return atomicfile.Write(since, append(later, sum+"\n"...), 0o600)
}

// hostedSettings are what the platform decides: that it ends TLS, and says who
// called; and, until the owner has said otherwise, where the two parts are.
func hostedSettings(root string, at hostedAt, by *Caller) error {
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	changed := map[string]string{}
	set := func(key, to string, always bool) error {
		from := c.Raw(key)
		// The address the platform gave is not one somebody chose: it goes
		// when the site gets a domain.
		given := strings.HasSuffix(from, ".workers.dev") && !strings.HasSuffix(to, ".workers.dev")
		if to == "" || from == to || from != "" && !always && !given {
			return nil
		}
		changed[key] = to
		return c.Set(key, to, "the platform Quilzo runs on ends TLS and says who called", by.accepter())
	}
	err = errors.Join(
		set("admin.base_url", at.Admin, false),
		set("site.base_url", at.Site, false),
		set("admin.behind_tls_proxy", fmt.Sprint(strings.HasPrefix(at.Admin, "https:")), true),
		// The address of whoever called is the platform's to say, and it says
		// it as a connection's: a header that claims another is not believed.
		set("admin.trusted_proxy", "false", c.Bool("admin.trusted_proxy")),
		set("site.trusted_proxy", "false", c.Bool("site.trusted_proxy")),
	)
	if err != nil || len(changed) == 0 {
		return err
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	for key, to := range changed {
		record(root, by.auditRecord("config.set", "/", audit.Success,
			map[string]string{"setting": key, "to": to, "by": "quilzo start"}))
	}
	return nil
}

// takeLogBox takes the public part's records into the log until ctx is done.
func takeLogBox(ctx context.Context, root string) {
	const every = 5 * time.Second
	box := &logBox{root: root}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := box.take(); err != nil {
			fmt.Fprintf(os.Stderr, "  %sthe site's records for the audit log: %v%s\n", noteYellow, err, noteReset)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// nextDue is when the owner's part next has something to do that nobody asks
// for at the time: a page to publish, or an agent to start by its schedule.
// It is put away while nobody is there, and is to be woken for it.
func nextDue(root string, now time.Time) (at time.Time, ok bool, err error) {
	sooner := func(t time.Time) {
		// One that has passed is nobody's: what was due was done while this
		// ran, and a trigger since taken away leaves its last time behind.
		if t.After(now) && (!ok || t.Before(at)) {
			at, ok = t, true
		}
	}
	s, err := loadSchedule(root)
	if err != nil {
		return at, ok, err
	}
	if t, some := nextRemind(root, now); some {
		sooner(t)
	}
	if t, some := nextLetter(root, now); some {
		sooner(t)
	}
	if t, some := nextDeposit(root, now); some {
		sooner(t)
	}
	if v, err := loadVouchers(root); err == nil {
		if t, some := v.Next(now); some {
			sooner(t.Add(time.Second))
		}
	}
	if t, some := s.Next(now); some {
		sooner(t)
	}
	st := &triggerState{}
	if err := loadJSON(triggerStatePath(root), st); err != nil {
		return at, ok, err
	}
	for _, f := range st.Fired {
		sooner(f.Next)
		if len(f.Waiting) > 0 {
			// Waiting for a free worker or for the next day's allowance.
			sooner(now.Add(time.Hour))
		}
	}
	return at, ok, nil
}
