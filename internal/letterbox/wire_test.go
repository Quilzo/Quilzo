// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

// An answer as the letterbox writes it: a form, a booking, and one made here,
// a booking that was cancelled, and counts.
const (
	answerNow  = 1798761600000
	answerSelf = "abcdefabcdefabcdefabcdefabcdefab"
)

func row(k string, v any) func(map[string]any) { return func(m map[string]any) { m[k] = v } }

func answerParts() (top map[string]any, letters, books []map[string]any, sealed []byte) {
	const n = answerNow - 5000
	hash := CodeHash("the-code")
	letters = []map[string]any{
		{"n": n, "id": "ffeeddccbbaa99887766554433221100", "kind": "form", "name": "contact", "ver": "5f0c1b2a3d4e5f60", "key": 1,
			"start": nil, "code": nil, "number": nil, "at": n, "len": 2710},
		{"n": n + 1, "id": "0f1e2d3c4b5a69788796a5b4c3d2e1f0", "kind": "book", "name": "cut", "ver": "", "key": 1,
			"start": 1798859700, "code": hash, "number": "20270102-0123456789ab", "at": n + 1, "len": 3734},
		{"n": n + 2, "id": "00112233445566778899aabbccddeeff", "kind": "own", "name": "", "ver": "", "key": 2,
			"start": 1798866000, "code": "", "number": "20270102-aaaaaaaaaaaa", "at": n + 2, "len": 2710},
	}
	books = []map[string]any{
		{"number": "20270102-0123456789ab", "id": "0f1e2d3c4b5a69788796a5b4c3d2e1f0", "n": n + 1, "service": "cut", "start": 1798859700,
			"minutes": 45, "until": 1798863300, "code": hash, "blocked": 0, "own": 0, "by": nil, "gone": nil},
		{"number": "20270102-aaaaaaaaaaaa", "id": "00112233445566778899aabbccddeeff", "n": n + 2, "service": "", "start": 1798866000,
			"minutes": 60, "until": 1798869600, "code": "", "blocked": 1, "own": 1, "by": nil, "gone": nil},
		{"number": "20270103-bbbbbbbbbbbb", "id": "22222222222222222222222222222222", "n": n + 3, "service": "cut", "start": 1798946100,
			"minutes": 45, "until": 1798949700, "code": hash, "blocked": 0, "own": 0, "by": "visitor", "gone": n + 3},
	}
	top = map[string]any{"v": 1, "now": answerNow, "self": answerSelf, "born": n - 9000, "size": 81920, "last": n + 4, "more": false,
		"old": []string{}, "swept": 0, "late": 0, "offer": 1, "hours": 2, "setup": "",
		"erased": []string{"11111111111111111111111111111111", "20270105-cccccccccccc"},
		"seen": []any{map[string]any{"day": "2026-12-31", "what": "page", "name": "/", "c": 7},
			map[string]any{"day": "2026-12-31", "what": "from", "name": "", "c": 3}}}
	return top, letters, books, bytes.Repeat([]byte{7}, 2710+3734+2710)
}

func answer(top map[string]any, letters, books any, sealed []byte) []byte {
	top["letters"], top["books"] = letters, books
	line, err := json.Marshal(top)
	if err != nil {
		panic(err)
	}
	return append(append(line, '\n'), sealed...)
}

func anAnswer() []byte { return answer(answerParts()) }

const answerSince = answerNow - 5001

func TestAnAnswerIsRead(t *testing.T) {
	// However the line cuts it up.
	for name, r := range map[string]io.Reader{"whole": bytes.NewReader(anAnswer()), "in crumbs": iotest.OneByteReader(bytes.NewReader(anAnswer()))} {
		g, err := readGot(r, answerSince)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(g.Letters) != 3 || len(g.Books) != 3 || len(g.Erased) != 2 || len(g.Seen) != 2 || g.Self != answerSelf || g.Last != answerNow-4996 {
			t.Fatalf("%s: read as %+v", name, g)
		}
		for i, n := range []int{2710, 3734, 2710} {
			if l := g.Letters[i]; len(l.Sealed) != n || cap(l.Sealed) != n {
				t.Errorf("%s: letter %d is %d long, with room for %d", name, i, len(l.Sealed), cap(l.Sealed))
			}
		}
		if g.Letters[1].Number != g.Books[0].Number || g.Letters[2].Key != 2 || g.Books[2].By != "visitor" || g.Books[2].Gone != answerNow-4997 || g.Books[1].Blocked != 1 {
			t.Errorf("%s: read as %+v", name, g)
		}
	}
}

