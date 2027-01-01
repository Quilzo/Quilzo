// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

// testdata/judge.json holds the rules of what people share, as this program
// judges them (internal/memberdata, internal/board), and the judge at the
// letterbox (js/judge.js) to the same answers. Every answer in it was given by
// the functions the pages of this computer ask, each on a store of its own. It
// is written by
//
//	go test ./internal/letterbox -run TestTheJudgeIsTheRules -update
//
// and says itself how it is read ("about").

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/memberdata"
)

const judgeFile = "testdata/judge.json"

var judgeAbout = []string{
	"shelves: each as the letterbox is told it (offer.shelves). people: who asks, by a short name; \"\" is a visitor without an account.",
	"A record is {who, held, v}: whose it is, 1 while it waits, and what table thing keeps in v. An empty files, log, by or brought is left out of v; say holds no empty answer; open is always there.",
	"does read: reads(shelf, rec, who) gives reads, changes(shelf, rec, who) gives changes, both in the order of the shelf's fields. adds is what they fill in for a new one, and nothing if they may not add. erases: they may delete this one. log: the steps they are shown, the newest first, each with only the fields they read.",
	"does write: write(shelf, before, ask, who, now). before is null for a new one. ask is {say, files}: what the page sent. A field that is not there was not asked. \"\" clears one. A file is {f, name, size, type, key, count}, and null takes it away. want is {rec}, the whole record after writing, or {no}.",
	"does place: place(shelf, before, after) gives the changes of the tally, first where places are given back, then where they are taken. What takes more fits where tally + more <= room.most; what takes no more always fits.",
	"does keep: a whole question to /1/keep with what the letterbox holds already (there). ask has id and n for a change, and once, which becomes the id, for a new one. want is {rec}, with again where it was there already, or {no}, with left where there is no room.",
	"No ask here carries the mark of the rule. An old one is changed, and that is looked at before all of these.",
	"Where several things are wrong, the first of these is said: gone (not theirs to write), words, changed, gone (what it belongs to is not shown to them), full, room.",
	"A name in say that they may not fill in is left out of a new record without a word. In a change it is gone.",
	"stricter: the letterbox may answer {no: words} instead. Nobody types such a thing.",
	"Spaces at either end go, as Unicode says what is white space: U+0085 and U+00A0 do, U+FEFF does not. Of line, para and email go U+202A to U+202E and U+2066 to U+2069 first; U+200E, U+200F and U+061C stay. In para, CR LF and CR become LF. Then a control character below U+0020 other than tab and line break, and U+007F, is refused; so is a line break in line, email and choice. Letters are counted as code points.",
	"post is cleaned as a board cleans it: CR LF becomes LF, every control character but tab and LF goes, and U+2028, U+2029 and what turns the text round; three line breaks or more become two; then the ends. What shows nothing is refused.",
	"by in a step is member:ID, with the name that one had, or only staff or agent.",
	"A step of the log keeps 500 bytes of an answer as UTF-8, cut before a letter that does not fit whole, and then the sign …; the newest 100 steps are kept.",
	"The name of a tally is @ and what the fields of room.per say, each on a line of its own: white space of any length is one space, none at the ends, and each letter small by itself (the Greek letter at a word's end is not special, and U+0130 is i).",
}

type judgePerson struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

type judgeRec struct {
	Who  string            `json:"who"`
	Held int               `json:"held"`
	V    memberdata.Online `json:"v"`
}

type judgeThing struct {
	ID    string `json:"id"`
	N     int64  `json:"n"`
	Kind  string `json:"kind"`
	Shelf string `json:"shelf"`
	At    int64  `json:"at"`
	judgeRec
}

type judgeAsk struct {
	ID    string                            `json:"id,omitempty"`
	N     int64                             `json:"n,omitempty"`
	Once  string                            `json:"once,omitempty"`
	Say   map[string]string                 `json:"say"`
	Files map[string]*memberdata.OnlineFile `json:"files,omitempty"`
}

