// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Discovery: who authorises a remote MCP server, read from what the server
// publishes, as the MCP authorization specification asks.
//
//  1. The server's protected-resource metadata (RFC 9728): from the
//     resource_metadata the 401 it answers an unauthenticated request with
//     names, or the well-known address for it.
//  2. That metadata's authorization server, and its own metadata
//     (RFC 8414, or OpenID Connect discovery).
//  3. PKCE with S256 required: a server that does not say it supports it
//     is refused, since a code without it is a code anybody who sees it
//     can use.
//  4. A client id: one given, or registered there (RFC 7591) as a public
//     client, which PKCE alone protects, or, where the server takes no
//     registrations and takes Client ID Metadata Documents, the address
//     of this installation's own (ClientDocument), which is the only
//     way another Quilzo's authorization server registers anybody.
//
// Every address is https and every answer is bounded; the resource
// indicator (RFC 8707) goes on every authorization and token request, so a
// token is for this server and no other.

// Getter fetches one address and says how it answered.
type Getter func(ctx context.Context, url string) (status int, header http.Header, body []byte, err error)

// JSONPoster posts a JSON body and returns the answer.
type JSONPoster func(ctx context.Context, url string, body []byte) (status int, answer []byte, err error)

// Discovered is what a protected resource and its authorization server
// say.
type Discovered struct {
	Resource     string   `json:"resource"`
	Issuer       string   `json:"issuer"`
	AuthURL      string   `json:"authorization_endpoint"`
	TokenURL     string   `json:"token_endpoint"`
	RevokeURL    string   `json:"revocation_endpoint,omitempty"`
	RegisterURL  string   `json:"registration_endpoint,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	MetadataDocs bool     `json:"client_id_metadata_document_supported,omitempty"`
	// WantsSecret says its token endpoint takes no public client, so a
	// registration there comes with a secret to keep.
	WantsSecret bool `json:"wants_secret,omitempty"`
}

// ErrOpen is a server that answers without anybody signing in, and ErrKey
// one that wants something and publishes no way to sign in for it: a key,
// which its own settings give.
var (
	ErrOpen = errors.New("it answers without anybody signing in")
	ErrKey  = errors.New("it takes a key of its own, and says no way to sign in for one")
)

var (
	reResourceMetadata = lazyre.New(`resource_metadata="([^"]+)"`)
	reChallengeScope   = lazyre.New(`[ ,]scope="([^"]+)"`)
)

// server is an authorization server's published metadata.
type server struct {
	Issuer      string   `json:"issuer"`
	Auth        string   `json:"authorization_endpoint"`
	Token       string   `json:"token_endpoint"`
	Revoke      string   `json:"revocation_endpoint"`
	Register    string   `json:"registration_endpoint"`
	Methods     []string `json:"code_challenge_methods_supported"`
	AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
	Scopes      []string `json:"scopes_supported"`
	ClientIDDoc bool     `json:"client_id_metadata_document_supported"`
}

