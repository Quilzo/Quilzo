// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package checkpoint is the audit log's head in the form transparency logs
// share, so that witnesses who keep no copy of Quilzo can vouch for it.
//
// # Why a shared form
//
// A signed head proves what the log held, to whoever trusts the key. It does
// not prove that everybody was shown the same log: an operator holding the
// key can sign one history for an auditor and another for a court, and each
// head verifies. Witnesses close that. Each keeps the last head it signed for
// a log and signs a new one only when it extends the last, so two histories
// need every witness to lie the same way.
//
// Witnesses exist already, run by people who are not Quilzo, and they speak
// the C2SP specifications: a checkpoint (c2sp.org/tlog-checkpoint) signed as
// a note (c2sp.org/signed-note), cosigned (c2sp.org/tlog-cosignature), sent
// by the witness protocol (c2sp.org/tlog-witness). A format of Quilzo's own
// would have needed witnesses of Quilzo's own. In this form any of theirs can
// cosign a Quilzo log, and a Quilzo witness can cosign theirs.
//
// # One key, three messages
//
// The log signs its checkpoint with the Ed25519 half of the key that signs
// its heads. A key that signs two kinds of message must never sign bytes that
// read as both, and these cannot: a head and a statement each carry a zero
// byte (audit.headMessage, audit.statementMessage), and a note may hold no
// control character but a newline. A witness's cosignature is over
// "cosignature/v1" and a time, which no Quilzo origin begins with.
//
// The origin is "quilzo/audit/" and the head key's id, so anybody holding
// head.pub.json knows the log's name without being told it. A new key is a
// new log, to a witness as to everybody else.
//
// # What is checked here
//
// Formats are read strictly, as the specifications say: a size with a
// leading zero, a root whose base64 is not the canonical one, a name with a
// space or a plus, a note with a control character in it, are refused rather
// than read generously. A witness that read a checkpoint one way and a
// verifier that read it another would be two witnesses to two things.
package checkpoint

