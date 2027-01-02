// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/site"
)

// peopleShop is the shop with people, a list and a board online. What the part
// of the letterbox does with this computer's orders is done here (order), and
// what people do there by writes and erases.
type peopleShop struct {
	*boxShop
	cards admin.OnlineParts
	actor admin.Actor
	// codes are those the letterbox has, by their hash, and orders all that
	// this computer gave.
	codes  map[string]letterbox.Do
	orders []letterbox.Do
	// refuses answers an order with a word.
	refuses func(d letterbox.Do) string
}

func expenses() memberdata.Collection {
	return memberdata.Collection{Name: "expenses", Title: "Expenses", Notice: "The office reads them.", Purpose: "to pay you back", Basis: "contract",
		RetentionDays: 365, Signed: true, History: true,
		Fields: []form.Field{
			{Name: "what", Label: "What", Kind: form.Line, Required: true},
			{Name: "amount", Label: "Amount", Kind: form.Number},
			{Name: "receipt", Label: "Receipt", Kind: form.File, Accept: []string{"image"}},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"open", "paid", "refused"}},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"what", "amount", "receipt", "status"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"what", "amount", "receipt"}},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: []string{"what", "amount", "receipt"}},
			{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"what"}},
			{Who: memberdata.Anyone, May: memberdata.Total, Fields: []string{"amount"}},
			{Who: memberdata.Staff, May: memberdata.Read, Fields: []string{"what", "amount", "receipt", "status"}},
			{Who: memberdata.Staff, May: memberdata.Change, Fields: []string{"amount", "status"}},
		}}
}

func openPeopleShop(t *testing.T) *peopleShop {
	t.Helper()
	s := &peopleShop{boxShop: openBoxShop(t), actor: admin.Actor{Name: "dana", Role: auth.RoleAdmin}, codes: map[string]letterbox.Do{}}
	s.is(memberdata.Save(s.root, &memberdata.Set{Collections: []memberdata.Collection{expenses()}}))
	s.is(board.Save(boardsPath(s.root), &board.Set{Boards: []board.Board{{Name: "news", Title: "News", Moderation: "post"}}}))
	st, err := open(s.root)
	s.is(err)
	commit, err := site.SaveDraft(st, map[string]any{
		"club":  map[string]any{"title": "Club", "sections": []any{map[string]any{"comments": map[string]any{"board": "news"}}}},
		"costs": map[string]any{"title": "Costs", "sections": []any{map[string]any{"app_data": map[string]any{"name": "expenses", "view": "figures", "whose": "totals", "show": "sum", "of": "amount"}}}},
	}, "the club", "dana")
	s.is(err)
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts, k.Sets[0].Commit = true, commit }))
	s.box.Order = s.order
	peoplePart{}.Screen(s.root, &s.cards)
	return s
}

// joined is that shop with its people online.
func joined(t *testing.T) *peopleShop {
	t.Helper()
	s := openPeopleShop(t)
	s.is(s.cards.Join.Right(s.actor))
	if _, err := s.cards.Join.Switches[0].Set(t.Context(), true, s.actor); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *peopleShop) thing(id string) *letterbox.Thing {
	if i := slices.IndexFunc(s.box.Things, func(x letterbox.Thing) bool { return x.ID == id }); i >= 0 {
		return &s.box.Things[i]
	}
	return nil
}

// theirs are what people have there: accounts, records and posts, and not the
// totals, which this computer works out.
func (s *peopleShop) theirs() []letterbox.Thing {
	return slices.DeleteFunc(slices.Clone(s.box.Things), func(x letterbox.Thing) bool { return x.Kind == kindTotal })
}

// order is what the letterbox does (the plan, 3.32).
func (s *peopleShop) order(d letterbox.Do) letterbox.Did {
	s.orders = append(s.orders, d)
	if s.refuses != nil {
		if no := s.refuses(d); no != "" {
			return letterbox.Did{No: no}
		}
	}
	x := s.thing(d.ID)
	switch d.A {
	case "put", "member", "hold", "drop":
		switch {
		case x == nil && (d.A != "put" || d.N != 0):
			return letterbox.Did{No: "gone"}
		case x != nil && x.N != d.N:
			now := *x
			return letterbox.Did{No: "changed", Now: &now}
		}
	}
	switch d.A {
	case "put":
		if x == nil {
			s.box.Things = append(s.box.Things, letterbox.Thing{ID: d.ID, Kind: d.Kind, Shelf: d.Shelf, Who: d.Who, At: d.At})
			x = s.thing(d.ID)
		}
		x.N, x.Held, x.V = s.box.Next(), d.Held, d.V
		if d.Kind == kindMember {
			x.V = s.alone(d.V) // no passkey is in an order
		}
	case "member":
		x.N, x.V = s.box.Next(), d.V
	case "hold":
		x.N, x.Held = s.box.Next(), d.Held
	case "drop":
		s.erases(d.ID)
		return letterbox.Did{}
	case "erase":
		s.erases(d.Who)
		return letterbox.Did{}
	case "code", "again":
		s.codes[d.Hash] = d
		if d.Until <= 1 {
			delete(s.codes, d.Hash)
		}
		return letterbox.Did{}
	default:
		return letterbox.Did{No: "gone"}
	}
	return letterbox.Did{N: x.N}
}

// alone is a member as the letterbox says it of one without a passkey.
func (s *peopleShop) alone(v []byte) []byte {
	s.Helper()
	var m member.Online
	s.is(json.Unmarshal(v, &m))
	m.Alone = true
	out, err := json.Marshal(m)
	s.is(err)
	return out
}

// erases takes one away there, with all that is its own.
func (s *peopleShop) erases(id string) {
	s.box.Things = slices.DeleteFunc(s.box.Things, func(x letterbox.Thing) bool {
		if x.ID != id && x.Who != id {
			return false
		}
		s.box.Erased = append(s.box.Erased, pretend.Erased{N: s.box.Next(), ID: x.ID})
		return true
	})
}

