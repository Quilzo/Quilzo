// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/store"
)

// A run reads the register only where a model it may use accepts what it
// reads: with the models accepting internal, as every model does unless it
// is declared otherwise, a restricted kind is refused with what to
// declare, and an internal one is read; once a route is declared to accept
// restricted data, the restricted kind is read and the run carries its
// class. The module's own reads say their class the same way.
func TestARunReadsTheRegisterOnlyWhereItsModelsAcceptWhatItReads(t *testing.T) {
	t.Setenv("QUILZO_MODEL_URL", "")
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	m := agent.Manifest{Name: "auditor", Kind: agent.KindTask, Purpose: "read the register",
		Capabilities: []string{"register_kinds", "register_list", "control_list", "control_tests"},
		Autonomy:     agent.AutonomyDraft,
		Budget:       agent.Budget{Steps: 12, Tools: 1, Duration: agent.Duration(time.Minute)}}
	run := func() (*agent.Session, func(agent.Action) (string, error)) {
		sess := agent.NewSession(m, nil)
		perform := agentexec.WithPlatform(agentexec.Platform{
			Call:    platformCall(root, s, asAdmin("dana"), sess, "dana"),
			Class:   runReadClass,
			Accepts: func() dataclass.Class { return runAccepts(root) },
		}, sess, func(context.Context, agent.Action) (string, error) { return "", nil })
		return sess, func(a agent.Action) (string, error) { return perform(context.Background(), a) }
	}
	incidents := agent.Action{Op: "register_list", Input: map[string]any{"kind": "incident"}}
	tests := agent.Action{Op: "control_tests"}

	sess, perform := run()
	if _, err := perform(agent.Action{Op: "register_kinds"}); err != nil {
		t.Fatal(err)
	}
	if _, err := perform(agent.Action{Op: "register_list", Input: map[string]any{"kind": "control"}}); err != nil {
		t.Fatal(err)
	}
	if sess.Class() != dataclass.Internal {
		t.Fatalf("after the kinds and the controls, labelled %q", sess.Class())
	}
	for _, a := range []agent.Action{incidents, tests} {
		_, err := perform(a)
		if err == nil || !strings.Contains(err.Error(), "restricted data") || !strings.Contains(err.Error(), "--accepts restricted") {
			t.Fatalf("%s with the models accepting internal: %v", a.Op, err)
		}
	}
	if sess.Class() != dataclass.Internal {
		t.Fatalf("refused, and labelled %q", sess.Class())
	}

	if err := cmdGateway(root, []string{"route", "add", "inhouse", "--url", "http://localhost:1/v1",
		"--model", "small", "--accepts", "restricted"}); err != nil {
		t.Fatal(err)
	}
	sess, perform = run()
	if _, err := perform(incidents); err != nil {
		t.Fatal(err)
	}
	if sess.Class() != dataclass.Restricted {
		t.Fatalf("after reading the incidents, labelled %q", sess.Class())
	}
	if _, err := perform(tests); err != nil {
		t.Fatal(err)
	}
}
