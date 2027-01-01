// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package compliance produces the evidence an enterprise buyer asks for.
//
// # Why this is generated rather than written
//
// Every claim here is derived from the program itself: the dependency list from
// the build, the algorithm inventory from what the source imports, the control
// coverage from the posture rules. A compliance document maintained by hand is
// a document that was true when somebody wrote it, and the gap between it and
// the software is invisible until an auditor finds it.
//
// A test asserts that the declared algorithm inventory matches what the source
// actually imports, so the document cannot drift from the program without the
// build failing.
//
// # What is deliberately not claimed
//
// Nothing here is a certification. An SBOM is not a SOC 2 report, a control
// mapping is not an assessment, and a cryptographic inventory is not a
// migration. What these are is the evidence somebody needs before any of that
// is worth starting, produced accurately rather than approximately.
package compliance

import (
	"fmt"
	"sort"
	"strings"
)

// Quantum is what a quantum computer does to an algorithm.
type Quantum string

const (
	// Safe means no known quantum attack changes the practical security.
	Safe Quantum = "safe"
	// Reduced means Grover's algorithm halves the effective strength, which at
	// these sizes still leaves an acceptable margin.
	Reduced Quantum = "reduced"
	// Broken means Shor's algorithm defeats it outright.
	Broken Quantum = "broken"
)

// Use is how an algorithm is used here, which decides how much its being broken
// would matter.
type Use string

const (
	// Generated means this program creates material with it, so its weakness
	// would be this program's problem.
	Generated Use = "generated"
	// Verified means this program only checks material somebody else made, so
	// the choice of algorithm is theirs and the migration is theirs to lead.
	Verified Use = "verified"
	// Demonstration means only a terminal demonstration reaches it, against
	// material made for the run: the program carries the code and nothing a
	// deployment does runs it.
	//
	// Named because the cryptography of the call demonstrations was listed
	// as generated, in the inventory an agency hands a client as what the
	// product does, when no product path ran it. Those demonstrations have
	// left Quilzo, and no algorithm here is in that position now; the use
	// stays defined so that the next one is marked for what it is.
	Demonstration Use = "demonstration"
)

// Algorithm is one cryptographic primitive in use.
type Algorithm struct {
	Name string `json:"name"`
	// Package is the import that provides it, which is what the test checks
	// against so this list cannot drift from the source.
	Package string  `json:"package"`
	Purpose string  `json:"purpose"`
	Where   string  `json:"where"`
	Use     Use     `json:"use"`
	Quantum Quantum `json:"quantum"`
	Note    string  `json:"note,omitempty"`
}

