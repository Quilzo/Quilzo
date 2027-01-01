// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The two files that hold both ends to the same bytes. Each was made once, by
// this (QZ_WRITE=1 makes them anew), and is read by the tests here and by
// js/test/kem.test.mjs and js/test/sign2.test.mjs.
const (
	letters2File = "testdata/letters2.json"
	signs2File   = "testdata/signs2.json"
)

// change is one that somebody makes to bytes on their way: some are turned, set
// to others, taken away at the end, or come on top.
type change struct {
	At   int    `json:"at,omitempty"`
	Xor  byte   `json:"xor,omitempty"`
	Set  string `json:"set,omitempty"`
	Cut  int    `json:"cut,omitempty"`
	More int    `json:"more,omitempty"`
}

func (c change) to(t testing.TB, b []byte) []byte {
	t.Helper()
	b = append(bytes.Clone(b), make([]byte, c.More)...)
	b = b[:len(b)-c.Cut]
	if c.At < len(b) {
		b[c.At] ^= c.Xor
		copy(b[c.At:], fromHex(t, c.Set))
	}
	return b
}

// letter2 is one of the file. What it says is Text, written Times times.
type letter2 struct {
	Name   string   `json:"name"`
	Key    uint32   `json:"key"`
	Words  []string `json:"aad"`
	Text   string   `json:"text"`
	Times  int      `json:"times"`
	Len    int      `json:"len"`
	Sum    string   `json:"sealed_sha256"`
	Sealed string   `json:"sealed,omitempty"`
}

func (l letter2) plain() []byte { return []byte(strings.Repeat(l.Text, l.Times)) }

func (l letter2) about(t testing.TB) About {
	t.Helper()
	a := About{Kind: l.Words[0], Name: l.Words[1], ID: l.Words[3], Code: l.Words[4]}
	if a.Kind == KindForm {
		a.Ver = l.Words[2]
		return a
	}
	var err error
	if a.Start, err = strconv.ParseInt(l.Words[2], 10, 64); err != nil {
		t.Fatal(err)
	}
	return a
}

type wrongLetter struct {
	Name string `json:"name"`
	change
	// Line is the line beside the letter that says something else, and App and
	// Recipient are another web app and another key.
	Line      *int   `json:"line,omitempty"`
	Says      string `json:"says,omitempty"`
	App       string `json:"app,omitempty"`
	Recipient string `json:"recipient,omitempty"`
}

type wrongKey struct {
	Name string `json:"name"`
	change
}

type letters2 struct {
	App string `json:"app"`
	// Recipient is what the key of the letters is made from. Ephemeral and
	// Random are what is otherwise drawn anew for each of them.
	Recipient string    `json:"recipient"`
	Public    string    `json:"public"`
	Ephemeral string    `json:"ephemeral"`
	Random    string    `json:"random"`
	Letters   []letter2 `json:"letters"`
	// Wrong are changes to the first letter, after which it stays closed.
	Wrong []wrongLetter `json:"wrong"`
	// Keys are changes to the public key, after which nobody locks to it.
	Keys []wrongKey `json:"wrong_keys"`
	KEM  struct {
		// Sums are of what ML-KEM-1024 gives alone, after each hundred of a
		// thousand keys (kemCase), and Edges of the keys with the largest and
		// smallest numbers there are (kemEdges).
		Sums  []string `json:"sums"`
		Edges string   `json:"edges"`
	} `json:"kem"`
}

const vector2 = "quilzo letter vector 2 "

func sum256(s string) []byte { b := sha256.Sum256([]byte(s)); return b[:] }
func sum384(s string) []byte { b := sha512.Sum384([]byte(s)); return b[:] }

