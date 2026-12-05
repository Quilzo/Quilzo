// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/waiting"
)

// Letting a step a run waits on go ahead: the person's passkey signs the
// hash of exactly what the step is (waiting.StepDecision), and the run
// holds the action it is about to take to that hash before it takes it.
// One step from its run's page, or the same action waiting in several runs
// from Approvals, by the one path: /agents/steps/challenge asks for a
// challenge over the hash of what the steps named in its address show now,
// and /agents/steps/approve takes the passkey's assertion over it.
//
// A click approved what the page showed when it was drawn, and nothing
// tied that to what then ran; a run that changed meanwhile, or a session
// somebody else held, went ahead on it. Now the signature is over the
// hash, the hash is shown beside the button, and the command line types
// the same hash back.

// maxStepsTogether is how many runs one signature lets go ahead.
const maxStepsTogether = 50

// stepsOf reads the steps a ceremony is about from its address: s=RUN:STEP,
// once for each.
func stepsOf(q url.Values) ([]RunStep, error) {
	raw := q["s"]
	if len(raw) == 0 || len(raw) > maxStepsTogether {
		return nil, fmt.Errorf("say which steps to let go ahead, at most %d at once", maxStepsTogether)
	}
	out := make([]RunStep, 0, len(raw))
	for _, v := range raw {
		id, n, ok := strings.Cut(v, ":")
		step, err := strconv.Atoi(n)
		if !ok || err != nil || step < 1 || !agent.ValidRecordID(id) {
			return nil, fmt.Errorf("%q does not name a run and a step", clipText(v, 80))
		}
		out = append(out, RunStep{Run: id, Step: step})
	}
	return out, nil
}

// stepsPath is the address of a ceremony over some steps.
func stepsPath(what string, steps []RunStep) string {
	q := url.Values{}
	for _, st := range steps {
		q.Add("s", st.Run+":"+strconv.Itoa(st.Step))
	}
	return "/agents/steps/" + what + "?" + q.Encode()
}

// errStepGone is a step that is not waiting for this person to approve it
// as it was named: answered meanwhile, asked too long ago, a question, or
// not theirs to decide.
var errStepGone = errors.New("not waiting for you to approve it")

// stepsDecision is what a person approving these steps is shown, as each
// stands now: one step's decision, or the one surface naming each when the
// same action waits in several runs, and each step's own. Each has to be on the person's own
// list of what waits (waiting.List, asked of the session), so who may
// decide is decided where it always is; several go together only where
// that list puts them together.
func (s *Server) stepsDecision(p principal, steps []RunStep, now time.Time) (approval.Decision, []approval.Decision, error) {
	if s.Agents == nil || s.Agents.RunGet == nil || s.Agents.Approve == nil {
		return approval.Decision{}, nil, fmt.Errorf("%w: this build approves no agent's step here", register.ErrNotFound)
	}
	listed := map[string]approvalItem{}
	for _, it := range s.runApprovalsFor(p, now) {
		listed[it.RunID+":"+strconv.Itoa(it.Step)] = it
	}
	var ds []approval.Decision
	for _, st := range steps {
		it, ok := listed[st.Run+":"+strconv.Itoa(st.Step)]
		switch {
		case !ok:
			return approval.Decision{}, nil, fmt.Errorf("%w: step %d of %s is %v", register.ErrNotFound, st.Step, st.Run, errStepGone)
		case it.Expired:
			return approval.Decision{}, nil, fmt.Errorf("%w: step %d of %s was asked too long ago to agree to; decline it, or run "+
				"the agent again", approval.ErrRefused, st.Step, st.Run)
		case len(steps) > 1 && it.Batch == "":
			return approval.Decision{}, nil, fmt.Errorf("%w: step %d of %s commits to what is decided on its own page (%s)",
				approval.ErrRefused, st.Step, st.Run, it.Commits)
		}
		rec, err := s.Agents.RunGet(st.Run)
		if err != nil {
			return approval.Decision{}, nil, fmt.Errorf("%w: %s: %v", register.ErrNotFound, st.Run, err)
		}
		d, ok, err := waiting.StepDecision(rec)
		if err != nil {
			return approval.Decision{}, nil, err
		}
		if !ok || rec.Trace.Waiting.N != st.Step {
			return approval.Decision{}, nil, fmt.Errorf("%w: step %d of %s is %v", register.ErrNotFound, st.Step, st.Run, errStepGone)
		}
		ds = append(ds, d)
	}
	all, err := approval.Together(ds)
	return all, ds, err
}

// handleStepApproval is the passkey ceremony over the steps runs wait on.
func (s *Server) handleStepApproval(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	what := strings.TrimPrefix(r.URL.Path, "/agents/steps/")
	if what != "challenge" && what != "approve" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this is a ceremony endpoint and takes a POST", http.StatusMethodNotAllowed)
		return
	}
	steps, err := stepsOf(r.URL.Query())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	d, each, err := s.stepsDecision(p, steps, time.Now().UTC())
	if what == "challenge" {
		if err != nil {
			approvalError(w, err)
			return
		}
		s.startCeremony(w, r, p, approval.ForDecision, d.Digest())
		return
	}
	if !fromScript(r) {
		s.withoutScript(w, r, p, consoleApproval(steps, each))
		return
	}
	if err != nil {
		approvalError(w, err)
		return
	}
	var body ceremonyBody
	if err := readJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	proof, code, err := s.passkeyProof(r, p, approval.ForDecision, body)
	if err != nil {
		writeJSONError(w, code, err)
		return
	}
	done, err := s.Agents.Approve(steps, s.approver(p), approval.Proof{Passkey: proof}, p.actor())
	if done == 0 && err != nil {
		approvalError(w, err)
		return
	}
	surface := d.Digest()
	said := fmt.Sprintf("Approved: your passkey signed %s, and step %d goes ahead exactly as it was shown.", surface, steps[0].Step)
	next := "/agents/run/" + steps[0].Run
	if len(steps) > 1 {
		said = fmt.Sprintf("Approved: your passkey signed %s, and %d went ahead, each exactly as it was shown.", surface, done)
		if err != nil {
			said = fmt.Sprintf("Approved: your passkey signed %s. %d went ahead; %d could not: %v", surface, done,
				len(steps)-done, err)
		}
		// Signed as a redirect's message is (flash.go), or the screen
		// would drop it as words this server did not write.
		next = signFlash(s.flashKey, "/approvals?m="+url.QueryEscape(said))
	} else if err != nil {
		said = fmt.Sprintf("Approved, as %s, but the run could not go on: %v", surface, err)
	}
	writeJSON(w, map[string]any{"surface": surface, "done": done, "said": said, "next": next})
}

// consoleApproval is the console's way to approve the same steps, each
// with the hash of what it is now when it waits for this person: the
// command line approves one step at a time.
func consoleApproval(steps []RunStep, each []approval.Decision) string {
	var lines []string
	for i, st := range steps {
		hash := "HASH"
		if len(each) == len(steps) {
			hash = string(each[i].Digest())
		}
		lines = append(lines, fmt.Sprintf("quilzo agent approve %s %d --surface %s", st.Run, st.Step, hash))
	}
	return strings.Join(lines, "; ")
}
