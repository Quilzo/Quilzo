// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/store"
)

// A run's own record, asked for again by a step repeating one in doubt, is
// sent with that step's key, so the store answers it as the first time and
// makes one record; another step makes another. The agent interface's
// writes are where a repeat goes without a person, since the store keeps
// their keys.
func TestARunsOwnRecordAskedForAgainIsMadeOnce(t *testing.T) {
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	m := agent.Manifest{Name: "clerk", Kind: agent.KindTask, Purpose: "keep the orders",
		Capabilities: []string{"write_record", "list_records"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 6, Tools: 2, Duration: agent.Duration(time.Minute)}}
	call := platformCall(root, s, asAdmin("dana"), agent.NewSession(m, nil), "dana")
	args := map[string]any{"collection": "orders", "fields": map[string]any{"item": "tea"}}
	first, err := call(agent.WithStep(context.Background(), "run-1", 3), "write_record", true, args)
	if err != nil {
		t.Fatal(err)
	}
	repeat := agent.WithRepeat(agent.WithStep(context.Background(), "run-1", 5), "", 3)
	again, err := call(repeat, "write_record", true, args)
	if err != nil || again != first {
		t.Fatalf("the repeat: %q %v, the first %q", again, err, first)
	}
	list := func() int {
		out, err := call(context.Background(), "list_records", false, map[string]any{"collection": "orders"})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(out, `"item"`)
	}
	if n := list(); n != 1 {
		t.Fatalf("%d records", n)
	}
	if _, err := call(agent.WithStep(context.Background(), "run-1", 6), "write_record", true, args); err != nil || list() != 2 {
		t.Fatalf("another step: %v, %d records", err, list())
	}
	keeps := keepsKeysAt(root)
	if !keeps(agent.Action{Op: "write_record"}) || keeps(agent.Action{Op: "list_records"}) {
		t.Fatal("the agent interface's writes are not said to keep their keys")
	}

	// And an outside agent's quilzo_write with a key of its own.
	srv := buildMCP(root, s, asAdmin("sam"), "templates")
	write := func(key string) string {
		params, _ := json.Marshal(map[string]any{"name": "quilzo_write", "arguments": map[string]any{
			"operation": "write_record", "arguments": args, mcp.IdempotencyKey: key}})
		b, _ := json.Marshal(srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}))
		return string(b)
	}
	if a, b := write("order-77"), write("order-77"); a != b || strings.Contains(a, `"error"`) || list() != 3 {
		t.Fatalf("sent twice with its key: %s / %s, %d records", a, b, list())
	}
}