type judgeWant struct {
	// Of read.
	Reads   []string                `json:"reads,omitzero"`
	Changes []string                `json:"changes,omitzero"`
	Adds    []string                `json:"adds,omitzero"`
	Erases  *bool                   `json:"erases,omitempty"`
	Log     []memberdata.OnlineStep `json:"log,omitzero"`
	// Of write and keep.
	Rec   *judgeRec `json:"rec,omitempty"`
	Again bool      `json:"again,omitempty"`
	No    string    `json:"no,omitempty"`
	Left  *int      `json:"left,omitempty"`
	// Of place.
	Tally [][2]any `json:"tally,omitzero"`
}

type judgeCase struct {
	Name     string       `json:"name"`
	Does     string       `json:"does"`
	Shelf    string       `json:"shelf"`
	Who      string       `json:"who"`
	Now      int64        `json:"now,omitempty"`
	Stricter bool         `json:"stricter,omitempty"`
	There    []judgeThing `json:"there,omitempty"`
	Before   *judgeRec    `json:"before,omitempty"`
	After    *judgeRec    `json:"after,omitempty"`
	Rec      *judgeRec    `json:"rec,omitempty"`
	Ask      *judgeAsk    `json:"ask,omitempty"`
	Want     judgeWant    `json:"want"`
}

// -- the lists and the people ----------------------------------------------

func rule(who, may string, fields ...string) memberdata.Rule {
	return memberdata.Rule{Who: who, May: may, Fields: fields}
}

func fields(list ...form.Field) []form.Field {
	for i := range list {
		if list[i].Label == "" {
			list[i].Label = strings.ToUpper(list[i].Name[:1]) + strings.ReplaceAll(list[i].Name[1:], "_", " ")
		}
	}
	return list
}

func kept(name string, c memberdata.Collection) *memberdata.Collection {
	c.Name, c.Purpose, c.Basis, c.Notice = name, "to run the club", "contract", "We keep what you write."
	if c.Title == "" {
		c.Title = strings.ToUpper(name[:1]) + name[1:]
	}
	return &c
}

var two = 2

