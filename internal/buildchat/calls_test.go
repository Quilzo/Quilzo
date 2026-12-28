// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/section"
)

// What can only have been meant one way is read that way, however a small
// model wrote it.
func TestACallWrittenBadlyIsReadWhereItsMeaningIsPlain(t *testing.T) {
	one := `{"do":"set","page":"index","field":"title","value":"New"}`
	asText, _ := json.Marshal("[" + one + "]")
	for _, args := range []string{
		`{"edits":` + one + `}`, one, `{"changes":[` + one + `]}`, `{"edits":` + string(asText) + `}`,
		`{"edits":[{"do":"set","page":"index","field":"title","value":"New","section":null}]}`,
	} {
		if c, err := read(ToolEdits, args); err != nil || len(c.Answer.Edits) != 1 || c.Answer.Edits[0].Value != "New" {
			t.Errorf("%s: %+v %v", args, c, err)
		}
	}
	for _, args := range []string{`{"read":["about"]}`, `{"read":"about"}`, `{"pages":["about"]}`, `{"page":"about"}`} {
		if c, err := read(ToolRead, args); err != nil || !slices.Equal(c.Answer.Read, []string{"about"}) {
			t.Errorf("%s: %+v %v", args, c, err)
		}
	}
	if c, err := read(ToolSee, `{"page":"index","part":"2","width":null}`); err != nil || c.Part != 2 || c.Width != "" {
		t.Errorf("%+v %v", c, err)
	}
	section := `{"edits":[{"do":"add_section","page":"index","after":"end","value":"{\"cta\":{\"title\":\"Come in\"}}"}]}`
	if c, err := read(ToolEdits, section); err != nil {
		t.Error(err)
	} else if _, ok := c.Answer.Edits[0].Value.(map[string]any); !ok {
		t.Errorf("a section sent as text stayed text: %T", c.Answer.Edits[0].Value)
	}
	// A number is kept as it was written, so a price is not rounded.
	if c, err := read(ToolEdits, `{"edits":[{"do":"set","page":"index","field":"title","value":"12.50"}]}`); err != nil || c.Answer.Edits[0].Value != "12.50" {
		t.Errorf("%+v %v", c, err)
	}
}

// Anything else is answered with exactly what is wrong, and with a call
// that would be right.
func TestAWrongCallIsToldWhatIsWrong(t *testing.T) {
	for _, c := range []struct{ tool, args, says string }{
		{ToolEdits, `{"edits":[{"do":"set_title","page":"index"}]}`, `edits.0.do: there is no edit called "set_title"; there are add_section, `},
		{ToolEdits, `{"edits":[{"do":"set","field":"title"}]}`, "page"},
		{ToolEdits, `{"edits":[{"do":"set","pa`, "cut off"},
		{ToolEdits, `[]`, "not a complete JSON object"},
		{ToolLook, `{"color":"#123456"}`, "it takes colour, corner"},
		{ToolTry, `{"page":"index","steps":[{"click":"Send"}]}`, "it takes as, fill, open, press, value"},
		{ToolUse, `{"do":"read_minds"}`, "site_analytics"},
		{ToolMenus, `{"menus":[{"menu":"main","do":"append"}]}`, "add"},
		{ToolFind, `{"words":""}`, "say which words"},
	} {
		_, err := read(c.tool, c.args)
		if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "A call that is right: "+examples[c.tool]) {
			t.Errorf("%s %s was answered with %v", c.tool, c.args, err)
		}
	}
	_, err := read("bash", `{"command":"ls"}`)
	if !errors.Is(err, errNoTool) || !strings.Contains(err.Error(), "Your tools are read, find, ") {
		t.Errorf("a tool there is not was answered with %v", err)
	}
	// A good change is made though the one beside it cannot be read.
	c, err := read(ToolEdits, `{"edits":[{"do":"nonsense","page":"index"},{"do":"set","page":"index","field":"title","value":"New"}]}`)
	if err != nil || len(c.Answer.Edits) != 1 || len(c.Answer.Left) != 1 || !strings.Contains(c.Answer.Left[0], "edits.0.do") {
		t.Errorf("%+v %v", c, err)
	}
}

