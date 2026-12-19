// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wilson

import (
	"math"
	"testing"
)

// The bound is the published one: 29 of 30 says at least 83.3%, all 300
// of 300 at least 98.7%, and none seen says nothing.
func TestTheBoundIsWilsons(t *testing.T) {
	for _, c := range []struct {
		right, n  int
		low, high float64
	}{
		{29, 30, 0.8333, 0.9941},
		{300, 300, 0.9874, 1},
		{0, 10, 0, 0.2775},
		{285, 300, 0.9192, 0.9695},
	} {
		low, high := Interval(c.right, c.n)
		if math.Abs(low-c.low) > 1e-4 || math.Abs(high-c.high) > 1e-4 {
			t.Errorf("%d of %d: %.4f to %.4f, want %.4f to %.4f", c.right, c.n, low, high, c.low, c.high)
		}
	}
	if low, high := Interval(0, 0); low != 0 || high != 1 || Low(0, 0) != 0 {
		t.Errorf("nothing seen: %v to %v", low, high)
	}
}
