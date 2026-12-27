// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package cloudauth signs model calls with the identity a cloud already
// gives the machine Quilzo runs on: AWS (aws.go), Google Cloud (google.go)
// and Microsoft Entra ID (azure.go).
//
// # Why
//
// Models an organisation has under contract are most often in its own
// cloud account: Claude in Amazon Bedrock, on Vertex AI or in Microsoft
// Foundry, GPT in Azure, Gemini on Vertex. The way in that each cloud
// wants is its own identity, a role or a service account with a policy
// that names what it may call, and not a key that somebody copies out of a
// console and has to rotate. A route to such a model needs no secret here
// when the machine has an identity, which is what running on that cloud
// gives it.
//
// # How
//
// Each cloud's chain is its SDKs' own, read in their order, so a machine
// set up for the cloud's command-line tools or SDKs is set up for this.
// Nothing here runs a program: a profile that signs in through one (SSO, a
// credential process, the cloud's CLI) is named, with what to do instead.
//
// Tokens and credentials are kept until shortly before they expire, and
// never written down, logged or put in an error. Every address a secret or
// a signed request goes to is fixed here, an https host of the cloud's own
// or the link-local metadata address; a credentials file cannot name
// another (a service account's token_uri is checked, not followed).
package cloudauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/egress"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// The clouds a provider's profile may name.
const (
	AWSCloud    = "aws"
	GoogleCloud = "google"
	AzureCloud  = "azure"
)

// tokenClient reaches a cloud's token service, through the egress
// boundary (purpose cloud-identity): no redirects, so a secret is never
// followed anywhere, and no proxy.
var tokenClient = egress.Client("cloud-identity", 20*time.Second)

// metadataClient reaches the link-local metadata services, through the
// same boundary. Never through a proxy, which would carry the request off
// the machine, and quickly: off the cloud, nothing answers and the chain
// should say so at once.
var metadataClient = func() *http.Client {
	c := egress.Client("cloud-identity", 3*time.Second)
	t, ok := c.Transport.(*http.Transport)
	if !ok {
		return c // where the platform fetches, there is no dial to hurry
	}
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return dial(ctx, network, addr)
	}
	t.ResponseHeaderTimeout = 2 * time.Second
	return c
}()

// getJSON sends req and decodes a JSON answer, saying a refusal's status
// without its body, which can carry what was sent.
func getJSON(c *http.Client, req *http.Request, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %d%s", resp.StatusCode, oauthError(b))
	}
	return json.Unmarshal(b, out)
}

// oauthError is an OAuth error's code and description, which say why and
// carry nothing secret.
func oauthError(b []byte) string {
	var e struct {
		Error       any    `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(b, &e) != nil || e.Error == nil {
		return ""
	}
	code := ""
	switch v := e.Error.(type) {
	case string:
		code = v
	case map[string]any:
		code, _ = v["message"].(string)
	}
	desc := strings.TrimSpace(e.Description)
	if i := strings.IndexAny(desc, "\r\n"); i > 0 {
		desc = desc[:i]
	}
	desc = plaintext.Clip(desc, 200, "…")
	return strings.TrimRight(": "+code+" "+desc, " ")
}
