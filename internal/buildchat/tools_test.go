// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
)

func toolNames(h Has) []string {
	var out []string
	for _, tool := range Tools(h) {
		out = append(out, tool.Function.Name)
	}
	return out
}

// everyTool is what a model is offered where there is everything.
var everyTool = Has{Mode: Change, Try: true, See: true, Skills: true, Install: true, Connect: true, Abilities: []Ability{{Do: "site_analytics"}}}

func read(name, args string) (*Call, error) { return ReadCall(Tools(everyTool), name, args) }

// Every tool a model is offered is one its call can be read for, with a
// schema that is an object; and talking or planning offers none that
// changes anything.
func TestEveryToolOfferedCanBeRead(t *testing.T) {
	all := everyTool
	for _, tool := range Tools(all) {
		var schema struct {
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.Function.Parameters, &schema); err != nil || schema.Type != "object" || len(schema.Properties) == 0 {
			t.Errorf("%s: %v %+v", tool.Function.Name, err, schema)
		}
		if _, err := read(tool.Function.Name, `{`); err == nil || !strings.Contains(err.Error(), "cut off") {
			t.Errorf("%s cut off: %v", tool.Function.Name, err)
		}
		if _, err := read(tool.Function.Name, `{}`); errors.Is(err, errNoTool) {
			t.Errorf("%s is offered and not read", tool.Function.Name)
		}
		right := examples[tool.Function.Name]
		if tool.Function.Name == ToolUse {
			right = strings.Replace(right, "the ability's name", "site_analytics", 1)
		}
		if _, err := read(tool.Function.Name, right); err != nil {
			t.Errorf("the example of %s is not right: %v", tool.Function.Name, err)
		}
	}
	if _, err := read("delete_everything", `{}`); !errors.Is(err, errNoTool) {
		t.Errorf("a tool nobody offered: %v", err)
	}
	changes := []string{ToolEdits, ToolLook, ToolMenus, ToolPackage, ToolConnect, ToolKeep, ToolRule}
	for _, mode := range []Mode{Discuss, Plan} {
		all.Mode = mode
		got := toolNames(all)
		for _, c := range changes {
			if slices.Contains(got, c) {
				t.Errorf("%s offers %s", mode, c)
			}
		}
		if slices.Contains(got, ToolPlan) != (mode == Plan) {
			t.Errorf("%s offers %v", mode, got)
		}
	}
	if got := toolNames(Has{Mode: Change}); slices.Contains(got, ToolTry) || slices.Contains(got, ToolSee) || slices.Contains(got, ToolUse) || slices.Contains(got, ToolSkill) {
		t.Errorf("offered with nothing behind them: %v", got)
	}
}