// there has somebody join, write or change something online.
func (s *peopleShop) there(id, kind, shelf, who string, held bool, v any) {
	s.Helper()
	b, err := json.Marshal(v)
	s.is(err)
	if x := s.thing(id); x != nil {
		x.N, x.Held, x.V = s.box.Next(), held, b
		return
	}
	n := s.box.Next()
	s.box.Things = append(s.box.Things, letterbox.Thing{ID: id, Kind: kind, Shelf: shelf, Who: who, N: n, At: n, Held: held, V: b})
}

func (s *peopleShop) joins(id, name string, roles ...string) {
	s.Helper()
	s.there(id, kindMember, "", "", false, member.Online{Name: name, Roles: append([]string{}, roles...)})
}

func (s *peopleShop) claims(id, who string, say map[string]string) {
	s.Helper()
	s.there(id, kindRecord, "expenses", who, false, memberdata.Online{Say: say, Open: map[string][]string{"member": {"what"}, "total": {"amount"}}, Up: time.Now().UnixMilli()})
}

func (s *peopleShop) posts(id, who, name, words string, held bool) {
	s.Helper()
	s.there(id, kindRecord, "board-news", who, held, board.Online{Say: map[string]string{"page": "club", "body": words}, By: name, Up: time.Now().UnixMilli()})
}

func (s *peopleShop) people() *peopleKept {
	s.Helper()
	p, err := loadPeople(s.root, shopApp)
	s.is(err)
	return p
}

func (s *peopleShop) record(id, who string) (memberdata.Record, error) {
	s.Helper()
	st, err := openMemberData(s.root)
	s.is(err)
	return st.Mine("expenses", who, id)
}

func (s *peopleShop) member(id string) (member.Member, error) {
	s.Helper()
	st, err := openMembers(s.root)
	s.is(err)
	return st.Get(id)
}

func (s *peopleShop) post(id string) (board.Post, error) {
	s.Helper()
	st, err := openPosts(s.root)
	s.is(err)
	return st.Get(id)
}

// saysThere is what a record says online.
func (s *peopleShop) saysThere(id string) memberdata.Online {
	s.Helper()
	var v memberdata.Online
	if x := s.thing(id); x != nil {
		s.is(json.Unmarshal(x.V, &v))
	}
	return v
}

// quiet has every look from here on give no order.
func (s *peopleShop) quiet(why string) {
	s.Helper()
	s.look()
	n := len(s.orders)
	s.look()
	if got := s.orders[n:]; len(got) > 0 {
		s.Errorf("%s: nothing changed, and orders went: %+v", why, got)
	}
}

// codeHash is a code as the letterbox keeps it.
func codeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func id32(c string) string { return strings.Repeat(c, 32) }

var maya, ben = id32("a"), id32("b")

func TestPeopleAndTheirListsOnline(t *testing.T) {
	s := openPeopleShop(t)
	join := s.cards.Join
	if n, err := join.Switches[0].Now(); err != nil || n.On || n.First == "" {
		t.Errorf("before anything was pressed: %+v %v", n, err)
	}
	s.look()
	if o := s.box.Offer; o.People != nil || len(o.Shelves) > 0 || len(s.orders) > 0 {
		t.Errorf("nothing was switched on, and it says %+v %v", o.People, s.orders)
	}
	if _, err := join.Switches[0].Set(t.Context(), true, s.actor); err == nil {
		t.Error("people can join before anybody looked at who can read what")
	}
	rows, widened, err := join.Reads()
	if err != nil || !widened || len(rows) != 5 {
		t.Fatalf("who can read what: %+v %v %v", rows, widened, err)
	}
	for _, r := range rows {
		if r.Field == "What" && (!r.Owner || !r.Members || r.Everybody) || r.Field == "What people write" && !r.Everybody {
			t.Errorf("%+v", r)
		}
	}
	s.is(join.Right(s.actor))
	if said, err := join.Switches[0].Set(t.Context(), true, s.actor); err != nil || !strings.Contains(said, "invite") {
		t.Fatal(said, err)
	}
	o := s.box.Offer
	if o.People == nil || !o.People.On || o.People.Join != joinAsked || o.People.Most != 500 {
		t.Fatalf("who may join: %+v", o.People)
	}
	if at := o.People.At; len(at) != 1 || at[0] != (letterbox.PasskeyHome{Page: "https://my-shop.mine.workers.dev", RP: "my-shop.mine.workers.dev"}) {
		t.Errorf("passkeys are for %+v", at)
	}
	if b := o.Shelves["board-news"]; len(o.Shelves) != 2 || b.Hold || !slices.Equal(b.Fields[0].Of, []string{"club"}) || o.Shelves["expenses"].Mark == "" {
		t.Errorf("the lists: %+v", o.Shelves)
	}

	link, err := join.Invite(t.Context(), []string{"helper"}, 3, s.actor)
	s.is(err)
	_, code, _ := strings.Cut(link, "https://my-shop.mine.workers.dev/join#")
	if got := s.codes[codeHash(code)]; len(code) != 24 || got.Kind != "invite" || string(got.V) != `{"roles":["helper"],"most":3}` || got.Until <= time.Now().UnixMilli() {
		t.Errorf("the invitation %s is there as %+v", link, got)
	}

	// Maya joins, writes, and posts. All of it is here with the next look.
	s.joins(maya, "Maya", "helper")
	s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "12.50"})
	s.posts(id32("2"), maya, "Maya", "Hello <b>all</b>", false)
	s.look()
	m, err := s.member(maya)
	s.is(err)
	if m.Name != "Maya" || !slices.Equal(m.Roles, []string{"helper"}) {
		t.Errorf("%+v", m)
	}
	if r, err := s.record(id32("1"), maya); err != nil || r.Values["amount"] != "12.50" || len(r.Files) != 0 {
		t.Errorf("%+v %v", r, err)
	}
	if p, err := s.post(id32("2")); err != nil || p.Body != "Hello <b>all</b>" || p.Thread != "club" || p.State != board.Visible {
		t.Errorf("%+v %v", p, err)
	}
	s.quiet("what came is here")

	// What is done here is so there.
	_, _, err = decideMembersRecord(s.root, "expenses", id32("1"), memberdata.Sent{Values: map[string]string{"status": "paid"}}, s.by)
	s.is(err)
	s.is(join.Block(t.Context(), maya, true, s.actor))
	if got := s.saysThere(id32("1")); got.Say["status"] != "paid" || got.Say["what"] != "Paint" || got.By != "Maya" || got.Log[len(got.Log)-1].By != "staff" {
		t.Errorf("there it says %+v", got)
	}
	var v member.Online
	s.is(json.Unmarshal(s.thing(maya).V, &v))
	if !v.Off || v.Name != "Maya" {
		t.Errorf("who is blocked here is there %+v", v)
	}
	s.is(join.Block(t.Context(), maya, false, s.actor))
	s.quiet("what was done here is there")

	// Taken away there it goes here, and the other way round.
	s.erases(id32("2"))
	s.look()
	if _, err := s.post(id32("2")); !errors.Is(err, board.ErrNotFound) {
		t.Errorf("a post that was deleted online is here: %v", err)
	}
	s.is(join.Erase(t.Context(), maya, s.actor))
	if left := s.theirs(); len(left) != 0 {
		t.Errorf("who was erased here has still %+v there", left)
	}
	if last := s.orders[len(s.orders)-1]; last.A != "erase" || last.Who != maya {
		t.Errorf("one press erases all at once, and the last order is %+v", last)
	}
	s.quiet("everybody is gone")
	if n, err := join.Switches[0].Now(); err != nil || !n.On || !n.There || n.Says != "0 people joined." {
		t.Errorf("%+v %v", n, err)
	}
}