// judged are the lists of the cases.
var judged = func() map[string]*memberdata.Collection {
	out := map[string]*memberdata.Collection{}
	for _, c := range []*memberdata.Collection{
		// Who works when. Places are counted by the day and by how many come.
		kept("shifts", memberdata.Collection{Signed: true, Fields: fields(
			form.Field{Name: "day", Kind: form.Date, Required: true}, form.Field{Name: "people", Kind: form.Number, Required: true},
			form.Field{Name: "state", Kind: form.Choice, Choices: []string{"on", "off"}}, form.Field{Name: "note", Kind: form.Para},
			form.Field{Name: "phone", Kind: form.Line, Sensitive: true}, form.Field{Name: "decision", Kind: form.Choice, Choices: []string{"yes", "no"}},
			form.Field{Name: "reason", Kind: form.Line}),
			Places: &memberdata.Places{Most: 8, Per: []string{"day"}, Of: "people", Unless: map[string][]string{"state": {"off"}}},
			Rules: []memberdata.Rule{
				rule("owner", "read", "day", "people", "state", "note", "phone", "decision", "reason"),
				rule("owner", "create", "day", "people", "state", "note", "phone"), rule("owner", "change", "day", "people", "state", "note", "phone"),
				rule("owner", "delete"), rule("member", "read", "day", "people", "state"), rule("member", "change", "state"),
				rule("role:manager", "read", "day", "people", "state", "note", "decision", "reason"),
				rule("role:manager", "approve", "decision", "reason")}}),
		// What there is to do, for everybody with an account, with its history.
		kept("tasks", memberdata.Collection{History: true, Fields: fields(
			form.Field{Name: "title", Kind: form.Line, Required: true}, form.Field{Name: "state", Kind: form.Choice, Choices: []string{"to do", "doing", "done"}},
			form.Field{Name: "details", Kind: form.Para}, form.Field{Name: "until", Kind: form.Date}, form.Field{Name: "checked", Kind: form.Agree}),
			Rules: []memberdata.Rule{
				rule("owner", "read", "title", "state", "details", "until", "checked"), rule("owner", "create", "title", "state", "details", "until"),
				rule("owner", "change", "title", "state", "details", "until"), rule("owner", "delete"),
				rule("member", "read", "title", "state"), rule("member", "change", "state")}}),
		// What people offer each other. Somebody looks first, and everybody reads.
		kept("offers", memberdata.Collection{Review: true, Signed: true, UntilErased: true, Fields: fields(
			form.Field{Name: "title", Kind: form.Line, Required: true}, form.Field{Name: "price", Kind: form.Number, Unit: "£", Decimals: &two, Required: true},
			form.Field{Name: "words", Kind: form.Para}, form.Field{Name: "contact", Kind: form.Email}, form.Field{Name: "place", Kind: form.Line, By: memberdata.ByPlace}),
			Rules: []memberdata.Rule{
				rule("owner", "read", "title", "price", "words", "contact", "place"), rule("owner", "create", "title", "price", "words", "contact", "place"),
				rule("owner", "change", "title", "price", "words", "contact", "place"), rule("owner", "delete"),
				rule("anyone", "read", "title", "price", "words"), rule("member", "read", "contact"), rule("member", "change", "words")}}),
		// What somebody paid, and who allows it. Two fields are worked out.
		kept("expenses", memberdata.Collection{Fields: fields(
			form.Field{Name: "what", Kind: form.Line, Required: true}, form.Field{Name: "net", Kind: form.Number, Required: true}, form.Field{Name: "rate", Kind: form.Number},
			form.Field{Name: "tax", Kind: form.Formula, Formula: "round(net * rate / 100, 2)"}, form.Field{Name: "gross", Kind: form.Formula, Formula: "net + tax"},
			form.Field{Name: "receipt", Kind: form.File, Accept: []string{"text"}}, form.Field{Name: "sort", Kind: form.Choice, Choices: []string{"travel", "food"}},
			form.Field{Name: "allowed", Kind: form.Choice, Choices: []string{"yes", "no"}}, form.Field{Name: "paid", Kind: form.Agree}),
			Rules: []memberdata.Rule{
				rule("owner", "read", "what", "net", "rate", "tax", "gross", "receipt", "sort", "allowed", "paid"), rule("owner", "create", "what", "net", "rate", "receipt"),
				rule("owner", "change", "what", "net", "rate", "receipt"),
				rule("role:boss", "read", "what", "net", "rate", "tax", "gross", "receipt", "sort", "allowed"), rule("role:boss", "approve", "allowed"),
				rule("role:book", "read", "what", "net", "sort", "paid"), rule("role:book", "change", "sort"), rule("role:book", "approve", "paid")}}),
		// Jobs, and the hours that belong to one.
		kept("jobs", memberdata.Collection{Review: true, PerMember: 2, Fields: fields(
			form.Field{Name: "name", Kind: form.Line, Required: true}, form.Field{Name: "client", Kind: form.Line}),
			Rules: []memberdata.Rule{rule("owner", "read", "name", "client"), rule("owner", "create", "name", "client"), rule("owner", "change", "name", "client"),
				rule("member", "read", "name")}}),
		kept("hours", memberdata.Collection{Fields: fields(
			form.Field{Name: "job", Kind: form.Record, In: "jobs", Required: true}, form.Field{Name: "time", Kind: form.Number, Required: true}, form.Field{Name: "day", Kind: form.Date}),
			Rules: []memberdata.Rule{rule("owner", "read", "job", "time", "day"), rule("owner", "create", "job", "time", "day"), rule("owner", "change", "job", "time", "day"),
				rule("role:manager", "read", "job", "time"), rule("role:manager", "create", "job", "time")}}),
		// What is added up and shown to nobody one by one.
		kept("savings", memberdata.Collection{PerMember: 1, Fields: fields(
			form.Field{Name: "area", Kind: form.Choice, Choices: []string{"north", "south"}, Required: true}, form.Field{Name: "saved", Kind: form.Number, Required: true}),
			Rules: []memberdata.Rule{rule("owner", "read", "area", "saved"), rule("owner", "create", "area", "saved"), rule("owner", "change", "area", "saved"),
				rule("owner", "delete"), rule("anyone", "total", "area", "saved")}}),
		// One court, by the day and the hour, whoever comes.
		kept("court", memberdata.Collection{Fields: fields(
			form.Field{Name: "day", Kind: form.Date, Required: true}, form.Field{Name: "hour", Kind: form.Line, Required: true}),
			Places: &memberdata.Places{Most: 1, Per: []string{"day", "hour"}},
			Rules: []memberdata.Rule{rule("owner", "read", "day", "hour"), rule("owner", "create", "day", "hour"), rule("owner", "change", "day", "hour"), rule("owner", "delete"),
				rule("member", "read", "day", "hour")}}),
		// One of every kind, which only its writer reads.
		kept("diary", memberdata.Collection{UntilErased: true, Fields: fields(
			form.Field{Name: "line", Kind: form.Line}, form.Field{Name: "para", Kind: form.Para}, form.Field{Name: "email", Kind: form.Email},
			form.Field{Name: "number", Kind: form.Number}, form.Field{Name: "day", Kind: form.Date},
			form.Field{Name: "choice", Kind: form.Choice, Choices: []string{"red", "sky blue", "नीला"}}, form.Field{Name: "box", Kind: form.Agree},
			form.Field{Name: "spot", Kind: form.Line, By: memberdata.ByPlace}, form.Field{Name: "paper", Kind: form.File, Accept: []string{"text"}}),
			Rules: []memberdata.Rule{rule("owner", "read", "line", "para", "email", "number", "day", "choice", "box", "spot", "paper"),
				rule("owner", "create", "line", "para", "email", "number", "day", "choice", "box", "spot", "paper"),
				rule("owner", "change", "line", "para", "email", "number", "day", "choice", "box", "spot", "paper"), rule("owner", "delete")}}),
		// Every kind, and each has to be filled in.
		kept("needed", memberdata.Collection{Fields: fields(
			form.Field{Name: "line", Kind: form.Line, Required: true}, form.Field{Name: "para", Kind: form.Para, Required: true}, form.Field{Name: "email", Kind: form.Email, Required: true},
			form.Field{Name: "number", Kind: form.Number, Required: true}, form.Field{Name: "day", Kind: form.Date, Required: true},
			form.Field{Name: "choice", Kind: form.Choice, Choices: []string{"red"}, Required: true}, form.Field{Name: "box", Kind: form.Agree, Required: true},
			form.Field{Name: "paper", Kind: form.File, Accept: []string{"text"}, Required: true}),
			Rules: []memberdata.Rule{rule("owner", "read", "line", "para", "email", "number", "day", "choice", "box", "paper"),
				rule("owner", "create", "line", "para", "email", "number", "day", "choice", "box", "paper"),
				rule("owner", "change", "line", "para", "email", "number", "day", "choice", "box", "paper")}}),
	} {
		out[c.Name] = c
	}
	// A field that is asked on an answer. No list is taken that has one today,
	// and the letterbox knows what to do with it all the same.
	asks := kept("asks", memberdata.Collection{Fields: fields(
		form.Field{Name: "comes", Kind: form.Choice, Choices: []string{"yes", "no"}, Required: true}, form.Field{Name: "diet", Kind: form.Agree},
		form.Field{Name: "how_many", Kind: form.Number, Required: true, When: &form.When{Field: "comes", Is: "yes"}},
		form.Field{Name: "which", Kind: form.Line, Required: true, When: &form.When{Field: "diet"}}),
		Rules: []memberdata.Rule{rule("owner", "read", "comes", "diet", "how_many", "which"), rule("owner", "create", "comes", "diet", "how_many", "which"),
			rule("owner", "change", "comes", "diet", "how_many", "which")}})
	out[asks.Name] = asks
	return out
}()

