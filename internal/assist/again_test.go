// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"context"
	"testing"
	"time"
)

// An outage is waited out once for a whole piece of work, and again once the
// model has answered between.
func TestAnOutageIsWaitedOutOnce(t *testing.T) {
	waits := Waits
	Waits = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { Waits = waits })
	busy, down, asked := &StatusError{Code: 503}, true, 0
	ask := func() error {
		if asked++; down {
			return busy
		}
		return nil
	}
	whole := Patient(context.Background())
	for i, x := range []struct {
		down bool
		want int
	}{{true, 3}, {true, 1}, {true, 1}, {false, 1}, {true, 3}, {true, 1}} {
		asked, down = 0, x.down
		// Each question of the work is patient too, and is of the same work.
		err := Again(Patient(whole), ask)
		if asked != x.want || (err != nil) != x.down {
			t.Errorf("question %d was asked %d times, not %d: %v", i+1, asked, x.want, err)
		}
	}
	if asked, down = 0, true; Again(context.Background(), ask) == nil || asked != 1 {
		t.Errorf("a visitor's question was asked %d times", asked)
	}
}
