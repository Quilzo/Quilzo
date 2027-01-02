// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"crypto/tls"
	"net"
	"testing"
	"time"
)

// The mail relay is asked first for a key that a recording does not give away
// to a quantum computer later, as every other connection is.
func TestTheRelayIsAskedForAQuantumSafeKeyFirst(t *testing.T) {
	here, there := net.Pipe()
	defer here.Close()
	defer there.Close()
	for _, c := range []net.Conn{here, there} {
		if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	asked := make(chan []tls.CurveID, 1)
	go func() {
		_ = tls.Server(there, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			asked <- h.SupportedCurves
			return nil, nil
		}}).Handshake()
		there.Close()
	}()
	if _, _, err := (Mailer{}).encrypted(here, "relay.example", "465"); err == nil {
		t.Error("a relay with no certificate was taken")
	}
	select {
	case kinds := <-asked:
		if len(kinds) == 0 || kinds[0] != tls.X25519MLKEM768 {
			t.Errorf("the relay is asked for %v", kinds)
		}
	case <-time.After(5 * time.Second):
		t.Error("the relay was never asked")
	}
}
