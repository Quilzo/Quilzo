// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/dataclass"
)

// What an agent run achieved, in a form somebody can be billed for.
//
// # Why a CMS has an opinion about this
//
// The pricing model for agentic software is moving from seats to outcomes —
// per resolved case, per completed transaction, per prevented error — and
// Gartner expects a large share of enterprise spend to follow it. Two facts
// from that market decide the shape of this file.
//
// The first is that 78% of IT leaders reported unexpected charges from
// consumption-based AI features. The complaint is not the price. It is that
// the buyer cannot check the bill.
//
// The second is that outcome-linked contracts are arriving with clawback
// clauses attached. A clawback is a claim that the outcome did not happen, and
// neither side can settle it without a record both of them trust.
//
// So an outcome you cannot prove is not a billable outcome, it is an invoice.
// A receipt is the proof: what the agent was asked, what it did, what it was
// refused, what it cost, and whether it finished — written into the audit log,
// which is hash-chained and can be witnessed. Neither party has to trust the
// other's copy, because the log says whether it has been altered.
//
// # Refusals are part of the outcome, not an embarrassment
//
// A run that tried to publish four times and was stopped is a different product
// from one that did the work asked of it, and a buyer paying per outcome is
// entitled to know which they got. Recording refusals is also the only honest
// basis for a clawback conversation: "it was refused eleven times" is a fact
// about the run rather than an argument about it.

// Receipt is the billable, checkable summary of one run.
type Receipt struct {
	Agent string
	Kind  Kind
	Goal  string
	// Complete is whether the agent finished rather than being stopped.
	Complete bool
	// Stopped names why it did not, when it did not.
	Stopped string
	// Did counts the operations that were carried out.
	Did int
	// Failed counts the ones the manifest permitted and that did not work.
	//
	// Separate from Refused, which is the manifest saying no, and separate
	// from Did, which is work. A run that was allowed to do ten things and
	// managed none of them is not a run that did ten things, and it is also
	// not one that was refused — an invoice and an incident report need to
	// tell those apart.
	Failed int
	// InDoubt counts the ones that may have been done though no answer
	// said so (once.go): apart from Failed, since an action nobody knows
	// the fate of is one a person checks, not one that did not happen.
	InDoubt int `json:",omitempty"`
	// Refused counts the ones that were not, and Attempted names the distinct
	// operations behind those refusals — "it tried to publish" rather than
	// "eleven refusals".
	Refused   int
	Attempted []string
	// Tainted says the run read stored content, so its output is downstream of
	// input somebody else may have written. A buyer paying for an outcome
	// should know whether a person still has to look.
	Tainted bool
	// Sources is what the taint came from, and Reads how many there were —
	// including any past MaxSources that were counted and not named.
	//
	// An approval is a person deciding whether an agent's output is safe to
	// publish, and the receipt used to hand them one bit: it read something.
	// Reviewing that honestly means re-reading the site, which nobody does, so
	// the control was exercised by clicking approve. Naming the sources makes
	// it a minute's work.
	Sources []Source
	// Reads is how many times it read; Omitted how many distinct sources did
	// not fit in Sources. Two different numbers, and using the first as the
	// second reports "and 6 more" for a run that read three things twice each.
	Reads   int
	Omitted int
	// Private is what the run read that is not published (breaker.go).
	Private []string `json:"private,omitempty"`
	// Recalled and Remembered are the memory the run used and kept, by id:
	// what steered it, provable afterwards without the memory itself.
	Recalled   []string `json:"recalled,omitempty"`
	Remembered []string `json:"remembered,omitempty"`
	// Class is the highest class of data the run read (class.go), which
	// every model call after it carried.
	Class dataclass.Class `json:",omitempty"`
	Spend Spend
	// Watched counts the calls a declaration being watched decided
	// otherwise, and WouldStop names those it would have refused or asked
	// about (Step.Watched).
	Watched   int      `json:",omitempty"`
	WouldStop []string `json:",omitempty"`
}

// Receipt summarises a run.
func (t Trace) Receipt(s *Session) Receipt {
	r := Receipt{
		Agent: t.Agent, Goal: t.Goal,
		Complete: t.Complete, Stopped: t.Stopped,
		Tainted: t.Tainted, Class: t.Class, Spend: t.Spent,
	}
	if s != nil {
		r.Kind = s.Manifest().Kind
		r.Sources = s.Sources()
		r.Reads = s.Reads()
		r.Omitted = s.Omitted()
		r.Private = s.Private()
		r.Recalled, r.Remembered = s.MemoryUsed()
	}

	seen, stops := map[string]bool{}, map[string]bool{}
	for _, step := range t.Steps {
		if w := step.Watched; w != nil {
			r.Watched++
			if what := step.Action.Name(); w.Verdict != GateAllowed && !stops[what] {
				stops[what] = true
				r.WouldStop = append(r.WouldStop, what)
			}
		}
		if step.Allowed {
			// The finishing step is not work; counting it would bill a caller
			// for the agent saying it was done.
			//
			// Nor is a step that was permitted and then failed. Allowed means
			// the manifest let it through, not that anything happened — the
			// operation may have hit a store that refused it, a tool that was
			// down, or an executor that does not implement it. Counting those
			// as work bills for failures, which is the specific complaint
			// behind unverifiable consumption invoices.
			//
			// Found by running an agent whose manifest had been widened to
			// hold write_page against an executor that only reads: the write
			// errored and the receipt reported five operations done.
			if step.Finished() || step.Stage != "" {
				continue
			}
			// Settled, its answer is the repeat's, counted there.
			if step.InDoubt && step.SettledBy > 0 {
				continue
			}
			if step.InDoubt {
				r.InDoubt++
				continue
			}
			if step.Err != "" {
				r.Failed++
				continue
			}
			r.Did++
			continue
		}
		r.Refused++
		what := step.Action.Op
		if what == "" {
			what = step.Action.Tool
		}
		if what != "" && !seen[what] {
			seen[what] = true
			r.Attempted = append(r.Attempted, what)
		}
	}
	sort.Strings(r.Attempted)
	sort.Strings(r.WouldStop)
	return r
}

