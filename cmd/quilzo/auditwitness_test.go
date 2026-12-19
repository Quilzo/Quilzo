// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/proof"
	"github.com/quilzo/quilzo/internal/witness"
)

// aWitness is `quilzo witness serve` for one store's log, over TLS as a
// witness is reached, and the client the store asks it through.
type aWitness struct {
	key, state string
	vkeys      []string
	srv        *httptest.Server
	current    atomic.Pointer[witness.Witness]
}

func startWitness(t *testing.T, root string) *aWitness {
	t.Helper()
	dir := t.TempDir()
	a := &aWitness{key: filepath.Join(dir, "w1.key"), state: filepath.Join(dir, "w1.json")}
	if err := witnessKeygen([]string{"witness.example/w1", a.key}); err != nil {
		t.Fatal(err)
	}
	signers, err := loadWitnessKey(a.key)
	if err != nil {
		t.Fatal(err)
	}
	a.vkeys = vkeys(signers)
	a.restart(t, root)
	a.srv = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		a.current.Load().Handler().ServeHTTP(rw, r)
	}))
	t.Cleanup(a.srv.Close)
	saved := witnessClient
	witnessClient = func([]string) (*http.Client, error) { return a.srv.Client(), nil }
	t.Cleanup(func() { witnessClient = saved })
	return a
}

// restart is the witness started again from its key and state files, at
// the same address.
func (a *aWitness) restart(t *testing.T, root string) {
	t.Helper()
	logKey, err := logCheckpointVerifier(root)
	if err != nil {
		t.Fatal(err)
	}
	wit, err := witnessFrom(a.key, []string{logKey.VKey()}, a.state)
	if err != nil {
		t.Fatal(err)
	}
	a.current.Store(wit)
}

