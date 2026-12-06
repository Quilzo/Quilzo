// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/dataclass"
)

// A read whose answer is of a class no model the run may use accepts is
// refused before it is made, since the answer could be sent to none of
// them; one a model accepts labels the run before it is read. A read the
// host says nothing about, and a write, are left to the operation.
func TestARunReadsOnlyWhatAModelItMayUseAccepts(t *testing.T) {
	m := agent.Manifest{Name: "clerk", Kind: agent.KindTask, Purpose: "x",
		Capabilities: []string{"list_records", "pipeline_status", "write_record"},
		Budget:       agent.Budget{Steps: 9, Tools: 1, Duration: agent.Duration(time.Minute)}}
	classes := map[string]dataclass.Class{"list_records": dataclass.Restricted, "write_record": dataclass.Restricted}
	accepts := dataclass.Internal
	var called []string
	run := func() (*agent.Session, func(context.Context, agent.Action) (string, error)) {
		s := agent.NewSession(m, nil)
		return s, WithPlatform(Platform{
			Call: func(_ context.Context, op string, _ bool, _ map[string]any) (string, error) {
				called = append(called, op)
				return "ok", nil
			},
			Class: func(op string) (dataclass.Class, bool) {
				c, ok := classes[op]
				return c, ok
			},
			Accepts: func() dataclass.Class { return accepts },
		}, s, func(context.Context, agent.Action) (string, error) { return "", nil })
	}

	s, perform := run()
	_, err := perform(context.Background(), agent.Action{Op: "list_records"})
	if err == nil || !strings.Contains(err.Error(), "restricted data") || !strings.Contains(err.Error(), "--accepts restricted") {
		t.Fatalf("a restricted read with models accepting internal: %v", err)
	}
	if len(called) != 0 || s.Class() != "" {
		t.Fatalf("refused, and still read %v, labelled %q", called, s.Class())
	}
	// Said nothing about, or a write: as before.
	if _, err := perform(context.Background(), agent.Action{Op: "pipeline_status"}); err != nil {
		t.Fatal(err)
	}
	if _, err := perform(context.Background(), agent.Action{Op: "write_record"}); err != nil {
		t.Fatal(err)
	}
	if s.Class() != "" {
		t.Fatalf("labelled %q by a read nobody classed and a write", s.Class())
	}

	accepts = dataclass.Restricted
	called = nil
	s, perform = run()
	if _, err := perform(context.Background(), agent.Action{Op: "list_records"}); err != nil {
		t.Fatal(err)
	}
	if s.Class() != dataclass.Restricted || len(called) != 1 || len(s.Private()) != 1 {
		t.Fatalf("labelled %q, called %v, private %v", s.Class(), called, s.Private())
	}
}
