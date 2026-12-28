// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package fetch retrieves things from the internet without becoming a way to
// reach the inside of the network.
//
// # The bug this is built to not have
//
// "Import from a URL" is server-side request forgery with a friendly label. The
// server makes a request the user chose, from inside the network, with whatever
// the server can reach. On a cloud instance that includes the metadata endpoint
// at 169.254.169.254, which hands out credentials.
//
// The usual defence is to resolve the hostname, check the address against a
// deny list, and then make the request. Craft CMS shipped exactly that and it
// was bypassed, because the check and the request are two separate DNS lookups.
// An attacker returns a public address for the first and 169.254.169.254 for
// the second — DNS rebinding — and the validated address is not the one dialled.
//
// The fix is not a better list. It is to stop separating the check from the
// connection:
//
//	dialer.Control = func(network, address string, _ syscall.RawConn) error
//
// Control runs after the address is resolved and before the socket connects,
// with the exact address being dialled. There is no second lookup to poison,
// because there is no second lookup. Every connection this package makes goes
// through it, including the ones made for redirects, which is the other place
// validation is normally forgotten.
//
// # What else is refused
//
// Only https. A plain http URL is an unauthenticated channel where a network
// position rewrites what the site imports, and the whole point of importing is
// that the result gets published. Every other purpose is refused it too, each
// for its own reason (plainHTTP).
//
// Userinfo (https://user@host/) is refused rather than stripped, because
// parsers disagree about which part is the host and disagreeing is how a filter
// and a fetcher end up looking at different strings.
//
// Redirects are followed at most twice and revalidated each time. Not following
// them at all was tempting, but every CDN in existence redirects once, and a
// rule a correct source cannot satisfy is a rule people work around.
package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/quilzo/quilzo/internal/egress"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Limits bound what a fetch may cost. Zero values take the defaults.
type Limits struct {
	// MaxBytes caps the response body. A fetch with no ceiling is a way to
	// exhaust disk with one request.
	MaxBytes int64
	// Timeout bounds the whole exchange, not just the connection: a server
	// that sends one byte a second would otherwise hold the request open
	// indefinitely.
	Timeout time.Duration
	// MaxRedirects is how many hops are allowed. Each one is revalidated.
	MaxRedirects int
}

func (l Limits) withDefaults() Limits {
	if l.MaxBytes <= 0 {
		l.MaxBytes = 32 << 20 // 32 MiB
	}
	if l.Timeout <= 0 {
		l.Timeout = 20 * time.Second
	}
	if l.MaxRedirects < 0 {
		l.MaxRedirects = 0
	} else if l.MaxRedirects == 0 {
		l.MaxRedirects = 2
	}
	return l
}

// Result is what came back.
type Result struct {
	URL         string
	FinalURL    string
	Status      int
	ContentType string
	Body        []byte
	SHA256      string
	// Truncated says the body hit the ceiling. Reported rather than silently
	// returning a partial file, because a truncated PDF that validates is worse
	// than a refused one.
	Truncated bool
	// Header is the response's headers: a protocol that carries state in a
	// header (an MCP server's session) needs to read it.
	Header http.Header
}

