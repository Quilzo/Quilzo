// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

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
