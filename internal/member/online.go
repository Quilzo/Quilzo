// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package member

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The accounts of a web app that is online are kept there, where people sign in
// while this computer is off (internal/letterbox). Here is a copy of who they
// are. Their passkeys, sessions and codes never come here.

// Online is an account as it is kept there, beside its number.
type Online struct {
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
	// Off is that the owner has blocked it.
	Off bool `json:"off"`
	// Alone is that it has no passkey, so that only a link lets its person in
	// again. The letterbox alone knows that, and says it.
	Alone bool `json:"alone,omitempty"`
}

// Online is the account as it is to be kept there.
func (m Member) Online() Online {
	return Online{Name: m.Name, Roles: append([]string{}, m.Roles...), Off: m.Disabled}
}

// FromOnline is the account that is kept there as v, made at a moment in
// milliseconds. A name is cut to what a name may be and a role that is none is
// left out, so nothing that stands there keeps the rest from coming.
func FromOnline(id string, at int64, v Online) Member {
	m := Member{ID: id, Name: nameable(v.Name), Created: time.UnixMilli(at).UTC(), Disabled: v.Off}
	for _, r := range v.Roles {
		if reRole.MatchString(r) && len(m.Roles) < MaxRoles {
			m.Roles = append(m.Roles, r)
		}
	}
	slices.Sort(m.Roles)
	m.Roles = slices.Compact(m.Roles)
	return m
}

func nameable(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name))
	if r := []rune(name); len(r) > MaxName {
		name = strings.TrimSpace(string(r[:MaxName]))
	}
	if name == "" {
		return "A member"
	}
	return name
}

// OnlineMark is what an account says that goes up, in a word: another one than
// when it was last the same there and here is a change made here.
func (m Member) OnlineMark() string {
	b, _ := json.Marshal(m.Online()) // words, which always encode
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// Mirror makes the accounts kept here what they are there: list as they are
// there now, and none of gone. What only this computer knows of one stays, such
// as whose it is (Link), and the passkeys of one that signs in here as well.
func (s *Store) Mirror(list []Member, gone []string) error {
	if len(list) == 0 && len(gone) == 0 {
		return nil
	}
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	for _, m := range list {
		if !reID.MatchString(m.ID) || ValidName(m.Name) != nil {
			return errors.New("an account that is online is not one this app can have")
		}
		had, err := s.read(m.ID)
		switch {
		case err == nil:
			if had.OnlineMark() == m.OnlineMark() {
				continue
			}
			had.Name, had.Roles, had.Disabled = m.Name, m.Roles, m.Disabled
			m = had
		case !errors.Is(err, ErrNotFound) && !errors.As(err, new(*json.SyntaxError)) && !errors.As(err, new(*json.UnmarshalTypeError)):
			return err
		}
		if m.Disabled {
			s.dropSessionsFor(m.ID)
		}
		if err := s.write(m); err != nil {
			return err
		}
	}
	for _, id := range gone {
		if err := s.delete(id); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// NewCode is a code like that of an invitation, for the letterbox, which knows
// it by its hash as this store does.
func NewCode() (code, hash string, err error) {
	code, err = newCode()
	return code, hashOf([]byte(normaliseCode(code))), err
}
