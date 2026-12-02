// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"bytes"
	"context"
	"errors"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/export"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/store"
	"time"
)

// stdinFrom points standard input at a file holding in for the rest of the
// test.
func stdinFrom(t *testing.T, in string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	saved := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = saved; f.Close() })
}

// `quilzo mcp` on standard input outlives a message over its limit and
// refuses what HTTP refuses, in the same words, then answers the next
// message. The scanner it read with stopped at the first message over
// eight megabytes: the server exited 1, answered nothing, and every later
// request on the stream was lost. And it answered a request with no
// version, or a null id, as if it were a good one.
func TestStandardInputOutlivesWhatItRefuses(t *testing.T) {
	root, secrets := storeWithTokenFor(t, auth.Binding{Principal: "ana", Role: auth.RoleAuthor, Resource: "/"})
	t.Setenv("QUILZO_TOKEN", secrets["ana"])
	huge := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", stdioMaxMessage) + `"}}`
	stdinFrom(t, strings.Join([]string{
		huge,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`[{"jsonrpc":"2.0","id":3,"method":"ping"}]`,
		`{"id":null,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":5,"method":"ping","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1999-01-01"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":6,"method":"ping"}`,
	}, "\r\n")) // a client on Windows ends its lines so
	_, out := captureStdout(t)
	err := cmdMCP(root, nil)
	replies := out()
	if err != nil {
		t.Fatalf("the server stopped: %v", err)
	}
	var got []mcp.Response
	for _, line := range strings.Split(strings.TrimSpace(replies), "\n") {
		var r mcp.Response
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v: %q", err, line)
		}
		got = append(got, r)
	}
	want := []struct {
		id   string
		code int
	}{
		{"", mcp.CodeInvalidRequest}, {"2", 0}, {"", mcp.CodeInvalidRequest}, {"", mcp.CodeInvalidRequest},
		{"5", mcp.CodeUnsupportedVersion}, {"6", 0},
	}
	if len(got) != len(want) {
		t.Fatalf("%d answers, want %d (the notification has none):\n%s", len(got), len(want), replies)
	}
	for i, w := range want {
		code := 0
		if got[i].Error != nil {
			code = got[i].Error.Code
		}
		if string(got[i].ID) != w.id || code != w.code {
			t.Errorf("answer %d: id %q code %d, want id %q code %d", i, got[i].ID, code, w.id, w.code)
		}
	}
	if msg := got[0].Error.Message; !strings.Contains(msg, fmt.Sprint(stdioMaxMessage)) {
		t.Errorf("the refusal does not give the limit: %s", msg)
	}
}

// Every argument an operation requires is one it takes, and leaving any
// out is invalid params on every operation, before its handler runs. A
// missing query was an internal error from find, a refusal from
// search_pages and invalid params from read_page, so an agent could not
// tell its own mistake from the server breaking or from a decision.
func TestEveryOperationSaysAMissingArgumentAlike(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	required := 0
	for _, op := range srv.Operations() {
		for _, name := range op.Required {
			if _, ok := op.Args[name]; !ok {
				t.Errorf("%s requires %q, which is not one of its arguments", op.Name, name)
			}
		}
		if len(op.Required) == 0 {
			continue
		}
		required++
		tool := "quilzo_read"
		switch {
		case op.Publishes:
			tool = "quilzo_publish"
		case op.Writes:
			tool = "quilzo_write"
		case strings.HasPrefix(op.Name, "check"):
			tool = "quilzo_check"
		}
		_, bad := callTool(t, srv, tool, op.Name, map[string]any{})
		if bad == nil {
			t.Errorf("%s ran without %v", op.Name, op.Required)
			continue
		}
		if bad.Code != mcp.CodeInvalidParams && bad.Code != mcp.CodeRefused {
			t.Errorf("%s answered a missing argument %d: %s", op.Name, bad.Code, bad.Message)
		}
		if bad.Code == mcp.CodeRefused && !slices.Contains([]string{"approval_approve"}, op.Name) {
			// A refusal here is the caller's authority, asked first; an
			// administrator has it, so it is the argument that was missing.
			t.Errorf("%s refused an administrator a call missing %v: %s", op.Name, op.Required, bad.Message)
		}
	}
	if required < 20 {
		t.Errorf("only %d operations declare what they require", required)
	}
}

// export_site answers in parts no larger than its bound, each saying where
// the next starts, and the parts together are the whole export. It answered
// with the whole site in one tool result, 8.8 MB for six large pages.
func TestExportSiteAnswersInParts(t *testing.T) {
	var files []export.File
	for i := range 12 {
		files = append(files, export.File{Path: fmt.Sprintf("p%02d.md", i), Body: []byte(strings.Repeat("w", 1000))})
	}
	files = append(files, export.File{Path: "big.md", Body: []byte(strings.Repeat("b", 5000))})
	var all strings.Builder
	from, parts := 0, 0
	for {
		part := exportPart([]string{"drafts left out"}, files, from, 3000)
		parts++
		if from > 0 && strings.Contains(part, "drafts left out") {
			t.Error("a later part repeats the notes")
		}
		body, rest, more := strings.Cut(part, "\nfiles ")
		if len(body) > 3000 && !strings.Contains(body, "big.md") {
			t.Errorf("part %d is %d bytes, over the bound", parts, len(body))
		}
		all.WriteString(body)
		if !more {
			break
		}
		var a, b, n, next int
		if _, err := fmt.Sscanf(rest, "%d to %d of %d; the rest from %d", &a, &b, &n, &next); err != nil || next <= from {
			t.Fatalf("part %d does not say where the next starts: %q", parts, rest)
		}
		from = next
		if parts > 20 {
			t.Fatal("the parts never end")
		}
	}
	for _, f := range files {
		if strings.Count(all.String(), "===== "+f.Path+" =====") != 1 {
			t.Errorf("%s is not in the parts exactly once", f.Path)
		}
	}
	if parts < 4 {
		t.Errorf("%d parts for 17 KB at a 3 KB bound", parts)
	}
}

// A call cancelled on standard input stops: its handler's context ends,
// nothing is answered for it, and the requests after it are answered. Read
// one message at a time with the call in between, the cancellation was
// read only once the call had finished, and a call waiting on a hung model
// waited out its two minutes for a client that had gone.
func TestACallCancelledOnStandardInputStops(t *testing.T) {
	root, _ := storeWithTokenFor(t, auth.Binding{Principal: "ana", Role: auth.RoleAuthor, Resource: "/"})
	srv := mcp.NewServer("quilzo", "test")
	srv.Authorise = func(mcp.Operation) error { return nil }
	stopped := make(chan error, 1)
	srv.Register(mcp.Operation{Name: "wait_for_model", Summary: "waits", NeedsRole: "reader"},
		func(ctx context.Context, _ map[string]any) (any, error) {
			select {
			case <-ctx.Done():
				stopped <- ctx.Err()
				return nil, ctx.Err()
			case <-time.After(30 * time.Second):
				stopped <- nil
				return "the model answered", nil
			}
		})
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"quilzo_read","arguments":{"operation":"wait_for_model"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"the person closed the window"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	began := time.Now()
	if err := serveStdio(root, srv, &Caller{Name: "ana", Kind: audit.KindHuman, Verified: true}, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatalf("the call was not cancelled: %v", err)
	}
	if time.Since(began) > 10*time.Second {
		t.Errorf("the cancelled call held the server for %s", time.Since(began))
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":2`) {
		t.Errorf("answered %q; want only the ping", out.String())
	}
}