// Nothing in an answer is taken as it stands. Each of these is one thing that
// no letterbox writes.
func TestAnAnswerNoLetterboxGivesIsRefused(t *testing.T) {
	type change = func(map[string]any)
	for where, all := range map[string][]change{
		"top": {row("v", 0), row("now", 0), row("now", "x"), row("now", 9e18), row("self", "me"), row("self", nil), row("born", -1), row("size", -1),
			row("last", -1), row("last", answerNow-4999), row("last", 9e17), row("last", answerNow+2*24*60*60*1000), row("old", []string{"own"}), row("swept", -1), row("late", -1), row("offer", -1),
			row("hours", -1), row("setup", strings.Repeat("x", mostSetup+1)), row("erased", []string{"1"}), row("erased", []int{1}), row("erased", "x"),
			row("seen", "x"), row("seen", []int{1}), row("more", "yes"), row("erased", strings.Split(strings.Repeat("20270105-cccccccccccc ", mostErased+1), " ")[:mostErased+1])},
		"form": {row("n", 0), row("n", -5), row("n", answerSince), row("n", answerNow), row("n", 1.5), row("id", "x"), row("id", strings.Repeat("A", 32)),
			row("id", "0f1e2d3c4b5a69788796a5b4c3d2e1f0"), row("kind", "letter"), row("kind", nil), row("name", "../x"), row("name", ""), row("name", "a\nb"), row("name", "-test"),
			row("ver", "0"), row("ver", ""), row("start", 1798859700), row("code", CodeHash("x")), row("number", "20270102-0123456789ab"), row("at", 5), row("at", nil),
			row("len", 0), row("len", -2710), row("len", 2711), row("len", 1<<40), row("len", 3734), row("len", nil)},
		"book": {row("name", "Cut"), row("name", ""), row("name", "color"), row("ver", "5f0c1b2a3d4e5f60"), row("start", 0), row("start", 1798859701), row("start", 1798946100), row("start", nil),
			row("code", ""), row("code", "x"), row("number", "x"), row("number", nil), row("number", "20270103-0123456789ab"), row("kind", "form"),
			row("n", answerNow-5000), row("number", "20270102-aaaaaaaaaaaa")},
		"own": {row("code", CodeHash("x")), row("ver", "x"), row("name", "A"), row("number", nil), row("n", answerNow-4999)},
		"line": {row("number", "x"), row("number", nil), row("number", "20270104-0123456789ab"), row("number", "20270102-aaaaaaaaaaaa"), row("id", "x"),
			row("id", "33333333333333333333333333333333"), row("n", 0), row("n", 9e17), row("service", "Cut"), row("service", ""), row("service", "color"),
			row("start", 0), row("start", 1798859760), row("minutes", 0), row("minutes", -45), row("minutes", 1<<40), row("until", 1798859700), row("until", 1798863300000),
			row("code", ""), row("code", "x"), row("blocked", 2), row("blocked", "no"), row("own", -1), row("by", "me"), row("gone", 1), row("gone", -1)},
	} {
		for i, change := range all {
			top, letters, books, sealed := answerParts()
			change(map[string]map[string]any{"top": top, "form": letters[0], "book": letters[1], "own": letters[2], "line": books[0]}[where])
			b := answer(top, letters, books, sealed)
			if g, err := readGot(bytes.NewReader(b), answerSince); err == nil || g != nil || !errors.Is(err, errOdd) && !errors.Is(err, ErrCut) {
				t.Errorf("%s, change %d was read: %v\n%s", where, i, err, b[:bytes.IndexByte(b, '\n')])
			}
		}
	}
	good := anAnswer()
	line, sealed, _ := bytes.Cut(good, []byte("\n"))
	top, letters, books, _ := answerParts()
	for name, b := range map[string][]byte{
		"more after the last letter": append(bytes.Clone(good), 0),
		"a list":                     []byte("[]\n"),
		"nothing at all":             []byte("null\n"),
		"two in one line":            append(append(append(bytes.Clone(line), line...), '\n'), sealed...),
		"the same letter twice":      answer(top, append(letters, letters[2]), books, append(bytes.Clone(sealed), sealed[:2710]...)),
		"the same booking twice":     answer(top, letters, append(books, books[0]), sealed),
		"a page for people":          []byte("<!DOCTYPE html>\n<html>"),
		"more, and no step further":  answer(map[string]any{"v": 1, "now": answerNow, "self": answerSelf, "last": answerSince, "more": true}, nil, nil, nil),
	} {
		if g, err := readGot(bytes.NewReader(b), answerSince); !errors.Is(err, errOdd) || g != nil {
			t.Errorf("%s was read: %v", name, err)
		}
	}
}

