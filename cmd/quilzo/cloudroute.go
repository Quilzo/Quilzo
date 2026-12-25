// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/cloudauth"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provider"
)

// A route to a model in a cloud account signs its calls with the identity
// the cloud gives this machine (internal/cloudauth) when it has no key of
// its own: a role on AWS, a service account on Google Cloud, a managed
// identity on Azure. Off the cloud, the cloud's own simple credential
// works as any key does: a Bedrock or Foundry API key, sealed; or, for
// Google Cloud, which has no keys for these, a service account's key,
// sealed, which signs for a token and is never sent.

// cloudSigner signs one route's calls, and says who it signs as.
type cloudSigner struct {
	cloud string
	sign  func(req *http.Request, body []byte) error
	who   func(ctx context.Context) (string, error)
}

// signers are kept across the gateway's rebuilds, by the identity they
// are, so a token is not asked for again each time a route changes.
var (
	signersMu sync.Mutex
	signers   = map[string]any{}
)

func keptSigner(key string, make func() any) any {
	signersMu.Lock()
	defer signersMu.Unlock()
	if v, ok := signers[key]; ok {
		return v
	}
	v := make()
	signers[key] = v
	return v
}

// routeSigner is how a route to p signs with its cloud's identity. key is
// the route's sealed credential, which only Google's identity reads (a
// service account's key).
func routeSigner(p provider.Provider, r gateway.Route, key string) (*cloudSigner, error) {
	values, err := p.Resolve(r.ProviderParams)
	if err != nil {
		return nil, fmt.Errorf("route %s: %w", r.Name, err)
	}
	id := p.Identity
	switch id.Cloud {
	case provider.CloudAWS:
		region := values["region"]
		a := keptSigner("aws\x00"+region+"\x00"+r.Role, func() any {
			return &cloudauth.AWS{Region: region, Role: r.Role}
		}).(*cloudauth.AWS)
		service := id.Service
		return &cloudSigner{cloud: id.Cloud,
			sign: func(req *http.Request, body []byte) error { return a.Sign(req.Context(), req, body, service) },
			who:  a.Who}, nil
	case provider.CloudGoogle:
		sum := sha256.Sum256([]byte(key))
		g := keptSigner("google\x00"+hex.EncodeToString(sum[:]), func() any {
			if key == "" {
				return &cloudauth.Google{}
			}
			return &cloudauth.Google{Key: []byte(key)}
		}).(*cloudauth.Google)
		return &cloudSigner{cloud: id.Cloud,
			sign: func(req *http.Request, _ []byte) error { return g.Authorize(req.Context(), req) },
			who: func(ctx context.Context) (string, error) {
				who, project, err := g.Who(ctx)
				if err == nil && project != "" {
					who += ", in project " + project
				}
				return who, err
			}}, nil
	case provider.CloudAzure:
		a := keptSigner("azure\x00"+id.Scope, func() any { return &cloudauth.Azure{Scope: id.Scope} }).(*cloudauth.Azure)
		return &cloudSigner{cloud: id.Cloud,
			sign: func(req *http.Request, _ []byte) error {
				tok, err := a.Token(req.Context())
				if err != nil {
					return err
				}
				req.Header.Set("Authorization", "Bearer "+tok)
				return nil
			},
			who: a.Who}, nil
	}
	return nil, fmt.Errorf("%s names a cloud this build does not sign for", p.ID)
}

// signsWithIdentity says whether a route to p with this key signs with its
// cloud's identity: one with no key, or any route to a provider that takes
// only an identity.
func signsWithIdentity(p provider.Provider, key string) bool {
	return p.Identity != nil && (key == "" || p.Auth == provider.AuthIdentity)
}

// cloudWords is a cloud's identity, in a person's words.
func cloudWords(cloud string) string {
	switch cloud {
	case provider.CloudAWS:
		return "this machine's AWS identity (its role, its profile or AWS_ACCESS_KEY_ID)"
	case provider.CloudGoogle:
		return "this machine's Google Cloud identity (its service account, or gcloud auth application-default login)"
	case provider.CloudAzure:
		return "this machine's Microsoft Entra identity (its managed identity, or AZURE_CLIENT_ID and AZURE_CLIENT_SECRET)"
	}
	return "its cloud's identity"
}

