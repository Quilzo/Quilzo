// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// Shelf is one list that the people of a web app share while it is online, as
// the letterbox is told of it: what a record holds, and who may do what with
// which of its fields. The rules are worked out here, by whoever knows them
// (internal/memberdata, internal/board), and are only compared there
// (js/judge.js). testdata/judge.json holds both to the same answers.
//
// Whoever is not named in one of the tables may not. Somebody is "owner" of
// what they wrote, "member" with an account, "role:NAME" with a role, and
// "visitor" whoever they are. See holds "total" besides, which is nobody: the
// fields that are in the totals people see who may not read the records.
type Shelf struct {
	Title string `json:"title"`
	// Mark is the rule in a word. A page that showed another one shows the new
	// sentence before anything is kept.
	Mark   string              `json:"mark"`
	Fields []ShelfField        `json:"fields"`
	See    map[string][]string `json:"see"`
	Add    map[string][]string `json:"add"`
	Change map[string][]string `json:"change"`
	Decide map[string][]string `json:"decide"`
	// Weighed is what a decision is about: when one of these says something
	// else, the decision goes.
	Weighed []string `json:"weighed"`
	// Each is how many records one member keeps, and Most how many all do.
	Each int `json:"each"`
	Most int `json:"most"`
	// Days is how long one is kept after it last changed, 0 until its owner
	// deletes it.
	Days int `json:"days"`
	// Hold has somebody look at one before others see it, Sign shows whose it
	// is, Erase lets its owner delete it, and Log keeps what it said before.
	Hold  bool       `json:"hold"`
	Sign  bool       `json:"sign"`
	Erase bool       `json:"erase"`
	Log   bool       `json:"log"`
	Room  *ShelfRoom `json:"room"`
}

// ShelfField is one field: its name, its kind, whether it has to be filled in,
// and the most letters it takes.
type ShelfField struct {
	N   string `json:"n"`
	K   string `json:"k"`
	Req int    `json:"req"`
	Max int    `json:"max"`
	// Of is what there is to choose, or the kinds of file it takes.
	Of []string `json:"of"`
	// In is the shelf whose records it names.
	In   string     `json:"in"`
	When *ShelfWhen `json:"when"`
	// By is "place" for a line that is a latitude and a longitude.
	By string `json:"by,omitempty"`
	// From are the fields it is worked out from, which whoever reads it reads.
	From []string `json:"from,omitempty"`
}

// ShelfWhen is the answer a field is asked on: an earlier choice, or a box that
// is ticked where Is is empty.
type ShelfWhen struct {
	N  string `json:"n"`
	Is string `json:"is"`
}

// ShelfRoom is how many places there are, as memberdata.Places says it.
type ShelfRoom struct {
	Most   int                 `json:"most"`
	Per    []string            `json:"per"`
	Of     string              `json:"of"`
	Unless map[string][]string `json:"unless"`
}

const (
	// KindPost is the kind of field that holds what somebody wrote on a board,
	// cleaned as a board cleans it (board.CleanBody).
	KindPost = "post"

	mostRecords = 5000
	// mostPlaced is how many there are where places are counted: when the rule
	// changes they are all counted again in one step.
	mostPlaced = 1000
	// mostPosts is how many posts one person has on a board.
	mostPosts = 200
)

// ShelfOf is a collection kept for members as a shelf.
func ShelfOf(c *memberdata.Collection) (Shelf, error) {
	if err := c.Validate(); err != nil {
		return Shelf{}, err
	}
	s := Shelf{Title: c.Title, See: map[string][]string{}, Add: map[string][]string{}, Change: map[string][]string{},
		Decide: map[string][]string{}, Weighed: list(c.Weighed()), Each: c.Limit(), Most: mostRecords,
		Hold: c.Review, Sign: c.Signed, Erase: c.OwnerDeletes(), Log: c.Keeps()}
	if !c.UntilErased {
		s.Days = int(c.Retention().Hours() / 24)
	}
	for _, fl := range c.Fields {
		s.Fields = append(s.Fields, shelfField(c, fl))
	}
	who := []memberdata.Who{{Kind: memberdata.Owner}, {Kind: memberdata.Anyone}, {Kind: memberdata.Member}}
	for _, r := range c.Roles() {
		who = append(who, memberdata.Who{Kind: memberdata.Role, Name: r})
	}
	for _, w := range who {
		name := memberdata.OnlineName(w.String())
		for may, table := range map[string]map[string][]string{memberdata.Read: s.See, memberdata.Create: s.Add,
			memberdata.Change: s.Change, memberdata.Approve: s.Decide} {
			if fields := c.FieldsFor(w, may); len(fields) > 0 {
				table[name] = fields
			}
		}
	}
	if fields := c.Totalled(true); len(fields) > 0 {
		s.See[memberdata.Total] = fields
	}
	if p := c.Places; p != nil {
		s.Most = mostPlaced
		s.Room = &ShelfRoom{Most: p.Most, Per: list(p.Per), Of: p.Of, Unless: p.Unless}
	}
	s.Mark = s.mark(c.Told())
	return s, nil
}

