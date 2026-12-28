// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/jsonschema"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Reading what a model calls a tool with.
//
// A small model often sends one edit where a list of them is taken, a list
// as text, or a tool's one field under another name. What can only have been
// meant one way is read that way. Anything else is answered with what is
// wrong, held against the same schema the model was given, and with a call
// that would be right: a model told only that something failed tries the
// same again.

// errNoTool is a call to a tool the model does not have.
var errNoTool = errors.New("you have no such tool")

// examples are calls that are right, for a model whose call was not.
var examples = map[string]string{
	ToolRead:    `{"read":["index","about"]}`,
	ToolFind:    `{"words":"opening hours"}`,
	ToolEdits:   `{"edits":[{"do":"set","page":"index","field":"title","value":"Welcome"}]}`,
	ToolLook:    `{"colour":"#1f6f5c"}`,
	ToolMenus:   `{"menus":[{"menu":"main","do":"add","label":"Prices","page":"prices","after":"end"}]}`,
	ToolPackage: `{"package":{"name":"enquiries","title":"Enquiries","purpose":"People can write to you.","forms":[{"name":"enquiry","label":"Write to us","fields":[{"name":"email","label":"Your email","kind":"email","required":true}],"notice":"We use it to answer you.","purpose":"to answer you","basis":"legitimate-interests","retention_days":90}]}}`,
	ToolTry:     `{"page":"contact","steps":[{"fill":"Name","value":"Ada"},{"press":"Send"}]}`,
	ToolSee:     `{"page":"index","width":"phone"}`,
	ToolUse:     `{"do":"the ability's name","input":{}}`,
	ToolSkill:   `{"skill":"the skill's name"}`,
	ToolSteps:   `{"steps":[{"what":"Write the page","state":"doing"},{"what":"Try it","state":"todo"}]}`,
	ToolPlan:    `{"plan":["Write a page of prices","Put it in the menu"]}`,
	ToolConnect: `{"connect":["calendar"]}`,
	ToolKeep:    `{"name":"write-news","description":"For a piece of news.","how":"Short words first."}`,
	ToolRule:    `{"words":"Never change the prices page","leave":["prices"]}`,
}

// editsRight is an edit of each kind that is right, with all it needs and
// nothing more.
var editsRight = map[string]string{
	WritePage:     `{"do":"write_page","page":"prices","body":{"title":"Prices"}}`,
	RemovePage:    `{"do":"remove_page","page":"prices"}`,
	SetField:      `{"do":"set","page":"index","field":"title","value":"Welcome"}`,
	AddSection:    `{"do":"add_section","page":"index","value":{"prose":{"title":"Hello","paragraphs":["Come in."]}}}`,
	SetSection:    `{"do":"set_section","page":"index","section":"s2","value":{"prose":{"title":"Hello","paragraphs":["Come in."]}}}`,
	ChangeSection: `{"do":"change_section","page":"index","section":"s2","fields":{"title":"Hello"}}`,
	MoveSection:   `{"do":"move_section","page":"index","section":"s2","after":"s4"}`,
	RemoveSection: `{"do":"remove_section","page":"index","section":"s2"}`,
}

// anEdit refuses an edit of a kind there is none of, by that and not by the
// first part it lacks. Changing the whole look is most often sent as one.
func anEdit(e any) error {
	m, _ := e.(map[string]any)
	do, _ := m["do"].(string)
	if _, ok := editsRight[do]; ok || do == "" {
		return nil
	}
	if _, tool := examples[do]; tool || do == "redesign" {
		if do == "redesign" {
			do = ToolLook
		}
		return fmt.Errorf("that is not an edit but the tool %s: %s", do, examples[do])
	}
	return fmt.Errorf("there is no edit called %q; there are %s", quote(do), strings.Join(slices.Sorted(maps.Keys(editsRight)), ", "))
}

