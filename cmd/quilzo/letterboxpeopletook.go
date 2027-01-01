// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// What came of the people and their lists, and how it is kept here.

// Took makes what is here what it is there. What was changed here meanwhile and
// did not go up gives way, and is kept beside it.
func (peoplePart) Took(root string, in tookIn) error {
	app, err := onlineApp(root)
	if app == "" || err != nil {
		return err
	}
	p, err := loadPeople(root, app)
	if err != nil {
		return err
	}
	g, err := loadGone(app)
	if err != nil {
		return err
	}
	settled := p.settled(g)
	quiet := len(in.Things)+len(in.Letters)+len(in.Books) == 0
	if quiet && (settled || p.Anew) && len(in.Pieces) == 0 {
		return nil
	}
	if !p.On && len(p.Things) == 0 && !slices.ContainsFunc(in.Things, func(x letterbox.Thing) bool { return ours(x.Kind) }) {
		return nil // it never had any
	}
	st, err := loadBox(root, app)
	if err != nil {
		return err
	}
	t := &peopleTaker{root: root, app: app, since: in.Ask.Since}
	if err := changePeople(root, app, func(p *peopleKept) error {
		if t.h, err = openPeople(root); err != nil {
			return err
		}
		t.p, t.g = p, g
		if err := t.take(in.Things, !settled); err != nil {
			return err
		}
		if err := t.pieces(in.Pieces); err != nil {
			return err
		}
		if quiet && !settled && !p.Anew {
			if err := t.settle(st); err != nil {
				return err
			}
			settled = len(p.Again) == 0
		}
		if settled && st.Self != "" {
			p.Self = st.Self
		}
		return t.done(settled)
	}); err != nil {
		return err
	}
	for _, tell := range t.tell {
		tell()
	}
	return nil
}

// peopleTaker keeps things that came, under the lock of peopleKept.
type peopleTaker struct {
	root, app string
	h         *peopleHere
	p         *peopleKept
	g         *goneKept
	// since is up to where everything had come before.
	since int64

	people []member.Member
	recs   map[string][]memberdata.Record
	erased []string
	// beside is what was written here and gives way to what came.
	beside map[string]meanwhile
	// worked is that something was kept or went, and tell what the jobs of the
	// web app hear once it is.
	worked bool
	tell   []func()
}

// take keeps them: first who and what went, then accounts, and then what is
// theirs. look is that a thing nobody knows of may be here all the same.
func (t *peopleTaker) take(list []letterbox.Thing, look bool) error {
	t.recs = map[string][]memberdata.Record{}
	there, went := map[string]bool{}, []string{}
	for _, x := range list {
		if !x.Gone {
			there[x.ID] = true
		}
	}
	for _, x := range list {
		if x.Gone && !there[x.ID] {
			went = append(went, x.ID)
		}
	}
	if err := t.gone(went, look); err != nil {
		return err
	}
	for _, kind := range []string{kindMember, kindRecord, kindTotal} {
		for _, x := range list {
			if x.Gone || x.Kind != kind {
				continue
			}
			if err := t.thing(x); err != nil {
				return err
			}
		}
		if err := t.keep(); err != nil {
			return err
		}
	}
	return nil
}

// keep writes those that were read. What gives way to them is written down
// before it does, for the power may go between the two.
func (t *peopleTaker) keep() error {
	if len(t.beside) > 0 {
		if err := boxStep("beside"); err != nil {
			return err
		}
		was, err := loadPeople(t.root, t.app)
		if err != nil {
			return err
		}
		maps.Copy(was.Meanwhile, t.beside)
		if err := saveJSON(peoplePath(t.root), was); err != nil {
			return err
		}
		t.beside = nil
	}
	if err := boxStep("people"); err != nil {
		return err
	}
	if err := t.h.members.Mirror(t.people, nil); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(t.recs)) {
		c, _ := t.h.set.Get(name)
		if err := t.h.recs.Mirror(c, t.recs[name], nil); err != nil {
			return err
		}
	}
	t.people, t.recs = nil, map[string][]memberdata.Record{}
	return nil
}

// thing reads one, and puts it with those to be kept.
func (t *peopleTaker) thing(x letterbox.Thing) error {
	was, known := t.p.Things[x.ID]
	now := sharedThing{Kind: x.Kind, Shelf: x.Shelf, Who: x.Who, At: x.At, Mark: was.Mark}
	t.worked = true
	delete(t.p.Again, x.ID)
	delete(t.p.No, x.ID)
	defer func() { t.p.Things[x.ID] = now }()
	if x.Kind == kindTotal || t.g.erased(x.ID, x.Who) {
		return nil // one that was erased here goes there too, with the next question
	}
	var err error
	switch b, onBoard := strings.CutPrefix(x.Shelf, letterbox.BoardName("")); {
	case x.Kind == kindMember:
		now.Mark, err = t.member(x, was)
	case onBoard:
		now.Mark, err = t.post(b, x, was)
	default:
		now.Mark, err = t.record(x, was, known)
	}
	if errors.Is(err, errOddThing) {
		now.Odd, err = true, nil
	}
	return err
}