// Somebody changes the same as the shop, and is faster. Theirs stands, and what
// was written here is beside it.
func TestChangedMeanwhileWordsStay(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "12"})
	s.look()
	decide := func(values map[string]string) {
		t.Helper()
		_, _, err := decideMembersRecord(s.root, "expenses", id32("1"), memberdata.Sent{Values: values}, s.by)
		s.is(err)
	}
	waits := func() []admin.Waiting {
		t.Helper()
		list, err := s.cards.Waiting[0].List()
		s.is(err)
		return list
	}
	for name, between := range map[string]bool{"before the look": false, "while it is on its way": true} {
		t.Run(name, func(t *testing.T) {
			decide(map[string]string{"status": "paid", "amount": "15"})
			change := func() { s.claims(id32("1"), maya, map[string]string{"what": "Paint and brushes", "amount": "30"}) }
			if between {
				done := false
				s.refuses = func(letterbox.Do) string {
					if !done {
						done = true
						change()
					}
					return ""
				}
			} else {
				change()
			}
			s.look()
			s.look()
			s.refuses = nil
			if r, err := s.record(id32("1"), maya); err != nil || r.Values["amount"] != "30" || r.Values["status"] != "" {
				t.Errorf("here it says %+v %v", r.Values, err)
			}
			if got := s.saysThere(id32("1")).Say; got["amount"] != "30" || got["status"] != "" {
				t.Errorf("there it says %v", got)
			}
			list := waits()
			if len(list) != 1 || list[0].Who != "Maya" || !strings.Contains(list[0].Text, "Amount: 15") || !strings.Contains(list[0].About, "What you wrote is still here") {
				t.Fatalf("what was written here: %+v", list)
			}
			if _, err := s.cards.Waiting[0].Do(t.Context(), list[0].ID, "mine", "", s.actor); err == nil {
				t.Error("what is not for staff to say was put in")
			}
			if _, err := s.cards.Waiting[0].Do(t.Context(), list[0].ID, "theirs", "", s.actor); err != nil || len(waits()) != 0 {
				t.Errorf("%v, and %v waits", err, waits())
			}
			s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "12"})
			s.look()
		})
	}

	// Only what staff may say: that goes in its place with one press.
	decide(map[string]string{"status": "paid"})
	s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "13"})
	s.look()
	decide(map[string]string{"status": "refused"})
	s.look()
	if got := s.saysThere(id32("1")).Say; got["status"] != "refused" || got["amount"] != "13" {
		t.Errorf("there it says %v", got)
	}

	// A name is somebody's own, and who is blocked the shop's.
	st, err := openMembers(s.root)
	s.is(err)
	s.is(blockMember(s.root, st, maya, true))
	s.joins(maya, "Maya K")
	s.look()
	s.look()
	var v member.Online
	s.is(json.Unmarshal(s.thing(maya).V, &v))
	if m, err := s.member(maya); err != nil || m.Name != "Maya K" || !m.Disabled || !v.Off || v.Name != "Maya K" {
		t.Errorf("here %+v, there %+v, %v", m, v, err)
	}
}