// An answer that ends early is another thing than one that is wrong: asked
// again for less, it comes.
func TestAnAnswerThatStopsEarlySaysSo(t *testing.T) {
	good := anAnswer()
	for i := 0; i < len(good); i += 1 + i/20 {
		for _, r := range []io.Reader{bytes.NewReader(good[:i]), io.MultiReader(bytes.NewReader(good[:i]), iotest.ErrReader(errors.New("connection reset")))} {
			if g, err := readGot(r, answerSince); !errors.Is(err, ErrCut) || g != nil {
				t.Fatalf("%d bytes of %d: %v", i, len(good), err)
			}
		}
	}
}

// A booking that was changed after what this answer tells comes with its letter
// all the same.
func TestABookingMayBeNewerThanTheAnswer(t *testing.T) {
	top, letters, books, sealed := answerParts()
	books[0]["n"], books[0]["gone"], books[0]["by"] = answerNow, answerNow, "visitor"
	g, err := readGot(bytes.NewReader(answer(top, letters, books, sealed)), answerSince)
	if err != nil || g.Books[0].N != answerNow || g.Last != answerNow-4996 {
		t.Errorf("read as %+v: %v", g, err)
	}
}

// A number that this letterbox never had is one of the letterbox before it, or
// its clock went back. It answers from the beginning then, and were that
// refused, nothing would come until the clock is past it.
func TestALetterboxThatBeginsAgainIsRead(t *testing.T) {
	later := int64(answerNow + 60_000)
	g, err := readGot(bytes.NewReader(anAnswer()), later)
	if err != nil || len(g.Letters) != 3 || g.Last >= later {
		t.Errorf("read as %+v: %v", g, err)
	}
	// Its letters are still held to each other.
	top, letters, books, sealed := answerParts()
	letters[1]["n"] = letters[0]["n"]
	if g, err := readGot(bytes.NewReader(answer(top, letters, books, sealed)), later); !errors.Is(err, errOdd) {
		t.Errorf("two with one number: %+v, %v", g, err)
	}
}

// What a stranger wrote never keeps the rest from coming.
func TestAStrangerCannotStopTheLetters(t *testing.T) {
	top, letters, books, sealed := answerParts()
	letters[0]["key"] = -1
	letters[1]["key"] = "<script>"
	letters[2]["key"] = 1e99
	top["seen"] = []any{
		map[string]any{"day": "2026-12-31", "what": "from", "name": "<script>", "c": 1}, map[string]any{"day": "2026-12-31", "what": "page", "name": "a\nb", "c": 1},
		map[string]any{"day": "yesterday", "what": "page", "name": "/", "c": 1}, map[string]any{"day": "2026-12-31", "what": "who", "name": "x", "c": 1},
		map[string]any{"day": "2026-12-31", "what": "page", "name": "/", "c": -4}, map[string]any{"day": "2026-12-31", "what": "code", "name": "door", "c": 2},
	}
	g, err := readGot(bytes.NewReader(answer(top, letters, books, sealed)), answerSince)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Letters) != 3 || g.Letters[0].Key != 0 || g.Letters[1].Key != 0 || g.Letters[2].Key != 0 {
		t.Errorf("the letters are %+v", g.Letters)
	}
	if want := []Seen{{Day: "2026-12-31", What: "code", Name: "door", C: 2}}; !reflect.DeepEqual(g.Seen, want) {
		t.Errorf("the counts are %+v", g.Seen)
	}
}

// Lies about how much there is take no room.
func TestAnAnswerThatLiesTakesLittleMemory(t *testing.T) {
	top, letters, _, _ := answerParts()
	long := map[string]io.Reader{
		"a line without an end":         endless("x"),
		"spaces without an end":         endless(" "),
		"millions of nothings":          io.MultiReader(strings.NewReader(`{"v":1,"now":1798761600000,"self":"`+answerSelf+`","letters":[{}`), io.LimitReader(endless(",{}"), 7<<20), strings.NewReader("]}\n")),
		"millions of names":             io.MultiReader(strings.NewReader(`{"v":1,"now":1798761600000,"self":"`+answerSelf+`","old":[""`), io.LimitReader(endless(`,""`), 7<<20+1), strings.NewReader("]}\n")),
		"letters beyond what goes":      bytes.NewReader(answer(top, biggest(letters[0], 900), nil, nil)),
		"many nothings that are erased": io.MultiReader(strings.NewReader(`{"v":1,"now":1798761600000,"self":"`+answerSelf+`","erased":[""`), io.LimitReader(endless(`,""`), 7<<20+1), strings.NewReader("]}\n")),
	}
	for name, r := range long {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if g, err := readGot(r, 0); err == nil || g != nil {
			t.Errorf("%s was read", name)
		}
		runtime.ReadMemStats(&after)
		if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 64 {
			t.Errorf("%s took %d MB", name, used)
		}
	}
}

