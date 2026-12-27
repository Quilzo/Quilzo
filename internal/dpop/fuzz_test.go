// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dpop

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"testing"
	"time"
)

// Anybody can send a proof. One made for one request holds for that one.
func FuzzProof(f *testing.F) {
	seed := sha256.Sum256([]byte("a proof's key for this test"))
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), seed[:])
	if err != nil {
		f.Fatal(err)
	}
	now := time.Unix(1787000000, 0)
	proof, err := Prove(key, "POST", "https://admin.example/mcp", "qz_token", now)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(proof, []byte(`{"kty":"EC","crv":"P-256","x":"AA","y":"AA"}`))
	f.Add("e30.e30.AA", []byte(`{"kty":"RSA","n":"AQAB","e":"AAAAAAAAAAAAAAAAAAAAAAAA"}`))
	f.Fuzz(func(t *testing.T, proof string, jwk []byte) {
		if _, err := Verify(proof, "POST", "https://admin.example/mcp", "qz_token", now); err == nil {
			for _, other := range [][3]string{{"GET", "https://admin.example/mcp", "qz_token"},
				{"POST", "https://admin.example/other", "qz_token"}, {"POST", "https://admin.example/mcp", "qz_other"}} {
				if _, err := Verify(proof, other[0], other[1], other[2], now); err == nil {
					t.Errorf("a proof holds for %v as well: %q", other, proof)
				}
			}
			if _, err := Verify(proof, "POST", "https://admin.example/mcp", "qz_token", now.Add(time.Hour)); err == nil {
				t.Errorf("a proof holds an hour later: %q", proof)
			}
		}
		_, _ = Thumbprint(jwk)
	})
}