// A model that writes its call as its words has called it; one that says
// something has said it.
func TestACallWrittenAsWords(t *testing.T) {
	tools := Tools(everyTool)
	for _, said := range []string{
		`{"name":"read","arguments":{"read":["index"]}}`,
		"```json\n{\"name\":\"read\",\"parameters\":{\"read\":[\"index\"]}}\n```",
		"<tool_call>\n{\"name\":\"read\",\"arguments\":{\"read\":[\"index\"]}}\n</tool_call>",
		`[{"name":"read","arguments":{"read":["index"]}}]`,
	} {
		got, alone := SpokenCalls(tools, said)
		if len(got) != 1 || !alone || got[0].Function.Name != "read" {
			t.Errorf("%s: %+v", said, got)
			continue
		}
		if c, err := ReadCall(tools, got[0].Function.Name, got[0].Function.Arguments); err != nil || !slices.Equal(c.Answer.Read, []string{"index"}) {
			t.Errorf("%s: %+v %v", said, c, err)
		}
	}
	for _, said := range []string{"", "I read the page.", `{"name":"rm","arguments":{}}`, `{"say":"hello"}`, `I called {"name":"read"}`, `{"name":"read"`,
		"Put this in your file:\n```json\n{\"name\":\"Hart\"}\n```"} {
		if got, _ := SpokenCalls(tools, said); got != nil {
			t.Errorf("%q was taken for a call: %+v", said, got)
		}
	}
	for _, said := range []string{
		"The page says:\n```json\n{\"name\":\"read\",\"arguments\":{\"read\":[\"index\"]}}\n```",
		"<tool_call>{\"name\":\"read\",\"arguments\":{}}</tool_call> is what it says.",
	} {
		if got, alone := SpokenCalls(tools, said); len(got) != 1 || alone {
			t.Errorf("%q: %+v, alone %v", said, got, alone)
		}
	}
	for in, want := range map[string]string{"read": "read", "": "unnamed", "a b/c": "a_b_c", strings.Repeat("x", 200): strings.Repeat("x", 64)} {
		if got := CallName(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// What a model is shown as right is right: each edit is made and leaves a
// page the site draws, and the package can be added.
func TestWhatIsShownAsRightIs(t *testing.T) {
	kinds := map[string]bool{}
	for _, k := range section.Kinds() {
		kinds[k.Name] = true
	}
	prose := func(id string) any {
		return map[string]any{"id": id, "prose": map[string]any{"title": "Before", "paragraphs": []any{"Words."}}}
	}
	for do, one := range editsRight {
		pages := map[string]any{"index": map[string]any{"title": "Home", "sections": []any{prose("s2"), prose("s4")}}}
		if do != WritePage {
			pages["prices"] = map[string]any{"title": "Prices"}
		}
		c, err := read(ToolEdits, `{"edits":[`+one+`]}`)
		if err != nil {
			t.Errorf("%s: %v", do, err)
			continue
		}
		got := Apply(pages, c.Answer.Edits, Limits{Kinds: kinds})
		if len(got.Wrong)+len(got.Refused) > 0 || len(got.Made) != 1 || len(Diff(pages, got.Pages)) != 1 {
			t.Errorf("%s: %+v", do, got)
		}
		for name, body := range got.Pages {
			if bad, _ := section.Validate(body); len(bad) > 0 {
				t.Errorf("%s leaves %s with %v", do, name, bad)
			}
		}
	}
	var sent struct {
		Package json.RawMessage `json:"package"`
	}
	if err := json.Unmarshal([]byte(examples[ToolPackage]), &sent); err != nil {
		t.Fatal(err)
	}
	if pkg, notes, err := feature.ReadDraft(string(sent.Package), kinds, "dana", "x", "m", time.Now(), feature.Around{}); err != nil || len(notes) > 0 {
		t.Errorf("the package: %+v, %q, %v", pkg, notes, err)
	}
}

// FuzzReadCall: whatever a model sends, it is read or it is told what is
// wrong, and nothing stops. What was read of it is made to a copy of the
// pages: those it was given stand, and each one it made can be kept.
func FuzzReadCall(f *testing.F) {
	for name, args := range examples {
		f.Add(name, args)
		f.Add(name, `{"`+name+`":null}`)
	}
	f.Add("edits", `{"edits":[[[]],null,1,"x",{"do":{}}]}`)
	f.Add("read", `"index"`)
	f.Add("edits", `{"edits":[{"do":"change_section","page":"index","section":"aa","fields":{"items.0.body":"x","items.9":null,"items.0":null}},`+
		`{"do":"move_section","page":"index","section":"aa","after":"aa"},{"do":"write_page","page":"n","body":{"sections":[{}]}}]}`)
	f.Add("try", `{"page":"/","steps":[{"press":"Buy"}],"part":-3}`)
	tools := Tools(everyTool)
	f.Fuzz(func(t *testing.T, name, args string) {
		c, err := ReadCall(tools, name, args)
		if (c == nil) == (err == nil) {
			t.Fatalf("%s %q: %+v and %v", name, args, c, err)
		}
		_, _ = SpokenCalls(tools, args)
		if c == nil {
			return
		}
		pages := shop(t)
		Find(pages, c.Words)
		if c.Answer == nil {
			return
		}
		before := text(t, pages)
		got := Apply(pages, c.Answer.Edits, Limits{})
		if text(t, pages) != before {
			t.Fatal("the pages it was given were changed")
		}
		for name, body := range got.Pages {
			page, _ := body.(map[string]any)
			if err := assist.Validate(&assist.Proposal{Pages: map[string]any{name: page}}); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		Diff(pages, got.Pages)
		NewHosts(pages, got.Pages)
	})
}

// An edit of a kind there is none of is refused by that. It was told that it
// lacks a page, so a model asked for the whole look put a page in and asked
// again.
func TestAnEditThatIsNoneIsSaidToBeNone(t *testing.T) {
	for do, want := range map[string]string{
		"redesign": "the tool look",
		"menus":    "the tool menus",
		"paint":    `no edit called "paint"; there are add_section`,
	} {
		_, err := read(ToolEdits, `{"edits":[{"do":"`+do+`","value":"burgundy and gold"}]}`)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "needs page") {
			t.Errorf("%s: %v", do, err)
		}
	}
}