var judgedBoards = map[string]board.Board{
	"board-news": {Name: "news", Title: "News", Moderation: "post"},
	"board-ask":  {Name: "ask", Title: "Ask us", Moderation: "pre", MaxLength: 40},
	"board-open": {Name: "open", Title: "Open to all", Moderation: "post", MaxLength: board.MaxLength},
	"board-shut": {Name: "shut", Title: "Shut", Moderation: "post", Closed: true},
}

func judgedShelves(t *testing.T) map[string]letterbox.Shelf {
	out := map[string]letterbox.Shelf{}
	for name, c := range judged {
		plain := *c
		plain.Fields = slices.Clone(c.Fields)
		for i := range plain.Fields {
			plain.Fields[i].When = nil
		}
		s, err := letterbox.ShelfOf(&plain)
		if err != nil {
			t.Fatal(err)
		}
		for i, fl := range c.Fields {
			if fl.When != nil {
				s.Fields[i].When = &letterbox.ShelfWhen{N: fl.When.Field, Is: fl.When.Is}
			}
		}
		out[name] = s
	}
	for name, b := range judgedBoards {
		s := letterbox.BoardShelf(b, name == "board-open")
		s.Fields[0].Of = []string{"index", "about"}
		out[name] = s
	}
	return out
}

func id32(n int) string { return fmt.Sprintf("%032x", 0xa000+n) }