// answered is the Result for a response, filled the same way by every
// method here.
//
// Each method used to build its Result by hand, and Get, PostForm and
// PostWithHeaders left the status out: a 200 came back as 0, and every
// caller that checked for 200 refused every answer that succeeded. One place
// that fills the status, the headers and the ceiling is one a method added
// later cannot leave a field out of.
func answered(raw, final string, resp *http.Response, body []byte, max int64) *Result {
	res := &Result{URL: raw, FinalURL: final, Status: resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"), Body: body, Header: resp.Header}
	if int64(len(body)) > max {
		res.Body, res.Truncated = body[:max], true
	}
	return res
}

// blocked lists the address ranges a fetch may never reach.
//
// Named individually rather than as "not public", because the interesting ones
// each have a story and a reader should be able to see why each is here.
var blocked = []struct {
	cidr string
	why  string
}{
	{"0.0.0.0/8", "this host"},
	{"10.0.0.0/8", "private (RFC 1918)"},
	{"100.64.0.0/10", "carrier-grade NAT (RFC 6598)"},
	{"127.0.0.0/8", "loopback — the server itself"},
	{"169.254.0.0/16", "link-local, which is where cloud metadata lives"},
	{"172.16.0.0/12", "private (RFC 1918)"},
	{"192.0.0.0/24", "IETF protocol assignments"},
	{"192.0.2.0/24", "documentation"},
	{"192.168.0.0/16", "private (RFC 1918)"},
	{"198.18.0.0/15", "benchmarking"},
	{"198.51.100.0/24", "documentation"},
	{"203.0.113.0/24", "documentation"},
	{"224.0.0.0/4", "multicast"},
	{"240.0.0.0/4", "reserved"},
	{"255.255.255.255/32", "broadcast"},

	{"::/128", "unspecified"},
	{"::1/128", "loopback — the server itself"},
	{"::/96", "IPv4-compatible, a v4 address written as v6"},
	{"64:ff9b::/96", "NAT64, which translates back to v4"},
	{"64:ff9b:1::/48", "NAT64 with a network's own prefix (RFC 8215)"},
	{"100::/64", "discard"},
	{"2001::/32", "Teredo, which tunnels to v4"},
	{"2001:db8::/32", "documentation"},
	{"2002::/16", "6to4, which tunnels to v4"},
	{"fc00::/7", "unique local — the v6 private range"},
	{"fe80::/10", "link-local"},
	{"fec0::/10", "site-local, the private range before unique local"},
	{"ff00::/8", "multicast"},
}

var blockedNets = func() []*net.IPNet {
	out := make([]*net.IPNet, 0, len(blocked))
	for _, b := range blocked {
		_, n, err := net.ParseCIDR(b.cidr)
		if err != nil {
			panic("fetch: bad CIDR " + b.cidr)
		}
		out = append(out, n)
	}
	return out
}()

// CheckIP reports why an address is refused, or empty if it is allowed.
//
// Exported so the reason can be surfaced to whoever pasted the URL. "Blocked"
// with no explanation makes people assume the tool is broken and go looking for
// a way around it.
func CheckIP(ip net.IP) string {
	if ip == nil {
		return "the address could not be parsed"
	}
	// An IPv4-mapped v6 address is a v4 target, so unmap it and let the v4
	// ranges below decide. This is why there is no ::ffff:0:0/96 entry in the
	// list: net.ParseCIDR normalises that prefix to a 4-byte network, which
	// truncates the /96 mask to its last four bytes — all zeroes — leaving
	// 0.0.0.0/0. The entry looked like it blocked v4-mapped addresses and in
	// fact blocked the entire IPv4 internet. A test asserting that a public
	// address is reachable is what caught it.
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for i, n := range blockedNets {
		if n.Contains(ip) {
			return fmt.Sprintf("%s is %s", ip, blocked[i].why)
		}
	}
	return ""
}

// reachable are the refused ranges a declaration may open for one
// destination: the networks an organisation's own services live on, and the
// host itself for a server running beside this one. Nothing else in the
// blocked list can be opened. Link-local is where cloud metadata hands out
// credentials, and the rest are not where anybody's server is.
var reachable = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
}

// Declarable reports why a range may not be declared reachable, or empty if
// it may. A range may be declared when it lies inside one private network
// or loopback; it is written as its first address, so what is read is what
// is opened.
func Declarable(p netip.Prefix) string {
	if !p.IsValid() {
		return "not a range"
	}
	if p.Addr().Is4In6() {
		return fmt.Sprintf("%s is an IPv4 range written as IPv6; write it as IPv4", p)
	}
	if p.Addr().Zone() != "" {
		return fmt.Sprintf("%s names an interface; write the range alone", p)
	}
	if m := p.Masked(); m != p {
		return fmt.Sprintf("%s does not start where its range does; write %s", p, m)
	}
	if inside(p) {
		return ""
	}
	for _, b := range blocked {
		n := netip.MustParsePrefix(b.cidr)
		if p.Overlaps(n) && !inside(n) {
			return fmt.Sprintf("%s takes in %s (%s), and nothing may reach it", p, b.cidr, b.why)
		}
	}
	for _, r := range reachable {
		if p.Overlaps(r) {
			return fmt.Sprintf("%s is wider than the private network %s; name the part your servers are in", p, r)
		}
	}
	return fmt.Sprintf("%s is public, and a public address needs no declaration", p)
}

