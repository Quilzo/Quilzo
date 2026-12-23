// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcpclient"
)

// Writes agents made that did not get through, after being tried as often
// as was safe (internal/mcpclient retries a write only with its
// idempotency key, and one that may have been done only where the far side
// keeps keys): listed for a person to see and settle. Which run and step,
// which integration and tool, the key, what the far side said, and whether
// it may have been done all the same; never the arguments, which the run's
// own record holds for whoever may read it.
//
// None is sent again by itself. The run that made it sends it again only
// when its model asks for the same, with the same key, and then only at
// once where the far side keeps keys (internal/agent/once.go); and a person
// sends it again from here, with the same key and the arguments the run's
// record holds. Sent again to a far side that keeps no keys, a write that
// was done is done twice, so that needs the person to say they looked.
//
//	quilzo integrations undelivered [--dismiss N | --clear | --resend KEY [--checked]]

// MaxUndelivered is how many are kept; past it the oldest go.
const MaxUndelivered = 500

var undeliveredMu sync.Mutex

func undeliveredPath(root string) string { return filepath.Join(root, "undelivered.jsonl") }

// keepUndelivered keeps one, and records that it happened.
func keepUndelivered(root string) func(agentexec.Undelivered) {
	return func(u agentexec.Undelivered) {
		undeliveredMu.Lock()
		defer undeliveredMu.Unlock()
		list, _ := loadUndelivered(root)
		list = append(list, u)
		if len(list) > MaxUndelivered {
			list = list[len(list)-MaxUndelivered:]
		}
		_ = saveUndelivered(root, list)
		record(root, audit.Record{Action: "integration.undelivered", Resource: "/integrations/" + u.Integration,
			Outcome: audit.Failure, Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"agent": u.Agent, "tool": u.Tool, "run": u.Run, "step": strconv.Itoa(u.Step), "write": u.Key}})
	}
}

// settleUndelivered takes off the list what was sent again with its key
// and answered, by a far side that keeps keys, as the first time.
func settleUndelivered(root string) func(key string) {
	return func(key string) {
		undeliveredMu.Lock()
		defer undeliveredMu.Unlock()
		list, err := loadUndelivered(root)
		if err != nil || key == "" {
			return
		}
		kept := list[:0]
		gone := 0
		for _, u := range list {
			if u.Key == key {
				gone++
				continue
			}
			kept = append(kept, u)
		}
		if gone == 0 || saveUndelivered(root, kept) != nil {
			return
		}
		record(root, audit.Record{Action: "integration.undelivered.settled", Resource: "/integrations",
			Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"write": key, "how": "sent again with its key and answered as the first time"}})
	}
}

func loadUndelivered(root string) ([]agentexec.Undelivered, error) {
	f, err := atomicfile.Open(undeliveredPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []agentexec.Undelivered
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 64<<10)
	for sc.Scan() {
		var u agentexec.Undelivered
		if json.Unmarshal(sc.Bytes(), &u) == nil {
			out = append(out, u)
		}
	}
	return out, sc.Err()
}

