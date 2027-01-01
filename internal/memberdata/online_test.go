// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

// everything is a list with a field of every kind, and a history.
func everything() Collection {
	asked := []string{"line", "para", "email", "number", "day", "choice", "box", "photo", "other", "where"}
	return Collection{Name: "everything", Title: "Everything", Notice: "Others see the line.", Purpose: "to try it", Basis: "contract",
		UntilErased: true, Signed: true, History: true,
		Fields: []form.Field{{Name: "line", Label: "Line", Kind: form.Line}, {Name: "para", Label: "Para", Kind: form.Para}, {Name: "email", Label: "Email", Kind: form.Email},
			{Name: "number", Label: "Number", Kind: form.Number}, {Name: "day", Label: "Day", Kind: form.Date}, {Name: "choice", Label: "Choice", Kind: form.Choice, Choices: []string{"red", "नीला"}},
			{Name: "box", Label: "Box", Kind: form.Agree}, {Name: "photo", Label: "Photo", Kind: form.File, Accept: []string{"image"}},
			{Name: "other", Label: "Other", Kind: form.Record, In: "tasks"}, {Name: "where", Label: "Where", Kind: form.Line, By: ByPlace},
			{Name: "twice", Label: "Twice", Kind: form.Formula, Formula: "number * 2"}},
		Rules: []Rule{{Who: Owner, May: Read, Fields: append(slices.Clone(asked), "twice")}, {Who: Owner, May: Create, Fields: asked}, {Who: Owner, May: Change, Fields: asked}, {Who: Owner, May: Delete},
			{Who: Member, May: Read, Fields: []string{"line", "choice"}}, {Who: Member, May: Change, Fields: []string{"choice"}}}}
}

func nameOf(by string) string {
	return map[string]string{ByMember(ana): "Ana", ByMember(bob): "Bob"}[by]
}

