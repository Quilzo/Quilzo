// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/upkeep"
	"github.com/quilzo/quilzo/internal/witness"
)

// `quilzo auditlog witness` asks witnesses to cosign this log's head.
//
// A head this store signs proves what the log holds to whoever trusts its
// key, and the key is this store's: whoever runs it can sign a second
// history. A witness that has cosigned a head cosigns no other history of
// the same log, so a head several witnesses hold is one this store cannot
// take back without each of them having seen it try (internal/witness).
//
// The witnesses are any that speak c2sp.org/tlog-witness: an auditor's
// `quilzo witness serve`, or one of the public ones transparency logs use.

func witnessesPath(root string) string { return filepath.Join(root, "witnesses.json") }
func witnessedPath(root string) string { return filepath.Join(root, "log-witnessed.json") }

// logWitness is one witness this log asks.
type logWitness struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// VKeys are the witness's keys, as `quilzo witness vkey` writes them;
	// a cosignature counts when one of them verifies it.
	VKeys []string `json:"vkeys"`
	// Reach is the private ranges the witness may be on, as an MCP
	// server's are declared; a witness is otherwise on the internet.
	Reach []string `json:"reach,omitempty"`
	// Size is the size of this log the witness last cosigned, as far as
	// this store knows: the old size the next request sends.
	Size int64  `json:"size"`
	At   string `json:"at,omitempty"`
}

type witnessesFile struct {
	Witnesses []logWitness `json:"witnesses"`
}

// witnessedHead is a head and the cosignatures it was given.
type witnessedHead struct {
	Head audit.SignedHead `json:"head"`
	// Cosignatures are the witnesses' signature lines over the head's
	// checkpoint, each verified when it came back.
	Cosignatures []string `json:"cosignatures"`
}

type witnessedFile struct {
	Heads []witnessedHead `json:"heads"`
}

// keptWitnessed is how many cosigned heads are kept. The newest covers every
// record before it, and a proof made later is made against that one; the
// rest are history, and the heads themselves stay in log-heads.json.
const keptWitnessed = 10

// newestWitnessed is the newest cosigned head of this log, signed by the
// key keyID names, that holds the entry at index last; ok is false when
// there is none, as when no witness is asked or the records are newer than
// the last round.
func newestWitnessed(root, keyID string, last int) (witnessedHead, bool, error) {
	wf := &witnessedFile{}
	if err := loadJSON(witnessedPath(root), wf); err != nil {
		return witnessedHead{}, false, err
	}
	if n := len(wf.Heads); n > 0 {
		h := wf.Heads[n-1]
		if h.Head.KeyID == keyID && h.Head.Size > last && len(h.Cosignatures) > 0 {
			return h, true, nil
		}
	}
	return witnessedHead{}, false, nil
}

// witnessClient is the client a witness is asked through: one that dials
// only the addresses a witness may be at, and follows no redirect. A
// variable so a test can stand in for it with a test server's.
var witnessClient = func(ranges []string) (*http.Client, error) {
	reach, err := fetch.ParseReach(ranges)
	if err != nil {
		return nil, err
	}
	return fetch.Speaking("witness", fetch.Within(reach), 30*time.Second), nil
}

func auditWitness(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "add":
		return auditWitnessAdd(root, args[1:])
	case "remove":
		return auditWitnessRemove(root, args[1:])
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return auditWitnessList(root)
	case "vkey":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return auditWitnessVKey(root)
	case "run":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return auditWitnessRun(root)
	}
	return errMisused{fmt.Errorf("unknown auditlog witness command %q; try add, remove, list, vkey or run", args[0])}
}