import (
	"crypto"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The signature types of c2sp.org/signed-note, as the first byte of what a
// key ID is computed over.
const (
	typeEd25519       = 0x01
	typeCosignEd25519 = 0x04
	typeCosignMLDSA44 = 0x06
)

// OriginPrefix and the head key's id are a Quilzo log's origin.
const OriginPrefix = "quilzo/audit/"

// Origin is the origin of the log whose heads the key with this id signs.
func Origin(keyID string) string { return OriginPrefix + keyID }

// maxText bounds a checkpoint or a note, which is a few hundred bytes when
// it is honest.
const maxText = 1 << 16

// maxSignatures bounds the signature lines a note is read with, as
// golang.org/x/mod/sumdb/note does; the specification asks a verifier to
// take at least sixteen.
const maxSignatures = 100

// Checkpoint is a log's head as c2sp.org/tlog-checkpoint writes it.
type Checkpoint struct {
	Origin string
	Size   int64
	Root   [32]byte
	// Extension is any lines after the root, each ending in a newline.
	// Quilzo writes none; a checkpoint from another log may carry some, and
	// a witness signs them with Ed25519 and refuses them with ML-DSA, as
	// the specification says.
	Extension string
}

// Text is the checkpoint's body: what a log signs.
func (c Checkpoint) Text() string {
	return c.Origin + "\n" + strconv.FormatInt(c.Size, 10) + "\n" +
		base64.StdEncoding.EncodeToString(c.Root[:]) + "\n" + c.Extension
}

// ValidName says whether s may name a key, or be an origin: not empty, at
// most 255 bytes of UTF-8, with no space, plus sign or control character.
func ValidName(s string) bool {
	if s == "" || len(s) > 255 || !utf8.ValidString(s) || strings.Contains(s, "+") {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// Parse reads a checkpoint's body.
func Parse(text string) (Checkpoint, error) {
	if len(text) > maxText || !strings.HasSuffix(text, "\n") || strings.Count(text, "\n") < 3 {
		return Checkpoint{}, errors.New("not a checkpoint: it needs an origin, a size and a root, each on a line")
	}
	lines := strings.SplitN(text, "\n", 4)
	c := Checkpoint{Origin: lines[0], Extension: lines[3]}
	if !ValidName(c.Origin) {
		return Checkpoint{}, fmt.Errorf("not a checkpoint: %q is not an origin", c.Origin)
	}
	n, err := strconv.ParseInt(lines[1], 10, 64)
	if err != nil || n < 0 || lines[1] != strconv.FormatInt(n, 10) {
		return Checkpoint{}, fmt.Errorf("not a checkpoint: %q is not a size", lines[1])
	}
	c.Size = n
	root, err := base64.StdEncoding.Strict().DecodeString(lines[2])
	if err != nil || len(root) != 32 || base64.StdEncoding.EncodeToString(root) != lines[2] {
		return Checkpoint{}, fmt.Errorf("not a checkpoint: %q is not a root hash", lines[2])
	}
	copy(c.Root[:], root)
	for rest := c.Extension; rest != ""; {
		line, after, found := strings.Cut(rest, "\n")
		if line == "" || !found || strings.IndexFunc(line, unicode.IsControl) >= 0 {
			return Checkpoint{}, errors.New("not a checkpoint: an extension line is empty or holds a control character")
		}
		rest = after
	}
	return c, nil
}

// Signature is one signature line of a note.
type Signature struct {
	Name string
	// ID is the key's 32-bit id, which the line carries before the
	// signature.
	ID  uint32
	Sig []byte
}

// Line is the signature as a note writes it, newline and all.
func (s Signature) Line() string {
	b := binary.BigEndian.AppendUint32(nil, s.ID)
	return "— " + s.Name + " " + base64.StdEncoding.EncodeToString(append(b, s.Sig...)) + "\n"
}

// Note is text and the signatures over it (c2sp.org/signed-note).
type Note struct {
	Text string
	Sigs []Signature
}

// String is the note as it is sent: the text, a blank line, the signatures.
func (n Note) String() string {
	var b strings.Builder
	b.WriteString(n.Text)
	b.WriteString("\n")
	for _, s := range n.Sigs {
		b.WriteString(s.Line())
	}
	return b.String()
}

// ParseNote reads a note, checking its form and none of its signatures.
func ParseNote(raw []byte) (Note, error) {
	if len(raw) > maxText {
		return Note{}, errors.New("not a note: it is too long")
	}
	if err := noteBytes(raw); err != nil {
		return Note{}, err
	}
	split := strings.LastIndex(string(raw), "\n\n")
	if split < 0 {
		return Note{}, errors.New("not a note: there is no blank line before its signatures")
	}
	n := Note{Text: string(raw[:split+1])}
	sigs := string(raw[split+2:])
	if sigs == "" || !strings.HasSuffix(sigs, "\n") {
		return Note{}, errors.New("not a note: it has no signature, or its last line does not end")
	}
	for sigs != "" {
		line, rest, _ := strings.Cut(sigs, "\n")
		sigs = rest
		s, err := ParseSignature(line + "\n")
		if err != nil {
			return Note{}, err
		}
		if len(n.Sigs) == maxSignatures {
			return Note{}, fmt.Errorf("not a note: it carries more than %d signatures", maxSignatures)
		}
		n.Sigs = append(n.Sigs, s)
	}
	return n, nil
}

// noteBytes refuses what no note holds: bytes that are not UTF-8, and any
// control character but a newline.
func noteBytes(raw []byte) error {
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRune(raw[i:])
		if r == utf8.RuneError && size == 1 {
			return errors.New("not a note: it is not UTF-8")
		}
		if r < 0x20 && r != '\n' || r == 0x7f {
			return errors.New("not a note: it holds a control character")
		}
		i += size
	}
	return nil
}

// ParseSignature reads one signature line, newline included.
func ParseSignature(line string) (Signature, error) {
	body, ok := strings.CutSuffix(line, "\n")
	if !ok || strings.Contains(body, "\n") {
		return Signature{}, errors.New("not a signature line: it is not one line")
	}
	body, ok = strings.CutPrefix(body, "— ")
	if !ok {
		return Signature{}, errors.New("not a signature line: it does not begin with an em dash and a space")
	}
	name, b64, _ := strings.Cut(body, " ")
	raw, err := base64.StdEncoding.Strict().DecodeString(b64)
	if err != nil || b64 == "" || len(raw) < 5 || !validKeyName(name) {
		return Signature{}, fmt.Errorf("not a signature line: %q", line)
	}
	return Signature{Name: name, ID: binary.BigEndian.Uint32(raw), Sig: raw[4:]}, nil
}

// validKeyName is a key name as c2sp.org/signed-note allows one, which sets
// no length: a line from somebody else's key is read, and passed over.
func validKeyName(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.Contains(s, "+") &&
		strings.IndexFunc(s, unicode.IsSpace) < 0
}

// keyID is c2sp.org/signed-note's key id: the first four bytes of SHA-256
// over the name, a newline, the signature type and the public key.
func keyID(name string, typ byte, pub []byte) uint32 {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{'\n', typ})
	h.Write(pub)
	return binary.BigEndian.Uint32(h.Sum(nil))
}

// Verifier checks the signatures of one key.
type Verifier interface {
	Name() string
	ID() uint32
	// Verify says whether sig, without the key id, is this key's over text.
	Verify(text string, sig []byte) bool
	// VKey is the key as c2sp.org/signed-note writes it for a verifier to
	// be given: name+id+base64(type||key).
	VKey() string
	// Cosigner says whether this is a witness's key, whose signature
	// carries the time it was made, or a log's own.
	Cosigner() bool
}

// Signer makes the signatures one Verifier checks.
type Signer interface {
	Verifier() Verifier
	// Sign signs a checkpoint's text, and returns the signature line.
	Sign(text string) (Signature, error)
}

type verifier struct {
	name   string
	typ    byte
	pub    []byte
	id     uint32
	verify func(text string, sig []byte) bool
}

func (v *verifier) Name() string                        { return v.name }
func (v *verifier) ID() uint32                          { return v.id }
func (v *verifier) Verify(text string, sig []byte) bool { return v.verify(text, sig) }
func (v *verifier) Cosigner() bool                      { return v.typ != typeEd25519 }
func (v *verifier) VKey() string {
	return fmt.Sprintf("%s+%08x+%s", v.name, v.id, base64.StdEncoding.EncodeToString(append([]byte{v.typ}, v.pub...)))
}

// LogVerifier checks a log's own Ed25519 signature on its checkpoints: a
// note signature of type 0x01, by a key named for the log's origin.
func LogVerifier(origin string, pub ed25519.PublicKey) (Verifier, error) {
	if !ValidName(origin) || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("a log's key is an origin and a 32-byte Ed25519 key")
	}
	pub = append(ed25519.PublicKey(nil), pub...)
	return &verifier{name: origin, typ: typeEd25519, pub: pub, id: keyID(origin, typeEd25519, pub),
		verify: func(text string, sig []byte) bool {
			return len(sig) == ed25519.SignatureSize && ed25519.Verify(pub, []byte(text), sig)
		}}, nil
}