var judgedPeople = map[string]judgePerson{
	"maya": {ID: id32(1), Name: "Maya", Roles: []string{}},
	"ben":  {ID: id32(2), Name: "Ben O’Hara", Roles: []string{}},
	"eve":  {ID: id32(3), Name: "Eve", Roles: []string{"manager"}},
	"dan":  {ID: id32(4), Name: "दान", Roles: []string{"book", "boss"}},
	"ola":  {ID: id32(5), Name: "Ola", Roles: []string{"book", "nobody-knows"}},
}

// calledIn is what somebody is called whom a step names.
func calledIn(by string) string {
	for _, p := range judgedPeople {
		if memberdata.ByMember(p.ID) == by {
			return p.Name
		}
	}
	return ""
}

func reader(who string) memberdata.Reader {
	if who == "" {
		return memberdata.Visitor
	}
	p, ok := judgedPeople[who]
	if !ok {
		panic("nobody is called " + who)
	}
	return memberdata.Reader{ID: p.ID, Roles: p.Roles}
}

// -- asking Go --------------------------------------------------------------

// judging makes the cases, and asks the functions that judge here.
type judging struct {
	t     *testing.T
	cases []judgeCase
}

// start is the moment of the cases: the day before the clocks go on in most of
// Europe, late in the evening in Kathmandu.
var start = time.Date(2027, 3, 27, 17, 30, 0, 0, time.UTC)

func (j *judging) add(c judgeCase, should string) {
	got := "ok"
	if c.Want.No != "" {
		got = c.Want.No
	}
	if should != got {
		j.t.Errorf("%s: it is %q, and should be %q", c.Name, got, should)
	}
	j.cases = append(j.cases, c)
}

const keptID = "0000000000000000000000000000c0de"

// rec is a record as the letterbox keeps it, told is who its owner was told
// would see it: "now" is what the rule says now, and "" nobody.
func rec(shelf, who string, say map[string]string, with ...func(*judgeRec)) *judgeRec {
	r := &judgeRec{Who: judgedPeople[who].ID, V: memberdata.Online{Say: say, Open: map[string][]string{}, Up: start.Add(-48 * time.Hour).UnixMilli()}}
	if c := judged[shelf]; c != nil {
		for _, w := range append([]string{memberdata.Anyone, memberdata.Member}, roleNames(c)...) {
			kind, name, _ := strings.Cut(w, ":")
			if f := c.FieldsFor(memberdata.Who{Kind: kind, Name: name}, memberdata.Read); len(f) > 0 {
				r.V.Open[memberdata.OnlineName(w)] = f
			}
		}
		if f := c.Totalled(true); len(f) > 0 {
			r.V.Open[memberdata.Total] = f
		}
		if c.Signed {
			r.V.By = judgedPeople[who].Name
		}
	} else {
		r.V.By = judgedPeople[who].Name
		r.V.Open = map[string][]string{"visitor": {"page", "body"}, "member": {"page", "body"}}
	}
	for _, f := range with {
		f(r)
	}
	return r
}

