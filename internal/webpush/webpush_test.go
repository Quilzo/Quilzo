// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webpush

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// RFC 8291 Appendix A, every value as the RFC gives it: the keys, the
// salt and the secret it starts from, each step it derives, and the
// message it ends with, byte for byte.
func TestTheRFC8291VectorIsMetExactly(t *testing.T) {
	const (
		plaintext = "When I grow up, I want to be a watermelon"
		asPrivate = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
		asPublic  = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
		uaPrivate = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
		uaPublic  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
		salt      = "DGv6ra1nlYgDCS1FRnbzlw"
		auth      = "BTBZMqHH6r4Tts7J_aSIgg"
		secret    = "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs"
		cek       = "oIhVW04MRdy2XN9CiKLxTg"
		nonce     = "4h_95klXJ5E_qnoN"
		message   = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	)
	as, err := ecdh.P256().NewPrivateKey(unb64(t, asPrivate))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(as.PublicKey().Bytes()); got != asPublic {
		t.Fatalf("the sender's public key is %s", got)
	}
	ua, err := ecdh.P256().NewPrivateKey(unb64(t, uaPrivate))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(ua.PublicKey().Bytes()); got != uaPublic {
		t.Fatalf("the browser's public key is %s", got)
	}
	shared, err := as.ECDH(ua.PublicKey())
	if err != nil || b64.EncodeToString(shared) != secret {
		t.Fatalf("the shared secret is %s (%v)", b64.EncodeToString(shared), err)
	}
	gotCEK, gotNonce, err := derive(shared, unb64(t, auth), unb64(t, salt), unb64(t, uaPublic), unb64(t, asPublic))
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(gotCEK) != cek || b64.EncodeToString(gotNonce) != nonce {
		t.Fatalf("the key is %s and the nonce %s", b64.EncodeToString(gotCEK), b64.EncodeToString(gotNonce))
	}
	body, err := encrypt(unb64(t, uaPublic), unb64(t, auth), []byte(plaintext), as, unb64(t, salt))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(body); got != message {
		t.Fatalf("the message is\n%s\nand the RFC's is\n%s", got, message)
	}
	back, err := Decrypt(ua, unb64(t, auth), unb64(t, message))
	if err != nil || string(back) != plaintext {
		t.Fatalf("the RFC's message decrypts to %q (%v)", back, err)
	}
}

// What is encrypted with a fresh key and salt decrypts with the browser's
// key and secret, and with nothing else; a message too long for a record
// is refused before anything is sent.
func TestAMessageDecryptsOnlyForItsBrowser(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	body, err := Encrypt(ua.PublicKey().Bytes(), auth, []byte(`{"title":"Open today"}`))
	if err != nil {
		t.Fatal(err)
	}
	if back, err := Decrypt(ua, auth, body); err != nil || string(back) != `{"title":"Open today"}` {
		t.Fatalf("%q %v", back, err)
	}
	other, _ := ecdh.P256().GenerateKey(rand.Reader)
	if _, err := Decrypt(other, auth, body); err == nil {
		t.Error("another browser's key decrypts it")
	}
	if _, err := Encrypt(ua.PublicKey().Bytes(), auth, bytes.Repeat([]byte("x"), MaxPlaintext+1)); err == nil {
		t.Error("a message longer than a record is encrypted")
	}
	if _, err := Encrypt([]byte("not a key"), auth, []byte("x")); err == nil {
		t.Error("a key that is not a point is taken")
	}
}

// A VAPID token is an ES256 JWT that verifies with the site's public key
// and names the push service and the sender; the key survives the file.
func TestAVAPIDTokenVerifies(t *testing.T) {
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	k2, err := ParseKey(raw)
	if err != nil || k2.Public() != k.Public() {
		t.Fatalf("the key does not survive its file: %v", err)
	}
	if len(unb64(t, k.Public())) != 65 {
		t.Errorf("the public key is not 65 bytes")
	}
	exp := time.Now().Add(12 * time.Hour)
	h, err := k2.Authorization("https://push.example.net", "https://shop.example", exp)
	if err != nil {
		t.Fatal(err)
	}
	tok, key, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || !strings.HasPrefix(h, "vapid t=") || key != k.Public() {
		t.Fatalf("the header is %q", h)
	}
	claims, err := VerifyToken(tok, key)
	if err != nil {
		t.Fatal(err)
	}
	if claims["aud"] != "https://push.example.net" || claims["sub"] != "https://shop.example" ||
		int64(claims["exp"].(float64)) != exp.Unix() {
		t.Errorf("%v", claims)
	}
	other, _ := NewKey()
	if _, err := VerifyToken(tok, other.Public()); err == nil {
		t.Error("another key verifies it")
	}
	if _, err := VerifyToken(tok[:len(tok)-4]+"AAAA", key); err == nil {
		t.Error("a changed signature verifies")
	}
}