func saveUndelivered(root string, list []agentexec.Undelivered) error {
	if len(list) == 0 {
		if err := os.Remove(undeliveredPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	var b []byte
	for _, u := range list {
		line, err := json.Marshal(u)
		if err != nil {
			return err
		}
		b = append(append(b, line...), '\n')
	}
	return atomicfile.Write(undeliveredPath(root), b, 0o600)
}

// dismissUndelivered takes one off the list, by its place in it (1 is the
// oldest), or all of them when n is 0.
func dismissUndelivered(root string, n int) (int, error) {
	undeliveredMu.Lock()
	defer undeliveredMu.Unlock()
	list, err := loadUndelivered(root)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return len(list), saveUndelivered(root, nil)
	}
	if n < 1 || n > len(list) {
		return 0, errNotFound{fmt.Errorf("there is no undelivered write %d; there are %d", n, len(list))}
	}
	list = append(list[:n-1], list[n:]...)
	return 1, saveUndelivered(root, list)
}

// errNoResend is a write that is not sent again from here, said with why
// and what the person can do instead.
var errNoResend = errors.New("it cannot be sent again from here")

// resendUndelivered sends one undelivered write again, as a person: the
// call its run's record holds, to the integration it went to, with the key
// it was first sent with, so a far side that keeps keys answers it as the
// first time. To one that keeps none it is sent only when the person says
// they looked there and it was not done (checked). Answered, it comes off
// the list; failed, the list says how.
func resendUndelivered(ctx context.Context, root, key string, caller *Caller, checked bool) (string, error) {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return "", err
	}
	// One at a time, from any process: two people sending the same write
	// again at once would send it twice.
	unlock, err := atomicfile.Lock(undeliveredPath(root) + ".resend.lock")
	if err != nil {
		return "", err
	}
	defer unlock()
	list, err := loadUndelivered(root)
	if err != nil {
		return "", err
	}
	var u *agentexec.Undelivered
	for i := range list {
		if key != "" && list[i].Key == key {
			u = &list[i]
		}
	}
	if u == nil {
		return "", errNotFound{fmt.Errorf("no undelivered write has the key %q: it was sent again or taken off the list already", clip(key, 80))}
	}
	refused := func(why string, args ...any) (string, error) {
		return "", fmt.Errorf("%w: %s", errNoResend, fmt.Sprintf(why, args...))
	}
	if u.Run == "" || u.Step < 1 {
		return refused("it names no run, so what it sent is not kept here; settle it at %s and take it off the list", u.Integration)
	}
	rec, err := loadAgentRun(root, u.Run)
	if err != nil {
		return refused("the record of %s, which holds what it sent, cannot be read (%v)", u.Run, err)
	}
	var step *agent.Step
	for i := range rec.Trace.Steps {
		if rec.Trace.Steps[i].N == u.Step {
			step = &rec.Trace.Steps[i]
		}
	}
	if step == nil || strings.TrimSpace(step.Action.Tool) != u.Tool {
		return refused("%s has no step %d calling %s", u.Run, u.Step, u.Tool)
	}
	// The run itself may send it again: it is going on, or it waits for a
	// person to decide on exactly that. Decided there, not here as well.
	switch o := rec.OutcomeAt(time.Now()); {
	case o == agent.Running:
		return refused("%s is going on, and may send it again itself", u.Run)
	case rec.Trace.Waiting != nil && agent.SameAction(rec.Trace.Waiting.Action, step.Action):
		return refused("%s waits for a person to decide on sending it again: decide there", u.Run)
	}
	in, err := oneIntegration(root, u.Integration)
	if err != nil {
		return "", err
	}
	if in.Connection != "" && (caller == nil || caller.Name != rec.By) {
		return refused("it went with %s's connected account at %s, so only they can send it again", rec.By, in.Connection)
	}
	if !in.KeepsKeys && !checked {
		return refused("%s is not declared as keeping idempotency keys, so if it was done, sending it again does it twice. "+
			"Look at %s first; when it was not done, send it again saying you checked", in.Name, in.Name)
	}
	args, err := agentexec.Args(in, u.Tool, step.Action.Input)
	if err != nil {
		return "", err
	}
	ctx = mcpclient.WithIdempotencyKey(agent.WithPersonApproval(ctx), u.Key)
	settle := func(error) {}
	if op, ok := in.Operation(u.Tool); ok && op.Pays != nil {
		if settle, err = (payer{root: root, run: func() string { return u.Run }}).Charge(ctx, u.Agent, in, op, args); err != nil {
			return "", err
		}
	}
	by := ""
	if caller != nil {
		by = caller.Name
	}
	out, cerr := newMCPClientFor(root, actingFor(caller)).Call(ctx, in, u.Tool, args)
	settle(cerr)
	detail := map[string]string{"write": u.Key, "run": u.Run, "step": strconv.Itoa(u.Step), "tool": u.Tool,
		"integration": u.Integration}
	if checked {
		detail["checked"] = by + " said it was not done there"
	}
	undeliveredMu.Lock()
	defer undeliveredMu.Unlock()
	now, _ := loadUndelivered(root)
	kept := now[:0]
	for _, v := range now {
		switch {
		case v.Key != u.Key:
			kept = append(kept, v)
		case cerr != nil:
			v.At, v.Error, v.InDoubt = time.Now().UTC(), clip(cerr.Error(), 300), errors.Is(cerr, agent.ErrInDoubt)
			kept = append(kept, v)
		}
	}
	_ = saveUndelivered(root, kept)
	if cerr != nil {
		detail["error"] = clip(cerr.Error(), 300)
		record(root, caller.auditRecord("integration.undelivered.resent", "/integrations/"+u.Integration, audit.Failure, detail))
		return "", farError{cerr}
	}
	record(root, caller.auditRecord("integration.undelivered.resent", "/integrations/"+u.Integration, audit.Success, detail))
	return out, nil
}

