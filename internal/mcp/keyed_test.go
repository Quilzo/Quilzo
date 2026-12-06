// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/idempotency"
)

// keyedServer is a server keeping keys, whose one write makes a record each
// time it is done and answers with its number.
func keyedServer(t *testing.T) (*Server, *int) {
	t.Helper()
	s := NewServer("quilzo", "test")
	s.Authorise = allowAll
	s.Once, s.Scope = &idempotency.Store{Dir: t.TempDir()}, "mcp:dana"
	made := 0
	s.Register(Operation{Name: "write_record", Summary: "add a record", Writes: true, NeedsRole: "author",
		Args:  map[string]string{"collection": "the collection", "fields": "the fields"},
		Types: map[string]string{"fields": "object"}},
		func(ctx context.Context, a map[string]any) (any, error) {
			made++
			return map[string]any{"id": fmt.Sprintf("r%d", made)}, nil
		})
	s.Register(Operation{Name: "list_records", Summary: "list records"},
		func(ctx context.Context, a map[string]any) (any, error) { return "none", nil })
	return s, &made
}

func keyedWrite(key string, fields map[string]any) map[string]any {
	return map[string]any{"name": "quilzo_write", "arguments": map[string]any{
		"operation": "write_record", "arguments": map[string]any{"collection": "orders", "fields": fields},
		IdempotencyKey: key}}
}

// quilzo_write sent again with its key, operation and arguments is
// answered as the first time and not done again; with other arguments the
// key is refused; and the tool says it takes one.
func TestAWriteSentAgainWithItsKeyIsDoneOnce(t *testing.T) {
	s, made := keyedServer(t)
	first := text(t, call(t, s, "tools/call", keyedWrite("k-1", map[string]any{"item": "tea"})))
	again := text(t, call(t, s, "tools/call", keyedWrite("k-1", map[string]any{"item": "tea"})))
	if first != again || *made != 1 || !strings.Contains(first, "r1") {
		t.Fatalf("first %q, again %q, made %d", first, again, *made)
	}
	r := call(t, s, "tools/call", keyedWrite("k-1", map[string]any{"item": "coffee"}))
	if r.Error == nil || r.Error.Code != CodeInvalidParams || !strings.Contains(r.Error.Message, "new key") || *made != 1 {
		t.Fatalf("another write under the key: %+v, made %d", r.Error, *made)
	}
	text(t, call(t, s, "tools/call", keyedWrite("k-2", map[string]any{"item": "tea"})))
	if *made != 2 {
		t.Fatalf("a new key did not write: made %d", *made)
	}
	var schema map[string]any
	for _, tool := range s.Tools() {
		if tool.Name == "quilzo_write" {
			schema = tool.InputSchema
		}
	}
	if _, ok := schema["properties"].(map[string]any)[IdempotencyKey]; !ok {
		t.Fatal("quilzo_write does not say it takes a key")
	}
}

// A key whose write did not finish is refused as in doubt; one sent to a
// read, or to a server keeping none, is refused rather than ignored.
func TestAKeyIsNeverIgnored(t *testing.T) {
	s, made := keyedServer(t)
	func() {
		defer func() { recover() }()
		s.Once.Do("mcp:dana", "k-crash", "", func() (idempotency.Answer, bool, error) { panic("stopped") })
	}()
	// The digest the call names it by is not this one's, so the key is
	// another request's: refused as one, and nothing written.
	r := call(t, s, "tools/call", keyedWrite("k-crash", map[string]any{"item": "tea"}))
	if r.Error == nil || *made != 0 {
		t.Fatalf("%+v, made %d", r.Error, *made)
	}
	// Sent again exactly, after its process stopped part way.
	call(t, s, "tools/call", keyedWrite("k-3", map[string]any{"item": "tea"}))
	s.Register(Operation{Name: "write_page", Summary: "write", Writes: true, NeedsRole: "author"},
		func(ctx context.Context, a map[string]any) (any, error) { panic("stopped") })
	func() {
		defer func() { recover() }()
		call(t, s, "tools/call", map[string]any{"name": "quilzo_write", "arguments": map[string]any{
			"operation": "write_page", IdempotencyKey: "k-4"}})
	}()
	r = call(t, s, "tools/call", map[string]any{"name": "quilzo_write", "arguments": map[string]any{
		"operation": "write_page", IdempotencyKey: "k-4"}})
	if r.Error == nil || r.Error.Code != CodeRefused || !strings.Contains(r.Error.Message, "may have been done") {
		t.Fatalf("a write that did not finish: %+v", r.Error)
	}
	if data, _ := r.Error.Data.(map[string]any); data["in_doubt"] != true || data["retryable"] != false {
		t.Fatalf("not said to be in doubt: %+v", r.Error.Data)
	}

	r = call(t, s, "tools/call", map[string]any{"name": "quilzo_read", "arguments": map[string]any{
		"operation": "list_records", IdempotencyKey: "k-5"}})
	if r.Error == nil {
		t.Fatal("a read took a key")
	}
	s.Once = nil
	r = call(t, s, "tools/call", keyedWrite("k-6", map[string]any{"item": "tea"}))
	if r.Error == nil || *made != 1 {
		t.Fatalf("a server keeping no keys wrote: %+v, made %d", r.Error, *made)
	}
}

// A write done is kept under its key even when its answer cannot be
// written as text, so sending it again does not do it again.
func TestAWriteWhoseAnswerCannotBeWrittenIsStillDoneOnce(t *testing.T) {
	s, _ := keyedServer(t)
	done := 0
	s.Register(Operation{Name: "write_ratio", Summary: "write a ratio", Writes: true, NeedsRole: "author"},
		func(ctx context.Context, a map[string]any) (any, error) {
			done++
			return map[string]any{"ratio": math.NaN()}, nil
		})
	send := func() *Error {
		return call(t, s, "tools/call", map[string]any{"name": "quilzo_write", "arguments": map[string]any{
			"operation": "write_ratio", IdempotencyKey: "k-nan"}}).Error
	}
	if err := send(); err == nil || err.Code != CodeInternal {
		t.Fatalf("the first time: %+v", err)
	}
	if err := send(); err != nil || done != 1 {
		t.Fatalf("sent again: %+v, done %d times", err, done)
	}
}
