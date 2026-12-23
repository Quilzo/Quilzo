// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Google Cloud: an OAuth access token for Vertex AI and Claude on Google
// Cloud, from Application Default Credentials.
//
// The order is the client libraries': a key the route was given (sealed,
// quilzo secret set); the file GOOGLE_APPLICATION_CREDENTIALS names; the
// file `gcloud auth application-default login` writes; the metadata server
// on Compute Engine, GKE, Cloud Run and the rest. A service account key and
// a gcloud login are read; a workload identity federation file is named,
// since following one means fetching a token from wherever it says.

// GoogleScope is the scope every call here asks for.
const GoogleScope = "https://www.googleapis.com/auth/cloud-platform"

// googleTokenURL is the one place a Google credential is exchanged; a test
// points it elsewhere. A key whose token_uri names another is refused.
var googleTokenURL = "https://oauth2.googleapis.com/token"

// googleMetadata is the metadata server; a test points it elsewhere.
var googleMetadata = "http://169.254.169.254"

// Google finds and keeps one route's access token.
type Google struct {
	// Key is a service account key or a gcloud login's file, when the
	// route was given one; nil reads Application Default Credentials.
	Key []byte

	mu      sync.Mutex
	token   string
	expires time.Time
	who     string
	project string
	quota   string
	now     func() time.Time
}

func (g *Google) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// googleFile is a credentials file, of any type.
type googleFile struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	QuotaProject string `json:"quota_project_id"`
}

// Token is a current access token.
func (g *Google) Token(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token != "" && g.clock().Add(refreshBefore).Before(g.expires) {
		return g.token, nil
	}
	tok, exp, err := g.fetch(ctx)
	if err != nil {
		return "", err
	}
	g.token, g.expires = tok, exp
	return tok, nil
}

// Authorize puts the token, and the quota project a user login names, on
// a request.
func (g *Google) Authorize(ctx context.Context, req *http.Request) error {
	tok, err := g.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	g.mu.Lock()
	quota := g.quota
	g.mu.Unlock()
	if quota != "" {
		req.Header.Set("X-Goog-User-Project", quota)
	}
	return nil
}

// Who is the identity the token is, and the project its credentials name.
func (g *Google) Who(ctx context.Context) (who, project string, err error) {
	if _, err := g.Token(ctx); err != nil {
		return "", "", err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.who, g.project, nil
}

// ErrNoGoogleIdentity is that no credentials were found anywhere the chain
// looks.
var ErrNoGoogleIdentity = errors.New("no Google Cloud identity here: run on Google Cloud with a " +
	"service account, sign in with gcloud auth application-default login, set " +
	"GOOGLE_APPLICATION_CREDENTIALS to a key file, or give the route a service account key " +
	"(quilzo secret set NAME < key.json)")

func (g *Google) fetch(ctx context.Context) (string, time.Time, error) {
	if len(g.Key) > 0 {
		return g.fromFile(ctx, g.Key, "the route's sealed key")
	}
	if f := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); f != "" {
		b, err := atomicfile.Read(f)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("GOOGLE_APPLICATION_CREDENTIALS: %w", err)
		}
		return g.fromFile(ctx, b, f)
	}
	if f := gcloudFile(); f != "" {
		if b, err := atomicfile.Read(f); err == nil {
			return g.fromFile(ctx, b, f)
		}
	}
	tok, exp, ok, err := g.fromMetadata(ctx)
	if ok || err != nil {
		return tok, exp, err
	}
	return "", time.Time{}, ErrNoGoogleIdentity
}

// gcloudFile is where gcloud keeps an application-default login.
func gcloudFile() string {
	dir := os.Getenv("CLOUDSDK_CONFIG")
	switch {
	case dir != "":
	case runtime.GOOS == "windows":
		d := os.Getenv("APPDATA")
		if d == "" {
			return ""
		}
		dir = filepath.Join(d, "gcloud")
	default:
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config", "gcloud")
	}
	return filepath.Join(dir, "application_default_credentials.json")
}