func shelfField(c *memberdata.Collection, fl form.Field) ShelfField {
	out := ShelfField{N: fl.Name, K: string(fl.Kind), Of: list(fl.Choices), In: fl.In}
	if fl.Required {
		out.Req = 1
	}
	if w := fl.When; w != nil {
		out.When = &ShelfWhen{N: w.Field, Is: w.Is}
	}
	switch fl.Kind {
	case form.File:
		out.Of = fl.Takings()
	case form.Formula:
		out.From = c.From(fl.Name)
	default:
		out.Max = form.MaxValue
	}
	if fl.By == memberdata.ByPlace {
		out.By = fl.By
	}
	return out
}

// BoardShelf is a board as a shelf: a post says which page it is under and what
// it says. Of the page's field, the pages that show the board, is for whoever
// knows the pages to fill in. open is that anybody may make an account: then
// every post waits until somebody has looked at it.
func BoardShelf(b board.Board, open bool) Shelf {
	both := []string{"page", "body"}
	s := Shelf{Title: b.Title,
		Fields: []ShelfField{{N: "page", K: string(form.Choice), Req: 1, Max: form.MaxValue, Of: []string{}},
			{N: "body", K: KindPost, Req: 1, Max: b.Limit(), Of: []string{}}},
		See:    map[string][]string{memberdata.Owner: both, memberdata.OnlineVisitor: both, memberdata.Member: both},
		Add:    map[string][]string{memberdata.Owner: both},
		Change: map[string][]string{memberdata.Owner: {"body"}},
		Decide: map[string][]string{}, Weighed: []string{}, Each: mostPosts, Most: mostRecords,
		Hold: b.Moderation == "pre" || open, Sign: true, Erase: true,
		Room: &ShelfRoom{Most: board.MaxPerThread, Per: []string{"page"}}}
	if b.Closed {
		s.Add = map[string][]string{}
	}
	s.Mark = s.mark("")
	return s
}

// BoardName is what the shelf of a board is called. No list can be called so:
// the names of those have no dash in them.
func BoardName(name string) string { return "board-" + name }

// mark is the rule and what people are told of it, in a word.
func (s Shelf) mark(told string) string {
	s.Mark = ""
	b, _ := json.Marshal(s) // words and numbers, which always encode
	sum := sha256.Sum256(append(append(b, '\n'), told...))
	return hex.EncodeToString(sum[:])[:16]
}

// Wider says who may read a field by this rule who may not by was: "member
// amount". Somebody has to say that this is right before it goes online.
func (s Shelf) Wider(was Shelf) []string {
	var out []string
	for who, fields := range s.See {
		for _, f := range fields {
			if !slices.Contains(was.See[who], f) {
				out = append(out, who+" "+f)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Within is the shelf without what by takes away from anybody: a rule that
// gives something to one and takes it from another takes at once, and gives
// when somebody has agreed. Where nothing goes it is the same, mark and all.
func (s Shelf) Within(by Shelf) Shelf {
	out := s
	less := func(mine, theirs map[string][]string) map[string][]string {
		left := map[string][]string{}
		for who, fields := range mine {
			fields = slices.DeleteFunc(slices.Clone(fields), func(f string) bool { return !slices.Contains(theirs[who], f) })
			if len(fields) > 0 {
				left[who] = fields
			}
		}
		return left
	}
	out.See, out.Add, out.Change, out.Decide = less(s.See, by.See), less(s.Add, by.Add), less(s.Change, by.Change), less(s.Decide, by.Decide)
	out.Fields = slices.DeleteFunc(slices.Clone(s.Fields), func(f ShelfField) bool {
		return !slices.ContainsFunc(by.Fields, func(x ShelfField) bool { return x.N == f.N })
	})
	out.Hold, out.Erase = s.Hold || by.Hold, s.Erase || by.Erase
	if out.mark("") == s.mark("") {
		return s
	}
	out.Mark = out.mark(s.Mark)
	return out
}
