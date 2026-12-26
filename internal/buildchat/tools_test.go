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

// Every tool a model is offered is one its call can be read for, with a
// schema that is an object; and talking or planning offers none that
// changes anything.
func TestEveryToolOfferedCanBeRead(t *testing.T) {
	all := Has{Mode: Change, Try: true, See: true, Skills: true, Install: true, Connect: true, Abilities: []Ability{{Do: "site_analytics"}}}
	for _, tool := range Tools(all) {
		var schema struct {
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.Function.Parameters, &schema); err != nil || schema.Type != "object" || len(schema.Properties) == 0 {
			t.Errorf("%s: %v %+v", tool.Function.Name, err, schema)
		}
		if _, err := ReadCall(tool.Function.Name, `{`); err == nil || !strings.Contains(err.Error(), "cut off") {
			t.Errorf("%s cut off: %v", tool.Function.Name, err)
		}
		if _, err := ReadCall(tool.Function.Name, `{}`); errors.Is(err, errNoTool) {
			t.Errorf("%s is offered and not read", tool.Function.Name)
		}
	}
	if _, err := ReadCall("delete_everything", `{}`); !errors.Is(err, errNoTool) {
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
	c, err := ReadCall(ToolTry, `{"page":"/contact/","steps":[{"fill":"Name","value":"Ada"},{"press":"Send"}]}`)
	if err != nil || c.Page != "contact" || len(c.Do) != 2 || c.Do[0].Value != "Ada" || c.Do[1].Press != "Send" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = ReadCall(ToolSee, `{"page":"/","width":"phone"}`); err != nil || c.Page != "index" || c.Width != "phone" || c.Part != 1 {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = ReadCall(ToolEdits, `{"edits":[{"do":"set","page":"index","field":"title","value":"New"}]}`); err != nil || len(c.Answer.Edits) != 1 || c.Answer.Edits[0].Value != "New" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err = ReadCall(ToolSteps, `{"steps":[{"what":" Look  at it ","state":"doing"},{"what":"","state":"done"},{"what":"Try it","state":"nearly"}]}`); err != nil ||
		!slices.Equal(c.Steps, []Step{{"Look at it", StepDoing}, {"Try it", StepTodo}}) {
		t.Errorf("%+v %v", c, err)
	}
	for name, args := range map[string]string{
		ToolTry: `{"page":"index","steps":[{"fill":"Name","press":"Send"}]}`, ToolFind: `{"words":" "}`, ToolSteps: `{"steps":[]}`,
		ToolEdits: `{"pages":["index"]}`, ToolRead: ``, ToolSee: `{"page":"index","height":3}`,
	} {
		if c, err := ReadCall(name, args); err == nil {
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

// A long conversation loses what tools brought back long ago and nothing a
// person said, and never the same request changed under whoever holds it.
func TestALongConversationIsShortened(t *testing.T) {
	msg := func(role, s string) assist.ChatMessage {
		return assist.ChatMessage{Role: role, Content: []assist.Part{{Type: "text", Text: s}}}
	}
	pic := assist.ChatMessage{Role: "user", Content: []assist.Part{{Type: "text", Text: "The picture:"},
		{Type: "image_url", ImageURL: &assist.ImageURL{URL: "data:image/png;base64,AA=="}}}}
	in := []assist.ChatMessage{msg("system", "rules"), msg("user", "what I asked")}
	for range 10 {
		in = append(in, msg("tool", strings.Repeat("x", 50<<10)), pic)
	}
	before := in[2].Text()
	out := Shorten(in)
	size := func(m []assist.ChatMessage) int { return (assist.ChatRequest{Messages: m}).TextLen() }
	if len(out) != len(in) || size(out) > keptHeld || (assist.ChatRequest{Messages: out}).Images() != keptPictures {
		t.Errorf("%d messages, %d bytes, %d pictures", len(out), size(out), (assist.ChatRequest{Messages: out}).Images())
	}
	if out[1].Text() != "what I asked" || out[2].Text() != goneWords || len(out[len(out)-2].Text()) != 50<<10 {
		t.Error("the wrong things went")
	}
	if in[2].Text() != before {
		t.Error("the conversation handed over was changed")
	}
	if out = NoPictures(in); (assist.ChatRequest{Messages: out}).Images() != 0 || !strings.Contains(out[3].Text(), "does not read them") {
		t.Errorf("%q", out[3].Text())
	}
	short := in[:3]
	if got := Shorten(short); &got[0] != &short[0] {
		t.Error("a short one was copied for nothing")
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
