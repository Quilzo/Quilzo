// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Microsoft Entra ID: a token for Microsoft Foundry and Azure OpenAI, from
// the identity Azure gives the machine.
//
// The order is DefaultAzureCredential's, less the steps that run a
// program: a service principal in the environment (AZURE_TENANT_ID,
// AZURE_CLIENT_ID, AZURE_CLIENT_SECRET); workload identity on AKS
// (AZURE_FEDERATED_TOKEN_FILE); the managed identity of App Service,
// Functions and Container Apps (IDENTITY_ENDPOINT); a virtual machine's
// managed identity (IMDS). AZURE_CLIENT_ID picks a user-assigned identity.
// A signed-in Azure CLI is not read, because reading it runs az.

// entraHosts are the authorities a token is asked from: Azure's public
// cloud, and the ones AZURE_AUTHORITY_HOST may name. A planted value cannot
// send a client secret anywhere else.
var entraHosts = map[string]bool{
	"login.microsoftonline.com": true,
	"login.microsoftonline.us":  true,
	"login.chinacloudapi.cn":    true,
}

// entraBase and azureIMDS are where tokens are asked for; a test points
// them elsewhere.
var (
	entraBase = ""
	azureIMDS = "http://169.254.169.254"
)

var reTenant = lazyre.New(`^[A-Za-z0-9.-]{1,64}$`)

// Azure finds and keeps one route's Entra token.
type Azure struct {
	// Scope is what the token is for, such as https://ai.azure.com/.default.
	Scope string

	mu      sync.Mutex
	token   string
	expires time.Time
	who     string
	now     func() time.Time
}

func (a *Azure) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// Token is a current token.
func (a *Azure) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && a.clock().Add(refreshBefore).Before(a.expires) {
		return a.token, nil
	}
	tok, exp, who, err := a.fetch(ctx)
	if err != nil {
		return "", err
	}
	a.token, a.expires, a.who = tok, exp, who
	return tok, nil
}

// Who is the identity the token is: where it came from, and the
// application or object it names.
func (a *Azure) Who(ctx context.Context) (string, error) {
	tok, err := a.Token(ctx)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	who := a.who
	a.mu.Unlock()
	if c := tokenClaims(tok); c != "" {
		who += " (" + c + ")"
	}
	return who, nil
}

// ErrNoAzureIdentity is that no identity was found anywhere the chain looks.
var ErrNoAzureIdentity = errors.New("no Microsoft Entra identity here: run on Azure with a managed " +
	"identity, set AZURE_TENANT_ID, AZURE_CLIENT_ID and AZURE_CLIENT_SECRET for a service " +
	"principal, or use the resource's API key instead")

func (a *Azure) resource() string { return strings.TrimSuffix(a.Scope, "/.default") }

func (a *Azure) fetch(ctx context.Context) (string, time.Time, string, error) {
	tenant, client := os.Getenv("AZURE_TENANT_ID"), os.Getenv("AZURE_CLIENT_ID")
	if secret := os.Getenv("AZURE_CLIENT_SECRET"); tenant != "" && client != "" && secret != "" {
		tok, exp, err := a.entra(ctx, tenant, url.Values{"client_id": {client}, "client_secret": {secret}})
		return tok, exp, "service principal " + client + ", from the environment", err
	}
	if file := os.Getenv("AZURE_FEDERATED_TOKEN_FILE"); file != "" && tenant != "" && client != "" {
		b, err := atomicfile.Read(file)
		if err != nil {
			return "", time.Time{}, "", fmt.Errorf("AZURE_FEDERATED_TOKEN_FILE: %w", err)
		}
		tok, exp, err := a.entra(ctx, tenant, url.Values{"client_id": {client},
			"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
			"client_assertion":      {strings.TrimSpace(string(b))}})
		return tok, exp, "workload identity " + client, err
	}
	if ep, hdr := os.Getenv("IDENTITY_ENDPOINT"), os.Getenv("IDENTITY_HEADER"); ep != "" && hdr != "" {
		tok, exp, err := a.appService(ctx, ep, hdr, client)
		return tok, exp, "the app's managed identity", err
	}
	tok, exp, ok, err := a.imds(ctx, client)
	if ok || err != nil {
		return tok, exp, "the virtual machine's managed identity", err
	}
	return "", time.Time{}, "", ErrNoAzureIdentity
}