// lacking says which part of an edit was not sent. One that is guessed at
// goes wrong further on: a field set to nothing sent is a field taken out.
func lacking(e any) error {
	m, _ := e.(map[string]any)
	do, _ := m["do"].(string)
	var right map[string]any
	if json.Unmarshal([]byte(editsRight[do]), &right) != nil {
		return nil
	}
	for _, need := range slices.Sorted(maps.Keys(right)) {
		if v, sent := m[need]; !sent || v == "" && need != "value" {
			return fmt.Errorf("%q needs %q as well: %s", do, need, editsRight[do])
		}
	}
	return nil
}

// ReadCall reads what a model called one of its tools with. What it cannot
// read it says, in words the model can act on.
func ReadCall(tools []assist.ChatTool, name, args string) (*Call, error) {
	at := slices.IndexFunc(tools, func(t assist.ChatTool) bool { return t.Function.Name == name })
	if at < 0 {
		var have []string
		for _, t := range tools {
			have = append(have, t.Function.Name)
		}
		return nil, fmt.Errorf("%w as “%s”. Your tools are %s", errNoTool, quote(name), strings.Join(have, ", "))
	}
	if len(args) > maxAnswer {
		return nil, fmt.Errorf("what you sent is %d MiB long; send less at once", len(args)>>20)
	}
	c, err := readArgs(name, tools[at].Function.Parameters, args)
	if err != nil {
		return nil, fmt.Errorf("%s.\nA call that is right: %s", strings.TrimSuffix(err.Error(), "."), examples[name])
	}
	return c, nil
}

func readArgs(name string, schema json.RawMessage, args string) (*Call, error) {
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	var want map[string]any
	if err := json.Unmarshal(schema, &want); err != nil {
		return nil, err
	}
	sent, err := oneJSON(args)
	in, ok := meant(want, sent).(map[string]any)
	if err != nil || !ok {
		return nil, errors.New("what you sent is not a complete JSON object. If it was cut off, send less at once")
	}
	in = alone(want, in)

	// Changes are read one by one: one that cannot be read does not take
	// the good ones beside it along.
	var left []string
	if list, ok := in[name].([]any); ok && (name == ToolEdits || name == ToolMenus) {
		one := listItem(want, name)
		good := []any{}
		for i, e := range list {
			at := fmt.Sprintf("%s.%d", name, i)
			if err := anEdit(e); name == ToolEdits && err != nil {
				left = append(left, at+".do: "+err.Error())
				continue
			}
			if err := jsonschema.CheckNamed(one, sectionMeant(e), at); err != nil {
				left = append(left, err.Error())
				continue
			}
			if err := lacking(e); name == ToolEdits && err != nil {
				left = append(left, at+": "+err.Error())
				continue
			}
			good = append(good, sectionMeant(e))
		}
		if in[name] = good; len(good) == 0 && len(left) > 0 {
			return nil, errors.New(strings.Join(left, "; "))
		}
	}
	// A list of steps is only shown, so anything like one will do.
	if name != ToolSteps {
		if err := jsonschema.CheckNamed(schema, in, "what you sent"); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	c, err := readParts(name, raw)
	if err != nil {
		return nil, err
	}
	if c.Answer != nil {
		if c.Answer.Left = append(left, c.Answer.Left...); len(c.Answer.Left) > 0 && !c.Answer.holds() {
			return nil, errors.New(strings.Join(c.Answer.Left, "; "))
		}
	}
	return c, nil
}

// readParts reads arguments that fit the tool's schema.
func readParts(name string, raw json.RawMessage) (*Call, error) {
	c := &Call{}
	parts := map[string]json.RawMessage{name: raw}
	switch name {
	case ToolFind:
		var in struct {
			Words string `json:"words"`
		}
		if err := strict(raw, &in); err != nil {
			return nil, errors.New(jsonProblem(err))
		}
		if c.Words = strings.TrimSpace(in.Words); c.Words == "" {
			return nil, errors.New("say which words to look for")
		}
		return c, nil
	case ToolTry, ToolSee:
		var in struct {
			Page  string  `json:"page"`
			As    string  `json:"as"`
			Steps []Doing `json:"steps"`
			Width string  `json:"width"`
			Part  int     `json:"part"`
		}
		if err := strict(raw, &in); err != nil {
			return nil, errors.New(jsonProblem(err))
		}
		c.Page, c.Width, c.Part, c.Do = strings.Trim(strings.TrimSpace(in.Page), "/"), in.Width, max(in.Part, 1), in.Steps
		if c.Page == "" {
			c.Page = "index"
		}
		for i, d := range c.Do {
			does := 0
			for _, v := range []string{d.Fill, d.Press, d.Open + d.As} {
				if v != "" {
					does++
				}
			}
			if does != 1 || d.Fill == "" && d.Value != "" {
				return nil, fmt.Errorf(`step %d does one thing: {"fill", "value"}, {"press"}, {"open"}, {"as"}, or {"open", "as"}`, i+1)
			}
		}
		if in.As != "" {
			c.Do = append([]Doing{{As: in.As}}, c.Do...)
		}
		return c, nil
	case ToolSteps:
		var in struct {
			Steps []Step `json:"steps"`
		}
		if err := strict(raw, &in); err != nil {
			return nil, errors.New(jsonProblem(err))
		}
		if c.Steps = steps(in.Steps); len(c.Steps) == 0 {
			return nil, errors.New("the list is empty")
		}
		return c, nil
	case ToolUse:
		one, err := json.Marshal([]json.RawMessage{raw})
		if err != nil {
			return nil, err
		}
		parts[name] = one
	case ToolLook, ToolKeep, ToolRule:
	default:
		parts = nil
		if err := json.Unmarshal(raw, &parts); err != nil {
			return nil, err
		}
	}
	body, err := json.Marshal(parts)
	if err != nil {
		return nil, err
	}
	c.Answer, err = ReadAnswer(string(body))
	return c, err
}

// holds reports whether an answer has anything in it beside what was left.
func (a *Answer) holds() bool {
	return a.Changes() || len(a.Read)+len(a.Plan)+len(a.Use)+len(a.Connect) > 0 || a.Skill != "" || a.Keep != nil || a.Rule != nil
}

// oneJSON reads one JSON value and nothing after it, with its numbers as
// they were written.
func oneJSON(s string) (v any, err error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("there is more after it")
	}
	return v, nil
}