// Wherever a look is stopped, the next one ends it: nothing is there twice,
// nobody who was erased stays, and what was written here is still beside what
// took its place.
func TestALookAtPeopleThatIsStoppedLosesNothing(t *testing.T) {
	busy := func() *peopleShop {
		s := joined(t)
		s.joins(maya, "Maya")
		s.joins(ben, "Ben")
		s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "12"})
		s.claims(id32("2"), ben, map[string]string{"what": "Nails"})
		s.look()
		_, _, err := decideMembersRecord(s.root, "expenses", id32("1"), memberdata.Sent{Values: map[string]string{"amount": "15"}}, s.by)
		s.is(err)
		s.claims(id32("1"), maya, map[string]string{"what": "Paint and brushes", "amount": "30"})
		s.erases(ben)
		s.joins(id32("c"), "Cleo")
		s.claims(id32("3"), id32("c"), map[string]string{"what": "Wood"})
		s.posts(id32("4"), id32("c"), "Cleo", "Hello", false)
		return s
	}
	all := func(s *peopleShop) string {
		h, err := openPeople(s.root)
		s.is(err)
		things, _, err := h.things()
		s.is(err)
		var here, there []string
		for _, x := range things {
			here = append(here, x.ID[:1]+x.Kind)
		}
		for _, x := range s.box.Things {
			if x.Kind != kindTotal {
				there = append(there, x.ID[:1]+x.Kind)
			}
		}
		slices.Sort(here)
		slices.Sort(there)
		p := s.people()
		r, err := s.record(id32("1"), maya)
		s.is(err)
		return fmt.Sprint(here, there, r.Values, p.Meanwhile[id32("1")].Mine, len(p.Meanwhile), p.Lost, len(p.Again))
	}
	whole := busy()
	whole.look()
	want := all(whole)
	if !strings.Contains(want, "amount:30") || !strings.Contains(want, "amount:15") || strings.Contains(want, "b"+kindMember) || !strings.Contains(want, "c"+kindMember) {
		t.Fatalf("what should be: %s", want)
	}

	errOff := errors.New("the power is gone")
	was := boxStep
	t.Cleanup(func() { boxStep = was })
	seen := map[string]bool{}
	for stop := 1; ; stop++ {
		s := busy()
		steps, where := 0, ""
		boxStep = func(what string) error {
			if steps++; steps == stop {
				where = what
				return errOff
			}
			return nil
		}
		_, err := fetchLetters(t.Context(), s.root)
		boxStep = was
		if where == "" {
			s.is(err)
			break
		}
		if seen[where] = true; !errors.Is(err, errOff) {
			t.Fatalf("stopped before %s: %v", where, err)
		}
		s.look()
		if got := all(s); got != want {
			t.Errorf("stopped at step %d, before %s, it is\n%s\nand should be\n%s", stop, where, got, want)
		}
		s.quiet("stopped before " + where)
	}
	if !seen["beside"] || !seen["people"] || !seen["state"] {
		t.Errorf("it was stopped only before %v", slices.Sorted(maps.Keys(seen)))
	}
}

// What an old copy does not know of stays as it is: who was erased since, who
// was blocked, and who came.
func TestErasedStaysErasedFromOldCopy(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.joins(ben, "Ben")
	s.claims(id32("1"), maya, map[string]string{"what": "Paint"})
	s.claims(id32("2"), ben, map[string]string{"what": "Nails"})
	s.claims(id32("3"), ben, map[string]string{"what": "Wood"})
	s.look()
	file, key := copied(t, s.root)

	s.is(s.cards.Join.Erase(t.Context(), maya, s.actor))
	s.erases(id32("2"))
	s.claims(id32("3"), ben, map[string]string{"what": "Wood and glue"})
	s.joins(id32("c"), "Cleo")
	s.look()
	// And these never reached the letterbox before the computer was gone.
	st, err := openMembers(s.root)
	s.is(err)
	s.is(blockMember(s.root, st, ben, true))

	check := func(t *testing.T, old *peopleShop, sameComputer bool) {
		t.Helper()
		n := len(s.orders)
		old.look()
		if len(s.orders) != n {
			t.Errorf("orders went before it caught up: %+v", s.orders[n:])
		}
		for range 3 {
			old.look()
		}
		if _, err := old.member(maya); !errors.Is(err, member.ErrNotFound) {
			t.Errorf("who was erased is back: %v", err)
		}
		for _, id := range []string{id32("1"), id32("2")} {
			if _, err := old.record(id, maya); err == nil {
				t.Error("a record of hers is back")
			}
			if _, err := old.record(id, ben); err == nil {
				t.Error("a record that was erased online is back")
			}
			if s.thing(id) != nil {
				t.Errorf("%s was put there again", id)
			}
		}
		if r, err := old.record(id32("3"), ben); err != nil || r.Values["what"] != "Wood and glue" {
			t.Errorf("%+v %v", r.Values, err)
		}
		if m, err := old.member(id32("c")); err != nil || m.Name != "Cleo" {
			t.Errorf("who came since: %+v %v", m, err)
		}
		var v member.Online
		s.is(json.Unmarshal(s.thing(ben).V, &v))
		if m, err := old.member(ben); err != nil || m.Disabled != sameComputer || v.Off != sameComputer {
			t.Errorf("who was blocked: here %v, there %v, %v", m.Disabled, v.Off, err)
		}
	}
	openOld := func(t *testing.T) *peopleShop {
		shop := *s.boxShop
		old := &peopleShop{boxShop: &shop, actor: s.actor}
		old.root, _ = openedCopyOf(t, file, key)
		return old
	}
	t.Run("on another computer", func(t *testing.T) {
		at, err := gonePath(shopApp)
		s.is(err)
		s.is(os.Rename(at, at+".away"))
		defer func() { s.is(os.Rename(at+".away", at)) }()
		check(t, openOld(t), false)
	})
	t.Run("on this one", func(t *testing.T) { check(t, openOld(t), true) })
}

// The letterbox is another one and has none of it. Nothing here goes for that,
// and nothing goes up until somebody says so.
func TestLetterboxEmptied(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.joins(ben, "Ben")
	s.claims(id32("1"), maya, map[string]string{"what": "Paint"})
	s.posts(id32("2"), ben, "Ben", "Hello", false)
	s.look()
	for _, name := range []string{"known", "the state was lost as well"} {
		t.Run(name, func(t *testing.T) {
			_, s.box = s.sky.Put(cloudput.BoxName("my-shop"), s.keys, nil, nil)
			s.box.Order = s.order
			if name != "known" {
				s.is(os.WriteFile(boxStatePath(s.root), []byte("{"), 0o600))
			}
			n := len(s.orders)
			for range 3 {
				s.look()
			}
			if len(s.orders) != n {
				t.Errorf("it went there by itself: %+v", s.orders[n:])
			}
			lost, when, err := s.cards.Join.Lost()
			if err != nil || lost != 4 || time.Since(when) > time.Hour {
				t.Fatalf("%d are lost since %v, %v", lost, when, err)
			}
			if _, err := s.member(ben); err != nil {
				t.Fatal("somebody is gone from here as well")
			}
			s.is(s.cards.Join.PutBack(t.Context(), s.actor))
			if now := s.theirs(); len(now) != 4 || s.saysThere(id32("1")).Say["what"] != "Paint" {
				t.Errorf("there is now %+v", now)
			}
			people, err := s.cards.Join.People()
			if err != nil || len(people) != 2 || !people[0].Alone || !people[1].Alone || people[0].Has != 1 {
				t.Errorf("everybody needs a link: %+v %v", people, err)
			}
			if n, _, err := s.cards.Join.Lost(); n != 0 || err != nil {
				t.Errorf("%d are lost still, %v", n, err)
			}
			s.quiet("it was put back")
		})
	}
}