type logSigner struct {
	v   Verifier
	key ed25519.PrivateKey
}

// LogSigner signs a log's checkpoints with its Ed25519 key.
func LogSigner(origin string, key ed25519.PrivateKey) (Signer, error) {
	v, err := LogVerifier(origin, key.Public().(ed25519.PublicKey))
	if err != nil {
		return nil, err
	}
	return &logSigner{v: v, key: key}, nil
}

func (s *logSigner) Verifier() Verifier { return s.v }

func (s *logSigner) Sign(text string) (Signature, error) {
	c, err := Parse(text)
	if err != nil {
		return Signature{}, err
	}
	if c.Origin != s.v.Name() {
		return Signature{}, fmt.Errorf("this key signs the checkpoints of %s, not %s", s.v.Name(), c.Origin)
	}
	return Signature{Name: s.v.Name(), ID: s.v.ID(), Sig: ed25519.Sign(s.key, []byte(text))}, nil
}

// cosignedV1 is what an Ed25519 cosignature signs (c2sp.org/tlog-cosignature):
// "cosignature/v1", the time, and the checkpoint, extension lines and all.
func cosignedV1(t uint64, c Checkpoint) []byte {
	return []byte("cosignature/v1\ntime " + strconv.FormatUint(t, 10) + "\n" + c.Text())
}