// meant reads a value as what the schema takes, where it can only have been
// meant as that: one thing for a list of them, a list, an object or a number
// sent as text, a number or a yes where text goes, and null for a field
// left out.
func meant(want map[string]any, v any) any {
	text, isText := v.(string)
	inText := func() any {
		if x, err := oneJSON(text); isText && err == nil {
			return x
		}
		return nil
	}
	switch want["type"] {
	case "array":
		list, ok := v.([]any)
		if !ok {
			if list, ok = inText().([]any); !ok && v != nil {
				list = []any{v}
			}
		}
		item, _ := want["items"].(map[string]any)
		out := make([]any, len(list))
		for i := range list {
			out[i] = meant(item, list[i])
		}
		return out
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			if m, ok = inText().(map[string]any); !ok {
				return v
			}
		}
		out := maps.Clone(m)
		props, _ := want["properties"].(map[string]any)
		for k, p := range props {
			is, _ := p.(map[string]any)
			if x, sent := m[k]; !sent || is["type"] == nil {
				continue
			} else if x == nil {
				delete(out, k)
			} else {
				out[k] = meant(is, x)
			}
		}
		return out
	case "integer":
		if n, err := strconv.Atoi(strings.TrimSpace(text)); isText && err == nil {
			return json.Number(strconv.Itoa(n))
		}
	case "string":
		switch x := v.(type) {
		case json.Number:
			return x.String()
		case bool:
			return strconv.FormatBool(x)
		}
	}
	return v
}