// What is known of the letterbox is lost, or what is known of its people. All
// comes once more, and what was erased there meanwhile goes here.
func TestWhatWasKnownIsLost(t *testing.T) {
	for name, lose := range map[string]func(s *peopleShop){
		"of the letterbox": func(s *peopleShop) { s.is(os.WriteFile(boxStatePath(s.root), []byte("{"), 0o600)) },
		"of the people":    func(s *peopleShop) { s.is(os.WriteFile(peoplePath(s.root), []byte("{\"on\":tr"), 0o600)) },
		"the records themselves": func(s *peopleShop) {
			s.is(os.RemoveAll(memberDataDir(s.root)))
			lookedAt.Delete(s.root)
		},
		"half a year": func(s *peopleShop) {
			s.is(changeBox(s.root, shopApp, nil, func(st *boxState) { st.Since -= (200 * 24 * time.Hour).Milliseconds() }))
			s.box.Erased = nil // it tells for 180 days what went
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := joined(t)
			s.joins(maya, "Maya")
			s.claims(id32("1"), maya, map[string]string{"what": "Paint"})
			s.claims(id32("2"), maya, map[string]string{"what": "Nails"})
			s.look()
			s.erases(id32("2"))
			if name != "half a year" {
				s.look()
			}
			lose(s)
			n := len(s.orders)
			for range 4 {
				s.look()
			}
			for _, d := range s.orders[n:] {
				if d.A == "drop" || d.A == "erase" || d.N == 0 && d.Kind != kindTotal {
					t.Errorf("an order went: %+v", d)
				}
			}
			if r, err := s.record(id32("1"), maya); err != nil || r.Values["what"] != "Paint" {
				t.Errorf("%+v %v", r, err)
			}
			if _, err := s.record(id32("2"), maya); name != "of the people" && !errors.Is(err, memberdata.ErrNotFound) {
				t.Errorf("what was erased there is here: %v", err)
			}
			if s.thing(id32("1")) == nil || s.thing(maya) == nil {
				t.Error("something is gone there")
			}
			if name != "of the people" { // where the switch itself is off now
				s.quiet("all is here again")
			}
		})
	}
}

// A rule that shows more waits for the person. One that shows less does not.
func TestARuleThatGrowsWaits(t *testing.T) {
	s := joined(t)
	rule := func(change func(c *memberdata.Collection)) string {
		t.Helper()
		c := expenses()
		change(&c)
		s.is(memberdata.Save(s.root, &memberdata.Set{Collections: []memberdata.Collection{c}}))
		s.look()
		x, err := letterbox.ShelfOf(&c)
		s.is(err)
		return x.Mark
	}
	was := s.box.Offer.Shelves["expenses"]
	rule(func(c *memberdata.Collection) { c.Rules[3].Fields = []string{"what", "amount"} })
	if now := s.box.Offer.Shelves["expenses"]; now.Mark != was.Mark {
		t.Error("everybody sees the amounts, and nobody was asked")
	}
	if _, widened, err := s.cards.Join.Reads(); err != nil || !widened {
		t.Errorf("nobody is asked: %v", err)
	}
	if n, err := s.cards.Join.Switches[0].Now(); err != nil || !strings.Contains(n.Says, "That is right") {
		t.Errorf("%+v %v", n, err)
	}
	s.is(s.cards.Join.Right(s.actor))
	s.look()
	if now := s.box.Offer.Shelves["expenses"]; !slices.Equal(now.See["member"], []string{"what", "amount"}) {
		t.Errorf("the person agreed, and members see %v", now.See["member"])
	}
	mark := rule(func(c *memberdata.Collection) { c.Rules, c.Signed = slices.Delete(c.Rules, 3, 4), false })
	if now := s.box.Offer.Shelves["expenses"]; now.Mark != mark || now.See["member"] != nil {
		t.Errorf("a rule that shows less waits: %+v", now.See)
	}
	rule(func(*memberdata.Collection) {})
	if now := s.box.Offer.Shelves["expenses"]; now.Mark != mark {
		t.Error("it shows more again, and nobody was asked")
	}
	// A list nobody agreed to is not there, and neither is what it holds.
	set := &memberdata.Set{Collections: []memberdata.Collection{expenses()}}
	more := expenses()
	more.Name = "wishes"
	set.Collections = append(set.Collections, more)
	s.is(memberdata.Save(s.root, set))
	st, err := openMemberData(s.root)
	s.is(err)
	_, err = st.Create(&more, maya, map[string]string{"what": "A lamp"})
	s.is(err)
	s.look()
	if _, ok := s.box.Offer.Shelves["wishes"]; ok || slices.ContainsFunc(s.box.Things, func(x letterbox.Thing) bool { return x.Shelf == "wishes" }) {
		t.Error("a new list is online, and nobody agreed")
	}
}

