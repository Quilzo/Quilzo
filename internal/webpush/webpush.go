// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package webpush sends notifications to browsers by Web Push, from the
// standard library alone.
//
// # What is sent, and to whom
//
// A browser that agreed to notifications gives the site a subscription:
// an address at its push service (whichever the browser's maker runs, any
// https address), a public key of its own (p256dh) and a secret (auth).
// A message is posted to that address, encrypted to the browser's key so
// the push service carries it without reading it (RFC 8291, with the
// aes128gcm content coding of RFC 8188), and signed with the site's own
// key so the push service knows which site sent it (VAPID, RFC 8292).
//
// # The pieces
//
//   - Key is the site's VAPID key: an ECDSA P-256 key pair, kept as a JSON
//     Web Key in a file of the store's readable by its owner only, like the
//     store's other signing keys. Its public half is what a browser is
//     given to subscribe with (applicationServerKey).
//   - Encrypt and Decrypt are RFC 8291, checked against its Appendix A.
//   - Sender posts one message to one subscription and says whether it was
//     taken, or whether the subscription is gone (404 or 410), when it is
//     to be dropped.
//   - Store keeps the subscriptions; Dir is the one this program uses.
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

// -- the site's key (VAPID, RFC 8292) ----------------------------------------

// Key is the site's VAPID key.
type Key struct {
	priv *ecdsa.PrivateKey
}

// jwk is a private key as a JSON Web Key (RFC 7517, 7518).
type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	D   string `json:"d"`
}

// NewKey makes a key.
func NewKey() (*Key, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Key{priv: priv}, nil
}

// ParseKey reads a key Marshal wrote.
func ParseKey(raw []byte) (*Key, error) {
	var k jwk
	if err := json.Unmarshal(raw, &k); err != nil || k.Kty != "EC" || k.Crv != "P-256" {
		return nil, errors.New("not a P-256 key as a JSON Web Key")
	}
	d, err := b64.DecodeString(k.D)
	if err != nil {
		return nil, errors.New("the key's private part is not base64url")
	}
	priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		return nil, fmt.Errorf("not a P-256 private key: %w", err)
	}
	return &Key{priv: priv}, nil
}

// Marshal is the key as a JSON Web Key, private part and all: for a file
// only its owner reads.
func (k *Key) Marshal() ([]byte, error) {
	pub, err := k.priv.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	d, err := k.priv.Bytes()
	if err != nil {
		return nil, err
	}
	return json.Marshal(jwk{Kty: "EC", Crv: "P-256", X: b64.EncodeToString(pub[1:33]),
		Y: b64.EncodeToString(pub[33:]), D: b64.EncodeToString(d)})
}

// Public is the public key, uncompressed (65 bytes), base64url: what a
// browser subscribes with, and the k of the Authorization header.
func (k *Key) Public() string {
	pub, _ := k.priv.PublicKey.Bytes()
	return b64.EncodeToString(pub)
}

// Token is a VAPID token for the push service at audience (its origin),
// saying who sends (subject, a mailto: or https: address) and lasting
// until exp, which RFC 8292 holds to 24 hours at most. ES256, built here
// rather than with a library: a header, claims and a signature.
func (k *Key) Token(audience, subject string, exp time.Time) (string, error) {
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": exp.Unix(), "sub": subject})
	if err != nil {
		return "", err
	}
	signing := header + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		return "", err
	}
	// JWS's ES256 signature is r and s, 32 bytes each (RFC 7518 3.4), not
	// the ASN.1 form.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64.EncodeToString(sig), nil
}

// Authorization is the header a push service is sent (RFC 8292 3).
func (k *Key) Authorization(audience, subject string, exp time.Time) (string, error) {
	t, err := k.Token(audience, subject, exp)
	if err != nil {
		return "", err
	}
	return "vapid t=" + t + ", k=" + k.Public(), nil
}

