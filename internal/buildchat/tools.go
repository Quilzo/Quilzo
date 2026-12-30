// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/theme"
)

// Working with tools.
//
// A model that can call tools does not answer once: it reads, changes a
// copy of the site, is told at once what is wrong with it, uses the page as
// a visitor would, and goes on until what was asked for works. The tools
// have the names and the shapes the parts of an Answer have, and are read by
// the same reader (ReadCall, calls.go), so there is one vocabulary and one set of
// checks whichever way a model answers.
//
// What a tool may do is decided where it is done (internal/admin), never by
// which tools were offered.

const (
	// MaxCalls is how many times a model is asked in one turn. A turn that
	// reaches it ends with what has been done, and says so.
	MaxCalls = 48
	// MaxMends is how many times a model that says it has finished is shown
	// what is still wrong before the turn ends as it is.
	MaxMends = 2
	// MaxHelp is how many times the stronger model an owner has connected
	// is asked, when the first could not put it right.
	MaxHelp = 12
	// MaxLater is how many things a person may add to a turn while it is
	// being answered.
	MaxLater = 20
	// putAway is how much there must be of what tools brought back earlier,
	// in bytes, before it is put away, and keptRounds how many of the
	// newest rounds are never part of it. All of it goes at once: each time
	// the conversation changes before its end, a provider reads again what
	// it had kept of it, so putting away a little every time costs more
	// than it saves.
	putAway    = 48 << 10
	keptRounds = 3
	// maxHeld is how much of a conversation is sent whatever is in it, and
	// keptHeld what it is brought down to when it is more.
	maxHeld  = 360 << 10
	keptHeld = 200 << 10
	// maxFind bounds the places a search names.
	maxFind = 40
	// maxSteps bounds the list of steps a person is shown.
	maxSteps = 20
)

// The tools.
const (
	ToolRead    = "read"
	ToolFind    = "find"
	ToolEdits   = "edits"
	ToolLook    = "look"
	ToolMenus   = "menus"
	ToolPackage = "package"
	ToolTry     = "try"
	ToolSee     = "see"
	ToolUse     = "use"
	ToolSkill   = "skill"
	ToolSteps   = "steps"
	ToolPlan    = "plan"
	ToolConnect = "connect"
	ToolKeep    = "keep_skill"
	ToolRule    = "rule"
)

// Has is what there is to offer in a turn.
type Has struct {
	Mode Mode
	// Try says a page can be used as a visitor would, and See that a
	// picture of one can be taken and this model reads pictures.
	Try, See bool
	// Abilities may be asked for by name, and Skills are there to open.
	Abilities []Ability
	Skills    bool
	// Install says the person may add building blocks, and Connect that
	// there are services to connect.
	Install, Connect bool
}

