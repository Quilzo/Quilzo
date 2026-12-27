// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package buildchat is a conversation that changes a site: what a person
// asked for, what a model answered, what that did to the draft, and how to
// take it back.
//
// # What it is the answer to
//
// The assistant took one instruction and forgot it. "Make the heading
// shorter" meant describing the page again, and there was nothing to go back
// to when an answer was wrong. Building with a model is a conversation: each
// turn stands on the ones before it, and most turns are small.
//
// # The model answers with edits, and this applies them
//
// A model asked for whole pages rewrites whole pages, and the part of a
// rewrite nobody asked for is the part nobody notices. So an answer is a
// list of small edits (edit.go), each naming a page and a section, applied
// to a copy of the draft by code that knows what a section is. An edit that
// does not fit is left out and said, and the rest still stand.
//
// # What changed is worked out, never quoted
//
// The list of changes a person reads is the difference between the two
// versions (changes.go). A model's account of its own work is a sentence it
// wrote; the difference is what happened.
//
// # Every answer is untrusted input
//
// The model reads pages anybody may have written, so what it answers with is
// held to what the person asking may do, and to nothing it says about
// itself: the caller asks each page's permission again when an answer
// arrives, writes only to the draft, and publishes nothing. When the person
// pointed at a place, edits anywhere else are refused here (Limits.Only).
package buildchat

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provenance"
)

// Bounds. A conversation is something a person reads back, and a model's
// answer is something a person reads before believing.
const (
	// MaxTurns is how long one conversation may get. Past it a new one is
	// started, which costs nothing: the site is what carries on.
	MaxTurns = 300
	// MaxAsked bounds one thing a person says, in bytes.
	MaxAsked = 6000
	// MaxSay bounds what is kept of what a model says back.
	MaxSay = 8000
	// MaxEdits bounds the edits in one answer.
	MaxEdits = 150
	// MaxPlan bounds the steps of a plan.
	MaxPlan = 20
	// MaxMarks bounds the places pointed at in one turn.
	MaxMarks = 8
	// MaxTitle bounds a conversation's name.
	MaxTitle = 80
	// HoldPages is how many pages one answer may change before it waits for
	// a person to look at it first, unless they agreed a plan for it.
	HoldPages = 8
)

// Mode is what a person wants from a turn.
type Mode string

const (
	// Change changes the draft.
	Change Mode = "change"
	// Discuss answers in words and changes nothing.
	Discuss Mode = "discuss"
	// Plan answers with the steps it would take, and waits.
	Plan Mode = "plan"
)

// Modes are the modes, in the order a screen offers them.
var Modes = []Mode{Change, Plan, Discuss}

// Valid reports whether m is a mode.
func (m Mode) Valid() bool { return m == Change || m == Discuss || m == Plan }

// State is where a turn has got to.
type State string

const (
	// Working is a turn whose answer has not come yet.
	Working State = "working"
	// Said is an answer in words: a discussion, a question, or a change
	// that turned out to need none.
	Said State = "said"
	// Planned is a plan waiting for a person to agree to it.
	Planned State = "planned"
	// Held is a change waiting for a person to look before it is written.
	Held State = "held"
	// Done is a change in the draft.
	Done State = "done"
	// Undone is a change taken back out of the draft.
	Undone State = "undone"
	// Dropped is a change that was held and not wanted.
	Dropped State = "dropped"
	// Failed is a turn that ended without an answer that could be used.
	Failed State = "failed"
	// Stopped is a turn a person stopped, or a restart did.
	Stopped State = "stopped"
)

// Talk is one conversation.
type Talk struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Owner is whose conversation it is. Nobody else is shown it: what a
	// person says while working something out is not a site's content.
	Owner   string    `json:"owner"`
	Started time.Time `json:"started"`
	Changed time.Time `json:"changed"`
	// ShowFirst holds every change until the person has looked at it.
	ShowFirst bool   `json:"show_first,omitempty"`
	Turns     []Turn `json:"turns"`
}