// errOddThing is one that no web app here can have. It stays where it is, and
// is not missed here.
var errOddThing = errors.New("this is none of ours")

func (t *peopleTaker) member(x letterbox.Thing, was sharedThing) (string, error) {
	var v member.Online
	if json.Unmarshal(x.V, &v) != nil || !isID(x.ID) {
		return "", errOddThing
	}
	m := member.FromOnline(x.ID, x.At, v)
	mark := m.OnlineMark()
	here, err := t.h.members.Get(x.ID)
	switch {
	case err == nil && was.Mark != "" && here.OnlineMark() != was.Mark:
		// Roles and who is blocked are said here alone. A name may be their own.
		m.Roles, m.Disabled = here.Roles, here.Disabled
	case err != nil && isDisk(err):
		return "", err
	}
	if slices.Contains(t.g.Blocked, x.ID) {
		m.Disabled = true
	}
	if delete(t.p.Alone, x.ID); v.Alone {
		t.p.Alone[x.ID] = true
	}
	t.people = append(t.people, m)
	return mark, nil
}

func (t *peopleTaker) record(x letterbox.Thing, was sharedThing, known bool) (string, error) {
	c, ok := t.h.set.Get(x.Shelf)
	if !ok {
		return "", nil // the list is no longer, and this one goes too
	}
	var v memberdata.Online
	if json.Unmarshal(x.V, &v) != nil {
		return "", errOddThing
	}
	r, err := c.FromOnline(x.ID, x.Who, x.At, x.Held, v)
	if err != nil {
		return "", errOddThing
	}
	mark := r.OnlineMark()
	here, err := t.h.recs.Mine(c.Name, x.Who, x.ID)
	if err != nil && isDisk(err) {
		return "", err
	}
	if err == nil && here.OnlineMark() == mark {
		t.recs[c.Name] = append(t.recs[c.Name], r)
		return mark, nil // it is what this computer sent
	}
	if mine := differs(c, here, r); err == nil && was.Mark != "" && here.OnlineMark() != was.Mark && len(mine) > 0 {
		if t.beside == nil {
			t.beside = map[string]meanwhile{}
		}
		t.beside[x.ID] = meanwhile{Shelf: c.Name, By: t.lastBy(r, v), At: time.Now().UTC(), Mine: mine}
		t.p.Meanwhile[x.ID] = t.beside[x.ID]
	}
	delete(t.p.Hidden, x.ID)
	t.recs[c.Name] = append(t.recs[c.Name], r)
	if t.since > 0 && (!known || was.Mark != mark) {
		what := event.MemberRecordChanged
		if !known && x.At > t.since {
			what = event.MemberRecordAdded
		}
		t.tell = append(t.tell, func() { tellOfMembersRecord(t.root, what, c.Name, x.ID, nil) })
	}
	return mark, nil
}

// differs is what was written here in the fields that say something else there.
func differs(c *memberdata.Collection, here, there memberdata.Record) map[string]string {
	out := map[string]string{}
	for _, f := range c.Fields {
		if says := here.Values[f.Name]; says != there.Values[f.Name] {
			out[f.Name] = says
		}
	}
	return out
}

// lastBy is what whoever changed it last is called, as far as that is known.
func (t *peopleTaker) lastBy(r memberdata.Record, v memberdata.Online) string {
	who := memberdata.ByMember(r.Owner)
	if n := len(v.Log); n > 0 {
		if who = v.Log[n-1].By; v.Log[n-1].Name != "" {
			return v.Log[n-1].Name
		}
	}
	if id, ok := strings.CutPrefix(who, memberdata.Member+":"); ok {
		if m, err := t.h.members.Get(id); err == nil {
			return m.Name
		}
	}
	return ""
}

func (t *peopleTaker) post(name string, x letterbox.Thing, was sharedThing) (string, error) {
	if _, ok := t.h.boards.Get(name); !ok {
		return "", nil
	}
	var v board.Online
	if json.Unmarshal(x.V, &v) != nil {
		return "", errOddThing
	}
	p := board.FromOnline(name, x.ID, x.Who, x.At, x.Held, v)
	mark := p.OnlineMark()
	if mark != was.Mark {
		delete(t.p.Hidden, x.ID) // it says something else now, and waits again
	}
	if _, err := t.h.posts.Bring(p); err != nil {
		if isDisk(err) {
			return "", err
		}
		return "", errOddThing
	}
	return mark, nil
}