// subtreeV1 is what an ML-DSA-44 cosignature signs: the CosignedSubtree
// structure of c2sp.org/tlog-cosignature, over the whole tree.
func subtreeV1(name string, t uint64, c Checkpoint) ([]byte, error) {
	if len(name) == 0 || len(name) > 255 || len(c.Origin) == 0 || len(c.Origin) > 255 {
		return nil, errors.New("a cosigner's name and a log's origin are each 1 to 255 bytes")
	}
	if c.Extension != "" {
		return nil, errors.New("an ML-DSA cosignature is over a checkpoint with no extension lines")
	}
	b := []byte("subtree/v1\n\x00")
	b = append(b, byte(len(name)))
	b = append(b, name...)
	b = binary.BigEndian.AppendUint64(b, t)
	b = append(b, byte(len(c.Origin)))
	b = append(b, c.Origin...)
	b = binary.BigEndian.AppendUint64(b, 0)
	b = binary.BigEndian.AppendUint64(b, uint64(c.Size))
	return append(b, c.Root[:]...), nil
}

// CosignerVerifier checks a witness's cosignatures. key is an
// ed25519.PublicKey or an ML-DSA-44 *mldsa.PublicKey.
func CosignerVerifier(name string, key crypto.PublicKey) (Verifier, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("%q cannot name a witness: no spaces or plus signs, at most 255 bytes", name)
	}
	switch k := key.(type) {
	case ed25519.PublicKey:
		if len(k) != ed25519.PublicKeySize {
			return nil, errors.New("an Ed25519 key is 32 bytes")
		}
		k = append(ed25519.PublicKey(nil), k...)
		return &verifier{name: name, typ: typeCosignEd25519, pub: k, id: keyID(name, typeCosignEd25519, k),
			verify: func(text string, sig []byte) bool {
				t, s, c, ok := cosigned(text, sig, ed25519.SignatureSize)
				return ok && ed25519.Verify(k, cosignedV1(t, c), s)
			}}, nil
	case *mldsa.PublicKey:
		if k.Parameters() != mldsa.MLDSA44() {
			return nil, errors.New("a witness's ML-DSA key is ML-DSA-44")
		}
		return &verifier{name: name, typ: typeCosignMLDSA44, pub: k.Bytes(), id: keyID(name, typeCosignMLDSA44, k.Bytes()),
			verify: func(text string, sig []byte) bool {
				t, s, c, ok := cosigned(text, sig, mldsa.MLDSA44().SignatureSize())
				if !ok {
					return false
				}
				m, err := subtreeV1(name, t, c)
				return err == nil && mldsa.Verify(k, m, s, nil) == nil
			}}, nil
	}
	return nil, errors.New("a witness's key is Ed25519 or ML-DSA-44")
}

// cosigned splits a cosignature into its time and signature, and reads the
// checkpoint it is over.
func cosigned(text string, sig []byte, size int) (uint64, []byte, Checkpoint, bool) {
	if len(sig) != 8+size {
		return 0, nil, Checkpoint{}, false
	}
	t := binary.BigEndian.Uint64(sig)
	if t > math.MaxInt64 {
		return 0, nil, Checkpoint{}, false
	}
	c, err := Parse(text)
	if err != nil || c.Text() != text {
		return 0, nil, Checkpoint{}, false
	}
	return t, sig[8:], c, true
}

type cosigner struct {
	v   Verifier
	key crypto.Signer
	now func() time.Time
}

// Cosigner signs checkpoints as a witness. key is an ed25519.PrivateKey or
// an ML-DSA-44 *mldsa.PrivateKey; now is the clock each cosignature says it
// was made by, time.Now when nil.
func Cosigner(name string, key crypto.Signer, now func() time.Time) (Signer, error) {
	v, err := CosignerVerifier(name, key.Public())
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &cosigner{v: v, key: key, now: now}, nil
}

func (s *cosigner) Verifier() Verifier { return s.v }

