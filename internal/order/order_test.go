// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

// anOrder is one as it comes from the web app, the nth of a test.
func anOrder(n int, lines ...Line) Order {
	if lines == nil {
		lines = []Line{{ID: "cup", Name: "Blue cup", Count: 1, Price: 75000}}
	}
	id := strings.Repeat("0", 32)
	num := ""
	for i := n; num == ""; i += 9973 {
		if s := "4" + pad(i%1000000, 6); true {
			num = s + string(rune('0'+check(s)))
		}
	}
	o := Order{ID: id[:24] + pad(n, 8), Number: num, At: noon.Add(time.Duration(n) * time.Second), Lines: lines, Currency: "NPR", How: Collect, Pay: ByHand,
		Who: Who{Name: "Maya Tamang", Phone: "984 1234567"}}
	o.Sum, _ = Sum(o.Lines, o.Post)
	return o
}

func pad(n, size int) string {
	s := ""
	for ; size > 0; size-- {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// What every step does to an order in every state, written down a second time
// by hand. "-" is refused, "=" leaves the state as it is, and nothing else may
// happen. The rows are for an order that is collected, paid by nobody yet.
func TestTheTableOfStates(t *testing.T) {
	states := []State{New, Taken, Ready, Sent, Done, No, Cancelled, Over}
	want := map[Step]string{
		//        new       taken     ready     sent      done  no cancelled over
		Take:     "taken    =         -         -         -     -  -         -",
		MakeDone: "-        ready     =         -         -     -  -         -",
		Send:     "-        -         -         =         -     -  -         -",
		HandOver: "-        done      done      done      =     -  -         -",
		SayNo:    "no       no        no        no        -     =  -         -",
		Cancel:   "cancelled cancelled cancelled cancelled -    -  =         -",
		Lapse:    "-        -         -         -         -     -  -         =",
		GoBack:   "-        -         taken     taken     ready new -        -",
		MoneyIn:  "-        =         =         =         =     =  =         =",
		NoMoney:  "-        =         =         =         =     =  =         =",
		MoneyOut: "-        -         -         -         -     -  -         -",
	}
	if len(want) != len(table) {
		t.Errorf("the table has %d steps and this test knows %d", len(table), len(want))
	}
	for do, row := range want {
		for i, cell := range strings.Fields(row) {
			o := anOrder(1)
			o.State, o.Changed, o.Rev = states[i], noon, 7
			o.Was = map[State]State{Taken: New, Ready: Taken, Sent: Taken, Done: Ready, No: New, Cancelled: New, Over: New}[states[i]]
			got, err := o.After(do, Telling{}, noon.Add(time.Hour))
			switch {
			case cell == "-":
				if !errors.Is(err, ErrStep) || err.Error() == "" || got.Rev != 7 || got.State != states[i] {
					t.Errorf("%s from %s is not refused: %s %v", do, states[i], got.State, err)
				}
			case cell == "=":
				if err != nil || got.State != states[i] || got.Was != o.Was {
					t.Errorf("%s from %s: %s %v", do, states[i], got.State, err)
				}
			case err != nil || got.State != State(cell) || got.Rev <= 7:
				t.Errorf("%s from %s is %s, and not %s: %v", do, states[i], got.State, cell, err)
			}
			if o.Can(do, noon) != (err == nil && got.Rev != 7) {
				t.Errorf("the screen would offer %s from %s, or not, otherwise than it is", do, states[i])
			}
		}
	}
	if _, err := anOrder(1).After("sell", Telling{}, noon); !errors.Is(err, ErrStep) {
		t.Errorf("a step nobody knows: %v", err)
	}
}

// An order that is sent is not called ready to be collected, and the other way
// round.
func TestAStepIsForOneWayOfGettingIt(t *testing.T) {
	o := anOrder(1)
	o.State, o.How = Taken, Post
	if _, err := o.After(MakeDone, Telling{}, noon); err == nil {
		t.Error("what is sent is called ready to be collected")
	}
	o, err := o.After(Send, Telling{Parcel: " AB 12\u202e "}, noon)
	if err != nil || o.State != Sent || o.Parcel != "AB 12" || o.Left == nil {
		t.Errorf("%+v %v", o, err)
	}
	// A parcel that came back is on the shelf again, and was not sent.
	if o, err = o.After(GoBack, Telling{}, noon); err != nil || o.State != Taken || o.Left != nil {
		t.Errorf("%+v %v", o, err)
	}
}

func TestTheMoneyBesideTheState(t *testing.T) {
	o := anOrder(1)
	o.State, o.Rev = New, noon.UnixMilli()+5
	now := noon
	step := func(do Step, tell Telling) error {
		t.Helper()
		was := o.Rev
		after, err := o.After(do, tell, now)
		if err == nil && after.Rev != was+1 {
			t.Errorf("%s: %d after %d", do, after.Rev, was)
		}
		o = after
		return err
	}
	if err := step(Take, Telling{Day: "2027-01-05"}); err != nil || o.Day != "2027-01-05" {
		t.Fatal(o.Day, err)
	}
	if err := step(HandOver, Telling{Paid: true}); err != nil || o.Paid == nil || o.State != Done || o.Left == nil {
		t.Fatalf("%+v %v", o, err)
	}
	// Paid with the same press, and so taken back with it.
	if err := step(GoBack, Telling{}); err != nil || o.State != Taken || o.Paid != nil || o.Left != nil {
		t.Fatalf("%+v %v", o, err)
	}
	if err := step(MoneyIn, Telling{}); err != nil || o.Paid == nil {
		t.Fatal(o.Paid, err)
	}
	if err := step(NoMoney, Telling{}); err != nil || o.Paid != nil {
		t.Fatal(o.Paid, err)
	}
	// Money that came before stays when the handing over was a mistake.
	now = now.Add(-time.Hour)
	if err := step(MoneyIn, Telling{}); err != nil || o.Paid == nil {
		t.Fatal(o.Paid, err)
	}
	now = noon
	if err := step(HandOver, Telling{}); err != nil || o.State != Done {
		t.Fatalf("%+v %v", o, err)
	}
	if err := step(GoBack, Telling{}); err != nil || o.State != Taken || o.Paid == nil {
		t.Fatalf("%+v %v", o, err)
	}
	if err := step(SayNo, Telling{Why: "It is sold out"}); err != nil || o.Why != "It is sold out" {
		t.Fatalf("%+v %v", o, err)
	}
	if err := step(MoneyOut, Telling{}); err != nil || o.Returned == nil {
		t.Fatalf("%+v %v", o, err)
	}
	if err := step(NoMoney, Telling{}); err == nil {
		t.Error("money that was given back never came")
	}
	if _, err := o.After(GoBack, Telling{}, noon.Add(BackWithin+time.Hour)); err == nil {
		t.Error("a step is taken back after more than 30 days")
	}
	if _, err := anOrder(2).After(Take, Telling{Day: "tomorrow"}, noon); err == nil {
		t.Error("tomorrow is a day")
	}
}

// Nobody need write it down: after 7 days it is over wherever it is read.
func TestAnOrderNobodyAnswersIsOver(t *testing.T) {
	o := anOrder(0)
	o.State, o.Rev = New, o.At.UnixMilli()
	if got := o.As(noon.Add(AnswerWithin - time.Second)); got.State != New {
		t.Errorf("a second before it is %s", got.State)
	}
	got := o.As(noon.Add(AnswerWithin))
	if got.State != Over || !got.Changed.Equal(noon.Add(AnswerWithin)) || got.Rev <= o.Rev {
		t.Errorf("%+v", got)
	}
	if _, err := o.After(Take, Telling{}, noon.Add(AnswerWithin)); err == nil {
		t.Error("an order that is over is taken")
	}
	if _, err := o.After(Lapse, Telling{}, noon); err == nil {
		t.Error("it is over before its time")
	}
	o.State = Taken
	if got := o.As(noon.AddDate(5, 0, 0)); got.State != Taken {
		t.Error("an order the shop said yes to ran out")
	}
}

func TestWhatIsNotAnOrderIsRefusedWhole(t *testing.T) {
	good := anOrder(1)
	good.Who = Who{Name: "  Maya\u202e\x00 Tamang ", Phone: "984\n1234567", Email: "not an address", To: "Patan\r\nLalitpur", Note: strings.Repeat("é", 600)}
	got, err := good.Clean()
	if err != nil {
		t.Fatal(err)
	}
	if got.Who.Name != "Maya Tamang" || got.Who.Phone != "984 1234567" || got.Who.Email != "" || got.Who.To != "Patan\nLalitpur" || len([]rune(got.Who.Note)) != 500 {
		t.Errorf("%+v", got.Who)
	}
	for what, change := range map[string]func(*Order){
		"no id":               func(o *Order) { o.ID = "../../etc/passwd" },
		"an id in capitals":   func(o *Order) { o.ID = strings.Repeat("A", 32) },
		"a wrong number":      func(o *Order) { o.Number = "33182046" },
		"no time":             func(o *Order) { o.At = time.Time{} },
		"no currency":         func(o *Order) { o.Currency = "RUPEES" },
		"another way":         func(o *Order) { o.How = "drone" },
		"another payment":     func(o *Order) { o.Pay = "card" },
		"no thing":            func(o *Order) { o.Lines = nil },
		"21 things":           func(o *Order) { o.Lines = make([]Line, 21) },
		"a thing twice":       func(o *Order) { o.Lines = append(o.Lines, o.Lines[0]); o.Sum *= 2 },
		"a thing unnamed":     func(o *Order) { o.Lines = []Line{{ID: "cup", Count: 1, Price: 1, Name: "\u200b"}}; o.Sum = 1 },
		"none of it":          func(o *Order) { o.Lines = []Line{{ID: "cup", Name: "Cup", Price: 1}}; o.Sum = 0 },
		"less than none":      func(o *Order) { o.Lines = []Line{{ID: "cup", Name: "Cup", Count: -1, Price: 1}}; o.Sum = -1 },
		"no price":            func(o *Order) { o.Lines = []Line{{ID: "cup", Name: "Cup", Count: 1}}; o.Sum = 0 },
		"another sum":         func(o *Order) { o.Sum-- },
		"a sum without end":   func(o *Order) { o.Lines[0].Price = math.MaxInt64 },
		"sending, collected":  func(o *Order) { o.Post = 100; o.Sum += 100 },
		"nobody":              func(o *Order) { o.Who.Name = " \u202e " },
		"words of its own":    func(o *Order) { o.Words = "<script>" },
		"a thing with a path": func(o *Order) { o.Lines[0].ID = "a/b" },
		"81 letters":          func(o *Order) { o.Lines[0].ID = strings.Repeat("a", 81) },
	} {
		o := anOrder(1)
		change(&o)
		if _, err := o.Clean(); err == nil {
			t.Errorf("%s: it is taken", what)
		}
	}
}

// A thing is ordered by the end of its address, however long that is, and by the
// name people gave it in their own letters. It can be counted by the same.
func TestAThingWithALongAddressOrANameInOtherLetters(t *testing.T) {
	b, _ := clock(t, t.TempDir())
	for i, l := range []Line{{ID: strings.Repeat("a-", 39) + "aa", Name: strings.Repeat("Long cup ", 20)}, {ID: "thing-2", Name: "चकलेट केक, १ केजी"}, {ID: "7", Name: "7"}} {
		l.Count, l.Price = 2, 100
		got := add(t, b, anOrder(i, l))
		if got.Lines[0].ID != l.ID || got.Lines[0].Name != strings.TrimSpace(l.Name) {
			t.Errorf("%+v", got.Lines[0])
		}
		if err := b.Count(l.ID, 1); err != nil {
			t.Error(err)
		}
		if _, err := b.Change(got.ID, Take, Telling{}); err == nil {
			t.Errorf("%s: two are promised and one is there", l.ID)
		}
	}
}

// Cents three times over are what they are, and nothing is lost before the
// largest number JavaScript can count.
func TestTheSumOfAnOrder(t *testing.T) {
	for _, c := range []struct {
		lines []Line
		post  int64
		want  int64
		ok    bool
	}{
		{[]Line{{Count: 3, Price: 1999}}, 0, 5997, true},
		{[]Line{{Count: 3, Price: 1999}, {Count: 7, Price: 1}}, 15000, 21004, true},
		{[]Line{{Count: 999, Price: 9016215515517}}, 0, 9007199300001483, false},
		{[]Line{{Count: 1, Price: mostSum - 1}}, 0, mostSum - 1, true},
		{[]Line{{Count: 1, Price: mostSum - 1}}, 1, 0, false},
		{[]Line{{Count: 1, Price: mostSum}}, 0, 0, false},
		{[]Line{{Count: 1, Price: 5}}, -1, 0, false},
		{nil, mostSum - 1, mostSum - 1, true},
	} {
		got, err := Sum(c.lines, c.post)
		if (err == nil) != c.ok || c.ok && got != c.want {
			t.Errorf("%+v and %d: %d %v", c.lines, c.post, got, err)
		}
	}
}
