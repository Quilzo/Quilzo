// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dpop

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

// A proof is read before anybody is known to have sent it, with a key the
// sender chose, so nothing one can hold may stop the program; and a proof
// that holds is by the key whose thumbprint it answers, whatever else the
// header says beside it.
func FuzzAProofIsReadSafely(f *testing.F) {
	const url = "https://example.org/token"
	now := time.Unix(1_790_000_000, 0)
	// The same key in each of the processes the fuzzing runs in.
	seed := sha256.Sum256([]byte("a proof's key for this test"))
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), seed[:])
	if err != nil {
		f.Fatal(err)
	}
	pub, err := PublicJWK(&key.PublicKey)
	if err != nil {
		f.Fatal(err)
	}
	proof, err := Prove(key, "POST", url, "", now)
	if err != nil {
		f.Fatal(err)
	}
	mine, err := Thumbprint(pub)
	if err != nil {
		f.Fatal(err)
	}
	claims := `{"jti":"0123456789abcdef","htm":"POST","htu":"https://example.org/token","iat":1790000000}`
	f.Add(proof, "", "", []byte(nil))
	f.Add("", `{"typ":"dpop+jwt","alg":"ES256","jwk":`+string(pub)+`}`, claims, make([]byte, 64))
	f.Add("", `{"typ":"dpop+jwt","alg":"PS256","jwk":{"kty":"RSA","n":"`+
		base64.RawURLEncoding.EncodeToString(make([]byte, 256))+`","e":"AA"}}`, claims, make([]byte, 256))
	f.Add("", `{"typ":"dpop+jwt","alg":"RS256","jwk":{"kty":"RSA","n":"`+
		base64.RawURLEncoding.EncodeToString(append(make([]byte, 255), 2))+`","e":"AQAB"}}`, claims, make([]byte, 1))
	f.Add("", `{"typ":"dpop+jwt","alg":"ES256","jwk":{"kty":"EC","crv":"P-256","x":"","y":""}}`, claims, make([]byte, 64))
	f.Fuzz(func(t *testing.T, whole, header, payload string, sig []byte) {
		if whole == "" {
			b := base64.RawURLEncoding.EncodeToString
			whole = b([]byte(header)) + "." + b([]byte(payload)) + "." + b(sig)
		}
		p, err := Verify(whole, "POST", url, "", now)
		if err == nil && p.Thumbprint != mine {
			t.Errorf("a proof by nobody's key holds, as %s: %s", p.Thumbprint, whole)
		}
		// One that holds for this request holds for no other.
		if err == nil {
			_, method := Verify(whole, "GET", url, "", now)
			_, where := Verify(whole, "POST", url+"/x", "", now)
			_, later := Verify(whole, "POST", url, "", now.Add(time.Hour))
			if method == nil || where == nil || later == nil {
				t.Errorf("a proof holds for another request: %v %v %v %s", method, where, later, whole)
			}
		}
	})
}
