// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webauthn_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/webauthn"
)

// Whatever a browser sends in place of a passkey's answer, signing in with
// it works for the answer the passkey gave and for no other.
func FuzzPasskey(f *testing.F) {
	// The same key in each of the test's processes.
	seed := sha256.Sum256([]byte("a passkey for this test"))
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), seed[:])
	if err != nil {
		f.Fatal(err)
	}
	const challenge = "dGhlIGNoYWxsZW5nZSBvZiB0aGlzIHRlc3QsIDMyIGI"
	a := &authenticator{key: k, rpID: rpID, count: 2}
	reg, as := a.register(f, challenge), a.assert(f, challenge)
	cred, err := party().Register(challenge, reg)
	if err != nil {
		f.Fatal(err)
	}
	cred.SignCount = 1
	if _, err := party().Verify(cred, challenge, as); err != nil {
		f.Fatal(err)
	}
	f.Add(as.ID, as.ClientDataJSON, as.AuthenticatorData, as.Signature, reg.PublicKey, reg.Algorithm)
	f.Add("", "e30", "AAAA", "MAYCAQECAQE", "MAA", -257)
	// The same bytes can be written in more than one way.
	same := func(a, b string) bool {
		x, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(a, "="))
		y, _ := base64.RawURLEncoding.DecodeString(b)
		return bytes.Equal(x, y)
	}
	f.Fuzz(func(t *testing.T, id, client, data, sig, public string, alg int) {
		_, err := party().Verify(cred, challenge, webauthn.Assertion{ID: id, ClientDataJSON: client, AuthenticatorData: data, Signature: sig})
		if err == nil && (!same(client, as.ClientDataJSON) || !same(data, as.AuthenticatorData) || !same(id, as.ID)) {
			t.Errorf("an answer the passkey never gave was taken: %q %q %q", id, client, data)
		}
		got, err := party().Register(challenge, webauthn.Registration{ID: id, ClientDataJSON: reg.ClientDataJSON,
			AuthenticatorData: data, PublicKey: public, Algorithm: alg})
		if err != nil {
			return
		}
		// What was kept can be read back and asked for an answer.
		b, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var kept webauthn.Credential
		if err := json.Unmarshal(b, &kept); err != nil {
			t.Fatal(err)
		}
		_, _ = party().Verify(kept, challenge, as)
	})
}
