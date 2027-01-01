// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
)

const testApp = "0123456789abcdef01234567"

func fromHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sender locks as RFC 9180 says it, written here a second time and from the
// text, with the key that is otherwise made anew for each letter given to it.
type sender struct {
	enc, iv []byte
	with    cipher.AEAD
	n       uint64
}

func newSender(t testing.TB, ephemeral, to, info []byte) *sender {
	t.Helper()
	e, err := ecdh.P256().NewPrivateKey(ephemeral)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ecdh.P256().NewPublicKey(to)
	if err != nil {
		t.Fatal(err)
	}
	dh, err := e.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	extract := func(suite string, salt []byte, label string, ikm []byte) []byte {
		b, err := hkdf.Extract(sha256.New, []byte("HPKE-v1"+suite+label+string(ikm)), salt)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	expand := func(suite string, key []byte, label string, info []byte, n int) []byte {
		b, err := hkdf.Expand(sha256.New, key, string(binary.BigEndian.AppendUint16(nil, uint16(n)))+"HPKE-v1"+suite+label+string(info), n)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	const kem, suite = "KEM\x00\x10", "HPKE\x00\x10\x00\x01\x00\x02"
	s := &sender{enc: e.PublicKey().Bytes()}
	shared := expand(kem, extract(kem, nil, "eae_prk", dh), "shared_secret", append(bytes.Clone(s.enc), to...), 32)
	ctx := append([]byte{0}, extract(suite, nil, "psk_id_hash", nil)...)
	ctx = append(ctx, extract(suite, nil, "info_hash", info)...)
	secret := extract(suite, shared, "secret", nil)
	s.iv = expand(suite, secret, "base_nonce", ctx, 12)
	b, err := aes.NewCipher(expand(suite, secret, "key", ctx, 32))
	if err != nil {
		t.Fatal(err)
	}
	if s.with, err = cipher.NewGCM(b); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *sender) seal(aad, plain []byte) []byte {
	iv := bytes.Clone(s.iv)
	for i, b := range binary.BigEndian.AppendUint64(nil, s.n) {
		iv[4+i] ^= b
	}
	s.n++
	return s.with.Seal(nil, iv, plain, aad)
}

// Go's own vector for the one way of locking that is used here (crypto/hpke,
// testdata/rfc9180.json): a thousand letters, whose sum is 8d32….
func TestTheLockIsTheOneOfRFC9180(t *testing.T) {
	info := fromHex(t, "4f6465206f6e2061204772656369616e2055726e")
	to := fromHex(t, "04abc7e49a4c6b3566d77d0304addc6ed0e98512ffccf505e6a8e3eb25c685136f853148544876de76c0f2ef99cdc3a05ccf5ded7860c7c021238f9e2073d2356c")
	kem := hpke.DHKEM(ecdh.P256())
	e, err := kem.DeriveKeyPair(fromHex(t, "a90d3417c3da9cb6c6ae19b4b5dd6cc9529a4cc24efb7ae0ace1f31887a8cd6c"))
	if err != nil {
		t.Fatal(err)
	}
	ephemeral, err := e.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	from := newSender(t, ephemeral, to, info)
	if got := hex.EncodeToString(from.enc); got != "04c06b4f6bebc7bb495cb797ab753f911aff80aefb86fd8b6fcc35525f3ab5f03e0b21bd31a86c6048af3cb2d98e0d3bf01da5cc4c39ff5370d331a4f1f7d5a4e0" {
		t.Fatalf("the key of the letter is %s", got)
	}
	key, err := kem.NewPrivateKey(fromHex(t, "317f915db7bc629c48fe765587897e01e282d3e8445f79f27f65d031a88082b2"))
	if err != nil {
		t.Fatal(err)
	}
	opens, err := hpke.NewRecipient(from.enc, key, hpke.HKDFSHA256(), hpke.AES256GCM(), info)
	if err != nil {
		t.Fatal(err)
	}
	source, sink := sha3.NewSHAKE128(), sha3.NewSHAKE128()
	draw := func() []byte {
		n := make([]byte, 1)
		_, _ = io.ReadFull(source, n)
		b := make([]byte, n[0])
		_, _ = io.ReadFull(source, b)
		return b
	}
	for i := range 1000 {
		aad, plain := draw(), draw()
		ct := from.seal(aad, plain)
		_, _ = sink.Write(ct)
		if got, err := opens.Open(aad, ct); err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("letter %d: %v", i, err)
		}
	}
	sum := make([]byte, 16)
	_, _ = io.ReadFull(sink, sum)
	if got := hex.EncodeToString(sum); got != "8d3263541fc1695b6e88ff3a1208577c" {
		t.Fatalf("a thousand letters come to %s", got)
	}
}

// vectors are letters that a browser's own cryptography locked.
type vectors struct {
	App       string `json:"app"`
	Private   string `json:"recipient_private"`
	Public    string `json:"recipient_public"`
	Ephemeral string `json:"ephemeral_private"`
	Letters   []struct {
		Name   string   `json:"name"`
		Key    uint32   `json:"key"`
		Words  []string `json:"aad"`
		Text   string   `json:"text"`
		Sum    string   `json:"sealed_sha256"`
		Sealed string   `json:"sealed"`
	} `json:"letters"`
}

func theVectors(t testing.TB) (v vectors, k *Keys, about []About, sealed [][]byte) {
	t.Helper()
	b, err := os.ReadFile("testdata/letters.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	k = &Keys{App: v.App}
	for _, l := range v.Letters {
		a := About{Kind: l.Words[0], Name: l.Words[1], ID: l.Words[3], Code: l.Words[4]}
		if a.Kind == KindForm {
			a.Ver = l.Words[2]
		} else if a.Start, err = strconv.ParseInt(l.Words[2], 10, 64); err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(l.Sealed)
		if err != nil {
			t.Fatal(err)
		}
		about, sealed = append(about, a), append(sealed, raw)
		k.Letters = []LetterKey{{N: l.Key, Private: fromHex(t, v.Private)}}
	}
	return v, k, about, sealed
}

func TestOpensWhatABrowserLocked(t *testing.T) {
	v, k, about, sealed := theVectors(t)
	if len(sealed) != 2 {
		t.Fatalf("%d letters, and there are two", len(sealed))
	}
	// As the plan for both ends writes them down.
	sums := []string{"a0caf1d751943a5071f7fbe85c95be5a8fd5230a9997095b855900e136d895b5", "930fa215cb9a74b9572cd7b38839c2249a25c617fc88150314f176d0e9e4be99"}
	tags := []string{"4afb50eb6af5ded8df0df0fa6601c0c7", "77f8542df8255bf7aec3d2d8ff63b358"}
	if n, pub, err := k.Public(); err != nil || n != 7 || hex.EncodeToString(pub) != v.Public {
		t.Errorf("the public key %d is %x: %v", n, pub, err)
	}
	for i, l := range v.Letters {
		sum := sha256.Sum256(sealed[i])
		if got := hex.EncodeToString(sum[:]); len(sealed[i]) != 1110 || got != sums[i] || got != l.Sum || hex.EncodeToString(sealed[i][1094:]) != tags[i] {
			t.Errorf("%s: %d bytes that come to %s", l.Name, len(sealed[i]), got)
		}
		got, err := Open(k, about[i], sealed[i])
		if err != nil || string(got) != l.Text {
			t.Errorf("%s opens as %q: %v", l.Name, got, err)
		}
		// And the other way: locked here by the letter of the RFC, with the
		// same key for it, it is the same to the last byte.
		filled := make([]byte, 1024)
		binary.BigEndian.PutUint32(filled, uint32(len(l.Text)))
		copy(filled[4:], l.Text)
		from := newSender(t, fromHex(t, v.Ephemeral), fromHex(t, v.Public), []byte("quilzo letter 1\n"+v.App+"\n7"))
		mine := append(append([]byte{1, 0, 0, 0, 7}, from.enc...), from.seal([]byte(strings.Join(l.Words, "\n")), filled)...)
		if !bytes.Equal(mine, sealed[i]) {
			t.Errorf("%s is locked in another way here", l.Name)
		}
	}
}

// letters are one of each kind, and what stands beside them.
func letters() []About {
	return []About{
		{Kind: KindForm, Name: "contact", Ver: "5f0c1b2a3d4e5f60", ID: "ffeeddccbbaa99887766554433221100"},
		{Kind: KindBook, Name: "cut", Start: 1798859700, ID: "0f1e2d3c4b5a69788796a5b4c3d2e1f0", Code: CodeHash("the-code")},
		{Kind: KindOwn, Name: "cut", Start: 1798859700, ID: "00112233445566778899aabbccddeeff"},
	}
}

const inside = `{"name":"Maya","code":"the-code"}`

func testKeys(t testing.TB) *Keys {
	t.Helper()
	k, err := NewKeys(testApp)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestAChangedLetterDoesNotOpen(t *testing.T) {
	k := testKeys(t)
	for _, a := range letters() {
		sealed, err := Seal(k, a, []byte(inside))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Open(k, a, sealed); err != nil || string(got) != inside {
			t.Fatalf("%s: %q, %v", a.Kind, got, err)
		}
		// Every word it is tied to.
		changed := map[string]About{}
		for what, change := range map[string]func(*About){
			"name": func(a *About) { a.Name += "x" }, "id": func(a *About) { a.ID = a.ID[1:] + "0" },
			"kind": func(a *About) {
				a.Kind = map[string]string{KindForm: KindOwn, KindBook: KindOwn, KindOwn: KindBook}[a.Kind]
			},
			"none":  func(a *About) { a.Kind = "" },
			"lines": func(a *About) { a.Name += "\n" },
		} {
			b := a
			change(&b)
			changed[what] = b
		}
		if b := a; a.Kind == KindForm {
			b.Ver = "5f0c1b2a3d4e5f61"
			changed["version"] = b
		} else {
			b.Start++
			changed["start"] = b
		}
		if b := a; a.Kind == KindBook {
			b.Code = CodeHash("another")
			changed["code"] = b
		}
		for what, b := range changed {
			if got, err := Open(k, b, sealed); !errors.Is(err, ErrLocked) || got != nil {
				t.Errorf("%s with another %s opens: %q, %v", a.Kind, what, got, err)
			}
		}
		// Another web app's keys, and every byte of the letter.
		other := *k
		other.App = "ffffffffffffffffffffffff"
		if _, err := Open(&other, a, sealed); !errors.Is(err, ErrLocked) {
			t.Errorf("%s opens for another web app: %v", a.Kind, err)
		}
		for i := 0; i < len(sealed); i += 1 + i/8 {
			b := bytes.Clone(sealed)
			b[i] ^= 1
			if _, err := Open(k, a, b); !errors.Is(err, ErrLocked) {
				t.Errorf("%s opens with byte %d changed: %v", a.Kind, i, err)
			}
		}
	}
	// The code is inside and its hash outside, and both are the sender's to
	// write.
	a := letters()[1]
	for _, plain := range []string{`{"code":"another"}`, `{"code":""}`, `{}`, `not JSON`, ``} {
		sealed, err := Seal(k, a, []byte(plain))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Open(k, a, sealed); !errors.Is(err, ErrLocked) {
			t.Errorf("a booking that says %q opens: %v", plain, err)
		}
	}
	// A length that is not true.
	from := newSender(t, k.Letters[0].Private, mustPublic(t, k), boundTo(k.App, 1))
	words, _ := letters()[0].words()
	for _, size := range []uint32{1021, 1 << 31, 1<<32 - 1} {
		from.n = 0
		filled := make([]byte, 1024)
		binary.BigEndian.PutUint32(filled, size)
		if _, err := Open(k, letters()[0], append(append([]byte{1, 0, 0, 0, 1}, from.enc...), from.seal(words, filled)...)); !errors.Is(err, ErrLocked) {
			t.Errorf("one that says it is %d long opens: %v", size, err)
		}
	}
}

func mustPublic(t testing.TB, k *Keys) []byte {
	t.Helper()
	_, pub, err := k.Public()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func TestALetterIsFilledUpToOneOfSevenSizes(t *testing.T) {
	k, a := testKeys(t), letters()[0]
	for plain, want := range map[int]int{0: 1024, 1020: 1024, 1021: 2048, 2044: 2048, 2045: 4096, 16380: 16384, 65532: 65536} {
		sealed, err := Seal(k, a, make([]byte, plain))
		if err != nil || len(sealed) != want+86 {
			t.Errorf("%d bytes are locked as %d: %v", plain, len(sealed), err)
		}
		if got, err := Open(k, a, sealed); err != nil || len(got) != plain {
			t.Errorf("%d bytes come back as %d: %v", plain, len(got), err)
		}
	}
	if _, err := Seal(k, a, make([]byte, 65533)); err == nil {
		t.Error("one that is too long was locked")
	}
	if _, err := Seal(&Keys{App: testApp}, a, nil); err == nil {
		t.Error("locked without a key")
	}
	one, _ := Seal(k, a, []byte("x"))
	two, _ := Seal(k, a, []byte("x"))
	if bytes.Equal(one, two) {
		t.Error("the same letter is locked in the same way twice")
	}
}

// broken changes b in the ways that a line, a disk or somebody who means harm
// does.
func broken(r *rand.Rand, b []byte) []byte {
	b = bytes.Clone(b)
	for range 1 + r.IntN(3) {
		switch r.IntN(6) {
		case 0:
			b = b[:r.IntN(len(b)+1)]
		case 1:
			b = append(b, make([]byte, r.IntN(2000))...)
		case 2:
			if i := r.IntN(len(b) + 1); i < len(b) {
				b = append(b[:i:i], b[i+r.IntN(len(b)-i):]...)
			}
		default:
			for range 1 + r.IntN(8) {
				if len(b) > 0 {
					b[r.IntN(len(b))] = byte(r.Uint32())
				}
			}
		}
	}
	return b
}

// many is how many broken things a test tries: all of them where QZ_MANY is
// set, and otherwise enough to notice.
func many(t testing.TB, all int) int {
	t.Helper()
	if os.Getenv("QZ_MANY") != "" {
		return all
	}
	return all / 20
}

func TestBrokenLettersStayClosed(t *testing.T) {
	_, k, about, sealed := theVectors(t)
	r := rand.New(rand.NewPCG(1, 2))
	for range many(t, 100_000) {
		i := r.IntN(len(sealed))
		b := broken(r, sealed[i])
		if bytes.Equal(b, sealed[i]) {
			continue
		}
		if got, err := Open(k, about[i], b); !errors.Is(err, ErrLocked) || got != nil {
			t.Fatalf("%x opens as %q: %v", b, got, err)
		}
	}
}

// What came from the letterbox is bytes of anybody: opened or refused.
func FuzzOpen(f *testing.F) {
	_, k, about, sealed := theVectors(f)
	for i, b := range sealed {
		f.Add(b, about[i].Kind, about[i].Name, about[i].Ver, about[i].ID, about[i].Code, about[i].Start)
	}
	f.Add([]byte{}, "form", "", "", "", "", int64(0))
	f.Add(make([]byte, 1110), "own", "x", "", "", "", int64(-1))
	f.Fuzz(func(t *testing.T, b []byte, kind, name, ver, id, code string, start int64) {
		a := About{Kind: kind, Name: name, Ver: ver, ID: id, Code: code, Start: start}
		got, err := Open(k, a, b)
		if err != nil && (got != nil || !errors.Is(err, ErrLocked)) {
			t.Fatalf("%v with %q", err, got)
		}
		if err == nil && !bytes.Equal(b, sealed[0]) && !bytes.Equal(b, sealed[1]) {
			t.Fatalf("%x opens, and nobody locked it", b)
		}
	})
}
