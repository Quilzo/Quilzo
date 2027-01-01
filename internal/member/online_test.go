// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package member

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAnAccountThatIsOnlineIsMirrored(t *testing.T) {
	s, _ := newStore(t)
	here, _, err := s.Create("Ada", key("k1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Link(here.ID, strings.Repeat("5", 32)); err != nil {
		t.Fatal(err)
	}
	token, err := s.StartSession(here.ID)
	if err != nil {
		t.Fatal(err)
	}
	ben := strings.Repeat("b", 32)
	var v Online
	if err := json.Unmarshal([]byte(`{"name":"Ben O’Hara","roles":["team","book","team","NOT ONE"],"off":false,"more":1}`), &v); err != nil {
		t.Fatal(err)
	}
	ada := here.Online()
	ada.Roles = []string{"team"}
	if err := s.Mirror([]Member{FromOnline(ben, 1806000000123, v), FromOnline(here.ID, 1806000000123, ada)}, nil); err != nil {
		t.Fatal(err)
	}
	m, err := s.Get(ben)
	if err != nil || m.Name != "Ben O’Hara" || !reflect.DeepEqual(m.Roles, []string{"book", "team"}) || m.Disabled || m.Created.UnixMilli() != 1806000000123 || len(m.Passkeys) != 0 {
		t.Errorf("Ben is %+v (%v)", m, err)
	}
	// What only this computer knows of an account stays.
	m, err = s.Get(here.ID)
	if err != nil || m.Subject == "" || len(m.Passkeys) != 1 || m.Recovery == 0 || !m.Created.Equal(here.Created) || !reflect.DeepEqual(m.Roles, []string{"team"}) {
		t.Errorf("Ada is %+v (%v)", m, err)
	}
	if _, err := s.SessionMember(token); err != nil {
		t.Errorf("a new role signed her out: %v", err)
	}
	// Blocked there, and out here.
	ada.Off = true
	if err := s.Mirror([]Member{FromOnline(here.ID, 1806000000123, ada)}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionMember(token); err == nil {
		t.Error("somebody who is blocked there is signed in here")
	}
	// Gone there, and gone here, as often as it is said.
	for range 2 {
		if err := s.Mirror(nil, []string{here.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Get(here.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Ada is still here (%v)", err)
	}
	if _, _, err := s.ByCredential([]byte("k1")); err == nil {
		t.Error("her passkey is still here")
	}
	// One that cannot be read here is put right by what is there.
	if err := os.WriteFile(filepath.Join(s.Dir, ben+".json"), []byte(`{"id": "b`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Mirror([]Member{FromOnline(ben, 1806000000123, v)}, nil); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Get(ben); err != nil || m.Name != "Ben O’Hara" {
		t.Errorf("a damaged account is %+v (%v)", m, err)
	}
	if err := s.Mirror([]Member{{ID: "../x", Name: "Eve"}}, nil); err == nil {
		t.Error("an account whose number is a path was taken")
	}
}

// Whatever a name says there, the account comes, by a name it can have.
func TestANameFromThere(t *testing.T) {
	for _, x := range [][2]string{{" Maya ", "Maya"}, {"आशा", "आशा"}, {"a\u202egnp", "agnp"}, {"a\x00\nb", "ab"}, {"\u202e", "A member"}, {"", "A member"}, {"\xff", "A member"},
		{strings.Repeat("é", MaxName+5), strings.Repeat("é", MaxName)}} {
		m := FromOnline(strings.Repeat("b", 32), 5, Online{Name: x[0]})
		if m.Name != x[1] || ValidName(m.Name) != nil {
			t.Errorf("%q is called %q here, and should be %q", x[0], m.Name, x[1])
		}
	}
	a := Member{Name: "Ada", Roles: []string{"team"}}
	b := a
	b.Subject, b.Recovery = "x", 3
	if a.OnlineMark() != b.OnlineMark() {
		t.Error("what does not go up changes the mark")
	}
	b.Disabled = true
	if a.OnlineMark() == b.OnlineMark() {
		t.Error("blocking does not change the mark")
	}
}
