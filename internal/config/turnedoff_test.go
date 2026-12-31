// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"testing"
)

// A protection that starts off can stay off with nothing said. Turned on,
// it is turned off only with a reason, by set or by unset, and is reported
// until it is on again; saying it a second time with no reason does not
// take the report away. It was turned off with no reason and nobody told,
// since false is what it starts at and nothing is weaker than that.
func TestAProtectionTurnedOffAgainNeedsAReason(t *testing.T) {
	for _, key := range []string{"agents.go_live", "compliance.ai_act"} {
		c := New()
		if err := c.Set(key, "false", "", "dana"); err != nil {
			t.Fatalf("%s: never on, and leaving it off asked why: %v", key, err)
		}
		if err := c.Set(key, "true", "", "dana"); err != nil || len(c.Weakened()) != 0 {
			t.Fatalf("%s: turning it on: %v, reported %v", key, err, c.Weakened())
		}
		var need *ErrNeedsAcceptance
		if err := c.Set(key, "false", " ", "dana"); !errors.As(err, &need) {
			t.Errorf("%s: turned off with no reason: %v", key, err)
		}
		if err := c.Unset(key); !errors.As(err, &need) {
			t.Errorf("%s: put back with no reason: %v", key, err)
		}
		if !c.Bool(key) {
			t.Fatalf("%s: a refusal turned it off", key)
		}
		if err := c.Set(key, "false", "the agents are gone", "dana"); err != nil {
			t.Fatal(err)
		}
		// As it is read back, since what is kept is what the next command sees.
		b, err := c.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if c, err = Parse(b); err != nil {
			t.Fatal(err)
		}
		if err := c.Set(key, "false", "", "dana"); !errors.As(err, &need) {
			t.Errorf("%s: said again with no reason: %v", key, err)
		}
		w := c.Weakened()
		if len(w) != 1 || w[0].Setting.Key != key || w[0].Accepted == nil || w[0].Accepted.Reason != "the agents are gone" {
			t.Fatalf("%s: turned off, and reported as %+v", key, w)
		}
		if err := c.Set(key, "true", "", "dana"); err != nil || len(c.Weakened()) != 0 {
			t.Errorf("%s: on again: %v, still reported %v", key, err, c.Weakened())
		}
	}
}