// witnessVerifiers reads a witness's keys, which must be a witness's, under
// its name.
func witnessVerifiers(name string, vkeys []string) ([]checkpoint.Verifier, error) {
	var out []checkpoint.Verifier
	for _, vk := range vkeys {
		v, err := checkpoint.ParseVKey(vk)
		if err != nil {
			return nil, err
		}
		if !v.Cosigner() {
			return nil, fmt.Errorf("%s is a log's key, not a witness's", v.Name())
		}
		if v.Name() != name {
			return nil, fmt.Errorf("the key %s is under the name %s, not %s", vk, v.Name(), name)
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, errors.New("a witness is added with at least one of its keys")
	}
	return out, nil
}

func auditWitnessAdd(root string, args []string) error {
	fs := flag.NewFlagSet("auditlog witness add", flag.ContinueOnError)
	var reach stringList
	fs.Var(&reach, "reach", "a private range the witness is on; given once for each")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 3 {
		return errMisused{errors.New("usage: quilzo auditlog witness add NAME URL VKEY [VKEY ...] [--reach RANGE]")}
	}
	name, raw, keys := pos[0], pos[1], pos[2:]
	if _, err := witnessVerifiers(name, keys); err != nil {
		return errMisused{err}
	}
	ranges, err := fetch.ParseReach(reach)
	if err != nil {
		return errMisused{err}
	}
	c := fetch.For("witness")
	c.Reach = fetch.Within(ranges)
	u, err := c.ValidateURL(raw)
	if err != nil {
		return errMisused{err}
	}
	if err := atomicfile.Update(witnessesPath(root), func(f *witnessesFile) error {
		for _, x := range f.Witnesses {
			if x.Name == name {
				return fmt.Errorf("a witness named %s is already asked; remove it first", name)
			}
		}
		f.Witnesses = append(f.Witnesses, logWitness{Name: name, URL: u.String(), VKeys: keys, Reach: reach})
		return nil
	}); err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, audit.Record{Action: "auditlog.witness.added", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"witness": name, "url": u.String()}})
	w.Human("%s is asked to cosign this log's heads: quilzo auditlog witness run\n", name)
	w.Human("  %sit has to be given this log's key first, if it has not been:%s\n", dim, reset)
	if v, err := logCheckpointVerifier(root); err == nil {
		w.Human("    %s\n", v.VKey())
	}
	return nil
}

func auditWitnessRemove(root string, args []string) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo auditlog witness remove NAME")}
	}
	if err := atomicfile.Update(witnessesPath(root), func(f *witnessesFile) error {
		kept := f.Witnesses[:0]
		for _, x := range f.Witnesses {
			if x.Name != args[0] {
				kept = append(kept, x)
			}
		}
		if len(kept) == len(f.Witnesses) {
			return fmt.Errorf("no witness named %s is asked", args[0])
		}
		f.Witnesses = kept
		return nil
	}); err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, audit.Record{Action: "auditlog.witness.removed", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"witness": args[0]}})
	w.Human("%s is no longer asked\n", args[0])
	return nil
}

func auditWitnessList(root string) error {
	f := &witnessesFile{}
	if err := loadJSON(witnessesPath(root), f); err != nil {
		return err
	}
	if w.JSON(f) {
		return nil
	}
	if len(f.Witnesses) == 0 {
		w.Human("no witness is asked to cosign this log's heads\n")
		w.Human("  %sadd one: quilzo auditlog witness add NAME URL VKEY%s\n", dim, reset)
		return nil
	}
	for _, x := range f.Witnesses {
		w.Human("%s%s%s  %s\n", bold, x.Name, reset, x.URL)
		if x.At == "" {
			w.Human("  %shas cosigned nothing of this log yet%s\n", dim, reset)
		} else {
			w.Human("  cosigned %s, at %s\n", count(int(x.Size), "entry"), x.At)
		}
	}
	return nil
}

// logCheckpointVerifier is this log's checkpoint key, the Ed25519 half of
// the key that signs its heads: what a witness is given, and the name it
// knows the log by.
func logCheckpointVerifier(root string) (checkpoint.Verifier, error) {
	signer, err := headSigner(root)
	if err != nil {
		return nil, err
	}
	return signer.Verifier().CheckpointVerifier()
}

func auditWitnessVKey(root string) error {
	v, err := logCheckpointVerifier(root)
	if err != nil {
		return err
	}
	if w.JSON(map[string]string{"origin": v.Name(), "vkey": v.VKey()}) {
		return nil
	}
	w.Human("%s\n", v.VKey())
	w.Human("  %sthis log's checkpoint key: a witness is given it to witness %s%s\n", dim, v.Name(), reset)
	return nil
}

// witnessOutcome is what one witness made of one round.
type witnessOutcome struct {
	Name     string `json:"name"`
	Cosigned bool   `json:"cosigned"`
	Error    string `json:"error,omitempty"`
}

