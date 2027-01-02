// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// person is a Locker that opens only what the same person locked.
type person string

func (p person) pad(b []byte) []byte {
	out := bytes.Clone(b)
	for i := range out {
		out[i] ^= sha256.Sum256([]byte(p))[i%32]
	}
	return out
}

func (p person) Seal(plain []byte) ([]byte, error) {
	sum := sha256.Sum256(append([]byte(p), plain...))
	return append(sum[:], p.pad(plain)...), nil
}

func (p person) Open(sealed []byte) ([]byte, error) {
	if len(sealed) < 32 {
		return nil, errors.New("not a sealed thing")
	}
	plain := p.pad(sealed[32:])
	if sum := sha256.Sum256(append([]byte(p), plain...)); !bytes.Equal(sum[:], sealed[:32]) {
		return nil, errors.New("somebody else's")
	}
	return plain, nil
}

// same compares keys by what is kept of them.
func same(t *testing.T, a, b *Keys) bool {
	t.Helper()
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// noRoom is one that cannot lock.
type noRoom struct{ person }

func (noRoom) Seal([]byte) ([]byte, error) { return nil, errors.New("the keeper is broken") }

func TestKeysAreKeptSealedAndOneFileForEachApp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new folder")
	const other = "ffffffffffffffffffffffff"
	a, err := NewKeys(testApp)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewKeys(other)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a.Sign.P384, b.Sign.P384) || bytes.Equal(a.Sign.MLDSA, b.Sign.MLDSA) || bytes.Equal(a.Letters[0].Private, b.Letters[0].Private) {
		t.Error("two web apps have the same keys")
	}
	if _, err := LoadKeys(KeysFile(dir, testApp), person("me")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("keys nobody made: %v", err)
	}
	for _, k := range []*Keys{a, b} {
		if err := k.Save(KeysFile(dir, k.App), person("me")); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []*Keys{a, b} {
		file := KeysFile(dir, k.App)
		got, err := LoadKeys(file, person("me"))
		if err != nil || !same(t, got, k) {
			t.Errorf("the keys came back otherwise: %v", err)
		}
		if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("others can read the file: %v, %v", info.Mode(), err)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range [][]byte{k.Sign.P384, k.Sign.MLDSA, k.Letters[0].Private} {
			if bytes.Contains(raw, secret) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(secret))) {
				t.Error("a key is in the file as it is")
			}
		}
	}
	if _, err := NewKeys("../../somewhere"); err == nil {
		t.Error("anything is the mark of a web app")
	}
}

// Whatever a power cut, a full disk or a mistake does, the keys that were kept
// are still there: what was locked to them opens with nothing else.
func TestKeysAreNotLost(t *testing.T) {
	dir := t.TempDir()
	file := KeysFile(dir, testApp)
	old := testKeys(t)
	if err := old.Save(file, person("me")); err != nil {
		t.Fatal(err)
	}
	still := func(what string, want *Keys) {
		t.Helper()
		if got, err := LoadKeys(file, person("me")); err != nil || !same(t, got, want) {
			t.Errorf("%s: the keys are not the ones that were kept: %v", what, err)
		}
	}
	newer := &Keys{V: old.V, App: old.App, Letters: old.Letters, Sign: old.Sign}
	if err := newer.Renew(time.Now(), false); err != nil {
		t.Fatal(err)
	}
	if err := newer.Save(file, noRoom{}); err == nil {
		t.Error("what was not kept was said to be")
	}
	still("a keeper that is broken", old)

	// Half a file beside it, as a power cut leaves one, is nothing.
	if err := os.WriteFile(file+".tmp", []byte("quilzo-letterbox 2\nhalf of"), 0o600); err != nil {
		t.Fatal(err)
	}
	still("a power cut", old)

	another, err := NewKeys("ffffffffffffffffffffffff")
	if err != nil {
		t.Fatal(err)
	}
	if err := another.Save(file, person("me")); err == nil {
		t.Error("the keys of another web app were written over these")
	}
	still("another web app", old)

	if err := newer.Save(file, person("me")); err != nil {
		t.Fatal(err)
	}
	still("a new key", newer)
	if err := old.Save(file, person("me")); err == nil {
		t.Error("the newest key was written over with what was before it")
	}
	still("an old copy", newer)

	if err := (&Keys{V: 2, App: testApp}).Save(file, person("me")); err == nil {
		t.Error("no keys at all were kept")
	}
	still("no keys", newer)
}

