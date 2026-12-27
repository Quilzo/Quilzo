// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/idempotency"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/shell"
	"github.com/quilzo/quilzo/internal/sources"
	"github.com/quilzo/quilzo/internal/vault"
)

// Once `vault rewrap` says the old key is needed only for old backups,
// everything opens without it. It moved the history alone: the register's
// side store, every credential, conversations and what runs kept still
// needed the old key, and were lost with it.
func TestAfterARewrapNothingNeedsTheOldKey(t *testing.T) {
	w = out.New(false)
	root := storeFolder(t) + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// An agent's credential kept before there was a keyring is sealed with a
	// key beside it, which the rewrap leaves nothing needing either.
	if err := setAgentSecret(root, "early", "sesame-early", "test", now); err != nil {
		t.Fatal(err)
	}
	kr, err := vault.NewKeyring("k1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(keyringPath(root), kr); err != nil {
		t.Fatal(err)
	}
	old := "k1=" + vault.EncodeKey(kr.Keys["k1"].Key)
	keys := func(v string) {
		t.Helper()
		t.Setenv(keyEnv, v)
		frameKeys.mu.Lock()
		frameKeys.at = time.Time{}
		frameKeys.mu.Unlock()
	}
	keys(old)

	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	oid, err := s.PutBlob(map[string]any{"title": "Kept in the history"})
	if err != nil {
		t.Fatal(err)
	}
	side := register.Open(s).Side()
	words, err := side.Put("finding", "text", []byte("words about somebody"))
	if err != nil {
		t.Fatal(err)
	}
	who, _, err := side.Enrol("ana@example.com", "person")
	if err != nil {
		t.Fatal(err)
	}
	if err := (&sources.Vault{Store: s}).Set("scanner", "token", "sesame-source"); err != nil {
		t.Fatal(err)
	}
	if err := setAgentSecret(root, "late", "sesame-late", "test", now); err != nil {
		t.Fatal(err)
	}
	if err := changeAccounts(root, func(f *accounts, kr *vault.Keyring) error {
		raw, err := sealToken(kr, "shop/abc", connect.Token{Access: "sesame-account"})
		f.Accounts["shop/abc"] = account{Provider: "shop", Sealed: raw}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	talk, err := buildchat.NewTalk("ana", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := talkStore(root).Create(talk); err != nil {
		t.Fatal(err)
	}
	const run = "run-20261226-0123abcd"
	frames := &runFrames{root: root, id: run, kr: kr}
	frames.keep(browser.Frame{JPEG: []byte("a picture"), Op: "open"})
	outputs := &runOutputs{root: root, id: run, kr: kr}
	outputs.keep(shell.Kept{Program: "ls", Output: []byte("a listing")})

	// Rotated, and rewrapped with both keys.
	kr, err = loadKeyring(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := kr.Add("k2", now); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(keyringPath(root), kr); err != nil {
		t.Fatal(err)
	}
	next := "k2=" + vault.EncodeKey(kr.Keys["k2"].Key)
	keys(old + "," + next)
	said := rewrapSays(t, root)
	if !strings.Contains(said, "needed only for backups") {
		t.Errorf("the old key is not said to be done with: %s", said)
	}

	// The old key is gone.
	keys(next)
	if s, err = openEncrypted(root); err != nil {
		t.Fatal(err)
	}
	opens := func(what, want string, got string, err error) {
		t.Helper()
		if err != nil || got != want {
			t.Errorf("%s is lost with the old key: %q %v", what, got, err)
		}
	}
	var page map[string]any
	if err := s.GetBlob(oid, &page); err != nil {
		t.Errorf("a page is lost with the old key: %v", err)
	}
	side = register.Open(s).Side()
	b, err := side.Get(words)
	opens("what the register keeps apart", "words about somebody", string(b), err)
	p, err := side.Who(who)
	opens("who a pseudonym is", "ana@example.com", p.Name, err)
	id, _, err := side.Lookup("ana@example.com")
	opens("the index of names", who, id, err)
	v, err := (&sources.Vault{Store: s}).Get("scanner", "token")
	opens("a source's credential", "sesame-source", v, err)
	v, _, err = sealedSecret(root, "late")
	opens("an agent's credential", "sesame-late", v, err)
	v, _, err = sealedSecret(root, "early")
	opens("an agent's credential from before the keyring", "sesame-early", v, err)
	f, err := loadAccounts(root)
	if err != nil {
		t.Fatal(err)
	}
	with, err := credentialReader(root)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := openToken(with, "shop/abc", f.Accounts["shop/abc"].Sealed)
	opens("a connected account", "sesame-account", tok.Access, err)
	if _, err := talkStore(root).Get("ana", talk.ID); err != nil {
		t.Errorf("a conversation is lost with the old key: %v", err)
	}
	b, err = runFramePicture(root, run, 1)
	opens("a run's picture", "a picture", string(b), err)
	b, err = runOutputText(root, run, 1)
	opens("a run's output", "a listing", string(b), err)
	var secrets agentSecrets
	if err := loadJSON(agentSecretsPath(root), &secrets); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(secrets); strings.Contains(string(raw), "own-") {
		t.Error("a credential is still sealed with the key kept beside it")
	}
}

// While something still needs the old key, nobody is told it can go.
func TestARewrapSaysWhatStillNeedsTheOldKey(t *testing.T) {
	w = out.New(false)
	root := storeFolder(t) + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	kr, err := vault.NewKeyring("k1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old := "k1=" + vault.EncodeKey(kr.Keys["k1"].Key)
	if err := saveJSON(keyringPath(root), kr); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, old)
	if _, _, err := keysAt(root).Do("api:ana", "a-request", "digest", func() (idempotency.Answer, bool, error) {
		return idempotency.Answer{}, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := kr.Add("k2", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(keyringPath(root), kr); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, old+",k2="+vault.EncodeKey(kr.Keys["k2"].Key))
	said := rewrapSays(t, root)
	if strings.Contains(said, "needed only for backups") || !strings.Contains(said, "idempotency/") {
		t.Errorf("a remembered request still needs the old key, and this was said: %s", said)
	}
}

// rewrapSays is what the command prints.
func rewrapSays(t *testing.T, root string) string {
	t.Helper()
	_, said := captureStdout(t)
	w = out.New(false)
	err := vaultRewrap(root, nil)
	text := said()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// Turning encryption on, and asking whether it is, both say what it leaves as
// it is.
func TestEncryptionSaysWhatItLeavesPlain(t *testing.T) {
	w = out.New(false)
	root := storeFolder(t) + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	said := func(asJSON bool, f func() error) string {
		t.Helper()
		var words bytes.Buffer
		was := w
		w = out.New(asJSON)
		w.Out, w.Err = &words, &words
		defer func() { w = was }()
		if err := f(); err != nil {
			t.Fatal(err)
		}
		return words.String()
	}
	for _, words := range []string{
		said(false, func() error { return vaultStatus(root) }),
		said(false, func() error { return vaultEnable(root, nil) }),
		said(false, func() error { return vaultStatus(root) }),
		said(true, func() error { return vaultStatus(root) }),
	} {
		for _, what := range notSealed {
			if !strings.Contains(words, what) {
				t.Errorf("nothing says that %s are not encrypted:\n%s", what, words)
			}
		}
	}
}
