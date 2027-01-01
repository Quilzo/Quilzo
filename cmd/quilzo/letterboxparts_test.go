// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// notes is a part of this test's own: short notes that are here and go up, and
// what strangers sent for it. Its kind is its name.
type notes struct {
	kind string
	// here are the notes of this computer, and gave and came what it was asked
	// and told.
	here  map[string]string
	offer func(k *pagesKept, o *letterbox.Offer)
	ready func(root, app string) error
	asks  func(a *letterbox.Ask)
	came  []tookIn
	did   []letterbox.Did
}

func (n *notes) Offer(_ string, k *pagesKept, o *letterbox.Offer) error {
	if n.offer != nil {
		n.offer(k, o)
	}
	return nil
}

func (n *notes) Up(_ string, st *boxState, _ time.Time, most int) (do []letterbox.Do, err error) {
	for _, id := range slices.Sorted(maps.Keys(n.here)) {
		if is := st.Things[id]; is.Mark != n.here[id] && len(do) < most {
			v, _ := json.Marshal(n.here[id])
			do = append(do, letterbox.Do{A: "put", ID: id, Kind: n.kind, N: is.N, V: v})
		}
	}
	return do, nil
}

func (n *notes) Took(_ string, in tookIn) error {
	n.came = append(n.came, in)
	return nil
}

func (n *notes) Did(_ string, st *boxState, did []letterbox.Did) error {
	n.did = append(n.did, did...)
	for _, d := range did {
		if d.No == "" {
			is := st.Things[d.Do.ID]
			is.Mark, is.Kind = n.here[d.Do.ID], n.kind
			st.Things[d.Do.ID] = is
		}
	}
	return nil
}

func (n *notes) Screen(_ string, o *admin.OnlineParts) {
	o.Write.Switches = append(o.Write.Switches, admin.Switch{Key: n.kind, Label: n.kind})
}

func (n *notes) Letters() []string { return []string{"-" + n.kind} }

func (n *notes) Asks(_ string, _ *boxState, _ time.Time, a *letterbox.Ask) error {
	if n.asks != nil {
		n.asks(a)
	}
	return nil
}

func (n *notes) Ready(_ context.Context, root string, k *pagesKept) error {
	if n.ready != nil {
		return n.ready(root, k.App)
	}
	return nil
}

// withParts has the program have these parts and no others.
func withParts(t *testing.T, list ...onlinePart) {
	t.Helper()
	was := onlineParts
	onlineParts = list
	t.Cleanup(func() { onlineParts = was })
}

// keepsNotes is how the pretended letterbox does what the orders say.
func keepsNotes(b *pretend.Box) {
	b.Order = func(d letterbox.Do) letterbox.Did {
		at := slices.IndexFunc(b.Things, func(x letterbox.Thing) bool { return x.ID == d.ID })
		switch {
		case d.A != "put":
			return letterbox.Did{No: "gone"}
		case at >= 0 && b.Things[at].N != d.N:
			now := b.Things[at]
			return letterbox.Did{No: "changed", Now: &now}
		case at >= 0:
			b.Things = slices.Delete(b.Things, at, at+1)
		}
		x := letterbox.Thing{N: b.Next(), ID: d.ID, Kind: d.Kind, At: time.Now().UnixMilli(), V: d.V}
		b.Things = append(b.Things, x)
		return letterbox.Did{N: x.N}
	}
}

// Each part gives its orders and hears of its own, what is there is known
// here, and nothing goes up twice.
func TestThePartsGiveOrdersAndHearOfTheirOwn(t *testing.T) {
	s := openBoxShop(t)
	red, blue := &notes{kind: "red", here: map[string]string{"r1": "one", "r2": "two"}}, &notes{kind: "blue", here: map[string]string{"b1": "one"}}
	withParts(t, red, blue)
	keepsNotes(s.box)
	s.look()
	if len(red.did)+len(s.box.Things) != 0 {
		t.Fatal("a letterbox without the parts was given an order")
	}
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts = true }))
	s.look()
	if len(red.did) != 2 || len(blue.did) != 1 || blue.did[0].Do == nil || blue.did[0].Do.ID != "b1" || len(s.box.Things) != 3 {
		t.Fatalf("red heard %+v, blue %+v, and there is %+v", red.did, blue.did, s.box.Things)
	}
	st := s.state()
	for _, x := range s.box.Things {
		if is := st.Things[x.ID]; is.N != x.N || is.Kind != x.Kind || is.Mark == "" {
			t.Errorf("%s is known as %+v, and there it is %+v", x.ID, is, x)
		}
	}
	s.look()
	if len(red.did) != 2 || len(blue.did) != 1 {
		t.Error("the same went up twice")
	}
	// What a part keeps there comes here, also to the parts it is not from.
	var things []string
	for _, in := range red.came {
		for _, x := range in.Things {
			things = append(things, x.ID)
		}
	}
	if slices.Sort(things); !slices.Equal(slices.Compact(things), []string{"b1", "r1", "r2"}) {
		t.Errorf("what came is %v", things)
	}

	// Somebody changed it there meanwhile: the order is refused with what is
	// there now.
	s.box.Things[0].N, s.box.Things[0].V = s.box.Next(), json.RawMessage(`"theirs"`)
	id := s.box.Things[0].ID
	part := map[bool]*notes{true: red, false: blue}[id != "b1"]
	part.here[id], part.did = "mine", nil
	s.look()
	if len(part.did) == 0 || part.did[0].No != "changed" || part.did[0].Now == nil || string(part.did[0].Now.V) != `"theirs"` {
		t.Errorf("it is told %+v", part.did)
	}

	// Another letterbox in its place has none of it, and that is known.
	s.box.Self, s.box.Things = strings.Repeat("5", len(s.box.Self)), nil
	red.here, blue.here = nil, nil
	s.look()
	if st := s.state(); st.Lost != 3 || len(st.Things) != 0 {
		t.Errorf("%d were lost, and %d are still known", st.Lost, len(st.Things))
	}
}