// sender2 locks as the three papers say it (RFC 9180, FIPS 203 and the draft
// for MLKEM1024-P384), written here a second time, with all that is otherwise
// drawn anew given to it. Only ML-KEM itself is Go's.
func sender2(t testing.TB, ephemeral, random, to []byte, info string) (enc []byte, seal func(aad string, plain []byte) []byte) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, err := ecdh.P384().NewPrivateKey(ephemeral)
	must(err)
	point, err := ecdh.P384().NewPublicKey(to[1568:])
	must(err)
	old, err := e.ECDH(point)
	must(err)
	pq, err := mlkem.NewEncapsulationKey1024(to[:1568])
	must(err)
	shared, sent, err := mlkemtest.Encapsulate1024(pq, random)
	must(err)
	enc = append(sent, e.PublicKey().Bytes()...)
	both := sha3.Sum256(bytes.Join([][]byte{shared, old, e.PublicKey().Bytes(), to[1568:], []byte("MLKEM1024-P384")}, nil))

	const suite = "HPKE-v1HPKE\x00\x51\x00\x02\x00\x02"
	extract := func(salt []byte, label, text string) []byte {
		b, err := hkdf.Extract(sha512.New384, []byte(suite+label+text), salt)
		must(err)
		return b
	}
	expand := func(key []byte, label, info string, n int) []byte {
		b, err := hkdf.Expand(sha512.New384, key, string(binary.BigEndian.AppendUint16(nil, uint16(n)))+suite+label+info, n)
		must(err)
		return b
	}
	about := "\x00" + string(extract(nil, "psk_id_hash", "")) + string(extract(nil, "info_hash", info))
	secret := extract(both[:], "secret", "")
	block, err := aes.NewCipher(expand(secret, "key", about, 32))
	must(err)
	with, err := cipher.NewGCM(block)
	must(err)
	iv := expand(secret, "base_nonce", about, 12)
	return enc, func(aad string, plain []byte) []byte { return with.Seal(nil, iv, plain, []byte(aad)) }
}

// lockedBy is one letter of the file, locked here.
func (v *letters2) lockedBy(t testing.TB, l letter2) []byte {
	t.Helper()
	pub, err := base64.StdEncoding.DecodeString(v.Public)
	if err != nil {
		t.Fatal(err)
	}
	enc, seal := sender2(t, fromHex(t, v.Ephemeral), fromHex(t, v.Random), pub, fmt.Sprintf("quilzo letter 2\n%s\n%d", v.App, l.Key))
	plain, full := l.plain(), 1024
	for full < 4+len(plain) {
		full *= 2
	}
	filled := make([]byte, full)
	binary.BigEndian.PutUint32(filled, uint32(len(plain)))
	copy(filled[4:], plain)
	return append(append(binary.BigEndian.AppendUint32([]byte{2}, l.Key), enc...), seal(strings.Join(l.Words, "\n"), filled)...)
}