func TestACallIsReadAsItWasMeant(t *testing.T) {
	c, err := read(ToolTry, `{"page":"/contact/","steps":[{"fill":"Name","value":"Ada"},{"press":"Send"}]}`)
	if err != nil || c.Page != "contact" || len(c.Do) != 2 || c.Do[0].Value != "Ada" || c.Do[1].Press != "Send" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = read(ToolSee, `{"page":"/","width":"phone"}`); err != nil || c.Page != "index" || c.Width != "phone" || c.Part != 1 {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = read(ToolEdits, `{"edits":[{"do":"set","page":"index","field":"title","value":"New"}]}`); err != nil || len(c.Answer.Edits) != 1 || c.Answer.Edits[0].Value != "New" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = read(ToolSteps, `{"steps":[{"what":" Look  at it ","state":"doing"},{"what":"","state":"done"},{"what":"Try it","state":"nearly"}]}`); err != nil ||
		!slices.Equal(c.Steps, []Step{{"Look at it", StepDoing}, {"Try it", StepTodo}}) {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = read(ToolTry, `{"page":"book","as":"member","steps":[{"press":"Add"},{"open":"desk","as":"desk"}]}`); err != nil ||
		!slices.Equal(c.Do, []Doing{{As: "member"}, {Press: "Add"}, {Open: "desk", As: "desk"}}) {
		t.Errorf("%+v %v", c, err)
	}
	for _, steps := range []string{`{}`, `{"press":"Send","value":"x"}`, `{"open":"desk","press":"Send"}`, `{"fill":"Name","as":"desk"}`} {
		if c, err := read(ToolTry, `{"page":"index","steps":[`+steps+`]}`); err == nil {
			t.Errorf("%s was read as %+v", steps, c)
		}
	}
	for name, args := range map[string]string{
		ToolTry: `{"page":"index","steps":[{"fill":"Name","press":"Send"}]}`, ToolFind: `{"words":" "}`, ToolSteps: `{"steps":[]}`,
		ToolEdits: `{"pages":["index"]}`, ToolRead: ``, ToolSee: `{"page":"index","height":3}`,
	} {
		if c, err := read(name, args); err == nil {
			t.Errorf("%s %s was read as %+v", name, args, c)
		}
	}
}

func TestWordsAreFoundWhereTheyAre(t *testing.T) {
	pages := map[string]any{
		"index": map[string]any{"title": "Vale Joinery", "sections": []any{
			map[string]any{"id": "s1", "faq": map[string]any{"items": []any{map[string]any{"q": "Do you fit İstanbul doors?", "a": "We fit DOORS of every size."}}}},
		}},
		"about": map[string]any{"title": "About", "description": "Doors since 1984"},
	}
	found, more := Find(pages, "doors")
	if more != 0 || len(found) != 3 || !strings.HasPrefix(found[0], "about, description: ") ||
		!strings.HasPrefix(found[1], "index, section s1, items.0.a: ") || !strings.Contains(found[1], "DOORS of every") {
		t.Errorf("%d more, %q", more, found)
	}
	many := map[string]any{}
	for i := range maxFind + 5 {
		many[strings.Repeat("p", i+1)] = map[string]any{"title": "doors"}
	}
	if found, more = Find(many, "doors"); len(found) != maxFind || more != 5 {
		t.Errorf("%d found, %d more", len(found), more)
	}
}

// round is a model's turn that called a tool, and what came back.
func round(id, tool, answer string) []assist.ChatMessage {
	return []assist.ChatMessage{
		{Role: "assistant", ToolCalls: []assist.ToolCall{{ID: id, Type: "function", Function: assist.FunctionCall{Name: tool, Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: id, Content: []assist.Part{{Type: "text", Text: answer}}}}
}

func words(role, s string) assist.ChatMessage {
	return assist.ChatMessage{Role: role, Content: []assist.Part{{Type: "text", Text: s}}}
}

func size(m []assist.ChatMessage) int { return (assist.ChatRequest{Messages: m}).TextLen() }

// What tools brought back a while ago is put away once there is enough of
// it, all at once, and can be had back; what was asked and said, the skill
// the work is done by and the newest rounds stay. The conversation handed
// over is never changed under whoever holds it.
func TestOldAnswersArePutAway(t *testing.T) {
	big := strings.Repeat("x", 10<<10)
	in := []assist.ChatMessage{words("system", "rules"), words("user", "what I asked")}
	in = append(in, round("a", ToolSkill, "How it is done here. "+big)...)
	in = append(in, round("b", ToolRead, "A page. "+big)...)
	in = append(in, round("c", ToolTry, "Tried it. "+big)...)
	for range keptRounds {
		in = append(in, round("d", ToolUse, "Looked up. "+big)...)
	}
	away := map[string]string{}
	if got := Shorten(in, away); &got[0] != &in[0] || len(away) != 0 {
		t.Error("a conversation with little to put away was changed, which costs what a provider had kept of it")
	}
	for range 5 {
		in = append(in, round("e", ToolUse, "Looked up again. "+big)...)
	}
	was := in[7].Text()
	out := Shorten(in, away)
	if len(out) != len(in) || out[1].Text() != "what I asked" || !strings.HasPrefix(out[3].Text(), "How it is done here") {
		t.Errorf("%d messages, and the wrong things went", len(out))
	}
	if out[5].Text() != goneWords || !strings.Contains(out[7].Text(), `read "answer 7"`) || away["answer 7"] != was || in[7].Text() != was {
		t.Errorf("a page became %q and a try %q; away is %d", out[5].Text(), out[7].Text(), len(away))
	}
	for i := len(in) - 2*keptRounds; i < len(in); i++ {
		if out[i].Text() != in[i].Text() {
			t.Errorf("message %d is one of the newest, and is gone", i)
		}
	}
	if again := Shorten(out, away); &again[0] != &out[0] {
		t.Error("it is put away again at once")
	}

	// One longer than is ever sent comes down whatever is in it.
	for range 8 {
		in = append(in, round("f", ToolSkill, strings.Repeat("y", 50<<10))...)
	}
	if out = Shorten(in, away); size(out) > keptHeld || !strings.HasPrefix(out[len(out)-1].Text(), "yy") {
		t.Errorf("%d bytes are still sent", size(out))
	}
	if out = ShortenTo(in, away, 0); size(out) > 4<<10 {
		t.Errorf("%d bytes are left of what cannot be sent", size(out))
	}
}

// Pictures go a few at a time, the oldest first, and all of them for a
// model that reads none.
func TestOldPicturesAreTakenOut(t *testing.T) {
	pic := assist.ChatMessage{Role: "user", Content: []assist.Part{{Type: "text", Text: "The picture:"},
		{Type: "image_url", ImageURL: &assist.ImageURL{URL: "data:image/png;base64,AA=="}}}}
	in := []assist.ChatMessage{words("system", "rules"), words("user", "what I asked")}
	images := func(m []assist.ChatMessage) int { return (assist.ChatRequest{Messages: m}).Images() }
	for i := range maxPictures + 1 {
		if got := images(Shorten(in, nil)); got != i {
			t.Errorf("%d of %d pictures are left", got, i)
		}
		in = append(in, pic)
	}
	out := Shorten(in, nil)
	if images(out) != keptPictures || out[2].Images() != 0 || out[len(out)-1].Images() != 1 {
		t.Errorf("%d pictures are left", images(out))
	}
	if out = NoPictures(in); images(out) != 0 || !strings.Contains(out[3].Text(), "does not read them") {
		t.Errorf("%q", out[3].Text())
	}
}

func TestSomethingIsAddedToWhatIsBeingAnswered(t *testing.T) {
	k := &Talk{Turns: []Turn{{Asked: "first", State: Working}}}
	for range MaxLater {
		if err := k.Add("  and this\x00 too "); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.Add("one more"); err == nil {
		t.Error("there is no end to what can be added")
	}
	if err := k.Add("  "); err == nil {
		t.Error("nothing was added")
	}
	last := k.Last()
	if got := last.Unread(); len(got) != MaxLater || got[0] != "and this too" || len(last.Unread()) != 0 {
		t.Errorf("%q", got)
	}
	last.State = Done
	if err := k.Add("late"); !errors.Is(err, ErrNotBusy) {
		t.Errorf("added to an answer that was given: %v", err)
	}
}