// biggest are letters of the largest size there is.
func biggest(one map[string]any, n int) (out []map[string]any) {
	for i := range n {
		l := map[string]any{}
		for k, v := range one {
			l[k] = v
		}
		l["n"], l["id"], l["len"] = answerNow-10000+i, fmt.Sprintf("%032x", i), 65536+Over
		out = append(out, l)
	}
	return out
}

type endless string

func (e endless) Read(b []byte) (int, error) {
	n := 0
	for n+len(e) <= len(b) {
		n += copy(b[n:], e)
	}
	return max(n, copy(b, e)), nil
}

func TestBrokenAnswersAreRefused(t *testing.T) {
	good := anAnswer()
	line := bytes.IndexByte(good, '\n')
	r := rand.New(rand.NewPCG(3, 4))
	for range many(t, 100_000) {
		// Most of what can go wrong is in the line.
		b := append(broken(r, good[:line+1]), good[line+1:]...)
		if r.IntN(8) == 0 {
			b = broken(r, good)
		}
		g, err := readGot(bytes.NewReader(b), answerSince)
		checkGot(t, g, err, answerSince)
	}
}

// checkGot says what is true of every answer, whatever was sent.
func checkGot(t *testing.T, g *Got, err error, since int64) {
	t.Helper()
	if err != nil {
		if g != nil || !errors.Is(err, errOdd) && !errors.Is(err, ErrCut) {
			t.Fatalf("refused with %v, and %+v", err, g)
		}
		return
	}
	if g.Last < since {
		since = 0 // it began again
	}
	last, whole := since, 0
	for _, l := range g.Letters {
		if l.N <= last || l.N > g.Last || l.Len != len(l.Sealed) || !isSealedLen(l.Len) || !l.sane() {
			t.Fatalf("a letter that is none: %+v", l)
		}
		last, whole = l.N, whole+l.Len
	}
	if whole > mostSent && len(g.Letters) > 1 {
		t.Fatalf("%d bytes of letters", whole)
	}
	for _, b := range g.Books {
		if !b.sane() {
			t.Fatalf("a booking that is none: %+v", b)
		}
	}
	for _, s := range g.Seen {
		if !s.sane() {
			t.Fatalf("a count that is none: %+v", s)
		}
	}
	if g.More && g.Last <= since {
		t.Fatal("more without a step further")
	}
}

func FuzzReadGot(f *testing.F) {
	f.Add(anAnswer(), int64(answerSince))
	f.Add([]byte(`{"v":1,"now":1798761600000,"self":"`+answerSelf+`"}`+"\n"), int64(0))
	f.Add([]byte(`{"letters":[{"len":1e9}],"books":null}`+"\n"), int64(-1))
	f.Add([]byte("error code: 1027"), int64(0))
	f.Fuzz(func(t *testing.T, b []byte, since int64) {
		g, err := readGot(bytes.NewReader(b), since)
		checkGot(t, g, err, since)
	})
}

