// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package c2pa

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"reflect"
	"testing"
	"time"
)

// A picture comes from anybody, and so does what it says about itself: it is
// read or refused, and one that holds says what was signed.
func FuzzVerify(f *testing.F) {
	// The same key in each of the test's processes.
	seed := sha256.Sum256([]byte("a signer for this test"))
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Quilzo test signer"},
		NotBefore: time.Unix(1787000000, 0), NotAfter: time.Unix(1887000000, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		f.Fatal(err)
	}
	var said Statement
	for i, plain := range [][]byte{samplePNG(f), sampleJPEG(f)} {
		c := claim()
		c.Format = []string{"image/png", "image/jpeg"}[i]
		file, err := Embed(plain, c, [][]byte{der}, priv)
		if err != nil {
			f.Fatal(err)
		}
		if said, err = Verify(file, pub); err != nil {
			f.Fatal(err)
		}
		f.Add(file)
		f.Add(plain)
	}
	f.Fuzz(func(t *testing.T, file []byte) {
		got, err := Verify(file, pub)
		if err == nil {
			got.Format, got.Signed = said.Format, said.Signed
			if !reflect.DeepEqual(got, said) {
				t.Errorf("nobody signed %+v", got)
			}
		}
		_, _ = Read(file)
		_, _ = Embed(file, claim(), [][]byte{der}, priv)
	})
}

// A value that is read can be written, and reads the same again.
func FuzzDecode(f *testing.F) {
	for _, b := range [][]byte{{0xa1, 0x61, 'a', 0x01}, {0x9f, 0xff}, {0xd8, 0x18, 0x41, 0x00}, {0x9b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		bytes.Repeat([]byte{0x81}, 5000)} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := Decode(b)
		if err != nil {
			return
		}
		out, err := Encode(v)
		if err != nil {
			return
		}
		again, err := Decode(out)
		if err != nil || !reflect.DeepEqual(again, v) {
			t.Errorf("%x reads as %#v and then %#v: %v", b, v, again, err)
		}
	})
}