// Turn is one thing asked and what came of it.
type Turn struct {
	N     int       `json:"n"`
	At    time.Time `json:"at"`
	Mode  Mode      `json:"mode"`
	Asked string    `json:"asked"`
	// Page is the page that was on the screen beside the conversation, which
	// is what "this page" means.
	Page  string `json:"page,omitempty"`
	Marks []Mark `json:"marks,omitempty"`
	// Anywhere lets a change reach beyond what was pointed at.
	Anywhere bool `json:"anywhere,omitempty"`
	// Brought is a design they brought with it, to be followed. Only the
	// newest in a conversation keeps its picture.
	Brought *feature.OwnDesign `json:"brought,omitempty"`
	// Agreed is the turn whose plan this one carries out, 0 for none.
	Agreed int `json:"agreed,omitempty"`
	// Later is what the person added while it was being answered.
	Later []Later `json:"later,omitempty"`

	State State  `json:"state"`
	Step  string `json:"step,omitempty"`
	// Ended is when the answer had come and been dealt with.
	Ended time.Time `json:"ended,omitzero"`
	Model string    `json:"model,omitempty"`
	Say   string    `json:"say,omitempty"`
	Plan  []string  `json:"plan,omitempty"`
	// Steps is what it is doing, part by part, while it is being answered
	// and as it was left.
	Steps []Step `json:"steps,omitempty"`

	// Changes is the difference this turn made, worked out from the two
	// versions. LeftOut is what the model asked for and did not get.
	Changes []PageChange `json:"changes,omitempty"`
	LeftOut []string     `json:"left_out,omitempty"`
	// Why is why a held change is held.
	Why []string `json:"why,omitempty"`
	// Before and After are the draft's commits either side of the change,
	// and Back the one that took it out again.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Back   string `json:"back,omitempty"`
	// Marked is what the record of who wrote each page said before this
	// turn, so that taking the turn back puts the page's own record back.
	// A page with no record is there with an empty one.
	Marked map[string]provenance.Record `json:"marked,omitempty"`
	// Pages are the pages as a held change would write them; a nil page is
	// one it would take out. Base is the commit they were worked out from.
	Pages map[string]any `json:"pages,omitempty"`
	Base  string         `json:"base,omitempty"`

	// Did is what was looked up or done for it, Run the run that did, and
	// Waits what the person is being asked before it goes on. Class is the
	// class of the data it read (internal/dataclass): what was said of it is
	// sent to no model that does not accept that.
	Did   []Did           `json:"did,omitempty"`
	Run   string          `json:"run,omitempty"`
	Waits *Waits          `json:"waits,omitempty"`
	Class dataclass.Class `json:"class,omitempty"`

	// Skills are the skills it was done by, and Keep one written in it for
	// the person to turn on.
	Skills []string `json:"skills,omitempty"`
	Keep   *Kept    `json:"keep,omitempty"`
	// Rule is a rule written in it for the person to keep.
	Rule *KeptRule `json:"rule,omitempty"`

	// Connect is the services what was asked for needs, and Went says the
	// conversation has gone on from here since they were connected.
	Connect []Wanted `json:"connect,omitempty"`
	Went    bool     `json:"went,omitempty"`

	Look  *LookChange  `json:"look,omitempty"`
	Menus *MenusChange `json:"menus,omitempty"`
	Offer *Offer       `json:"offer,omitempty"`

	// Found is what the checks said about the site with this change in it,
	// Checked how many pages were opened as a visitor would, and Drawn that
	// they were drawn at the width of a computer and of a phone.
	Found   []Finding `json:"found,omitempty"`
	Checked int       `json:"checked,omitempty"`
	Drawn   bool      `json:"drawn,omitempty"`
	// Tried is the pages that were used as a visitor would use them: fields
	// filled, buttons pressed.
	Tried []string `json:"tried,omitempty"`
	// Mended says the checks found something and the model put it right
	// before anything was written, and Helper is the other, stronger model
	// that was asked to when the first could not.
	Mended bool   `json:"mended,omitempty"`
	Helper string `json:"helper,omitempty"`

	// Asks is how many times a model was asked, the tokens it used, and
	// what they cost, in millionths of the gateway's currency, where their
	// price is known.
	Asks      int   `json:"asks,omitempty"`
	TokensIn  int   `json:"tokens_in,omitempty"`
	TokensOut int   `json:"tokens_out,omitempty"`
	Cost      int64 `json:"cost,omitempty"`

	Problem string `json:"problem,omitempty"`
}

// Wanted is a service to connect: one with a button here, by its name, or
// one at an address the person gave.
type Wanted struct {
	Name    string `json:"name,omitempty"`
	Title   string `json:"title"`
	What    string `json:"what,omitempty"`
	Address string `json:"address,omitempty"`
}

// MaxConnect is how many services one turn asks for.
const MaxConnect = 3

// Finding is one thing a check said.
type Finding struct {
	Page   string `json:"page,omitempty"`
	Detail string `json:"detail"`
	// Blocks says the site cannot be published with it.
	Blocks bool `json:"blocks,omitempty"`
	// Left says a model was asked to put it right, and it is as it was.
	Left bool `json:"left,omitempty"`
}

// Unfinished is what is still wrong that a model was asked to put right,
// whatever it says of its own work.
func (t Turn) Unfinished() []string {
	var out []string
	for _, f := range t.Found {
		if f.Left {
			out = append(out, strings.TrimPrefix(f.Page+": "+f.Detail, ": "))
		}
	}
	return out
}

// LookChange is a change to how the site looks. It reaches visitors with
// the next publish, as every change to the design does.
type LookChange struct {
	Look   Look              `json:"look"`
	Before map[string]string `json:"before,omitempty"`
	After  map[string]string `json:"after,omitempty"`
	Words  []string          `json:"words,omitempty"`
	// Design is a whole look that was decided, and LayerBefore and
	// LayerAfter the site's style layer either side of it.
	Design      *feature.Design `json:"design,omitempty"`
	LayerBefore string          `json:"layer_before,omitempty"`
	LayerAfter  string          `json:"layer_after,omitempty"`
}

