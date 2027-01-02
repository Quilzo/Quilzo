// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/proof"
	"github.com/quilzo/quilzo/internal/timestamp"
)

// Proof that something is in the log, for anything the log records.
//
// `quilzo proof KIND ID` is a bundle (internal/proof) of the log's records
// about one publish, install, approval, write to the register or script, each with
// its proof of inclusion and a head signed with the log's keys; an agent's
// run, an app's connection and a person's memory have theirs from `agent
// receipt`, `apps receipt` and `memory receipt`, in the same format. `quilzo
// proof verify` checks any of them, and the receipts made before bundles,
// against keys the person checking was given, and the cosignatures of the
// witnesses they rely on; scripts/verify/verify.py does the same with
// Python and openssl and none of this program.

func cmdProof(root string, args []string) error {
	if len(args) == 0 {
		return proofUsage()
	}
	switch args[0] {
	case "verify":
		return proofVerify("proof verify", args[1:])
	case "stamp":
		return proofStamp(args[1:])
	case "publish":
		return receiptCmd(root, "proof publish", "COMMIT", args[1:], buildPublishProof)
	case "install":
		return receiptCmd(root, "proof install", "FEATURE", args[1:], buildInstallProof)
	case "approval":
		return receiptCmd(root, "proof approval", "HASH", args[1:], buildApprovalProof)
	case "decision":
		return receiptCmd(root, "proof decision", "COMMIT|RECEIPT", args[1:], buildDecisionProof)
	case "script":
		return receiptCmd(root, "proof script", "NAME", args[1:], buildScriptProof)
	default:
		return proofUsage()
	}
}

func proofUsage() error {
	return errMisused{errors.New("quilzo proof publish COMMIT | install FEATURE | approval HASH | decision COMMIT | script NAME [-o FILE]\n" +
		"       quilzo proof verify FILE [--keys head.pub.json] [--witness VKEY ...] [--quorum N]\n" +
		"       quilzo proof stamp FILE [--tsa URL]")}
}

var (
	reCommit = lazyre.New(`^[0-9a-f]{12,64}$`)
	reDigest = lazyre.New(`^sha256:[0-9a-f]{64}$`)
)

// buildPublishProof is every publish of a commit, on any surface.
func buildPublishProof(root, commit string, now time.Time) (*proof.Bundle, error) {
	commit = strings.ToLower(commit)
	if !reCommit.MatchString(commit) {
		return nil, errMisused{fmt.Errorf("%q is not a commit (twelve or more hex characters, as quilzo log shows one)", commit)}
	}
	return provedOrNone(root, proof.Subject{Kind: proof.Publish, ID: commit}, now,
		"the log holds no publish of "+short(commit))
}

// buildInstallProof is every install of one feature package.
func buildInstallProof(root, name string, now time.Time) (*proof.Bundle, error) {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return nil, errMisused{fmt.Errorf("%q is not a feature's name", name)}
	}
	return provedOrNone(root, proof.Subject{Kind: proof.Install, ID: name}, now,
		"the log holds no install of "+onOneLine(name))
}

// buildApprovalProof is one approval, by the hash of what was approved:
// what `quilzo approvals` and every approve line show.
func buildApprovalProof(root, surface string, now time.Time) (*proof.Bundle, error) {
	if !reDigest.MatchString(surface) {
		return nil, errMisused{fmt.Errorf("%q is not an approval's hash (sha256:…)", surface)}
	}
	return provedOrNone(root, proof.Subject{Kind: proof.Approval, ID: surface}, now,
		"the log holds no approval of "+surface+"; what was decided about a record of the register is proved by its write: quilzo proof decision COMMIT")
}

// buildDecisionProof is one write to the register, by its commit or its
// receipt's digest.
func buildDecisionProof(root, id string, now time.Time) (*proof.Bundle, error) {
	if !reCommit.MatchString(id) && !reDigest.MatchString(id) {
		return nil, errMisused{fmt.Errorf("%q is not a register commit or a receipt's digest (sha256:…)", id)}
	}
	return provedOrNone(root, proof.Subject{Kind: proof.Decision, ID: id}, now,
		"the log holds no write to the register as "+id)
}

