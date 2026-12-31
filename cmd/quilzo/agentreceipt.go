// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/proof"
)

// What an agent did, in a form somebody else can check.
//
// Every action of a run is one record in the audit log (agent.action), and
// the log is a hash chain whose heads are signed with Ed25519 and ML-DSA. A
// receipt is a proof bundle (internal/proof) of a run's records: each with
// its proof of inclusion, and a signed head they are proved against. An
// auditor, a customer, or a second system can confirm from the file alone
// that these are exactly the records the log holds, unaltered, without
// seeing anything else in the log, and against keys they were given rather
// than keys the file brings.

// agentReceipt is `quilzo agent receipt RUN [-o FILE]`.
func agentReceipt(root string, args []string) error {
	fs := flag.NewFlagSet("agent receipt", flag.ContinueOnError)
	outPath := fs.String("o", "", "write the bundle here instead of printing it")
	bundle := fs.String("bundle", "", "write a self-contained replay of the run here: steps, pictures, proof")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("quilzo agent receipt RUN [-o FILE] [--bundle FILE]")}
	}
	if *bundle != "" {
		// The bundle opens the pictures the run kept, which the admin shows
		// only to whoever may change the agents: the same holds here.
		if err := authorise(root, resolveCaller(root, flagToken), auth.ActGrant, "/"); err != nil {
			return fmt.Errorf("a bundle carries the pictures the run kept, which need the access the agents screen needs: %w", err)
		}
		if err := receiptBundle(root, args[0], *bundle, time.Now()); err != nil {
			return err
		}
		rf, err := buildReceipt(root, args[0], time.Now())
		if err != nil {
			return err
		}
		fmt.Printf("%d records of run %s, each with its proof, against a head of %d signed by %s\n",
			len(rf.Entries), rf.Subject.ID, rf.Head.Size, rf.Head.KeyID)
		fmt.Printf("  the replay is %s; it opens by itself and carries the proof bundle inside\n", *bundle)
		return nil
	}
	rest := []string{args[0]}
	if *outPath != "" {
		rest = append(rest, "-o", *outPath)
	}
	return receiptCmd(root, "agent receipt", "RUN", rest, buildReceipt)
}

// appReceipt is `quilzo apps receipt CONNECTION [-o FILE]`: every call an
// app made through one connection, for the person it acted for.
func appReceipt(root string, args []string) error {
	return receiptCmd(root, "apps receipt", "CONNECTION", args, buildAppReceipt)
}

func receiptCmd(root, name, what string, args []string,
	build func(root, id string, now time.Time) (*proof.Bundle, error)) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	outPath := fs.String("o", "", "write the bundle here instead of printing it")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("quilzo %s %s [-o FILE]", name, what)}
	}
	b, err := build(root, args[0], time.Now())
	if err != nil {
		return err
	}
	return writeBundle(b, *outPath, 0o644)
}

// writeBundle prints a bundle, or writes it to path and says what it holds
// and how to check it.
func writeBundle(b *proof.Bundle, path string, mode os.FileMode) error {
	body, err := json.MarshalIndent(b, "", " ")
	if err != nil {
		return err
	}
	if toStdout(path) {
		_, err = os.Stdout.Write(append(body, '\n'))
		return err
	}
	if err := os.WriteFile(path, body, mode); err != nil {
		return err
	}
	w.Human("%s of %s, each with its proof, against a head of %d signed by %s\n",
		count(len(b.Entries), "record"), onOneLine(b.Subject.What()), b.Head.Size, b.Head.KeyID)
	if len(b.Cosignatures) > 0 {
		w.Human("  %s by witnesses, which a checker relies on with --witness VKEY\n", count(len(b.Cosignatures), "cosignature"))
	}
	w.Human("  %scheck it anywhere: quilzo proof verify %s --keys head.pub.json, or scripts/verify/verify.py%s\n",
		dim, path, reset)
	return nil
}

func buildReceipt(root, run string, now time.Time) (*proof.Bundle, error) {
	if !agent.ValidRecordID(run) {
		return nil, errMisused{fmt.Errorf("%q is not a run id", run)}
	}
	b, err := proveRecords(root, proof.Subject{Kind: proof.Run, ID: run}, now)
	if err != nil {
		return nil, err
	}
	if len(b.Entries) == 0 {
		return nil, fmt.Errorf("the log holds no record of run %s", run)
	}
	b.Subject.Label = b.Entries[0].Entry.Detail["agent"]
	return b, nil
}

// buildAppReceipt is every call an app made through one connection.
func buildAppReceipt(root, connection string, now time.Time) (*proof.Bundle, error) {
	if !reConnection.MatchString(connection) {
		return nil, errMisused{fmt.Errorf("%q is not an app connection's id (gr_…)", connection)}
	}
	b, err := proveRecords(root, proof.Subject{Kind: proof.App, ID: connection}, now)
	if err != nil {
		return nil, err
	}
	if len(b.Entries) == 0 {
		return nil, fmt.Errorf("the log holds no call made through %s", connection)
	}
	b.Subject.Label = b.Entries[0].Entry.Model
	return b, nil
}

var reConnection = lazyre.New(`^gr_[0-9a-f]{16}$`)

// proveRecords is a bundle of the log's records about subject, each with
// its proof, and a head they are proved against signed with the log's
// keys. It holds no records, and no head, when the log has none.
//
// The head is the newest one witnesses cosigned, with their cosignatures,
// when that head holds every record; otherwise a head signed now, which
// no witness has seen.
func proveRecords(root string, subject proof.Subject, now time.Time) (*proof.Bundle, error) {
	events, err := auditEntries(root)
	if err != nil {
		return nil, err
	}
	entries, head, err := proof.Collect(events, subject, now)
	if err != nil {
		return nil, err
	}
	entries = proof.Taken(events, entries)
	b := &proof.Bundle{Format: proof.Format, Subject: subject, Made: now.UTC().Format(time.RFC3339), Entries: entries}
	if len(entries) == 0 {
		return b, nil
	}
	signer, err := headSigner(root)
	if err != nil {
		return nil, err
	}
	wh, ok, err := newestWitnessed(root, signer.Verifier().KeyID(), entries[len(entries)-1].Index)
	if err != nil {
		return nil, err
	}
	if ok {
		if wh.Head.Size > len(events) {
			return nil, fmt.Errorf("witnesses cosigned this log at %s and it holds %s: entries they saw are gone "+
				"(quilzo auditlog verify)", count(wh.Head.Size, "entry"), count(len(events), "entry"))
		}
		if b.Entries, head, err = proof.Collect(events[:wh.Head.Size], subject, now); err != nil {
			return nil, err
		}
		b.Entries = proof.Taken(events, b.Entries)
		if head.Root != wh.Head.Root || len(b.Entries) != len(entries) {
			return nil, fmt.Errorf("the log's first %s no longer make the head witnesses cosigned: "+
				"entries the witnesses saw have changed (quilzo auditlog verify)", count(wh.Head.Size, "entry"))
		}
		b.Head, b.Cosignatures = wh.Head, wh.Cosignatures
	} else if b.Head, err = signer.Sign(head); err != nil {
		return nil, err
	}
	ed, ml := signer.Verifier().PublicKeys()
	b.Keys = publishedKeys{KeyID: signer.Verifier().KeyID(),
		Ed25519: base64.StdEncoding.EncodeToString(ed), MLDSA: base64.StdEncoding.EncodeToString(ml)}
	return b, nil
}