func auditWitnessRun(root string) error {
	f := &witnessesFile{}
	if err := loadJSON(witnessesPath(root), f); err != nil {
		return err
	}
	if len(f.Witnesses) == 0 {
		return errMisused{errors.New("no witness is asked: quilzo auditlog witness add NAME URL VKEY")}
	}
	events, err := auditEntries(root)
	if err != nil {
		return err
	}
	sh, outcomes, err := witnessRound(root, f, events, resolveCaller(root, ""))
	if err != nil {
		return err
	}
	refused := 0
	for _, o := range outcomes {
		if !o.Cosigned {
			refused++
		}
	}
	if !w.JSON(map[string]any{"head": sh, "witnesses": outcomes}) {
		w.Human("%sthe head at %s%s\n", bold, count(sh.Size, "entry"), reset)
		for _, o := range outcomes {
			if o.Cosigned {
				w.Human("  %scosigned%s by %s\n", green, reset, o.Name)
			} else {
				w.Human("  %snot cosigned%s by %s: %s\n", red, reset, o.Name, onOneLine(o.Error))
			}
		}
		if refused < len(outcomes) {
			w.Human("\n  %sa proof made now is made against this head, and carries its cosignatures%s\n", dim, reset)
		}
	}
	if refused > 0 {
		return errBlocked{fmt.Errorf("%s of %d did not cosign", count(refused, "witness"), len(outcomes))}
	}
	return nil
}

// keepWitnessed writes what each of held now holds into the list as it is,
// for each still asked at the same address, and never back below a size
// already kept.
func keepWitnessed(root string, held []logWitness) error {
	if len(held) == 0 {
		return nil
	}
	return atomicfile.Update(witnessesPath(root), func(f *witnessesFile) error {
		changed := false
		for i := range f.Witnesses {
			y := &f.Witnesses[i]
			for _, x := range held {
				if x.Name == y.Name && x.URL == y.URL && x.Size >= y.Size {
					y.Size, y.At, changed = x.Size, x.At, true
				}
			}
		}
		if !changed {
			return atomicfile.ErrUnchanged
		}
		return nil
	})
}