// cloudFill completes a route's parameters from what this machine's cloud
// tools already say (an AWS region, a Google Cloud project), saying where
// each came from. A value given is never replaced.
func cloudFill(p provider.Provider, values map[string]string, key string) (map[string]string, []string) {
	out := map[string]string{}
	for k, v := range values {
		out[k] = v
	}
	if p.Identity == nil {
		return out, nil
	}
	var notes []string
	takes := map[string]bool{}
	for _, prm := range p.Params {
		takes[prm.Name] = true
	}
	switch p.Identity.Cloud {
	case provider.CloudAWS:
		if takes["region"] && strings.TrimSpace(out["region"]) == "" {
			if v, from := cloudauth.AWSRegion(); v != "" {
				out["region"] = v
				notes = append(notes, "region "+v+", from "+from)
			}
		}
	case provider.CloudGoogle:
		if takes["project"] && strings.TrimSpace(out["project"]) == "" {
			if v, from := cloudauth.GoogleProject([]byte(key)); v != "" {
				out["project"] = v
				notes = append(notes, "project "+v+", from "+from)
			}
		}
	}
	return out, notes
}

// routeKeyFor is the sealed credential a new route to p names when it is
// given none: the one the profile suggests, when it is kept here, or none
// when the route can sign with its cloud's identity instead.
func routeKeyFor(root string, p provider.Provider) string {
	if p.Auth == "none" {
		return ""
	}
	if p.Identity != nil {
		if _, err := readSecret(root, p.Key); err != nil {
			return ""
		}
	}
	return p.Key
}

// routeCheck is what trying a route found (admin.RouteCheck): who it
// signs in as, and one short question to its model, timed. A route that
// draws, speaks, transcribes or makes video is not asked anything, since
// one call of those is charged as a whole picture, recording or video; its
// sign-in is still tried.
type routeCheck = admin.RouteCheck

func checkRoute(ctx context.Context, root string, r gateway.Route) routeCheck {
	out := routeCheck{Route: r.Name}
	fail := func(err error, cloud string) routeCheck {
		out.Error = onOneLine(err.Error())
		out.Hint = checkHint(root, err, cloud, r)
		return out
	}
	m, s, err := routeModelSigner(root, r)
	if err != nil {
		return fail(err, "")
	}
	cloud := ""
	switch {
	case s != nil:
		cloud = s.cloud
		who, err := s.who(ctx)
		if err != nil {
			return fail(err, cloud)
		}
		out.Signs = who
	case r.KeySecret != "":
		out.Key = "the sealed key " + r.KeySecret
	case r.KeyEnv != "":
		out.Key = "the key in $" + r.KeyEnv
	}
	if r.Draws || r.Speaks || r.Transcribes || r.Films {
		return out
	}
	start := time.Now()
	out.Asked = true
	answer, err := askReady(ctx, root, r, m)
	if err != nil {
		return fail(err, cloud)
	}
	out.Answer = answer
	out.Seconds = fmt.Sprintf("%.1f", time.Since(start).Seconds())
	return out
}