// Discover reads who authorises the resource at resourceURL. ask, when
// given, makes the first request of the protocol the resource speaks, for a
// server that says who authorises it only when asked something: most take a
// GET as a stream they do not offer, and answer it 405.
func Discover(ctx context.Context, get, ask Getter, resourceURL string) (Discovered, error) {
	res, err := url.Parse(resourceURL)
	if err != nil || res.Scheme != "https" || res.Host == "" || res.User != nil {
		return Discovered{}, fmt.Errorf("%q is not an https address of a server", resourceURL)
	}
	res.Fragment, res.RawQuery = "", ""
	address := strings.TrimRight(res.String(), "/")

	// Where its metadata is: what its 401 says, or the well-known address.
	prmURL, wanted, refused, answered := "", "", false, false
	for _, try := range []Getter{get, ask} {
		if try == nil || refused {
			continue
		}
		status, h, _, err := try(ctx, address)
		if err != nil {
			continue
		}
		answered = status == http.StatusOK
		if status != http.StatusUnauthorized {
			continue
		}
		refused = true
		challenge := h.Get("WWW-Authenticate")
		if m := reResourceMetadata.FindStringSubmatch(challenge); m != nil {
			prmURL = m[1]
		}
		if m := reChallengeScope.FindStringSubmatch(challenge); m != nil {
			wanted = m[1]
		}
	}
	told := prmURL != ""
	if !told {
		prmURL = wellKnown(res, "oauth-protected-resource")
	}
	if err := checkEndpoint(prmURL); err != nil {
		return Discovered{}, fmt.Errorf("its protected-resource metadata: %w", err)
	}
	var prm struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
		Scopes   []string `json:"scopes_supported"`
	}
	resource, issuer := address, ""
	if err := getJSON(ctx, get, prmURL, &prm); err != nil {
		if told {
			return Discovered{}, fmt.Errorf("its protected-resource metadata at %s: %w", prmURL, err)
		}
		if answered && !refused {
			return Discovered{}, ErrOpen
		}
		// A server of the protocol's first revision with sign-in is its own
		// authorization server, at its own origin, and publishes nothing of
		// the resource. Only that: its metadata has to be for that origin,
		// as any other's has to be for its issuer.
		issuer = res.Scheme + "://" + res.Host
	} else {
		// The metadata is for the resource asked about, not another (RFC
		// 9728 section 3.3): one server cannot speak for somebody else's. A
		// server may name itself by its origin, or by a path its address is
		// under, which is still itself.
		resource = strings.TrimRight(prm.Resource, "/")
		if !covers(resource, address) {
			return Discovered{}, fmt.Errorf("its metadata is for %q, not %q", clip(prm.Resource, 120), address)
		}
		if len(prm.Servers) == 0 {
			return Discovered{}, errors.New("its metadata names no authorization server")
		}
		issuer = strings.TrimRight(prm.Servers[0], "/")
	}
	is, err := url.Parse(issuer)
	if err != nil || is.Scheme != "https" || is.Host == "" {
		return Discovered{}, fmt.Errorf("its authorization server %q is not an https address", clip(issuer, 120))
	}

	as, err := authorizer(ctx, get, is, issuer)
	if err != nil {
		if prm.Resource == "" && refused {
			return Discovered{}, ErrKey
		}
		return Discovered{}, err
	}
	if !slices.Contains(as.Methods, "S256") {
		return Discovered{}, fmt.Errorf("%s does not say it supports PKCE with S256, which this requires", issuer)
	}
	for _, e := range []struct{ name, raw string }{{"authorization", as.Auth}, {"token", as.Token}} {
		if err := checkEndpoint(e.raw); err != nil {
			return Discovered{}, fmt.Errorf("its %s endpoint: %w", e.name, err)
		}
	}
	d := Discovered{Resource: resource, Issuer: issuer, AuthURL: as.Auth, TokenURL: as.Token, MetadataDocs: as.ClientIDDoc}
	if as.Revoke != "" && checkEndpoint(as.Revoke) == nil {
		d.RevokeURL = as.Revoke
	}
	if as.Register != "" && checkEndpoint(as.Register) == nil {
		d.RegisterURL = as.Register
	}
	d.WantsSecret = len(as.AuthMethods) > 0 && !slices.Contains(as.AuthMethods, "none") &&
		slices.Contains(as.AuthMethods, "client_secret_post")
	// What to ask for: what the server said it wants when it refused, or
	// else what the resource lists. An authorization server's own list is
	// of everything it does for everybody, and is read only when neither
	// says anything.
	scopes := strings.Fields(wanted)
	if len(scopes) == 0 {
		scopes = prm.Scopes
	}
	if len(scopes) == 0 {
		scopes = as.Scopes
	} else if slices.Contains(as.Scopes, "offline_access") {
		// And to stay connected, where that has a scope of its own.
		scopes = append(slices.Clone(scopes), "offline_access")
	}
	for _, s := range scopes {
		if reScope.MatchString(s) && len(d.Scopes) < 32 && !slices.Contains(d.Scopes, s) {
			d.Scopes = append(d.Scopes, s)
		}
	}
	return d, nil
}

// covers reports whether a resource is the server at address: the same
// origin, and the same path or one the address is under.
func covers(resource, address string) bool {
	r, err := url.Parse(resource)
	if err != nil || r.User != nil || r.RawQuery != "" || r.Fragment != "" {
		return false
	}
	a, err := url.Parse(address)
	if err != nil || r.Scheme != a.Scheme || !strings.EqualFold(r.Host, a.Host) {
		return false
	}
	under := strings.TrimRight(r.Path, "/")
	return a.Path == under || strings.HasPrefix(a.Path, under+"/")
}

// authorizer reads an authorization server's metadata from where it may be:
// the well-known address of its issuer, OpenID's two, and the origin's own,
// where a server with one issuer publishes it whatever the issuer's path.
// Wherever it was found, it has to be that issuer's (RFC 8414 section 3.3).
func authorizer(ctx context.Context, get Getter, is *url.URL, issuer string) (server, error) {
	var last error
	origin := &url.URL{Scheme: is.Scheme, Host: is.Host}
	seen := map[string]bool{}
	for _, u := range []string{wellKnown(is, "oauth-authorization-server"), wellKnown(is, "openid-configuration"),
		issuer + "/.well-known/openid-configuration", wellKnown(origin, "oauth-authorization-server")} {
		if seen[u] {
			continue
		}
		seen[u] = true
		var as server
		if err := getJSON(ctx, get, u, &as); err != nil {
			last = err
			continue
		}
		if strings.TrimRight(as.Issuer, "/") != issuer {
			last = fmt.Errorf("the authorization server's metadata is for %q, not %q", clip(as.Issuer, 120), issuer)
			continue
		}
		return as, nil
	}
	return server{}, fmt.Errorf("the authorization server %s publishes no metadata: %w", issuer, last)
}

// wellKnown is a well-known address for a URL with a path: inserted
// between the host and the path (RFC 8414 section 3.1, RFC 9728 3.1).
func wellKnown(u *url.URL, name string) string {
	path := strings.TrimRight(u.EscapedPath(), "/")
	return "https://" + u.Host + "/.well-known/" + name + path
}

