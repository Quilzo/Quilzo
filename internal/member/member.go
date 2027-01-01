// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package member keeps the people who have an account on a published site.
//
// # Why this exists
//
// A site built with Quilzo could publish to anybody and be edited by its
// staff, and nothing in between: no visitor could have an account. That is
// the first thing every application needs — a community, a course, a video
// site, a team's own chat — and the thing a content system is most often
// replaced over.
//
// # Why it is not in the content store
//
// For the reason form submissions are not. A member is personal data that
// its owner may ask to have erased, and an append-only store addressed by
// hash cannot erase anything without breaking every hash above it. So each
// member is a plain file, deletable on its own, and deleting an account
// deletes it: the record, its passkeys, its recovery codes and its sessions.
//
// # What a member is, and is not
//
// A random identifier, a display name the member chose, the passkeys that
// sign them in, and the hashes of their unused recovery codes. No email
// address, no password, nothing else. Every field a site keeps is a field it
// has to protect, disclose and erase, so the account holds what signing in
// needs and nothing more.
//
// An account a person names in a request about their data is linked to
// them (Link): it then holds the pseudonym the subject map knows them by,
// and still no address, which is the map's to hold and to erase. That is
// how `quilzo person` finds it with what else is kept about them.
//
// Passkeys rather than passwords: a passkey cannot be phished onto another
// site, cannot be reused from a breach somewhere else, and leaves nothing
// here worth stealing — the public key is public. Recovery codes rather than
// email: they need no mail server, and a lost phone is not a locked account
// for somebody who kept them.
//
// # Files
//
//	members/ID.json            one member
//	members/keys/HASH          a credential id's hash, holding the member id
//	members/recovery/HASH      an unused recovery code's hash, likewise
//	members/sessions/HASH      a session token's hash, holding the session
//	members/invites/HASH       an unused invitation code's hash
//
// Only hashes of secrets are stored: a copy of this directory signs nobody
// in. Files are written with atomicfile and mode 0600.
package member

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// Member is one account.
type Member struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen,omitempty"`
	// Disabled members cannot sign in, and their sessions end. Set by the
	// site's staff; a member deletes their own account instead.
	Disabled bool `json:"disabled,omitempty"`
	// Passkeys sign the member in. At least one, unless the account was made
	// where the web app is online (Online): there they are, and not here.
	Passkeys []webauthn.Credential `json:"passkeys"`
	// Recovery counts the unused recovery codes; the codes themselves are
	// kept only as hashes, under recovery/.
	Recovery int `json:"recovery"`
	// FailedBefore is how many failed sign-ins came before the last one
	// that worked, for the member to be told.
	FailedBefore int `json:"failed_before,omitempty"`
	// Subject is the pseudonym of the person the account is, in the
	// register's subject map, once an administrator has linked it (Link).
	// Empty for an account nobody has said whose it is.
	Subject string `json:"subject,omitempty"`
	// Roles are what the site's staff say this person is here, such as
	// manager: words an app's rules may name (internal/memberdata), and
	// nothing by themselves.
	Roles []string `json:"roles,omitempty"`
}

// Session is one signed-in browser.
type Session struct {
	Member  string    `json:"member"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	// Recovery marks a session a recovery code started. It is good for
	// one thing, adding a passkey, for RecoveryLife: a code is a single
	// factor written on paper, and the account it opens is to be bound to
	// a new passkey before anything else is done with it (SP 800-63B-4
	// on account recovery).
	Recovery bool `json:"recovery,omitempty"`
}

// over reports whether a session is past what it is good for.
func (s Session) over(now time.Time) bool {
	return now.Sub(s.Seen) > SessionIdle || now.Sub(s.Created) > SessionMax ||
		(s.Recovery && now.Sub(s.Created) > RecoveryLife)
}

// Invite is an unused invitation, for a site whose sign-up is by invitation.
type Invite struct {
	Hash    string    `json:"hash"`
	By      string    `json:"by"`
	Note    string    `json:"note,omitempty"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	// Left is how many accounts it makes yet, when it is for several people:
	// one link for a team. None is one account.
	Left int `json:"left,omitempty"`
	// Roles are the roles every account it makes begins with.
	Roles []string `json:"roles,omitempty"`
}