// integrationsUndelivered is quilzo integrations undelivered.
func integrationsUndelivered(root string, args []string) error {
	caller := resolveCaller(root, flagToken)
	dismiss, clear, resend, checked := 0, false, "", false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--clear":
			clear = true
		case "--checked":
			checked = true
		case "--resend":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return errors.New("--resend needs the key the list shows")
			}
			resend, i = args[i+1], i+1
		case "--dismiss":
			if i+1 >= len(args) {
				return errors.New("--dismiss needs the number the list shows")
			}
			v, err := strconv.Atoi(args[i+1])
			if err != nil || v < 1 {
				return errors.New("--dismiss needs the number the list shows")
			}
			dismiss, i = v, i+1
		default:
			return errMisused{fmt.Errorf("usage: quilzo integrations undelivered [--dismiss N | --clear | --resend KEY [--checked]]")}
		}
	}
	if resend != "" {
		if clear || dismiss > 0 {
			return errMisused{errors.New("send one again, or take some off the list: not both at once")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out, err := resendUndelivered(ctx, root, resend, caller, checked)
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"resent": resend, "answer": out}) {
			return nil
		}
		w.Human("  %ssent again with its key, and answered; taken off the list%s\n", green, reset)
		fmt.Println(forTerminal(out))
		return nil
	}
	if checked {
		return errMisused{errors.New("--checked goes with --resend")}
	}
	if clear || dismiss > 0 {
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return err
		}
		n, err := dismissUndelivered(root, dismiss)
		if err != nil {
			return err
		}
		record(root, caller.auditRecord("integration.undelivered.dismissed", "/integrations", audit.Success,
			map[string]string{"count": strconv.Itoa(n)}))
		w.Human("  %sdismissed %d%s\n", green, n, reset)
		return nil
	}
	list, err := loadUndelivered(root)
	if err != nil {
		return err
	}
	if w.JSON(list) {
		return nil
	}
	if len(list) == 0 {
		w.Human("  %severy write agents made got through%s\n", green, reset)
		return nil
	}
	for i, u := range list {
		w.Human("%s%d%s  %s%s %s%s by %s, %s\n", bold, i+1, reset, yellow, u.Integration, u.Tool, reset, u.Agent,
			u.At.Local().Format("2 Jan 15:04"))
		// What the far side said, as text: printed as it answered, a
		// server that failed a write could clear the line saying so and
		// print one of its own, and the write would read as delivered.
		w.Human("    %s%s%s\n", dim, onOneLine(u.Error), reset)
		if u.InDoubt {
			w.Human("    %sno answer came back, so it may have been done all the same%s\n", yellow, reset)
		}
		if u.Run != "" {
			w.Human("    %srun %s, step %d, key %s%s\n", dim, u.Run, u.Step, u.Key, reset)
		}
	}
	w.Human("\n  %snot sent again by itself: settle it at the far side, then quilzo integrations undelivered --dismiss N;\n"+
		"  or send it again with its key: quilzo integrations undelivered --resend KEY (adding --checked, once you have\n"+
		"  looked and it was not done, where the far side is not declared as keeping keys)%s\n", dim, reset)
	return nil
}