// isID is the number of an account.
func isID(s string) bool { return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == "" }

// isDisk is whether the disk is at fault, and not what was to be kept: then it
// is brought once more.
func isDisk(err error) bool {
	return errors.As(err, new(*fs.PathError)) && !errors.Is(err, fs.ErrNotExist) || errors.As(err, new(*os.LinkError)) ||
		errors.As(err, new(*os.SyscallError)) || errors.As(err, new(syscall.Errno))
}

// gone takes away here what was erased there. Letters are among the numbers,
// and are none of ours.
func (t *peopleTaker) gone(ids []string, look bool) error {
	var here map[string]sharedThing
	for _, kind := range []string{kindRecord, kindMember} {
		for _, id := range ids {
			x, known := t.p.Things[id]
			if !known && look {
				if here == nil {
					all, _, err := t.h.things()
					if err != nil {
						return err
					}
					here = make(map[string]sharedThing, len(all))
					for _, x := range all {
						here[x.ID] = x.sharedThing
					}
				}
				x, known = here[id]
			}
			if !known || x.Kind != kind && (x.Kind != kindTotal || kind != kindRecord) {
				continue
			}
			if err := t.away(id, x); err != nil {
				return err
			}
			if t.p.forget(id); x.Kind != kindTotal {
				t.erased = append(t.erased, id)
			}
		}
	}
	return nil
}

// away removes one thing from here.
func (t *peopleTaker) away(id string, x sharedThing) error {
	t.worked = true
	switch storeOf(x) {
	case "members":
		if _, err := t.h.members.Get(id); errors.Is(err, member.ErrNotFound) {
			return nil
		}
		return removeMember(t.root, t.h.members, id, func(id string) error {
			return recordE(t.root, audit.Record{Action: "member.removed", Resource: "/account", Outcome: audit.Success,
				Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: map[string]string{"member": id, "why": "erased online"}})
		})
	case "boards":
		if err := t.h.posts.Remove(id, ""); !errors.Is(err, board.ErrNotFound) {
			return err
		}
	case "memberdata":
		_, err := t.h.recs.Erase([]memberdata.Record{{ID: id, Collection: x.Shelf, Owner: x.Who}})
		return err
	}
	return nil
}

// forget lets go of all that is kept of a thing that is gone there.
func (p *peopleKept) forget(id string) {
	delete(p.Things, id)
	delete(p.Again, id)
	delete(p.Alone, id)
	delete(p.Hidden, id)
	delete(p.Meanwhile, id)
	delete(p.No, id)
}

// settle ends a catching up, once an answer brought nothing more. What was
// there and did not come again was erased there, and what was erased here since
// this copy was made goes too. Who was blocked is blocked.
func (t *peopleTaker) settle(st *boxState) error {
	if len(t.p.Again) > 0 {
		switch {
		case st.Self == "":
			return nil // this answer is the first of this letterbox
		case t.p.Self != "" && t.p.Self != st.Self:
			// It is another one, and has none of it. Nothing was erased.
			t.p.Lost, t.p.Again = len(t.p.Again), map[string]bool{}
			return nil
		}
		for _, id := range slices.Sorted(maps.Keys(t.p.Again)) {
			if err := t.away(id, t.p.Things[id]); err != nil {
				return err
			}
			t.p.forget(id)
		}
	}
	return t.h.applyGone(t.g, t.away)
}