func TestLetInAgainOldPhoneOut(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.look()
	if _, err := s.cards.Join.Again(t.Context(), ben, s.actor); err == nil {
		t.Error("a link for somebody who is not there")
	}
	one, err := s.cards.Join.Again(t.Context(), maya, s.actor)
	s.is(err)
	two, err := s.cards.Join.Again(t.Context(), maya, s.actor)
	s.is(err)
	_, code, _ := strings.Cut(two, "/join#")
	if d := s.codes[codeHash(code)]; one == two || d.A != "again" || d.Who != maya {
		t.Errorf("the link %s is there as %+v", two, d)
	}
	people, err := s.cards.Join.People()
	if err != nil || !people[0].Alone {
		t.Errorf("%+v %v", people, err)
	}
	// She is in, and the letterbox says so.
	s.joins(maya, "Maya")
	s.look()
	if people, err = s.cards.Join.People(); err != nil || people[0].Alone {
		t.Errorf("%+v %v", people, err)
	}
	s.quiet("the link went once")

	// One that does not go is none.
	s.refuses = func(d letterbox.Do) string { return "later" }
	if link, err := s.cards.Join.Again(t.Context(), maya, s.actor); err == nil {
		t.Errorf("a link that opens nothing: %s", link)
	}
	if link, err := s.cards.Join.Invite(t.Context(), nil, 1, s.actor); err == nil {
		t.Errorf("an invitation that opens nothing: %s", link)
	}
	s.refuses = nil
	if st, err := openMembers(s.root); err != nil || len(st.Invites()) != 0 || len(s.people().Codes) != 1 {
		t.Errorf("they are kept: %v %+v %v", st.Invites(), s.people().Codes, err)
	}
	// An invitation that is taken back here is over there.
	link, err := s.cards.Join.Invite(t.Context(), nil, 1, s.actor)
	s.is(err)
	_, code, _ = strings.Cut(link, "/join#")
	st, err := openMembers(s.root)
	s.is(err)
	s.is(st.RevokeInvite(codeHash(code)))
	s.look()
	if _, ok := s.codes[codeHash(code)]; ok {
		t.Error("an invitation that was taken back opens the door")
	}
	s.quiet("it was taken back")
}

func TestChildrensAppHasNoOpenDoor(t *testing.T) {
	s := joined(t)
	join := s.cards.Join
	if err := join.SetDoor(joinAny, true, s.actor); err == nil {
		t.Error("anybody may join a web app for children")
	}
	s.is(join.SetDoor(joinAny, false, s.actor))
	s.look()
	if o := s.box.Offer; o.People.Join != joinAny || !o.Shelves["board-news"].Hold {
		t.Errorf("the door is open and posts do not wait: %+v %v", o.People, o.Shelves["board-news"].Hold)
	}
	s.is(join.SetDoor(joinAsked, true, s.actor))
	setConfigs(t, s.root, map[string]string{"site.members": "open"})
	s.look()
	if o := s.box.Offer; o.People.Join != joinAsked || !o.People.Children || !o.Shelves["board-news"].Hold {
		t.Errorf("for children: %+v %v", o.People, o.Shelves["board-news"].Hold)
	}
	s.is(join.SetDoor(joinNone, false, s.actor))
	s.look()
	if door, children, err := join.Door(); door != joinNone || children || err != nil || s.box.Offer.People.Join != joinNone {
		t.Errorf("nobody new: %s %v %v %+v", door, children, err, s.box.Offer.People)
	}
	if _, err := join.Invite(t.Context(), nil, 1, s.actor); err == nil {
		t.Error("nobody new may join, and somebody was invited")
	}
	if _, err := join.Switches[0].Set(t.Context(), false, s.actor); err != nil || s.box.Offer.People != nil || len(s.box.Offer.Shelves) != 0 {
		t.Errorf("switched off: %+v %v", s.box.Offer.People, err)
	}
}

// A post waits, is hidden for a reason, is written anew and waits again.
func TestWhatWaitsIsShownOrHidden(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.posts(id32("1"), maya, "Maya", "Buy my car", true)
	s.look()
	w := s.cards.Waiting[0]
	list, err := w.List()
	s.is(err)
	if len(list) != 1 || list[0].Kind != "post" || list[0].Text != "Buy my car" || list[0].About != "On your page club" {
		t.Fatalf("%+v", list)
	}
	if _, err := w.Do(t.Context(), list[0].ID, "hide", "", s.actor); err == nil {
		t.Error("hidden without a reason")
	}
	_, err = w.Do(t.Context(), list[0].ID, "hide", list[0].No.Of[2], s.actor)
	s.is(err)
	if d := s.orders[len(s.orders)-1]; d.A != "hold" || !d.Held || d.Why != "3" {
		t.Errorf("the reason is there as %+v", d)
	}
	if again, err := w.List(); err != nil || len(again) != 0 {
		t.Errorf("it was looked at, and waits: %+v %v", again, err)
	}
	s.quiet("it is hidden")
	s.posts(id32("1"), maya, "Maya", "Who lends me a car?", true)
	s.look()
	if list, err = w.List(); err != nil || len(list) != 1 {
		t.Fatalf("it says something else, and does not wait: %+v %v", list, err)
	}
	if said, err := w.Do(t.Context(), list[0].ID, "show", "", s.actor); err != nil || !strings.Contains(said, "shown") {
		t.Error(said, err)
	}
	if s.thing(id32("1")).Held {
		t.Error("it was shown here, and waits there")
	}
	if _, err := w.Do(t.Context(), list[0].ID, "burn", "", s.actor); err == nil {
		t.Error("a button there is none of")
	}
	s.quiet("it is shown")
}

