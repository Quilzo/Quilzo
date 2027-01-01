// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// HoursOf works the opening hours out, day by day.
func HoursOf(s *booking.Setup, closed []string, rev int64, now time.Time) (*Hours, error) {
	return nil, errNotYet
}
