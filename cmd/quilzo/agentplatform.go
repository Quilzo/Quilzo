// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/store"
)

// platformCall performs one of the agent interface's operations for a run
// (internal/agentexec, Bridged), exactly as an outside agent's call would
// be: the read or write tool, the role the operation needs checked against
// the run's caller, and the handler's own checks and records. The
// interface is built once, when the run first needs it, for the caller
// acting in sess, so what its operations spend on models is the run's.
//
// What its operations write in the draft is written for startedBy, the
// person who started the run, as its write_page is (writesFor).
func platformCall(root string, s *store.Store, caller *Caller, sess *agent.Session,
	startedBy string) func(context.Context, string, bool, map[string]any) (string, error) {
	var (
		once sync.Once
		srv  *mcp.Server
	)
	return func(ctx context.Context, op string, writes bool, args map[string]any) (string, error) {
		once.Do(func() {
			inRun := *caller
			inRun.run, inRun.runFor = sess, startedBy
			srv = buildMCP(root, s, &inRun, "templates")
		})
		tool := "quilzo_read"
		if writes {
			tool = "quilzo_write"
			if i := slices.IndexFunc(srv.Operations(), func(o mcp.Operation) bool { return o.Name == op && o.Publishes }); i >= 0 {
				tool = "quilzo_publish"
			}
		}
		call := map[string]any{"operation": op, "arguments": args}
		// A write is sent with its step's key, so a step asking again for
		// what one in doubt asked for is answered as the first time, as a
		// far side keeping keys answers it (keepsKeysAt).
		if key := agentexec.StepKey(ctx, "quilzo", op); writes && key != "" {
			call[mcp.IdempotencyKey] = key
		}
		params, err := json.Marshal(map[string]any{"name": tool, "arguments": call})
		if err != nil {
			return "", err
		}
		// Under the run's context, so what an operation asks a model carries
		// the class of what the run has read (internal/dataclass), and stops
		// when the run does.
		resp := srv.HandleContext(ctx, mcp.Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
		if resp.Error != nil {
			err := errors.New(resp.Error.Message)
			if data, ok := resp.Error.Data.(map[string]any); ok && data["in_doubt"] == true {
				// The first time began and did not finish: it may have been
				// done.
				return "", agent.InDoubt(err)
			}
			return "", err
		}
		b, err := json.Marshal(resp.Result)
		if err != nil {
			return "", err
		}
		var r struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(b, &r); err != nil || len(r.Content) == 0 {
			return "", errors.New(op + " answered nothing")
		}
		return r.Content[0].Text, nil
	}
}

// readClass labels the run the caller acts in, when it acts in one, with
// the class of data it is about to be answered, what naming it, and
// refuses the read when no model the run may use accepts that class: read,
// it could be sent to none of them. For a read whose class is its
// record's (register_show), said by the read once it knows the record; a
// read whose class is known beforehand says it in its module
// (cliModule.runReads).
func (c *Caller) readClass(root string, cl dataclass.Class, what string) error {
	if c == nil || c.run == nil || !cl.Valid() {
		return nil
	}
	if top := runAccepts(root); cl.Above(top) {
		return &mcp.Refusal{Reason: dataclass.Beyond(what, cl, top).Error()}
	}
	c.run.ReadClass(cl, what)
	return nil
}

// writesFor is who a change this caller makes in the draft is recorded
// under, as the person it was written for: the person who started the run
// it acts in, when it acts in one, and otherwise the caller.
//
// A run that waited for a person goes on as whoever answered it, and the
// agent interface is built for that caller. So the record dana's run wrote,
// let through by sam, was recorded under sam, as written for him, and with
// a count of approvals set dana approved what her own run wrote. Who may
// do it is still asked of the caller.
func (c *Caller) writesFor() string {
	if c.runFor != "" {
		return c.runFor
	}
	return c.Name
}

// chargeRun counts a model call the caller's operation made against the
// run it acts in, when it acts in one: the tokens the model reported and
// what the gateway priced them at, as ChargedTo counts a completion. It is
// for a call ChargedTo cannot wrap, such as the vector of a question a
// chatbot embeds (chatbotMeaning).
func (c *Caller) chargeRun(u assist.Usage, cost int64) {
	if c == nil || c.run == nil {
		return
	}
	c.run.Tokens(u.In + u.Out)
	c.run.Charge(cost)
}

// chargedToRun is m charged to the run the caller acts in, when it acts in
// one, as the agent's own calls and its deciders' are.
//
// ask_assistant asked its chatbot's model on the chatbot's account alone,
// so a run with a money budget could spend past it by asking a chatbot,
// and its receipt priced the agent's own calls only.
func (c *Caller) chargedToRun(m assistant.Model) assistant.Model {
	if c == nil || c.run == nil || m == nil {
		return m
	}
	return agentexec.ChargedTo(c.run, m)
}
