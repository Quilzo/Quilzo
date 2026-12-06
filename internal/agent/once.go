// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// One side effect for one intent.
//
// An action that changes something can be done and not heard back from:
// the far side wrote the record and the answer was lost, or the process
// stopped between doing it and writing down that it had. Told it failed,
// the model asks for it again; continued, the run asks the model afresh;
// approved again, a person lets it go twice. Each of those did it twice.
//
// So three things are kept apart that a failure used to run together:
//
//   - Begun. Before an action that changes something is performed, the
//     run's record says it has begun (Trace.Begun, written by
//     Runner.Begin). A run that stops before the action answers is
//     continued with that step in doubt, never as if it had not been
//     tried; and an approved action's answer is written in the same
//     record, so an approval is used once: after a crash the run is no
//     longer waiting, and a second approval of the same step is refused.
//   - In doubt. A performer that got no answer says so (InDoubt): the
//     step is kept as in doubt, not failed, and the model is told it may
//     have been done.
//   - Repeated. An action that asks again for what an in-doubt step asked
//     for (SameAction) is sent as that step was: with that step's key
//     (RepeatOf), so a far side that keeps idempotency keys answers it as
//     the first time, and that answer settles the step (SettledBy). Where
//     nothing says the far side does (KeepsKeys), it waits for a person,
//     with the reason, and is never earned away.
//
// A legitimate recovery is never blocked: a far side that keeps keys is
// asked again at once, and anything else is one person's decision away.

// ErrInDoubt is a failure after which an action that changes something
// may have been done all the same.
var ErrInDoubt = errors.New("no answer came back, so whether it was done is not known")

type inDoubt struct{ err error }

func (e inDoubt) Error() string   { return e.err.Error() }
func (e inDoubt) Unwrap() []error { return []error{e.err, ErrInDoubt} }

// InDoubt marks err as a failure after which the action may have been
// done: no answer came back, or one saying the far side failed part way.
func InDoubt(err error) error {
	if err == nil || errors.Is(err, ErrInDoubt) {
		return err
	}
	return inDoubt{err}
}

// RepeatPrefix begins why a run waits before doing again what may already
// have been done. Such a wait is never earned away (Earnable).
const RepeatPrefix = "it may already have been done: "

// acting are the hands' actions that act on what they reach: a press, a
// keystroke, a choice, a file put into a page, a sign-in. Opening an
// address and reading a page are not; what they send is the breaker's.
var acting = map[string]bool{
	"browser_click": true, "browser_type": true, "browser_choose": true, "browser_check": true,
	"browser_key": true, "browser_upload": true, "browser_sign_in": true,
	"desktop_press": true, "desktop_type": true, "desktop_key": true,
}

// Changes reports whether an action changes something beyond the run's
// own reading: a write to the store, a tool declared as one that changes
// something, a hand-off, or a hand acting on a page. The host adds the
// agent interface's writes (Runner.Changes).
func (s *Session) Changes(a Action) bool {
	switch {
	case a.Delegate != "":
		return true
	case strings.TrimSpace(a.Tool) != "":
		t, ok := s.ToolFor(a.Tool)
		return ok && t.Writes
	}
	return IsWrite(a.Op) || acting[a.Op]
}

// SameAction reports whether two actions ask for the same thing: the same
// operation, tool or delegate, with the same input.
func SameAction(a, b Action) bool {
	if a.Op != b.Op || strings.TrimSpace(a.Tool) != strings.TrimSpace(b.Tool) ||
		strings.TrimSpace(a.Delegate) != strings.TrimSpace(b.Delegate) {
		return false
	}
	// Marshalled, a map's keys are in order, so equal inputs are equal
	// bytes; an input that cannot be marshalled is never the same.
	x, err1 := json.Marshal(a.Input)
	y, err2 := json.Marshal(b.Input)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// inDoubtOf is the latest step, not settled since, that may have done what
// a asks for.
func inDoubtOf(steps []Step, a Action) (Step, bool) {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].InDoubt && steps[i].SettledBy == 0 && SameAction(steps[i].Action, a) {
			return steps[i], true
		}
	}
	return Step{}, false
}

// repeatWhy is why an action waits for a person as a repeat of step n.
func repeatWhy(n int) string {
	return RepeatPrefix + fmt.Sprintf("step %d asked for the same and no answer came back, so it may have been "+
		"done, and nothing says where it goes would answer a repeat as the first time; sent again, it may be done twice", n)
}

type repeatKey struct{}

// WithRepeat says the action performed under ctx asks again for what step
// n asked for, and is to be sent as that step was: with its key. run is
// the run that took that step when it is not this one (Step.Run), and
// empty when it is.
func WithRepeat(ctx context.Context, run string, n int) context.Context {
	return context.WithValue(ctx, repeatKey{}, stepRef{run, n})
}

// RepeatOf is the step whose action this one repeats, when it does, and
// the run that took it when that is another.
func RepeatOf(ctx context.Context) (run string, n int, ok bool) {
	v, ok := ctx.Value(repeatKey{}).(stepRef)
	return v.run, v.n, ok
}

// KeyStep is the step an action performed under ctx is named by, for the
// key its write carries: the step it repeats, or its own.
func KeyStep(ctx context.Context) (run string, n int, ok bool) {
	run, n, ok = StepOf(ctx)
	if r, m, rep := RepeatOf(ctx); ok && rep {
		n = m
		if r != "" {
			run = r
		}
	}
	return run, n, ok
}

// stoppedWhileDoing is what an in-doubt step that the run stopped during
// says, and what the model is told of it.
const stoppedWhileDoing = "the run stopped while this was being done, so whether it was done is not known"

// inDoubtSaid is how the model is told of an in-doubt step, in this
// program's words: a model is shown a failure's error and nothing else,
// fenced when it came from outside, so what it may make of one is said
// apart, as a note it can trust.
func inDoubtSaid(what string) string {
	return "in doubt: " + what + " got no answer, so whether it was done is not known, and it may have been. " +
		"Asked for again, it is sent as before, with the same key, and waits for a person unless where it goes " +
		"answers a repeat as the first time"
}

// inDoubtSeen is what the model sees of an in-doubt step: the failure, and
// the note saying it may have been done.
func inDoubtSeen(a Action, err error) []Observation {
	return []Observation{{From: from(a), Err: err, Body: "failed: " + err.Error()},
		{From: "quilzo", Body: inDoubtSaid(from(a)), Trusted: true}}
}
