// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// LetterKey is one key that letters are locked to.
type LetterKey struct {
	N       uint32    `json:"n"`
	Private []byte    `json:"private"`
	Made    time.Time `json:"made"`
}

// Keys are what one web app's letters are opened with, the newest last, and
// what this computer signs its questions to the letterbox with.
type Keys struct {
	// V is which locks they are for. A key for others can be as long as one of
	// these, and would be taken for it.
	V       int         `json:"v"`
	App     string      `json:"app"`
	Letters []LetterKey `json:"letters"`
	Sign    SignKey     `json:"sign"`
	More
}

// More is what the parts of the letterbox need a secret for. None of it opens a
// letter, and each is there only once it was needed.
type More struct {
	// Pay is what the payment company signs its word with, and Push the key
	// that rings are signed with.
	Pay  string `json:"pay,omitempty"`
	Push string `json:"push,omitempty"`
	// Leave is what links for leaving the newsletter are made with.
	Leave []byte `json:"leave,omitempty"`
	// Phones are the owner's own, which may show the next days.
	Phones []Phone `json:"phones,omitempty"`
}

// Phone is a telephone of the owner. What it shows is locked with Secret, which
// it made itself and sent locked.
type Phone struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Secret []byte    `json:"secret"`
	Made   time.Time `json:"made"`
}

const keysAre = 2

const veil = "(the keys of a letterbox are not shown)"

// None of them is shown by whoever prints one.
func (Keys) Format(f fmt.State, _ rune)      { _, _ = io.WriteString(f, veil) }
func (Keys) LogValue() slog.Value            { return slog.StringValue(veil) }
func (LetterKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, veil) }
func (LetterKey) LogValue() slog.Value       { return slog.StringValue(veil) }
func (SignKey) Format(f fmt.State, _ rune)   { _, _ = io.WriteString(f, veil) }
func (SignKey) LogValue() slog.Value         { return slog.StringValue(veil) }
func (More) Format(f fmt.State, _ rune)      { _, _ = io.WriteString(f, veil) }
func (More) LogValue() slog.Value            { return slog.StringValue(veil) }
func (Phone) Format(f fmt.State, _ rune)     { _, _ = io.WriteString(f, veil) }
func (Phone) LogValue() slog.Value           { return slog.StringValue(veil) }

// KeysFile is where the keys of a web app are, in the folder dir: a file of
// its own for each, so that none is in the way of another.
func KeysFile(dir, app string) string { return filepath.Join(dir, "letterbox-"+app+".keys") }

// NewKeys makes the keys of a web app.
func NewKeys(app string) (*Keys, error) {
	if !isApp(app) {
		return nil, errors.New("that is not the mark of a web app")
	}
	k := &Keys{V: keysAre, App: app}
	return k, k.Renew(time.Now(), true)
}

// isApp is the mark a web app has at Cloudflare (cloudput.Tag).
func isApp(app string) bool {
	return len(app) >= 16 && len(app) <= 40 && strings.Trim(app, "0123456789abcdef") == ""
}

// whole says whether they are keys this can use. The numbers never fall, so that
// the last one is the newest. Two have the same one where another computer with
// a copy of this web app made a new lock as well.
func (k *Keys) whole() bool {
	if k.V != keysAre || !isApp(k.App) || len(k.Letters) == 0 || k.Sign.Public() == nil {
		return false
	}
	var last uint32
	for _, l := range k.Letters {
		if l.N == 0 || l.N < last {
			return false
		}
		kem, _, _ := theLock()
		if _, err := kem.NewPrivateKey(l.Private); err != nil {
			return false
		}
		last = l.N
	}
	return true
}

func (k *Keys) newest() uint32 { return k.Letters[len(k.Letters)-1].N }

// Add takes in the keys for letters that only other has, and says whether there
// were any. The one with the highest number is in use after that, and where two
// have it, the one that was here.
func (k *Keys) Add(other *Keys) (more bool) {
	var all []LetterKey
	for _, l := range other.Letters {
		if !slices.ContainsFunc(k.Letters, func(o LetterKey) bool { return o.N == l.N && bytes.Equal(o.Private, l.Private) }) {
			all, more = append(all, l), true
		}
	}
	k.Letters = append(all, k.Letters...)
	slices.SortStableFunc(k.Letters, func(a, b LetterKey) int { return cmp.Compare(a.N, b.N) })
	return more
}

// The file is this line and then the keys, sealed. Nothing else is in it that
// could be read.
const (
	fileIs   = "quilzo-letterbox "
	fileHead = fileIs + "2\n"
	fileMost = 256 << 10
)

