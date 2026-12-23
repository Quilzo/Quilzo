// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package provider is the model providers Quilzo knows how to reach, as
// data.
//
// # Why data
//
// Nearly every provider in the world serves the same protocol (OpenAI's
// chat completions) at an address of its own, with its own header for the
// key and its own terms for what it keeps. What differs is a few fields,
// not code, and those fields change: hosts move, regions are added,
// retention changes. So each provider is a profile, in providers.json, built
// in and overridable by an operator's own file, and a gateway route names
// one instead of a bare address. Research behind each: the profile's
// verified field says whether its address came from the provider's own
// documentation or code ("primary"), from widely used integration code, or
// is unverified.
//
// # What a profile pins
//
// A route made from a profile may reach that provider's own hosts and
// nothing else: a model's key is never sent anywhere the profile does not
// name, and a typo or a planted address cannot carry it off. A hosted
// provider is reached only at public addresses; a local runtime only on
// this machine or its network. A profile's parameters (an Azure resource,
// an AWS region, a Cloudflare account) are checked against a pattern
// before they are put into a host name, so a parameter cannot become a
// different host.
package provider

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

//go:embed providers.json
var builtIn []byte

// Provider is one provider's profile.
type Provider struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
	// Where is where it serves from, in a person's words.
	Where string `json:"where"`
	// Wire is the protocol: openai-chat (OpenAI's chat completions, which
	// nearly every provider serves) or anthropic-messages (Anthropic's
	// Messages API).
	Wire string `json:"wire"`
	// Base is the address calls go to, with {param} for a parameter.
	Base   string  `json:"base"`
	Params []Param `json:"params,omitempty"`
	// Auth is how the key is sent: bearer, header:NAME, or none.
	Auth string `json:"auth"`
	// Headers are sent on every call, beside the key.
	Headers map[string]string `json:"headers,omitempty"`
	// Local is a runtime on this machine or its network.
	Local bool `json:"local,omitempty"`
	// Key is the credential name a route suggests (quilzo secret set NAME).
	Key string `json:"key,omitempty"`
	// MaxTokens is the output-limit field its current models take, when it
	// is not max_tokens.
	MaxTokens string `json:"max_tokens,omitempty"`
	Data      Data   `json:"data"`
	// Verified says where its address came from: primary (its own
	// documentation or code), integration code, or unverified.
	Verified string `json:"verified"`
	Docs     string `json:"docs,omitempty"`
	// Identity is the cloud whose identity may sign this provider's calls
	// in place of a key (internal/cloudauth): a route on a machine the
	// cloud has given an identity needs no key.
	Identity *Identity `json:"identity,omitempty"`
	// Version is the Anthropic API version a call is sent, in the
	// anthropic-version header or, where the cloud takes it there
	// (anthropic-vertex, anthropic-bedrock), in the body; empty is the
	// one this build speaks. OlderVersion is sent instead for a Claude
	// model numbered below 4.7, where the provider takes nothing newer
	// for one.
	Version      string `json:"version,omitempty"`
	OlderVersion string `json:"older_version,omitempty"`
	// Lacks are the Messages API's parameters this provider does not take
	// (geo, fallback), so a route that sets one is refused where it is made.
	Lacks []string `json:"lacks,omitempty"`
}

// Identity is a cloud identity a provider takes.
type Identity struct {
	// Cloud is aws, google or azure.
	Cloud string `json:"cloud"`
	// Service is the AWS service a request is signed for.
	Service string `json:"service,omitempty"`
	// Scope is what an Entra token is asked for.
	Scope string `json:"scope,omitempty"`
}

// The clouds an identity may be of (internal/cloudauth).
const (
	CloudAWS    = "aws"
	CloudGoogle = "google"
	CloudAzure  = "azure"
)

// AuthIdentity is a provider that takes no key, only its cloud's
// identity: a route's sealed credential, if it has one, is that identity's
// (a Google service account's key), and is never sent.
const AuthIdentity = "identity"

// The protocols a provider may speak.
const (
	WireOpenAI    = "openai-chat"
	WireAnthropic = "anthropic-messages"
	// WireAnthropicVertex and WireAnthropicBedrock are the Messages API as
	// Vertex AI (rawPredict) and Amazon Bedrock (InvokeModel) serve it: the
	// model named in the address, the version in the body.
	WireAnthropicVertex  = "anthropic-vertex"
	WireAnthropicBedrock = "anthropic-bedrock"
	// WireBedrockConverse is Amazon Bedrock's Converse API, one form for
	// every text model Bedrock serves, whoever made it.
	WireBedrockConverse = "bedrock-converse"
	// WireVeo and WireFalQueue make video, and nothing else
	// (internal/assist film.go).
	WireVeo      = "google-veo"
	WireFalQueue = "fal-queue"
)