// ParseReach reads ranges somebody declared reachable, each written as a
// range or as one address, and refuses any that Declarable does not
// accept. One reading for every place a range is declared, so what is
// checked when a range is set is what is opened when it is used.
func ParseReach(entries []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, r := range entries {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		p, err := netip.ParsePrefix(r)
		if err != nil {
			a, aerr := netip.ParseAddr(r)
			if aerr != nil {
				return nil, fmt.Errorf("%q is not a range; write it like 10.20.0.0/16, or one address", r)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if why := Declarable(p); why != "" {
			return nil, fmt.Errorf("%s", why)
		}
		out = append(out, p)
	}
	return out, nil
}

// inside reports a range lying wholly within one reachable range.
func inside(p netip.Prefix) bool {
	for _, r := range reachable {
		if r.Bits() <= p.Bits() && r.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

// Client fetches URLs.
type Client struct {
	// Purpose says which declared network purpose this client's connections
	// serve, so an offline deployment's refusal can name the feature that
	// wanted the connection rather than an address. Empty means import, which
	// is what an unattributed fetch is.
	Purpose string

	Limits Limits
	// Resolver is swappable so the tests can return a hostile answer without
	// needing a hostile DNS server.
	Resolver func(ctx context.Context, host string) ([]net.IP, error)
	// UserAgent identifies the fetch. Sites block anonymous fetchers, and a
	// blank agent is also a way to fetch things nobody can attribute.
	UserAgent string
	// Reach is the rule each address is held to, when it is not Public:
	// Within, for a client made for one destination somebody declared inside
	// the network. Nil is Public, as for every fetch somebody else chose the
	// address of.
	Reach Reach
	// Redirect, when set, is asked about every address a GET is sent on to,
	// after the address rules and before anything is requested there; an
	// error refuses the hop and ends the fetch. For a caller with a rule of
	// its own about hosts: the address rules say only that a host is public,
	// and a redirect is the site's choice of where the request, with its path
	// and its query, goes next. An agent that may read one host was sent to
	// any host by an open redirect on it, because only the first address and
	// the last were held to what it declared.
	Redirect func(next *url.URL) error
}

// checkIP is the client's rule.
func (c *Client) checkIP(ip net.IP) string {
	if c.Reach != nil {
		return c.Reach(ip)
	}
	return CheckIP(ip)
}

// New returns a Client with the defaults.
func New() *Client {
	return &Client{Limits: Limits{}.withDefaults(),
		UserAgent: "quilzo/1 (+content import)"}
}

// For returns a Client with the defaults, for one declared purpose
// (internal/egress), so an offline deployment's rules and its report name
// the feature that wanted the connection.
func For(purpose string) *Client {
	c := New()
	c.Purpose = purpose
	c.UserAgent = "quilzo/1 (+" + purpose + ")"
	return c
}

// GetWithToken is Get with a bearer credential attached.
//
// Separate from Get rather than a field on Client, because a credential that
// lives on the client is one that gets sent to whatever the next call happens
// to be pointed at — and this client follows redirects. Passing it per call
// keeps "which host receives this token" a decision at the call site.
//
// The redirect handling in Get revalidates every hop against the same address
// rules, so a peer cannot redirect a credentialed fetch onto the metadata
// endpoint. Go's own client drops the Authorization header across hosts.
func (c *Client) GetWithToken(ctx context.Context, raw, token string) (*Result, error) {
	return c.get(ctx, raw, func(req *http.Request) {
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Accept", "application/json")
	})
}

// GetAccepting fetches a URL asking for a particular content type.
//
// Present because a protocol can serve two different documents at one address
// and choose between them on Accept — which is exactly what ActivityPub does:
// the same URL is a web page for a person and an actor document for a server,
// and a fetch that does not ask gets the page. That failure is quiet and
// confusing, because the request succeeds and the body is simply the wrong
// thing.
//
// The same address rules apply as every other fetch; only the header differs.
func (c *Client) GetAccepting(ctx context.Context, raw, accept string) (*Result, error) {
	return c.get(ctx, raw, func(req *http.Request) {
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
	})
}

// GetSigned fetches a URL with a caller-supplied signature.
//
// For protocols where reading a public document requires proving who is
// asking. ActivityPub's authorized fetch is the case: a large part of the
// fediverse answers an unsigned request for an actor with 401, so the request
// made to verify somebody else's signature has to carry one of its own.
//
// The signing function runs after the request is built and before it is sent,
// so it signs exactly what will go on the wire. The same address rules apply
// as every other fetch.
func (c *Client) GetSigned(ctx context.Context, raw, accept string,
	sign func(*http.Request) error) (*Result, error) {

	var signErr error
	res, err := c.get(ctx, raw, func(req *http.Request) {
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if sign != nil {
			signErr = sign(req)
		}
	})
	if signErr != nil {
		return nil, fmt.Errorf("cannot sign the request: %w", signErr)
	}
	return res, err
}

// ValidateURL checks a URL before anything is dialled.
//
// This is the cheap first pass, and it is deliberately *not* the security
// boundary — that is Control, below. Doing it here as well means an obviously
// wrong URL gets a useful message rather than a connection error.
func ValidateURL(raw string) (*url.URL, error) {
	return (&Client{}).validateURL(raw)
}

// ValidateURL is the package's ValidateURL under this client's rules: the
// ranges declared for it, and its purpose's reason for refusing plain
// http. A caller that checks an address before handing it to a client
// checks it here, so the check and the connection cannot disagree.
func (c *Client) ValidateURL(raw string) (*url.URL, error) {
	return c.validateURL(raw)
}

// plainHTTP is why plain http is refused, in the words of what the
// connection is for.
//
// One sentence about importing served every purpose, so an identity
// provider's issuer at http://localhost was refused because "imported
// content gets published": somebody setting up sign-in, or a webhook, was
// told about a risk that was not theirs and nothing about the one that was.
func plainHTTP(purpose string) string {
	switch purpose {
	case "", "import":
		return "Imported content gets published, and over plain http anyone on the path chooses what you publish"
	case "sso":
		return "An identity provider's metadata and keys decide who signs in, and over plain http anyone " +
			"on the path chooses them, and with them signs in as anybody"
	case "trust":
		return "An issuer's keys decide whose tokens are accepted here, and over plain http anyone on the " +
			"path chooses them"
	case "webhook":
		return "A webhook carries what happened here, and over plain http anyone on the path reads it " +
			"and changes it"
	}
	return "Over plain http anyone on the path reads and changes what is sent and what comes back"
}

// validateURL is ValidateURL with this client's declared ranges open.
func (c *Client) validateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("that is not a URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("only https is allowed, not %q. %s", u.Scheme, plainHTTP(c.Purpose))
	}
	if u.User != nil {
		return nil, fmt.Errorf("a URL with credentials in it is refused. " +
			"Parsers disagree about which part of user@host is the host, and " +
			"a filter and a fetcher reading it differently is the bug")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("the URL has no host")
	}
	// A literal address skips DNS, so check it here too — Control will check it
	// again, but saying so now is a better error.
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		host = "127.0.0.1" // By RFC 6761, whatever a resolver says.
	}
	if ip := net.ParseIP(host); ip != nil {
		if why := c.checkIP(ip); why != "" {
			return nil, fmt.Errorf("refusing to fetch: %s", why)
		}
	}
	return u, nil
}

// Get fetches a URL.
func (c *Client) Get(ctx context.Context, raw string) (*Result, error) {
	return c.get(ctx, raw, nil)
}

// get is Get with a hook that decorates the request, so GetWithToken adds a
// header without a second copy of the address checks, the redirect
// revalidation and the body ceiling. Two copies of those is one copy that
// stops being revalidated.
func (c *Client) get(ctx context.Context, raw string, decorate func(*http.Request)) (*Result, error) {
	lim := c.Limits.withDefaults()
	u, err := c.validateURL(raw)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	client, err := c.httpClient(lim)
	if err != nil {
		return nil, err
	}
	hops := 0
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		hops++
		if hops > lim.MaxRedirects {
			return fmt.Errorf("too many redirects (%d); the source keeps "+
				"forwarding", hops)
		}
		if _, err := c.validateURL(req.URL.String()); err != nil {
			return fmt.Errorf("redirect to %s refused: %w", req.URL, err)
		}
		if c.Redirect != nil {
			if err := c.Redirect(req.URL); err != nil {
				return fmt.Errorf("redirect to %s refused: %w", req.URL, err)
			}
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "*/*")
	if decorate != nil {
		decorate(req)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapDialError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %d", u, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, lim.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", u, err)
	}
	if int64(len(body)) > lim.MaxBytes {
		return nil, fmt.Errorf("%s is larger than the %d byte limit", u, lim.MaxBytes)
	}

	sum := sha256.Sum256(body)
	res := answered(raw, resp.Request.URL.String(), resp, body, lim.MaxBytes)
	res.SHA256 = hex.EncodeToString(sum[:])
	return res, nil
}

// httpClient builds a client whose every connection passes the address check.
//
// One constructor for every request this package makes, so a method added later
// cannot quietly get an unchecked dialer.
func (c *Client) httpClient(lim Limits) (*http.Client, error) {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 10 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("refusing to dial %q", address)
			}
			ip := net.ParseIP(host)
			if why := c.checkIP(ip); why != "" {
				return fmt.Errorf("refusing to connect: %s", why)
			}
			return nil
		},
	}
	if c.Resolver != nil {
		dialer.Resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				return nil, fmt.Errorf("no resolver")
			},
		}
	}

	transport := &http.Transport{
		DialContext:           c.dialContext(dialer),
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DisableKeepAlives:     true,
		// One connection per fetch. Pooling would let a later fetch reuse a
		// socket opened for an earlier host, and the address that was validated
		// belongs to the first request.
		MaxIdleConns: 0,
	}

	return &http.Client{Transport: egress.Out(transport, func(host string) error {
		return errors.Join(egress.Allowed(c.purpose(), host), written(host, c.checkIP))
	})}, nil
}