func TestAFileOfKeysThatIsNotWholeSaysSo(t *testing.T) {
	dir := t.TempDir()
	file := KeysFile(dir, testApp)
	k := testKeys(t)
	if err := k.Save(file, person("me")); err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	read := func(b []byte, who person) error {
		t.Helper()
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadKeys(file, who)
		if (got == nil) == (err == nil) {
			t.Errorf("keys and a fault, or neither: %v", err)
		}
		return err
	}
	if err := read(whole, "me"); err != nil {
		t.Fatal(err)
	}
	said := map[string]bool{}
	for _, c := range []struct {
		b   []byte
		who person
	}{{whole, "somebody else"}, {[]byte("quilzo-letterbox 3\nsealed in another way"), "me"},
		{[]byte("quilzo-letterbox 1\nsealed in yet another"), "me"}, {nil, "me"}} {
		err := read(c.b, c.who)
		if err == nil {
			t.Fatal("it was read")
		}
		said[err.Error()] = true
	}
	// Two of them are keys of another version.
	if len(said) != 3 {
		t.Errorf("three faults are told apart by %d texts", len(said))
	}
	for i := 0; i < len(whole); i += 7 {
		if read(whole[:i], "me") == nil {
			t.Errorf("%d bytes of %d were taken for keys", i, len(whole))
		}
		changed := bytes.Clone(whole)
		changed[i] ^= 1
		if read(changed, "me") == nil {
			t.Errorf("a file that was changed at %d was taken for keys", i)
		}
	}
	// Sealed rightly, and not what it has to be.
	for name, change := range map[string]func(*Keys){
		"no letters":          func(k *Keys) { k.Letters = nil },
		"a number that falls": func(k *Keys) { k.Letters = append(k.Letters, k.Letters[0]); k.Letters[0].N = 9 },
		"no number":           func(k *Keys) { k.Letters = []LetterKey{{Private: k.Letters[0].Private}} },
		"half a key":          func(k *Keys) { k.Letters = []LetterKey{{N: 1, Private: k.Letters[0].Private[:16]}} },
		"no key to sign":      func(k *Keys) { k.Sign = SignKey{} },
		"half of one":         func(k *Keys) { k.Sign.MLDSA = nil },
		"the other half":      func(k *Keys) { k.Sign.P384 = nil },
		"of before":           func(k *Keys) { k.V = 1 },
		"of no version":       func(k *Keys) { k.V = 0 },
		"another mark":        func(k *Keys) { k.App = "me" },
	} {
		bad := testKeys(t)
		change(bad)
		plain, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		sealed, _ := person("me").Seal(plain)
		if read(append([]byte(fileHead), sealed...), "me") == nil {
			t.Errorf("%s: taken for keys", name)
		}
		if bad.Save(filepath.Join(dir, "x"), person("me")) == nil {
			t.Errorf("%s: kept", name)
		}
	}
	big := append([]byte(fileHead), make([]byte, fileMost)...)
	if read(big, "me") == nil {
		t.Error("a file of any size was read")
	}
}

func TestANewKeyKeepsTheOldOnesUntilToldOtherwise(t *testing.T) {
	k, err := NewKeys(testApp)
	if err != nil {
		t.Fatal(err)
	}
	about := letters()[0]
	var sealed [][]byte
	sign := k.Sign.Public()
	for i := range 3 {
		b, err := Seal(k, about, []byte("hello"))
		if err != nil {
			t.Fatal(err)
		}
		sealed = append(sealed, b)
		if n, _, err := k.Public(); err != nil || n != uint32(i+1) {
			t.Errorf("key %d is in use, not %d: %v", n, i+1, err)
		}
		if err := k.Renew(time.Now(), i == 1); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(k.Sign.Public(), sign) != (i < 1) {
			t.Errorf("after renewal %d the key to sign with is the same: %v", i, i >= 1)
		}
	}
	opens := func() (out []int) {
		for i, b := range sealed {
			if _, err := Open(k, about, b); err == nil {
				out = append(out, i+1)
			}
		}
		return out
	}
	if got := opens(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("letters to the old keys: %v open", got)
	}
	k.Forget(3)
	if got := opens(); !reflect.DeepEqual(got, []int{3}) {
		t.Errorf("without the first two keys %v open", got)
	}
	k.Forget(1000)
	if n, _, err := k.Public(); err != nil || n != 4 {
		t.Errorf("the key in use was forgotten: %d, %v", n, err)
	}
	if err := k.Renew(time.Now(), false); err != nil || k.Letters[len(k.Letters)-1].N != 5 {
		t.Errorf("a number was given twice: %v, %v", k.Letters[len(k.Letters)-1].N, err)
	}
	none := &Keys{}
	none.Forget(3)
	if _, _, err := none.Public(); err == nil {
		t.Error("there is a key where there is none")
	}
}