// MenusChange is a change to the site's menus. Visitors see a menu as soon
// as it is saved, so one that would change what they see now waits.
type MenusChange struct {
	Edits  []MenuEdit `json:"edits"`
	Words  []string   `json:"words,omitempty"`
	Before string     `json:"before,omitempty"`
	After  string     `json:"after,omitempty"`
	// Waits says it is waiting for a person, and Done that it was made.
	Waits bool `json:"waits,omitempty"`
	Done  bool `json:"done,omitempty"`
}

// Offer is a package of the site's own building blocks: a form, a kind of
// record, bookings, a chatbot, or a whole site. It is installed under the
// approvals any package has, and never by the conversation.
type Offer struct {
	Title    string   `json:"title"`
	Purpose  string   `json:"purpose,omitempty"`
	Lines    []string `json:"lines,omitempty"`
	Risk     string   `json:"risk,omitempty"`
	Two      bool     `json:"two,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	Body     string   `json:"body"`
	Digest   string   `json:"digest"`
	Site     bool     `json:"site,omitempty"`
	Invalid  string   `json:"invalid,omitempty"`
	Taken    bool     `json:"taken,omitempty"`
	Waiting  string   `json:"waiting,omitempty"`
	Conflict []string `json:"conflict,omitempty"`
	// Reader is the model an administrator has to let read what people send
	// before a job in it can, when there is one, and Whole says it would be
	// sent it with email addresses and telephone numbers in it. Told is what
	// each job is told to do.
	Reader string `json:"reader,omitempty"`
	Whole  bool   `json:"whole,omitempty"`
	Told   []Told `json:"told,omitempty"`
	// Invites says the app is for people who are invited to it.
	Invites bool `json:"invites,omitempty"`
}

// Told is what one job is told to do, in full.
type Told struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Last is the newest turn, nil when there is none.
func (t *Talk) Last() *Turn {
	if len(t.Turns) == 0 {
		return nil
	}
	return &t.Turns[len(t.Turns)-1]
}

// Turn is turn n, nil when there is none.
func (t *Talk) Turn(n int) *Turn {
	if n < 1 || n > len(t.Turns) {
		return nil
	}
	return &t.Turns[n-1]
}

// Busy reports whether an answer is still on its way.
func (t *Talk) Busy() bool {
	l := t.Last()
	return l != nil && l.State == Working
}

var (
	errNothingAsked = errors.New("say what you want")
	errTooLong      = errors.New("that is longer than one message can be; say it in parts")
	// ErrBusy is a turn asked for while another is being answered.
	ErrBusy = errors.New("the assistant is still answering; wait for it, or stop it")
	// ErrFull is a conversation with no room for another turn.
	ErrFull = errors.New("this conversation is as long as one gets; start a new one, and the site carries on from here")
)

// Say adds a turn for something a person said.
func (t *Talk) Say(mode Mode, asked, page string, marks []Mark, agreed int, now time.Time) (*Turn, error) {
	asked = strings.TrimSpace(plaintext.Clean(asked))
	switch {
	case t.Busy():
		return nil, ErrBusy
	case len(t.Turns) >= MaxTurns:
		return nil, ErrFull
	case asked == "":
		return nil, errNothingAsked
	case len(asked) > MaxAsked:
		return nil, errTooLong
	}
	if !mode.Valid() {
		mode = Change
	}
	if len(marks) > MaxMarks {
		marks = marks[:MaxMarks]
	}
	for i := range marks {
		marks[i].N = i + 1
	}
	if t.Title == "" {
		t.Title = titleFrom(asked)
	}
	t.Changed = now
	t.Turns = append(t.Turns, Turn{N: len(t.Turns) + 1, At: now, Mode: mode, Asked: asked,
		Page: page, Marks: marks, Agreed: agreed, State: Working})
	return t.Last(), nil
}

// titleFrom is a conversation's name until somebody gives it one: the
// start of the first thing asked, cut between words.
func titleFrom(asked string) string {
	line, _, _ := strings.Cut(asked, "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= 60 {
		return line
	}
	r := []rune(line)[:60]
	cut := string(r)
	if i := strings.LastIndexByte(cut, ' '); i > 20 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

var reTalkID = lazyre.New(`^[0-9a-f]{16}$`)

// ValidID reports whether id could be a conversation's. A file is named
// after it, so anything else never reaches the disk.
func ValidID(id string) bool { return reTalkID.MatchString(id) }

// NewTalk starts a conversation for somebody.
func NewTalk(owner string, now time.Time) (*Talk, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Talk{ID: hex.EncodeToString(b), Owner: owner, Started: now, Changed: now, Turns: []Turn{}}, nil
}

// Bring puts a design with a turn, and lets go of the pictures brought
// before it: they are large, and a design is followed from one.
func (k *Talk) Bring(t *Turn, o *feature.OwnDesign) {
	if o.Empty() {
		return
	}
	for i := range k.Turns {
		if b := k.Turns[i].Brought; b != nil {
			b.Picture = nil
		}
	}
	t.Brought = o
}

// Shown is the newest design brought to the conversation, nil for none.
func (k *Talk) Shown() *feature.OwnDesign {
	for i := len(k.Turns) - 1; i >= 0; i-- {
		if b := k.Turns[i].Brought; !b.Empty() {
			return b
		}
	}
	return nil
}