// kemCase is what ML-KEM-1024 gives for the key and the random bytes of a
// number.
func kemCase(t testing.TB, i int) []byte {
	t.Helper()
	seed := sha512.Sum512([]byte("quilzo kem " + strconv.Itoa(i)))
	key, err := mlkem.NewDecapsulationKey1024(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	shared, sent, err := mlkemtest.Encapsulate1024(key.EncapsulationKey(), sum256("quilzo kem random "+strconv.Itoa(i)))
	if err != nil {
		t.Fatal(err)
	}
	return append(shared, sent...)
}

// kemEdges is what it gives for keys that are one number over and over, with
// random bytes that are all nothing, all ones, or any.
func kemEdges(t testing.TB) string {
	t.Helper()
	h := sha256.New()
	for _, n := range []int{0, 1, 1664, 1665, 3328} {
		three := []byte{byte(n), byte(n>>8 | n<<4), byte(n >> 4)}
		pub := append(bytes.Repeat(three, 512), sum256("quilzo kem edge "+strconv.Itoa(n))...)
		key, err := mlkem.NewEncapsulationKey1024(pub)
		if err != nil {
			t.Fatal(err)
		}
		for _, random := range [][]byte{make([]byte, 32), bytes.Repeat([]byte{255}, 32), sum256("quilzo kem edge")} {
			shared, sent, err := mlkemtest.Encapsulate1024(key, random)
			if err != nil {
				t.Fatal(err)
			}
			h.Write(shared)
			h.Write(sent)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func kemSums(t testing.TB) (out []string) {
	t.Helper()
	h := sha256.New()
	for i := range 1000 {
		h.Write(kemCase(t, i))
		if i%100 == 99 {
			out = append(out, hex.EncodeToString(h.Sum(nil)))
		}
	}
	return out
}

func readJSON[T any](t testing.TB, file string) *T {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	v := new(T)
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func writeJSON(t testing.TB, file string, v any) {
	t.Helper()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(v); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// signs2 is one signed question, and every kind that is not.
type signs2 struct {
	App    string      `json:"app"`
	At     string      `json:"time"`
	Body   string      `json:"body"`
	Key    SignKey     `json:"key"`
	Public string      `json:"public"`
	Sign   string      `json:"sign"`
	Wrong  []wrongSign `json:"wrong"`
}

// wrongSign is a change to the signature, or to what was signed, or to the key
// it is held against.
type wrongSign struct {
	Name string `json:"name"`
	change
	App    string `json:"app,omitempty"`
	Time   string `json:"time,omitempty"`
	Body   string `json:"body,omitempty"`
	Public string `json:"public,omitempty"`
	// Text takes the place of the signature as it is sent.
	Text *string `json:"text,omitempty"`
}

// TestWriteTheVectors makes both files anew, when it is asked to.
func TestWriteTheVectors(t *testing.T) {
	if os.Getenv("QZ_WRITE") == "" {
		t.Skip("QZ_WRITE=1 makes the files of testdata anew")
	}
	writeLetters2(t)
	writeSigns2(t)
}

func writeLetters2(t *testing.T) {
	v := letters2{App: testApp, Recipient: hex.EncodeToString(sum256(vector2 + "recipient")),
		Ephemeral: hex.EncodeToString(sum384(vector2 + "ephemeral")), Random: hex.EncodeToString(sum256(vector2 + "random"))}
	k := &Keys2{App: v.App, Letters: []LetterKey{{N: 7, Private: fromHex(t, v.Recipient)}}}
	_, pub, err := k.Public()
	if err != nil {
		t.Fatal(err)
	}
	v.Public = base64.StdEncoding.EncodeToString(pub)
	form := []string{"form", "contact", "5f0c1b2a3d4e5f60", "ffeeddccbbaa99887766554433221100", ""}
	book := []string{"book", "cut", "1798859700", "0f1e2d3c4b5a69788796a5b4c3d2e1f0", CodeHash("code-of-the-vector")}
	own := []string{"own", "cut", "1798859700", "00112233445566778899aabbccddeeff", ""}
	v.Letters = []letter2{
		{Name: "form", Key: 7, Words: form, Text: `{"values":{"name":"Maya","message":"Do you bake on Sunday?"},"page":"/contact","trap":"","took":8123}`, Times: 1},
		{Name: "book", Key: 7, Words: book, Text: `{"name":"Maya","email":"maya@example.com","phone":"","note":"","page":"/book","code":"code-of-the-vector","trap":"","took":9001}`, Times: 1},
		{Name: "own", Key: 4294967295, Words: own, Text: `{"name":"माया 😀"}`, Times: 1},
		{Name: "empty", Key: 7, Words: form, Times: 1},
		{Name: "the longest of the shortest", Key: 7, Words: form, Text: "x", Times: 1020},
		{Name: "one more", Key: 7, Words: form, Text: "x", Times: 1021},
		{Name: "half the longest, and one more", Key: 7, Words: form, Text: "x", Times: 32765},
		{Name: "the longest", Key: 7, Words: form, Text: "x", Times: 65532},
	}
	for i := range v.Letters {
		l := &v.Letters[i]
		sealed := v.lockedBy(t, *l)
		sum := sha256.Sum256(sealed)
		l.Len, l.Sum = len(sealed), hex.EncodeToString(sum[:])
		if len(sealed) < 4096 {
			l.Sealed = base64.StdEncoding.EncodeToString(sealed)
		}
	}
	first := v.lockedBy(t, v.Letters[0])
	// The same point upside down: what comes out of it is the same number.
	const pointAt = 5 + 1568
	y := new(big.Int).SetBytes(first[pointAt+49 : pointAt+97])
	y.Sub(elliptic.P384().Params().P, y)
	line := func(n int) *int { return &n }
	v.Wrong = []wrongLetter{
		{Name: "version 1", change: change{Xor: 3}},
		{Name: "version 0", change: change{Xor: 2}},
		{Name: "version 3", change: change{Xor: 1}},
		{Name: "the number of another key", change: change{At: 4, Xor: 1}},
		{Name: "the first byte of ML-KEM's half", change: change{At: 5, Xor: 1}},
		{Name: "the last byte of ML-KEM's half", change: change{At: pointAt - 1, Xor: 128}},
		{Name: "nothing for ML-KEM", change: change{At: 5, Set: strings.Repeat("00", 1568)}},
		{Name: "a point that is not on the curve", change: change{At: pointAt + 96, Xor: 1}},
		{Name: "another kind of point", change: change{At: pointAt, Xor: 1}},
		{Name: "the point upside down", change: change{At: pointAt + 49, Set: hex.EncodeToString(y.FillBytes(make([]byte, 48)))}},
		{Name: "nothing for P-384", change: change{At: pointAt, Set: strings.Repeat("00", 97)}},
		{Name: "the first locked byte", change: change{At: pointAt + 97, Xor: 1}},
		{Name: "the last byte", change: change{At: len(first) - 1, Xor: 1}},
		{Name: "a byte less", change: change{Cut: 1}},
		{Name: "a byte more", change: change{More: 1}},
		{Name: "a size more", change: change{More: 1024}},
		{Name: "only its head", change: change{Cut: len(first) - 5}},
		{Name: "nothing at all", change: change{Cut: len(first)}},
		{Name: "another kind of letter", Line: line(0), Says: "own"},
		{Name: "another form", Line: line(1), Says: "contacts"},
		{Name: "another version of the form", Line: line(2), Says: "5f0c1b2a3d4e5f61"},
		{Name: "another number", Line: line(3), Says: "ffeeddccbbaa99887766554433221101"},
		{Name: "a code it does not have", Line: line(4), Says: "x"},
		{Name: "another web app", App: "0123456789abcdef01234568"},
		{Name: "another key", Recipient: hex.EncodeToString(sum256(vector2 + "somebody else"))},
	}
	v.Keys = []wrongKey{
		{Name: "a first number that is Q", change: change{Set: hex.EncodeToString([]byte{0x01, pub[1]&0xf0 | 0x0d})}},
		{Name: "a last number that is 4095", change: change{At: 1534, Set: hex.EncodeToString([]byte{pub[1534] | 0xf0, 0xff})}},
		{Name: "a point that is not on the curve", change: change{At: 1664, Xor: 1}},
		{Name: "another kind of point", change: change{At: 1568, Xor: 1}},
		{Name: "no point", change: change{At: 1568, Set: strings.Repeat("00", 97)}},
		{Name: "only ML-KEM's half", change: change{Cut: 97}},
		{Name: "a point that is written shorter", change: change{At: 1568, Cut: 48, Set: hex.EncodeToString(
			elliptic.MarshalCompressed(elliptic.P384(), new(big.Int).SetBytes(pub[1569:1617]), new(big.Int).SetBytes(pub[1617:])))}},
		{Name: "a byte less", change: change{Cut: 1}},
		{Name: "a byte more", change: change{More: 1}},
		{Name: "nothing", change: change{Cut: 1665}},
	}
	v.KEM.Sums, v.KEM.Edges = kemSums(t), kemEdges(t)
	writeJSON(t, letters2File, v)
}

func writeSigns2(t *testing.T) {
	key := func(who string) SignKey { return SignKey{P384: sum384(who + " p384"), MLDSA: sum256(who + " mldsa")} }
	v := signs2{App: testApp, At: "1798859700000", Body: "{\"v\":1,\"since\":12}\n", Key: key("quilzo sign vector 2")}
	ask := func(s SignKey, body string) []byte {
		t.Helper()
		sign, err := s.Question(v.App, 1798859700000, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := base64.StdEncoding.DecodeString(sign)
		return b
	}
	right, other := ask(v.Key, v.Body), key("quilzo sign vector 2, somebody else")
	next := ask(v.Key, "{\"v\":1,\"since\":13}\n") // another question of this computer
	v.Public, v.Sign = base64.StdEncoding.EncodeToString(v.Key.Public()), base64.StdEncoding.EncodeToString(right)
	theirs := ask(other, v.Body)
	// The right key, without saying what the signature is for.
	_, pq, err := v.Key.halves()
	if err != nil {
		t.Fatal(err)
	}
	words := signed(v.App, v.At, []byte(v.Body))
	bare, err := pq.Sign(nil, words, &mldsa.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// And the right key of P-384, over a shorter sum.
	old, _, _ := v.Key.halves()
	short := sha256.Sum256(words)
	r, s, err := ecdsa.Sign(rand.Reader, old, short[:])
	if err != nil {
		t.Fatal(err)
	}
	weak := append(r.FillBytes(make([]byte, 48)), s.FillBytes(make([]byte, 48))...)
	text := func(s string) *string { return &s }
	mixed := func(a, b []byte) string { return base64.StdEncoding.EncodeToString(append(bytes.Clone(a), b...)) }
	v.Wrong = []wrongSign{
		{Name: "r", change: change{At: 0, Xor: 1}},
		{Name: "s", change: change{At: 95, Xor: 1}},
		{Name: "the first byte of ML-DSA's", change: change{At: 96, Xor: 1}},
		{Name: "the last byte", change: change{At: signLen - 1, Xor: 1}},
		{Name: "only ML-DSA's is right", change: change{Set: hex.EncodeToString(theirs[:96])}},
		{Name: "only P-384's is right", change: change{At: 96, Set: hex.EncodeToString(theirs[96:])}},
		{Name: "P-384's is of another question", change: change{Set: hex.EncodeToString(next[:96])}},
		{Name: "ML-DSA's is of another question", change: change{At: 96, Set: hex.EncodeToString(next[96:])}},
		{Name: "nothing for P-384", change: change{Set: strings.Repeat("00", 96)}},
		{Name: "nothing for ML-DSA", change: change{At: 96, Set: strings.Repeat("00", 4627)}},
		{Name: "ML-DSA's for no purpose", change: change{At: 96, Set: hex.EncodeToString(bare)}},
		{Name: "P-384's over a shorter sum", change: change{Set: hex.EncodeToString(weak)}},
		{Name: "only the one of P-384", change: change{Cut: 4627}},
		{Name: "a byte less", change: change{Cut: 1}},
		{Name: "a byte more", change: change{More: 1}},
		{Name: "the halves the other way round", Text: text(mixed(right[96:], right[:96]))},
		{Name: "both of them twice", Text: text(mixed(right, right))},
		{Name: "only P-384's, and that often enough", Text: text(mixed(bytes.Repeat(right[:96], 49), right[:19]))},
		{Name: "none", Text: text("")},
		{Name: "one that is no base64", Text: text("%%%%")},
		{Name: "another web app", App: "0123456789abcdef01234568"},
		{Name: "another time", Time: "1798859700001"},
		{Name: "another question", Body: "{\"v\":1,\"since\":13}\n"},
		{Name: "another computer", Public: base64.StdEncoding.EncodeToString(other.Public())},
		{Name: "a letterbox that knows half a key", Public: base64.StdEncoding.EncodeToString(v.Key.Public()[:97])},
		{Name: "a letterbox that knows none", Public: "AA=="},
	}
	writeJSON(t, signs2File, v)
}
