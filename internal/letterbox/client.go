// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Client asks one letterbox.
type Client struct {
	// At is its address, https://NAME-letterbox.ACCOUNT.workers.dev.
	At   string
	Keys *Keys
	HTTP *http.Client
	Now  func() time.Time
}

// Call asks once. Where the clocks are apart it asks once more by the clock
// there, and answers ErrClock with the answer when they are far apart.
func (c *Client) Call(ctx context.Context, a Ask) (*Got, error) { return nil, errNotYet }

// Test sends a letter the way a visitor of origin does, fetches it and has it
// deleted.
func (c *Client) Test(ctx context.Context, origin string) error { return errNotYet }

// ErrClock is that this computer's clock is wrong by Off.
type ErrClock struct{ Off time.Duration }

func (e ErrClock) Error() string {
	return fmt.Sprintf("the clock of this computer is wrong by about %s", e.Off.Round(time.Minute))
}