// VerifyToken checks a VAPID token against a public key (65 bytes,
// base64url), as a push service does, and returns its claims.
func VerifyToken(token, public string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("a token is three parts")
	}
	raw, err := b64.DecodeString(public)
	if err != nil {
		return nil, err
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		return nil, err
	}
	head, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(head, &h); err != nil || h.Alg != "ES256" {
		return nil, errors.New("not an ES256 token")
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, errors.New("the signature is not 64 bytes")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, errors.New("the signature does not verify")
	}
	body, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(body, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

// -- the message (RFC 8291, aes128gcm of RFC 8188) ---------------------------

// RecordSize is the record size written in the header. A message is one
// record, so this bounds it: 4096 is what push services take.
const RecordSize = 4096

// MaxPlaintext is the most a message may say: one record of 4096 bytes,
// less the 16 of the tag and the delimiter's 1, less the header's 86, as
// push services count the whole body against 4096.
const MaxPlaintext = RecordSize - 86 - 16 - 1

// Encrypt encrypts plaintext for the browser whose public key (p256dh, 65
// bytes) and authentication secret (16 bytes) its subscription gave.
func Encrypt(uaPublic, authSecret, plaintext []byte) ([]byte, error) {
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(uaPublic, authSecret, plaintext, as, salt)
}

// encrypt is Encrypt with the sender's key pair and the salt given, which
// is what the RFC's test vector gives.
func encrypt(uaPublic, authSecret, plaintext []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > MaxPlaintext {
		return nil, fmt.Errorf("a notification says at most %d bytes; this is %d", MaxPlaintext, len(plaintext))
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("the subscription's key is not a P-256 point: %w", err)
	}
	if len(authSecret) != 16 || len(salt) != 16 {
		return nil, errors.New("the authentication secret and the salt are 16 bytes each")
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	cek, nonce, err := derive(secret, authSecret, salt, uaPublic, asPublic)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(cek)
	if err != nil {
		return nil, err
	}
	// One record, the last: the plaintext and the delimiter 0x02 (RFC
	// 8188 2), no padding.
	record := append(append([]byte{}, plaintext...), 0x02)
	out := make([]byte, 0, 16+4+1+len(asPublic)+len(record)+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, RecordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return gcm.Seal(out, nonce, record, nil), nil
}

// Decrypt is what the browser does with a message: for the tests, and for
// anybody checking what was sent.
func Decrypt(ua *ecdh.PrivateKey, authSecret, body []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("too short for the header")
	}
	salt, idlen := body[:16], int(body[20])
	if binary.BigEndian.Uint32(body[16:20]) < 18 || len(body) < 21+idlen {
		return nil, errors.New("the header is not aes128gcm")
	}
	asPublic, ciphertext := body[21:21+idlen], body[21+idlen:]
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		return nil, err
	}
	secret, err := ua.ECDH(as)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := derive(secret, authSecret, salt, ua.PublicKey().Bytes(), asPublic)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(cek)
	if err != nil {
		return nil, err
	}
	record, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, err
	}
	// The last record ends with 0x02, then any padding of zeros.
	end := len(record) - 1
	for end >= 0 && record[end] == 0 {
		end--
	}
	if end < 0 || record[end] != 0x02 {
		return nil, errors.New("not the last record")
	}
	return record[:end], nil
}

// derive is RFC 8291 3.4 and RFC 8188 2.2: the content encryption key and
// the nonce, from the shared secret, the authentication secret, the salt
// and both public keys.
func derive(secret, authSecret, salt, uaPublic, asPublic []byte) (cek, nonce []byte, err error) {
	prkKey, err := hkdf.Extract(sha256.New, secret, authSecret)
	if err != nil {
		return nil, nil, err
	}
	keyInfo := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Expand(sha256.New, prkKey, keyInfo, 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	if nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12); err != nil {
		return nil, nil, err
	}
	return cek, nonce, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
