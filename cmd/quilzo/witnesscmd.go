// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/witness"
)

// `quilzo witness` is a witness: it cosigns other logs' checkpoints, by the
// protocol any transparency log speaks (internal/witness), so an auditor, a
// customer or a regulator can vouch that a Quilzo store, or any other log,
// showed them the history it shows everybody. It needs no store.

// witnessKeyFormat names a witness's key file.
const witnessKeyFormat = "quilzo-witness-key/1"

// witnessKeyFile is a witness's two keys under one name: Ed25519, which
// every verifier of checkpoints reads, and ML-DSA-44, which the protocol
// says a witness should sign with and which outlasts Ed25519.
type witnessKeyFile struct {
	Format  string `json:"format"`
	Name    string `json:"name"`
	Ed25519 string `json:"ed25519"`
	MLDSA44 string `json:"mldsa44"`
}

func cmdWitness(args []string) error {
	if len(args) == 0 {
		return witnessUsage()
	}
	switch args[0] {
	case "keygen":
		return witnessKeygen(args[1:])
	case "vkey":
		return witnessVKey(args[1:])
	case "serve":
		return witnessServe(args[1:])
	case "show":
		return witnessShow(args[1:])
	}
	return witnessUsage()
}

func witnessUsage() error {
	return errMisused{errors.New(`usage: quilzo witness <command>

  keygen NAME FILE        a witness's keys, named NAME (a URL without its scheme, say)
  vkey FILE               the keys as logs and verifiers are given them
  serve --key FILE --log VKEY [--log VKEY ...] --state FILE [--addr HOST:PORT]
                          cosign those logs' checkpoints, each only if it extends the last
  show --state FILE       the logs witnessed, and the checkpoints kept that it could not cosign`)}
}

func witnessKeygen(args []string) error {
	args, err := positionals(args, 2)
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errMisused{errors.New("usage: quilzo witness keygen NAME FILE")}
	}
	name, path := args[0], args[1]
	if !checkpoint.ValidName(name) {
		return errMisused{fmt.Errorf("%q cannot name a witness: no spaces or plus signs, at most 255 bytes", name)}
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists; a key is not overwritten", path)
	}
	ed := make([]byte, ed25519.SeedSize)
	ml := make([]byte, mldsa.PrivateKeySize)
	if _, err := rand.Read(ed); err != nil {
		return err
	}
	if _, err := rand.Read(ml); err != nil {
		return err
	}
	f := witnessKeyFile{Format: witnessKeyFormat, Name: name,
		Ed25519: base64.StdEncoding.EncodeToString(ed), MLDSA44: base64.StdEncoding.EncodeToString(ml)}
	signers, err := f.signers()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if w.JSON(map[string]any{"name": name, "file": path, "vkeys": vkeys(signers)}) {
		return nil
	}
	w.Human("wrote %s: the keys of the witness %s. Keep it where only the witness can read it.\n", path, name)
	printVKeys(signers)
	return nil
}

func (f witnessKeyFile) signers() ([]checkpoint.Signer, error) {
	if f.Format != witnessKeyFormat {
		return nil, fmt.Errorf("this is a %q file, not a witness's keys (%s)", f.Format, witnessKeyFormat)
	}
	ed, err1 := base64.StdEncoding.DecodeString(f.Ed25519)
	ml, err2 := base64.StdEncoding.DecodeString(f.MLDSA44)
	if err1 != nil || err2 != nil || len(ed) != ed25519.SeedSize {
		return nil, errors.New("the witness's keys are not two seeds in base64")
	}
	mk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), ml)
	if err != nil {
		return nil, fmt.Errorf("the ML-DSA-44 key: %w", err)
	}
	a, err := checkpoint.Cosigner(f.Name, ed25519.NewKeyFromSeed(ed), nil)
	if err != nil {
		return nil, err
	}
	b, err := checkpoint.Cosigner(f.Name, mk, nil)
	if err != nil {
		return nil, err
	}
	return []checkpoint.Signer{a, b}, nil
}

func loadWitnessKey(path string) ([]checkpoint.Signer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f witnessKeyFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s is not a witness's keys: %w", path, err)
	}
	s, err := f.signers()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func vkeys(signers []checkpoint.Signer) []string {
	var out []string
	for _, s := range signers {
		out = append(out, s.Verifier().VKey())
	}
	return out
}

func printVKeys(signers []checkpoint.Signer) {
	w.Human("\n  give a log's operator these, for quilzo auditlog witness add, and verifiers either:\n")
	for _, s := range signers {
		w.Human("    %s\n", s.Verifier().VKey())
	}
	w.Human("  %sthe first is Ed25519, which every checker of checkpoints reads; the second\n"+
		"  is ML-DSA-44, the post-quantum one%s\n", dim, reset)
}

