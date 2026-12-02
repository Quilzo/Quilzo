// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RetryAfter is how long a far side asked to be left before it is tried
// again, from a Retry-After header in either of its forms (RFC 9110
// 10.2.3): a number of seconds, or an HTTP date measured from now, which a
// date gone by makes nothing. It reports false for a header that is
// neither.
//
// The one reading of the header for every client here: the MCP and REST
// client, the connector engine and the webhook sender each had their own,
// and the connector's measured a date from the wall clock rather than its
// session's, took a negative number of seconds, and overflowed on a large
// one.
func RetryAfter(header string, now time.Time) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if strings.Trim(header, "0123456789") == "" {
		// Digits: seconds, and too many of them for a Duration is a very
		// long time, not a header that says nothing.
		s, err := strconv.ParseInt(header, 10, 64)
		if err != nil || s > int64(math.MaxInt64/time.Second) {
			return time.Duration(math.MaxInt64/time.Second) * time.Second, true
		}
		return time.Duration(s) * time.Second, true
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0), true
	}
	return 0, false
}