// Detail renders a receipt for the audit log.
//
// Sorted keys and stable formatting, because the log is hash-chained: the same
// run has to produce the same bytes or the record is evidence of nothing. That
// is also why nothing here carries a timestamp — the log stamps its own
// entries, and a second clock inside the payload would make two identical runs
// hash differently for a reason nobody cares about.
func (r Receipt) Detail() map[string]string {
	d := map[string]string{
		"agent":     r.Agent,
		"kind":      string(r.Kind),
		"goal":      r.Goal,
		"complete":  strconv.FormatBool(r.Complete),
		"did":       strconv.Itoa(r.Did),
		"refused":   strconv.Itoa(r.Refused),
		"failed":    strconv.Itoa(r.Failed),
		"tainted":   strconv.FormatBool(r.Tainted),
		"steps":     strconv.Itoa(r.Spend.Steps),
		"toolcalls": strconv.Itoa(r.Spend.Tools),
	}
	// Only when there was one, so a run's record says what it always said
	// unless an action it took may have been done unheard.
	if r.InDoubt > 0 {
		d["in_doubt"] = strconv.Itoa(r.InDoubt)
	}
	if r.Watched > 0 {
		d["watched"] = strconv.Itoa(r.Watched)
		if len(r.WouldStop) > 0 {
			d["watched_would_stop"] = strings.Join(r.WouldStop, ",")
		}
	}
	// Only when somebody measured. Writing "tokens: 0" into the record for a
	// run nobody metered would put a number in the log that reads as a
	// measurement and is an absence.
	if r.Spend.Metered {
		// The tokens a model reported, under a name the log accepts: it
		// refuses any key with "token" in it, and the whole record with it.
		d["model_use"] = strconv.Itoa(r.Spend.Tokens)
		if r.Spend.Cost > 0 {
			d["cost"] = microsString(r.Spend.Cost)
		}
	}
	if r.Stopped != "" {
		d["stopped"] = r.Stopped
	}
	if len(r.Attempted) > 0 {
		d["attempted"] = strings.Join(r.Attempted, " ")
	}
	// Only on a tainted run. A clean run has no sources by construction, and
	// writing "sources: " into the record would read as a run whose
	// provenance was lost rather than one that read nothing.
	if len(r.Private) > 0 {
		d["private"] = strings.Join(r.Private, "; ")
	}
	// Only when it read something classed, so a run's record says what it
	// always said unless it did.
	if r.Class != "" {
		d["class"] = string(r.Class)
	}
	if len(r.Recalled) > 0 {
		d["recalled"] = strings.Join(r.Recalled, " ")
	}
	if len(r.Remembered) > 0 {
		d["remembered"] = strings.Join(r.Remembered, " ")
	}
	if r.Tainted {
		if p := Provenance(r.Sources, r.Omitted); p != "" {
			d["sources"] = p
		}
	}
	return d
}

// Billable reports whether this run produced an outcome somebody may be
// charged for, and says why when it did not.
//
// Deliberately strict. A run that did not finish has not produced the thing
// that was bought, and a run that did no work has produced nothing whatever it
// says about itself — charging for either is how consumption billing earned
// its reputation.
//
// Refusals do not make a run unbillable. An agent that overreached and was
// stopped may still have done the work asked of it, and treating every refusal
// as a failed outcome would price the safety controls as defects.
func (r Receipt) Billable() (bool, string) {
	if !r.Complete {
		why := r.Stopped
		if why == "" {
			why = "it did not finish"
		}
		return false, fmt.Sprintf("%s produced no outcome: %s", r.Agent, why)
	}
	if r.Did == 0 {
		return false, fmt.Sprintf(
			"%s finished without doing anything; there is no outcome to charge for",
			r.Agent)
	}
	return true, ""
}

// Fingerprint is a stable hash of the receipt.
//
// So an invoice line can name the run it came from, and the run can be found in
// a log that proves it was not edited afterwards. Computed over the same sorted
// detail that goes into the log, so the two cannot disagree.
func (r Receipt) Fingerprint() string {
	d := r.Detail()
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	h := sha256.New()
	for _, k := range keys {
		// Length-prefixed, so that a value containing a separator cannot be
		// arranged to hash the same as a different pair of fields.
		fmt.Fprintf(h, "%d:%s%d:%s", len(k), k, len(d[k]), d[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}