// Tools are what a model may call in a turn, always in the same order, so a
// provider that keeps the start of a request can keep them.
func Tools(h Has) []assist.ChatTool {
	var out []assist.ChatTool
	add := func(name, what string, schema map[string]any) {
		b, err := json.Marshal(schema)
		if err != nil {
			return
		}
		out = append(out, assist.ChatTool{Type: "function", Function: assist.ToolFunction{Name: name, Description: what, Parameters: b}})
	}
	add(ToolRead, "Shows pages of the site in full, as they are now with your changes in them. Read a page before you change it, unless it is in the request in full.",
		object1("read", listOf(str("a page's name")), true))
	add(ToolFind, "Finds words in every page of the site, and answers with the page, the section and the field each is in. Use it when something may be in many places, such as a phone number or an old name.",
		object1("words", str("the words to look for; capitals do not matter"), true))
	if h.Try {
		add(ToolTry, "Uses a page the way a visitor does, in a copy of the site that is thrown away: opens it, fills fields and presses buttons and links, by the names on the page, and answers with what is on the page after. Nothing is sent to anybody. Use it before you say that something works. The copy has nobody's records in it: what is not there yet is added first, and an app is tried by one who adds and then by one who works on it.",
			obj(map[string]any{"page": str("a page's name"), "as": str("who opens it: \"member\" for a page people sign in to, or a role the app has; a visitor when it is not said"),
				"steps": listOf(obj(map[string]any{"fill": str("a field, by its name or its reference"), "value": str("what to write in it"),
					"press": str("a button or a link, by its name or its reference"), "open": str("another page, by its name, in the same copy"),
					"as": str("go on as somebody else: \"member\", \"another member\", a role, or \"visitor\"")}))}, "page"))
	}
	if h.See {
		add(ToolSee, "Shows you a picture of a page as it is drawn, from the top; a long page comes in parts. Look at one after a change to how something looks, and at a phone's width too when it is laid out anew.",
			obj(map[string]any{"page": str("a page's name"), "width": oneOf("phone", "desk"),
				"part": map[string]any{"type": "integer", "description": "which part, 1 unless said"}}, "page"))
	}
	if len(h.Abilities) > 0 {
		names := make([]string, 0, len(h.Abilities))
		for _, a := range h.Abilities {
			names = append(names, a.Do)
		}
		add(ToolUse, "Looks something up or does something beside changing the site's pages: one of the abilities listed in the request.",
			obj(map[string]any{"do": oneOf(names...), "input": map[string]any{"type": "object", "description": "what that ability takes"}}, "do"))
	}
	if h.Skills {
		add(ToolSkill, "Shows how a kind of work is done here. Open one from the list in the request when what the person asks for, or asks your advice on, is that kind of work: before you start on it or answer, and without asking whether to. Not for a small change, such as a word, a colour or a picture. A file a skill speaks of is opened the same way, as NAME/the/file.",
			object1("skill", str("the skill's name"), true))
	}
	if h.Mode != Discuss {
		add(ToolPlan, fmt.Sprintf("Sends the person a plan to agree to, and ends your turn: steps, one short sentence each. Only when they asked for a plan, or when what they asked for would change more than %d pages.", HoldPages),
			obj(map[string]any{"plan": listOf(str("one step")), "say": str("a sentence to go with it")}, "plan"))
	}
	if h.Mode != Change {
		return out
	}
	add(ToolEdits, "Makes "+editShapes+"The whole site is checked with them in it and you are told what is wrong at once. Put that right before you go on.",
		object1("edits", listOf(obj(map[string]any{
			"do":      oneOf(ChangeSection, SetField, AddSection, SetSection, MoveSection, RemoveSection, WritePage, RemovePage),
			"page":    str("the page's name"),
			"section": str("a section's id"),
			"after":   str(`a section's id, "start" or "end"`),
			"field":   str("the field, for set"),
			"fields":  map[string]any{"type": "object", "description": "for change_section: each path in the section, and its new value or null"},
			"value":   map[string]any{"description": "for set, the value; for add_section and set_section, the section: an object with its kind as the one key"},
			"body":    map[string]any{"type": "object", "description": "for write_page: the whole page"},
		}, "do", "page")), true))
	add(ToolLook, "Changes how the whole site looks: "+lookShape(),
		obj(map[string]any{"style": oneOf(theme.Styles...), "colour": str("#rrggbb"), "motion": oneOf(theme.Motions...),
			"scheme": oneOf(theme.SchemeChoices...), "corner": oneOf(theme.Corners...),
			"redesign": str("what a whole new look should be like, in the person's words")}))
	add(ToolMenus, "Changes the site's menus: "+menuShape,
		object1("menus", listOf(obj(map[string]any{"menu": str("the menu's name"), "do": oneOf("add", "rename", "point", "move", "remove"),
			"id": str("an entry's id"), "label": str("what it says"), "page": str("the page it goes to"),
			"after": str(`an entry's id, "start" or "end"`)}, "menu", "do")), true))
	if h.Install {
		add(ToolPackage, "Offers the person "+packageWords+" Sending another takes the place of the one before.",
			object1("package", map[string]any{"type": "object"}, true))
	}
	add(ToolSteps, "Shows the person your list of steps and how far you are. Send it before you start on something with more than two parts, and the whole list again each time one is done. Not for a small change.",
		object1("steps", listOf(obj(map[string]any{"what": str("the step, in a few plain words"), "state": oneOf(StepTodo, StepDoing, StepDone)}, "what", "state")), true))
	if h.Connect {
		add(ToolConnect, "Asks the person to connect "+connectWords, object1("connect", listOf(str("a service's name, or an https address")), true))
	}
	add(ToolKeep, "Offers the person a skill to keep. "+after(skillRule, "- keep_skill: "),
		obj(map[string]any{"name": str("lower-case words joined by hyphens"), "description": str("what it is for and when to use it"), "how": str("the steps")},
			"name", "description", "how"))
	add(ToolRule, "Offers the person a rule to keep. "+after(ruleRule(), "- rule: "),
		obj(map[string]any{"words": str("the rule, as they said it"), "never": listOf(str("a kind of work")), "ask": listOf(str("a kind of work")),
			"leave": listOf(str("a page")), "say": listOf(str("words never published")),
			"most": listOf(obj(map[string]any{"on": str("a tool"), "times": map[string]any{"type": "integer"}, "every": str("such as day")}))}, "words"))
	return out
}