// LoadKeys reads them from a file that lock sealed. fs.ErrNotExist is that
// there is none.
func LoadKeys(file string, lock Locker) (*Keys, error) {
	f, err := atomicfile.Open(file)
	if err != nil {
		return nil, notRead(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, fileMost+1))
	if err != nil {
		return nil, notRead(err)
	}
	sealed, ok := bytes.CutPrefix(b, []byte(fileHead))
	switch {
	case !ok && bytes.HasPrefix(b, []byte(fileIs)):
		return nil, errors.New("the key for what people send was kept by another version of Quilzo. Get the newest Quilzo. " +
			"If you have it, take your web app down and put it online once more")
	case !ok, len(b) > fileMost:
		return nil, errDamaged
	}
	plain, err := lock.Open(sealed)
	if err != nil {
		return nil, &plainly{"the key for what people send was kept on another computer, or by somebody else on this one. " +
			"Open a copy of your web app that has a password: the key is in it", err}
	}
	defer clear(plain)
	k := &Keys{}
	// What is wrong with it is not said: that could be a piece of it.
	if json.Unmarshal(plain, k) != nil || !k.whole() {
		return nil, errDamaged
	}
	return k, nil
}

var errDamaged = errors.New("the file with the key for what people send is damaged. " +
	"Open a copy of your web app that has a password: the key is in it")

func notRead(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return &plainly{"the key for what people send could not be read just now. Try again", err}
}

// Save writes them, sealed. A power cut leaves the file as it was or as it is
// to be.
//
// What is locked to a key that is lost stays locked for ever. So they are not
// written over keys of another web app, nor over a newer key than they have.
func (k *Keys) Save(file string, lock Locker) error {
	if !k.whole() {
		return errors.New("these are not whole keys, so they are not kept")
	}
	if was, err := LoadKeys(file, lock); err == nil && (was.App != k.App || was.newest() > k.newest()) {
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
		err = atomicfile.Write(file, append([]byte(fileHead), sealed...), 0o600)
	}
	if err != nil {
		return &plainly{"this computer could not keep the key for what people send. Look whether its disk is full, and try again", err}
	}
	return nil
}

// Public is the key in use, as a browser is given it: 1,665 bytes.
func (k *Keys) Public() (n uint32, pub []byte, err error) {
	if len(k.Letters) == 0 {
		return 0, nil, errors.New("there is no key to lock with")
	}
	last := k.Letters[len(k.Letters)-1]
	kem, _, _ := theLock()
	key, err := kem.NewPrivateKey(last.Private)
	if err != nil {
		return 0, nil, err
	}
	return last.N, key.PublicKey().Bytes(), nil
}

// Renew makes a new key for letters, and with signToo a new one to sign with.
// The secrets of the parts go then as well, for whoever has the old key may have
// those; each part makes its own anew. Only the links for leaving the
// newsletter stay as they are in the letters that were sent.
//
// The old ones stay: a page that somebody has open still locks to one, and so
// does an earlier version of the web app that is gone back to. They go with
// Forget.
func (k *Keys) Renew(now time.Time, signToo bool) error {
	kem, _, _ := theLock()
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
		k.Pay, k.Push, k.Phones = "", "", nil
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
// letterbox was told that it takes none of them (Offer.Key), for a page that
// somebody left open for weeks still sends, and all that waited there was
// fetched since. The one in use always stays.
func (k *Keys) Forget(before uint32) {
	if len(k.Letters) > 0 {
		before = min(before, k.newest())
	}
	k.Letters = slices.DeleteFunc(k.Letters, func(l LetterKey) bool { return l.N < before })
}

// inBackup is what of them goes into a copy.
type inBackup struct {
	V       int         `json:"v"`
	App     string      `json:"app"`
	Letters []LetterKey `json:"letters"`
	More
}

// ForBackup is what goes into an encrypted copy: all but the key to sign with,
// which belongs to one computer.
func (k *Keys) ForBackup() ([]byte, error) {
	if !k.whole() {
		return nil, errors.New("these are not whole keys, so they go into no copy")
	}
	return json.Marshal(inBackup{k.V, k.App, k.Letters, k.More})
}

// FromBackup reads that, with a new key to sign with.
func FromBackup(b []byte) (*Keys, error) {
	var in inBackup
	if len(b) > fileMost || json.Unmarshal(b, &in) != nil {
		return nil, errNoKeysInCopy
	}
	sign, err := newSignKey()
	if err != nil {
		return nil, err
	}
	k := &Keys{V: in.V, App: in.App, Letters: in.Letters, Sign: sign, More: in.More}
	if !k.whole() {
		return nil, errNoKeysInCopy
	}
	return k, nil
}

var errNoKeysInCopy = errors.New("the key for what people send could not be read from this copy")

// plainly is an error as a person reads it, with what was behind it for
// errors.Is and errors.As.
type plainly struct {
	text   string
	behind error
}

func (p *plainly) Error() string { return p.text }
func (p *plainly) Unwrap() error { return p.behind }