// What the letterbox does not take does not keep the others back, and is not
// sent again and again.
func TestListFullAt5000(t *testing.T) {
	s := joined(t)
	c := expenses()
	st, err := openMemberData(s.root)
	s.is(err)
	c.PerMember = 200
	s.is(memberdata.Save(s.root, &memberdata.Set{Collections: []memberdata.Collection{c}}))
	s.is(s.cards.Join.Right(s.actor))
	var ids []string
	for range 120 {
		r, err := st.Create(&c, maya, map[string]string{"what": "Paint"})
		s.is(err)
		ids = append(ids, r.ID)
	}
	full := map[string]bool{}
	s.refuses = func(d letterbox.Do) string {
		if full[d.ID] = full[d.ID] || slices.Contains(ids[:60], d.ID); full[d.ID] {
			return "full"
		}
		return ""
	}
	for range 3 {
		s.look()
	}
	moments := map[int64]bool{}
	for _, id := range ids[60:] {
		x := s.thing(id)
		if x == nil {
			t.Fatal("one that had room is not there")
		}
		moments[x.At] = true
	}
	if len(moments) != 60 {
		t.Errorf("60 records are of %d moments", len(moments))
	}
	s.quiet("it is full")
	if no := s.people().No[ids[0]]; no.Why != "full" {
		t.Errorf("why it is not there: %+v", no)
	}
	s.refuses = nil
	_, err = st.Set(&c, ids[0], memberdata.Taken{Fields: []string{"amount"}, Values: map[string]string{"amount": "3"}}, "dana")
	s.is(err)
	s.look()
	if s.thing(ids[0]) == nil {
		t.Error("it says something else now, and is not tried")
	}
}

// lockedPieces is a file as a page sends it: each piece locked with the file's
// own key, and its number in the nonce and in what is checked.
func lockedPieces(t *testing.T, app, id string, f int, key, data []byte) [][]byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	parts := slices.Collect(slices.Chunk(data, letterbox.PieceMost-lock.Overhead()))
	for i, part := range parts {
		nonce := binary.BigEndian.AppendUint32(make([]byte, 8), uint32(i))
		out = append(out, lock.Seal(nil, nonce, part, fmt.Appendf(nil, "quilzo file 1\n%s\n%s\n%d\n%d\n%d", app, id, f, i, len(parts))))
	}
	return out
}

// A file comes in pieces, over several looks, and is looked at before it is
// kept.
func TestFilesOfAListComeHere(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	picture := aPhoto(t, 1200, 900, color.RGBA{200, 30, 30, 255})
	picture = append(picture, make([]byte, 2<<20)...) // what follows a picture is none of it
	id, key := id32("1"), bytes.Repeat([]byte{7}, 32)
	pieces := lockedPieces(t, shopApp, id, 0, key, picture)
	lost := true
	s.box.Piece = func(p letterbox.Piece) []byte {
		if p.ID != id || p.F != 0 || p.I >= len(pieces) || lost && p.I == 2 {
			return nil
		}
		return pieces[p.I]
	}
	file := func(key []byte, size int) {
		s.there(id, kindRecord, "expenses", maya, false, memberdata.Online{Say: map[string]string{"what": "Paint", "receipt": "receipt.png"}, Open: map[string][]string{},
			Files: map[string]memberdata.OnlineFile{"receipt": {Name: "receipt.png", Size: int64(size), Type: "image/png", Key: base64.RawURLEncoding.EncodeToString(key), Count: len(pieces)}}, Up: time.Now().UnixMilli()})
	}
	file(key, len(picture))
	s.look()
	s.look()
	r, err := s.record(id, maya)
	s.is(err)
	if k, ok := r.FileIn("receipt"); !ok || !k.Waits() {
		t.Fatalf("it is not whole, and is here: %+v", r.Files)
	}
	lost = false
	s.is(changePeople(s.root, shopApp, func(p *peopleKept) error { clear(p.No); return nil })) // the next day
	s.look()
	s.look()
	r, err = s.record(id, maya)
	s.is(err)
	k, _ := r.FileIn("receipt")
	if k.Waits() || k.Name != "receipt.png" {
		t.Fatalf("all its pieces came, and it is not here: %+v", k)
	}
	if left, _ := os.ReadDir(piecesDir(s.root)); len(left) > 0 {
		t.Errorf("%d pieces lie about", len(left))
	}
	s.quiet("the file is here")

	// One that is not what it says is not kept, and nobody asks for it again.
	pieces = lockedPieces(t, shopApp, id, 0, bytes.Repeat([]byte{8}, 32), []byte("MZ and a program"))
	file(bytes.Repeat([]byte{8}, 32), 16)
	s.look()
	s.look()
	r, err = s.record(id, maya)
	s.is(err)
	if k, ok := r.FileIn("receipt"); ok && !k.Waits() {
		t.Errorf("a program is kept as a picture: %+v", k)
	}
	before := s.asked
	s.look()
	if s.asked != before+1 {
		t.Errorf("it is asked for again and again: %d questions", s.asked-before)
	}
}

// Totals go up for those who may not read what they are of, once.
func TestTotalsGoUpOnce(t *testing.T) {
	s := joined(t)
	for i := range 6 {
		who := id32(string(rune('a' + i)))
		s.joins(who, "Member "+string(rune('A'+i)))
		s.claims(id32(string(rune('1'+i))), who, map[string]string{"what": "Paint", "amount": "100"})
	}
	s.look()
	s.look()
	sums := slices.DeleteFunc(slices.Clone(s.box.Things), func(x letterbox.Thing) bool { return x.Kind != kindTotal })
	if len(sums) != 1 || sums[0].Shelf != "expenses" {
		t.Fatalf("the totals there: %+v", sums)
	}
	var v memberdata.OnlineTotal
	s.is(json.Unmarshal(sums[0].V, &v))
	if v.For != memberdata.OnlineVisitor || strings.Contains(string(sums[0].V), maya) {
		t.Errorf("%s", sums[0].V)
	}
	s.quiet("the total is there")
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Sets[0].Commit = "" }))
	s.look()
	if s.thing(sums[0].ID) != nil {
		t.Error("no page shows it, and it is there")
	}
}