// Many orders go up in several questions, and none is left behind.
func TestManyOrdersGoUpInOneLook(t *testing.T) {
	s := openBoxShop(t)
	red := &notes{kind: "red", here: map[string]string{}}
	for i := range 2*letterbox.MostDo + 7 {
		red.here[fmt.Sprintf("n%03d", i)] = "x"
	}
	withParts(t, red)
	keepsNotes(s.box)
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts = true }))
	s.look()
	if len(s.box.Things) != len(red.here) || len(red.did) != len(red.here) {
		t.Errorf("%d of %d are there, and it heard of %d", len(s.box.Things), len(red.here), len(red.did))
	}
}

// A letter for a part comes to it opened and is no message of a form. One that
// no part here takes is kept as it came, for a newer Quilzo.
func TestALetterForAPartComesToIt(t *testing.T) {
	s := openBoxShop(t)
	red := &notes{kind: "red", offer: func(_ *pagesKept, o *letterbox.Offer) {
		o.Forms["-red"] = letterbox.FormOffer{Ver: []string{"0"}, Max: 4096}
		o.Forms["-gold"] = letterbox.FormOffer{Ver: []string{"0"}, Max: 4096}
	}}
	withParts(t, red)
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts = true }))
	s.look()
	_, said := s.who.Write("-red", "0", map[string]string{"text": "Good bread"})
	gold, other := s.who.Write("-gold", "0", nil)
	s.writes("a message")
	if !said.OK || !other.OK {
		t.Fatalf("%+v, %+v", said, other)
	}
	got := s.look()
	if got.Messages != 1 || len(s.messages()) != 1 {
		t.Errorf("%+v, and %d messages are here", got, len(s.messages()))
	}
	var names []string
	for _, in := range red.came {
		for _, l := range in.Letters {
			names = append(names, l.Name)
			if l.Name == "-red" && !bytes.Contains(l.Plain, []byte("Good bread")) {
				t.Errorf("it came as %s", l.Plain)
			}
		}
	}
	if slices.Sort(names); !slices.Equal(names, []string{"-red", "contact"}) {
		t.Errorf("the part was given %v", names)
	}
	if _, err := os.Stat(filepath.Join(unreadableDir(s.root), gold+".bin")); err != nil {
		t.Error("a letter that no part takes is gone")
	}
}

// A piece of a file that is wanted comes, and the next is asked for at once.
func TestPiecesOfAFileCome(t *testing.T) {
	s := openBoxShop(t)
	id, next := strings.Repeat("ab", 16), 0
	red := &notes{kind: "red"}
	red.asks = func(a *letterbox.Ask) {
		for _, in := range red.came {
			next += len(in.Pieces)
		}
		red.came = nil
		if next < 3 {
			a.Want = append(a.Want, letterbox.Piece{ID: id, F: 0, I: next})
		}
	}
	s.box.Piece = func(p letterbox.Piece) []byte { return bytes.Repeat([]byte{byte(p.I)}, 100+p.I) }
	withParts(t, red)
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts = true }))
	s.look()
	if next != 3 {
		t.Errorf("%d pieces came in one look", next)
	}
}