// Inventory is every algorithm this program uses.
//
// NIST's guidance is that a post-quantum migration begins with an inventory,
// and this is that inventory rather than a plan built on top of one somebody
// has not made yet.
func Inventory() []Algorithm {
	return []Algorithm{
		{
			Name: "SHA-256", Package: "crypto/sha256",
			Purpose: "content addressing, the audit chain, the Merkle log, " +
				"timestamp digests",
			Where: "store, audit, translog, timestamp",
			Use:   Generated, Quantum: Reduced,
			Note: "Grover reduces preimage resistance to 128 bits, which is " +
				"still beyond reach. Collision resistance falls to about 85 " +
				"bits under a birthday attack with quantum speedup, and the " +
				"consensus is that this remains adequate; SHA-384 is the " +
				"upgrade if that changes.",
		},
		{
			Name: "SHA-384 / SHA-512", Package: "crypto/sha512",
			Purpose: "ID token signatures at the larger sizes",
			Where:   "oidc", Use: Verified, Quantum: Safe,
		},
		{
			Name: "HMAC-SHA256", Package: "crypto/hmac",
			Purpose: "pseudonymising identifiers in the audit log, webhook " +
				"signatures",
			Where: "audit, webhook", Use: Generated, Quantum: Reduced,
			Note: "A 256-bit key gives 128 bits against Grover, which is the " +
				"target strength.",
		},
		{
			Name: "AES-256-GCM", Package: "crypto/aes, crypto/cipher",
			Purpose: "encrypting objects at rest and wrapping data keys",
			Where:   "vault", Use: Generated, Quantum: Reduced,
			Note: "256 bits becomes 128 against Grover, which is why the key " +
				"size is 256 rather than 128.",
		},
		{
			Name: "AES-128-GCM (RFC 8188)", Package: "crypto/aes, crypto/cipher",
			Purpose: "encrypting a Web Push message to the browser it goes to " +
				"(aes128gcm, RFC 8291)",
			Where: "webpush", Use: Generated, Quantum: Reduced,
			Note: "128 bits, which Grover reduces to 64, below the target " +
				"strength the rest of this inventory keeps. It is the content " +
				"encoding RFC 8291 requires and the only one browsers decrypt, " +
				"and the key under it comes from an elliptic-curve agreement that " +
				"a quantum computer breaks outright, so the cipher is not the " +
				"weaker part. Used for notifications only, never for data at rest.",
		},
		{
			Name: "RSA PKCS#1 v1.5 and PSS", Package: "crypto/rsa",
			Purpose: "signing federated deliveries under RFC 9421, and " +
				"verifying ID token signatures from an identity provider",
			Where: "public, httpsig, oidc", Use: Generated, Quantum: Broken,
			Note: "Shor's algorithm defeats RSA. This entry said the program " +
				"never generated an RSA signature, and that stopped being " +
				"true when federation landed: `quilzo fediverse` generates a " +
				"2048-bit key and every delivery to a follower's inbox is " +
				"signed with it. RSA rather than Ed25519 because that is what " +
				"the installed fediverse verifies. The migration is this " +
				"project's, and it is bounded by what other servers accept: " +
				"a key nobody can verify is a delivery nobody receives.",
		},
		{
			Name: "ECDSA over P-256/384/521", Package: "crypto/ecdsa, crypto/elliptic",
			Purpose: "verifying ID tokens, CI jobs' identity tokens, DPoP proofs and passkeys; " +
				"signing DPoP proofs with a program's own key; signing a Web Push " +
				"message's VAPID token (RFC 8292) with the site's own P-256 key; one of " +
				"the two signatures on what this computer asks the letterbox of a web " +
				"app that is online, with P-384",
			Where: "oidc, federate, dpop, webauthn, webpush, letterbox", Use: Generated, Quantum: Broken,
			Note: "Verified for identity tokens and proofs of possession. Generated " +
				"only on a program's side: `quilzo token keygen` makes a P-256 key that " +
				"stays with the program, and `quilzo token proof` signs a DPoP proof " +
				"with it. The store keeps the key's thumbprint, never the key. P-256 " +
				"because ES256 is what DPoP clients and libraries implement. With " +
				"app.push on, the site makes one P-256 key (push.key, readable by the " +
				"store's owner only) and signs each send's VAPID token with it, ES256 " +
				"because that is what every browser's push service verifies. Most " +
				"telephones make passkeys of no other kind than ES256. The " +
				"letterbox wants ML-DSA-87 beside P-384, so a break in either one " +
				"forges no question.",
		},
		{
			Name: "ECDH over P-256", Package: "crypto/ecdh",
			Purpose: "agreeing the key a Web Push message is encrypted under with the " +
				"browser it goes to (RFC 8291), one new key pair for each message",
			Where: "webpush", Use: Generated, Quantum: Broken,
			Note: "Shor's algorithm defeats elliptic-curve key agreement, so a " +
				"message recorded now could be read once a quantum computer exists. " +
				"P-256 because RFC 8291 fixes it and browsers accept nothing else: " +
				"the migration is the browsers' and the standard's. A notification " +
				"is a line a site's person wrote for anybody who subscribed.",
		},
		{
			Name: "HPKE (RFC 9180), base mode with ML-KEM-1024 and P-384", Package: "crypto/hpke",
			Purpose: "opening what somebody wrote in a form or a booking of a web " +
				"app that is online, and locking the bookings made on this " +
				"computer: MLKEM1024-P384, HKDF-SHA384, AES-256-GCM",
			Where: "letterbox", Use: Generated, Quantum: Safe,
			Note: "Locked in the visitor's browser and opened on the owner's " +
				"computer, so that the host in between holds nothing it can read. " +
				"Two key agreements are in every letter, and it stays closed as " +
				"long as either holds: one recorded now is not opened by a " +
				"quantum computer that breaks P-384. The browser does P-384 by " +
				"itself; the sender's half of ML-KEM (FIPS 203) is a script of " +
				"this project (internal/letterbox/js/kem.js), held to crypto/mlkem " +
				"byte for byte, because Safari and Firefox have none. No laboratory has " +
				"examined that script. Base mode says nothing of who wrote: anybody " +
				"may write to a form.",
		},
		{
			Name: "Ed25519", Package: "crypto/ed25519",
			Purpose: "HTTP message signatures under RFC 9421",
			Where:   "httpsig, crawl", Use: Generated,
			Quantum: Broken,
			Note: "Signed and verified. internal/httpsig signs Ed25519 for " +
				"any caller that asks — that is what Web Bot Auth uses — and " +
				"no shipped call site passes it yet: the fediverse deliveries " +
				"sign RSA because that is what the installed base verifies. " +
				"Listed as generated anyway, because a signing implementation " +
				"is part of this program's cryptographic surface and a " +
				"document about that surface should overstate it rather than " +
				"understate it.",
		},
		{
			Name: "ML-DSA-65 (FIPS 204)", Package: "crypto/mldsa",
			Purpose: "the second signature on an audit head, so a published " +
				"commitment stays unforgeable after a quantum computer exists",
			Where: "audit", Use: Generated, Quantum: Safe,
			Note: "Alongside Ed25519, not instead of it: a head verifies only " +
				"if both signatures do, so a break in either one forges " +
				"nothing. This is the case where the threat is real rather " +
				"than notional — an audit head is evidence, and evidence is " +
				"looked at years later, so a signature only has to be " +
				"forgeable by the time somebody checks it. Both ends of this " +
				"one are this program, which is why it could be done here and " +
				"not yet for federation.",
		},
		{
			Name: "ML-DSA-87 (FIPS 204)", Package: "crypto/mldsa",
			Purpose: "the second signature on what this computer asks the letterbox " +
				"of a web app that is online",
			Where: "letterbox", Use: Generated, Quantum: Safe,
			Note: "Alongside ECDSA over P-384, and the letterbox wants both. It is " +
				"made with a key for one web app on one computer, which is in no " +
				"backup, and with a context of its own, so that no signature made " +
				"for anything else fits.",
		},
		{
			Name: "HKDF-SHA256", Package: "crypto/hkdf",
			Purpose: "deriving the key a backup is sealed under from the " +
				"backup key and a salt; deriving a Web Push message's content " +
				"key and nonce (RFC 8291)",
			Where: "backup, webpush", Use: Generated, Quantum: Reduced,
			Note: "A key derivation function is only as strong as the " +
				"secret it expands, which for a backup is a 256-bit key.",
		},
		{
			Name: "TLS 1.2+", Package: "crypto/tls",
			Purpose: "encrypting the SMTP submission of the shield's and " +
				"posture's mail before it leaves this machine",
			Where: "mail", Use: Generated, Quantum: Broken,
			Note: "The key agreement in a TLS 1.2 or 1.3 handshake is " +
				"classical ECDHE unless both ends negotiate a hybrid group, " +
				"which is a property of the relay and not of this program. " +
				"It is here because there is no alternative that an " +
				"installed mail server accepts, and it is why the in-app " +
				"channel is the one whose delivery this program will " +
				"vouch for. STARTTLS is required and there is no flag to " +
				"disable it: a breach notice naming what leaked is the " +
				"last message to send in the clear.",
		},
		{
			Name: "X.509 / PKIX key parsing", Package: "crypto/x509",
			Purpose: "reading a remote server's published public key out of " +
				"its ActivityPub actor document",
			Where: "httpsig, public, c2pa", Use: Generated, Quantum: Safe,
			Note: "Mostly parsing: it decodes a key somebody else published " +
				"so a signature can be checked against it. RSA keys under " +
				"2048 bits are refused, because below that a signature proves " +
				"less than it appears to. It also issues one certificate -- " +
				"the self-signed identity a C2PA manifest is signed with -- " +
				"which is why this says generated. Quantum computing does not " +
				"weaken a parser; what it weakens is the RSA and Ed25519 " +
				"entries above.",
		},
		{
			Name: "X.509 subject names", Package: "crypto/x509/pkix",
			Purpose: "naming the signer in a C2PA provenance certificate",
			Where:   "c2pa signing identity", Use: Generated, Quantum: Safe,
			Note: "Not cryptography at all: it is the structure holding a " +
				"common name. Listed because the inventory is answered from " +
				"imports, and an import nobody wrote down is the reason an " +
				"inventory drifts from the program.",
		},
		{
			Name: "crypto/rand", Package: "crypto/rand",
			Purpose: "keys, nonces, tokens, state and nonce values, data keys",
			Where:   "auth, vault, oidc, webhook",
			Use:     Generated, Quantum: Safe,
			Note: "The operating system's CSPRNG. Quantum computing does not " +
				"weaken it; the failure mode is an entropy source that is not " +
				"what it claims, which is a different problem.",
		},
		{
			Name: "constant-time comparison", Package: "crypto/subtle",
			Purpose: "comparing tokens, signatures and nonces",
			Where:   "auth, oidc, webhook, collab",
			Use:     Generated, Quantum: Safe,
			Note: "Not an algorithm; listed because an inventory that omits it " +
				"invites somebody to replace a comparison with ==.",
		},
	}
}

