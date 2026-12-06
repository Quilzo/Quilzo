// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webauthn_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/webauthn"
)

const (
	rpID   = "cms.example"
	origin = "https://cms.example"
)

func party() webauthn.Party {
	return webauthn.Party{ID: rpID, Origin: origin}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// authenticator is a stand-in for a real one, built from the specification
// rather than from this package's own code. A test that assembles its input
// with the functions under test proves only that they agree with each other.
type authenticator struct {
	key   *ecdsa.PrivateKey
	rpID  string
	count uint32
	// flags overrides the flags byte when non-zero.
	flags byte
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &authenticator{key: k, rpID: rpID, count: 1}
}

func (a *authenticator) spki(t *testing.T) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(a.key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// authData builds the 37-byte fixed part: rpIdHash, flags, counter.
func (a *authenticator) authData() []byte {
	sum := sha256.Sum256([]byte(a.rpID))
	out := append([]byte{}, sum[:]...)
	flags := byte(0x01 | 0x04) // present and verified
	if a.flags != 0 {
		flags = a.flags
	}
	out = append(out, flags)
	return binary.BigEndian.AppendUint32(out, a.count)
}

func clientDataFor(t *testing.T, kind, challenge, org string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"type": kind, "challenge": challenge, "origin": org,
		"crossOrigin": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (a *authenticator) register(t *testing.T, challenge string) webauthn.Registration {
	t.Helper()
	return webauthn.Registration{
		ID:                b64([]byte("credential-one")),
		ClientDataJSON:    b64(clientDataFor(t, "webauthn.create", challenge, origin)),
		AuthenticatorData: b64(a.authData()),
		PublicKey:         b64(a.spki(t)),
		Algorithm:         webauthn.AlgES256,
	}
}

// sign produces an assertion the way an authenticator does: over the
// authenticator data followed by a hash of the client data.
func (a *authenticator) assert(t *testing.T, challenge string) webauthn.Assertion {
	t.Helper()
	return a.assertAs(t, "webauthn.get", challenge, origin)
}

func (a *authenticator) assertAs(t *testing.T, kind, challenge, org string) webauthn.Assertion {
	t.Helper()
	cd := clientDataFor(t, kind, challenge, org)
	ad := a.authData()
	sum := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return webauthn.Assertion{
		ID:                b64([]byte("credential-one")),
		ClientDataJSON:    b64(cd),
		AuthenticatorData: b64(ad),
		Signature:         b64(sig),
	}
}

func registered(t *testing.T) (*authenticator, webauthn.Credential) {
	t.Helper()
	a := newAuthenticator(t)
	ch, err := webauthn.NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	cred, err := party().Register(ch, a.register(t, ch))
	if err != nil {
		t.Fatal(err)
	}
	return a, cred
}

// The control. Without it every refusal below proves only that Verify refuses.
func TestARealPasskeyRegistersAndSignsIn(t *testing.T) {
	a, cred := registered(t)

	ch, err := webauthn.NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	a.count++
	used, err := party().Verify(cred, ch, a.assert(t, ch))
	if err != nil {
		t.Fatalf("a genuine passkey was refused: %v", err)
	}
	if used.SignCount != a.count {
		t.Errorf("the counter came back %d, want %d", used.SignCount, a.count)
	}
}

// The challenge is the proof of freshness. Without checking it, one captured
// assertion signs somebody in forever.
func TestAnAssertionForAnotherChallengeIsRefused(t *testing.T) {
	a, cred := registered(t)

	first, _ := webauthn.NewChallenge()
	second, _ := webauthn.NewChallenge()
	a.count++
	if _, err := party().Verify(cred, second, a.assert(t, first)); err == nil {
		t.Fatal("an assertion answering a different challenge was accepted, " +
			"so a captured one can be replayed for as long as the key exists")
	}
}

// The origin check is what makes a passkey unphishable. It is a string
// comparison, and loosening it gives the whole property away.
func TestAnAssertionFromAnotherOriginIsRefused(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()
	a.count++

	for _, bad := range []string{
		"https://cms.example.evil.test", // suffix confusion
		"https://evil.test",
		"http://cms.example", // scheme
		"https://cms.example:8443",
	} {
		_, err := party().Verify(cred, ch, a.assertAs(t, "webauthn.get", ch, bad))
		if err == nil {
			t.Errorf("an assertion reporting origin %q was accepted", bad)
		}
	}
}

// A registration signature and a sign-in signature are both a signature over a
// challenge by the same key. Only the ceremony type separates them.
func TestARegistrationCannotBeReplayedAsASignIn(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()
	a.count++

	if _, err := party().Verify(cred, ch,
		a.assertAs(t, "webauthn.create", ch, origin)); err == nil {
		t.Fatal("a registration ceremony was accepted as a sign-in")
	}
}

// A credential is bound to one site by the hash in the authenticator data.
func TestACredentialForAnotherSiteIsRefused(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()

	a.rpID = "someone-else.example"
	a.count++
	if _, err := party().Verify(cred, ch, a.assert(t, ch)); err == nil {
		t.Fatal("a credential bound to another site was accepted")
	}
}

// Somebody has to have touched it.
func TestAnAssertionWithNobodyPresentIsRefused(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()

	a.flags = 0x04 // verified but not present, which is not a state that means anything
	a.count++
	if _, err := party().Verify(cred, ch, a.assert(t, ch)); err == nil {
		t.Fatal("an assertion with no user-presence flag was accepted, so a " +
			"key on a compromised machine can be used silently")
	}
}

// A key that was only touched proves possession and nothing else, so a
// sign-in with it is single-factor and is refused, with the error that says
// what to do about it. No party can be configured to accept it.
func TestASignInWithoutUserVerificationIsRefused(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()

	a.flags = 0x01 // present, not verified
	a.count++
	_, err := party().Verify(cred, ch, a.assert(t, ch))
	if !errors.Is(err, webauthn.ErrUserNotVerified) {
		t.Fatalf("a touch-only assertion answered %v, want the refusal that asks for a PIN", err)
	}
}

// Refused while the key is being added, not first at the next sign-in.
func TestARegistrationWithoutUserVerificationIsRefused(t *testing.T) {
	a := newAuthenticator(t)
	a.flags = 0x01 // present, not verified
	ch, _ := webauthn.NewChallenge()
	_, err := party().Register(ch, a.register(t, ch))
	if !errors.Is(err, webauthn.ErrUserNotVerified) {
		t.Fatalf("a touch-only registration answered %v, want the refusal that asks for a PIN", err)
	}
}

// The refusal that tells somebody to set a PIN is for the holder of a key
// registered here. Anybody else, unverified as well, hears only that the
// signature failed.
func TestTheUserVerificationRefusalComesOnlyAfterTheSignature(t *testing.T) {
	_, cred := registered(t)
	other := newAuthenticator(t)
	other.flags = 0x01
	other.count = cred.SignCount + 1
	ch, _ := webauthn.NewChallenge()

	_, err := party().Verify(cred, ch, other.assert(t, ch))
	if err == nil {
		t.Fatal("an assertion signed by a different key was accepted")
	}
	if errors.Is(err, webauthn.ErrUserNotVerified) {
		t.Fatal("a key that is not this credential's was told to set a PIN, so " +
			"the flags were judged before anything proved who sent them")
	}
}

// A synced passkey and a device-bound one are told apart at registration.
func TestTheBackupFlagsAreRecordedAtRegistration(t *testing.T) {
	for _, c := range []struct {
		why                string
		flags              byte
		eligible, backedUp bool
	}{
		{"a security key", 0x01 | 0x04, false, false},
		{"a synced passkey", 0x01 | 0x04 | 0x08 | 0x10, true, true},
		{"eligible, not yet synced", 0x01 | 0x04 | 0x08, true, false},
	} {
		a := newAuthenticator(t)
		a.flags = c.flags
		ch, _ := webauthn.NewChallenge()
		cred, err := party().Register(ch, a.register(t, ch))
		if err != nil {
			t.Fatalf("%s: %v", c.why, err)
		}
		if !cred.UserVerified || cred.BackupEligible != c.eligible || cred.BackupState != c.backedUp {
			t.Errorf("%s was recorded as verified %v, eligible %v, backed up %v",
				c.why, cred.UserVerified, cred.BackupEligible, cred.BackupState)
		}
	}
}

// Backup state moves, so the record follows it; eligibility does not.
func TestTheBackupStateIsKeptCurrentAtEachSignIn(t *testing.T) {
	a := newAuthenticator(t)
	a.flags = 0x01 | 0x04 | 0x08
	ch, _ := webauthn.NewChallenge()
	cred, err := party().Register(ch, a.register(t, ch))
	if err != nil {
		t.Fatal(err)
	}
	if cred.BackupState {
		t.Fatal("a credential not yet backed up was recorded as backed up")
	}

	a.flags = 0x01 | 0x04 | 0x08 | 0x10
	a.count++
	next, _ := webauthn.NewChallenge()
	used, err := party().Verify(cred, next, a.assert(t, next))
	if err != nil {
		t.Fatal(err)
	}
	if !used.BackupState || !used.BackupEligible {
		t.Errorf("after a sign-in reporting a backup, the record says eligible %v, backed up %v",
			used.BackupEligible, used.BackupState)
	}
}

// A credential kept from before user verification was required keeps
// working only with it, and gains the flags it never had recorded.
func TestACredentialRecordedBeforeItsFlagsKeepsWorkingOnlyWithUserVerification(t *testing.T) {
	a, cred := registered(t)
	cred.UserVerified, cred.BackupEligible, cred.BackupState = false, false, false

	a.flags = 0x01 | 0x08 | 0x10 // touched, not verified
	a.count++
	ch, _ := webauthn.NewChallenge()
	if _, err := party().Verify(cred, ch, a.assert(t, ch)); !errors.Is(err, webauthn.ErrUserNotVerified) {
		t.Fatalf("an older credential signed in without user verification: %v", err)
	}

	a.flags = 0x01 | 0x04 | 0x08 | 0x10
	a.count++
	next, _ := webauthn.NewChallenge()
	used, err := party().Verify(cred, next, a.assert(t, next))
	if err != nil {
		t.Fatalf("an older credential with user verification was refused: %v", err)
	}
	if !used.UserVerified || !used.BackupEligible || !used.BackupState {
		t.Errorf("an older credential's first verified sign-in recorded verified %v, eligible %v, backed up %v",
			used.UserVerified, used.BackupEligible, used.BackupState)
	}
}

// Backed up but not eligible to be is a contradiction the specification has a
// verifier refuse, rather than store.
func TestABackupStateWithoutEligibilityIsRefused(t *testing.T) {
	a := newAuthenticator(t)
	a.flags = 0x01 | 0x04 | 0x10
	ch, _ := webauthn.NewChallenge()
	if _, err := party().Register(ch, a.register(t, ch)); err == nil {
		t.Fatal("a registration claiming a backup it is not eligible for was accepted")
	}
}

// A counter that does not advance is the one clone signal WebAuthn gives.
func TestACounterThatDoesNotAdvanceIsRefused(t *testing.T) {
	a, cred := registered(t)
	cred.SignCount = 5
	a.count = 5
	ch, _ := webauthn.NewChallenge()

	if _, err := party().Verify(cred, ch, a.assert(t, ch)); err == nil {
		t.Fatal("a counter that went backwards was accepted, so a copied " +
			"credential is indistinguishable from the original")
	}
}

// A key that has counted before and now reports zero has not stopped keeping
// a counter: zero is what a copy reports when it was made from a key that
// never counted, or what a forged authenticator sends to slip past the check.
// It was accepted, the stored counter was set back to zero with it, and from
// then on every use of either copy passed as a key that keeps no counter, so
// the clone was never recorded as one.
func TestACounterThatFallsToZeroIsRefused(t *testing.T) {
	a, cred := registered(t)
	cred.SignCount = 5
	a.count = 0
	ch, _ := webauthn.NewChallenge()

	used, err := party().Verify(cred, ch, a.assert(t, ch))
	if !errors.Is(err, webauthn.ErrCounterWentBack) {
		t.Fatalf("a counter that went from 5 to 0 came back %v (stored counter "+
			"now %d), want ErrCounterWentBack, so a copied key that reports "+
			"zero signs in and turns the clone check off", err, used.SignCount)
	}
}

// Authenticators that keep no counter report zero forever, and refusing those
// would refuse most phones.
func TestAnAuthenticatorWithNoCounterStillWorks(t *testing.T) {
	a := newAuthenticator(t)
	a.count = 0
	ch, _ := webauthn.NewChallenge()
	cred, err := party().Register(ch, a.register(t, ch))
	if err != nil {
		t.Fatal(err)
	}

	next, _ := webauthn.NewChallenge()
	if _, err := party().Verify(cred, next, a.assert(t, next)); err != nil {
		t.Fatalf("an authenticator that keeps no counter was refused: %v", err)
	}
}

// The signature has to be by this credential's key.
func TestAnAssertionSignedByAnotherKeyIsRefused(t *testing.T) {
	_, cred := registered(t)
	other := newAuthenticator(t)
	ch, _ := webauthn.NewChallenge()
	other.count = cred.SignCount + 1

	if _, err := party().Verify(cred, ch, other.assert(t, ch)); err == nil {
		t.Fatal("an assertion signed by a different key was accepted")
	}
}

// An assertion made with one credential must not verify as another.
func TestAnAssertionNamingAnotherCredentialIsRefused(t *testing.T) {
	a, cred := registered(t)
	ch, _ := webauthn.NewChallenge()
	a.count++

	as := a.assert(t, ch)
	as.ID = b64([]byte("some-other-credential"))
	if _, err := party().Verify(cred, ch, as); err == nil {
		t.Fatal("an assertion whose credential id differs from the stored one " +
			"was accepted")
	}
}

// A key whose type is not what the browser claimed must be refused, because
// the claim decides which verification gets applied.
func TestAKeyThatDoesNotMatchTheClaimedAlgorithmIsRefused(t *testing.T) {
	a := newAuthenticator(t)
	ch, _ := webauthn.NewChallenge()

	reg := a.register(t, ch)
	reg.Algorithm = webauthn.AlgEdDSA // an ECDSA key described as Ed25519
	if _, err := party().Register(ch, reg); err == nil {
		t.Fatal("a P-256 key registered as Ed25519")
	}
}

// Registering with no challenge is not a weaker registration, it is none.
func TestRegisteringWithNoChallengeIsRefused(t *testing.T) {
	a := newAuthenticator(t)
	if _, err := party().Register("", a.register(t, "")); err == nil {
		t.Fatal("a registration with no challenge was accepted")
	}
}

// Challenges have to differ. A fixed one is a signature somebody can obtain in
// advance.
func TestChallengesAreNotReused(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 256; i++ {
		c, err := webauthn.NewChallenge()
		if err != nil {
			t.Fatal(err)
		}
		if seen[c] {
			t.Fatal("a challenge repeated within 256 draws")
		}
		if len(c) < 32 {
			t.Fatalf("a challenge is %d characters, which is not 32 bytes", len(c))
		}
		seen[c] = true
	}
}

// The failure message must not say which algorithm failed or how.
func TestTheFailureMessageSaysNothingUseful(t *testing.T) {
	_, cred := registered(t)
	other := newAuthenticator(t)
	other.count = cred.SignCount + 1
	ch, _ := webauthn.NewChallenge()

	_, err := party().Verify(cred, ch, other.assert(t, ch))
	if err == nil {
		t.Fatal("expected a refusal")
	}
	for _, leak := range []string{"P-256", "ecdsa", "ASN.1", "curve"} {
		if strings.Contains(strings.ToLower(err.Error()), strings.ToLower(leak)) {
			t.Errorf("the refusal mentions %q: %v", leak, err)
		}
	}
}

// The clone check is one rule, which a store applies again when it writes
// a counter (CounterAdvanced): a counter moves up, or a key keeps none.
func TestTheCloneCheckIsOneRule(t *testing.T) {
	for _, c := range []struct {
		was, now uint32
		ok       bool
	}{
		{0, 0, true}, {0, 1, true}, {5, 6, true}, {5, 9, true},
		{5, 5, false}, {5, 4, false}, {5, 0, false}, {1, 0, false},
	} {
		err := webauthn.CounterAdvanced(c.was, c.now)
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, webauthn.ErrCounterWentBack)) {
			t.Errorf("%d to %d: %v", c.was, c.now, err)
		}
	}
}