// applyGone erases here who and what was erased before, and blocks who was
// blocked: an old copy does not know of it.
func (h *peopleHere) applyGone(g *goneKept, away func(id string, x sharedThing) error) error {
	all, _, err := h.things()
	if err != nil {
		return err
	}
	blocked := map[string]bool{}
	for _, id := range g.Blocked {
		blocked[id] = true
	}
	erased := map[string]bool{"": false}
	for _, id := range g.Erased {
		erased[id] = true
	}
	for _, x := range all {
		switch {
		case erased[x.ID] || erased[x.Who]:
			err = away(x.ID, x.sharedThing)
		case blocked[x.ID]:
			err = h.members.SetDisabled(x.ID, true)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// done writes a new word for this look, here and beside the keys: there first,
// so that one without the other is only taken for a copy.
func (t *peopleTaker) done(settled bool) error {
	t.p.Codes = slices.DeleteFunc(t.p.Codes, func(c onlineCode) bool { return !c.Until.After(time.Now()) })
	word := ""
	if settled && (t.worked || t.p.Look != t.g.Look) {
		word = newLookWord()
	}
	if word == "" && len(t.erased) == 0 {
		return nil
	}
	if err := changeGone(t.app, func(g *goneKept) bool {
		if g.erase(t.erased...); word != "" {
			g.Look = word
		}
		return true
	}); err != nil {
		return err
	}
	if word != "" {
		t.p.Look, t.p.Came = word, time.Now().UTC()
	}
	return nil
}

// Did keeps what somebody else had changed first, and remembers what was not
// taken and why.
func (peoplePart) Did(root string, st *boxState, did []letterbox.Did) error {
	g, err := loadGone(st.App)
	if err != nil {
		return err
	}
	t := &peopleTaker{root: root, app: st.App, g: g, since: st.Since}
	err = changePeople(root, st.App, func(p *peopleKept) error {
		t.p = p
		var newer []letterbox.Thing
		for _, d := range did {
			if d.No == "changed" && d.Now != nil && ours(d.Now.Kind) {
				newer = append(newer, *d.Now)
				st.Things[d.Now.ID] = boxThing{Kind: d.Now.Kind, N: d.Now.N, Mark: st.Things[d.Now.ID].Mark}
				continue
			}
			p.did(d, st.Offer.Rev)
		}
		if len(newer) == 0 {
			return nil
		}
		if t.h, err = openPeople(root); err != nil {
			return err
		}
		return t.take(newer, false)
	})
	if err != nil {
		return err
	}
	for _, tell := range t.tell {
		tell()
	}
	return nil
}

// sentMark is the mark of what an order said, as it would be here.
func sentMark(d *letterbox.Do) string {
	kind := d.Kind
	if d.A == "member" {
		kind = kindMember
	}
	var (
		m member.Online
		x board.Online
		r memberdata.Online
	)
	switch b, onBoard := strings.CutPrefix(d.Shelf, letterbox.BoardName("")); {
	case kind == kindTotal:
		return sayMark(d.V)
	case kind == kindMember && json.Unmarshal(d.V, &m) == nil:
		return member.FromOnline(d.ID, d.At, m).OnlineMark()
	case onBoard && json.Unmarshal(d.V, &x) == nil:
		return board.FromOnline(b, d.ID, d.Who, d.At, d.Held, x).OnlineMark()
	case kind == kindRecord && json.Unmarshal(d.V, &r) == nil:
		rec, err := (&memberdata.Collection{Name: d.Shelf}).FromOnline(d.ID, d.Who, d.At, d.Held, r)
		if err == nil {
			return rec.OnlineMark()
		}
	}
	return ""
}

// did writes down what became of one order, to a letterbox that had been told
// offer.
func (p *peopleKept) did(d letterbox.Did, offer int64) {
	id := d.Do.ID
	switch d.Do.A {
	case "erase":
		id = d.Do.Who
	case "code", "again":
		id = d.Do.Hash
	}
	if d.No != "" {
		p.No[id] = notTaken{Mark: sentMark(d.Do), Why: d.No, At: time.Now().UTC(), Offer: offer}
		return
	}
	delete(p.No, id)
	at := slices.IndexFunc(p.Codes, func(c onlineCode) bool { return c.Hash == d.Do.Hash })
	switch d.Do.A {
	case "code":
		switch {
		case d.Do.Until <= 1 && at >= 0:
			p.Codes = slices.Delete(p.Codes, at, at+1)
		case d.Do.Until > 1 && at < 0:
			p.Codes = append(p.Codes, onlineCode{Hash: d.Do.Hash, Kind: codeInvite, Until: time.UnixMilli(d.Do.Until).UTC(), Sent: true})
		}
	case "again":
		// It ends every other code of that account.
		p.Codes = slices.DeleteFunc(p.Codes, func(c onlineCode) bool {
			return c.Kind == codeAgain && c.Who == d.Do.Who && c.Hash != d.Do.Hash
		})
		if at = slices.IndexFunc(p.Codes, func(c onlineCode) bool { return c.Hash == d.Do.Hash }); at >= 0 {
			p.Codes[at].Sent = true
		}
		p.Alone[d.Do.Who] = true
	case "hold":
		if h, ok := p.Hidden[id]; ok {
			h.Sent = true
			p.Hidden[id] = h
		}
	case "put", "member":
		x, known := p.Things[id]
		if !known {
			x = sharedThing{Kind: d.Do.Kind, Shelf: d.Do.Shelf, Who: d.Do.Who, At: d.Do.At}
		}
		x.Mark = sentMark(d.Do)
		p.Things[id] = x
	}
}