func (s *cosigner) Sign(text string) (Signature, error) {
	c, err := Parse(text)
	if err != nil {
		return Signature{}, err
	}
	if c.Text() != text {
		return Signature{}, errors.New("the text is not a checkpoint as it is written")
	}
	sec := s.now().Unix()
	if sec < 0 {
		return Signature{}, errors.New("the clock is before 1970")
	}
	t := uint64(sec)
	var msg []byte
	switch s.key.(type) {
	case ed25519.PrivateKey:
		msg = cosignedV1(t, c)
	default:
		if msg, err = subtreeV1(s.v.Name(), t, c); err != nil {
			return Signature{}, err
		}
	}
	raw, err := s.key.Sign(nil, msg, crypto.Hash(0))
	if err != nil {
		return Signature{}, err
	}
	return Signature{Name: s.v.Name(), ID: s.v.ID(), Sig: append(binary.BigEndian.AppendUint64(nil, t), raw...)}, nil
}

// CosignedAt is when a cosignature says it was made, by its witness's clock.
func CosignedAt(s Signature) (time.Time, bool) {
	if len(s.Sig) < 8 {
		return time.Time{}, false
	}
	t := binary.BigEndian.Uint64(s.Sig)
	if t > math.MaxInt64 {
		return time.Time{}, false
	}
	return time.Unix(int64(t), 0).UTC(), true
}

// ParseVKey reads a verifier key: name+id+base64(type||key), of a log's
// Ed25519 key or a witness's Ed25519 or ML-DSA-44 one. The id must be the
// one the rest computes to.
func ParseVKey(s string) (Verifier, error) {
	name, rest, _ := strings.Cut(s, "+")
	id16, b64, _ := strings.Cut(rest, "+")
	id, err1 := strconv.ParseUint(id16, 16, 32)
	raw, err2 := base64.StdEncoding.Strict().DecodeString(b64)
	if len(id16) != 8 || strings.ToLower(id16) != id16 || err1 != nil || err2 != nil || len(raw) < 2 {
		return nil, fmt.Errorf("%q is not a verifier key: name+id+key", s)
	}
	var v Verifier
	var err error
	switch raw[0] {
	case typeEd25519:
		v, err = LogVerifier(name, ed25519.PublicKey(raw[1:]))
	case typeCosignEd25519:
		v, err = CosignerVerifier(name, ed25519.PublicKey(raw[1:]))
	case typeCosignMLDSA44:
		var k *mldsa.PublicKey
		if k, err = mldsa.NewPublicKey(mldsa.MLDSA44(), raw[1:]); err == nil {
			v, err = CosignerVerifier(name, k)
		}
	default:
		return nil, fmt.Errorf("%q is a key of type %#x, which is neither a log's Ed25519 key nor a witness's", s, raw[0])
	}
	if err != nil {
		return nil, fmt.Errorf("%q is not a verifier key: %w", s, err)
	}
	if v.ID() != uint32(id) {
		return nil, fmt.Errorf("%q says its id is %s, and its name and key make it %08x", s, id16, v.ID())
	}
	return v, nil
}

// Verified is a signature that verified, and whose it is.
type Verified struct {
	Verifier Verifier
	Sig      Signature
}

// ErrNoneVerified is a note no key given signed.
var ErrNoneVerified = errors.New("no key given signed it")

// Open reads a note and checks its signatures against known, as
// c2sp.org/signed-note says: a line from a key not known is passed over; a
// line from a known key that does not verify refuses the note, since a key
// trusted to sign it did not; and a note no known key signed is refused.
// It returns the note and each known key's signature, once.
func Open(raw []byte, known []Verifier) (Note, []Verified, error) {
	n, err := ParseNote(raw)
	if err != nil {
		return Note{}, nil, err
	}
	var good []Verified
	seen := map[Verifier]bool{}
	for _, s := range n.Sigs {
		for _, v := range known {
			if v.Name() != s.Name || v.ID() != s.ID {
				continue
			}
			if !v.Verify(n.Text, s.Sig) {
				return Note{}, nil, fmt.Errorf("the signature of %s does not verify", s.Name)
			}
			if !seen[v] {
				seen[v] = true
				good = append(good, Verified{Verifier: v, Sig: s})
			}
		}
	}
	if len(good) == 0 {
		return Note{}, nil, ErrNoneVerified
	}
	return n, good, nil
}