// purpose is the declared reason this client reaches the network.
func (c *Client) purpose() string {
	if c.Purpose == "" {
		return "import"
	}
	return c.Purpose
}

// dialContext wires the resolver override in, when there is one, and puts the
// deployment's network mode in front of both.
//
// Two checks that answer different questions and both have to pass. This
// client's own rules say where a fetch may point -- no metadata endpoint, no
// internal range, every DNS answer checked rather than the first. The mode
// says whether this deployment reaches the network at all. An isolated
// deployment needs the second, and the second is not a special case of the
// first: a perfectly ordinary public address is exactly what it refuses.
func (c *Client) dialContext(d *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	purpose := c.purpose()
	if c.Resolver == nil {
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			if err := egress.Allowed(purpose, address); err != nil {
				return nil, err
			}
			return d.DialContext(ctx, network, address)
		}
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if err := egress.Allowed(purpose, address); err != nil {
			return nil, err
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := c.Resolver(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%s does not resolve", host)
		}
		// Every answer is checked, not just the first. A resolver returning one
		// public address and one internal one is the whole trick, and taking
		// the first would make the refusal depend on ordering.
		for _, ip := range ips {
			if why := c.checkIP(ip); why != "" {
				return nil, fmt.Errorf("refusing to connect: %s", why)
			}
		}
		return d.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
}

// unwrapDialError surfaces the refusal rather than the transport's wrapper,
// which buries it under "dial tcp: connect: ...".
func unwrapDialError(err error) error {
	msg := err.Error()
	if i := strings.Index(msg, "refusing to "); i >= 0 {
		return fmt.Errorf("%s", msg[i:])
	}
	return err
}

// PostForm sends a form to a URL, with the same connect-time address validation
// as Get.
//
// Separate from Get rather than a parameter on it, because the two have
// genuinely different risk: a POST to an attacker-chosen address can act rather
// than merely read. The same Control hook covers both, so there is no second
// path for somebody to forget.
func (c *Client) PostForm(ctx context.Context, raw string, form url.Values,
	username, password string) (*Result, error) {

	lim := c.Limits.withDefaults()
	u, err := c.validateURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	client, err := c.httpClient(lim)
	if err != nil {
		return nil, err
	}
	// Redirects are not followed on a POST. A redirected form submission
	// replays the body — including a client secret — to wherever the redirect
	// points, and a token endpoint has no legitimate reason to redirect.
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(),
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	if username != "" {
		req.SetBasicAuth(username, password)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapDialError(err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, lim.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	// A non-200 body is returned rather than discarded: OAuth error responses
	// are 400 with the reason inside, and swallowing them leaves the caller
	// with "it failed".
	return answered(raw, u.String(), resp, body, lim.MaxBytes), nil
}

// Post sends raw bytes, with the same connect-time address validation as Get.
//
// A third method rather than options on the others, and all three build their
// client from one constructor — so the check cannot be missed by adding a
// method, which is the way a defence like this normally gets a hole.
func (c *Client) Post(ctx context.Context, raw string, body []byte,
	contentType string) (*Result, error) {

	h := map[string]string{}
	if contentType != "" {
		h["Content-Type"] = contentType
	}
	return c.PostWithHeaders(ctx, raw, body, h)
}

// PostWithHeaders is Post with headers, and reads the response.
//
// The MCP client needs both at once: a JSON-RPC call carries an Authorization
// header and the answer is the point. PostSigned has the headers and discards
// the body — it is for webhooks, where the receiver's reply is not wanted.
//
// Any 2xx is an answer, reported with its status; anything else is an error
// carrying the start of what the receiver said. Only 200 used to count, and a
// receiver that succeeds with nothing to say answers 204: Discord does, to
// every webhook, so every staff notice sent there was recorded as failed after
// it had arrived.
//
// Post now delegates here rather than the two keeping their own copy of the
// address validation, the redirect refusal, the timeout and the body ceiling.
// A defence with two implementations is a defence with one implementation that
// stops being maintained.
func (c *Client) PostWithHeaders(ctx context.Context, raw string, body []byte,
	headers map[string]string) (*Result, error) {

	lim := c.Limits.withDefaults()
	u, err := c.validateURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	client, err := c.httpClient(lim)
	if err != nil {
		return nil, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(),
		bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapDialError(err)
	}
	defer resp.Body.Close()

	out, err := io.ReadAll(io.LimitReader(resp.Body, lim.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s returned %d: %s", u, resp.StatusCode,
			strings.TrimSpace(string(out[:min(len(out), 200)])))
	}
	return answered(raw, u.String(), resp, out, lim.MaxBytes), nil
}

// Do makes one request with any method and reports the status rather than
// judging it, for APIs whose answers are 201, 202 and 204 as often as 200:
// stream management under OpenID Shared Signals, for one. The address rules,
// limits and refusal to follow redirects are those of every other call here;
// a redirect is returned as its status, never followed with the body and
// headers on board.
func (c *Client) Do(ctx context.Context, method, raw string, body []byte,
	headers map[string]string) (*Result, error) {

	lim := c.Limits.withDefaults()
	u, err := c.validateURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	client, err := c.httpClient(lim)
	if err != nil {
		return nil, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapDialError(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, lim.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	return answered(raw, u.String(), resp, out, lim.MaxBytes), nil
}

// PostSigned sends a body with caller-supplied headers, through the same
// connect-time address check as everything else here.
//
// Used for webhooks, where the headers carry a signature the receiver checks.
// The status is returned rather than turned into an error, because a webhook
// caller needs to distinguish a 4xx that will never succeed from a 5xx worth
// retrying — and an error type cannot carry that without being unwrapped.
func (c *Client) PostSigned(ctx context.Context, raw string, body []byte,
	headers map[string]string) (*Result, error) {

	lim := c.Limits.withDefaults()
	u, err := c.validateURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	client, err := c.httpClient(lim)
	if err != nil {
		return nil, err
	}
	// Redirects are not followed. A redirected webhook replays a signed body to
	// wherever the redirect points, and a receiver has no reason to redirect.
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(),
		bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapDialError(err)
	}
	defer resp.Body.Close()
	// The response body is read and discarded up to a small limit, so a
	// receiver cannot make this hold memory by answering with a stream.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	return answered(raw, u.String(), resp, nil, lim.MaxBytes), nil
}

// DoChecked sends an already-built request through the same address-checked,
// no-redirect transport every other outbound call uses, and reports the status.
//
// # Why a request-accepting primitive exists at all
//
// The signed-POST helpers here build the request themselves, which is right
// for a webhook whose body and headers are all this package knows. Federation
// delivery is different: the request is signed by the caller, because the
// signature must cover a Content-Digest the caller computed, and re-building
// the request here would either drop that signature or re-sign a body this
// package would have to be handed anyway. So the caller signs, and this runs
// the finished request — through the same dialer, so the one connect-time
// address check is not bypassed by the one caller that builds its own request.
//
// Redirects are refused for the same reason PostSigned refuses them: a
// redirect would replay a signed body at an address the signature never named.
//
// The request is held to the client's timeout, whatever context it came
// with. It used to run with none: the deliverer builds its request with the
// background context, so a follower whose inbox sent its headers and then a
// byte every few minutes held the one delivery loop, and every follower after
// it and every later post waited for good.
func (c *Client) DoChecked(req *http.Request) (int, error) {
	lim := c.Limits.withDefaults()
	if _, err := c.validateURL(req.URL.String()); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(req.Context(), lim.Timeout)
	defer cancel()
	req = req.WithContext(ctx)
	client, err := c.httpClient(lim)
	if err != nil {
		return 0, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, unwrapDialError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}