// MaxInvited is the most people one invitation is for.
const MaxInvited = 200

// Limits on what a session and an invitation are good for.
const (
	// SessionIdle ends a session nobody has used for this long.
	SessionIdle = 14 * 24 * time.Hour
	// SessionMax ends any session this long after it began, used or not:
	// thirty days, the most NIST SP 800-63B-4 allows a sign-in at AAL1 to
	// last, after which the member signs in again with their passkey.
	SessionMax = 30 * 24 * time.Hour
	// RecoveryLife is how long a recovery code's session may wait for the
	// new passkey it is for.
	RecoveryLife = 15 * time.Minute
	// FreshLife is how long after signing in a session may still change how
	// its account is signed in to. Later than that the member shows their
	// passkey again (Fresh).
	FreshLife = 15 * time.Minute
	// InviteLife is how long an invitation code may wait to be used.
	InviteLife = 14 * 24 * time.Hour
	// RecoveryCodes is how many codes a new account is given.
	RecoveryCodes = 8
	// MaxPasskeys bounds one account's passkeys.
	MaxPasskeys = 10
	// MaxName is the longest display name, in characters.
	MaxName = 40
)

// Errors a caller distinguishes.
var (
	ErrNotFound = errors.New("no such member")
	ErrDisabled = errors.New("this account is disabled")
	ErrNoCode   = errors.New("that code is not valid")
	// ErrRecovering is a session a recovery code started, which signs
	// nobody in until a passkey is added.
	ErrRecovering = errors.New("this session is for adding a passkey")
)

// Store is a site's members, in a directory.
type Store struct {
	Dir string
	// Now is the clock, for tests. Nil means time.Now.
	Now func() time.Time

	mu sync.Mutex
}

// Open returns the store under dir, creating its directories.
func Open(dir string) (*Store, error) {
	for _, sub := range []string{"", "keys", "recovery", "sessions", "invites"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{Dir: dir}, nil
}

// hold holds the store for a change, against this process and every other
// that has it open. The admin, the public site and the command line each
// open their own Store on the same directory, and a change reads a file
// and writes it back: held by this process alone, a member signing in as
// an administrator disabled them wrote their account back as it was read,
// enabled, and a session refreshed as it was ended was written back. The
// lock is the directory's (atomicfile.Lock), and a lock that cannot be had
// is an error, with nothing changed. Reading needs no lock: every file is
// replaced whole.
func (s *Store) hold() (func(), error) {
	s.mu.Lock()
	unlock, err := atomicfile.Lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	return func() { unlock(); s.mu.Unlock() }, nil
}

// holdAnyway is hold for what is done whether or not the directory's lock
// can be had: ending sessions, which is never refused, and a session's
// use. Without that lock it holds this process's alone, as it always did.
func (s *Store) holdAnyway() func() {
	if done, err := s.hold(); err == nil {
		return done
	}
	s.mu.Lock()
	return s.mu.Unlock
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

var reID = lazyre.New(`^[0-9a-f]{32}$`)

// ValidName reports why a display name cannot be used, or nil.
//
// Printable, trimmed, and short. Not unique: two people may be called the
// same thing, and refusing the second leaks that the first exists.
func ValidName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("choose a name to be shown as")
	}
	if utf8.RuneCountInString(name) > MaxName {
		return fmt.Errorf("a name is at most %d characters", MaxName)
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("a name is letters, numbers, spaces and punctuation")
		}
	}
	return nil
}

// Create makes an account with its first passkey, and returns the recovery
// codes, which are shown once and never again.
func (s *Store) Create(name string, cred webauthn.Credential) (Member, []string, error) {
	return s.create(name, cred, nil)
}

// CreateInvited is Create for somebody with an invitation, spent as the
// account is made: neither happens without the other. It was spent first,
// and with the disk full the account was not made and the invitation was
// gone.
func (s *Store) CreateInvited(name string, cred webauthn.Credential, code string) (Member, []string, error) {
	return s.create(name, cred, &code)
}