// checkHint says what usually fixes a check that failed.
func checkHint(root string, err error, cloud string, r gateway.Route) string {
	var se *assist.StatusError
	switch {
	case errors.Is(err, cloudauth.ErrNoAWSIdentity), errors.Is(err, cloudauth.ErrNoGoogleIdentity),
		errors.Is(err, cloudauth.ErrNoAzureIdentity):
		// The error says where an identity comes from; this says how the
		// route takes a key instead, by the name its provider suggests.
		key, file := "NAME", "keyfile"
		if cat, err := loadProviders(root); err == nil {
			if p, ok := cat.Get(r.Provider); ok && p.Key != "" {
				key = p.Key
			}
		}
		if cloud == provider.CloudGoogle {
			file = "service-account.json"
		}
		return "a key works instead: seal it (quilzo secret set " + key + " < " + file +
			") and add the route again with --key-secret " + key
	case errors.As(err, &se) && (se.Code == 401 || se.Code == 403):
		switch cloud {
		case provider.CloudAWS:
			return "the identity may not call this model: allow it bedrock:InvokeModel and " +
				"bedrock:InvokeModelWithResponseStream (or the Claude Platform's actions) on the model, " +
				"and turn the model on in Bedrock's model access"
		case provider.CloudGoogle:
			return "the identity may not call this model: give it the Vertex AI User role " +
				"(roles/aiplatform.user), or roles/claude.user for Claude run by Anthropic, and " +
				"turn the model on in Model Garden"
		case provider.CloudAzure:
			return "the identity may not call this resource: give it the Cognitive Services User role " +
				"on the resource, and turn on Entra ID sign-in for it"
		}
		return "the key was refused: seal the right one with quilzo secret set " + firstOf(r.KeySecret, "NAME")
	case errors.As(err, &se) && se.Code == 404:
		return "no model of that name is served here: check the model's id and the route's region or location"
	case errors.As(err, &se) && se.Code == 429:
		return "the provider is limiting calls: the route works, and is busy or over its quota"
	}
	return ""
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// gatewayRouteCheck checks one route, or every route: who each signs in
// as, and whether its model answers. A route that fails says what usually
// fixes it, and the command fails with it.
func gatewayRouteCheck(root string, args []string) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		return err
	}
	var routes []gateway.Route
	if cfg != nil {
		for _, r := range cfg.Routes {
			if len(args) == 0 || r.Name == args[0] {
				routes = append(routes, r)
			}
		}
	}
	if len(routes) == 0 {
		if len(args) > 0 {
			return errNotFound{fmt.Errorf("no route called %s", args[0])}
		}
		return errNotFound{errors.New("no routes to check: quilzo gateway route add NAME --provider ID --model M")}
	}
	var results []routeCheck
	failed := 0
	for _, r := range routes {
		c := checkRoute(context.Background(), root, r)
		results = append(results, c)
		if c.Error != "" {
			failed++
		}
		recordCheck(root, c, caller.Name, caller.Kind, caller.Model, caller.Verified)
	}
	if !w.JSON(map[string]any{"checks": results}) {
		for i, c := range results {
			w.Human("%s%s%s  %s\n", bold, c.Route, reset, routes[i].Model)
			switch {
			case c.Signs != "":
				w.Human("  signs in as %s\n", c.Signs)
			case c.Key != "":
				w.Human("  sends %s\n", c.Key)
			}
			switch {
			case c.Error != "":
				w.Human("  failed: %s\n", c.Error)
				if c.Hint != "" {
					w.Human("  %s%s%s\n", dim, c.Hint, reset)
				}
			case !c.Asked:
				w.Human("  %snot asked anything: one call to it is charged as a whole picture, recording or video%s\n", dim, reset)
			case c.Answer != "":
				w.Human("  answered in %s s: %s\n", c.Seconds, c.Answer)
			default:
				w.Human("  answered in %s s\n", c.Seconds)
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d route(s) failed their check", failed, len(results))
	}
	return nil
}

// askReady asks a route's model one short question, as every call through
// it would be asked, and gives its answer.
func askReady(ctx context.Context, root string, r gateway.Route, m *assist.HTTPModel) (string, error) {
	var wait time.Duration
	m.Params, wait = r.Params.Model()
	if m.Params.MaxTokensField == "" {
		m.Params.MaxTokensField = providerMaxTokens(root, r)
	}
	if wait < assist.RequestTimeout {
		wait = assist.RequestTimeout
	}
	m.Client.Timeout = wait
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if r.Embeds {
		_, _, err := m.Embed(ctx, []string{"ready"})
		return "", err
	}
	reply, err := m.Chat(ctx, assist.ChatRequest{MaxTokens: 256, Messages: []assist.ChatMessage{{Role: "user",
		Content: []assist.Part{{Type: "text", Text: "Reply with the one word: ready"}}}}})
	if err != nil {
		return "", err
	}
	return plaintext.Clip(onOneLine(reply.Message.Text()), 80, "…"), nil
}

// recordCheck puts a route's check in the audit log, as the person or
// program that asked for it.
func recordCheck(root string, c routeCheck, principal string, kind audit.Kind, model string, verified bool) {
	outcome, detail := audit.Success, map[string]string{"name": c.Route}
	if c.Error != "" {
		outcome, detail["error"] = audit.Failure, c.Error
	}
	if c.Signs != "" {
		detail["signs_as"] = c.Signs
	}
	record(root, audit.Record{Principal: principal, Kind: kind, Model: model, Verified: verified,
		Action: "gateway.route-checked", Resource: "/gateway/" + c.Route, Outcome: outcome, Detail: detail})
}

// checkRouteNamed checks the route of this name, for the Models screen.
func checkRouteNamed(ctx context.Context, root, name, by string) routeCheck {
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		return routeCheck{Route: name, Error: onOneLine(err.Error())}
	}
	if cfg != nil {
		for _, r := range cfg.Routes {
			if r.Name == name {
				c := checkRoute(ctx, root, r)
				recordCheck(root, c, by, audit.KindHuman, "", true)
				return c
			}
		}
	}
	return routeCheck{Route: name, Error: "there is no route called " + name}
}
