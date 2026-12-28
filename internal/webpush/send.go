// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webpush

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Subscription is what a browser gave the site to be sent notifications:
// its push service's address for it, and its keys.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	// P256dh is the browser's public key and Auth its authentication
	// secret, base64url, as PushSubscription.toJSON gives them.
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
	// Since is when it was given.
	Since time.Time `json:"since"`
	// Session names the session somebody asked in to be reminded of what is
	// theirs in an app, and only that is sent with it: not what a person
	// sends everybody. It says nothing once they have signed out.
	Session string `json:"session,omitempty"`
	// Only is a browser that asked for those and not for what a person sends
	// everybody.
	Only bool `json:"only,omitempty"`
}

// Check says whether a subscription is one a message can be encrypted to:
// a key that is a P-256 point and a secret of 16 bytes. Where it may be
// sent is CheckEndpoint's.
func (s Subscription) Check() error {
	pub, err := b64.DecodeString(s.P256dh)
	if err != nil {
		return errors.New("the subscription's key is not base64url")
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return errors.New("the subscription's key is not a P-256 point")
	}
	auth, err := b64.DecodeString(s.Auth)
	if err != nil || len(auth) != 16 {
		return errors.New("the subscription's secret is not 16 bytes")
	}
	return nil
}

// MaxEndpoint is the longest address taken for a push service.
const MaxEndpoint = 2048

// Resolver is how a host's addresses are looked up.
type Resolver func(ctx context.Context, host string) ([]net.IP, error)

// KnownServices are the push services the browsers' makers run, as the
// host names their addresses end in: Chrome's and the browsers built on it
// (Firebase Cloud Messaging), Firefox's (two names), Safari's, and Edge's
// on Windows (the Windows Notification Service). A browser subscribes
// with whichever its maker runs, so these are where a real subscription
// points; quilzo config set app.push.services adds another, such as a
// push service of a company's own.
var KnownServices = []string{
	"googleapis.com",
	"push.services.mozilla.com",
	"mozaws.net",
	"push.apple.com",
	"notify.windows.com",
}

// Known says whether host is one of services or a name under one.
func Known(host string, services []string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, s := range services {
		s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
		if s != "" && (host == s || strings.HasSuffix(host, "."+s)) {
			return true
		}
	}
	return false
}

// CheckEndpoint says whether an address is one this program sends to: an
// https address on one of services (KnownServices and what the site adds)
// whose every address is public, as reach (the fetch package's rule,
// fetch.CheckIP) judges each.
//
// Anybody may subscribe, so anybody may name the address: one on this
// machine or its network is somebody using the site to reach what it can
// reach, and one on somebody else's server, subscribed a thousand times,
// is somebody using each notification the site sends to post to that
// server a thousand times. Only a push service takes a subscription.
func CheckEndpoint(ctx context.Context, endpoint string, services []string, resolve Resolver, reach func(net.IP) string) error {
	if len(endpoint) > MaxEndpoint {
		return fmt.Errorf("the push service's address is %d characters, and the most taken is %d", len(endpoint), MaxEndpoint)
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return errors.New("the push service's address is not an address")
	}
	if u.Scheme != "https" {
		return fmt.Errorf("the push service's address is %s, and only https is sent to", u.Scheme)
	}
	if u.User != nil {
		return errors.New("the push service's address carries a name and password")
	}
	host := u.Hostname()
	if !Known(host, services) {
		return fmt.Errorf("%s is not a push service this site sends to", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if why := reach(ip); why != "" {
			return fmt.Errorf("the push service's address is %s: %s", host, why)
		}
		return nil
	}
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, err := resolve(ctx, host)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("the push service %s does not resolve", host)
	}
	for _, ip := range ips {
		if why := reach(ip); why != "" {
			return fmt.Errorf("the push service %s is at %s: %s", host, ip, why)
		}
	}
	return nil
}

// Message is a notification: a title, a line, and the site's own page it
// opens. It is sent as JSON, which the site's service worker reads.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Without is the subscription with its owner's reminders stopped, or nil when
// it was for nothing else.
func (s Subscription) Without() *Subscription {
	if s.Only {
		return nil
	}
	s.Session = ""
	return &s
}

// Outcome is what became of one message.
type Outcome int

const (
	// Delivered is a message the push service took.
	Delivered Outcome = iota
	// Gone is a subscription the push service says is no more (404 or
	// 410): it is dropped, and nothing is sent to it again.
	Gone
	// Failed is a message that was not taken, this time.
	Failed
)

// Post sends a body to an address with headers and says what status came
// back. The program's is the fetch package's client for the web-push
// purpose, which holds every connection to the address rules and the
// deployment's network mode.
type Post func(ctx context.Context, url string, body []byte, headers map[string]string) (int, error)

// Sender sends messages, as the site.
type Sender struct {
	Key *Key
	// Subject is who sends, for the push service: the site's https
	// address, or a mailto: address.
	Subject string
	Post    Post
	// Check is asked about each address before anything is sent there;
	// nil is CheckEndpoint with the system's resolver and reach.
	Check func(ctx context.Context, endpoint string) error
	// TTL is how long a push service keeps a message for a browser that
	// is not there; a day when zero.
	TTL time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Send encrypts m for sub and posts it.
func (s *Sender) Send(ctx context.Context, sub Subscription, m Message) (Outcome, error) {
	if s.Check == nil {
		return Failed, errors.New("no rule says where a notification may go")
	}
	if err := s.Check(ctx, sub.Endpoint); err != nil {
		return Failed, err
	}
	if err := sub.Check(); err != nil {
		return Failed, err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return Failed, err
	}
	pub, _ := b64.DecodeString(sub.P256dh)
	auth, _ := b64.DecodeString(sub.Auth)
	body, err := Encrypt(pub, auth, payload)
	if err != nil {
		return Failed, err
	}
	u, _ := url.Parse(sub.Endpoint)
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	vapid, err := s.Key.Authorization(u.Scheme+"://"+u.Host, s.Subject, now().Add(12*time.Hour))
	if err != nil {
		return Failed, err
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	status, err := s.Post(ctx, sub.Endpoint, body, map[string]string{
		"Content-Type":     "application/octet-stream",
		"Content-Encoding": "aes128gcm",
		"TTL":              strconv.Itoa(int(ttl.Seconds())),
		"Urgency":          "normal",
		"Authorization":    vapid,
	})
	switch {
	case err != nil:
		return Failed, err
	case status == 404 || status == 410:
		return Gone, nil
	case status >= 200 && status < 300:
		return Delivered, nil
	}
	return Failed, fmt.Errorf("the push service answered %d", status)
}

// PagePath is a page's address made safe to open from a notification: a
// path on the site, or "" for one that is not.
func PagePath(page string) (string, error) {
	page = strings.TrimSpace(page)
	if page == "" {
		return "", nil
	}
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(page, "//") {
		return "", fmt.Errorf("%q is not a page of this site; give its path, like /opening-hours", page)
	}
	return u.RequestURI(), nil
}