func (s *Store) create(name string, cred webauthn.Credential, invite *string) (Member, []string, error) {
	name = strings.TrimSpace(name)
	if err := ValidName(name); err != nil {
		return Member{}, nil, err
	}
	if len(cred.ID) == 0 || len(cred.PublicKey) == 0 {
		return Member{}, nil, fmt.Errorf("an account needs a passkey")
	}
	done, err := s.hold()
	if err != nil {
		return Member{}, nil, err
	}
	defer done()

	var inv Invite
	if invite != nil {
		if inv, err = s.invite(*invite); err != nil {
			return Member{}, nil, err
		}
	}
	if _, err := s.readIndex("keys", hashOf(cred.ID)); err == nil {
		return Member{}, nil, fmt.Errorf("that passkey already belongs to an account")
	}
	id, err := randomHex(16)
	if err != nil {
		return Member{}, nil, err
	}
	now := s.now()
	cred.Principal = id
	cred.CreatedAt = now.Unix()
	if cred.Label == "" {
		cred.Label = "First passkey"
	}
	m := Member{ID: id, Name: name, Created: now, LastSeen: now,
		Passkeys: []webauthn.Credential{cred}, Roles: inv.Roles}
	codes, err := s.newRecovery(id, RecoveryCodes)
	m.Recovery = len(codes)
	if err == nil {
		err = s.writeIndex("keys", hashOf(cred.ID), id)
	}
	if err == nil {
		err = s.write(m)
	}
	if err == nil && invite != nil {
		err = s.spend(inv)
	}
	if err != nil {
		// Nothing is left of an account that was not made.
		_ = os.Remove(filepath.Join(s.Dir, id+".json"))
		_ = os.Remove(s.indexPath("keys", hashOf(cred.ID)))
		s.dropCodes(codes)
		return Member{}, nil, err
	}
	return m, codes, nil
}

// Get reads one member.
func (s *Store) Get(id string) (Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

// List is every member, newest first. When some cannot be read it is the
// others, and an error that names those.
func (s *Store) List() ([]Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var out []Member
	var unread []error
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !reID.MatchString(id) {
			continue
		}
		m, err := s.read(id)
		switch {
		case err == nil:
			out = append(out, m)
		case !errors.Is(err, ErrNotFound): // deleted while this was reading
			unread = append(unread, err)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, errors.Join(unread...)
}

// ByCredential finds the member a passkey belongs to.
func (s *Store) ByCredential(credID []byte) (Member, webauthn.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.readIndex("keys", hashOf(credID))
	if err != nil {
		return Member{}, webauthn.Credential{}, ErrNotFound
	}
	m, err := s.read(id)
	if err != nil {
		return Member{}, webauthn.Credential{}, ErrNotFound
	}
	for _, c := range m.Passkeys {
		if string(c.ID) == string(credID) {
			return m, c, nil
		}
	}
	return Member{}, webauthn.Credential{}, ErrNotFound
}

// Used records a passkey's use: the credential as the sign-in left it (its
// counter, and what its authenticator said about verifying and backing up)
// and when. Only those fields, so a label renamed meanwhile stays renamed.
// A counter that does not advance on the one held now is refused with
// webauthn.ErrCounterWentBack, and nothing is written: another sign-in with
// the same credential was recorded since this one was checked. So is one with
// a passkey taken off the account since, as ErrNotFound: it signed in anyway.
func (s *Store) Used(id string, cred webauthn.Credential) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	now, found := s.now(), false
	for i := range m.Passkeys {
		if string(m.Passkeys[i].ID) == string(cred.ID) {
			found = true
			k := &m.Passkeys[i]
			if err := webauthn.CounterAdvanced(k.SignCount, cred.SignCount); err != nil {
				return err
			}
			k.SignCount = cred.SignCount
			k.UserVerified = cred.UserVerified
			k.BackupEligible = cred.BackupEligible
			k.BackupState = cred.BackupState
			k.LastUsed = now.Unix()
		}
	}
	if !found {
		return ErrNotFound
	}
	m.LastSeen = now
	return s.write(m)
}

// FailedBefore records how many failed sign-ins came before the one just
// made, for the account page to say.
func (s *Store) FailedBefore(id string, n int) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	if m.FailedBefore == n {
		return nil
	}
	m.FailedBefore = n
	return s.write(m)
}

