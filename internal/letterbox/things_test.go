// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestOrdersGoWithWhatBelongsToThem(t *testing.T) {
	a := Ask{Since: 3, Do: []Do{
		{Q: "00000000000000aa", A: "put", ID: "abc", Kind: "rec", Shelf: "diary", N: 7, Held: true, V: json.RawMessage(`{"say":{"a":"<b>"}}`)},
		{A: "answer", ID: strings.Repeat("ab", 16), Until: 9, Sealed: []byte("locked")},
	}, Want: []Piece{{ID: "x", F: 1, I: 20}}, Setup: true}
	before := a.Do[1].Q
	b, err := a.body()
	if err != nil {
		t.Fatal(err)
	}
	line, behind, _ := bytes.Cut(b, []byte("\n"))
	want := `{"v":2,"do":[{"q":"00000000000000aa","a":"put","id":"abc","kind":"rec","shelf":"diary","n":7,"held":true,"v":{"say":{"a":"<b>"}}},` +
		`{"q":"` + a.Do[1].Q + `","a":"answer","id":"` + strings.Repeat("ab", 16) + `","until":9,"len":6}],"want":["setup",["piece","x",1,20]],"since":3}`
	if string(line) != want || string(behind) != "locked" || before != "" || !reOrder.MatchString(a.Do[1].Q) {
		t.Errorf("asked as\n%s\nand %q, not\n%s", line, behind, want)
	}
	for name, a := range map[string]Ask{"an order for nothing": {Do: []Do{{}}}, "an order with a number of its own": {Do: []Do{{A: "put", Q: "x"}}},
		"seven pieces": {Want: make([]Piece, MostPieces+1)}} {
		if _, err := a.body(); err == nil {
			t.Errorf("%s goes", name)
		}
	}
}

func TestTheAnswersToOrdersAreRead(t *testing.T) {
	a := Ask{Do: []Do{{Q: "00000000000000aa", A: "put"}, {Q: "00000000000000bb", A: "hold"}}, Want: []Piece{{"x", 0, 0}, {"x", 0, 1}, {"x", 1, 0}}}
	read := func(more string, behind string) (*Got, error) {
		return readGot(strings.NewReader(`{"v":2,"now":1798761600000,"self":"`+answerSelf+`","last":90`+more+"}\n"+behind), a)
	}
	g, err := read(`,"did":[{"q":"00000000000000bb","no":"changed","now":{"n":5,"id":"b","kind":"rec","shelf":"diary","who":null,"at":4,"held":0,"v":{"say":{}}}},{"q":"00000000000000aa","n":9}],`+
		`"things":[{"n":8,"id":"m-1","kind":"member","shelf":null,"who":null,"at":4,"held":null,"v":{}},{"n":9,"id":"a","kind":"rec","shelf":"diary","who":"m-1","at":9,"held":1,"v":{"say":{"x":"y"}}}],`+
		`"bytes":[3,0,2],"erased":["m-2"]`, "abcde")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Did) != 2 || g.Did[0].No != "changed" || g.Did[0].Do.A != "hold" || g.Did[0].Now.N != 5 || g.Did[1].N != 9 || g.Did[1].Do.A != "put" {
		t.Errorf("what became of them is %+v", g.Did)
	}
	if len(g.Things) != 2 || g.Things[0].Held || !g.Things[1].Held || g.Things[1].Who != "m-1" || string(g.Things[1].V) != `{"say":{"x":"y"}}` || g.Erased[0] != "m-2" {
		t.Errorf("what the parts keep is %+v, and gone %v", g.Things, g.Erased)
	}
	if len(g.Pieces) != 3 || string(g.Pieces[0].Sealed) != "abc" || len(g.Pieces[1].Sealed) != 0 || string(g.Pieces[2].Sealed) != "de" || g.Pieces[2].Piece != a.Want[2] {
		t.Errorf("the pieces are %+v", g.Pieces)
	}
	if g, err := read("", ""); err != nil || len(g.Pieces) != 0 {
		t.Errorf("one that has no such part: %+v, %v", g, err)
	}

	thing := func(change string) string {
		return `,"things":[{"n":8,"id":"a","kind":"rec","held":0,"v":{}` + change + `}]`
	}
	for name, more := range map[string]string{
		"an answer to nothing": `,"did":[{"q":"00000000000000cc"}]`, "two answers to one": `,"did":[{"q":"00000000000000aa"},{"q":"00000000000000aa"}]`,
		"a number below nothing": `,"did":[{"q":"00000000000000aa","n":-1}]`, "no thing as it is now": `,"did":[{"q":"00000000000000aa","now":{}}]`,
		"a thing of no kind": thing(`,"kind":""`), "a name with a path": thing(`,"id":"../a"`), "no number": thing(`,"n":0`), "a number beyond the last": thing(`,"n":91`),
		"held or not": thing(`,"held":"maybe"`), "a very long one": thing(`,"v":"` + strings.Repeat("x", mostThing) + `"`),
		"two of one number": `,"things":[{"n":8,"id":"a","kind":"rec"},{"n":8,"id":"b","kind":"rec"}]`,
		"too few pieces":    `,"bytes":[1]`, "a piece too long": fmt.Sprintf(`,"bytes":[%d,0,0]`, PieceMost+1), "a piece of less than nothing": `,"bytes":[-1,0,0]`,
		"things that are none": `,"things":{}`, "something that is gone": `,"erased":["A B"]`,
	} {
		if g, err := read(more, ""); !errors.Is(err, errOdd) || g != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := read(`,"bytes":[3,0,2]`, "abcd"); !errors.Is(err, ErrCut) {
		t.Errorf("a piece that stops: %v", err)
	}
}