// Anthropic says whether a wire is Anthropic's Messages API, in any of
// the forms it is served in.
func Anthropic(wire string) bool {
	return wire == WireAnthropic || wire == WireAnthropicVertex || wire == WireAnthropicBedrock
}

// Param is a value a provider's address needs: a resource, a region, an
// account.
type Param struct {
	Name string `json:"name"`
	Hint string `json:"hint"`
	// Pattern is what the value must match; a DNS label when empty.
	Pattern string `json:"pattern,omitempty"`
	// Default is the value when a route gives none.
	Default string `json:"default,omitempty"`
	// Hosts is the host for each value, "*" for any other, with {name}
	// for the value itself: the address's {host}. Vertex AI's location is
	// one: global, a multi-region and a region are each served at a host
	// of their own.
	Hosts map[string]string `json:"hosts,omitempty"`
}

// Data is what a provider does with what it is sent, as it says.
type Data struct {
	Trains        string `json:"trains"`
	Retention     string `json:"retention"`
	ZeroRetention string `json:"zero_retention,omitempty"`
	Residency     string `json:"residency"`
}

// Groups, in the order a person choosing one reads them.
var Groups = []struct{ ID, Name string }{
	{"local", "On this machine or your network"},
	{"lab", "Model makers"},
	{"host", "Open-model hosts"},
	{"router", "Routers to many providers"},
	{"cloud", "Cloud platforms"},
	{"region", "Regional providers"},
}