// The commands work on the same, and say when it is so online.
func TestMemberCommandsOnline(t *testing.T) {
	s := joined(t)
	s.joins(maya, "Maya")
	s.claims(id32("1"), maya, map[string]string{"what": "Paint", "amount": "12"})
	s.look()
	// The keys where a command looks for them.
	at, err := gonePath(shopApp)
	s.is(err)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("LocalAppData", home)
	s.is(os.CopyFS(filepath.Join(home, "Quilzo"), os.DirFS(filepath.Dir(at))))
	keysIn(t, filepath.Join(home, "Quilzo"))
	run := func(args ...string) string {
		t.Helper()
		o, e, code := cliRun(t, s.root, "", args...)
		if code != 0 {
			t.Fatalf("%v: %s", args, e)
		}
		return o + e
	}
	if said := run("member", "list"); !strings.Contains(said, "signs in online") || strings.Contains(said, "0001") {
		t.Errorf("the list says %s", said)
	}
	if said := run("member", "show", maya); !strings.Contains(said, "signs in online") || strings.Contains(said, "0001") {
		t.Errorf("one says %s", said)
	}
	if said := run("member", "disable", maya); !strings.Contains(said, "next look") {
		t.Errorf("it does not say when: %s", said)
	}
	if g, err := loadGone(shopApp); err != nil || !slices.Equal(g.Blocked, []string{maya}) {
		t.Errorf("%+v %v", g, err)
	}
	s.look()
	var v member.Online
	if s.is(json.Unmarshal(s.thing(maya).V, &v)); !v.Off {
		t.Error("she signs in there")
	}
	s.is(changePeople(s.root, shopApp, func(p *peopleKept) error {
		p.Meanwhile[id32("1")] = meanwhile{Shelf: "expenses", By: "Maya", Mine: map[string]string{"amount": "15"}}
		return nil
	}))
	if said := run("memberdata", "show", "expenses", id32("1")); !strings.Contains(said, "Maya changed this meanwhile") || !strings.Contains(said, "15") {
		t.Errorf("what was written here: %s", said)
	}
	run("memberdata", "erase", "expenses", id32("1"), "--yes")
	s.look()
	if s.thing(id32("1")) != nil {
		t.Error("what was erased by a command is there")
	}
}

func TestAPieceOpensAsThePageLockedIt(t *testing.T) {
	unhex := func(t *testing.T, s string) []byte {
		t.Helper()
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// From vectors.json of the plan, which the browser made.
	key := unhex(t, "30572cbdcb8657d10f09bb27b6945cfbe1658e6cd5e0bcfb122cc74398cc894f")
	const id = "ffeeddccbbaa99887766554433221100"
	sealed := [][]byte{unhex(t, "95048d9e3adce918b52aad54c7212855e225bdb9291863fa2e0c05"), unhex(t, "d53fbb771bb67a072a7889fa57a01c18048c789ab1c7d940a60d8d33")}
	for i, want := range []string{"first piece", "and the last"} {
		if got, err := openPiece(shopApp, id, 0, i, 2, key, sealed[i]); err != nil || string(got) != want {
			t.Errorf("piece %d: %q %v", i, got, err)
		}
		for what, open := range map[string]func() ([]byte, error){
			"another place":  func() ([]byte, error) { return openPiece(shopApp, id, 0, 1-i, 2, key, sealed[i]) },
			"another file":   func() ([]byte, error) { return openPiece(shopApp, id, 1, i, 2, key, sealed[i]) },
			"another record": func() ([]byte, error) { return openPiece(shopApp, id32("1"), 0, i, 2, key, sealed[i]) },
			"another app":    func() ([]byte, error) { return openPiece(id32("1")[:24], id, 0, i, 2, key, sealed[i]) },
			"one fewer":      func() ([]byte, error) { return openPiece(shopApp, id, 0, i, 1, key, sealed[i]) },
		} {
			if _, err := open(); err == nil {
				t.Errorf("piece %d opened as one of %s", i, what)
			}
		}
	}
}

func TestAListThatIsNearlyFullSaysSo(t *testing.T) {
	p := &peopleKept{Agreed: map[string]letterbox.Shelf{"diary": {Title: "Diary", Most: 10}, "trips": {Title: "Trips", Most: 5}}, Things: map[string]sharedThing{}}
	adds := func(shelf string, n int) {
		for range n {
			p.Things[fmt.Sprint(len(p.Things))] = sharedThing{Kind: kindRecord, Shelf: shelf}
		}
	}
	adds("diary", 7)
	if said := p.fullList(); said != "" {
		t.Errorf("there is room, and it says %q", said)
	}
	adds("diary", 1)
	if said := p.fullList(); !strings.Contains(said, "Diary is nearly full") {
		t.Errorf("at four fifths it says %q", said)
	}
	adds("trips", 5)
	if said := p.fullList(); !strings.Contains(said, "Trips is full") {
		t.Errorf("of one that is full it says %q", said)
	}
}

// A thing that no Quilzo makes stays where it is, and keeps nothing else back.
func TestAnOddThingStaysThere(t *testing.T) {
	s := joined(t)
	s.there("x", kindMember, "", "", false, member.Online{Name: "Nobody"})
	s.there(id32("1"), kindRecord, "expenses", "../../x", false, memberdata.Online{Say: map[string]string{"what": "Paint"}})
	s.there(id32("2"), kindRecord, "expenses", maya, false, []string{"no record"})
	s.there(id32("3"), kindRecord, "board-news", maya, false, board.Online{Say: map[string]string{"page": "", "body": ""}})
	s.joins(maya, "Maya")
	s.look()
	if _, err := s.member(maya); err != nil {
		t.Errorf("one that is good did not come: %v", err)
	}
	if left := s.theirs(); len(left) != 5 {
		t.Errorf("something was taken away there: %+v", left)
	}
	s.quiet("odd things")
	for _, x := range s.theirs() {
		if _, known := s.people().Things[x.ID]; !known {
			t.Errorf("%s is there, and nothing here knows of it", x.ID)
		}
	}
	if _, err := os.Stat(filepath.Join(s.root, "x")); err == nil {
		t.Error("something was written outside of its place")
	}
}