func TestOrdersGoInPartsAndKeepTheirTurn(t *testing.T) {
	var a Ask
	for i := range 130 {
		a.Do = append(a.Do, Do{A: "put", ID: fmt.Sprint(i)})
	}
	long := Do{A: "later", HTML: strings.Repeat("<p>", 60_000)}
	a.Do = append(a.Do, long, long, Do{A: "put", ID: "last"})
	a.Own = []Own{{Number: "20270102-aaaaaaaaaaaa", ID: strings.Repeat("0", 32), Service: "cut", Start: 1798866000, Minutes: 30, Until: 1798867800}}
	a.Text = &TextTell{Rev: 4, Drop: []int{7}}
	for i := range 250 {
		a.Text.Rows = append(a.Text.Rows, TextRow{I: i, Words: strings.Repeat("word ", 300)})
	}
	a.Offer = &Offer{Pages: []string{strings.Repeat("x", mostPageBytes-10)}}
	parts := a.parts()
	var do []Do
	var rows []TextRow
	for i, p := range parts {
		b, err := p.body()
		if err != nil || len(b) > mostAsked || len(p.Do) > MostDo {
			t.Errorf("part %d has %d bytes and %d orders: %v", i, len(b), len(p.Do), err)
		}
		if p.Text != nil {
			rows = append(rows, p.Text.Rows...)
			if (len(p.Text.Drop) > 0) != (i == 0) || p.Text.Rev != 4 {
				t.Errorf("part %d says %v, %d", i, p.Text.Drop, p.Text.Rev)
			}
		}
		if (p.Offer != nil) != (i == len(parts)-1) {
			t.Errorf("part %d of %d has the offer", i, len(parts))
		}
		for _, d := range p.Do {
			d.Q = ""
			do = append(do, d)
		}
	}
	if !reflect.DeepEqual(do, a.Do) || !reflect.DeepEqual(rows, a.Text.Rows) {
		t.Errorf("%d orders and %d rows go, of %d and %d", len(do), len(rows), len(a.Do), len(a.Text.Rows))
	}
}

// Nothing is put there that an offer has no use for.
func TestAnOfferSaysWhatItNeeds(t *testing.T) {
	var none *Offer
	plain := &Offer{Forms: map[string]FormOffer{"contact": {}, testForm: {}}, Services: map[string]ServiceOffer{"cut": {}}, Home: []Home{{}}, Share: 3, Views: 6000}
	if none.Needs() != (Needs{}) || plain.Needs() != (Needs{}) {
		t.Errorf("forms and bookings need %+v", plain.Needs())
	}
	for name, c := range map[string]struct {
		o    Offer
		want Needs
	}{
		"files":    {Offer{Forms: map[string]FormOffer{"contact": {Files: 2}}}, Needs{Parts: true}},
		"comments": {Offer{Forms: map[string]FormOffer{"-comment": {}}}, Needs{Parts: true}},
		"answers":  {Offer{Answers: true}, Needs{Parts: true}},
		"people":   {Offer{People: &PeopleOffer{}}, Needs{Parts: true}},
		"lists":    {Offer{Shelves: map[string]Shelf{"diary": {}}}, Needs{Parts: true}},
		"deposits": {Offer{Pay: &PayOffer{}}, Needs{Parts: true, Pay: true}},
		"rings":    {Offer{Bell: &BellOffer{}}, Needs{Parts: true, Push: true}},
		"a model":  {Offer{Ask: &AskOffer{}}, Needs{Parts: true, Model: true}},
		"a minute": {Offer{Later: true}, Needs{Parts: true}},
		"doors":    {Offer{Doors: true}, Needs{Parts: true}},
		"trials":   {Offer{Sides: []string{"hero"}}, Needs{Parts: true}},
		"news":     {Offer{Leave: "ab"}, Needs{Parts: true}},
	} {
		if got := c.o.Needs(); got != c.want {
			t.Errorf("%s needs %+v", name, got)
		}
	}
	// What is off is not said at all, and an offer stays as it always was.
	b, err := marshal((&Offer{}).whole())
	if want := `{"rev":0,"set":"","origins":[],"forms":{},"services":{},"pages":[],"codes":[],"views":0}`; err != nil || string(b) != want {
		t.Errorf("an offer is %s", b)
	}
	b, err = marshal((&Offer{People: &PeopleOffer{On: true, Join: "asked"}, Bell: &BellOffer{}}).whole())
	if err != nil || bytes.Contains(b, []byte("null")) {
		t.Errorf("there is nothing where a list is: %s", b)
	}
}

func TestLettersOfAPartAreLetters(t *testing.T) {
	l := Letter{ID: strings.Repeat("a", 32), At: answerNow, Len: 1024 + Over, Kind: KindForm}
	for name, ok := range map[string]bool{"-comment/0": true, "-test/0": true, "-someday/0": true, "contact/5f0c1b2a3d4e5f60": true, "contact/0": false, "-/0": false, "--x/0": false, "-A/0": false} {
		l.Name, l.Ver, _ = strings.Cut(name, "/")
		if l.sane() != ok {
			t.Errorf("%s: %v", name, !ok)
		}
	}
	if !IsPartForm("-news") || IsPartForm("-test") || IsPartForm("news") || !IsTestForm("-test") || IsTestForm("-news") {
		t.Error("the names are mixed up")
	}
}