// AddPasskey gives a member another passkey.
func (s *Store) AddPasskey(id string, cred webauthn.Credential) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	if len(m.Passkeys) >= MaxPasskeys {
		return fmt.Errorf("an account has at most %d passkeys; remove one first", MaxPasskeys)
	}
	if _, err := s.readIndex("keys", hashOf(cred.ID)); err == nil {
		return fmt.Errorf("that passkey already belongs to an account")
	}
	cred.Principal = id
	cred.CreatedAt = s.now().Unix()
	if cred.Label == "" {
		cred.Label = fmt.Sprintf("Passkey %d", len(m.Passkeys)+1)
	}
	if err := s.writeIndex("keys", hashOf(cred.ID), id); err != nil {
		return err
	}
	m.Passkeys = append(m.Passkeys, cred)
	return s.write(m)
}

// RemovePasskey takes one away. The last one cannot go: an account with no
// passkey is one nobody can sign in to, which is what deleting it is for.
func (s *Store) RemovePasskey(id string, credID []byte) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	if len(m.Passkeys) <= 1 {
		return fmt.Errorf("this is the account's only passkey; add another first, or delete the account")
	}
	kept := m.Passkeys[:0]
	found := false
	for _, c := range m.Passkeys {
		if string(c.ID) == string(credID) {
			found = true
			continue
		}
		kept = append(kept, c)
	}
	if !found {
		return ErrNotFound
	}
	m.Passkeys = kept
	_ = os.Remove(s.indexPath("keys", hashOf(credID)))
	return s.write(m)
}

// NewRecoveryCodes replaces a member's recovery codes with fresh ones. The
// old ones work until the new ones are kept: with the disk full, somebody
// who asked for new codes was left with none. Codes that come back with an
// error are kept, and an old one still works beside them.
func (s *Store) NewRecoveryCodes(id string) ([]string, error) {
	done, err := s.hold()
	if err != nil {
		return nil, err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return nil, err
	}
	old := s.indexFor("recovery", id)
	codes, err := s.newRecovery(id, RecoveryCodes)
	if err == nil {
		m.Recovery = len(codes)
		err = s.write(m)
	}
	if err != nil {
		s.dropCodes(codes)
		return nil, err
	}
	var kept []error
	for _, path := range old {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			kept = append(kept, err)
		}
	}
	return codes, errors.Join(kept...)
}

// Recover uses a recovery code, once, and returns whose it was.
func (s *Store) Recover(code string) (Member, error) {
	done, err := s.hold()
	if err != nil {
		return Member{}, err
	}
	defer done()
	h := hashOf([]byte(normaliseCode(code)))
	id, err := s.readIndex("recovery", h)
	if err != nil {
		return Member{}, ErrNoCode
	}
	// Spent before anything else can fail: a code that worked once must
	// never work twice, whatever happens next.
	if err := os.Remove(s.indexPath("recovery", h)); err != nil {
		return Member{}, ErrNoCode
	}
	m, err := s.read(id)
	if err != nil {
		return Member{}, ErrNoCode
	}
	if m.Disabled {
		return Member{}, ErrDisabled
	}
	if m.Recovery > 0 {
		m.Recovery--
	}
	m.LastSeen = s.now()
	return m, s.write(m)
}

// SetDisabled disables or enables an account. Disabling ends its sessions.
func (s *Store) SetDisabled(id string, disabled bool) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	m.Disabled = disabled
	if disabled {
		s.dropSessionsFor(id)
	}
	return s.write(m)
}

// reSubject is a pseudonym of the subject map: 128 random bits.
var reSubject = lazyre.New(`^[0-9a-f]{32}$`)

// MaxRoles is the most roles one account has.
const MaxRoles = 12

var reRole = lazyre.New(`^[a-z0-9][a-z0-9-]{0,39}$`)