func witnessVKey(args []string) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo witness vkey FILE")}
	}
	signers, err := loadWitnessKey(args[0])
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"name": signers[0].Verifier().Name(), "vkeys": vkeys(signers)}) {
		return nil
	}
	for _, v := range vkeys(signers) {
		w.Human("%s\n", v)
	}
	return nil
}

// repeated is a flag given more than once.
type repeated []string

func (r *repeated) String() string     { return fmt.Sprint(*r) }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

// witnessFrom is the witness a key file, logs' keys and a state file make.
func witnessFrom(keyPath string, logs []string, statePath string) (*witness.Witness, error) {
	signers, err := loadWitnessKey(keyPath)
	if err != nil {
		return nil, err
	}
	var known []checkpoint.Verifier
	for _, l := range logs {
		v, err := checkpoint.ParseVKey(l)
		if err != nil {
			return nil, errMisused{err}
		}
		if v.Cosigner() {
			return nil, errMisused{fmt.Errorf("%s is a witness's key; --log takes a log's (quilzo auditlog witness vkey)", v.Name())}
		}
		known = append(known, v)
	}
	return witness.New(signers, known, statePath)
}

func witnessServe(args []string) error {
	fs := flag.NewFlagSet("witness serve", flag.ContinueOnError)
	key := fs.String("key", "", "the witness's key file (quilzo witness keygen)")
	state := fs.String("state", "", "where the witness keeps what it has cosigned")
	addr := fs.String("addr", "127.0.0.1:7380", "listen address")
	var logs repeated
	fs.Var(&logs, "log", "a log's verifier key; given once for each log witnessed")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if *key == "" || *state == "" || len(logs) == 0 {
		return errMisused{errors.New("usage: quilzo witness serve --key FILE --log VKEY [--log VKEY ...] --state FILE [--addr HOST:PORT]")}
	}
	wit, err := witnessFrom(*key, logs, *state)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: *addr, Handler: wit.Handler(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10}
	fmt.Printf("the witness %s on http://%s, for %s\n", wit.Name(), *addr, count(len(logs), "log"))
	fmt.Printf("  %slogs post checkpoints to /add-checkpoint; anybody reads the newest cosigned one\n"+
		"  at /<hex SHA-256 of the origin>/checkpoint. Serve it over TLS from a proxy in front.%s\n", dim, reset)
	if n := len(wit.State().Forks); n > 0 {
		fmt.Fprintf(os.Stderr, "  %sit has kept %s of checkpoints it could not cosign as one history: quilzo witness show --state %s%s\n",
			noteYellow, count(n, "pair"), *state, noteReset)
	}
	return srv.ListenAndServe()
}

func witnessShow(args []string) error {
	fs := flag.NewFlagSet("witness show", flag.ContinueOnError)
	state := fs.String("state", "", "the witness's state file")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if *state == "" {
		return errMisused{errors.New("usage: quilzo witness show --state FILE")}
	}
	raw, err := os.ReadFile(*state)
	if err != nil {
		return err
	}
	var s witness.State
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("%s is not a witness's state: %w", *state, err)
	}
	if w.JSON(s) {
		if len(s.Forks) > 0 {
			return errBlocked{fmt.Errorf("%s of checkpoints not cosigned as one history, kept", count(len(s.Forks), "pair"))}
		}
		return nil
	}
	origins := make([]string, 0, len(s.Logs))
	for o := range s.Logs {
		origins = append(origins, o)
	}
	sort.Strings(origins)
	if len(origins) == 0 {
		w.Human("this witness has cosigned nothing yet\n")
	}
	for _, o := range origins {
		l := s.Logs[o]
		w.Human("%s%s%s  %s at %s\n", bold, onOneLine(o), reset, count(int(l.Size), "entry"), l.At.Format(time.RFC3339))
	}
	for _, f := range s.Forks {
		w.Human("\n%s%s%s, seen %s: %s\n", red, onOneLine(f.Origin), reset, f.Seen.Format(time.RFC3339), onOneLine(f.Why))
		w.Human("  %sboth checkpoints are in %s as the log signed them: cosigned, then offered%s\n", dim, *state, reset)
	}
	if len(s.Forks) > 0 {
		return errBlocked{fmt.Errorf("%s of checkpoints not cosigned as one history, kept", count(len(s.Forks), "pair"))}
	}
	return nil
}
