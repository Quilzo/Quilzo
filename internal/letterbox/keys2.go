// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Keys2 are what one web app's letters are opened with, the newest last, and
// what this computer signs its questions to the letterbox with.
type Keys2 struct {
	// V is which locks they are for. A key of version 1 is as long as one of
	// this, and would be taken for it.
	V       int         `json:"v"`
	App     string      `json:"app"`
	Letters []LetterKey `json:"letters"`
	Sign    SignKey     `json:"sign"`
}

const keysAre = 2

// None of them is shown by whoever prints one.
func (Keys2) Format(f fmt.State, _ rune)   { _, _ = io.WriteString(f, veil) }
func (Keys2) LogValue() slog.Value         { return slog.StringValue(veil) }
func (SignKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, veil) }
func (SignKey) LogValue() slog.Value       { return slog.StringValue(veil) }

// NewKeys2 makes the keys of a web app.
func NewKeys2(app string) (*Keys2, error) {
	if !isApp(app) {
		return nil, errors.New("that is not the mark of a web app")
	}
	k := &Keys2{V: keysAre, App: app}
	return k, k.Renew(time.Now(), true)
}

// whole says whether they are keys this can use. The numbers rise, so that
// none was ever given to two.
func (k *Keys2) whole() bool {
	if k.V != keysAre || !isApp(k.App) || len(k.Letters) == 0 || k.Sign.Public() == nil {
		return false
	}
	var last uint32
	for _, l := range k.Letters {
		if l.N <= last {
			return false
		}
		kem, _, _ := theLock2()
		if _, err := kem.NewPrivateKey(l.Private); err != nil {
			return false
		}
		last = l.N
	}
	return true
}

func (k *Keys2) newest() uint32 { return k.Letters[len(k.Letters)-1].N }

func (k *Keys2) letterKey(n uint32) []byte {
	for _, l := range k.Letters {
		if l.N == n {
			return l.Private
		}
	}
	return nil
}

// The file is this line and then the keys, sealed.
const (
	fileHead2 = fileIs + "2\n"
	fileHead1 = fileIs + "1\n"
)

// LoadKeys2 reads them from a file that lock sealed. fs.ErrNotExist is that
// there is none.
func LoadKeys2(file string, lock Locker) (*Keys2, error) {
	f, err := atomicfile.Open(file)
	if err != nil {
		return nil, notRead(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, fileMost+1))
	if err != nil {
		return nil, notRead(err)
	}
	sealed, ok := bytes.CutPrefix(b, []byte(fileHead2))
	switch {
	case !ok && bytes.HasPrefix(b, []byte(fileHead1)):
		return nil, errors.New("the key for what people send is from a trial, before Quilzo had its lock of today. " +
			"Take your web app down and put it online once more")
	case !ok && bytes.HasPrefix(b, []byte(fileIs)):
		return nil, errors.New("the key for what people send was kept by a newer Quilzo than this one. Get the newest Quilzo")
	case !ok, len(b) > fileMost:
		return nil, errDamaged
	}
	plain, err := lock.Open(sealed)
	if err != nil {
		return nil, &plainly{"the key for what people send was kept on another computer, or by somebody else on this one. " +
			"Open a copy of your web app that has a password: the key is in it", err}
	}
	defer clear(plain)
	k := &Keys2{}
	// What is wrong with it is not said: that could be a piece of it.
	if json.Unmarshal(plain, k) != nil || !k.whole() {
		return nil, errDamaged
	}
	return k, nil
}

// Save writes them, sealed. A power cut leaves the file as it was or as it is
// to be.
//
// What is locked to a key that is lost stays locked for ever. So they are not
// written over keys of another web app, nor over a newer key than they have.
func (k *Keys2) Save(file string, lock Locker) error {
	if !k.whole() {
		return errors.New("these are not whole keys, so they are not kept")
	}
	if was, err := LoadKeys2(file, lock); err == nil && (was.App != k.App || was.newest() > k.newest()) {
		return errors.New("there are other keys for what people send in that place, and they are left as they are")
	}
	plain, err := json.Marshal(k)
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := lock.Seal(plain)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(file), 0o700)
	}
	if err == nil {
		err = atomicfile.Write(file, append([]byte(fileHead2), sealed...), 0o600)
	}
	if err != nil {
		return &plainly{"this computer could not keep the key for what people send. Look whether its disk is full, and try again", err}
	}
	return nil
}

// Public is the key in use, as a browser is given it: 1,665 bytes.
func (k *Keys2) Public() (n uint32, pub []byte, err error) {
	if len(k.Letters) == 0 {
		return 0, nil, errors.New("there is no key to lock with")
	}
	last := k.Letters[len(k.Letters)-1]
	kem, _, _ := theLock2()
	key, err := kem.NewPrivateKey(last.Private)
	if err != nil {
		return 0, nil, err
	}
	return last.N, key.PublicKey().Bytes(), nil
}

// Renew makes a new key for letters, and with signToo a new one to sign with.
//
// The old ones stay: a page that somebody has open still locks to one, and so
// does an earlier version of the web app that is gone back to. They go with
// Forget.
func (k *Keys2) Renew(now time.Time, signToo bool) error {
	kem, _, _ := theLock2()
	key, err := kem.GenerateKey()
	if err != nil {
		return err
	}
	// Both halves are made from these 32 bytes, and only they are kept.
	private, err := key.Bytes()
	if err != nil {
		return err
	}
	if signToo {
		if k.Sign, err = newSignKey(); err != nil {
			return err
		}
	}
	n := uint32(1)
	if len(k.Letters) > 0 {
		n = k.newest() + 1
	}
	k.Letters = append(k.Letters, LetterKey{N: n, Private: private, Made: now.UTC()})
	return nil
}

// Forget takes the keys before number n away. It is how this is told that
// nothing locked with them can come any more, which is so when all of this
// is: no version of the web app that can be gone back to has one of them, the
// last that had one went offline more than a day ago (a page that was open
// longer has to be opened anew before it can send), and all that waited in
// the letterbox was fetched since. The one in use always stays.
func (k *Keys2) Forget(before uint32) {
	if len(k.Letters) > 0 {
		before = min(before, k.newest())
	}
	k.Letters = slices.DeleteFunc(k.Letters, func(l LetterKey) bool { return l.N < before })
}

// inBackup2 is what of them goes into a copy.
type inBackup2 struct {
	V       int         `json:"v"`
	App     string      `json:"app"`
	Letters []LetterKey `json:"letters"`
}

// ForBackup is what goes into an encrypted copy: all but the key to sign with,
// which belongs to one computer.
func (k *Keys2) ForBackup() ([]byte, error) {
	if !k.whole() {
		return nil, errors.New("these are not whole keys, so they go into no copy")
	}
	return json.Marshal(inBackup2{k.V, k.App, k.Letters})
}

// FromBackup2 reads that, with a new key to sign with.
func FromBackup2(b []byte) (*Keys2, error) {
	var in inBackup2
	if len(b) > fileMost || json.Unmarshal(b, &in) != nil {
		return nil, errNoKeysInCopy
	}
	sign, err := newSignKey()
	if err != nil {
		return nil, err
	}
	k := &Keys2{V: in.V, App: in.App, Letters: in.Letters, Sign: sign}
	if !k.whole() {
		return nil, errNoKeysInCopy
	}
	return k, nil
}