// buildScriptProof is every record of one of the site's scripts: its
// approvals and revocations, the copies taken from its vendor, and each
// comparison with the vendor's.
func buildScriptProof(root, name string, now time.Time) (*proof.Bundle, error) {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return nil, errMisused{fmt.Errorf("%q is not a script's name", name)}
	}
	return provedOrNone(root, proof.Subject{Kind: proof.Script, ID: name}, now,
		"the log holds nothing about a script called "+onOneLine(name))
}

func provedOrNone(root string, s proof.Subject, now time.Time, none string) (*proof.Bundle, error) {
	b, err := proveRecords(root, s, now)
	if err != nil {
		return nil, err
	}
	if len(b.Entries) == 0 {
		return nil, errors.New(none)
	}
	return b, nil
}

// proofVerify is `quilzo proof verify FILE [--keys FILE] [--witness VKEY
// ...] [--quorum N]`, and `quilzo agent verify-receipt`, which is the same
// check by its older name.
func proofVerify(name string, args []string) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	keysPath := fs.String("keys", "", "the public keys you were given (head.pub.json); without it, the file's own")
	var witnessKeys stringList
	fs.Var(&witnessKeys, "witness", "a witness's key you rely on, as whoever runs it gives it; given once for each")
	quorum := fs.Int("quorum", 0, "how many of the witnesses given must have cosigned; every one of them when 0")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("quilzo %s FILE [--keys head.pub.json] [--witness VKEY ...] [--quorum N]", name)}
	}
	wit, err := witnessesAsked(witnessKeys, *quorum)
	if err != nil {
		return err
	}
	body, err := asWords(atomicfile.Read(args[0]))
	if err != nil {
		return err
	}
	b, err := proof.Read(body)
	if err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}
	var keys *proof.Keys
	if *keysPath != "" {
		kb, err := atomicfile.Read(*keysPath)
		if err != nil {
			return err
		}
		k, err := proof.ReadKeys(kb)
		if err != nil {
			return fmt.Errorf("%s: %w", *keysPath, err)
		}
		keys = &k
	}
	r := proof.Check(b, keys, wit)
	if w.JSON(r) {
		if !r.OK() {
			return errors.New("the bundle does not verify")
		}
		return nil
	}
	if !r.OK() {
		for _, p := range r.Problems {
			w.Human("  %s%s%s\n", red, onOneLine(p), reset)
		}
		return errors.New("the bundle does not verify")
	}
	w.Human("%sverified%s  %s of %s\n", bold, reset, count(r.Records, "record"), onOneLine(r.Subject.What()))
	if len(r.Steps) > 0 {
		w.Human("  steps %v\n", r.Steps)
	}
	w.Human("  %seach is in the log under a head signed by %s%s\n", dim, r.KeyID, reset)
	for _, c := range r.Cosigned {
		w.Human("  cosigned by %s, which saw the head by %s\n", onOneLine(c.Witness), c.At)
	}
	if r.Cosignatures > 0 && len(wit.Keys) == 0 {
		w.Human("  %sit carries %s, not checked: --witness VKEY for each witness you rely on%s\n",
			dim, count(r.Cosignatures, "cosignature"), reset)
	}
	if r.Timestamps > 0 {
		w.Human("  %sit carries %s, which this program does not check: scripts/verify/verify.py\n"+
			"  --tsa-ca FILE checks them with openssl, against the authorities you rely on%s\n",
			dim, count(r.Timestamps, "RFC 3161 timestamp"), reset)
	}
	if len(r.Missing) > 0 {
		w.Human("  %ssteps %v are not in this bundle%s\n", yellow, r.Missing, reset)
	}
	if r.Format != proof.Format {
		w.Human("  %sa receipt made before proof bundles (%s), checked by the rule it was made under%s\n",
			dim, r.Format, reset)
	}
	if r.OwnKeys {
		w.Human("\n  %schecked against the keys the file brought, which proves it agrees\n"+
			"  with itself. Check it against keys you were given: --keys head.pub.json%s\n", yellow, reset)
	}
	return nil
}