// A copy opens on a new computer everything that was ever locked, and the old
// computer stops being the one that is listened to.
func TestTheKeyToSignWithIsInNoCopy(t *testing.T) {
	k := testKeys(t)
	about := letters()[0]
	sealed, err := Seal(k, about, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := k.ForBackup()
	if err != nil {
		t.Fatal(err)
	}
	for _, half := range [][]byte{k.Sign.P384, k.Sign.MLDSA} {
		if bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(half)[:40])) {
			t.Error("the key to sign with is in the copy")
		}
	}
	again, err := FromBackup(b)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := Open(again, about, sealed); err != nil || string(plain) != "hello" {
		t.Errorf("a letter does not open with the copy: %v", err)
	}
	if again.App != k.App || bytes.Equal(again.Sign.Public(), k.Sign.Public()) || !again.whole() {
		t.Error("the keys from the copy are not whole, or sign as the old computer")
	}
	for _, bad := range []string{"", "{}", "null", "[]", `{"v":2,"app":"` + testApp + `","letters":[]}`,
		`{"v":2,"app":"` + testApp + `","letters":[{"n":1,"private":"AA=="}]}`, strings.Replace(string(b), `"v":2`, `"v":1`, 1), strings.Replace(string(b), `"v":2,`, ``, 1)} {
		if _, err := FromBackup([]byte(bad)); err == nil {
			t.Errorf("%s was taken for a copy", bad)
		}
	}
	if _, err := (&Keys{V: 2, App: testApp}).ForBackup(); err == nil {
		t.Error("a copy was made of no keys")
	}
}

func TestPrintingKeysShowsNoneOfThem(t *testing.T) {
	k := testKeys(t)
	var out bytes.Buffer
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
		fmt.Fprintf(&out, verb+verb+verb+verb, k, *k, k.Letters, k.Letters[0])
		fmt.Fprintf(&out, verb+verb, k.Sign, &k.Sign)
	}
	log := slog.New(slog.NewJSONHandler(&out, nil))
	log.Info("x", "keys", k, "one", k.Letters[0], "sign", k.Sign)
	log = slog.New(slog.NewTextHandler(&out, nil))
	log.Info("x", "keys", *k, "one", k.Letters[0], "sign", k.Sign)
	for _, secret := range [][]byte{k.Sign.P384, k.Sign.MLDSA, k.Letters[0].Private} {
		for _, form := range []string{fmt.Sprintf("%x", secret[:8]), fmt.Sprintf("%X", secret[:8]), fmt.Sprint(secret[:8])[1:20], base64.StdEncoding.EncodeToString(secret)[:10]} {
			if strings.Contains(out.String(), form) {
				t.Errorf("a key was printed: %s", form)
			}
		}
	}
}

// Two computers with a copy of the same web app both make a new lock, and both
// call it number 2. What is locked with either opens where both keys are.
func TestTwoKeysWithOneNumber(t *testing.T) {
	here, err := NewKeys(testApp)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := here.ForBackup()
	if err != nil {
		t.Fatal(err)
	}
	there, err := FromBackup(copied)
	if err != nil {
		t.Fatal(err)
	}
	a := About{Kind: KindForm, Name: "contact", Ver: "1", ID: strings.Repeat("a", 32)}
	lock := func(k *Keys, words string) []byte {
		t.Helper()
		sealed, err := Seal(k, a, []byte(words))
		if err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	before := lock(here, "before")
	for _, k := range []*Keys{here, there} {
		if err := k.Renew(time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	mine, theirs := lock(here, "mine"), lock(there, "theirs")
	if _, err := Open(here, a, theirs); !errors.Is(err, ErrLocked) {
		t.Errorf("without its key a letter opens: %v", err)
	}
	_, used, _ := here.Public()
	if !here.Add(there) || here.Add(there) || len(here.Letters) != 3 || !here.whole() {
		t.Errorf("taken in, there are %d keys", len(here.Letters))
	}
	if n, now, _ := here.Public(); n != 2 || !bytes.Equal(now, used) {
		t.Errorf("another key is in use, with number %d", n)
	}
	for words, sealed := range map[string][]byte{"before": before, "mine": mine, "theirs": theirs} {
		if got, err := Open(here, a, sealed); err != nil || string(got) != words {
			t.Errorf("%s: %q, %v", words, got, err)
		}
	}
	// The same after it was written down, and a next one has the next number.
	file, me := filepath.Join(t.TempDir(), "keys"), person("me")
	if err := here.Save(file, me); err != nil {
		t.Fatal(err)
	}
	again, err := LoadKeys(file, me)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open(again, a, theirs); err != nil || string(got) != "theirs" {
		t.Errorf("read again: %q, %v", got, err)
	}
	if err := again.Renew(time.Now(), false); err != nil || again.newest() != 3 {
		t.Errorf("the next has number %d: %v", again.newest(), err)
	}
}
