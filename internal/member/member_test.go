// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package member

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/webauthn"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "members"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	return s, &now
}

func key(id string) webauthn.Credential {
	return webauthn.Credential{ID: []byte(id), PublicKey: []byte("spki-" + id), Algorithm: -7}
}

func TestAnAccountIsMadeWithAPasskeyAndRecoveryCodes(t *testing.T) {
	s, _ := newStore(t)
	for _, bad := range []string{"", "   ", strings.Repeat("x", MaxName+1), "bell\a"} {
		if _, _, err := s.Create(bad, key("k1")); err == nil {
			t.Errorf("the name %q was accepted", bad)
		}
	}
	if _, _, err := s.Create("Ada", webauthn.Credential{}); err == nil {
		t.Error("an account was made with no passkey")
	}
	m, codes, err := s.Create("  Ada  ", key("k1"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "Ada" || len(m.Passkeys) != 1 || m.Recovery != RecoveryCodes || len(codes) != RecoveryCodes {
		t.Fatalf("the account is %+v with %d codes", m, len(codes))
	}
	if m.Passkeys[0].Principal != m.ID {
		t.Error("the passkey does not name the account it signs in to")
	}
	if _, _, err := s.Create("Eve", key("k1")); err == nil {
		t.Error("one passkey was made to sign in to two accounts")
	}
	got, cred, err := s.ByCredential([]byte("k1"))
	if err != nil || got.ID != m.ID || string(cred.ID) != "k1" {
		t.Errorf("finding the account by its passkey: %v %v", got.ID, err)
	}
	if _, _, err := s.ByCredential([]byte("nobody")); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown passkey: %v", err)
	}
}

// Only hashes of secrets are kept, and nothing is readable by others.
//
// A copy of the directory must sign nobody in: not the session tokens, not
// the recovery codes, not the invitations.
func TestTheStoreHoldsNoSecretAnybodyCouldUse(t *testing.T) {
	s, _ := newStore(t)
	m, codes, _ := s.Create("Ada", key("k1"))
	token, err := s.StartSession(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	invite, _, _ := s.NewInvite("staff", "for Bo")
	secrets := append([]string{token, invite, normaliseCode(invite)}, codes...)
	for _, c := range codes {
		secrets = append(secrets, normaliseCode(c))
	}
	err = filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, _ := d.Info()
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", path, info.Mode().Perm())
		}
		b, _ := os.ReadFile(path)
		for _, secret := range secrets {
			if strings.Contains(string(b), secret) || strings.Contains(path, secret) {
				t.Errorf("%s holds a secret in the clear", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestARecoveryCodeWorksOnceHoweverItIsTyped(t *testing.T) {
	s, _ := newStore(t)
	m, codes, _ := s.Create("Ada", key("k1"))
	typed := strings.ToLower(strings.ReplaceAll(codes[0], "-", " "))
	got, err := s.Recover(typed)
	if err != nil || got.ID != m.ID || got.Recovery != RecoveryCodes-1 {
		t.Fatalf("recovering with %q: %+v %v", typed, got, err)
	}
	if _, err := s.Recover(codes[0]); !errors.Is(err, ErrNoCode) {
		t.Errorf("a code worked twice: %v", err)
	}
	if _, err := s.Recover("0000-0000-0000-0000"); !errors.Is(err, ErrNoCode) {
		t.Errorf("a made-up code: %v", err)
	}
	// New codes replace the old ones entirely.
	fresh, err := s.NewRecoveryCodes(m.ID)
	if err != nil || len(fresh) != RecoveryCodes {
		t.Fatal(err)
	}
	if _, err := s.Recover(codes[1]); !errors.Is(err, ErrNoCode) {
		t.Error("an old code still worked after new ones were made")
	}
	if _, err := s.Recover(fresh[0]); err != nil {
		t.Errorf("a new code: %v", err)
	}
	// A disabled account cannot be recovered into.
	_ = s.SetDisabled(m.ID, true)
	if _, err := s.Recover(fresh[1]); !errors.Is(err, ErrDisabled) {
		t.Errorf("recovering a disabled account: %v", err)
	}
}

func TestASessionEndsWhenIdleOldDisabledOrSignedOut(t *testing.T) {
	s, now := newStore(t)
	m, _, _ := s.Create("Ada", key("k1"))
	start := *now
	token, _ := s.StartSession(m.ID)
	if got, err := s.SessionMember(token); err != nil || got.ID != m.ID {
		t.Fatalf("a new session: %v", err)
	}
	for _, bad := range []string{"", "x", token + "x", strings.Repeat("A", 43)} {
		if _, err := s.SessionMember(bad); err == nil {
			t.Errorf("the token %q signed somebody in", bad)
		}
	}

	// Used every week, it lives until its maximum, and then it does not.
	for *now = start; now.Sub(start) < SessionMax-7*24*time.Hour; *now = now.Add(7 * 24 * time.Hour) {
		if _, err := s.SessionMember(token); err != nil {
			t.Fatalf("a session in use ended after %v", now.Sub(start))
		}
	}
	*now = start.Add(SessionMax + time.Minute)
	if _, err := s.SessionMember(token); err == nil {
		t.Error("a session outlived its maximum")
	}

	// Left alone, it ends when idle.
	*now = start
	idle, _ := s.StartSession(m.ID)
	*now = start.Add(SessionIdle + time.Minute)
	if _, err := s.SessionMember(idle); err == nil {
		t.Error("an idle session was still good")
	}

	*now = start
	a, _ := s.StartSession(m.ID)
	b, _ := s.StartSession(m.ID)
	s.EndSession(a)
	if _, err := s.SessionMember(a); err == nil {
		t.Error("signing out did not end the session")
	}
	if _, err := s.SessionMember(b); err != nil {
		t.Error("signing out of one browser signed out another")
	}
	_ = s.SetDisabled(m.ID, true)
	if _, err := s.SessionMember(b); err == nil {
		t.Error("a disabled account's session still signed it in")
	}
	if _, err := s.StartSession(m.ID); !errors.Is(err, ErrDisabled) {
		t.Errorf("a disabled account was signed in: %v", err)
	}
}

func TestPasskeysAreAddedAndRemovedButNeverTheLastOne(t *testing.T) {
	s, _ := newStore(t)
	m, _, _ := s.Create("Ada", key("k1"))
	if err := s.RemovePasskey(m.ID, []byte("k1")); err == nil {
		t.Error("the only passkey was removed")
	}
	if err := s.AddPasskey(m.ID, key("k2")); err != nil {
		t.Fatal(err)
	}
	other, _, _ := s.Create("Bo", key("k3"))
	if err := s.AddPasskey(m.ID, key("k3")); err == nil {
		t.Error("another account's passkey was added")
	}
	if err := s.RemovePasskey(m.ID, []byte("k1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ByCredential([]byte("k1")); err == nil {
		t.Error("a removed passkey still finds the account")
	}
	if got, _, _ := s.ByCredential([]byte("k3")); got.ID != other.ID {
		t.Error("the refused passkey was taken from its owner")
	}
}

// Deleting an account leaves nothing that points at it.
func TestDeletingAnAccountErasesEverythingAboutIt(t *testing.T) {
	s, _ := newStore(t)
	m, codes, _ := s.Create("Ada", key("k1"))
	_ = s.AddPasskey(m.ID, key("k2"))
	token, _ := s.StartSession(m.ID)
	keep, _, _ := s.Create("Bo", key("k9"))
	keepToken, _ := s.StartSession(keep.ID)

	if err := s.Delete(m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(m.ID); !errors.Is(err, ErrNotFound) {
		t.Error("the account is still there")
	}
	if _, err := s.SessionMember(token); err == nil {
		t.Error("a deleted account's session still works")
	}
	if _, err := s.Recover(codes[0]); err == nil {
		t.Error("a deleted account's recovery code still works")
	}
	_ = filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), m.ID) {
				t.Errorf("%s still names the deleted account", path)
			}
		}
		return nil
	})
	if _, err := s.SessionMember(keepToken); err != nil {
		t.Error("deleting one account signed out another")
	}
}

func TestAnInvitationIsUsedOnceAndExpires(t *testing.T) {
	s, now := newStore(t)
	code, inv, err := s.NewInvite("staff", "for Bo")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckInvite(strings.ToLower(code)); err != nil {
		t.Errorf("checking a live code: %v", err)
	}
	if _, _, err := s.CreateInvited("Bo", key("bo"), code); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateInvited("Cy", key("cy"), code); !errors.Is(err, ErrNoCode) {
		t.Error("an invitation was used twice")
	}
	late, _, _ := s.NewInvite("staff", "")
	*now = now.Add(InviteLife + time.Hour)
	if err := s.CheckInvite(late); !errors.Is(err, ErrNoCode) {
		t.Error("an expired invitation was accepted")
	}
	s.Sweep()
	if len(s.Invites()) != 0 {
		t.Errorf("sweeping left %d invitations", len(s.Invites()))
	}
	_, keep, _ := s.NewInvite("staff", "")
	if err := s.RevokeInvite(keep.Hash[:8]); err != nil {
		t.Fatal(err)
	}
	if len(s.Invites()) != 0 {
		t.Error("revoking did not remove the invitation")
	}
	_ = inv
}

// A recovery code's session signs nobody in, and is good for adding a
// passkey for fifteen minutes; an ordinary session is not one.
func TestARecoverySessionIsForAPasskeyAndBrief(t *testing.T) {
	s, clock := newStore(t)
	m, _, err := s.Create("Ada", key("k1"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.StartRecoverySession(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionMember(rec); !errors.Is(err, ErrRecovering) {
		t.Errorf("a recovery session signed in: %v", err)
	}
	if got, err := s.RecoveringMember(rec); err != nil || got.ID != m.ID {
		t.Errorf("the recovery session is not for its member: %v %v", got.ID, err)
	}
	full, err := s.StartSession(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecoveringMember(full); err == nil {
		t.Error("an ordinary session counted as a recovery")
	}
	*clock = clock.Add(RecoveryLife + time.Second)
	if _, err := s.RecoveringMember(rec); err == nil {
		t.Error("a recovery session outlived its fifteen minutes")
	}
	if _, err := s.SessionMember(full); err != nil {
		t.Errorf("the ordinary session ended with it: %v", err)
	}
}

// A member signs in again within thirty days whatever they do: NIST SP
// 800-63B-4's longest sign-in at AAL1.
func TestAMemberSignsInAgainWithinThirtyDays(t *testing.T) {
	if SessionMax > 30*24*time.Hour || SessionIdle > SessionMax {
		t.Errorf("a member's sign-in lasts %s, idle %s", SessionMax, SessionIdle)
	}
}

// Two sign-ins with one passkey checked at once are each checked against
// the counter read before either was recorded, so the store checks the
// counter again as it writes it (webauthn.CounterAdvanced). It wrote
// whatever it was given: a copy of the key signing in beside it was let
// in, and the lower of the two counters could be written over the higher.
func TestACounterIsCheckedAgainstTheOneHeldWhenItIsWritten(t *testing.T) {
	s, _ := newStore(t)
	k := key("k1")
	k.SignCount = 5
	m, _, err := s.Create("Ada", k)
	if err != nil {
		t.Fatal(err)
	}
	first, second := k, k // both checked against 5
	first.SignCount, second.SignCount = 7, 6
	if err := s.Used(m.ID, first); err != nil {
		t.Fatal(err)
	}
	if err := s.Used(m.ID, second); !errors.Is(err, webauthn.ErrCounterWentBack) {
		t.Fatalf("a counter below the one held was written: %v", err)
	}
	if _, held, _ := s.ByCredential([]byte("k1")); held.SignCount != 7 {
		t.Fatalf("the counter held is %d", held.SignCount)
	}
	none := key("k2")
	m2, _, err := s.Create("Bea", none)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Used(m2.ID, none); err != nil {
		t.Fatalf("a key that keeps no counter was refused: %v", err)
	}
}

// The admin, the public site and the command line each open their own
// Store on one directory, so a change through one waits for a change
// through another. Each held a lock of its own process alone: a member
// signing in through the site as an administrator disabled them wrote
// their account back as the site had read it, enabled.
func TestAChangeWaitsForOneMadeThroughAnotherStore(t *testing.T) {
	site, _ := newStore(t)
	m, _, err := site.Create("Ada", key("k1"))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := Open(site.Dir)
	if err != nil {
		t.Fatal(err)
	}
	done, err := site.hold() // the site, part way through a sign-in
	if err != nil {
		t.Fatal(err)
	}
	disabled := make(chan error, 1)
	go func() { disabled <- admin.SetDisabled(m.ID, true) }()
	select {
	case err := <-disabled:
		t.Fatalf("the administrator's change did not wait for the site's: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	done()
	if err := <-disabled; err != nil {
		t.Fatal(err)
	}
	k := key("k1")
	k.SignCount = 1
	if err := site.Used(m.ID, k); err != nil {
		t.Fatal(err)
	}
	if got, err := admin.Get(m.ID); err != nil || !got.Disabled {
		t.Fatalf("the sign-in after it undid the disabling: %v %+v", err, got.Disabled)
	}
	if _, err := site.StartSession(m.ID); !errors.Is(err, ErrDisabled) {
		t.Fatalf("a disabled member was signed in: %v", err)
	}
}

// An account is linked to the person it is, by their pseudonym and never
// their address, and is one person's: linking it to somebody else is
// refused.
func TestAnAccountIsLinkedToOnePerson(t *testing.T) {
	s, _ := newStore(t)
	m, _, err := s.Create("Ana", key("k1"))
	if err != nil {
		t.Fatal(err)
	}
	// Somebody else's account, linked to nobody.
	if _, _, err := s.Create("Bea", key("k2")); err != nil {
		t.Fatal(err)
	}
	const ana, bea = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	if err := s.Link(m.ID, "ana@example.com"); err == nil {
		t.Error("an address was kept as a pseudonym")
	}
	if err := s.Link(m.ID, ana); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(m.ID, ana); err != nil {
		t.Errorf("linking the same person again: %v", err)
	}
	if err := s.Link(m.ID, bea); err == nil {
		t.Error("an account was given to a second person")
	}
	got, err := s.OfSubject(bea, ana)
	if err != nil || len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("the accounts of ana are %+v (%v)", got, err)
	}
	if none, _ := s.OfSubject(bea); len(none) != 0 {
		t.Errorf("bea has %d accounts", len(none))
	}
	if err := s.Link("00000000000000000000000000000000", ana); !errors.Is(err, ErrNotFound) {
		t.Errorf("linking an account that is not there: %v", err)
	}
}

// One invitation can be for a team: it makes as many accounts as it says,
// and not one more.
func TestAnInvitationForSeveralPeople(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "members"))
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := s.NewInviteFor("staff", "the team", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, _, err := s.CreateInvited("Somebody", key(fmt.Sprint("k", i)), code); err != nil {
			t.Fatalf("person %d: %v", i+1, err)
		}
	}
	if _, _, err := s.CreateInvited("Somebody", key("late"), code); !errors.Is(err, ErrNoCode) {
		t.Errorf("a fourth account was made with it: %v", err)
	}
	if len(s.Invites()) != 0 {
		t.Error("a spent invitation is still listed")
	}
	for _, n := range []int{0, -1, MaxInvited + 1} {
		if _, _, err := s.NewInviteFor("staff", "", n, nil); err == nil {
			t.Errorf("an invitation for %d was made", n)
		}
	}
}

// A session that ended by itself is not counted as one somebody is signed
// in with, and is swept away, a recovery code's with it.
func TestASessionThatEndedIsNeitherCountedNorKept(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return now }
	m, _, err := s.Create("Ada", webauthn.Credential{ID: []byte("k"), PublicKey: []byte("p")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRecoverySession(m.ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(RecoveryLife + time.Minute)
	if _, err := s.StartSession(m.ID); err != nil {
		t.Fatal(err)
	}
	if n := s.Sessions(m.ID); n != 1 {
		t.Errorf("%d sessions counted, and one is in force", n)
	}
	now = now.Add(SessionIdle + time.Minute)
	if n := s.Sessions(m.ID); n != 0 {
		t.Errorf("%d sessions counted, and none is in force", n)
	}
	if n := s.Sweep(); n != 2 {
		t.Errorf("%d swept, and two had ended", n)
	}
	if left, _ := os.ReadDir(filepath.Join(s.Dir, "sessions")); len(left) != 0 {
		t.Errorf("%d ended sessions are kept", len(left))
	}
}

// An account that cannot be read is somebody's still. It is named rather
// than left out, its member is not signed out by it, and it can be deleted.
func TestAnAccountThatCannotBeReadIsNotNobodys(t *testing.T) {
	s, _ := newStore(t)
	ada, _, err := s.Create("Ada", key("a"))
	if err != nil {
		t.Fatal(err)
	}
	bo, _, err := s.Create("Bo", key("b"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.StartSession(ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Dir, ada.ID+".json")
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, whole[:len(whole)/2], 0o600); err != nil {
		t.Fatal(err)
	}

	all, err := s.List()
	if len(all) != 1 || all[0].ID != bo.ID || err == nil || !strings.Contains(err.Error(), ada.ID) {
		t.Errorf("the list with one unread: %d accounts, %v", len(all), err)
	}
	if _, err := s.OfSubject("somebody"); err == nil {
		t.Error("whose accounts somebody has was answered with one unread")
	}
	if _, err := s.SessionMember(token); err == nil {
		t.Fatal("signed in to an account that cannot be read")
	}
	if err := os.WriteFile(path, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := s.SessionMember(token); err != nil || m.ID != ada.ID {
		t.Errorf("once it can be read again its member is signed out: %v", err)
	}

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ada.ID); err != nil {
		t.Fatalf("deleting it: %v", err)
	}
	if _, _, err := s.ByCredential([]byte("a")); !errors.Is(err, ErrNotFound) {
		t.Errorf("its passkey after that: %v", err)
	}
	if all, err := s.List(); len(all) != 1 || err != nil {
		t.Errorf("after deleting it: %d accounts, %v", len(all), err)
	}
}

// shut makes a folder one nothing can be added to, as a full disk does,
// until the function it answers with.
func shut(t *testing.T, dir string) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder nobody may write to is not one here")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	open := func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(open)
	return open
}

// An account and its invitation go together: one that could not be kept
// costs nobody their invitation and leaves nothing of itself, and one whose
// invitation could not be spent is not made.
func TestAnAccountAndItsInvitationGoTogether(t *testing.T) {
	for _, full := range []string{".", "keys", "recovery", "invites"} {
		for _, people := range []int{1, 2} {
			s, _ := newStore(t)
			code, _, err := s.NewInviteFor("staff", "", people, nil)
			if err != nil {
				t.Fatal(err)
			}
			open := shut(t, filepath.Join(s.Dir, full))
			if _, codes, err := s.CreateInvited("Ada", key("a"), code); err == nil || codes != nil {
				t.Fatalf("%s full: an account was made with %d codes", full, len(codes))
			}
			open()
			if all, err := s.List(); len(all) != 0 || err != nil {
				t.Errorf("%s full: %d accounts are there all the same, %v", full, len(all), err)
			}
			for _, kind := range []string{"keys", "recovery"} {
				if left, _ := os.ReadDir(filepath.Join(s.Dir, kind)); len(left) != 0 {
					t.Errorf("%s full: %d files are left in %s", full, len(left), kind)
				}
			}
			for i := range people {
				if _, _, err := s.CreateInvited("Ada", key(fmt.Sprint("a", i)), code); err != nil {
					t.Fatalf("%s full: person %d of %d after that: %v", full, i+1, people, err)
				}
			}
			if _, _, err := s.CreateInvited("Eve", key("e"), code); !errors.Is(err, ErrNoCode) {
				t.Errorf("one more than it was for: %v", err)
			}
		}
	}
}

// Somebody whose new codes could not be kept still has the old ones.
func TestNewCodesThatCouldNotBeKeptLeaveTheOldOnes(t *testing.T) {
	for _, full := range []string{".", "recovery"} {
		s, _ := newStore(t)
		ada, codes, err := s.Create("Ada", key("a"))
		if err != nil {
			t.Fatal(err)
		}
		open := shut(t, filepath.Join(s.Dir, full))
		if fresh, err := s.NewRecoveryCodes(ada.ID); err == nil || fresh != nil {
			t.Fatalf("%s full: %d new codes were made", full, len(fresh))
		}
		open()
		if left, _ := os.ReadDir(filepath.Join(s.Dir, "recovery")); len(left) != RecoveryCodes {
			t.Errorf("%s full: %d codes are kept, and she has %d", full, len(left), RecoveryCodes)
		}
		if m, err := s.Recover(codes[0]); err != nil || m.ID != ada.ID {
			t.Errorf("%s full: a code she has after that: %v", full, err)
		}
	}
}