// proofStamp is `quilzo proof stamp FILE [--tsa URL]`: an RFC 3161 token
// over the bundle's head, added to the file. Anybody holding a bundle can
// stamp it, the person it was given to as well as the store that made it,
// so it needs no store.
func proofStamp(args []string) error {
	fs := flag.NewFlagSet("proof stamp", flag.ContinueOnError)
	tsa := fs.String("tsa", timestamp.DefaultTSA, "the timestamp authority")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("quilzo proof stamp FILE [--tsa URL]")}
	}
	path := args[0]
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	raw, err := atomicfile.Read(path)
	if err != nil {
		return err
	}
	b, err := proof.Read(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if b.Format != proof.Format {
		return fmt.Errorf("%s is a receipt made before proof bundles (%s), which carries no timestamp: make it again", path, b.Format)
	}
	if len(b.Timestamps) >= proof.MaxTimestamps {
		return fmt.Errorf("%s carries %d timestamps already, the most a bundle is read with", path, len(b.Timestamps))
	}
	// A stamp on a bundle that does not verify would say when something
	// nobody can check existed.
	if r := proof.Check(b, nil, proof.Witnesses{}); !r.OK() {
		return fmt.Errorf("%s does not verify, so a timestamp on it would prove nothing: %s", path, r.Problems[0])
	}
	text, err := proof.StampedText(b)
	if err != nil {
		return err
	}
	w.Human("asking %s to stamp the head of %s...\n", authorityHost(*tsa), path)
	st, err := stampRequest(nil, *tsa, text)
	if err != nil {
		return err
	}
	// The file is written back with every field it had, one this program
	// does not know included, and the timestamps with the new one.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	b.Timestamps = append(b.Timestamps, proof.Timestamp{Authority: authorityHost(st.Authority),
		Token: base64.StdEncoding.EncodeToString(st.Token)})
	if fields["timestamps"], err = json.Marshal(b.Timestamps); err != nil {
		return err
	}
	out, err := json.MarshalIndent(fields, "", " ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, append(out, '\n'), info.Mode().Perm()); err != nil {
		return err
	}
	if w.JSON(map[string]any{"file": path, "authority": authorityHost(st.Authority), "timestamps": len(b.Timestamps)}) {
		return nil
	}
	w.Human("stamped by %s; the time it gives is inside the token\n", authorityHost(st.Authority))
	w.Human("  %scheck it: python3 scripts/verify/verify.py %s --keys head.pub.json --tsa-ca CHAIN.pem,\n"+
		"  with the authority's certificates; this program does not read the token%s\n", dim, path, reset)
	return nil
}

// witnessesAsked reads the witnesses' keys given to verify: each a
// witness's, and a quorum no larger than the witnesses they name.
func witnessesAsked(vkeys []string, quorum int) (proof.Witnesses, error) {
	wit := proof.Witnesses{Quorum: quorum}
	names := map[string]bool{}
	for _, vk := range vkeys {
		v, err := checkpoint.ParseVKey(vk)
		if err != nil {
			return wit, errMisused{err}
		}
		if !v.Cosigner() {
			return wit, errMisused{fmt.Errorf("%s is a log's key; --witness takes a witness's", v.Name())}
		}
		names[v.Name()] = true
		wit.Keys = append(wit.Keys, v)
	}
	if quorum < 0 || quorum > len(names) {
		return wit, errMisused{fmt.Errorf("--quorum %d, of %s given", quorum, count(len(names), "witness"))}
	}
	return wit, nil
}

// agentVerifyReceipt is `quilzo agent verify-receipt FILE [--keys FILE]`.
func agentVerifyReceipt(_ string, args []string) error {
	return proofVerify("agent verify-receipt", args)
}