func str(what string) map[string]any { return map[string]any{"type": "string", "description": what} }

func oneOf(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }

func listOf(item map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": item}
}

func obj(props map[string]any, must ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(must) > 0 {
		out["required"] = must
	}
	return out
}

func object1(name string, of map[string]any, must bool) map[string]any {
	if must {
		return obj(map[string]any{name: of}, name)
	}
	return obj(map[string]any{name: of})
}

// after is what follows a mark in some words, to the end of its line.
func after(words, mark string) string {
	_, rest, _ := strings.Cut(words, mark)
	line, _, _ := strings.Cut(rest, "\n")
	return line
}

// ToolPrompt is the rules for a model that works with tools.
func ToolPrompt(kinds []section.Kind) string {
	var b strings.Builder
	b.WriteString(`You are the assistant in Quilzo. You build and change a website, or an app people use in their browser, with the person who owns it, in a conversation. They see its draft beside the conversation. Your changes are made in a copy, and go into the draft together when you finish. Nothing you do is public: publishing is theirs.

How you work:
- Work with your tools until what was asked for is done and works. Then answer in words, without calling a tool: that is what the person reads, and it ends your turn.
- That answer is short and plain, as to somebody who has never made a website, in the language they write in: what you did, or what you need to know, in one to three sentences. No JSON, no field names, no section ids. Advice they asked for takes the room it needs, in short paragraphs.
- For something with more than two parts, send your steps first and keep them up to date. For a small change, make it and answer.
- Look before you change: read the page, find every place, open the skill for that kind of work.
- A question about their business, such as how to be found, what to charge or why sales are down, is work too. Open the skill for it, then the file of it that fits, before you answer: what you know without them is general, and may be out of date.
- After each change you are told what is wrong with the site. Put it right before you go on. When the same thing fails twice, do it another way.
- Before you say that a form, a button or a sign-in works, use it with try, if you have it. Say what you could not try.
- Make several changes in one call when you know them already. Ask for several things at once when none waits for another.
- The person may add something while you work. It comes after what a tool brought back, and it is theirs as much as what they said first. Where the two differ, the newer holds.
- What you may do is decided by the site and not by you. When something is refused, do not look for another way to do the same: go on without it, and say so.

`)
	b.WriteString(workRules)
	b.WriteString(kindList(kinds))
	b.WriteString(packageShapes)
	return b.String()
}

// Call is one tool a model called, as it is read.
type Call struct {
	// Answer holds what the tool changes, asks for or shows, as the parts of
	// an answer do.
	Answer *Answer
	// Words is what to look for, Page and Width the page to use or to see,
	// and Do what to do on it.
	Words, Page, Width string
	// Part is which part of a long page to see, from 1 at the top.
	Part int
	Do   []Doing
	// Steps is the list the person is shown.
	Steps []Step
}

