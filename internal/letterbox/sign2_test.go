// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"encoding/base64"
	"testing"
)

func TestTheLetterboxKnowsItsComputer2(t *testing.T) {
	v := readJSON[signs2](t, signs2File)
	pub, err := base64.StdEncoding.DecodeString(v.Public)
	if err != nil || base64.StdEncoding.EncodeToString(v.Key.Public()) != v.Public || len(pub) != SignPublicLen {
		t.Errorf("the public key is another: %v", err)
	}
	if !IsQuestion(pub, v.App, v.At, []byte(v.Body), v.Sign) {
		t.Error("the signature of the file is refused")
	}
	// What Cloudflare takes: 5 KB for a setting, and 128 KB for a head, of
	// which others on the way may take less.
	if len(v.Public) != 3588 || len(v.Sign) != 6300 {
		t.Errorf("the key has %d letters and the signature %d", len(v.Public), len(v.Sign))
	}
	if len(v.Wrong) < 20 {
		t.Fatalf("only %d wrong ones", len(v.Wrong))
	}
	raw, err := base64.StdEncoding.DecodeString(v.Sign)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range v.Wrong {
		app, at, body, key, sign := v.App, v.At, v.Body, pub, base64.StdEncoding.EncodeToString(w.to(t, raw))
		if w.App != "" {
			app = w.App
		}
		if w.Time != "" {
			at = w.Time
		}
		if w.Body != "" {
			body = w.Body
		}
		if w.Public != "" {
			if key, err = base64.StdEncoding.DecodeString(w.Public); err != nil {
				t.Fatal(err)
			}
		}
		if w.Text != nil {
			sign = *w.Text
		}
		if IsQuestion(key, app, at, []byte(body), sign) {
			t.Errorf("%s: taken for a question of this computer", w.Name)
		}
	}
}

func TestEveryQuestionIsSignedAnew2(t *testing.T) {
	k := testKeys2(t)
	body := []byte("a question")
	one, err := k.Sign.Question(k.App, 1, body)
	if err != nil {
		t.Fatal(err)
	}
	two, err := k.Sign.Question(k.App, 1, body)
	if err != nil || one == two {
		t.Errorf("two signatures are the same: %v", err)
	}
	for _, sign := range []string{one, two} {
		if !IsQuestion(k.Sign.Public(), k.App, "1", body, sign) {
			t.Error("its own question is refused")
		}
	}
	for name, s := range map[string]SignKey{"none": {}, "only P-384": {P384: k.Sign.P384}, "only ML-DSA": {MLDSA: k.Sign.MLDSA},
		"a short one": {P384: k.Sign.P384[:47], MLDSA: k.Sign.MLDSA}, "the number 0": {P384: make([]byte, 48), MLDSA: k.Sign.MLDSA}} {
		if _, err := s.Question(k.App, 1, body); err == nil || s.Public() != nil {
			t.Errorf("%s: something is signed with it", name)
		}
	}
}

func BenchmarkQuestion2(b *testing.B) {
	k := testKeys2(b)
	for b.Loop() {
		if _, err := k.Sign.Question(k.App, 1, nil); err != nil {
			b.Fatal(err)
		}
	}
}