var (
	reID     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	reHeader = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
	reLabel  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	reParam  = regexp.MustCompile(`\{([a-z]+)\}`)
	reHost   = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	reVer    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{3,39}$`)
	reAWSSvc = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
)

// hostParam is the placeholder the parameter with Hosts fills.
const hostParam = "host"

// Check says what is wrong with a profile, or nil.
func (p Provider) Check() error {
	if !reID.MatchString(p.ID) {
		return fmt.Errorf("%q is not a provider id", p.ID)
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%s has no name", p.ID)
	}
	switch p.Wire {
	case WireOpenAI, WireAnthropic, WireAnthropicVertex, WireAnthropicBedrock, WireBedrockConverse, WireVeo, WireFalQueue:
	default:
		return fmt.Errorf("%s speaks %q, which this build does not", p.ID, p.Wire)
	}
	switch {
	case p.Auth == "bearer", p.Auth == "none", p.Auth == "key":
	case p.Auth == AuthIdentity && p.Identity != nil:
	case strings.HasPrefix(p.Auth, "header:") && reHeader.MatchString(strings.TrimPrefix(p.Auth, "header:")):
	default:
		return fmt.Errorf("%s sends its key %q; bearer, key, header:NAME, none, or identity with an identity", p.ID, p.Auth)
	}
	if p.Auth == "none" && !p.Local {
		return fmt.Errorf("%s is hosted and takes no key, which no hosted provider is", p.ID)
	}
	if err := p.checkIdentity(); err != nil {
		return err
	}
	for _, v := range []string{p.Version, p.OlderVersion} {
		if v != "" && (!reVer.MatchString(v) || !Anthropic(p.Wire)) {
			return fmt.Errorf("%s names an API version %q, which only a provider of Anthropic's Messages API "+
				"takes, written like 2026-10-21", p.ID, v)
		}
	}
	for _, l := range p.Lacks {
		if (l != "geo" && l != "fallback") || !Anthropic(p.Wire) {
			return fmt.Errorf("%s lacks %q, which is not a parameter of Anthropic's Messages API it could take", p.ID, l)
		}
	}
	for k := range p.Headers {
		if !reHeader.MatchString(k) || strings.EqualFold(k, "authorization") || strings.EqualFold(k, "host") ||
			strings.HasPrefix(strings.ToLower(k), "x-amz-") {
			return fmt.Errorf("%s sends a header %q it may not", p.ID, k)
		}
	}
	// Every {param} in the address and the headers is declared, and every
	// declared one used: {host} by the parameter that names it.
	used := map[string]bool{}
	for _, s := range p.templates() {
		for _, m := range reParam.FindAllStringSubmatch(s, -1) {
			used[m[1]] = true
		}
	}
	hosts := 0
	for _, prm := range p.Params {
		if prm.Name == hostParam {
			return fmt.Errorf("%s declares a parameter called host, which is the address's own", p.ID)
		}
		if len(prm.Hosts) > 0 {
			hosts++
			if !used[hostParam] {
				return fmt.Errorf("%s names hosts for %s and its address does not use {host}", p.ID, prm.Name)
			}
			for v, h := range prm.Hosts {
				if !reHost.MatchString(strings.ReplaceAll(h, "{"+prm.Name+"}", "x0")) {
					return fmt.Errorf("%s's host for %s %q is not a host name", p.ID, v, h)
				}
			}
			used[prm.Name] = true
		}
		if !used[prm.Name] {
			return fmt.Errorf("%s declares %s and neither its address nor its headers use it", p.ID, prm.Name)
		}
		if prm.Pattern != "" {
			if _, err := regexp.Compile(prm.Pattern); err != nil {
				return fmt.Errorf("%s's pattern for %s does not compile", p.ID, prm.Name)
			}
		}
		if prm.Default != "" {
			if err := prm.check(prm.Default); err != nil {
				return fmt.Errorf("%s's default for %s: %w", p.ID, prm.Name, err)
			}
		}
		delete(used, prm.Name)
	}
	if hosts > 1 {
		return fmt.Errorf("%s names hosts for more than one parameter", p.ID)
	}
	if hosts == 1 {
		delete(used, hostParam)
	}
	for n := range used {
		return fmt.Errorf("%s uses {%s} and declares no such parameter", p.ID, n)
	}
	// An address that parses, with a sample value for each parameter.
	sample := map[string]string{}
	for _, prm := range p.Params {
		sample[prm.Name] = "x0"
		if prm.Default != "" {
			sample[prm.Name] = prm.Default
		}
	}
	base := p.fill(p.Base, sample)
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s's address %q is not a plain address", p.ID, p.Base)
	}
	if u.Scheme != "https" && !(p.Local && u.Scheme == "http") {
		return fmt.Errorf("%s is hosted and reached over %s; a key is sent only over https", p.ID, u.Scheme)
	}
	switch p.Verified {
	case "primary", "integration code", "unverified":
	default:
		return fmt.Errorf("%s does not say where its address came from", p.ID)
	}
	return nil
}

// checkIdentity checks the cloud identity a profile takes.
func (p Provider) checkIdentity() error {
	id := p.Identity
	if id == nil {
		return nil
	}
	if p.Local {
		return fmt.Errorf("%s is on this network and names a cloud's identity", p.ID)
	}
	switch id.Cloud {
	case CloudAWS:
		if !reAWSSvc.MatchString(id.Service) || id.Scope != "" {
			return fmt.Errorf("%s signs with AWS and names no service to sign for", p.ID)
		}
		region := false
		for _, prm := range p.Params {
			region = region || prm.Name == "region"
		}
		if !region {
			return fmt.Errorf("%s signs with AWS and takes no region", p.ID)
		}
	case CloudGoogle:
		if id.Service != "" || id.Scope != "" {
			return fmt.Errorf("%s signs with Google Cloud, which takes neither a service nor a scope here", p.ID)
		}
	case CloudAzure:
		u, err := url.Parse(id.Scope)
		if err != nil || u.Scheme != "https" || u.Host == "" || !strings.HasSuffix(id.Scope, "/.default") || id.Service != "" {
			return fmt.Errorf("%s signs with Microsoft Entra ID and names no scope like https://ai.azure.com/.default", p.ID)
		}
	default:
		return fmt.Errorf("%s names a cloud %q; aws, google or azure", p.ID, id.Cloud)
	}
	if p.Auth == AuthIdentity && id.Cloud != CloudGoogle {
		return fmt.Errorf("%s takes only its cloud's identity, which only Google Cloud's providers do here", p.ID)
	}
	return nil
}

// templates are the strings a parameter may be put into.
func (p Provider) templates() []string {
	out := []string{p.Base}
	for _, v := range p.Headers {
		out = append(out, v)
	}
	return out
}

// check says whether v is a value prm takes.
func (prm Param) check(v string) error {
	ok := reLabel.MatchString(v)
	if prm.Pattern != "" {
		ok = regexp.MustCompile(prm.Pattern).MatchString(v)
	}
	if !ok {
		return fmt.Errorf("%q is not %s", v, prm.Hint)
	}
	return nil
}

// Resolve is the value of each of the profile's parameters for a route
// that gives values: each one checked before it goes anywhere, the default
// for one not given. A value the profile does not take is left out.
func (p Provider) Resolve(values map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, prm := range p.Params {
		v := strings.TrimSpace(values[prm.Name])
		if v == "" {
			v = prm.Default
		}
		if v == "" {
			return nil, fmt.Errorf("%s needs %s: %s", p.Name, prm.Name, prm.Hint)
		}
		if err := prm.check(v); err != nil {
			return nil, err
		}
		if len(prm.Hosts) > 0 && prm.host(v) == "" {
			return nil, fmt.Errorf("%s does not serve %s %s", p.Name, prm.Name, v)
		}
		out[prm.Name] = v
	}
	return out, nil
}

// host is the host that serves value v of a parameter with Hosts, or
// empty when none does.
func (prm Param) host(v string) string {
	h := prm.Hosts[v]
	if h == "" {
		h = prm.Hosts["*"]
	}
	return strings.ReplaceAll(h, "{"+prm.Name+"}", v)
}

// fill puts values, checked, into a template.
func (p Provider) fill(s string, values map[string]string) string {
	for _, prm := range p.Params {
		if len(prm.Hosts) > 0 {
			s = strings.ReplaceAll(s, "{"+hostParam+"}", prm.host(values[prm.Name]))
		}
		s = strings.ReplaceAll(s, "{"+prm.Name+"}", values[prm.Name])
	}
	return s
}

// Endpoint is a provider's address for these parameter values, and the
// one host calls through it may reach.
func (p Provider) Endpoint(values map[string]string) (base, host string, err error) {
	v, err := p.Resolve(values)
	if err != nil {
		return "", "", err
	}
	base = p.fill(p.Base, v)
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("%s's address is not usable", p.ID)
	}
	return strings.TrimSuffix(base, "/"), u.Host, nil
}

// HeadersFor are the headers a route sends on every call, with its
// parameters' values put in.
func (p Provider) HeadersFor(values map[string]string) (map[string]string, error) {
	if len(p.Headers) == 0 {
		return nil, nil
	}
	v, err := p.Resolve(values)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(p.Headers))
	for k, h := range p.Headers {
		out[k] = p.fill(h, v)
	}
	return out, nil
}

// VersionFor is the Anthropic API version a call to model is sent: the
// older one for a Claude model numbered below 4.7 where the profile names
// one, and otherwise its own (empty for this build's).
func (p Provider) VersionFor(model string) string {
	if p.OlderVersion != "" && olderClaude(model) {
		return p.OlderVersion
	}
	return p.Version
}

// reClaude finds a Claude model's number in an id in any of the forms the
// clouds write it: claude-3-5-sonnet-20241022-v2:0,
// us.anthropic.claude-sonnet-4-5-20250929-v1:0, anthropic.claude-opus-4-7,
// global.anthropic.claude-fable-5-2. A date after the major number is not
// a minor one.
var reClaude = regexp.MustCompile(`claude-(?:[a-z]+-)?([0-9]+)(?:-([0-9])(?:[^0-9]|$))?`)

// olderClaude says whether model is a Claude model numbered below 4.7. An
// id that names no model (an inference profile's ARN) is not.
func olderClaude(model string) bool {
	m := reClaude.FindStringSubmatch(model)
	if m == nil {
		return false
	}
	major, minor := 0, 0
	fmt.Sscan(m[1], &major)
	if m[2] != "" {
		minor = int(m[2][0] - '0')
	}
	return major < 4 || (major == 4 && minor < 7)
}

// Catalogue is the providers known here.
type Catalogue struct {
	byID  map[string]Provider
	order []string
}

// Load is the built-in catalogue, with the operator's own file laid over
// it when there is one: a profile there with a built-in's id replaces it,
// and any other is added. Every profile is checked, and one that fails
// fails the load, saying which: a catalogue half-read is a route quietly
// pointed somewhere else.
func Load(overridePath string) (*Catalogue, error) {
	c := &Catalogue{byID: map[string]Provider{}}
	if err := c.add(builtIn, "the built-in catalogue"); err != nil {
		return nil, err
	}
	if overridePath != "" {
		b, err := atomicfile.Read(overridePath)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		default:
			if err := c.add(b, overridePath); err != nil {
				return nil, err
			}
		}
	}
	return c, nil
}

func (c *Catalogue) add(b []byte, from string) error {
	var doc struct {
		Providers []Provider `json:"providers"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("%s: %w", from, err)
	}
	seen := map[string]bool{}
	for _, p := range doc.Providers {
		if err := p.Check(); err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		if seen[p.ID] {
			return fmt.Errorf("%s lists %s twice", from, p.ID)
		}
		seen[p.ID] = true
		if _, had := c.byID[p.ID]; !had {
			c.order = append(c.order, p.ID)
		}
		c.byID[p.ID] = p
	}
	return nil
}

// Get is one provider.
func (c *Catalogue) Get(id string) (Provider, bool) {
	p, ok := c.byID[id]
	return p, ok
}

// All is every provider, by group in Groups' order and then by name.
func (c *Catalogue) All() []Provider {
	rank := map[string]int{}
	for i, g := range Groups {
		rank[g.ID] = i
	}
	out := make([]Provider, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Group] != rank[out[j].Group] {
			return rank[out[i].Group] < rank[out[j].Group]
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// GroupName is a group in a person's words.
func GroupName(id string) string {
	for _, g := range Groups {
		if g.ID == id {
			return g.Name
		}
	}
	return "Other"
}