func getJSON(ctx context.Context, get Getter, u string, into any) error {
	if err := checkEndpoint(u); err != nil {
		return err
	}
	status, _, body, err := get(ctx, u)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("answered %d", status)
	}
	if len(body) > 64<<10 {
		return errors.New("answered more than metadata is")
	}
	if err := json.Unmarshal(body, into); err != nil {
		return errors.New("did not answer in JSON")
	}
	return nil
}

// Registered is what registering gave: the client id, and a secret where the
// server takes no client without one.
type Registered struct {
	ClientID, Secret string
}

// Register registers this installation at an authorization server that takes
// registrations (RFC 7591): as a public client, which PKCE protects, or,
// where the server's token endpoint takes none, as one with a secret, which
// the caller keeps sealed. A server may register an app as something else
// than was asked (RFC 7591 3.2.1), and what it says it did is what is used:
// a secret it means to be asked with is kept, and one beside a public
// client is not.
func Register(ctx context.Context, post JSONPoster, d Discovered, clientName, redirect string) (Registered, error) {
	if d.RegisterURL == "" {
		return Registered{}, errors.New("the authorization server takes no registrations: give the client id it issued")
	}
	if err := checkRedirect(redirect); err != nil {
		return Registered{}, fmt.Errorf("the redirect: %w", err)
	}
	method := "none"
	if d.WantsSecret {
		method = "client_secret_post"
	}
	req := map[string]any{
		"client_name":                clip(clientName, 100),
		"redirect_uris":              []string{redirect},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": method,
	}
	if len(d.Scopes) > 0 {
		req["scope"] = strings.Join(d.Scopes, " ")
	}
	body, _ := json.Marshal(req)
	status, answer, err := post(ctx, d.RegisterURL, body)
	if err != nil {
		return Registered{}, fmt.Errorf("registering: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		if status == http.StatusForbidden || status == http.StatusUnauthorized {
			return Registered{}, fmt.Errorf("registering: it answered %d: it takes only apps it knows already", status)
		}
		return Registered{}, fmt.Errorf("registering: the server answered %d", status)
	}
	var out struct {
		ClientID string `json:"client_id"`
		Secret   string `json:"client_secret"`
		Auth     string `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(answer, &out); err != nil || strings.TrimSpace(out.ClientID) == "" || len(out.ClientID) > 256 {
		return Registered{}, errors.New("registering: the server gave no client id")
	}
	if out.Auth == "" {
		out.Auth = method
		if out.Secret != "" {
			out.Auth = "client_secret_post"
		}
	}
	switch out.Auth {
	case "none":
	case "client_secret_post":
		if strings.TrimSpace(out.Secret) == "" || len(out.Secret) > 4096 {
			return Registered{}, errors.New("registering: the server takes only clients with a secret, and gave none")
		}
		return Registered{ClientID: out.ClientID, Secret: out.Secret}, nil
	default:
		return Registered{}, fmt.Errorf("registering: the server signs apps in with %s, which this does not do", clip(out.Auth, 40))
	}
	return Registered{ClientID: out.ClientID}, nil
}

// ClientDocument is this installation's Client ID Metadata Document, served
// at clientID itself: a public client that sends people back to redirect,
// which PKCE alone protects, as one registered by Register is.
func ClientDocument(clientID, clientName, redirect string) ([]byte, error) {
	if err := checkEndpoint(clientID); err != nil {
		return nil, fmt.Errorf("the document's address: %w", err)
	}
	if err := checkEndpoint(redirect); err != nil {
		return nil, fmt.Errorf("the redirect: %w", err)
	}
	return json.Marshal(map[string]any{
		"client_id":                  clientID,
		"client_name":                clip(clientName, 100),
		"redirect_uris":              []string{redirect},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// Scopes reads the scopes a connection is to ask for, given as words: the
// person deciding knows what their agent will do there, and a server's
// list says only what it offers.
func Scopes(given string) ([]string, error) {
	var out []string
	for _, s := range strings.FieldsFunc(given, func(r rune) bool { return r == ' ' || r == ',' }) {
		if !reScope.MatchString(s) {
			return nil, fmt.Errorf("%q is not a scope", clip(s, 60))
		}
		if !slices.Contains(out, s) && len(out) < 32 {
			out = append(out, s)
		}
	}
	return out, nil
}

// FromDiscovered is a provider for a discovered resource, with a client id.
func FromDiscovered(name, title, clientID string, d Discovered) (Provider, error) {
	u, err := url.Parse(d.Resource)
	if err != nil || u.Hostname() == "" {
		return Provider{}, errors.New("the resource has no host")
	}
	p := Provider{Name: name, Title: title, AuthURL: d.AuthURL, TokenURL: d.TokenURL, RevokeURL: d.RevokeURL,
		ClientID: clientID, Scopes: d.Scopes, Hosts: []string{strings.ToLower(u.Hostname())}, Resource: d.Resource,
		Issuer: d.Issuer}
	return p, p.Check()
}