// cleanRoles is roles once each, sorted, and refuses a word that is none.
func cleanRoles(roles []string) ([]string, error) {
	var out []string
	for _, r := range roles {
		if r = strings.TrimSpace(r); r == "" {
			continue
		}
		if !reRole.MatchString(r) {
			return nil, fmt.Errorf("%q is not a usable role: up to 40 lowercase letters, digits and dashes, such as manager", r)
		}
		out = append(out, r)
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) > MaxRoles {
		return nil, fmt.Errorf("an account has %d roles at most", MaxRoles)
	}
	return out, nil
}

// SetRoles gives an account exactly these roles, and says which it had. They
// hold from the next thing it asks for: roles are read with the account.
func (s *Store) SetRoles(id string, roles []string) (was []string, err error) {
	if roles, err = cleanRoles(roles); err != nil {
		return nil, err
	}
	done, err := s.hold()
	if err != nil {
		return nil, err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return nil, err
	}
	was, m.Roles = m.Roles, roles
	return was, s.write(m)
}

// Link records whose an account is: the pseudonym the subject map knows
// the person by. An account is one person's, so one linked to somebody
// else already is refused, and linking it to the same person again changes
// nothing.
func (s *Store) Link(id, subject string) error {
	if !reSubject.MatchString(subject) {
		return fmt.Errorf("%q is not a pseudonym", subject)
	}
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	switch m.Subject {
	case subject:
		return nil
	case "":
	default:
		return fmt.Errorf("the account %s is somebody else's already, and an account is one person's", id)
	}
	m.Subject = subject
	return s.write(m)
}

// OfSubject is every account linked to one of the pseudonyms, oldest
// first.
func (s *Store) OfSubject(subjects ...string) ([]Member, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var out []Member
	for _, m := range all {
		for _, p := range subjects {
			if p != "" && m.Subject == p {
				out = append(out, m)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

// Rename changes a member's display name.
func (s *Store) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if err := ValidName(name); err != nil {
		return err
	}
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return err
	}
	m.Name = name
	return s.write(m)
}

// Delete erases an account and everything that pointed at it.
func (s *Store) Delete(id string) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	return s.delete(id)
}

// delete is Delete, under hold.
func (s *Store) delete(id string) error {
	m, err := s.read(id)
	if errors.Is(err, ErrNotFound) {
		return err
	}
	if err != nil {
		// Erased all the same: one that cannot be read is no use to
		// anybody, and may be the one somebody asked to have gone.
		s.dropIndexFor("keys", id)
	}
	for _, c := range m.Passkeys {
		_ = os.Remove(s.indexPath("keys", hashOf(c.ID)))
	}
	s.dropIndexFor("recovery", id)
	s.dropSessionsFor(id)
	return os.Remove(filepath.Join(s.Dir, id+".json"))
}

// -- sessions ---------------------------------------------------------------

// StartSession signs a member in and returns the token for the cookie. Only
// its hash is kept.
func (s *Store) StartSession(id string) (string, error) {
	return s.startSession(id, false)
}

// StartRecoverySession begins the session a recovery code opens: good
// for adding a passkey and nothing else (see Session.Recovery).
func (s *Store) StartRecoverySession(id string) (string, error) {
	return s.startSession(id, true)
}

func (s *Store) startSession(id string, recovery bool) (string, error) {
	done, err := s.hold()
	if err != nil {
		return "", err
	}
	defer done()
	m, err := s.read(id)
	if err != nil {
		return "", err
	}
	if m.Disabled {
		return "", ErrDisabled
	}
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	b, _ := json.Marshal(Session{Member: id, Created: now, Seen: now, Recovery: recovery})
	if err := atomicfile.Write(s.sessionPath(token), b, 0o600); err != nil {
		return "", err
	}
	return token, nil
}

// SessionMember is the member a session token signs in, if it still does.
//
// A session past either limit is removed as it is found. A use more than a
// minute after the last refreshes it, so an active session stays alive and
// an idle one does not, without a write on every request.
func (s *Store) SessionMember(token string) (Member, error) {
	m, recovery, err := s.session(token)
	if err == nil && recovery {
		return Member{}, ErrRecovering
	}
	return m, err
}

// RecoveringMember is the member a recovery code's session is for, while
// it still is; any other session is not one.
func (s *Store) RecoveringMember(token string) (Member, error) {
	m, recovery, err := s.session(token)
	if err == nil && !recovery {
		return Member{}, ErrNotFound
	}
	return m, err
}

func (s *Store) session(token string) (Member, bool, error) {
	if !reToken.MatchString(token) {
		return Member{}, false, ErrNotFound
	}
	defer s.holdAnyway()()
	path := s.sessionPath(token)
	b, err := atomicfile.Read(path)
	if err != nil {
		return Member{}, false, ErrNotFound
	}
	var sess Session
	if json.Unmarshal(b, &sess) != nil {
		return Member{}, false, ErrNotFound
	}
	now := s.now()
	if sess.over(now) {
		_ = os.Remove(path)
		return Member{}, false, ErrNotFound
	}
	m, err := s.read(sess.Member)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Member{}, false, err
	}
	if err != nil || m.Disabled {
		_ = os.Remove(path)
		return Member{}, false, ErrNotFound
	}
	if now.Sub(sess.Seen) > time.Minute {
		sess.Seen = now
		nb, _ := json.Marshal(sess)
		_ = atomicfile.Write(path, nb, 0o600)
	}
	return m, sess.Recovery, nil
}