func loadWitnesses(t *testing.T, root string) witnessesFile {
	t.Helper()
	var f witnessesFile
	if err := loadJSON(witnessesPath(root), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func witnessed(t *testing.T, root string) witnessedFile {
	t.Helper()
	var f witnessedFile
	if err := loadJSON(witnessedPath(root), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// A store asks a witness to cosign its head, again as the log grows, and
// keeps the cosigned head and the cosignatures, which verify against the
// witness's keys and nothing else.
func TestAStoresLogIsWitnessed(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	add := append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...)
	if err := cmdAuditLog(root, append(add, "--reach", "127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuditLog(root, []string{"witness", "run"}); err != nil {
		t.Fatal(err)
	}
	checkWitnessed := func(rounds int) audit.SignedHead {
		t.Helper()
		wf := witnessed(t, root)
		if len(wf.Heads) != rounds {
			t.Fatalf("%d cosigned heads kept, after %d rounds", len(wf.Heads), rounds)
		}
		last := wf.Heads[len(wf.Heads)-1]
		n, err := last.Head.Note()
		if err != nil {
			t.Fatal(err)
		}
		var keys []checkpoint.Verifier
		for _, vk := range wit.vkeys {
			v, _ := checkpoint.ParseVKey(vk)
			keys = append(keys, v)
		}
		for _, l := range last.Cosignatures {
			s, err := checkpoint.ParseSignature(l)
			if err != nil {
				t.Fatal(err)
			}
			n.Sigs = append(n.Sigs, s)
		}
		if _, good, err := checkpoint.Open([]byte(n.String()), keys); err != nil || len(good) != 2 {
			t.Fatalf("the cosignatures kept: %d verify, %v", len(good), err)
		}
		if f := loadWitnesses(t, root); f.Witnesses[0].Size != int64(last.Head.Size) || f.Witnesses[0].At == "" {
			t.Errorf("the witness's size is kept as %d, of a head of %d", f.Witnesses[0].Size, last.Head.Size)
		}
		heads, err := savedHeads(root)
		if err != nil || len(heads) == 0 || heads[len(heads)-1].Root != last.Head.Root {
			t.Errorf("the cosigned head is not among the heads the log is checked against: %v", err)
		}
		return last.Head
	}
	first := checkWitnessed(1)

	// The log grows; the next round sends a consistency proof from the size
	// the witness holds.
	for i := 0; i < 5; i++ {
		if err := recordE(root, audit.Record{Action: "page.edited", Resource: "/about", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdAuditLog(root, []string{"witness", "run"}); err != nil {
		t.Fatal(err)
	}
	if second := checkWitnessed(2); second.Size <= first.Size {
		t.Fatalf("the second head is of %d entries, the first of %d", second.Size, first.Size)
	}

	// A store that lost count of where the witness is learns it from the
	// witness's 409, and goes on.
	f := loadWitnesses(t, root)
	f.Witnesses[0].Size = 0
	if err := saveJSON(witnessesPath(root), &f); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuditLog(root, []string{"witness", "run"}); err != nil {
		t.Fatalf("after losing count: %v", err)
	}
	checkWitnessed(3)

	// The integrity screen lists each witness's cosignature of each head.
	rows, err := evidenceRows(root)
	if err != nil {
		t.Fatal(err)
	}
	cosignatures := 0
	for _, r := range rows {
		if r.Kind == "witness cosignature" && r.Authority == "witness.example/w1" && r.Detail == "Ed25519 and ML-DSA-44" {
			cosignatures++
		}
	}
	if cosignatures != 3 {
		t.Errorf("the integrity screen lists %d cosigned heads, of 3: %+v", cosignatures, rows)
	}

	// Every round is on the record.
	events, err := auditEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	rounds := 0
	for _, e := range events {
		if e.Action == "auditlog.witnessed" && e.Outcome == audit.Success && e.Detail["cosigned"] == "witness.example/w1" {
			rounds++
		}
	}
	if rounds != 3 {
		t.Errorf("%d rounds recorded, of 3", rounds)
	}
}

// A witness shown a history that does not hold the one it cosigned refuses;
// the store says it was not cosigned, keeps nothing as cosigned, and exits
// as blocked. The witness keeps nothing as a fork: a larger head whose proof
// fails says nothing about the log, since anybody may send its checkpoints
// with any proof.
func TestAWitnessCatchesAHistoryRewritten(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	if err := cmdAuditLog(root, append(append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...),
		"--reach", "127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuditLog(root, []string{"witness", "run"}); err != nil {
		t.Fatal(err)
	}
	// What the witness holds for this log, as though it had been shown
	// another history of the same size: the log as it stands no longer
	// holds it.
	var st witness.State
	raw, err := os.ReadFile(wit.state)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	for origin, l := range st.Logs {
		l.Root = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		st.Logs[origin] = l
	}
	raw, _ = json.Marshal(st)
	if err := os.WriteFile(wit.state, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	wit.restart(t, root)
	if err := recordE(root, audit.Record{Action: "page.edited", Resource: "/", Outcome: audit.Success,
		Principal: "dana", Kind: audit.KindHuman, Verified: true}); err != nil {
		t.Fatal(err)
	}
	err = cmdAuditLog(root, []string{"witness", "run"})
	var blocked errBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("a witness's refusal: %v", err)
	}
	if n := len(witnessed(t, root).Heads); n != 1 {
		t.Errorf("%d heads kept as cosigned; the refused one is not", n)
	}
	if err := witnessShow([]string{"--state", wit.state}); err != nil {
		t.Errorf("the witness keeps a refused proof as a fork: %v", err)
	}
	events, _ := auditEntries(root)
	last := events[len(events)-1]
	if last.Action != "auditlog.witnessed" || last.Outcome != audit.Failure || last.Detail["refused"] != "witness.example/w1" {
		t.Errorf("the refused round is recorded as %+v", last)
	}
}

// A witness that says it has cosigned more of this log than the log holds
// is told what that means, and asked nothing.
func TestAWitnessAheadOfTheLogIsNotAsked(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	if err := cmdAuditLog(root, append(append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...),
		"--reach", "127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	f := loadWitnesses(t, root)
	f.Witnesses[0].Size = 1 << 40
	if err := saveJSON(witnessesPath(root), &f); err != nil {
		t.Fatal(err)
	}
	err := cmdAuditLog(root, []string{"witness", "run", "--json"})
	if err == nil {
		t.Fatal("a round with a witness ahead of the log succeeded")
	}
	if _, err := os.Stat(witnessedPath(root)); err == nil {
		t.Error("a head was kept as cosigned")
	}
}

func TestAWitnessIsAddedOnlyWithItsOwnKeysAndAnHTTPSAddress(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	logKey, err := logCheckpointVerifier(root)
	if err != nil {
		t.Fatal(err)
	}
	var mis errMisused
	for name, args := range map[string][]string{
		"no key":                   {"witness.example/w1", wit.srv.URL},
		"a log's key":              {"witness.example/w1", wit.srv.URL, logKey.VKey()},
		"a key under another name": {"witness.example/w2", wit.srv.URL, wit.vkeys[0]},
		"plain http":               {"witness.example/w1", strings.Replace(wit.srv.URL, "https", "http", 1), wit.vkeys[0]},
		"a public range":           {"witness.example/w1", wit.srv.URL, wit.vkeys[0], "--reach", "8.8.8.0/24"},
		"not a key":                {"witness.example/w1", wit.srv.URL, "nonsense"},
	} {
		if err := cmdAuditLog(root, append([]string{"witness", "add"}, args...)); !errors.As(err, &mis) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ok := append(append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...), "--reach", "127.0.0.1")
	if err := cmdAuditLog(root, ok); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuditLog(root, ok); err == nil {
		t.Error("the same witness was added twice")
	}
	if err := cmdAuditLog(root, []string{"witness", "remove", "witness.example/nobody"}); err == nil {
		t.Error("removing a witness nobody added")
	}
	if err := cmdAuditLog(root, []string{"witness", "remove", "witness.example/w1"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuditLog(root, []string{"witness", "run"}); !errors.As(err, &mis) {
		t.Errorf("a round with no witness: %v", err)
	}
	if err := cmdAuditLog(root, []string{"witness", "frobnicate"}); !errors.As(err, &mis) {
		t.Errorf("an unknown subcommand: %v", err)
	}
}

// A proof made after a round is made against the head the witnesses
// cosigned and carries their cosignatures, which `proof verify --witness`
// checks; one whose records are newer than the round is made against a head
// signed then, which carries none; and a log that no longer holds what was
// cosigned makes no proof at all.
func TestAProofCarriesTheWitnessesCosignatures(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	if err := cmdAuditLog(root, append(append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...),
		"--reach", "127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	publish := func(commit string) {
		t.Helper()
		if err := recordE(root, audit.Record{Action: "publish", Resource: "/", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: true,
			Detail: map[string]string{"by": "dana", "commit": commit[:12]}}); err != nil {
			t.Fatal(err)
		}
	}
	const first, later = "a1b2c3d4e5f6a7b8", "0f1e2d3c4b5a6978"
	publish(first)
	if err := cmdAuditLog(root, []string{"witness", "run"}); err != nil {
		t.Fatal(err)
	}
	cosigned := witnessed(t, root).Heads[0]
	out := filepath.Join(t.TempDir(), "proof.json")
	if err := cmdProof(root, []string{"publish", first, "-o", out}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	b, err := proof.Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	if b.Head.Root != cosigned.Head.Root || len(b.Cosignatures) != 2 {
		t.Fatalf("the proof is against %s with %d cosignatures, not the head cosigned (%s)",
			b.Head.Root, len(b.Cosignatures), cosigned.Head.Root)
	}
	asked := append([]string{out}, "--witness", wit.vkeys[0], "--witness", wit.vkeys[1])
	if err := proofVerify("proof verify", asked); err != nil {
		t.Fatal(err)
	}
	if err := proofVerify("proof verify", append(asked, "--quorum", "1")); err != nil {
		t.Fatal(err)
	}
	var mis errMisused
	if err := proofVerify("proof verify", append(asked, "--quorum", "2")); !errors.As(err, &mis) {
		t.Errorf("a quorum of two, of one witness: %v", err)
	}
	logKey, err := logCheckpointVerifier(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := proofVerify("proof verify", []string{out, "--witness", logKey.VKey()}); !errors.As(err, &mis) {
		t.Errorf("the log's own key given as a witness's: %v", err)
	}
	// Another witness's key: it did not cosign.
	other := startWitness(t, root)
	if err := proofVerify("proof verify", []string{out, "--witness", other.vkeys[0]}); err == nil {
		t.Error("a proof verified as cosigned by a witness that never saw it")
	}

	publish(later)
	if err := cmdProof(root, []string{"publish", later, "-o", out}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(out)
	if b, err = proof.Read(raw); err != nil {
		t.Fatal(err)
	}
	if len(b.Cosignatures) != 0 || b.Head.Size <= cosigned.Head.Size {
		t.Fatalf("a record newer than the round was proved against a head of %d with %d cosignatures",
			b.Head.Size, len(b.Cosignatures))
	}
	if err := proofVerify("proof verify", []string{out, "--witness", wit.vkeys[0]}); err == nil {
		t.Error("a proof no witness cosigned verified as cosigned")
	}

	// What was cosigned, changed under the store: no proof is made from it.
	for name, change := range map[string]func(h *witnessedHead){
		"another root":       func(h *witnessedHead) { h.Head.Root = strings.Repeat("0", 64) },
		"more than it holds": func(h *witnessedHead) { h.Head.Size += 1000 },
	} {
		wf := witnessed(t, root)
		saved := wf
		saved.Heads = slices.Clone(wf.Heads)
		change(&wf.Heads[len(wf.Heads)-1])
		if err := saveJSON(witnessedPath(root), &wf); err != nil {
			t.Fatal(err)
		}
		if err := cmdProof(root, []string{"publish", first, "-o", out}); err == nil {
			t.Errorf("%s: a proof was made from a head the log no longer makes", name)
		}
		if err := saveJSON(witnessedPath(root), &saved); err != nil {
			t.Fatal(err)
		}
	}
}

// The server offers the witnesses its head from its timer: not without a
// witness, not twice in an hour, and not when the only thing new in the log
// is the record of the round before.
func TestTheServerOffersTheWitnessesItsHead(t *testing.T) {
	root := demoStore(t)
	job := witnessJob(root)
	now := time.Now()
	if n, err := job.Do(now); n != 0 || err != nil {
		t.Fatalf("with no witness: %d %v", n, err)
	}
	wit := startWitness(t, root)
	if err := cmdAuditLog(root, append(append([]string{"witness", "add", "witness.example/w1", wit.srv.URL}, wit.vkeys...),
		"--reach", "127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	if n, err := job.Do(now); n != 1 || err != nil {
		t.Fatalf("the first round: %d %v", n, err)
	}
	grow := func() {
		t.Helper()
		if err := recordE(root, audit.Record{Action: "page.edited", Resource: "/", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: true}); err != nil {
			t.Fatal(err)
		}
	}
	grow()
	if n, err := job.Do(now.Add(10 * time.Minute)); n != 0 || err != nil {
		t.Errorf("within the hour: %d %v", n, err)
	}
	if n, err := job.Do(now.Add(2 * time.Hour)); n != 1 || err != nil {
		t.Fatalf("an hour on, the log grown: %d %v", n, err)
	}
	if n, err := job.Do(now.Add(4 * time.Hour)); n != 0 || err != nil {
		t.Errorf("with only the last round's record new: %d %v", n, err)
	}
	events, err := auditEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Action != "auditlog.witnessed" || last.Kind != audit.KindService || !last.Verified {
		t.Errorf("the server's round is recorded as %+v", last)
	}
	if n := len(witnessed(t, root).Heads); n != 2 {
		t.Errorf("%d heads cosigned from the timer, of 2", n)
	}
}
