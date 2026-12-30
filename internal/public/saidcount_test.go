// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "testing"

// The link a customer is sent to say how it was opens what they wrote, so
// the visitor figures, which many people read, must never hold one whole.
func TestAReviewsLinkIsNeverCountedInFull(t *testing.T) {
	st := &Site{}
	for _, path := range []string{
		"/how-was-it/0123456789abcdef01234567/a-secret", "/How-Was-It/0123456789abcdef01234567/a-secret",
		"/how-was-it/0123456789abcdef01234567/a-secret/", "/how-was-it/x",
	} {
		if got := st.countedAs(path); got != SaidPath {
			t.Errorf("%s is counted as %s", path, got)
		}
	}
	if got := st.countedAs("/how-was-it-made"); got != "/how-was-it-made" {
		t.Errorf("a page with a like name is counted as %s", got)
	}
}