// Fresh reports whether a session began a moment ago (FreshLife), so that
// whoever holds it showed the member's passkey just now.
//
// Asked before a passkey is added or taken away, new recovery codes are
// made or the account is deleted. A session is good for thirty days, and
// any copy of its cookie was good for all four: whoever had one could add a
// passkey of their own, take the member's away and keep the account.
func (s *Store) Fresh(token string) bool {
	if !reToken.MatchString(token) {
		return false
	}
	b, err := atomicfile.Read(s.sessionPath(token))
	var sess Session
	if err != nil || json.Unmarshal(b, &sess) != nil || sess.Recovery {
		return false
	}
	age := s.now().Sub(sess.Created)
	return age >= 0 && age < FreshLife
}

// EndSession signs one browser out.
func (s *Store) EndSession(token string) {
	if !reToken.MatchString(token) {
		return
	}
	defer s.holdAnyway()()
	_ = os.Remove(s.sessionPath(token))
}

// EndSessions signs a member out everywhere.
func (s *Store) EndSessions(id string) {
	defer s.holdAnyway()()
	s.dropSessionsFor(id)
}

// EndOtherSessions signs a member out everywhere but where token is.
func (s *Store) EndOtherSessions(id, token string) {
	defer s.holdAnyway()()
	keep := s.sessionPath(token)
	s.eachSession(func(path string, sess Session) {
		if sess.Member == id && path != keep {
			_ = os.Remove(path)
		}
	})
}

// Sessions counts a member's live sessions: those still good, and not one
// that ended by itself and has not been swept away.
func (s *Store) Sessions(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, now := 0, s.now()
	s.eachSession(func(_ string, sess Session) {
		if sess.Member == id && !sess.over(now) {
			n++
		}
	})
	return n
}

// Sweep removes sessions past their limits and invitations past theirs,
// and answers how many went.
func (s *Store) Sweep() int {
	defer s.holdAnyway()()
	now, n := s.now(), 0
	s.eachSession(func(path string, sess Session) {
		if sess.over(now) && os.Remove(path) == nil {
			n++
		}
	})
	for _, inv := range s.invites() {
		if now.After(inv.Expires) && os.Remove(filepath.Join(s.Dir, "invites", inv.Hash)) == nil {
			n++
		}
	}
	return n
}

// -- invitations ------------------------------------------------------------

// NewInvite makes an invitation code, returned once; only its hash is kept.
func (s *Store) NewInvite(by, note string) (string, Invite, error) {
	return s.NewInviteFor(by, note, 1, nil)
}