func (g *Google) fromFile(ctx context.Context, b []byte, where string) (string, time.Time, error) {
	var f googleFile
	if err := json.Unmarshal(b, &f); err != nil {
		return "", time.Time{}, fmt.Errorf("%s is not a Google credentials file", where)
	}
	switch f.Type {
	case "service_account":
		if f.TokenURI != "" && f.TokenURI != "https://oauth2.googleapis.com/token" &&
			f.TokenURI != "https://accounts.google.com/o/oauth2/token" {
			return "", time.Time{}, fmt.Errorf("%s sends its token request to %s, which is not Google's; "+
				"it is not followed", where, f.TokenURI)
		}
		tok, exp, err := g.serviceAccount(ctx, f)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("service account %s: %w", f.ClientEmail, err)
		}
		g.who, g.project = "service account "+f.ClientEmail+", from "+where, f.ProjectID
		return tok, exp, nil
	case "authorized_user":
		tok, exp, err := g.post(ctx, url.Values{"grant_type": {"refresh_token"}, "client_id": {f.ClientID},
			"client_secret": {f.ClientSecret}, "refresh_token": {f.RefreshToken}})
		if err != nil {
			return "", time.Time{}, fmt.Errorf("the gcloud login in %s: %w (sign in again with gcloud auth "+
				"application-default login)", where, err)
		}
		g.who, g.project, g.quota = "the gcloud login in "+where, f.QuotaProject, f.QuotaProject
		return tok, exp, nil
	case "external_account", "impersonated_service_account", "external_account_authorized_user":
		return "", time.Time{}, fmt.Errorf("%s is a %s file, which this server does not follow: use a "+
			"service account on the machine, a service account key, or gcloud auth "+
			"application-default login", where, f.Type)
	}
	return "", time.Time{}, fmt.Errorf("%s is a credentials file of type %q, which is not one this reads", where, f.Type)
}

// serviceAccount signs a JWT with the key and exchanges it for a token.
func (g *Google) serviceAccount(ctx context.Context, f googleFile) (string, time.Time, error) {
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return "", time.Time{}, errors.New("its private key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if k, err1 := x509.ParsePKCS1PrivateKey(block.Bytes); err1 == nil {
			parsed = k
		} else {
			return "", time.Time{}, errors.New("its private key cannot be read")
		}
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return "", time.Time{}, errors.New("its private key is not RSA")
	}
	now := g.clock()
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": f.PrivateKeyID})
	claims, _ := json.Marshal(map[string]any{"iss": f.ClientEmail, "scope": GoogleScope,
		"aud": "https://oauth2.googleapis.com/token", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	enc := base64.RawURLEncoding
	unsigned := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", time.Time{}, err
	}
	return g.post(ctx, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion": {unsigned + "." + enc.EncodeToString(sig)}})
}

// post asks Google's token service for a token.
func (g *Google) post(ctx context.Context, form url.Values) (string, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := getJSON(tokenClient, req, &out); err != nil {
		return "", time.Time{}, fmt.Errorf("Google's token service %w", err)
	}
	if out.AccessToken == "" {
		return "", time.Time{}, errors.New("Google's token service answered without a token")
	}
	return out.AccessToken, g.clock().Add(time.Duration(out.ExpiresIn) * time.Second), nil
}

// fromMetadata asks the metadata server for the machine's service
// account's token. Off Google Cloud, nothing answers.
func (g *Google) fromMetadata(ctx context.Context) (string, time.Time, bool, error) {
	get := func(path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleMetadata+"/computeMetadata/v1/"+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Metadata-Flavor", "Google")
		return metadataClient.Do(req)
	}
	resp, err := get("instance/service-accounts/default/token?scopes=" + url.QueryEscape(GoogleScope))
	if err != nil {
		return "", time.Time{}, false, nil
	}
	defer resp.Body.Close()
	if resp.Header.Get("Metadata-Flavor") != "Google" {
		return "", time.Time{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, true, fmt.Errorf("the metadata server answered %d: does this machine have a "+
			"service account?", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.AccessToken == "" {
		return "", time.Time{}, true, errors.New("the metadata server answered without a token")
	}
	g.who = "this machine's service account"
	if r, err := get("instance/service-accounts/default/email"); err == nil {
		if b, err := readSmall(r); err == nil && b != "" {
			g.who = "service account " + b + ", this machine's"
		}
	}
	if r, err := get("project/project-id"); err == nil {
		if b, err := readSmall(r); err == nil {
			g.project = b
		}
	}
	return out.AccessToken, g.clock().Add(time.Duration(out.ExpiresIn) * time.Second), true, nil
}

func readSmall(resp *http.Response) (string, error) {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	return strings.TrimSpace(string(b)), err
}