// witnessRound offers the head of events, signed now, to every witness f
// names; keeps the size each cosigned, and the head with its cosignatures
// when any did; and records the round as by's, who asked for it.
func witnessRound(root string, f *witnessesFile, events []audit.Event, by *Caller) (audit.SignedHead, []witnessOutcome, error) {
	if len(events) == 0 {
		return audit.SignedHead{}, nil, errors.New("the log is empty, and there is nothing to witness")
	}
	head, err := audit.TreeHead(events, time.Now())
	if err != nil {
		return audit.SignedHead{}, nil, err
	}
	signer, err := headSigner(root)
	if err != nil {
		return audit.SignedHead{}, nil, err
	}
	sh, err := signer.Sign(head)
	if err != nil {
		return audit.SignedHead{}, nil, err
	}
	note, err := sh.Note()
	if err != nil {
		return audit.SignedHead{}, nil, fmt.Errorf("%w. The log's writer signs checkpoints from this release: restart it from this build", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var lines []string
	var outcomes []witnessOutcome
	var held []logWitness
	for i := range f.Witnesses {
		x := &f.Witnesses[i]
		sigs, err := askWitness(ctx, x, events, head.Size, note)
		o := witnessOutcome{Name: x.Name, Cosigned: err == nil}
		if err != nil {
			o.Error = err.Error()
		} else {
			for _, s := range sigs {
				lines = append(lines, s.Line())
			}
			x.Size, x.At = int64(head.Size), time.Now().UTC().Format(time.RFC3339)
			held = append(held, *x)
		}
		outcomes = append(outcomes, o)
	}
	// What the witnesses now hold is kept whatever else fails, so the next
	// round sends the size they have. Into the list as it is by now: the
	// round is out for as long as the witnesses take, and writing back the
	// list it began with lost a witness added or removed meanwhile, and put
	// a size back below one a round that finished first had kept.
	if err := keepWitnessed(root, held); err != nil {
		return sh, outcomes, err
	}
	var cosigned, refused []string
	for _, o := range outcomes {
		if o.Cosigned {
			cosigned = append(cosigned, o.Name)
		} else {
			refused = append(refused, o.Name)
		}
	}
	if len(lines) > 0 {
		// Both as they are stored now (keepHeads): the server's timer and
		// the command line run rounds of their own.
		if err := atomicfile.Update(witnessedPath(root), func(wf *witnessedFile) error {
			wf.Heads = append(wf.Heads, witnessedHead{Head: sh, Cosignatures: lines})
			if len(wf.Heads) > keptWitnessed {
				wf.Heads = wf.Heads[len(wf.Heads)-keptWitnessed:]
			}
			return nil
		}); err != nil {
			return sh, outcomes, err
		}
		if err := keepHeads(root, head); err != nil {
			return sh, outcomes, err
		}
	}
	outcome := audit.Success
	if len(cosigned) == 0 {
		outcome = audit.Failure
	}
	record(root, audit.Record{Action: "auditlog.witnessed", Resource: "/", Outcome: outcome,
		Principal: by.Name, Kind: by.Kind, Model: by.Model, Verified: by.Verified,
		Detail: map[string]string{"size": fmt.Sprint(head.Size), "root": head.Root,
			"cosigned": strings.Join(cosigned, ","), "refused": strings.Join(refused, ",")}})
	return sh, outcomes, nil
}

// witnessEvery is how often the server offers the witnesses its head.
const witnessEvery = time.Hour

// witnessJob offers the witnesses the log's head from the server's timer,
// once an hour at most, and only when the log has grown by more than the
// record of the round before: a round with nothing new to witness would be
// one more record to witness at the next.
func witnessJob(root string) upkeep.Job {
	var last time.Time
	return upkeep.Job{
		Name: "witness",
		Do: func(now time.Time) (int, error) {
			if now.Sub(last) < witnessEvery {
				return 0, nil
			}
			f := &witnessesFile{}
			if err := loadJSON(witnessesPath(root), f); err != nil || len(f.Witnesses) == 0 {
				return 0, err
			}
			events, err := auditEntries(root)
			if err != nil {
				return 0, err
			}
			var held int64
			for _, x := range f.Witnesses {
				held = max(held, x.Size)
			}
			if int64(len(events)) <= held+1 {
				return 0, nil
			}
			last = now
			_, outcomes, err := witnessRound(root, f, events, &Caller{Name: "quilzo",
				Kind: audit.KindService, Verified: true})
			if err != nil {
				return 0, err
			}
			done := 0
			var refused []string
			for _, o := range outcomes {
				if o.Cosigned {
					done++
				} else {
					refused = append(refused, o.Name+": "+onOneLine(o.Error))
				}
			}
			if len(refused) > 0 {
				return done, fmt.Errorf("not cosigned by %s", strings.Join(refused, "; "))
			}
			return done, nil
		},
	}
}

// askWitness asks one witness to cosign note, the head at size, and
// returns the cosignatures that verify against its keys.
func askWitness(ctx context.Context, x *logWitness, events []audit.Event, size int, note checkpoint.Note) ([]checkpoint.Signature, error) {
	keys, err := witnessVerifiers(x.Name, x.VKeys)
	if err != nil {
		return nil, err
	}
	client, err := witnessClient(x.Reach)
	if err != nil {
		return nil, err
	}
	old := x.Size
	for try := 0; try < 2; try++ {
		if old > int64(size) {
			return nil, fmt.Errorf("it has cosigned %s of this log, and the log holds %s: entries this "+
				"witness has seen are gone, or it was shown another log under this key", count(int(old), "entry"), count(size, "entry"))
		}
		req := witness.Request{Old: old, Note: []byte(note.String())}
		if old > 0 && old < int64(size) {
			proof, _, err := audit.Consistency(events, int(old))
			if err != nil {
				return nil, err
			}
			for _, p := range proof {
				h, err := hex.DecodeString(p)
				if err != nil {
					return nil, err
				}
				req.Proof = append(req.Proof, h)
			}
		}
		sigs, err := witness.Ask(ctx, client, x.URL, req)
		var conflict *witness.Conflict
		if errors.As(err, &conflict) && try == 0 {
			old = conflict.Size
			continue
		}
		if err != nil {
			return nil, err
		}
		var good []checkpoint.Signature
		for _, s := range sigs {
			for _, k := range keys {
				if k.Name() == s.Name && k.ID() == s.ID && k.Verify(note.Text, s.Sig) {
					good = append(good, s)
				}
			}
		}
		if len(good) == 0 {
			return nil, errors.New("it answered with no cosignature its keys verify")
		}
		return good, nil
	}
	return nil, errors.New("it twice named a size it last cosigned that was not the one sent")
}
