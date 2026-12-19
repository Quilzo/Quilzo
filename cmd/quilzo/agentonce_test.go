// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/fetch"
)

// postedWith is a far side that loses the answers to the first lost calls
// it is sent, after doing nothing it can be seen to do, and then answers;
// it remembers the key each call carried.
func postedWith(t *testing.T, lost int) *[]string {
	t.Helper()
	keys := []string{}
	restTransport = func(_ context.Context, method, u string, _ []byte, h map[string]string) (*fetch.Result, error) {
		keys = append(keys, h["Idempotency-Key"])
		if len(keys) <= lost {
			return nil, &url.Error{Op: "Post", URL: u, Err: context.DeadlineExceeded}
		}
		return &fetch.Result{Status: 200, Body: []byte(`{"id":"p1"}`)}, nil
	}
	t.Cleanup(func() { restTransport = nil })
	return &keys
}

// askingAgainModel stands in for a model that posts, and, told the post may
// have been done, asks for it again; it is finished once a post answered.
func askingAgainModel(t *testing.T) {
	t.Helper()
	post, _ := json.Marshal(map[string]any{"op": "tool:post_update", "input": map[string]any{"text": "Our new post is up"}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		choice := `{"op":"done","say":"posted"}`
		if strings.Contains(body, "Nothing has been done yet") ||
			strings.Contains(body, "in doubt: ") && !strings.Contains(body, "p1") {
			choice = string(post)
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("QUILZO_MODEL_URL", srv.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
}

// keepsKeys declares the posting store's social API as keeping keys.
func keepsKeys(t *testing.T, root string) {
	t.Helper()
	set, err := loadIntegrations(root)
	if err != nil {
		t.Fatal(err)
	}
	set.Declared[0].KeepsKeys = true
	if err := saveJSON(integrationsPath(root), set); err != nil {
		t.Fatal(err)
	}
}

// A post whose answer was lost, asked for again by the model: sent with the
// first one's key, and waiting for a person first, since nothing says the
// far side keeps keys. The person's approval sends it as the first was;
// the run still says the first may have been done; and the list of writes
// that did not get through sends it again only when a person says they
// looked, never while the run itself waits on it.
func TestAPostWhoseAnswerWasLostIsNotPostedTwiceUnasked(t *testing.T) {
	root, _ := postingStore(t)
	keys := postedWith(t, 1)
	askingAgainModel(t)
	id, out, err := runAgentKept(context.Background(), root, "poster", "post the news", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	w := out.Trace.Waiting
	if len(*keys) != 1 || w == nil || w.N != 2 || !strings.HasPrefix(w.Why, agent.RepeatPrefix) {
		t.Fatalf("the repeat went without a person: keys %v, waiting %+v", *keys, w)
	}
	if !out.Trace.Steps[0].InDoubt {
		t.Fatalf("the post with no answer: %+v", out.Trace.Steps[0])
	}
	list, _ := loadUndelivered(root)
	if len(list) != 1 || !list[0].InDoubt || list[0].Key != (*keys)[0] || list[0].KeepsKeys {
		t.Fatalf("undelivered: %+v", list)
	}
	if _, err := resendUndelivered(context.Background(), root, list[0].Key, asAdmin("dana"), true); err == nil ||
		!strings.Contains(err.Error(), "decide there") {
		t.Fatalf("sent from the list while the run waits on it: %v", err)
	}
	done, err := continueAgentRun(context.Background(), root, id, approvedStep(t, root, id, asAdmin("sam")), asAdmin("sam"))
	if err != nil {
		t.Fatal(err)
	}
	if len(*keys) != 2 || (*keys)[1] != (*keys)[0] || !done.Trace.Complete {
		t.Fatalf("the approved repeat: keys %v, %+v", *keys, done.Trace)
	}
	if got := done.OutcomeAt(time.Now()); got != "in doubt" {
		t.Fatalf("a run whose first post may have been done as well is %q", got)
	}

	// From the list: not without saying it was looked at, then with its key.
	if _, err := resendUndelivered(context.Background(), root, list[0].Key, asAdmin("dana"), false); !errors.Is(err, errNoResend) {
		t.Fatalf("sent again to a far side keeping no keys, unchecked: %v", err)
	}
	said, err := resendUndelivered(context.Background(), root, list[0].Key, asAdmin("dana"), true)
	if err != nil || said != `{"id":"p1"}` || len(*keys) != 3 || (*keys)[2] != (*keys)[0] {
		t.Fatalf("sent again: %q %v, keys %v", said, err, *keys)
	}
	if list, _ := loadUndelivered(root); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
	if _, err := resendUndelivered(context.Background(), root, (*keys)[0], asAdmin("dana"), true); err == nil {
		t.Fatal("sent again once it was off the list")
	}
	log, _ := os.ReadFile(auditPath(root))
	if !strings.Contains(string(log), "integration.undelivered.resent") {
		t.Fatal("the resend is not on the record")
	}
}

// Where the far side keeps keys, the model's repeat goes at once, with the
// first one's key, and its answer settles the first: the run is complete,
// with nothing in doubt, and nothing is left on the list.
func TestAPostToAFarSideKeepingKeysIsSentAgainAtOnce(t *testing.T) {
	root, _ := postingStore(t)
	keepsKeys(t, root)
	// Every try of the first call is lost (it is tried again in the call,
	// with its key, since the far side keeps keys); the run's repeat is
	// answered.
	keys := postedWith(t, 3)
	askingAgainModel(t)
	_, out, err := runAgentKept(context.Background(), root, "poster", "post the news", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Trace.Waiting != nil || !out.Trace.Complete || len(*keys) != 4 {
		t.Fatalf("waiting %+v, keys %v", out.Trace.Waiting, *keys)
	}
	for _, k := range *keys {
		if k != (*keys)[0] {
			t.Fatalf("a repeat with another key: %v", *keys)
		}
	}
	if st := out.Trace.Steps[0]; !st.InDoubt || st.SettledBy != 2 || out.Receipt.InDoubt != 0 {
		t.Fatalf("step 1 %+v, receipt %+v", st, out.Receipt)
	}
	if list, _ := loadUndelivered(root); len(list) != 0 {
		t.Fatalf("a write answered as the first time is still listed: %+v", list)
	}
}

// While an approved post is made, the run's record says it has begun and
// is no longer waiting, so the approval is used once: had the process
// died there, a second approval is refused, and the run continued keeps
// the post in doubt and waits before posting again.
func TestAnApprovedPostIsWrittenDownBeforeItIsMade(t *testing.T) {
	root, _ := postingStore(t)
	if err := os.RemoveAll(evalResultsDir(root, "poster")); err != nil {
		t.Fatal(err)
	}
	askingAgainModel(t)
	id, out, err := runAgentKept(context.Background(), root, "poster", "post the news", true, asAdmin("dana"))
	if err != nil || out.Trace.Waiting == nil {
		t.Fatalf("not asking first: %v %+v", err, out.Trace)
	}
	posted := 0
	var during agent.Record
	restTransport = func(_ context.Context, method, u string, _ []byte, _ map[string]string) (*fetch.Result, error) {
		posted++
		during, _ = loadAgentRun(root, id)
		return &fetch.Result{Status: 200, Body: []byte(`{"id":"p1"}`)}, nil
	}
	if _, err := continueAgentRun(context.Background(), root, id, approvedStep(t, root, id, asAdmin("sam")), asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	if during.Trace.Waiting != nil || during.Trace.Begun == nil || during.Trace.Begun.Action.Tool != "post_update" {
		t.Fatalf("while the post was made the record said waiting %+v, begun %+v", during.Trace.Waiting, during.Trace.Begun)
	}
	// The process died there: the record is as it was then, and its lock
	// is there with nobody holding it.
	if !during.Held {
		t.Fatal("the run held no lock while it worked")
	}
	if err := writeAgentRun(root, during); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aliveLock(root, during), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, _ := loadAgentRun(root, id); rec.OutcomeAt(time.Now()) != "interrupted" {
		t.Fatalf("a run whose process died is %q", rec.OutcomeAt(time.Now()))
	}
	if _, err := continueAgentRun(context.Background(), root, id, &agent.Verdict{N: 1, Approve: true, By: "dana"},
		asAdmin("dana")); err == nil {
		t.Fatal("a second approval of a step already begun was taken")
	}
	again, err := continueAgentRun(context.Background(), root, id, nil, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if posted != 1 || !again.Trace.Steps[0].InDoubt || again.Trace.Waiting == nil ||
		!strings.HasPrefix(again.Trace.Waiting.Why, agent.RepeatPrefix) {
		t.Fatalf("continued: posted %d, steps %+v, waiting %+v", posted, again.Trace.Steps, again.Trace.Waiting)
	}
}

// Run again from after a post in doubt, the run keeps that step as the
// step of the run that took it: asking for the post again sends that run's
// key, so a far side keeping keys answers it as the first time.
func TestARunMadeAgainRepeatsWithTheFirstRunsKey(t *testing.T) {
	root, _ := postingStore(t)
	keepsKeys(t, root)
	keys := postedWith(t, 3)
	postingModel(t, "Our new post is up")
	id, out, err := runAgentKept(context.Background(), root, "poster", "post the news", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if !out.Trace.Steps[0].InDoubt || out.Receipt.InDoubt != 1 || len(*keys) != 3 {
		t.Fatalf("the first run: %+v, keys %v", out.Trace.Steps, *keys)
	}
	askingAgainModel(t)
	again, err := replayAgentRun(context.Background(), root, id, 1, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := loadAgentRun(root, again)
	if err != nil {
		t.Fatal(err)
	}
	if len(*keys) != 4 || (*keys)[3] != (*keys)[0] {
		t.Fatalf("run again, the repeat went with another key: %v", *keys)
	}
	if st := rec.Trace.Steps[0]; st.Run != id || st.SettledBy != 2 || rec.Receipt.InDoubt != 0 {
		t.Fatalf("the step kept: %+v, receipt %+v", st, rec.Receipt)
	}
}
