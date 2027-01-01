// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/mlkem"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

func testKeys2(t testing.TB) *Keys2 {
	t.Helper()
	k, err := NewKeys2(testApp)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// keys are those the letters of the file are locked to, under one number.
func (v *letters2) keys(t testing.TB, n uint32) *Keys2 {
	t.Helper()
	return &Keys2{V: 2, App: v.App, Letters: []LetterKey{{N: n, Private: fromHex(t, v.Recipient)}}}
}

func TestOpensWhatABrowserLocks2(t *testing.T) {
	v := readJSON[letters2](t, letters2File)
	if _, pub, err := v.keys(t, 7).Public(); err != nil || base64.StdEncoding.EncodeToString(pub) != v.Public || len(pub) != 1665 {
		t.Errorf("the public key is another: %v", err)
	}
	if len(v.Letters) != 8 {
		t.Fatalf("%d letters, and there are eight", len(v.Letters))
	}
	for _, l := range v.Letters {
		// js/test/kem.test.mjs has the page lock the same to the same bytes.
		sealed := v.lockedBy(t, l)
		if sum := sha256.Sum256(sealed); hex.EncodeToString(sum[:]) != l.Sum || len(sealed) != l.Len || (len(sealed)-1686)%1024 != 0 {
			t.Errorf("%s: %d bytes that come to %x", l.Name, len(sealed), sum)
		}
		if l.Sealed != "" && l.Sealed != base64.StdEncoding.EncodeToString(sealed) {
			t.Errorf("%s: what stands in the file is another letter", l.Name)
		}
		got, err := Open2(v.keys(t, l.Key), l.about(t), sealed)
		if err != nil || !bytes.Equal(got, l.plain()) {
			t.Errorf("%s opens as %d bytes: %v", l.Name, len(got), err)
		}
	}
}

func TestEveryWrongLetterStaysClosed2(t *testing.T) {
	v := readJSON[letters2](t, letters2File)
	first := v.lockedBy(t, v.Letters[0])
	if len(v.Wrong) < 20 {
		t.Fatalf("only %d wrong ones", len(v.Wrong))
	}
	for _, w := range v.Wrong {
		a, k, sealed := v.Letters[0].about(t), v.keys(t, 7), w.to(t, first)
		if w.Line != nil {
			switch *w.Line {
			case 0:
				a.Kind = w.Says
			case 1:
				a.Name = w.Says
			case 2:
				a.Ver = w.Says
			case 3:
				a.ID = w.Says
			default:
				a.Kind, a.Code = KindBook, CodeHash(w.Says) // only a booking has one
			}
		}
		if w.App != "" {
			k.App = w.App
		}
		if w.Recipient != "" {
			k.Letters[0].Private = fromHex(t, w.Recipient)
		}
		// The key has whatever number the letter names, so that it is the lock
		// that stays closed and not the list of keys.
		for _, n := range []uint32{7, 6} {
			k.Letters[0].N = n
			if got, err := Open2(k, a, sealed); !errors.Is(err, ErrLocked) || got != nil {
				t.Errorf("%s opens with key %d: %q, %v", w.Name, n, got, err)
			}
		}
	}
	// The letters of before, and a letter for a key that is not here.
	_, _, about, old := theVectors(t)
	for i := range old {
		if _, err := Open2(v.keys(t, 7), about[i], old[i]); !errors.Is(err, ErrLocked) {
			t.Errorf("a letter of version 1 opens: %v", err)
		}
	}
	if _, err := Open2(v.keys(t, 8), v.Letters[0].about(t), first); !errors.Is(err, ErrLocked) {
		t.Errorf("a letter opens with the key of another number: %v", err)
	}
}

func TestNobodyLocksToAWrongKey2(t *testing.T) {
	v := readJSON[letters2](t, letters2File)
	pub, err := base64.StdEncoding.DecodeString(v.Public)
	if err != nil || len(v.Keys) < 9 {
		t.Fatalf("%d wrong keys: %v", len(v.Keys), err)
	}
	for _, w := range v.Keys {
		if _, err := hpke.MLKEM1024P384().NewPublicKey(w.to(t, pub)); err == nil {
			t.Errorf("%s: taken for a key", w.Name)
		}
	}
}

// The thousand of the file, which the page's script has to come to as well.
func TestMLKEMComesToTheSameSums(t *testing.T) {
	v := readJSON[letters2](t, letters2File)
	if got := kemSums(t); !slices.Equal(got, v.KEM.Sums) || len(got) != 10 {
		t.Error("the thousand cases come to other sums")
	}
	if kemEdges(t) != v.KEM.Edges {
		t.Error("the keys at the edges come to another sum")
	}
}

// A letter is safe as long as either of its two locks holds: whoever has one
// half of the key opens nothing.
func TestHalfAKeyOpensNothing2(t *testing.T) {
	k := testKeys2(t)
	a := letters()[0]
	sealed, err := Seal2(k, a, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	words, _ := a.words()
	// The two halves are made from the 32 bytes as the draft says.
	s := sha3.NewSHAKE256()
	_, _ = s.Write(k.Letters[0].Private)
	seed, number := make([]byte, 64), make([]byte, 48)
	_, _ = s.Read(seed)
	_, _ = s.Read(number)
	opens := func(seed, number []byte) bool {
		t.Helper()
		pq, err := mlkem.NewDecapsulationKey1024(seed)
		if err != nil {
			t.Fatal(err)
		}
		old, err := ecdh.P384().NewPrivateKey(number)
		if err != nil {
			t.Fatal(err)
		}
		key, err := hpke.NewHybridPrivateKey(pq, old)
		if err != nil {
			t.Fatal(err)
		}
		with, err := hpke.NewRecipient(sealed[5:1670], key, hpke.HKDFSHA384(), hpke.AES256GCM(), boundTo2(k.App, 1))
		if err != nil {
			t.Fatal(err)
		}
		_, err = with.Open(words, sealed[1670:])
		return err == nil
	}
	if !opens(seed, number) {
		t.Fatal("the whole key does not open it")
	}
	if opens(make([]byte, 64), number) || opens(seed, sum384("another")) {
		t.Error("half of the key opens it")
	}
}

func TestAChangedLetterDoesNotOpen2(t *testing.T) {
	k := testKeys2(t)
	for _, a := range letters() {
		sealed, err := Seal2(k, a, []byte(inside))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Open2(k, a, sealed); err != nil || string(got) != inside {
			t.Fatalf("%s: %q, %v", a.Kind, got, err)
		}
		for what, change := range map[string]func(*About){
			"name": func(a *About) { a.Name += "x" }, "id": func(a *About) { a.ID = a.ID[1:] + "0" },
			"kind": func(a *About) {
				a.Kind = map[string]string{KindForm: KindOwn, KindBook: KindOwn, KindOwn: KindBook}[a.Kind]
			},
			"none":  func(a *About) { a.Kind = "" },
			"lines": func(a *About) { a.Name += "\n" },
			"start or version": func(a *About) {
				if a.Kind == KindForm {
					a.Ver = "5f0c1b2a3d4e5f61"
				} else {
					a.Start++
				}
			},
		} {
			b := a
			change(&b)
			if got, err := Open2(k, b, sealed); !errors.Is(err, ErrLocked) || got != nil {
				t.Errorf("%s with another %s opens: %q, %v", a.Kind, what, got, err)
			}
		}
		for i := 0; i < len(sealed); i += 1 + i/16 {
			b := bytes.Clone(sealed)
			b[i] ^= 1
			if _, err := Open2(k, a, b); !errors.Is(err, ErrLocked) {
				t.Errorf("%s opens with byte %d changed: %v", a.Kind, i, err)
			}
		}
	}
	// The code is inside and its hash outside, and both are the sender's to
	// write.
	a := letters()[1]
	for _, plain := range []string{`{"code":"another"}`, `{"code":""}`, `{}`, `not JSON`, ``} {
		sealed, err := Seal2(k, a, []byte(plain))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Open2(k, a, sealed); !errors.Is(err, ErrLocked) {
			t.Errorf("a booking that says %q opens: %v", plain, err)
		}
	}
	// A length that is not true.
	_, pub, err := k.Public()
	if err != nil {
		t.Fatal(err)
	}
	enc, seal := sender2(t, sum384("one"), sum256("two"), pub, string(boundTo2(k.App, 1)))
	words, _ := letters()[0].words()
	for _, size := range []uint32{1020, 1021, 1 << 31, 1<<32 - 1} {
		filled := make([]byte, 1024)
		binary.BigEndian.PutUint32(filled, size)
		_, err := Open2(k, letters()[0], append(append([]byte{2, 0, 0, 0, 1}, enc...), seal(string(words), filled)...))
		if (err == nil) != (size == 1020) {
			t.Errorf("one that says it is %d long: %v", size, err)
		}
	}
}

func TestALetterIsFilledUpToOneOfSevenSizes2(t *testing.T) {
	k, a := testKeys2(t), letters()[0]
	for plain, want := range map[int]int{0: 1024, 1020: 1024, 1021: 2048, 2044: 2048, 2045: 4096, 16380: 16384, 65532: 65536} {
		sealed, err := Seal2(k, a, make([]byte, plain))
		if err != nil || len(sealed) != want+1686 {
			t.Errorf("%d bytes are locked as %d: %v", plain, len(sealed), err)
		}
		if got, err := Open2(k, a, sealed); err != nil || len(got) != plain {
			t.Errorf("%d bytes come back as %d: %v", plain, len(got), err)
		}
	}
	if _, err := Seal2(k, a, make([]byte, 65533)); err == nil {
		t.Error("one that is too long was locked")
	}
	if _, err := Seal2(&Keys2{App: testApp}, a, nil); err == nil {
		t.Error("locked without a key")
	}
	one, _ := Seal2(k, a, []byte("x"))
	two, _ := Seal2(k, a, []byte("x"))
	if bytes.Equal(one[5:1573], two[5:1573]) || bytes.Equal(one[1573:1670], two[1573:1670]) || bytes.Equal(one[1670:], two[1670:]) {
		t.Error("the same letter is locked in the same way twice")
	}
}

func TestBrokenLettersStayClosed2(t *testing.T) {
	v := readJSON[letters2](t, letters2File)
	r := rand.New(rand.NewPCG(3, 4))
	for i, l := range v.Letters[:3] {
		k, a, sealed := v.keys(t, l.Key), l.about(t), v.lockedBy(t, l)
		for range many(t, 20_000) {
			b := broken(r, sealed)
			if bytes.Equal(b, sealed) {
				continue
			}
			if got, err := Open2(k, a, b); !errors.Is(err, ErrLocked) || got != nil {
				t.Fatalf("letter %d: %x opens as %q: %v", i, b, got, err)
			}
		}
	}
}

// What came from the letterbox is bytes of anybody: opened or refused.
func FuzzOpen2(f *testing.F) {
	v := readJSON[letters2](f, letters2File)
	k := v.keys(f, 7)
	for _, l := range v.Letters[:4] {
		a := l.about(f)
		f.Add(v.lockedBy(f, l), a.Kind, a.Name, a.Ver, a.ID, a.Code, a.Start)
	}
	f.Add([]byte{}, "form", "", "", "", "", int64(0))
	f.Add(append([]byte{2, 0, 0, 0, 7}, make([]byte, 2705)...), "own", "x", "", "", "", int64(-1))
	f.Fuzz(func(t *testing.T, b []byte, kind, name, ver, id, code string, start int64) {
		a := About{Kind: kind, Name: name, Ver: ver, ID: id, Code: code, Start: start}
		got, err := Open2(k, a, b)
		if err != nil && (got != nil || !errors.Is(err, ErrLocked)) {
			t.Fatalf("%v with %q", err, got)
		}
	})
}

func BenchmarkOpen2(b *testing.B) {
	k, a := testKeys2(b), letters()[0]
	sealed, err := Seal2(k, a, []byte("hello"))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := Open2(k, a, sealed); err != nil {
			b.Fatal(err)
		}
	}
}