// Posture summarises the inventory in the terms a questionnaire asks.
func Posture() string {
	var b strings.Builder
	inv := Inventory()

	var brokenGenerated, brokenVerified []string
	for _, a := range inv {
		if a.Quantum != Broken {
			continue
		}
		// By name rather than "everything else is verified": a broken
		// algorithm only a demonstration reaches is neither this program's
		// output nor an identity provider's, and leaving it out of the
		// summary fails TestThePostureNamesWhatIsActuallyGenerated.
		switch a.Use {
		case Generated:
			brokenGenerated = append(brokenGenerated, a.Name)
		case Verified:
			brokenVerified = append(brokenVerified, a.Name)
		}
	}

	if len(brokenGenerated) == 0 {
		b.WriteString("This program generates no material with an algorithm " +
			"a quantum computer defeats.\n\n")
		b.WriteString("Everything it produces — content addresses, the audit " +
			"chain, the Merkle log,\npseudonyms, encryption at rest, webhook " +
			"signatures — rests on hashes and\nsymmetric ciphers, whose " +
			"post-quantum weakening is a halving that the key\nand digest " +
			"sizes here already account for.\n\n")
	} else {
		fmt.Fprintf(&b, "This program generates material with %s, which "+
			"quantum computers defeat.\nThat is a migration this project owns.\n\n",
			strings.Join(brokenGenerated, " and "))
	}

	if len(brokenVerified) > 0 {
		fmt.Fprintf(&b, "It verifies %s, which quantum computers defeat. "+
			"Those signatures\nare made by an identity provider, so the "+
			"algorithm is their choice and the\nmigration is theirs to lead; "+
			"this follows whatever their discovery document\nadvertises and "+
			"will accept a post-quantum algorithm when they publish one.\n\n",
			strings.Join(brokenVerified, " and "))
	}

	b.WriteString("What that means for harvest-now, decrypt-later: what visitors " +
		"write is locked so\nthat recording it does not help, and encryption at " +
		"rest and backups are AES-256.\nWhat can be opened later is what runs over " +
		"a connection whose other end does not\ntake a hybrid key exchange, and a " +
		"push notification with words in it.\n\n")
	if len(brokenGenerated) > 0 {
		b.WriteString("The exposure that does exist is forgery rather than " +
			"disclosure. A signature\nmade today with a broken algorithm can " +
			"be forged once that algorithm falls,\nso a captured delivery " +
			"could be reissued as this site. Rotating the key ends\nthat for " +
			"future deliveries and does not undo it for past ones, which is " +
			"why\nthe migration is worth starting before it is urgent.\n\n")
		b.WriteString("It has started where this program controls both ends. " +
			"An audit head is\nsigned twice, with Ed25519 and with ML-DSA-65, " +
			"and verifies only if both\nsignatures do — so the published " +
			"commitment survives a break in either\nalgorithm. crypto/mldsa " +
			"is in the standard library this program is built\nwith, so that " +
			"cost no dependency. What is left is the traffic with somebody " +
			"else\non the other end — federation, HTTP signatures — where " +
			"the move needs them\nto accept it, and is not this project's " +
			"alone to make.\n")
	}
	return b.String()
}

// Concerns returns the algorithms worth acting on, worst first.
func Concerns() []Algorithm {
	inv := Inventory()
	var out []Algorithm
	for _, a := range inv {
		if a.Quantum == Broken {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		// Generated before verified: one is this project's problem and the
		// other is somebody else's, and a list that mixes them makes the
		// urgent one look the same as the inherited one.
		if out[i].Use != out[j].Use {
			return out[i].Use == Generated
		}
		return out[i].Name < out[j].Name
	})
	return out
}