// NewInviteFor is NewInvite for as many people, each making one account
// with the same code, and beginning with these roles.
func (s *Store) NewInviteFor(by, note string, people int, roles []string) (string, Invite, error) {
	roles, err := cleanRoles(roles)
	if err != nil {
		return "", Invite{}, err
	}
	if people < 1 || people > MaxInvited {
		return "", Invite{}, fmt.Errorf("an invitation is for between 1 and %d people", MaxInvited)
	}
	code, err := newCode()
	if err != nil {
		return "", Invite{}, err
	}
	done, err := s.hold()
	if err != nil {
		return "", Invite{}, err
	}
	defer done()
	now := s.now()
	inv := Invite{Hash: hashOf([]byte(normaliseCode(code))), By: by,
		Note: strings.TrimSpace(note), Created: now, Expires: now.Add(InviteLife), Roles: roles}
	if people > 1 {
		inv.Left = people
	}
	b, _ := json.Marshal(inv)
	if err := atomicfile.Write(filepath.Join(s.Dir, "invites", inv.Hash), b, 0o600); err != nil {
		return "", Invite{}, err
	}
	return code, inv, nil
}

// Invites is every unused invitation, oldest first.
func (s *Store) Invites() []Invite {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invites()
}

// RevokeInvite withdraws an invitation by its hash, or a prefix of it.
func (s *Store) RevokeInvite(prefix string) error {
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	var match []Invite
	for _, inv := range s.invites() {
		if prefix != "" && strings.HasPrefix(inv.Hash, prefix) {
			match = append(match, inv)
		}
	}
	if len(match) != 1 {
		return fmt.Errorf("%d invitations match %q; give more of it", len(match), prefix)
	}
	return os.Remove(filepath.Join(s.Dir, "invites", match[0].Hash))
}

// CheckInvite reports whether a code is a live invitation, without using it.
func (s *Store) CheckInvite(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.invite(code)
	return err
}

// spend takes one account off an invitation: the whole of it, or one of
// those it is for. Under hold.
func (s *Store) spend(inv Invite) error {
	path := filepath.Join(s.Dir, "invites", inv.Hash)
	if inv.Left > 1 {
		inv.Left--
		b, _ := json.Marshal(inv)
		return atomicfile.Write(path, b, 0o600)
	}
	return os.Remove(path)
}

func (s *Store) invite(code string) (Invite, error) {
	h := hashOf([]byte(normaliseCode(code)))
	b, err := atomicfile.Read(filepath.Join(s.Dir, "invites", h))
	if err != nil {
		return Invite{}, ErrNoCode
	}
	var inv Invite
	if json.Unmarshal(b, &inv) != nil || s.now().After(inv.Expires) {
		return Invite{}, ErrNoCode
	}
	return inv, nil
}

func (s *Store) invites() []Invite {
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "invites"))
	var out []Invite
	for _, e := range entries {
		b, err := atomicfile.Read(filepath.Join(s.Dir, "invites", e.Name()))
		if err != nil {
			continue
		}
		var inv Invite
		if json.Unmarshal(b, &inv) == nil && inv.Hash == e.Name() {
			out = append(out, inv)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// -- files ------------------------------------------------------------------

func (s *Store) read(id string) (Member, error) {
	if !reID.MatchString(id) {
		return Member{}, ErrNotFound
	}
	b, err := atomicfile.Read(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, err
	}
	// Nobody, only when there is no file. One that is there and cannot be
	// read is somebody's: taken for nobody, a disk that failed for a moment
	// signed them out for good, and their account was left out of what is
	// kept about a person without a word.
	var m Member
	if err := json.Unmarshal(b, &m); err != nil {
		return Member{}, fmt.Errorf("the account in %s.json cannot be read: %w", id, err)
	}
	if m.ID != id {
		return Member{}, fmt.Errorf("the account in %s.json says it is %q", id, m.ID)
	}
	return m, nil
}

func (s *Store) write(m Member) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.Dir, m.ID+".json"), b, 0o600)
}

var reHash = lazyre.New(`^[0-9a-f]{64}$`)

func (s *Store) indexPath(kind, hash string) string {
	return filepath.Join(s.Dir, kind, hash)
}

func (s *Store) readIndex(kind, hash string) (string, error) {
	if !reHash.MatchString(hash) {
		return "", ErrNotFound
	}
	b, err := atomicfile.Read(s.indexPath(kind, hash))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if !reID.MatchString(id) {
		return "", ErrNotFound
	}
	return id, nil
}

