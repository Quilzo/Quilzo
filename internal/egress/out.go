// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package egress

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Out is how a request leaves this program: over the transport it is given,
// which opens its connections itself and checks each address as it does.
// refuses is asked nothing here.
func Out(t *http.Transport, _ func(host string) error) http.RoundTripper { return t }

func dialOut(ctx context.Context, network, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: 15 * time.Second}
	return d.DialContext(ctx, network, address)
}
