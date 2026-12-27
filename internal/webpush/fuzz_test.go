// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"net"
	"net/url"
	"testing"
)

// Anybody may subscribe, so all of a subscription is a stranger's: the
// address is a push service's, over https and with no name in it, or it is
// refused, and what is encrypted for a key is read with that key or was
// refused too.
func FuzzSubscription(f *testing.F) {
	raw := bytes.Repeat([]byte{7}, 32)
	browser, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		f.Fatal(err)
	}
	public, secret := browser.PublicKey().Bytes(), []byte("sixteen bytes ok")
	msg, err := Encrypt(public, secret, []byte("hello"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add("https://fcm.googleapis.com/fcm/send/abc", public, secret, msg)
	f.Add("https://a@push.apple.com:443/", []byte{4}, []byte{}, msg[:21])
	f.Add("https://127.0.0.1/x#push.apple.com", public[:33], secret, []byte{})
	f.Add("https://push.apple.com.evil.example\\@push.apple.com/", public, secret, msg)
	f.Fuzz(func(t *testing.T, endpoint string, public, secret, body []byte) {
		resolve := func(context.Context, string) ([]net.IP, error) { return []net.IP{net.IPv4(203, 0, 113, 9)}, nil }
		if CheckEndpoint(context.Background(), endpoint, KnownServices, resolve, func(net.IP) string { return "" }) == nil {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "https" || u.User != nil || !Known(u.Hostname(), KnownServices) || net.ParseIP(u.Hostname()) != nil {
				t.Errorf("%q was taken: %+v %v", endpoint, u, err)
			}
		}
		if out, err := Encrypt(public, secret, body); err == nil && len(out) > RecordSize {
			t.Errorf("%d bytes were made of %d", len(out), len(body))
		}
		if out, err := Encrypt(browser.PublicKey().Bytes(), []byte("sixteen bytes ok"), body); err == nil {
			if back, err := Decrypt(browser, []byte("sixteen bytes ok"), out); err != nil || !bytes.Equal(back, body) {
				t.Errorf("%q came back as %q: %v", body, back, err)
			}
		}
		_, _ = Decrypt(browser, secret, body)
		_, _ = ParseKey(body)
		_, _ = VerifyToken(string(body), string(secret))
	})
}
