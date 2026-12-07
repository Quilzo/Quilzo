// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package wilson is the 95% Wilson score interval for a rate: right of n.
//
// The share right is what was seen; the interval is what it says. It is
// honest at 0% and 100%, where a small sample most needs one: 29 of 30 is
// 97%, and all that says with 95% confidence is at least 83%. A detection
// rule's precision and a decider's accuracy alone are both read through
// it.
package wilson

import "math"

// z is the normal quantile for 95% on both sides.
const z = 1.959963984540054

// Interval is the 95% Wilson score interval for right of n; 0 to 1 when
// nothing was seen.
func Interval(right, n int) (low, high float64) {
	if n <= 0 {
		return 0, 1
	}
	p := float64(min(max(right, 0), n)) / float64(n)
	nn := float64(n)
	denom := 1 + z*z/nn
	centre := p + z*z/(2*nn)
	margin := z * math.Sqrt(p*(1-p)/nn+z*z/(4*nn*nn))
	return math.Max(0, (centre-margin)/denom), math.Min(1, (centre+margin)/denom)
}

// Low is the interval's lower bound: the least the rate can be, with 95%
// confidence, on what was seen. Zero when nothing was.
func Low(right, n int) float64 {
	if n <= 0 {
		return 0
	}
	low, _ := Interval(right, n)
	return low
}
