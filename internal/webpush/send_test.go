// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webpush

import (
	"context"
	"errors"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// public is the address rule the program uses, as far as these tests need
// it: loopback and private ranges are not public.
func public(ip net.IP) string {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return "not a public address"
	}
	return ""
}

// Only an https address on a host whose every address is public is a push
// service this sends to.
func TestOnlyPublicHTTPSEndpointsAreTaken(t *testing.T) {
	resolve := func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "push.example.net":
			return []net.IP{net.ParseIP("203.0.113.7")}, nil
		case "inside.example.net":
			return []net.IP{net.ParseIP("203.0.113.8"), net.ParseIP("10.0.0.5")}, nil
		}
		return nil, errors.New("no such host")
	}
	ctx := context.Background()
	services := append(KnownServices, "push.example.net", "inside.example.net", "nowhere.example.net", "127.0.0.1", "::1")
	if err := CheckEndpoint(ctx, "https://push.example.net/wp/abc", services, resolve, public); err != nil {
		t.Errorf("a public push service is refused: %v", err)
	}
	for endpoint, want := range map[string]string{
		"http://push.example.net/wp/abc":                               "only https",
		"https://inside.example.net/wp/abc":                            "10.0.0.5",
		"https://127.0.0.1/wp/abc":                                     "127.0.0.1",
		"https://[::1]/wp/abc":                                         "::1",
		"https://u:p@push.example.net/wp":                              "name and password",
		"https://nowhere.example.net/wp":                               "does not resolve",
		"https://push.example.net/" + strings.Repeat("a", MaxEndpoint): "characters",
	} {
		err := CheckEndpoint(ctx, endpoint, services, resolve, public)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.60s: %v, want %q", endpoint, err, want)
		}
	}
}

// A subscription is taken only on a push service: the browsers' makers',
// or one the site names, with the names under it. Somebody else's server,
// however public, is not one, so subscribing it a thousand times does not
// make the site post to it a thousand times.
func TestOnlyAPushServiceTakesASubscription(t *testing.T) {
	resolve := func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("203.0.113.7")}, nil }
	ctx := context.Background()
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/abc:def",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/QGk3",
		"https://wns2-par02p.notify.windows.com/w/?token=abc",
		"https://FCM.googleapis.com./fcm/send/abc",
	} {
		if err := CheckEndpoint(ctx, endpoint, KnownServices, resolve, public); err != nil {
			t.Errorf("a browser's push service is refused: %s: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{
		"https://victim.example/api/orders",
		"https://googleapis.com.victim.example/x",
		"https://evilgoogleapis.com/x",
		"https://push.apple.com.example/x",
		"https://203.0.113.7/x",
	} {
		if err := CheckEndpoint(ctx, endpoint, KnownServices, resolve, public); err == nil ||
			!strings.Contains(err.Error(), "not a push service") {
			t.Errorf("%s was taken as a push service: %v", endpoint, err)
		}
	}
	also := append(KnownServices, "push.example.org")
	if err := CheckEndpoint(ctx, "https://eu.push.example.org/up/abc", also, resolve, public); err != nil {
		t.Errorf("a push service the site names is refused: %v", err)
	}
	if err := CheckEndpoint(ctx, "https://example.org/up/abc", also, resolve, public); err == nil {
		t.Error("the name above a push service the site names was taken")
	}
}

// A sender refuses what its rule refuses before anything is posted, and
// says Gone for a push service's 404 and 410.
func TestASenderSaysWhatBecameOfAMessage(t *testing.T) {
	k, _ := NewKey()
	sub := Subscription{Endpoint: "https://push.example.net/wp/abc",
		P256dh: "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		Auth:   "BTBZMqHH6r4Tts7J_aSIgg"}
	posted := 0
	status := 201
	s := &Sender{Key: k, Subject: "https://shop.example", Now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		Check: func(ctx context.Context, e string) error {
			if strings.Contains(e, "inside") {
				return errors.New("not public")
			}
			return nil
		},
		Post: func(_ context.Context, url string, body []byte, h map[string]string) (int, error) {
			posted++
			if h["Content-Encoding"] != "aes128gcm" || h["TTL"] != "86400" || !strings.HasPrefix(h["Authorization"], "vapid t=") {
				t.Errorf("headers %v", h)
			}
			return status, nil
		}}
	for want, code := range map[Outcome]int{Delivered: 201, Gone: 410, Failed: 500} {
		status = code
		if got, _ := s.Send(context.Background(), sub, Message{Title: "Hi"}); got != want {
			t.Errorf("%d: outcome %d, want %d", code, got, want)
		}
	}
	status = 404
	if got, _ := s.Send(context.Background(), sub, Message{Title: "Hi"}); got != Gone {
		t.Errorf("404 is not gone")
	}
	before := posted
	bad := sub
	bad.Endpoint = "https://inside.example.net/x"
	if got, err := s.Send(context.Background(), bad, Message{Title: "Hi"}); got != Failed || err == nil || posted != before {
		t.Errorf("an address the rule refuses was posted to: %v", err)
	}
	bad = sub
	bad.Auth = "short"
	if _, err := s.Send(context.Background(), bad, Message{Title: "Hi"}); err == nil || posted != before {
		t.Errorf("a subscription with a bad secret was posted to")
	}
}

// What the directory keeps is one file each, readable by its owner only,
// named by nothing of the address; removing one removes its file.
func TestTheDirectoryKeepsOneFileEach(t *testing.T) {
	d := Dir{Path: t.TempDir() + "/push"}
	if n, err := d.Count(); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	a := Subscription{Endpoint: "https://push.example.net/a", P256dh: "x", Auth: "y", Since: time.Unix(1, 0)}
	b := Subscription{Endpoint: "https://push.example.net/b", P256dh: "x", Auth: "y", Since: time.Unix(2, 0)}
	for _, s := range []Subscription{b, a, a} {
		if err := d.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	all, err := d.All()
	if err != nil || len(all) != 2 || all[0].Endpoint != a.Endpoint {
		t.Fatalf("%+v %v", all, err)
	}
	info, err := os.Stat(d.file(a.Endpoint))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 || strings.Contains(info.Name(), "push.example") {
		t.Errorf("%v %v", info, err)
	}
	if was, err := d.Remove(a.Endpoint); !was || err != nil {
		t.Errorf("%v %v", was, err)
	}
	if was, _ := d.Remove(a.Endpoint); was {
		t.Error("removed twice")
	}
	if n, _ := d.Count(); n != 1 {
		t.Errorf("%d left", n)
	}
}
