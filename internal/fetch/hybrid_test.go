// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/egress"
)

// Every connection asks first for a key that a recording does not give away
// to a quantum computer later. The language does that by itself, and one
// innocent line, such as a list of curves, would switch it off without a word.
func TestAConnectionAsksForAQuantumSafeKeyFirst(t *testing.T) {
	for name, c := range map[string]*http.Client{
		"egress":   egress.Client("assistant", 5*time.Second),
		"speaking": Speaking("assistant", Anywhere, 5*time.Second),
	} {
		asked := make(chan []tls.CurveID, 4)
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			asked <- h.SupportedCurves
			return nil, nil
		}}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		// The certificate is nobody's, so this fails, after it has asked.
		if resp, err := c.Get(srv.URL); err == nil {
			resp.Body.Close()
			t.Errorf("%s: a certificate of nobody's was taken", name)
		}
		select {
		case kinds := <-asked:
			if len(kinds) == 0 || kinds[0] != tls.X25519MLKEM768 {
				t.Errorf("%s asks for %v", name, kinds)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s never asked", name)
		}
		srv.Close()
	}
}