// entra asks Entra ID for a client-credentials token.
func (a *Azure) entra(ctx context.Context, tenant string, form url.Values) (string, time.Time, error) {
	if !reTenant.MatchString(tenant) {
		return "", time.Time{}, errors.New("AZURE_TENANT_ID is not a tenant")
	}
	base := entraBase
	if base == "" {
		host := "login.microsoftonline.com"
		if h := os.Getenv("AZURE_AUTHORITY_HOST"); h != "" {
			u, err := url.Parse(h)
			if err != nil || u.Scheme != "https" || !entraHosts[strings.ToLower(u.Hostname())] {
				return "", time.Time{}, fmt.Errorf("AZURE_AUTHORITY_HOST is %s, which is not an Entra authority", h)
			}
			host = strings.ToLower(u.Hostname())
		}
		base = "https://" + host
	}
	form.Set("grant_type", "client_credentials")
	form.Set("scope", a.Scope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+tenant+"/oauth2/v2.0/token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := getJSON(tokenClient, req, &out); err != nil {
		return "", time.Time{}, fmt.Errorf("Entra ID %w", err)
	}
	if out.AccessToken == "" {
		return "", time.Time{}, errors.New("Entra ID answered without a token")
	}
	return out.AccessToken, a.clock().Add(time.Duration(out.ExpiresIn) * time.Second), nil
}

// appService asks the managed identity endpoint of App Service, Functions
// or Container Apps, which is on the machine.
func (a *Azure) appService(ctx context.Context, ep, hdr, client string) (string, time.Time, error) {
	u, err := url.Parse(ep)
	if err != nil || u.Scheme != "http" || !onMachine(u.Hostname()) {
		return "", time.Time{}, fmt.Errorf("IDENTITY_ENDPOINT is %s, which is not on this machine", ep)
	}
	q := u.Query()
	q.Set("resource", a.resource())
	q.Set("api-version", "2019-08-01")
	if client != "" {
		q.Set("client_id", client)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("X-IDENTITY-HEADER", hdr)
	return a.managed(req)
}

// imds asks a virtual machine's instance metadata. Off Azure, nothing
// answers, and the chain goes on.
func (a *Azure) imds(ctx context.Context, client string) (string, time.Time, bool, error) {
	q := url.Values{"api-version": {"2018-02-01"}, "resource": {a.resource()}}
	if client != "" {
		q.Set("client_id", client)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, azureIMDS+"/metadata/identity/oauth2/token?"+q.Encode(), nil)
	if err != nil {
		return "", time.Time{}, false, nil
	}
	req.Header.Set("Metadata", "true")
	resp, err := metadataClient.Do(req)
	if err != nil {
		return "", time.Time{}, false, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, true, fmt.Errorf("this virtual machine's managed identity answered %d%s: "+
			"does it have one, with access to %s?", resp.StatusCode, oauthError(b), a.resource())
	}
	tok, exp, err := a.managedToken(b)
	return tok, exp, true, err
}

// managed reads a managed identity endpoint's token.
func (a *Azure) managed(req *http.Request) (string, time.Time, error) {
	resp, err := metadataClient.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("the managed identity: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, fmt.Errorf("the managed identity answered %d%s", resp.StatusCode, oauthError(b))
	}
	return a.managedToken(b)
}

// managedToken reads a managed identity's answer.
func (a *Azure) managedToken(b []byte) (string, time.Time, error) {
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresOn   any    `json:"expires_on"`
	}
	if json.Unmarshal(b, &out) != nil || out.AccessToken == "" {
		return "", time.Time{}, errors.New("the managed identity answered without a token")
	}
	exp := a.clock().Add(time.Hour)
	switch v := out.ExpiresOn.(type) {
	case string:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			exp = time.Unix(n, 0)
		}
	case float64:
		exp = time.Unix(int64(v), 0)
	}
	return out.AccessToken, exp, nil
}

// onMachine says whether host is this machine or link-local, where a
// managed identity endpoint is.
func onMachine(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// tokenClaims is what a token says it is, for a person reading who
// Quilzo signs in as: never checked, since nothing is decided on it.
func tokenClaims(tok string) string {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		AppID string `json:"appid"`
		OID   string `json:"oid"`
		TID   string `json:"tid"`
	}
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	var out []string
	if c.AppID != "" {
		out = append(out, "application "+c.AppID)
	}
	if c.OID != "" {
		out = append(out, "object "+c.OID)
	}
	if c.TID != "" {
		out = append(out, "tenant "+c.TID)
	}
	return strings.Join(out, ", ")
}