func roleNames(c *memberdata.Collection) []string {
	var out []string
	for _, r := range c.Roles() {
		out = append(out, memberdata.Role+":"+r)
	}
	return out
}

func held(r *judgeRec) { r.Held = 1 }

// open sets who was told.
func open(told map[string][]string) func(*judgeRec) {
	return func(r *judgeRec) { r.V.Open = told }
}

func logged(steps ...memberdata.OnlineStep) func(*judgeRec) {
	return func(r *judgeRec) { r.V.Log = steps }
}

func file(n int, name string) *memberdata.OnlineFile {
	body := paper(n)
	return &memberdata.OnlineFile{F: n, Name: name, Size: int64(len(body)), Type: "text/plain",
		Key: strings.Repeat(string(rune('A'+n)), 42) + "A", Count: 1}
}

// paper is what is in file number n.
func paper(n int) []byte { return []byte(fmt.Sprintf("This is paper number %d.\n", n)) }

func holds(field string, f *memberdata.OnlineFile) func(*judgeRec) {
	return func(r *judgeRec) {
		r.V.Files = map[string]memberdata.OnlineFile{field: *f}
		r.V.Say[field] = f.Name
	}
}

// scene is a store with records in it.
type scene struct {
	t     *testing.T
	store *memberdata.Store
	now   time.Time
}

func newScene(t *testing.T, now time.Time) *scene {
	st, err := memberdata.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &scene{t: t, store: st, now: now}
	st.Now = func() time.Time { return s.now }
	return s
}

// put has the store hold a record, with its files.
func (s *scene) put(shelf, id string, r *judgeRec, at int64) memberdata.Record {
	s.t.Helper()
	c := judged[shelf]
	got, err := c.FromOnline(id, r.Who, at, r.Held == 1, r.V)
	if err != nil {
		s.t.Fatalf("%s: %v", shelf, err)
	}
	if err := s.store.Mirror(c, []memberdata.Record{got}, nil); err != nil {
		s.t.Fatal(err)
	}
	for f, x := range r.V.Files {
		if err := s.store.Arrived(c, got, f, x.Key, paper(x.F)); err != nil {
			s.t.Fatal(err)
		}
	}
	return s.get(shelf, id)
}