// What is asked goes whole, and nothing goes that the letterbox would not
// understand.
func TestAQuestionIsWrittenAsAgreed(t *testing.T) {
	sealed := make([]byte, 2710)
	copy(sealed, "QZL\x01\x01\x00\x00\x00\x07")
	a := Ask{
		Offer: &Offer{Rev: 5, Forms: map[string]FormOffer{"contact": {Max: 1024}}}, Hours: &Hours{Rev: 6, AtOnce: 1, Days: []HoursDay{
			{Date: "2027-01-02", Words: "Saturday 2 January", Clock: []ClockPiece{{Unix: 1798848000, Long: 1440, Use: true}}}}},
		Own:   []Own{{Number: "20270102-aaaaaaaaaaaa", ID: "00112233445566778899aabbccddeeff", Start: 1798866000, Minutes: 60, Until: 1798869600, Blocked: true, Key: 99, Len: 5, Sealed: sealed}},
		Erase: []string{"11111111111111111111111111111111"}, Setup: true, Since: 12, Max: 4096, SeenFrom: "2026-12-30", SeenBefore: "2026-12-29",
	}
	b, err := a.body()
	if err != nil {
		t.Fatal(err)
	}
	line, after, _ := bytes.Cut(b, []byte("\n"))
	if !bytes.Equal(after, sealed) {
		t.Errorf("%d bytes go with it", len(after))
	}
	n := keyOf(sealed)
	want := `{"v":1,"offer":{"rev":5,"set":"","origins":[],"forms":{"contact":{"ver":[],"max":1024}},"services":{},"pages":[],"codes":[],"views":0},` +
		`"hours":{"rev":6,"zone":"","notice":0,"ahead":0,"atonce":1,"paused":false,"closed":[],"feed":"","setup":"","days":[["2027-01-02","Saturday 2 January",[],[[1798848000,0,1440,1]]]]},` +
		`"own":[{"number":"20270102-aaaaaaaaaaaa","id":"00112233445566778899aabbccddeeff","service":"","start":1798866000,"minutes":60,"until":1798869600,"blocked":true,"gone":false,"key":` + fmt.Sprint(n) + `,"len":2710}],` +
		`"erase":["11111111111111111111111111111111"],"shut":false,"want":["setup"],"since":12,"max":4096,"seenfrom":"2026-12-30","seenbefore":"2026-12-29"}`
	if string(line) != want {
		t.Errorf("asked as\n%s\nnot\n%s", line, want)
	}
	if a.Own[0].Len != 5 || a.Offer.Origins != nil {
		t.Error("asking changed what was asked with")
	}
	if b, err := (Ask{}).body(); err != nil || string(b) != `{"v":1,"since":0}`+"\n" {
		t.Errorf("nothing is asked as %s: %v", b, err)
	}
	if b, err := (Ask{Shut: true}).body(); err != nil || string(b) != `{"v":1,"shut":true,"since":0}`+"\n" {
		t.Errorf("closing is asked as %s: %v", b, err)
	}

	own := a.Own[0]
	for name, change := range map[string]func(*Own){
		"another day": func(o *Own) { o.Number = "20270103-aaaaaaaaaaaa" }, "no number": func(o *Own) { o.Number = "" }, "no mark": func(o *Own) { o.ID = "" },
		"no length": func(o *Own) { o.Minutes = 0 }, "ends before": func(o *Own) { o.Until = o.Start }, "no service": func(o *Own) { o.Blocked = false },
		"not locked": func(o *Own) { o.Sealed = []byte("Maya Sharma") },
	} {
		o := own
		change(&o)
		if _, err := (Ask{Own: []Own{o}}).body(); err == nil {
			t.Errorf("a booking with %s goes online", name)
		}
	}
	if _, err := (Ask{Erase: []string{"all"}}).body(); err == nil {
		t.Error("anything can be erased")
	}
	if _, err := (Ask{Hours: &Hours{Setup: strings.Repeat("x", mostAsked)}}).body(); err == nil {
		t.Error("more goes than is taken")
	}
	// Pages are left out rather than everything refused.
	pages := make([]string, 10_000)
	for i := range pages {
		pages[i] = fmt.Sprintf("/a-page-with-a-long-address/%d", i)
	}
	if b, err := (Ask{Offer: &Offer{Pages: pages}}).body(); err != nil || len(b) < 150_000 || len(b) > mostPageBytes+1000 {
		t.Errorf("the pages take %d bytes: %v", len(b), err)
	}
}

func TestMuchIsAskedInParts(t *testing.T) {
	var a Ask
	for i := range 1300 {
		a.Erase = append(a.Erase, fmt.Sprintf("%032x", i))
	}
	for i := range 450 {
		o := Own{Number: fmt.Sprintf("20270102-%012x", i), ID: fmt.Sprintf("%032x", i), Service: "cut", Start: 1798866000, Minutes: 30, Until: 1798867800}
		if i < 60 {
			o.Sealed = make([]byte, 8192+Over)
		}
		a.Own = append(a.Own, o)
	}
	a.Since, a.SeenFrom = 9, "2026-12-30"
	parts := a.parts()
	var own []Own
	var erase []string
	for i, p := range parts {
		b, err := p.body()
		if err != nil || len(b) > mostAsked || len(p.Own) > mostOwn || len(p.Erase) > mostErase {
			t.Errorf("part %d has %d bytes, %d bookings, %d to erase: %v", i, len(b), len(p.Own), len(p.Erase), err)
		}
		if last := i == len(parts)-1; p.Since != 9 || (p.SeenFrom != "") != last {
			t.Errorf("part %d of %d asks for what comes", i, len(parts))
		}
		own, erase = append(own, p.Own...), append(erase, p.Erase...)
	}
	if !reflect.DeepEqual(own, a.Own) || !reflect.DeepEqual(erase, a.Erase) || len(parts) < 4 {
		t.Errorf("%d parts hold %d bookings and %d to erase", len(parts), len(own), len(erase))
	}
	if got := (Ask{Since: 1}).parts(); len(got) != 1 {
		t.Errorf("a small question goes in %d", len(got))
	}
}