func (s *Store) writeIndex(kind, hash, id string) error {
	return atomicfile.Write(s.indexPath(kind, hash), []byte(id), 0o600)
}

func (s *Store) dropIndexFor(kind, id string) {
	for _, path := range s.indexFor(kind, id) {
		_ = os.Remove(path)
	}
}

// indexFor is the files of an index that lead to an account.
func (s *Store) indexFor(kind, id string) []string {
	entries, _ := os.ReadDir(filepath.Join(s.Dir, kind))
	var out []string
	for _, e := range entries {
		path := filepath.Join(s.Dir, kind, e.Name())
		if b, err := atomicfile.Read(path); err == nil && strings.TrimSpace(string(b)) == id {
			out = append(out, path)
		}
	}
	return out
}

// dropCodes takes away recovery codes nobody was given.
func (s *Store) dropCodes(codes []string) {
	for _, c := range codes {
		_ = os.Remove(s.indexPath("recovery", hashOf([]byte(normaliseCode(c)))))
	}
}

// newRecovery keeps n new codes, and answers those it kept when it could
// not keep them all.
func (s *Store) newRecovery(id string, n int) ([]string, error) {
	codes := make([]string, 0, n)
	for i := 0; i < n; i++ {
		code, err := newCode()
		if err != nil {
			return codes, err
		}
		if err := s.writeIndex("recovery", hashOf([]byte(normaliseCode(code))), id); err != nil {
			return codes, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}

var reToken = lazyre.New(`^[A-Za-z0-9_-]{43}$`)

func (s *Store) sessionPath(token string) string {
	return filepath.Join(s.Dir, "sessions", hashOf([]byte(token)))
}

// SessionName is what a session is kept under: enough to ask later whether it
// goes on, and not enough to be signed in by.
func SessionName(token string) string { return hashOf([]byte(token)) }

// SessionNamed is the member whose session is kept under a name, while it
// goes on. Asking is not using: it does not keep an idle one alive.
func (s *Store) SessionNamed(name string) (Member, error) {
	if !reHash.MatchString(name) {
		return Member{}, ErrNotFound
	}
	b, err := atomicfile.Read(filepath.Join(s.Dir, "sessions", name))
	var sess Session
	if err != nil || json.Unmarshal(b, &sess) != nil || sess.Recovery || sess.over(s.now()) {
		return Member{}, ErrNotFound
	}
	m, err := s.read(sess.Member)
	if err != nil {
		return Member{}, err
	}
	if m.Disabled {
		return Member{}, ErrNotFound
	}
	return m, nil
}

func (s *Store) eachSession(fn func(path string, sess Session)) {
	dir := filepath.Join(s.Dir, "sessions")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		b, err := atomicfile.Read(path)
		if err != nil {
			continue
		}
		var sess Session
		if json.Unmarshal(b, &sess) == nil {
			fn(path, sess)
		}
	}
}

func (s *Store) dropSessionsFor(id string) {
	s.eachSession(func(path string, sess Session) {
		if sess.Member == id {
			_ = os.Remove(path)
		}
	})
}

// -- secrets ----------------------------------------------------------------

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newCode is a recovery or invitation code: 120 random bits, in six groups
// of letters and digits a person can read back without confusing 0 and O.
// A code is found by its hash, so it cannot be salted or stretched; its
// length is what keeps a copy of the hashes from being turned back into
// codes: NIST SP 800-63B-4 asks at least 112 bits of a look-up secret kept
// that way.
func newCode() (string, error) {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := codeEncoding.EncodeToString(b)
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:24], nil
}

// Crockford's alphabet: no I, L, O or U.
var codeEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// normaliseCode forgives how a person types a code back: case, spaces,
// dashes, and the letters Crockford's alphabet reads as digits.
func normaliseCode(code string) string {
	code = strings.ToUpper(code)
	code = strings.NewReplacer("-", "", " ", "", "O", "0", "I", "1", "L", "1").Replace(code)
	return code
}