// The letterbox is given its parts when one is switched on, and no sooner; and
// it hears of a switch only once it has what belongs to it.
func TestTheLetterboxGetsItsPartsWhenOneIsSwitchedOn(t *testing.T) {
	on := false
	red := &notes{kind: "red", offer: func(_ *pagesKept, o *letterbox.Offer) { o.Doors = on }}
	withParts(t, red)
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	modules := func() (main string, all []string) {
		it := d.sky.Scripts["my-shop-letterbox"]
		p := it.Programs[len(it.Programs)-1]
		var meta struct {
			Main string `json:"main_module"`
		}
		d.is(json.Unmarshal(p.Metadata, &meta))
		return meta.Main, slices.Sorted(maps.Keys(p.Modules))
	}
	if main, all := modules(); main != "box.js" || !slices.Equal(all, []string{"box.js", "sign.js", "times.js"}) || d.kept().boxLeft() {
		t.Errorf("without a switch it has %s of %v", main, all)
	}
	on = true
	_, err := fetchLetters(d.Context(), d.root)
	d.is(err)
	box := d.sky.Box("my-shop-letterbox")
	if box.Offer.Doors || !d.kept().boxLeft() {
		t.Fatalf("it is told of doors it has not got: %v, and nobody brings them: %v", box.Offer.Doors, !d.kept().boxLeft())
	}
	d.is(d.o.mendBox(d.by))
	if run := d.ends(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	main, all := modules()
	if box = d.sky.Box("my-shop-letterbox"); main != "parts.js" || !slices.Contains(all, "doors.js") || !box.Offer.Doors || d.kept().boxLeft() {
		t.Errorf("switched on it has %s of %v, is told of them: %v", main, all, box.Offer.Doors)
	}
	// What they keep has to be fetched and swept, so they stay.
	on = false
	_, err = fetchLetters(d.Context(), d.root)
	d.is(err)
	if d.sky.Box("my-shop-letterbox").Offer.Doors || d.kept().boxLeft() || !d.kept().Box.With.Parts {
		t.Errorf("switched off again it is %+v", d.kept().Box)
	}
	d.works("after that")
}

// A secret that another company does not give holds neither the pages up nor the
// rest of the letterbox, and it comes with a later look.
func TestAPartThatIsNotReadyHoldsNothingUp(t *testing.T) {
	var fails error = errors.New("the payment company does not answer. Try again in a few minutes")
	red := &notes{kind: "red", offer: func(_ *pagesKept, o *letterbox.Offer) {
		o.Pay = &letterbox.PayOffer{Services: map[string]letterbox.PayToHold{}}
	}}
	red.ready = func(root, app string) error {
		if fails != nil {
			return fails
		}
		return changeBoxKeys(root, app, func(k *letterbox.Keys) error { k.Pay = "whsec_made_for_the_test"; return nil })
	}
	withParts(t, red)
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" || !strings.Contains(run.Note, "payment company does not answer") {
		t.Fatalf("%+v", run)
	}
	d.works("without the secret")
	if box := d.sky.Box("my-shop-letterbox"); box.Offer.Pay != nil || !d.kept().boxLeft() {
		t.Errorf("it is told to take money it cannot check: %+v", box.Offer.Pay)
	}
	fails = nil
	d.is(d.o.mendBox(d.by))
	if run := d.ends(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	it := d.sky.Scripts["my-shop-letterbox"]
	if !bytes.Contains(it.Programs[len(it.Programs)-1].Metadata, []byte("whsec_made_for_the_test")) || d.sky.Box("my-shop-letterbox").Offer.Pay == nil || d.kept().boxLeft() {
		t.Error("the secret did not go there once it was made")
	}
	if b, err := os.ReadFile(pagesPath(d.root)); err != nil || bytes.Contains(b, []byte("whsec")) {
		t.Errorf("the secret stands in what is kept of the pages: %v", err)
	}
}

// Each address of the pages has its own of the letterbox.
func TestTheLetterboxKnowsWhichPageIsWhose(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	if got := s.box.Offer.Home; len(got) != 1 || got[0].Page != s.who.Origin || got[0].Box != s.who.At {
		t.Errorf("it is told %+v", got)
	}
}

// With an address of their own the pages are at two, and each speaks with its
// own of the letterbox.
func TestPagesAtTwoAddresses(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	before, k := d.page("/contact/index.html"), d.kept()
	d.is(changePages(d.root, nil, func(k *pagesKept) {
		k.Box.Own = ownAddress{Page: "https://salon.example", Box: "https://my-shop-letterbox.salon.example"}
	}))
	if run := d.puts(); run.Problem != "" {
		t.Fatalf("%+v", run)
	}
	page, site := d.page("/contact/index.html"), strings.TrimSuffix(k.Site, "/")
	if strings.Contains(before, `"homes"`) || !strings.Contains(page, fmt.Sprintf(`"homes":{"https://salon.example":"https://my-shop-letterbox.salon.example","%s":"%s"}`, site, k.Box.At)) {
		t.Error("the pages are not told which letterbox answers where")
	}
	if !strings.Contains(page, `<link rel="canonical" href="https://salon.example/contact">`) {
		t.Error("the pages do not call the person's own address theirs")
	}
	o := d.sky.Box("my-shop-letterbox").Offer
	if !slices.Equal(o.Origins, []string{site, "https://salon.example"}) || len(o.Home) != 2 || o.Home[1] != (letterbox.Home{Page: "https://salon.example", Box: "https://my-shop-letterbox.salon.example"}) {
		t.Errorf("the letterbox is told %v and %v", o.Origins, o.Home)
	}
	d.works("at the address of Cloudflare")
}

// With no part switched on the real ones ask for nothing and change nothing.
func TestThePartsThereAreAskForNothing(t *testing.T) {
	s := openBoxShop(t)
	s.is(changePages(s.root, nil, func(k *pagesKept) { k.Box.With.Parts = true }))
	s.look()
	o := s.box.Offer
	if o.Needs() != (letterbox.Needs{}) {
		t.Errorf("with everything off the letterbox needs %+v", o.Needs())
	}
}
