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
// client and the connector engine each had their own, and the connector's
// measured a date from the wall clock rather than its session's, took a
// negative number of seconds, and overflowed on a large one.
func RetryAfter(header string, now time.Time) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if s, err := strconv.ParseInt(header, 10, 64); err == nil && s >= 0 {
		return time.Duration(min(s, int64(math.MaxInt64/time.Second))) * time.Second, true
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0), true
	}
	return 0, false
}