func (s *scene) get(shelf, id string) memberdata.Record {
	s.t.Helper()
	r, err := s.store.Get(shelf, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

// back is a record of the store as the letterbox is to keep it. sent are the
// files that came with this change.
func back(c *memberdata.Collection, r memberdata.Record, sent map[string]*memberdata.OnlineFile) *judgeRec {
	r.Files = slices.Clone(r.Files)
	for i, k := range r.Files {
		if f := sent[k.Field]; f != nil && k.Online == nil {
			r.Files[i].Online = f
		}
	}
	out := &judgeRec{Who: r.Owner, V: c.Online(r, calledIn)}
	if r.Held {
		out.Held = 1
	}
	return out
}

// why is what the letterbox says where Go refuses.
func why(err error) judgeWant {
	var place memberdata.ErrNoPlace
	switch {
	case errors.As(err, &place):
		return judgeWant{No: "room", Left: &place.Left}
	case errors.Is(err, memberdata.ErrFull):
		return judgeWant{No: "full"}
	case errors.Is(err, memberdata.ErrChanged):
		return judgeWant{No: "changed"}
	case errors.Is(err, memberdata.ErrNotFound), errors.Is(err, memberdata.ErrNoLink):
		return judgeWant{No: "gone"}
	}
	return judgeWant{No: "words"}
}

// taken is what the pages of this computer make of what was sent.
func taken(c *memberdata.Collection, may []string, ask *judgeAsk, had *memberdata.Record) (memberdata.Taken, error) {
	sent := memberdata.Sent{Values: map[string]string{}, Files: map[string]form.Upload{}}
	for f, v := range ask.Say {
		sent.Values[f] = v
	}
	for f, x := range ask.Files {
		if x == nil {
			sent.Values[f+memberdata.Gone] = "yes"
			continue
		}
		sent.Files[f] = form.Upload{Name: x.Name, Data: paper(x.F)}
	}
	if c.Name == "asks" {
		// A list asks every field it has, and a form knows of answers.
		f := &form.Form{Name: c.Name}
		for _, fl := range c.Fields {
			if slices.Contains(may, fl.Name) {
				f.Fields = append(f.Fields, fl)
			}
		}
		sub, err := form.AcceptShare(f, sent.Values, "", start)
		return memberdata.Taken{Asked: may, Fields: may, Values: sub.Values}, err
	}
	return c.Take(may, sent, had)
}

// writes asks the store as the pages do (internal/public, appCreate and
// appChange): who may, then what was written, then what it belongs to, then
// the store.
func (s *scene) writes(shelf, who string, ask *judgeAsk, had *memberdata.Record, current bool) (memberdata.Record, bool, error) {
	c, by := judged[shelf], reader(who)
	shown := func(coll, id string) bool {
		r, err := s.store.Get(coll, id)
		return err == nil && len(judged[coll].Reads(r, by)) > 0
	}
	if had == nil {
		may := c.Creates(by)
		if len(may) == 0 {
			return memberdata.Record{}, false, memberdata.ErrNotFound
		}
		if r, there := s.store.Sent(shelf, by.ID, ask.Once); there {
			return r, true, nil
		}
		t, err := taken(c, may, ask, nil)
		if err == nil {
			err = c.Linked(t, nil, shown)
		}
		if err != nil {
			return memberdata.Record{}, false, err
		}
		return s.store.AddOnce(c, by.ID, t, ask.Once)
	}
	may := c.Changes(*had, by)
	var asked []string
	for _, fl := range c.Fields {
		_, said := ask.Say[fl.Name]
		_, sent := ask.Files[fl.Name]
		if said || sent {
			asked = append(asked, fl.Name)
		}
	}
	if len(asked) == 0 || slices.ContainsFunc(asked, func(f string) bool { return !slices.Contains(may, f) }) {
		return memberdata.Record{}, false, memberdata.ErrNotFound
	}
	t, err := taken(c, asked, ask, had)
	if err == nil {
		err = c.Linked(t, had, shown)
	}
	if err != nil {
		return memberdata.Record{}, false, err
	}
	was := c.MarkFor(*had, by, t.Asked)
	if !current {
		was = "something else"
	}
	r, err := s.store.Put(c, *had, by, t, was)
	return r, false, err
}

// read is a case of who sees what.
func (j *judging) read(name, shelf, who string, r *judgeRec) judgeWant {
	j.t.Helper()
	w := judgeWant{Reads: []string{}, Changes: []string{}, Adds: []string{}, Log: []memberdata.OnlineStep{}}
	erases := false
	if b, ok := judgedBoards[shelf]; ok {
		w, erases = j.readPost(b, who, r)
	} else {
		c, by := judged[shelf], reader(who)
		got, err := c.FromOnline(keptID, r.Who, start.UnixMilli(), r.Held == 1, r.V)
		if err != nil {
			j.t.Fatalf("%s: %v", name, err)
		}
		w.Reads, w.Changes, w.Adds = append(w.Reads, c.Reads(got, by)...), append(w.Changes, c.Changes(got, by)...), append(w.Adds, c.Creates(by)...)
		erases = by.ID == r.Who && c.OwnerDeletes()
		for _, s := range c.Past(got, by) {
			x := memberdata.OnlineStep{At: s.At.UnixMilli(), By: s.By, Said: s.Said, Closed: s.Closed}
			if strings.HasPrefix(s.By, "member:") {
				x.Name = calledIn(s.By)
			}
			w.Log = append(w.Log, x)
		}
	}
	w.Erases = &erases
	j.add(judgeCase{Name: name, Does: "read", Shelf: shelf, Who: who, Rec: r, Want: w}, "ok")
	return w
}

// write is a case of one record and what somebody makes of it.
func (j *judging) write(name, shelf, who string, before *judgeRec, ask *judgeAsk, should string) *judgeRec {
	j.t.Helper()
	c := judgeCase{Name: name, Does: "write", Shelf: shelf, Who: who, Now: start.UnixMilli(), Before: before, Ask: ask}
	if _, ok := judgedBoards[shelf]; ok {
		c.Want = j.writePost(shelf, who, before, ask)
	} else {
		s := newScene(j.t, start)
		var had *memberdata.Record
		if before != nil {
			r := s.put(shelf, keptID, before, before.V.Up)
			had = &r
		}
		if r, _, err := s.writes(shelf, who, ask, had, true); err != nil {
			c.Want = why(err)
		} else {
			c.Want = judgeWant{Rec: back(judged[shelf], r, ask.Files)}
		}
	}
	j.add(c, should)
	return c.Want.Rec
}

func say(pairs ...string) *judgeAsk { return &judgeAsk{Say: words(pairs...)} }

func words(pairs ...string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

func (a *judgeAsk) with(field string, f *memberdata.OnlineFile) *judgeAsk {
	if a.Files == nil {
		a.Files = map[string]*memberdata.OnlineFile{}
	}
	a.Files[field] = f
	return a
}

func TestTheJudgeIsTheRules(t *testing.T) {
	j := &judging{t: t}
	j.whoReads()
	j.everyKind()
	j.team()
	j.boards()
	j.places()
	j.keeps()
	if t.Failed() {
		return
	}
	var out bytes.Buffer
	line := func(v any) string {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	out.WriteString("{\"about\":[\n")
	for i, x := range judgeAbout {
		out.WriteString(line(x) + comma(i, len(judgeAbout)))
	}
	out.WriteString("],\"people\":" + line(judgedPeople) + ",\n\"shelves\":{\n")
	shelves := judgedShelves(t)
	names := make([]string, 0, len(shelves))
	for name := range shelves {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		out.WriteString(line(name) + ":" + line(shelves[name]) + comma(i, len(names)))
	}
	out.WriteString("},\"cases\":[\n")
	seen, by := map[string]bool{}, map[string]int{}
	for i, c := range j.cases {
		if seen[c.Name] {
			t.Errorf("two cases are called %q", c.Name)
		}
		seen[c.Name] = true
		by[c.Does]++
		by[c.Want.No]++
		out.WriteString(line(c) + comma(i, len(j.cases)))
	}
	out.WriteString("]}\n")
	t.Logf("%d cases, %d KB: %v", len(j.cases), out.Len()/1000, by)
	if len(j.cases) < 500 {
		t.Errorf("there are %d cases, and 500 are promised", len(j.cases))
	}
	asGiven(t, judgeFile, out.Bytes())
}

// asGiven holds what is worked out now to what the file says, or writes it.
func asGiven(t *testing.T, name string, now []byte) {
	t.Helper()
	at := filepath.FromSlash(name)
	if *update {
		if err := os.WriteFile(at, now, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	was, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	was = bytes.ReplaceAll(was, []byte("\r\n"), []byte("\n"))
	a, b := strings.Split(string(was), "\n"), strings.Split(string(now), "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			t.Fatalf("%s, line %d, is\n%.1500s\nand now it would be\n%.1500s\nIf the rule was meant to change, write the file afresh (-update), and have js/judge.js do the same.", name, i+1, a[i], b[i])
		}
	}
	if len(a) != len(b) {
		t.Fatalf("%s has %d lines, and now it would have %d", name, len(a), len(b))
	}
}

func comma(i, n int) string {
	if i == n-1 {
		return "\n"
	}
	return ",\n"
}
