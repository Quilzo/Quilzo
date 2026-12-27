// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
)

// Chatbots, for an agent building a site.
//
// An agent can do most of the work of making a chatbot: declare it, write its
// tone, choose what it reads, and ask it the questions visitors will ask
// until the answers are right. What it cannot do is the part that reaches
// the public. A declaration made here is never public, an assistant that is
// already public cannot be changed from here, and actions are not on this
// surface at all — what a public chatbot may offer to do is decided by a
// person on the Chatbots screen. Least agency: the agent gets the building,
// not the launching.

func registerAssistantOps(srv *mcp.Server, root string, caller *Caller) {
	// What a chatbot could not answer, grouped and masked, for an agent
	// that drafts the pages that would: only when the owner keeps them and
	// lets agents read them, and for an author, as the Inbox is.
	srv.Register(mcp.Operation{
		Name: "list_chatbot_gaps", NeedsRole: "author",
		Summary: "what visitors asked a chatbot that it could not answer, grouped by subject, to write the pages that answer them",
		Detail: "Visitors' questions with their details masked, most asked first, each group with a key. " +
			"Write the page that answers a group as a draft for a person to review; once the site is " +
			"published the chatbot is asked again and a group it answers is closed. Only when the owner " +
			"keeps unanswered questions (chatbot.gaps) and lets agents read them (chatbot.gaps_agents).",
		Args:     map[string]string{"name": "the chatbot"},
		Keywords: []string{"chatbot", "gaps", "unanswered", "questions", "missing", "content"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		cfg := mustConfig(root)
		if !cfg.Bool("chatbot.gaps") || !cfg.Bool("chatbot.gaps_agents") {
			return nil, &mcp.Refusal{Reason: "unanswered questions are visitors' words, and the owner has not " +
				"let agents read them (chatbot.gaps and chatbot.gaps_agents)"}
		}
		name, _ := a["name"].(string)
		if _, err := loadAssistant(root, name); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		groups, err := gapGroups(root, name, time.Now())
		if err != nil {
			return nil, err
		}
		type row struct {
			Key       string   `json:"key"`
			Asked     int      `json:"asked"`
			Questions []string `json:"questions"`
			Last      string   `json:"last"`
		}
		// None open is an empty list, as list_assistants gives for no
		// chatbots: a nil slice marshalled to null.
		out := []row{}
		for _, g := range groups {
			if g.Open() {
				out = append(out, row{Key: g.Key, Asked: g.Count, Questions: g.Questions, Last: g.Last.Format("2006-01-02")})
			}
		}
		record(root, caller.auditRecord("assistant.gaps.read", "/ask/"+name, audit.Success,
			map[string]string{"assistant": name, "groups": fmt.Sprint(len(out)), "via": "mcp"}))
		b, err := mcpJSON(out)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "list_assistants", NeedsRole: "reader",
		Summary:  "the site's chatbots, whether each is public, and what it may offer",
		Keywords: []string{"chatbot", "assistant", "ask", "rag", "bot"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		set, err := assistant.Load(assistantsPath(root))
		if err != nil {
			return nil, err
		}
		// None is an empty list: mcpJSON makes every nil list [] (a nil
		// slice marshalled to null, which a client expecting a list had to
		// special-case and which told the model nothing).
		b, err := mcpJSON(set.Assistants)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "ask_assistant", NeedsRole: "reader",
		Summary: "ask a chatbot a question and see its answer, sources and removals",
		Detail: "Works on private chatbots too, so you can test one before a " +
			"person makes it public. The answer is from published pages only; " +
			"removed sentences are ones the pages did not support. offers is " +
			"what it would offer the visitor to do, which they confirm; nothing " +
			"is done by asking here.",
		Args: map[string]string{
			"name":     "the chatbot",
			"question": "what a visitor would ask",
		},
		Keywords: []string{"chatbot", "ask", "test", "rag", "answer"},
		Required: []string{"name", "question"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		name, _ := a["name"].(string)
		q, _ := a["question"].(string)
		bot, err := loadAssistant(root, name)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		// The question it embeds and the answer it asks for are the
		// spending of whoever tries it, and of the run they act in, and
		// not of the chatbot's visitors (chatbotConsumers).
		idx, err := assistantIndexAs(root, bot, caller)
		if err != nil {
			return nil, err
		}
		m, _ := assistantModelAs(root, bot, caller)
		m = caller.chargedToRun(m)
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		ans, err := assistant.Respond(ctx, bot, idx, m, q)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		type src struct {
			N            int
			Page, Header string
		}
		out := map[string]any{"answer": ans.Text, "refused": ans.Refused,
			"mode": ans.Mode, "note": ans.Note, "removed": ans.Dropped}
		// What it offers the visitor to do, which they would confirm. Left
		// out, an answer that is only an offer read "This is something I
		// can help with." and nothing to say what, and whoever was testing
		// the chatbot here could not see that it offers anything.
		if p := ans.Proposed; p != nil {
			out["offers"] = map[string]any{"name": p.Action.Name, "kind": p.Action.Kind,
				"description": p.Action.Description, "args": p.Args}
		}
		var srcs []src
		for i, h := range ans.Sources {
			srcs = append(srcs, src{i + 1, h.Page, h.Header()})
		}
		out["sources"] = srcs
		b, err := mcpJSON(out)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "declare_assistant", NeedsRole: "author", Writes: true,
		Summary: "create or change a private chatbot: its title, tone and what it reads",
		Detail: "Never public from here. A person makes a chatbot public, " +
			"decides whether static copies of the site carry it, and decides " +
			"what it may offer to do, on the Chatbots screen. A chatbot that " +
			"is already public cannot be changed from here. Changing one, an " +
			"argument left out keeps what it has; given empty, it is cleared.",
		Args: map[string]string{
			"name": "lower-case, digits and hyphens", "title": "what visitors see",
			"greeting": "optional", "instructions": "optional tone and focus",
			"pages":   "optional comma-separated prefixes it may read",
			"exclude": "optional comma-separated prefixes it may not",
			"refusal": "optional: what it says when it does not know",
		},
		Keywords: []string{"chatbot", "create", "assistant", "build", "rag"},
		Required: []string{"name"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		str := func(k string) string { v, _ := a[k].(string); return strings.TrimSpace(v) }
		name := str("name")
		path := assistantsPath(root)
		set, err := assistant.Load(path)
		if err != nil {
			return nil, err
		}
		bot, existed := set.Get(name)
		if existed && bot.Public {
			return nil, &mcp.Refusal{Reason: name + " is public; a person " +
				"changes a public chatbot on the Chatbots screen"}
		}
		// What it is given changes, and what it is not given is kept, as
		// on the command line and the Chatbots screen. Every argument left
		// out was cleared: an agent renaming a chatbot wiped the pages it
		// must never read, and its instructions, and it then answered from
		// the pages it had been kept from. Given empty, a setting is
		// cleared, as asked. What it may be given is what an author may
		// build on every surface (assistant.Building). Sent as null, an
		// argument is not given, as the schema check reads it: a client
		// that fills every argument it leaves out with null cleared the
		// pages the chatbot must never read all the same.
		bot.Name = name
		for _, k := range assistant.Building {
			if v, ok := a[k]; ok && v != nil {
				bot.Build(k, str(k))
			}
		}
		bot.Public = false
		if err := set.Put(bot); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		if err := assistant.Save(path, set); err != nil {
			return nil, err
		}
		// By the client that declared it, the app when it was one, as a
		// page's write is (interfaceClient). Verified as the caller was, as
		// mcp.write_page is; left out, it was false whoever called.
		who, model := interfaceClient(caller.Name, caller.Client, caller.Actor)
		if err := recordE(root, audit.Record{
			Action: "assistant.declare", Resource: "/ask/" + name,
			Outcome: audit.Success, Principal: who, Kind: audit.KindAI,
			Model: model, Verified: caller.Verified, Detail: noteActor(map[string]string{
				"assistant": name, "on_behalf_of": caller.Name}, caller),
		}); err != nil {
			return nil, err
		}
		return fmt.Sprintf("declared %s, private. Try it with ask_assistant; "+
			"a person makes it public at /assistants/%s", name, name), nil
	})
}
