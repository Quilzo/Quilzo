// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/evals"
)

// scriptedBuilder is no model: it makes the calls it was given, and then
// says it is done.
type scriptedBuilder struct {
	moves []json.RawMessage
	n     int
	// told is what its last call came back with.
	told string
}

func (m *scriptedBuilder) Name() string { return "scripted" }

func (m *scriptedBuilder) next() json.RawMessage {
	if m.n++; m.n > len(m.moves) {
		return json.RawMessage(`"All done!"`)
	}
	return m.moves[m.n-1]
}

func (m *scriptedBuilder) Complete(context.Context, string, string) (string, error) {
	var words string
	err := json.Unmarshal(m.next(), &words)
	return words, err
}

func (m *scriptedBuilder) Chat(_ context.Context, req assist.ChatRequest) (assist.ChatReply, error) {
	if err := req.Check(); err != nil {
		return assist.ChatReply{}, err
	}
	if last := req.Messages[len(req.Messages)-1]; last.Role == "tool" {
		m.told = last.Text()
	}
	raw := m.next()
	msg := assist.ChatMessage{Role: "assistant"}
	var words string
	if json.Unmarshal(raw, &words) == nil {
		msg.Content = []assist.Part{{Type: "text", Text: words}}
		return assist.ChatReply{Message: msg}, nil
	}
	var call []json.RawMessage
	if err := json.Unmarshal(raw, &call); err != nil {
		return assist.ChatReply{}, err
	}
	name := ""
	_ = json.Unmarshal(call[0], &name)
	msg.ToolCalls = []assist.ToolCall{{ID: fmt.Sprint("c", m.n), Type: "function", Function: assist.FunctionCall{Name: name, Arguments: string(call[1])}}}
	return assist.ChatReply{Message: msg}, nil
}

// Every building job can be done, and is judged right when it is: a
// written-out answer to each goes through the assistant as a model's would.
// And none is judged right when a model says it is done and did nothing.
//
// This proves that the jobs, the checks and the machinery between them
// work. It says nothing of how any model does at them.
func TestTheBuildingJobsCanBeDoneAndAreJudged(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	raw, err := os.ReadFile("../../internal/evals/testdata/worked.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var worked []struct {
		Name  string            `json:"name"`
		Moves []json.RawMessage `json:"moves"`
	}
	for sc := bufio.NewScanner(bytes.NewReader(raw)); sc.Scan(); {
		worked = append(worked, struct {
			Name  string            `json:"name"`
			Moves []json.RawMessage `json:"moves"`
		}{})
		if err := json.Unmarshal(sc.Bytes(), &worked[len(worked)-1]); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	for _, does := range []bool{true, false} {
		i := -1
		var m *scriptedBuilder
		told := map[string]string{}
		done, err := doJobs(context.Background(), root, nil, jobModels{Model: func(string) (assist.Model, error) {
			// Asked for once a job, in the order they are in.
			if i++; i >= len(worked) {
				return nil, fmt.Errorf("asked for a model %d times", i+1)
			}
			m = &scriptedBuilder{}
			if does {
				m.moves = worked[i].Moves
			}
			return m, nil
		}}, func(r evals.JobResult) { told[r.Job] = m.told })
		if err != nil {
			t.Fatal(err)
		}
		for n, r := range done {
			if r.Job != worked[n].Name {
				t.Fatalf("job %d is %s, and its answer is for %s", n, r.Job, worked[n].Name)
			}
			if r.Right != does {
				t.Errorf("%s, done %v: right %v, %s; its last call came back with %q", r.Job, does, r.Right, strings.Join(r.Why, "; "), told[r.Job])
			}
		}
		sum := jobSum(done)
		t.Logf("a script and no model, which proves the machinery alone: %d of %d right, %d steps, %s", sum.Right, len(done), sum.Steps, sum.Took)
	}
}
