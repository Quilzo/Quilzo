// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/dataclass"
)

// asSent is a question as it leaves, message by message, after the tools.
func asSent(t *testing.T, r assist.ChatRequest) []string {
	t.Helper()
	tools, err := json.Marshal(r.Tools)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{string(tools)}
	for _, m := range r.Messages {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

// weighed is how many characters a job sent, and how many of them began a
// question as they had begun the one before it, which is what a provider
// that keeps the start of one does not read again.
func weighed(t *testing.T, reqs []assist.ChatRequest) (sent, kept int) {
	t.Helper()
	var was []string
	for _, r := range reqs {
		now := asSent(t, r)
		same := true
		for i, m := range now {
			sent += len(m)
			if same = same && i < len(was) && was[i] == m; same {
				kept += len(m)
			}
		}
		was = now
	}
	return sent, kept
}

// longJob is a site and a job on it as a model does one: it looks round,
// changes page after page, uses each, and looks things up between.
func longJob() (map[string]any, []func(assist.ChatRequest) (assist.ChatReply, error)) {
	pages := map[string]any{"index": map[string]any{"title": "Home"}}
	for i := range 14 {
		pages[fmt.Sprintf("room-%d", i)] = map[string]any{"title": fmt.Sprintf("Room %d", i),
			"body": strings.Repeat(fmt.Sprintf("Room %d has two windows and a view of the garden. ", i), 160)}
	}
	moves := []func(assist.ChatRequest) (assist.ChatReply, error){
		calls("steps", `{"steps":[{"what":"Read the rooms","state":"doing"},{"what":"Name them","state":"todo"}]}`, "find", `{"words":"two windows"}`),
	}
	for i := 0; i < 14; i += 2 {
		a, b := fmt.Sprintf("room-%d", i), fmt.Sprintf("room-%d", i+1)
		moves = append(moves,
			calls("read", `{"read":["`+a+`","`+b+`"]}`),
			calls("edits", edit(a, "The "+a), "edits", edit(b, "The "+b)),
			calls("try", `{"page":"`+a+`"}`))
		if i%4 == 0 {
			moves = append(moves, calls("use", fmt.Sprintf(`{"do":"list_records","input":{"collection":"stays","from":%d}}`, i)))
		}
	}
	return pages, append(moves, says("Every room has its name."))
}

// A long job sends no more than it needs: what a tool answered long ago is
// put away, and what is sent begins as it did the last time, so that a
// provider that keeps the beginning reads little of it twice.
func TestWhatALongJobSends(t *testing.T) {
	srv, tok := admins(t, "dana")
	pages, moves := longJob()
	seedPages(t, srv, pages)
	b, m := toolBench(t, srv, moves...)
	(&lookUps{results: map[string]string{"list_records": strings.Repeat("Ada, two nights. ", 500)}, class: dataclass.Internal}).into(b)
	b.Assist.Try = func(_ map[string]any, page string, _ []buildchat.Doing, _ Actor, _ string) (string, error) {
		return "/" + page + " answered 200\n" + strings.Repeat("- heading \"A room\"\n- text \"Two windows and a view\"\n", 90), nil
	}
	turn := b.start(t, "dana", tok["dana"], "mode=change&asked=Name+the+rooms").Last()
	if turn.State != buildchat.Held && turn.State != buildchat.Done {
		t.Fatalf("%+v", turn)
	}
	sent, kept := weighed(t, m.asked())
	t.Logf("%d questions, %d characters sent, %d of them as the question before began, %d new", len(m.asked()), sent, kept, sent-kept)
	// What a model is told of a shop is a fiftieth of it.
	if sent > 2_250_000 {
		t.Errorf("%d characters were sent; before old answers were put away it was 3.4 million", sent)
	}
	if fresh := sent - kept; fresh > sent/3 {
		t.Errorf("%d of %d characters were not as the question before began", fresh, sent)
	}
}