// there is a record as the letterbox would give it back: over the wire, as
// words.
func there(t *testing.T, c *Collection, r Record) Online {
	t.Helper()
	b, err := json.Marshal(c.Online(r, nameOf))
	if err != nil {
		t.Fatal(err)
	}
	var v Online
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func asMirror(t *testing.T, c *Collection, r Record, v Online) Record {
	t.Helper()
	out, err := c.FromOnline(r.ID, r.Owner, r.Created.UnixMilli(), r.Held, v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEveryKindOfFieldGoesUpAndComesBackTheSame(t *testing.T) {
	c, st := everything(), opened(t)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	says := map[string]string{"line": "السعر \u200f12\u200e kg", "para": "one\n\ttwo — नमस्ते", "email": "maya@example.com", "number": "0.30", "day": "2027-03-28",
		"choice": "नीला", "box": "yes", "other": strings.Repeat("c", 32), "where": "27.71720, 85.32400"}
	r := Record{ID: strings.Repeat("d", 32), Collection: c.Name, Owner: ana, Values: says, Created: time.UnixMilli(1806000000123).UTC(), Updated: time.UnixMilli(1806000009456).UTC(),
		Held: true, Open: map[string][]string{Member: {"line", "choice"}}, Brought: strings.Repeat("e", 32),
		Files: []Kept{{FileRef: form.FileRef{Field: "photo", Name: "a b.jpg", Size: 7}, Online: &OnlineFile{F: 2, Name: "a b.jpg", Size: 7, Type: "image/jpeg", Key: "k", Count: 1}}},
		Log:   []Step{{At: time.UnixMilli(1806000005000).UTC(), By: "staff:dana", Said: []Said{{Field: "line", Was: "x"}}, Closed: true}, {At: time.UnixMilli(1806000009456).UTC(), By: ByMember(ana), Said: []Said{{Field: "line", Now: "y"}}}}}
	r.Values["photo"] = "a b.jpg"
	r.Values["twice"] = "7" // what is worked out goes nowhere
	v := there(t, &c, r)
	if v.By != "Ana" || v.Log[0].By != "staff" || v.Log[0].Name != "" || v.Log[1].Name != "Ana" || v.Say["twice"] != "" || v.Up != r.Updated.UnixMilli() {
		t.Errorf("there it is %+v", v)
	}
	back := asMirror(t, &c, r, v)
	delete(r.Values, "twice")
	r.Log[0].By = "staff" // who of them is known only here
	if !reflect.DeepEqual(back, r) {
		t.Errorf("it came back as\n%+v\nand was\n%+v", back, r)
	}
	if err := st.Mirror(&c, []Record{back}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(c.Name, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OnlineMark() != r.OnlineMark() || !reflect.DeepEqual(there(t, &c, got), v) {
		t.Errorf("on the disk it is %+v", got)
	}
	// Nothing in it is an empty word, so what was cleared is not there at all.
	r.Values["line"] = ""
	if _, has := there(t, &c, r).Say["line"]; has {
		t.Error("an empty answer goes up")
	}
}

// What was kept here before such a thing was refused goes up without it, and
// says the same on the way back, or it would go up again for ever.
func TestWhatWasKeptLongAgoGoesUpClean(t *testing.T) {
	c := everything()
	r := Record{ID: strings.Repeat("d", 32), Owner: ana, Created: time.UnixMilli(5).UTC(), Updated: time.UnixMilli(5).UTC(),
		Values: map[string]string{"line": "hello \u202egnp.exe", "para": "one\r\ntwo\x00\xff", "choice": "\u202e"},
		Files:  []Kept{{FileRef: form.FileRef{Field: "photo", Name: "a\u202eb"}, Online: &OnlineFile{Name: "a\u202eb", Key: "k", Count: 1}}},
		Log:    []Step{{At: time.UnixMilli(5).UTC(), By: ByMember(ana), Said: []Said{{Field: "line", Was: "\u202ex", Now: "y\a"}}}}}
	v := there(t, &c, r)
	if want := map[string]string{"line": "hello gnp.exe", "para": "one\ntwo"}; !reflect.DeepEqual(v.Say, want) {
		t.Errorf("it says %q", v.Say)
	}
	if got := asMirror(t, &c, r, v); got.OnlineMark() != r.OnlineMark() {
		t.Error("what comes back says something else than what went")
	}
	if r.Log[0].Said[0].Was != "\u202ex" || r.Files[0].Online.Name != "a\u202eb" {
		t.Error("the record here was changed by sending it")
	}
}

// A long history gives way to what the record says, and the newest of it stays.
func TestAHistoryFitsBesideItsRecord(t *testing.T) {
	c := everything()
	r := Record{ID: strings.Repeat("d", 32), Owner: ana, Values: map[string]string{"para": strings.Repeat("न", 4000)}}
	for i := range MaxSteps {
		r.Log = append(r.Log, Step{At: time.UnixMilli(int64(i + 1)).UTC(), By: ByMember(bob), Said: []Said{{Field: "para", Was: strings.Repeat("न", 160), Now: strings.Repeat("a", 500)}}})
	}
	v := there(t, &c, r)
	b, err := json.Marshal(v)
	if err != nil || len(b) > MostOnline || len(v.Log) < 5 || v.Log[len(v.Log)-1].At != MaxSteps || v.Say["para"] != r.Values["para"] {
		t.Errorf("it takes %d bytes with %d steps (%v)", len(b), len(v.Log), err)
	}
}

func TestWhatNoAnswerMayHoldDoesNotComeDown(t *testing.T) {
	c := everything()
	good := Online{Say: map[string]string{"line": "a"}, Open: map[string][]string{}, Up: 5}
	id, long := strings.Repeat("d", 32), strings.Repeat("é", 10_001)
	for name, x := range map[string]struct {
		id, owner string
		at        int64
		change    func(v *Online)
	}{
		"a number that is none":    {"../x", ana, 5, nil},
		"an owner that is none":    {id, "../../members", 5, nil},
		"no time":                  {id, ana, 0, nil},
		"a zero":                   {id, ana, 5, func(v *Online) { v.Say["line"] = "a\x00b" }},
		"a bell":                   {id, ana, 5, func(v *Online) { v.Say["line"] = "a\ab" }},
		"text that turns":          {id, ana, 5, func(v *Online) { v.Say["line"] = "a\u202eb" }},
		"no letters at all":        {id, ana, 5, func(v *Online) { v.Say["line"] = "a\xffb" }},
		"too many letters":         {id, ana, 5, func(v *Online) { v.Say["line"] = long }},
		"a field that is a path":   {id, ana, 5, func(v *Online) { v.Say["../x"] = "a" }},
		"a file that is a path":    {id, ana, 5, func(v *Online) { v.Files = map[string]OnlineFile{"../x": {}} }},
		"a file called by a bell":  {id, ana, 5, func(v *Online) { v.Files = map[string]OnlineFile{"photo": {Name: "\a"}} }},
		"a step with a zero in it": {id, ana, 5, func(v *Online) { v.Log = []OnlineStep{{Said: []Said{{Was: "\x00"}}}} }},
	} {
		v := good
		v.Say = map[string]string{"line": "a"}
		if x.change != nil {
			x.change(&v)
		}
		if _, err := c.FromOnline(x.id, x.owner, x.at, false, v); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if r, err := c.FromOnline(id, ana, 5, false, Online{Say: map[string]string{"line": "a", "gone": "b"}, Up: 3}); err != nil || r.Values["gone"] != "b" || r.Updated.UnixMilli() != 5 {
		t.Errorf("a field that is not there any more: %+v %v", r, err)
	}
}

// What is there is mirrored, and what only this computer knows stays.
func TestAMirrorKeepsWhatOnlyThisComputerKnows(t *testing.T) {
	c, st := everything(), opened(t)
	r, _, err := st.AddOnce(&c, ana, Taken{Fields: []string{"line"}, Values: map[string]string{"line": "a"}}, strings.Repeat("f", 32))
	if err != nil {
		t.Fatal(err)
	}
	r, err = st.Set(&c, r.ID, Taken{Fields: []string{"line"}, Values: map[string]string{"line": "b"}}, "dana")
	if err != nil {
		t.Fatal(err)
	}
	same := func() string {
		at, err := st.path(c.Name, r.Owner, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(at)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(at)
		return fi.ModTime().String() + string(b)
	}
	was := same()
	// The same again writes nothing: a look each minute is not a write each
	// minute.
	if err := st.Mirror(&c, []Record{asMirror(t, &c, r, there(t, &c, r))}, nil); err != nil || same() != was {
		t.Errorf("the same is written again (%v)", err)
	}
	v := there(t, &c, r)
	v.Say["line"], v.Up = "c", v.Up+5000
	v.Log = []OnlineStep{{At: v.Up, By: ByMember(ana), Name: "Ana", Said: []Said{{Field: "line", Was: "b", Now: "c"}}}} // the older had no room there
	if err := st.Mirror(&c, []Record{asMirror(t, &c, r, v)}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(c.Name, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Values["line"] != "c" || got.Once != r.Once || !got.Created.Equal(r.Created) || len(got.Log) != 2 || got.Log[0].By != "staff:dana" {
		t.Errorf("the mirror is %+v", got)
	}
	// One that cannot be read here is put right by what is there.
	damage(t, st, c.Name, ana, r.ID)
	if err := st.Mirror(&c, []Record{asMirror(t, &c, r, v)}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Get(c.Name, r.ID); err != nil || got.Values["line"] != "c" {
		t.Errorf("a damaged one is %+v (%v)", got, err)
	}
	// And gone there is gone here, as often as it is said.
	for range 2 {
		if err := st.Mirror(&c, nil, []string{r.ID, strings.Repeat("9", 32)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Get(c.Name, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("one that is gone there is here (%v)", err)
	}
	if err := st.Mirror(&c, []Record{{ID: r.ID, Owner: ana, Collection: "tasks"}}, nil); err == nil {
		t.Error("a record of another list was taken")
	}
}

// A file comes by itself, after its record, and is looked at when it is here.
func TestAFileComesAfterItsRecord(t *testing.T) {
	c, st := everything(), opened(t)
	key := func(k string, n int) *OnlineFile {
		return &OnlineFile{F: n, Name: "me.jpg", Size: 9, Type: "image/jpeg", Key: k, Count: 1}
	}
	r := Record{ID: strings.Repeat("d", 32), Collection: c.Name, Owner: ana, Values: map[string]string{"line": "a", "photo": "me.jpg"}, Created: time.Now().UTC().Truncate(time.Millisecond)}
	r.Updated = r.Created
	r.Files = []Kept{{FileRef: form.FileRef{Field: "photo", Name: "me.jpg", Size: 9}, Online: key("one", 0)}}
	mirror := func(r Record) Record {
		t.Helper()
		if err := st.Mirror(&c, []Record{asMirror(t, &c, r, there(t, &c, r))}, nil); err != nil {
			t.Fatal(err)
		}
		got, err := st.Get(c.Name, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := mirror(r)
	if k, _ := got.FileIn("photo"); !k.Waits() {
		t.Fatalf("a file whose bytes are not here is %+v", k)
	}
	if _, _, err := st.File(got, "photo", false); err == nil {
		t.Error("a file that is not here is given out")
	}
	pixels := photo(t, 40, 30, 90)
	if err := st.Arrived(&c, got, "photo", "another", pixels); err != nil {
		t.Fatal(err)
	}
	if k, _ := mirror(r).FileIn("photo"); !k.Waits() {
		t.Error("the bytes of a file that was replaced are kept as the new one")
	}
	if err := st.Arrived(&c, got, "photo", "one", pixels); err != nil {
		t.Fatal(err)
	}
	got = mirror(r) // the same word of the letterbox once more leaves the bytes
	if k, _ := got.FileIn("photo"); k.Waits() {
		t.Error("the bytes that came are forgotten")
	}
	if _, b, err := st.File(got, "photo", false); err != nil || len(b) == 0 {
		t.Errorf("the file that came is not here: %v", err)
	}
	before := onDisk(t, st)
	r.Files = []Kept{{FileRef: r.Files[0].FileRef, Online: key("two", 1)}}
	if got = mirror(r); onDisk(t, st) >= before {
		t.Error("the bytes of a file that was replaced stay")
	}
	mark := got.OnlineMark()
	if err := st.Arrived(&c, got, "photo", "two", []byte("MZ this is a program")); !errors.Is(err, ErrNotThat) {
		t.Errorf("a program called me.jpg: %v", err)
	}
	got, err := st.Get(c.Name, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := got.FileIn("photo"); has || got.Values["photo"] != "" || got.OnlineMark() == mark {
		t.Errorf("a program is still named as a picture: %+v", got)
	}
}

// The mark tells a change made here, and nothing else.
func TestTheMarkOfARecord(t *testing.T) {
	r := Record{ID: "1", Owner: ana, Values: map[string]string{"a": "1", "b": ""}, Open: map[string][]string{Member: {"a"}}}
	same := r
	same.Values, same.Updated, same.Log, same.Once = map[string]string{"a": "1"}, time.Now(), []Step{{By: "x"}}, "y"
	if r.OnlineMark() != same.OnlineMark() {
		t.Error("what does not go up changes the mark")
	}
	for name, change := range map[string]func(r *Record){
		"its words": func(r *Record) { r.Values = map[string]string{"a": "2"} },
		"its owner": func(r *Record) { r.Owner = bob },
		"who was told": func(r *Record) {
			r.Open = map[string][]string{Member: {"a", "b"}}
		},
		"that it waits": func(r *Record) { r.Held = true },
		"its file":      func(r *Record) { r.Files = []Kept{{Online: &OnlineFile{Key: "k"}}} },
	} {
		other := r
		change(&other)
		if other.OnlineMark() == r.OnlineMark() {
			t.Errorf("%s changed, and the mark did not", name)
		}
	}
}

func TestATotalIsCalledTheSameEachTime(t *testing.T) {
	a := OnlineTotalID("costs", Question{Show: "sum", Of: "price"})
	if a != OnlineTotalID("costs", Question{Show: "sum", Of: "price"}) || a == OnlineTotalID("costs", Question{Show: "average", Of: "price"}) ||
		a == OnlineTotalID("hours", Question{Show: "sum", Of: "price"}) || !reID.MatchString(a) {
		t.Errorf("a total is called %q", a)
	}
	b, err := json.Marshal(OnlineTotal{For: OnlineVisitor, Answer: Answer{Undated: 7}})
	if err != nil || !strings.Contains(string(b), `"for":"visitor"`) || !strings.Contains(string(b), `"undated":7`) {
		t.Errorf("a total is %s (%v)", b, err)
	}
}

// What turns the text after it round is taken out of what others read, by
// whoever it is brought.
func TestTurnedRoundTextIsNotKept(t *testing.T) {
	c := tasks()
	if _, says, err := c.Decide([]string{"title", "note"}, map[string]string{"title": "pay \u202egnp.exe", "note": "a\n\u2067b\u2069 \u200fc"}); err != nil || says["title"] != "pay gnp.exe" || says["note"] != "a\nb \u200fc" {
		t.Errorf("staff write %q (%v)", says, err)
	}
	if says, err := c.TakeRow(map[string]string{"title": "pay \u202egnp.exe"}); err != nil || says["title"] != "pay gnp.exe" {
		t.Errorf("a row of a spreadsheet says %q (%v)", says, err)
	}
	if got, err := c.Take([]string{"title"}, Sent{Values: map[string]string{"title": "\u202e"}}, nil); err == nil {
		t.Errorf("nothing but a turn is a title: %q", got.Values)
	}
}

// How many places a record takes is a number that a room can have, and a room
// that was made smaller sends nobody away.
func TestAPlaceIsAWholeNumberThatARoomHas(t *testing.T) {
	c, st := sessions(20), opened(t)
	r := keepOne(t, st, &c, ana, at("2027-01-04", "10:00", "18"))
	for _, n := range []string{"1000001", "99999999999999999999", "2e0"} {
		if _, err := st.Create(&c, bob, at("2027-01-05", "10:00", n)); err == nil || !strings.Contains(err.Error(), "whole number") {
			t.Errorf("%s places: %v", n, err)
		}
		if _, err := st.Set(&c, r.ID, Taken{Fields: []string{"people"}, Values: map[string]string{"people": n}}, "dana"); err == nil || !strings.Contains(err.Error(), "whole number") {
			t.Errorf("a change to %s places: %v", n, err)
		}
	}
	c.Places.Most = 10
	set := func(n string) error {
		_, err := st.Set(&c, r.ID, Taken{Fields: []string{"people"}, Values: map[string]string{"people": n}}, "dana")
		return err
	}
	if err := set("17"); err != nil {
		t.Errorf("fewer than before, where the room was made smaller: %v", err)
	}
	if err := set("18"); !errors.As(err, new(ErrNoPlace)) {
		t.Errorf("more than before, where there is no room: %v", err)
	}
	if spot, n := c.Counts(Record{Values: at(" 2027-01-04 ", "10:00", "3")}); spot != "2027-01-04\n10:00" || n != 3 {
		t.Errorf("it is counted %q %d", spot, n)
	}
}