// alone reads what was sent to a tool that takes one field, without that
// field or with it under another name: {"pages": ["about"]} where
// {"read": [...]} is taken, or one bare edit where a list of them is.
func alone(want, sent map[string]any) map[string]any {
	props, _ := want["properties"].(map[string]any)
	if len(props) != 1 || len(sent) == 0 {
		return sent
	}
	for name, p := range props {
		if _, ok := sent[name]; ok {
			return sent
		}
		is, _ := p.(map[string]any)
		tries := []any{sent}
		if len(sent) == 1 {
			for _, v := range sent {
				if _, whole := v.(map[string]any); whole {
					tries = append(tries, v)
				} else {
					tries = []any{v, sent}
				}
			}
		}
		schema, _ := json.Marshal(is)
		for _, v := range tries {
			if v = meant(is, v); jsonschema.Check(schema, v) == nil {
				return map[string]any{name: v}
			}
		}
	}
	return sent
}

// listItem is the schema of one of what a tool's list holds.
func listItem(want map[string]any, name string) json.RawMessage {
	props, _ := want["properties"].(map[string]any)
	list, _ := props[name].(map[string]any)
	b, _ := json.Marshal(list["items"])
	return b
}

// sectionMeant is an edit whose section, an object, was sent as text.
func sectionMeant(e any) any {
	m, _ := e.(map[string]any)
	if text, ok := m["value"].(string); ok && (m["do"] == AddSection || m["do"] == SetSection) {
		if v, err := oneJSON(text); err == nil {
			m["value"] = v
		}
	}
	return e
}

// inBlocks is what a text has in blocks of the given marks and what it has
// beside them; one with no block is taken whole.
func inBlocks(s, from, to string) (in, beside string) {
	before, rest, ok := strings.Cut(s, from)
	if !ok {
		return s, ""
	}
	for ok {
		beside += before
		one, after, _ := strings.Cut(rest, to)
		in += strings.TrimPrefix(one, "json") + "\n"
		before, rest, ok = strings.Cut(after, from)
	}
	return in, beside + before
}

// SpokenCalls is the calls a model wrote as its words, as some small ones
// do: JSON that names one of its tools and what to call it with. alone says
// that it said nothing else. Among other words they are not to be made: a
// model that only repeats what a page says would do what the page says.
func SpokenCalls(tools []assist.ChatTool, said string) (calls []assist.ToolCall, alone bool) {
	said, beside := inBlocks(said, "<tool_call>", "</tool_call>")
	said, more := inBlocks(said, "```", "```")
	return spoken(tools, said), strings.TrimSpace(beside+more) == ""
}

func spoken(tools []assist.ChatTool, said string) []assist.ToolCall {
	if said = strings.TrimSpace(said); !strings.HasPrefix(said, "{") && !strings.HasPrefix(said, "[") || len(said) > maxAnswer {
		return nil
	}
	var out []assist.ToolCall
	for dec := json.NewDecoder(strings.NewReader(said)); ; {
		var one json.RawMessage
		if err := dec.Decode(&one); err == io.EOF {
			return out
		} else if err != nil {
			return nil
		}
		list := []json.RawMessage{one}
		if one[0] == '[' && json.Unmarshal(one, &list) != nil {
			return nil
		}
		for _, raw := range list {
			var in struct {
				Name       string          `json:"name"`
				Arguments  json.RawMessage `json:"arguments"`
				Parameters json.RawMessage `json:"parameters"`
			}
			if json.Unmarshal(raw, &in) != nil || !slices.ContainsFunc(tools, func(t assist.ChatTool) bool { return t.Function.Name == in.Name }) {
				return nil
			}
			args := in.Arguments
			if args == nil {
				args = in.Parameters
			}
			out = append(out, assist.ToolCall{Type: "function", Function: assist.FunctionCall{Name: in.Name, Arguments: string(args)}})
		}
	}
}

// CallName is a tool's name as it is sent back in a conversation: a server
// refuses the whole of one with a name in it that no tool can have.
func CallName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, plaintext.Clip(s, 64, ""))
	if s == "" {
		return "unnamed"
	}
	return s
}