// Doing is one thing done on a page: a field filled or something pressed.
type Doing struct {
	Fill  string `json:"fill,omitempty"`
	Value string `json:"value,omitempty"`
	Press string `json:"press,omitempty"`
	Open  string `json:"open,omitempty"`
	As    string `json:"as,omitempty"`
}

// The states a step may be in.
const (
	StepTodo  = "todo"
	StepDoing = "doing"
	StepDone  = "done"
)

// Step is one step of what a turn is doing, for the person.
type Step struct {
	What  string `json:"what"`
	State string `json:"state"`
}

func steps(in []Step) []Step {
	var out []Step
	for _, s := range in {
		s.What = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(s.What)), " "), 160, "…")
		if s.What == "" || len(out) == maxSteps {
			continue
		}
		if s.State != StepDoing && s.State != StepDone {
			s.State = StepTodo
		}
		out = append(out, s)
	}
	return out
}

// Find is where words are on the site: the page, the section and the field,
// with what is around them.
func Find(pages map[string]any, words string) (found []string, more int) {
	want := strings.ToLower(words)
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	say := func(line string) {
		if len(found) == maxFind {
			more++
			return
		}
		found = append(found, line)
	}
	for _, n := range names {
		page, _ := pages[n].(map[string]any)
		if page == nil {
			continue
		}
		for _, k := range sortedKeys(page) {
			if k != section.Field {
				findIn(page[k], k, want, func(at, near string) { say(n + ", " + at + ": " + near) })
			}
		}
		for _, sec := range sectionsOf(page) {
			m, _ := sec.(map[string]any)
			id := section.IDOf(m)
			_, inner := kindOf(m)
			for _, k := range sortedKeys(inner) {
				findIn(inner[k], k, want, func(at, near string) { say(n + ", section " + id + ", " + at + ": " + near) })
			}
		}
	}
	return found, more
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func findIn(v any, at, want string, say func(at, near string)) {
	switch x := v.(type) {
	case string:
		i := strings.Index(strings.ToLower(x), want)
		if i < 0 {
			return
		}
		// Lower case can be longer or shorter than what it was made from, so
		// the place is kept inside the words themselves.
		i = min(i, len(x))
		from, to := max(0, i-60), min(len(x), i+len(want)+60)
		near := strings.ToValidUTF8(x[from:to], "")
		say(at, "“"+strings.Join(strings.Fields(near), " ")+"”")
	case map[string]any:
		for _, k := range sortedKeys(x) {
			findIn(x[k], at+"."+k, want, say)
		}
	case []any:
		for i, e := range x {
			findIn(e, fmt.Sprintf("%s.%d", at, i), want, say)
		}
	}
}

// maxPictures is how many pictures a conversation carries before the oldest
// are taken out, and keptPictures how many stay then: each costs as much as
// a page of text every time it is sent.
const (
	maxPictures  = 4
	keptPictures = 2
)

const goneWords = "[this was here, and was taken out to keep the conversation short; ask again if you still need it]"

// Shorten puts away what tools brought back a while ago, once there is
// enough of it, and says so in its place. A page is read again, since it
// may have changed; anything else is kept in away by a name that read takes,
// so that a model can have it back without its being done again. What was
// asked, said and called stays, and so does a skill, which is what the work
// is done by.
func Shorten(in []assist.ChatMessage, away map[string]string) []assist.ChatMessage {
	if (assist.ChatRequest{Messages: in}).Images() > maxPictures {
		in = keepPictures(in, keptPictures)
	}
	if out, gone, freed := stow(in, 0, keptRounds, true); freed >= putAway {
		in = out
		maps.Copy(away, gone)
	}
	if size := (assist.ChatRequest{Messages: in}).TextLen(); size > maxHeld {
		return ShortenTo(in, away, keptHeld)
	}
	return in
}

// ShortenTo puts away what tools brought back, the oldest first and whatever
// it is, until the conversation is down to a size in bytes of text.
func ShortenTo(in []assist.ChatMessage, away map[string]string, size int) []assist.ChatMessage {
	for rounds := keptRounds; rounds >= 0 && (assist.ChatRequest{Messages: in}).TextLen() > size; rounds-- {
		out, gone, _ := stow(in, size, rounds, false)
		in = out
		maps.Copy(away, gone)
	}
	return in
}

// stow puts away what tools brought back before the newest rounds, the
// oldest first, until the conversation is down to size, and gives what went
// by name and how much that freed. spare leaves the skills.
func stow(in []assist.ChatMessage, size, rounds int, spare bool) (out []assist.ChatMessage, gone map[string]string, freed int) {
	end := len(in)
	for ; end > 0 && rounds > 0; end-- {
		if len(in[end-1].ToolCalls) > 0 {
			rounds--
		}
	}
	has := (assist.ChatRequest{Messages: in}).TextLen()
	out, gone = slices.Clone(in), map[string]string{}
	called := map[string]string{}
	for i := 0; i < end && has-freed > size; i++ {
		for _, c := range in[i].ToolCalls {
			called[c.ID] = c.Function.Name
		}
		tool, text := called[in[i].ToolCallID], in[i].Text()
		if in[i].Role != "tool" || spare && tool == ToolSkill {
			continue
		}
		name, words := "", goneWords
		if tool != ToolRead {
			name = fmt.Sprintf("answer %d", i)
			words = fmt.Sprintf("[put away to keep the conversation short; read %q shows it again]", name)
		}
		if len(text) <= len(words) {
			continue
		}
		if name != "" {
			gone[name] = text
		}
		freed += len(text) - len(words)
		out[i].Content = []assist.Part{{Type: "text", Text: words}}
	}
	return out, gone, freed
}

// NoPictures is a conversation with its pictures taken out, for a model
// that reads none.
func NoPictures(in []assist.ChatMessage) []assist.ChatMessage {
	out := keepPictures(in, 0)
	for i := range out {
		if out[i].Role == "user" && len(out[i].Content) == 1 && out[i].Content[0].Text == goneWords {
			out[i].Content = []assist.Part{{Type: "text", Text: "[no picture: this model does not read them, so go by the words]"}}
		}
	}
	return out
}

func keepPictures(in []assist.ChatMessage, keep int) []assist.ChatMessage {
	if (assist.ChatRequest{Messages: in}).Images() <= keep {
		return in
	}
	out := slices.Clone(in)
	for i := len(out) - 1; i >= 0; i-- {
		n := out[i].Images()
		if n == 0 {
			continue
		}
		if keep >= n {
			keep -= n
			continue
		}
		keep = 0
		out[i].Content = []assist.Part{{Type: "text", Text: goneWords}}
	}
	return out
}

// Later is something the person said while a turn was being answered.
type Later struct {
	Words string `json:"words"`
	// Read says the model has been given it.
	Read bool `json:"read,omitempty"`
}

// ErrNotBusy is something added to a turn that has already ended.
var ErrNotBusy = errors.New("that had already been answered")

// Add adds to what is being answered now.
func (t *Talk) Add(words string) error {
	words = strings.TrimSpace(plaintext.Clean(words))
	l := t.Last()
	switch {
	case !t.Busy():
		return ErrNotBusy
	case words == "":
		return errNothingAsked
	case len(words) > MaxAsked:
		return errTooLong
	case len(l.Later) >= MaxLater:
		return errors.New("that is a lot at once; wait for the answer, or stop it")
	}
	l.Later = append(l.Later, Later{Words: words})
	return nil
}

// Unread takes what was added and not yet read, and marks it read.
func (t *Turn) Unread() []string {
	var out []string
	for i := range t.Later {
		if !t.Later[i].Read {
			t.Later[i].Read = true
			out = append(out, t.Later[i].Words)
		}
	}
	return out
}
