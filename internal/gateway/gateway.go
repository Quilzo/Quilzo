// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package gateway puts every model call behind one door: which endpoint,
// what happens when it fails, how much each caller may spend, and a record
// of what was spent.
//
// # What LiteLLM made obvious
//
// A team with one model key soon has five: a hosted model for quality, a
// local one for privacy, a cheaper one for volume. Each feature then grows its
// own client, its own retry, its own idea of a budget, and nobody can answer
// "what did the chatbot cost last week" or "what happens when the provider is
// down". LiteLLM's answer — one proxy with routes, fallbacks, virtual keys and
// budgets — is why it is everywhere. This is the same answer inside the
// program, with three differences.
//
// Keys are never stored. A route names the environment variable its key is
// in, so the configuration file can be committed, diffed and reviewed, and a
// leaked copy of it leaks nothing.
//
// Budgets are per caller, not per key. A public chatbot is a model endpoint
// anybody on the internet can reach; the public site limits each visitor, and
// a thousand visitors are still a thousand. A daily cap on the chatbot itself
// is what bounds the bill, and it fails closed: over budget, the chatbot
// answers without the model, from its pages, which is a worse answer and not
// an outage.
//
// The ledger records who asked, which route answered, how much and how long
// — never what was asked. Prompts hold what visitors typed and what the site
// says, and neither belongs in a log.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/spend"
)

// Route is one model endpoint.
type Route struct {
	Name string `json:"name"`
	// URL is an OpenAI-compatible base, like http://localhost:11434/v1.
	URL   string `json:"url"`
	Model string `json:"model"`
	// KeyEnv names the environment variable holding the key. Empty is a
	// keyless endpoint, which must be on this network.
	KeyEnv string `json:"key_env,omitempty"`
	// PriceIn and PriceOut are what a million input and output tokens cost
	// on this route, in the configuration's currency: "0.15", "0.60". Empty
	// is free, which a model on this machine is.
	PriceIn  string `json:"price_in,omitempty"`
	PriceOut string `json:"price_out,omitempty"`
	// Personal says this route may receive personal data: a model on this
	// machine, or a provider under an agreement to process it. Without it,
	// email addresses, telephone numbers and bank accounts are replaced
	// with placeholders before a prompt leaves, and put back in the answer.
	// Card numbers and credentials are replaced for every route.
	Personal bool `json:"personal,omitempty"`
	// Accepts is the highest class of data this route may be sent
	// (internal/dataclass): internal, which a route declaring nothing
	// accepts, confidential or restricted. A call carries the class of
	// what it holds when an agent's run that read the security register's
	// records makes it (dataclass.WithFloor), and goes to no route that
	// does not accept that. Personal data is masked by Personal, whatever
	// the class.
	Accepts dataclass.Class `json:"accepts,omitempty"`
	// Params are what this route's model is sent beside the conversation.
	Params RouteParams `json:"params,omitempty"`
	// Provider names a provider's profile (internal/provider): the route
	// then reaches that provider's host and nothing else, and sends its key
	// the way the provider takes it. ProviderParams fill the profile's
	// address (an Azure resource, an AWS region).
	Provider       string            `json:"provider,omitempty"`
	ProviderParams map[string]string `json:"provider_params,omitempty"`
	// KeySecret names the sealed credential holding the key (quilzo secret
	// set NAME), which is kept encrypted where KeyEnv's is in the
	// environment of every process the server starts. Used before KeyEnv.
	KeySecret string `json:"key_secret,omitempty"`
	// Role is an IAM role the route's calls are signed as, assumed with the
	// AWS identity this machine has: a model in another AWS account. Only
	// for a provider that signs with AWS.
	Role string `json:"role,omitempty"`
	// Draws says this route's model draws pictures (an images endpoint):
	// it is used for pictures and for nothing else, and PricePicture is
	// what one costs.
	Draws        bool   `json:"draws,omitempty"`
	PricePicture string `json:"price_picture,omitempty"`
	// Embeds says this route's model makes embeddings (an /embeddings
	// endpoint): it is used for embeddings and for nothing else, named by
	// what uses it (chatbot.embeddings), and PriceIn is what a million
	// tokens embedded cost.
	Embeds bool `json:"embeds,omitempty"`
	// Transcribes says this route's model turns recordings into timed
	// text (an /audio/transcriptions endpoint): it is used for that and
	// for nothing else, is sent a recording only when it is Personal (see
	// transcribe.go), and PriceMinute is what a minute of recording costs.
	Transcribes bool   `json:"transcribes,omitempty"`
	PriceMinute string `json:"price_minute,omitempty"`
	// Speaks says this route's model reads text aloud (an /audio/speech
	// endpoint): it is used for that and for nothing else, and PriceIn is
	// what a million tokens of text read cost, at four characters a token.
	Speaks bool `json:"speaks,omitempty"`
	// Films says this route's model makes video from a prompt (film.go):
	// it is used for that and nothing else, names a provider whose wire
	// makes video, and PriceVideo is what one costs.
	Films      bool   `json:"films,omitempty"`
	PriceVideo string `json:"price_video,omitempty"`
}

// RouteParams are the request fields one route needs. Nothing beyond the
// conversation and the caller's own limit is sent unless a route says so,
// because current frontier models refuse fields older ones accepted (see
// assist.Params).
type RouteParams struct {
	// MaxTokens names the output-limit field: max_tokens, the default, or
	// max_completion_tokens for OpenAI's reasoning models.
	MaxTokens string `json:"max_tokens,omitempty"`
	// Temperature and TopP are sent on every call through this route,
	// and are not sent at all when empty.
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	// Timeout is how long one call may take, such as "300s" for a model
	// that reasons at length; empty is the default of two minutes.
	Timeout string `json:"timeout,omitempty"`
	// AutoToolChoice sends "auto" where a caller forces a tool, for a model
	// that answers a forced choice with an error.
	AutoToolChoice bool `json:"auto_tool_choice,omitempty"`
	// Effort, Geo and Fallback are for a provider that speaks Anthropic's
	// Messages API (see internal/assist/anthropic.go), and are refused on
	// any other (Route.CheckWire). Effort is how hard the model thinks:
	// low, medium, high, xhigh or max. Geo is where it may run: us, or
	// global, which is the provider's default. Fallback lets the provider
	// answer a request its model declines with another of its own models,
	// for the models that take it.
	Effort   string `json:"effort,omitempty"`
	Geo      string `json:"geo,omitempty"`
	Fallback bool   `json:"server_fallback,omitempty"`
	// AskBase64 asks a route that draws for the picture itself
	// (response_format=b64_json), for an endpoint that otherwise answers
	// with a link, which is never fetched. OpenAI's current image models
	// refuse the field, so it is sent only when a route says so.
	AskBase64 bool `json:"ask_base64,omitempty"`
}

// Fixed says the route is sent a temperature of 0, under which its model
// gives the same answer to the same question every time: a decider's
// asks, whose agreement is the measure of how sure it is, go to no such
// route (assist.WithSampling).
func (p RouteParams) Fixed() bool { return p.Temperature != nil && *p.Temperature == 0 }

// Check refuses parameters that could not be sent.
func (p RouteParams) Check() error {
	switch p.MaxTokens {
	case "", "max_tokens", "max_completion_tokens":
	default:
		return fmt.Errorf("max_tokens names the output-limit field: max_tokens or max_completion_tokens, not %q", p.MaxTokens)
	}
	// Written so that NaN, which compares false with everything, is refused
	// too: it could not be written back as JSON.
	if p.Temperature != nil && !(*p.Temperature >= 0 && *p.Temperature <= 2) {
		return fmt.Errorf("temperature is between 0 and 2")
	}
	if p.TopP != nil && !(*p.TopP > 0 && *p.TopP <= 1) {
		return fmt.Errorf("top_p is more than 0 and at most 1")
	}
	if p.Timeout != "" {
		d, err := time.ParseDuration(p.Timeout)
		if err != nil || d < time.Second || d > 30*time.Minute {
			return fmt.Errorf("timeout is a duration from 1s to 30m, such as 300s")
		}
	}
	switch p.Effort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		return fmt.Errorf("effort is low, medium, high, xhigh or max, not %q", p.Effort)
	}
	switch p.Geo {
	case "", "us", "global":
	default:
		return fmt.Errorf("geo is us or global, not %q", p.Geo)
	}
	return nil
}

// The protocols a route's provider speaks (internal/provider).
const (
	WireOpenAI           = "openai-chat"
	WireAnthropic        = "anthropic-messages"
	WireAnthropicVertex  = "anthropic-vertex"
	WireAnthropicBedrock = "anthropic-bedrock"
	WireBedrockConverse  = "bedrock-converse"
	WireVeo              = "google-veo"
	WireFalQueue         = "fal-queue"
)

// CheckWire refuses parameters the route's protocol cannot carry: a route
// with no provider speaks OpenAI's chat completions. A field a model
// refuses fails every call through the route, and the route would rest
// with nobody told why, so it is refused where the route is made. Lacks
// are the Messages API's parameters the route's provider does not take
// (geo, fallback), as its profile says.
func (r Route) CheckWire(wire string, lacks ...string) error {
	p := r.Params
	video := wire == WireVeo || wire == WireFalQueue
	if r.Films && !video {
		return fmt.Errorf("route %s makes video, and names no provider that does (quilzo gateway providers: "+
			"google-veo, fal)", r.Name)
	}
	if video && !r.Films {
		return fmt.Errorf("route %s names a provider that makes video and nothing else: add --films", r.Name)
	}
	switch wire {
	case WireVeo, WireFalQueue:
		if p != (RouteParams{}) {
			return fmt.Errorf("route %s makes video, and takes none of a conversation's parameters", r.Name)
		}
	case "", WireOpenAI:
		if p.Effort != "" || p.Geo != "" || p.Fallback {
			return fmt.Errorf("route %s: effort, geo and server fallback are for a provider that speaks "+
				"Anthropic's Messages API, and this one speaks OpenAI's chat completions", r.Name)
		}
	case WireAnthropic, WireAnthropicVertex, WireAnthropicBedrock:
		if p.Temperature != nil || p.TopP != nil {
			return fmt.Errorf("route %s: Anthropic's Messages API refuses temperature and top_p on every model", r.Name)
		}
		if p.MaxTokens != "" && p.MaxTokens != "max_tokens" {
			return fmt.Errorf("route %s: Anthropic's Messages API takes max_tokens, not %s", r.Name, p.MaxTokens)
		}
		if !r.speaksWords() {
			return fmt.Errorf("route %s: Anthropic's models answer in words, and neither draw, make embeddings, "+
				"transcribe nor speak", r.Name)
		}
		if wire != WireAnthropic {
			lacks = append(lacks, "geo", "fallback")
		}
		for _, l := range lacks {
			switch {
			case l == "geo" && p.Geo != "":
				return fmt.Errorf("route %s: its provider does not take geo; where the model runs is the "+
					"region, location or inference profile the route names", r.Name)
			case l == "fallback" && p.Fallback:
				return fmt.Errorf("route %s: its provider does not answer a declined request with another "+
					"model (server fallback); give the route a fallback route instead", r.Name)
			}
		}
	case WireBedrockConverse:
		if p.Effort != "" || p.Geo != "" || p.Fallback {
			return fmt.Errorf("route %s: effort, geo and server fallback are Anthropic's Messages API's, and "+
				"this route speaks Amazon Bedrock's Converse API", r.Name)
		}
		if p.MaxTokens != "" && p.MaxTokens != "max_tokens" {
			return fmt.Errorf("route %s: Converse takes its own output limit, not %s", r.Name, p.MaxTokens)
		}
		if !r.speaksWords() {
			return fmt.Errorf("route %s: Converse answers in words, and neither draws, makes embeddings, "+
				"transcribes nor speaks", r.Name)
		}
	default:
		return fmt.Errorf("route %s: its provider speaks %q, which this build does not", r.Name, wire)
	}
	return nil
}

// String says what the route sends beyond the conversation, for the pages
// and commands that list routes; empty when it sends nothing more.
func (p RouteParams) String() string {
	var parts []string
	if p.MaxTokens != "" {
		parts = append(parts, p.MaxTokens)
	}
	if p.Temperature != nil {
		parts = append(parts, "temperature "+strconv.FormatFloat(*p.Temperature, 'g', -1, 64))
	}
	if p.TopP != nil {
		parts = append(parts, "top_p "+strconv.FormatFloat(*p.TopP, 'g', -1, 64))
	}
	if p.Timeout != "" {
		parts = append(parts, p.Timeout+" a call")
	}
	if p.AutoToolChoice {
		parts = append(parts, "auto tool choice")
	}
	if p.Effort != "" {
		parts = append(parts, "effort "+p.Effort)
	}
	if p.Geo != "" {
		parts = append(parts, "runs in "+map[string]string{"us": "the US", "global": "any region"}[p.Geo])
	}
	if p.Fallback {
		parts = append(parts, "server fallback")
	}
	if p.AskBase64 {
		parts = append(parts, "asks for base64")
	}
	return strings.Join(parts, ", ")
}

// Model is the route's parameters as the model client takes them, and the
// time one call may take (zero is the client's default).
func (p RouteParams) Model() (assist.Params, time.Duration) {
	var d time.Duration
	if p.Timeout != "" {
		d, _ = time.ParseDuration(p.Timeout)
	}
	return assist.Params{MaxTokensField: p.MaxTokens, Temperature: p.Temperature, TopP: p.TopP,
		AutoToolChoice: p.AutoToolChoice, Effort: p.Effort, Geo: p.Geo, Fallback: p.Fallback,
		AskBase64: p.AskBase64}, d
}

// Budget bounds one caller.
type Budget struct {
	// Consumer is who is calling: "chatbot:help", "assist", "agent:triage",
	// or "*" for everybody without a budget of their own.
	Consumer string `json:"consumer"`
	// PerMinute is calls per minute. Zero is unlimited.
	PerMinute int `json:"per_minute,omitempty"`
	// CharsPerDay bounds prompt plus reply, in characters. Characters rather
	// than tokens because every provider counts tokens differently and a
	// budget has to mean the same thing whichever route answered; roughly
	// four characters to a token. Zero is unlimited.
	CharsPerDay int `json:"chars_per_day,omitempty"`
	// TokensPerDay bounds tokens, as the providers report them. Zero is
	// unlimited.
	TokensPerDay int `json:"tokens_per_day,omitempty"`
	// MoneyPerDay and MoneyPerMonth bound spending in the configuration's
	// currency, at the routes' prices: "5.00". Empty is unlimited.
	MoneyPerDay   string `json:"money_per_day,omitempty"`
	MoneyPerMonth string `json:"money_per_month,omitempty"`
}

// Config is the gateway's declaration.
type Config struct {
	// Routes in fallback order: the first that answers is used.
	Routes  []Route  `json:"routes"`
	Budgets []Budget `json:"budgets,omitempty"`
	// Currency is what the prices and money budgets are in: ISO 4217, like
	// USD or EUR. Required once anything has a price.
	Currency string `json:"currency,omitempty"`

	// seen is the file Load read this from, which Save holds the file to
	// (atomicfile.WriteOver); zero for a declaration not read from one.
	seen atomicfile.Seen
}

var (
	reName = lazyre.New(`^[a-z0-9][a-z0-9-]{0,39}$`)
	reEnv  = lazyre.New(`^[A-Z_][A-Z0-9_]{0,63}$`)
	// A caller is a kind and a name. The name may be what single sign-on
	// gives a person, an email address, so door:dana@quilzo.io and
	// today:dana@quilzo.io can carry a budget as person: always could.
	reWho    = lazyre.New(`^(\*|[a-z][a-z0-9-]*(:[A-Za-z0-9._@+-]{1,254})?)$`)
	reModelN = lazyre.New(`^[A-Za-z0-9._:/@-]{1,200}$`)
	// reRole is an IAM role's ARN, as internal/cloudauth takes it.
	reRole = lazyre.New(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]{1,512}$`)
)

// Validate refuses a declaration that could not work.
// reSecret is a sealed credential's name, and reProvider a provider's id
// or a parameter's name.
var (
	reSecret   = lazyre.New(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	reProvider = lazyre.New(`^[a-z0-9][a-z0-9-]{0,40}$`)
)

func (c Config) Validate() error { return c.validate(validCurrency) }

// validate is Validate with the test a currency is held to: the ISO 4217
// list when a declaration is written, and only a code's shape when one
// stored before is read (Load).
func (c Config) validate(isCurrency func(string) bool) error {
	// The currency first, so a declaration in ETH is told what ETH is, not
	// that its priced routes name no currency.
	if c.Currency != "" && !isCurrency(c.Currency) {
		return fmt.Errorf("the gateway's currency: %w", spend.CheckCurrency(c.Currency))
	}
	seen := map[string]bool{}
	for _, r := range c.Routes {
		if !reName.MatchString(r.Name) {
			return fmt.Errorf("%q is not a usable route name", r.Name)
		}
		if seen[r.Name] {
			return fmt.Errorf("the route %s is declared twice", r.Name)
		}
		seen[r.Name] = true
		u, err := url.Parse(r.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
			u.User != nil {
			return fmt.Errorf("route %s: %q is not an http(s) address", r.Name, r.URL)
		}
		if !reModelN.MatchString(r.Model) {
			return fmt.Errorf("route %s: %q is not a model name", r.Name, r.Model)
		}
		if r.KeyEnv != "" && !reEnv.MatchString(r.KeyEnv) {
			return fmt.Errorf("route %s: %q is not an environment variable name; "+
				"the key itself is never written here", r.Name, r.KeyEnv)
		}
		if r.KeySecret != "" && !reSecret.MatchString(r.KeySecret) {
			return fmt.Errorf("route %s: %q is not a credential's name (quilzo secret set NAME); "+
				"the key itself is never written here", r.Name, r.KeySecret)
		}
		if r.Provider != "" && !reProvider.MatchString(r.Provider) {
			return fmt.Errorf("route %s: %q is not a provider (quilzo gateway providers)", r.Name, r.Provider)
		}
		if r.Role != "" && (r.Provider == "" || !reRole.MatchString(r.Role)) {
			return fmt.Errorf("route %s: %q is not an IAM role's ARN (arn:aws:iam::ACCOUNT:role/NAME) on a "+
				"provider's route", r.Name, r.Role)
		}
		for k, v := range r.ProviderParams {
			if !reProvider.MatchString(k) || len(v) > 200 || strings.ContainsAny(v, "/?#@: \t\r\n") {
				return fmt.Errorf("route %s: %s=%q is not a provider's parameter", r.Name, k, v)
			}
		}
		if err := r.Params.Check(); err != nil {
			return fmt.Errorf("route %s: %w", r.Name, err)
		}
		// A route with only an address speaks OpenAI's chat completions;
		// one with a provider is checked against its provider's protocol
		// where the catalogue is read (CheckWire).
		if r.Provider == "" {
			if err := r.CheckWire(""); err != nil {
				return err
			}
		}
		in, out, err := r.prices()
		if err != nil {
			return err
		}
		if r.Accepts != "" && (!r.Accepts.Valid() || r.Accepts == dataclass.Public) {
			return fmt.Errorf("route %s accepts %q; a route accepts internal data (the default), confidential "+
				"or restricted, since every route is sent the working record", r.Name, string(r.Accepts))
		}
		if r.Params.AskBase64 && !r.Draws {
			return fmt.Errorf("route %s asks for a picture's bytes and does not draw", r.Name)
		}
		jobs := 0
		for _, on := range []bool{r.Draws, r.Embeds, r.Transcribes, r.Speaks, r.Films} {
			if on {
				jobs++
			}
		}
		if jobs > 1 {
			return fmt.Errorf("route %s draws, makes embeddings, transcribes, speaks or makes video: one of them", r.Name)
		}
		if r.PriceMinute != "" {
			pm, perr := ParseMoney(r.PriceMinute)
			if perr != nil {
				return fmt.Errorf("route %s's price of a minute: %w", r.Name, perr)
			}
			if pm > 0 && !r.Transcribes {
				return fmt.Errorf("route %s has a price a minute and does not transcribe", r.Name)
			}
			if pm > 0 && !isCurrency(c.Currency) {
				return fmt.Errorf("route %s has prices and the configuration names no currency (USD, EUR, …)", r.Name)
			}
		}
		if r.PriceVideo != "" {
			if !r.Films {
				return fmt.Errorf("route %s has a price for a video and makes none", r.Name)
			}
			vid, perr := ParseMoney(r.PriceVideo)
			if perr != nil {
				return fmt.Errorf("route %s's price of a video: %w", r.Name, perr)
			}
			if vid > 0 && !isCurrency(c.Currency) {
				return fmt.Errorf("route %s has prices and the configuration names no currency (USD, EUR, …)", r.Name)
			}
		}
		if r.PricePicture != "" {
			pic, perr := ParseMoney(r.PricePicture)
			if perr != nil {
				return fmt.Errorf("route %s's price of a picture: %w", r.Name, perr)
			}
			if pic > 0 && !isCurrency(c.Currency) {
				return fmt.Errorf("route %s has prices and the configuration names no currency (USD, EUR, …)", r.Name)
			}
		}
		if (in > 0 || out > 0) && !isCurrency(c.Currency) {
			return fmt.Errorf("route %s has prices and the configuration names no currency (USD, EUR, …)", r.Name)
		}
	}
	who := map[string]bool{}
	for _, b := range c.Budgets {
		if !reWho.MatchString(b.Consumer) {
			return fmt.Errorf("%q is not a caller; use chatbot:NAME, assist, "+
				"agent:NAME or *", b.Consumer)
		}
		if who[b.Consumer] {
			return fmt.Errorf("%s has two budgets", b.Consumer)
		}
		who[b.Consumer] = true
		if b.PerMinute < 0 || b.CharsPerDay < 0 || b.TokensPerDay < 0 {
			return fmt.Errorf("%s's budget is negative", b.Consumer)
		}
		day, month, err := b.caps()
		if err != nil {
			return err
		}
		if (day > 0 || month > 0) && !isCurrency(c.Currency) {
			return fmt.Errorf("%s has a money budget and the configuration names no currency", b.Consumer)
		}
	}
	return nil
}

// BudgetFor is the budget that applies to a caller: its own, or "*".
func (c Config) BudgetFor(consumer string) (Budget, bool) {
	var star *Budget
	for i := range c.Budgets {
		if c.Budgets[i].Consumer == consumer {
			return c.Budgets[i], true
		}
		if c.Budgets[i].Consumer == "*" {
			star = &c.Budgets[i]
		}
	}
	if star != nil {
		return *star, true
	}
	return Budget{}, false
}

// Load reads a declaration; a missing file is (nil, nil), meaning no gateway
// is configured and callers use the single configured model as before.
func Load(path string) (*Config, error) {
	b, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s is not a gateway declaration: %w", path, err)
	}
	// A currency read here is held only to a code's shape. One stored when
	// any three capital letters passed may be one ISO 4217 does not list
	// (BTC, XAU, a currency since withdrawn), and refusing to read it
	// stopped every model call through the gateway, and the commands and
	// the screen that would put it right, which read the declaration first.
	// The gateway counts money in millionths whatever the code is; Save
	// refuses to write such a code again.
	if err := c.validate(storedCurrency); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.seen = atomicfile.Saw(b)
	return &c, nil
}

// First is the declaration to start from where Load found none. It is
// written only while there still is none: of two people adding the first
// model at once, each on an empty one of their own, the later wrote over the
// earlier and nobody was told.
func First() *Config { return &Config{seen: atomicfile.Saw(nil)} }

// ErrChanged is a declaration saved over a file that changed since it was
// read: by the admin and the command line at once, or two administrators.
var ErrChanged = errors.New("the gateway declaration was changed by somebody else while this change was " +
	"being made, so nothing was saved: make the change again")

// Save writes a declaration. One read with Load is written only over the
// file it was read from, under the file's lock: a change made from the
// admin and another from the command line at once each wrote what it had
// read, and the first was lost, a route removed coming back with it. The
// later one is refused with ErrChanged, and made again on what is there.
func Save(path string, c *Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.WriteOver(path, b, 0o600, &c.seen); errors.Is(err, atomicfile.ErrChanged) {
		return ErrChanged
	} else if err != nil {
		return err
	}
	return nil
}

// Model is what callers use: the same two methods as internal/assist's.
type Model interface {
	Complete(ctx context.Context, system, user string) (string, error)
	Name() string
}

// ErrBudget is a call refused because its caller has spent its budget.
var ErrBudget = errors.New("over budget")

// ErrNoRoute is every route failing or none configured.
var ErrNoRoute = errors.New("no model answered")

// Build turns a route into a model. Supplied by the caller, so tests drive
// the gateway with fakes and the program with internal/assist.
type Build func(Route) (Model, error)

// Failure handling: a route that fails this many times in a row is skipped
// for Cooldown, then tried again.
const (
	FailuresBeforeCooldown = 3
	Cooldown               = time.Minute
)

// Gateway is the running door.
type Gateway struct {
	cfg    Config
	build  Build
	ledger *Ledger
	now    func() time.Time

	// Cut reports a route the shield has cut, which is skipped as a route
	// resting after failures is (internal/shield). Nil cuts nothing.
	Cut func(route string) (Cut, bool)
	// HasSecret reports whether a sealed credential is kept, for a route
	// whose key is one (Route.KeySecret); nil is none kept.
	HasSecret func(name string) bool
	// OnTrouble is told what the shield should know: a caller that spent
	// its budget ("spent", with the consumer), a route the provider
	// refused for its spend cap or its key ("route-spent", "route-auth",
	// with the route), and the usage ledger's file refusing records
	// ("ledger", with why) and taking them again ("ledger-written"). Nil
	// tells nobody.
	OnTrouble func(kind, subject string)
	// OnMasked is told when personal data or a credential was taken out of
	// a prompt: the caller, the route, and how many of each kind.
	OnMasked func(consumer, route string, counts map[string]int)
	// OwnDomains are the site's own email domains, published on purpose
	// and not masked.
	OwnDomains []string

	mu      sync.Mutex
	models  map[string]Model
	fails   map[string]int
	downTil map[string]time.Time
	// trouble is what a provider last refused each route for (Trouble).
	trouble map[string]string
	calls   map[string][]time.Time

	// gate is held while budgets are asked, so that two calls are not each
	// let in for what is left for one; going is what is asked and has not
	// ended, by who it is charged to.
	gate  sync.Mutex
	going map[string]inFlight
}

// New starts a gateway.
func New(cfg Config, build Build, ledger *Ledger) *Gateway {
	return &Gateway{cfg: cfg, build: build, ledger: ledger, now: time.Now,
		models: map[string]Model{}, fails: map[string]int{},
		downTil: map[string]time.Time{}, trouble: map[string]string{}, calls: map[string][]time.Time{}, going: map[string]inFlight{}}
}

// WithClock sets the clock, for tests.
func (g *Gateway) WithClock(now func() time.Time) *Gateway { g.now = now; return g }

// For is the model a caller uses. Also are others the call is charged to
// as well, each against its own budget: an agent's run is charged to the
// agent and to the person who started it, so neither can spend past its
// own limit through the other.
func (g *Gateway) For(consumer string, also ...string) Model {
	return &bound{g: g, consumers: append([]string{consumer}, also...)}
}

// ForModel is For, trying first the route that serves model, by the name
// its provider gives it or by the route's own name, and then the others in
// their order. A model no route serves leaves the order as it is: an agent
// written for a model is still answered when that model is not here.
func (g *Gateway) ForModel(model, consumer string, also ...string) Model {
	return &bound{g: g, consumers: append([]string{consumer}, also...), pick: pick{first: g.RouteServing(model)}}
}

// RouteServing is the route that serves a model, by the name its provider
// gives it or by the route's own name, or "" when none does.
func (g *Gateway) RouteServing(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	for _, r := range g.cfg.Routes {
		if r.Name == model {
			return r.Name
		}
	}
	for _, r := range g.cfg.Routes {
		if strings.EqualFold(r.Model, model) {
			return r.Name
		}
	}
	return ""
}

// ForRoute is For through one route and no other: no fallback, so a call
// is answered by the model that route names or not at all. A reviewer
// meant to be a second model is only that if it cannot fall back to the
// first.
func (g *Gateway) ForRoute(route, consumer string, also ...string) Model {
	return &bound{g: g, consumers: append([]string{consumer}, also...), pick: pick{only: route}}
}

// Stronger is a route to another model than the one route names, for work
// that one could not do, or "" when there is none. What a model is worth is
// known here only by its price: the dearest of those dearer than it, and
// where neither has a price, the next one connected.
func (g *Gateway) Stronger(route string) string {
	price := func(r Route) Money {
		in, out, _ := r.prices() // Checked when the configuration was.
		return in + out
	}
	i := slices.IndexFunc(g.cfg.Routes, func(r Route) bool { return r.Name == route })
	if i < 0 {
		return ""
	}
	than, most, found := g.cfg.Routes[i], Money(-1), ""
	for _, r := range g.cfg.Routes {
		p := price(r)
		if !r.speaksWords() || strings.EqualFold(r.Model, than.Model) ||
			p <= most || p <= price(than) && p+price(than) > 0 {
			continue
		}
		most, found = p, r.Name
	}
	return found
}

// HasRoute reports whether a route is declared.
func (g *Gateway) HasRoute(name string) bool {
	for _, r := range g.cfg.Routes {
		if r.Name == name {
			return true
		}
	}
	return false
}

// FirstRoute is the route every caller tries first.
func (g *Gateway) FirstRoute() string {
	if len(g.cfg.Routes) == 0 {
		return ""
	}
	return g.cfg.Routes[0].Name
}

type bound struct {
	g         *Gateway
	consumers []string
	pick      pick
}

// pick is which routes a binding uses: only one, when only is set, or all
// of them with first tried before the rest.
type pick struct {
	only, first string
}

func (b *bound) Name() string { return "gateway:" + b.consumers[0] }

// Serves is the route a call through this binding asks first, and the
// model that route names: what an evaluation says it measured, and what
// earned autonomy compares that with before a run. Name says who is
// charged and stays the same whatever the route reaches, so an agent
// measured on one model kept what it earned when its route was pointed at
// another. A route a call would pass over, resting after failures, cut by
// the shield or not one for words, is passed over here too. Both are
// empty when no route would be asked.
func (b *bound) Serves() (route, model string) { return b.serves(false) }

// ServesSampled is Serves for a call made as one of several asks whose
// agreement is measured (assist.WithSampling), which passes over a route
// sent a temperature of 0 as well: the model a decider is answered by, and
// so the one its evaluation measures and its deciding alone is earned on.
func (b *bound) ServesSampled() (route, model string) { return b.serves(true) }

func (b *bound) serves(sampled bool) (route, model string) {
	now := b.g.now()
	for _, r := range b.g.routesFor(b.pick) {
		if !r.speaksWords() || (sampled && r.Params.Fixed()) {
			continue
		}
		b.g.mu.Lock()
		down := now.Before(b.g.downTil[r.Name])
		b.g.mu.Unlock()
		if down || (b.g.cutOff(r.Name) != "") {
			continue
		}
		return r.Name, r.Model
	}
	return "", ""
}

func (b *bound) Complete(ctx context.Context, system, user string) (string, error) {
	out, _, _, _, err := b.g.complete(ctx, b.consumers, b.pick, system, user)
	return out, err
}

// CompleteMetered is Complete with what the call used.
func (b *bound) CompleteMetered(ctx context.Context, system, user string) (string, assist.Usage, error) {
	out, u, _, _, err := b.g.complete(ctx, b.consumers, b.pick, system, user)
	return out, u, err
}

// CompleteCosted is Complete with what the call used and what it cost, in
// millionths of the configuration's currency.
func (b *bound) CompleteCosted(ctx context.Context, system, user string) (string, assist.Usage, int64, error) {
	out, u, cost, _, err := b.g.complete(ctx, b.consumers, b.pick, system, user)
	return out, u, int64(cost), err
}

// CompleteAnswered is CompleteCosted with the model that answered, as the
// route that answered names it. That is not always the route Serves
// names: a route that fails is passed over for the next, and a record of
// who wrote something has to say who did, not who was asked first.
func (b *bound) CompleteAnswered(ctx context.Context, system, user string) (string, string, assist.Usage, int64, error) {
	out, u, cost, model, err := b.g.complete(ctx, b.consumers, b.pick, system, user)
	return out, model, u, int64(cost), err
}

// Currency is what costs are in.
func (g *Gateway) Currency() string { return g.cfg.Currency }

// TodaySpend is what a caller has spent today, at the routes' prices.
func (g *Gateway) TodaySpend(consumer string, now time.Time) Money {
	return g.ledger.TodayCost(consumer, now)
}

// ErrUnwritable is a budget refused because the ledger's file cannot be
// written. It is also ErrBudget, and it is not the caller having spent: it
// is told to OnTrouble as the ledger's trouble, never as "spent".
var ErrUnwritable = errors.New("the usage ledger cannot be written")

// note records a call in the ledger and tells OnTrouble when the ledger's
// file stops taking records ("ledger", with the reason) and when it takes
// them again ("ledger-written").
func (g *Gateway) note(u Usage) {
	started, ended := g.ledger.record(u)
	if g.OnTrouble == nil {
		return
	}
	switch {
	case started:
		_, err := g.ledger.Unwritten()
		why := "the file refused a record"
		if err != nil {
			why = err.Error()
		}
		g.OnTrouble("ledger", why)
	case ended:
		g.OnTrouble("ledger-written", g.ledger.path)
	}
}

// replyGuess is how many tokens a call still going is taken to come back
// with, for a budget that others are asked against meanwhile.
const replyGuess = 500

// admit checks a call against every budget it is charged to, and counts it
// against them as going until done is called, which is after it was noted.
//
// What a call uses is known when it ends. Counted only then, all that were
// asked at the same moment found the same budget left: two hundred visitors
// at one chatbot spent two hundred times what was left of its day.
func (g *Gateway) admit(consumers []string, chars int) (done func(), err error) {
	g.gate.Lock()
	defer g.gate.Unlock()
	for _, c := range consumers {
		if err := g.admitOne(c, chars); err != nil {
			return nil, err
		}
	}
	guess := assist.Usage{In: chars / 4, Out: replyGuess}
	one := inFlight{chars: chars, tokens: guess.In + guess.Out}
	for _, r := range g.cfg.Routes {
		if r.speaksWords() {
			one.cost = r.costs(guess)
			break
		}
	}
	count := func(by int) {
		for _, c := range consumers {
			f := g.going[c]
			f.chars, f.tokens, f.cost = f.chars+by*one.chars, f.tokens+by*one.tokens, f.cost+Money(by)*one.cost
			if g.going[c] = f; f == (inFlight{}) {
				delete(g.going, c)
			}
		}
	}
	count(1)
	return sync.OnceFunc(func() {
		g.gate.Lock()
		defer g.gate.Unlock()
		count(-1)
	}), nil
}

// inFlight is what a caller's calls that have not ended are taken to use.
type inFlight struct {
	chars, tokens int
	cost          Money
}

// speaksWords reports whether a route answers in words.
func (r Route) speaksWords() bool {
	return !r.Draws && !r.Embeds && !r.Transcribes && !r.Speaks && !r.Films
}

func (g *Gateway) admitOne(consumer string, chars int) error {
	going := g.going[consumer]
	b, ok := g.cfg.BudgetFor(consumer)
	if !ok {
		return nil
	}
	// A budget is counted from the ledger's file after a restart. While the
	// file cannot be written, a call spends what a restart would forget, so
	// a caller with a budget waits; one without has nothing to forget.
	if n, err := g.ledger.Unwritten(); err != nil {
		return fmt.Errorf("%w: %w (%v), and %d call(s) wait to be written down; "+
			"%s has a budget, which a restart would refill",
			ErrBudget, ErrUnwritable, err, n, consumer)
	}
	now := g.now()
	if g.ledger != nil {
		// Spending is known only after a call, so a cap stops the next call
		// once it is reached rather than the one that crosses it: the
		// overshoot is one call, and the ledger says exactly how much.
		// Those still going count as what they are likely to use (admit).
		if b.TokensPerDay > 0 {
			if used := g.ledger.TodayTokens(consumer, now) + going.tokens; used >= b.TokensPerDay {
				return fmt.Errorf("%w: %s has used %d of %d tokens today", ErrBudget, consumer, used, b.TokensPerDay)
			}
		}
		day, month, _ := b.caps()
		if day > 0 {
			if spent := g.ledger.TodayCost(consumer, now) + going.cost; spent >= day {
				return fmt.Errorf("%w: %s has spent %s of %s %s today", ErrBudget, consumer, spent, day, g.cfg.Currency)
			}
		}
		if month > 0 {
			if spent := g.ledger.MonthCost(consumer, now) + going.cost; spent >= month {
				return fmt.Errorf("%w: %s has spent %s of %s %s this month", ErrBudget, consumer, spent, month, g.cfg.Currency)
			}
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if b.PerMinute > 0 {
		recent := g.calls[consumer][:0]
		for _, t := range g.calls[consumer] {
			if now.Sub(t) < time.Minute {
				recent = append(recent, t)
			}
		}
		g.calls[consumer] = recent
		if len(recent) >= b.PerMinute {
			return fmt.Errorf("%w: %s has made %d calls this minute, its limit",
				ErrBudget, consumer, len(recent))
		}
		g.calls[consumer] = append(g.calls[consumer], now)
	}
	if b.CharsPerDay > 0 && g.ledger != nil {
		if used := g.ledger.Today(consumer, now) + going.chars; used+chars > b.CharsPerDay {
			return fmt.Errorf("%w: %s has used %d of %d characters today",
				ErrBudget, consumer, used, b.CharsPerDay)
		}
	}
	return nil
}

func (g *Gateway) model(r Route) (Model, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if m, ok := g.models[r.Name]; ok {
		return m, nil
	}
	m, err := g.build(r)
	if err != nil {
		return nil, err
	}
	g.models[r.Name] = m
	return m, nil
}

func (g *Gateway) complete(ctx context.Context, consumers []string, p pick, system, user string) (out string, used assist.Usage, cost Money, model string, err error) {
	err = assist.Again(ctx, func() error {
		var err error
		out, used, cost, model, err = g.completeOnce(ctx, consumers, p, system, user)
		return err
	})
	return out, used, cost, model, err
}

func (g *Gateway) completeOnce(ctx context.Context, consumers []string, p pick, system, user string) (string, assist.Usage, Money, string, error) {
	consumer, also := consumers[0], consumers[1:]
	in := len(system) + len(user)
	done, err := g.admit(consumers, in)
	if err != nil {
		g.note(Usage{At: g.now(), Consumer: consumer, Also: also, In: in, Outcome: "over-budget"})
		if g.OnTrouble != nil && !errors.Is(err, ErrUnwritable) {
			g.OnTrouble("spent", consumer)
		}
		return "", assist.Usage{}, 0, "", err
	}
	defer done()
	if len(g.cfg.Routes) == 0 {
		return "", assist.Usage{}, 0, "", ErrNoRoute
	}
	var errs []string
	// last is the newest failure as it was (unanswered).
	var last error
	for _, r := range g.routesFor(p) {
		// A route that draws pictures, makes embeddings or transcribes is
		// not asked for words.
		if !r.speaksWords() {
			continue
		}
		if why := refusesClass(ctx, r); why != "" {
			errs = append(errs, r.Name+": "+why)
			continue
		}
		if assist.Sampling(ctx) && r.Params.Fixed() {
			errs = append(errs, r.Name+": it is sent a temperature of 0, so it gives one answer however often "+
				"it is asked, and this is one of several asks whose agreement is measured")
			continue
		}
		g.mu.Lock()
		down := g.now().Before(g.downTil[r.Name])
		g.mu.Unlock()
		if down {
			// Its rest ends, so whoever can wait may ask again.
			errs, last = append(errs, r.Name+": resting after repeated failures"), errResting
			continue
		}
		if why := g.cutOff(r.Name); why != "" {
			errs, last = append(errs, r.Name+": "+why), errCut
			continue
		}
		m, err := g.model(r)
		if err != nil {
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		start := g.now()
		var out string
		var used assist.Usage
		// What may not leave for this route is replaced first, and put back
		// in what comes back: see internal/pii/mask.go.
		mask := &pii.Masker{Allowed: g.OwnDomains, Secrets: codescan.SecretSpans}
		sys, usr, hidden := visible(system, user)
		sys, usr = mask.Mask(sys, r.Personal), mask.Mask(usr, r.Personal)
		if mm, ok := m.(assist.Metered); ok {
			out, used, err = mm.CompleteMetered(ctx, sys, usr)
		} else {
			if out, err = m.Complete(ctx, sys, usr); err == nil {
				used = assist.Estimate(sys+usr, out)
			}
		}
		out = mask.Restore(out)
		masked := mask.Masked()
		if hidden > 0 {
			masked["invisible"] = hidden
		}
		if len(masked) > 0 && g.OnMasked != nil {
			g.OnMasked(consumer, r.Name, masked)
		}
		took := g.now().Sub(start)
		if err != nil {
			kind := g.failure(ctx, r.Name, err)
			g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name,
				Model: r.Model, In: in, Millis: took.Milliseconds(), Outcome: kind.outcome(),
				TokensIn: used.In, TokensOut: used.Out, Estimated: !used.Reported, Cost: r.costs(used)})
			if kind != unavailable {
				return "", used, r.costs(used), r.Model, err
			}
			errs, last = append(errs, r.Name+": "+err.Error()), err
			continue
		}
		g.mu.Lock()
		g.fails[r.Name] = 0
		g.mu.Unlock()
		cost := r.costs(used)
		g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name,
			Model: r.Model, In: in, Out: len(out), Millis: took.Milliseconds(),
			TokensIn: used.In, TokensOut: used.Out, Estimated: !used.Reported, Cost: cost,
			Masked: masked, Outcome: "ok"})
		return out, used, cost, r.Model, nil
	}
	if p.only != "" && len(errs) == 0 {
		return "", assist.Usage{}, 0, "", fmt.Errorf("%w: the route %s is not declared", ErrNoRoute, p.only)
	}
	return "", assist.Usage{}, 0, "", &unanswered{said: fmt.Sprintf("%v: %s", ErrNoRoute, strings.Join(errs, "; ")), last: last}
}

// painter is a model that draws.
type painter interface {
	Paint(ctx context.Context, prompt, size string) (assist.Picture, error)
}

// Paint draws a picture through the routes that draw, in order, as
// consumers: charged to each against its budget, recorded in the ledger,
// with personal data and credentials taken out of the prompt first (a
// picture's prompt has nothing to put them back into), and a route that
// fails resting as any other does. It is how a picture is asked for, so
// drawing is not a way round the budgets and the record words are under.
func (g *Gateway) Paint(ctx context.Context, consumers []string, prompt, size string) (assist.Picture, Money, error) {
	consumer, also := consumers[0], consumers[1:]
	in := len(prompt)
	done, err := g.admit(consumers, in)
	if err != nil {
		g.note(Usage{At: g.now(), Consumer: consumer, Also: also, In: in, Outcome: "over-budget"})
		if g.OnTrouble != nil && !errors.Is(err, ErrUnwritable) {
			g.OnTrouble("spent", consumer)
		}
		return assist.Picture{}, 0, err
	}
	defer done()
	var errs []string
	for _, r := range g.cfg.Routes {
		if !r.Draws {
			continue
		}
		if why := refusesClass(ctx, r); why != "" {
			errs = append(errs, r.Name+": "+why)
			continue
		}
		g.mu.Lock()
		down := g.now().Before(g.downTil[r.Name])
		g.mu.Unlock()
		if down {
			errs = append(errs, r.Name+": resting after repeated failures")
			continue
		}
		if why := g.cutOff(r.Name); why != "" {
			errs = append(errs, r.Name+": "+why)
			continue
		}
		m, err := g.model(r)
		if err != nil {
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		pm, ok := m.(painter)
		if !ok {
			errs = append(errs, r.Name+": its model does not draw")
			continue
		}
		mask := &pii.Masker{Allowed: g.OwnDomains, Secrets: codescan.SecretSpans}
		_, usr, hidden := visible("", prompt)
		usr = mask.Mask(usr, r.Personal)
		masked := mask.Masked()
		if hidden > 0 {
			masked["invisible"] = hidden
		}
		if len(masked) > 0 && g.OnMasked != nil {
			g.OnMasked(consumer, r.Name, masked)
		}
		start := g.now()
		pic, err := pm.Paint(ctx, usr, size)
		took := g.now().Sub(start)
		if err != nil {
			kind := g.failure(ctx, r.Name, err)
			g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name,
				Model: r.Model, In: in, Millis: took.Milliseconds(), Outcome: kind.outcome()})
			if kind != unavailable {
				return assist.Picture{}, 0, err
			}
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		g.mu.Lock()
		g.fails[r.Name] = 0
		g.mu.Unlock()
		var cost Money
		if r.PricePicture != "" {
			cost, _ = ParseMoney(r.PricePicture)
		}
		g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name, Model: r.Model,
			In: in, Millis: took.Milliseconds(), Cost: cost, Masked: masked, Outcome: "ok"})
		return pic, cost, nil
	}
	if len(errs) == 0 {
		return assist.Picture{}, 0, fmt.Errorf("%w: no route draws pictures (quilzo gateway route add NAME --draws ...)", ErrNoRoute)
	}
	return assist.Picture{}, 0, fmt.Errorf("%w: %s", ErrNoRoute, strings.Join(errs, "; "))
}

// Draws reports whether any route draws pictures.
func (g *Gateway) Draws() bool {
	for _, r := range g.cfg.Routes {
		if r.Draws {
			return true
		}
	}
	return false
}

// AcceptsClass is the highest class of data the route may be sent: what it
// declares, or internal.
func (r Route) AcceptsClass() dataclass.Class {
	if r.Accepts == "" {
		return dataclass.Default
	}
	return r.Accepts
}

// Accepts is the highest class of data a call through For may be sent: the
// most any route that answers conversations accepts, since a call carrying
// a class goes to the first route that accepts it.
func (g *Gateway) Accepts() dataclass.Class {
	top := dataclass.Default
	for _, r := range g.cfg.Routes {
		if !r.speaksWords() {
			continue
		}
		top = dataclass.Max(top, r.AcceptsClass())
	}
	return top
}

// refusesClass is why a route may not be sent what a call made under ctx
// carries (dataclass.Floor), or "" when it may.
func refusesClass(ctx context.Context, r Route) string {
	floor := dataclass.Floor(ctx)
	if dataclass.Accepts(r.Accepts, floor) {
		return ""
	}
	return fmt.Sprintf("accepts data up to %s, and this call carries %s data, which goes only to a route "+
		"declared to accept it (--accepts %s)", r.AcceptsClass(), floor, floor)
}

// routesFor are the routes a call may try: all of them in order, or the
// one a binding is pinned to.
func (g *Gateway) routesFor(p pick) []Route {
	if p.only != "" {
		for _, r := range g.cfg.Routes {
			if r.Name == p.only {
				return []Route{r}
			}
		}
		return nil
	}
	if p.first == "" {
		return g.cfg.Routes
	}
	out := make([]Route, 0, len(g.cfg.Routes))
	for _, r := range g.cfg.Routes {
		if r.Name == p.first {
			out = append(out, r)
		}
	}
	for _, r := range g.cfg.Routes {
		if r.Name != p.first {
			out = append(out, r)
		}
	}
	return out
}

// failureKind is what a failed call says about its route.
type failureKind int

const (
	// unavailable is the route's own trouble: no answer, a timeout, a 408
	// or 429, a 5xx, a key or an account the provider refused. It counts
	// towards the route's rest, and the call moves on to the next route.
	unavailable failureKind = iota
	// refused is the request's trouble: a 400, 413 or 422 that every route
	// would answer alike. It goes back to the caller, rests nothing, and
	// is not sent to the other routes.
	refused
	// cancelled is the caller going away. It says nothing about the route.
	cancelled
	// declined is a request the model's safeguards would not answer
	// (assist.Declined). Like refused, it goes back to the caller and
	// rests nothing; it is not sent to the next route, because routing
	// round a provider's safeguard is not a fallback.
	declined
	// unfinished is an answer that was cut off or held nothing
	// (assist.ErrCut, assist.ErrSilent). The route works, and the caller
	// asks for less.
	unfinished
)

func (k failureKind) outcome() string {
	switch k {
	case unfinished:
		return "unfinished"
	case refused:
		return "refused"
	case cancelled:
		return "cancelled"
	case declined:
		return "declined"
	}
	return "failed"
}

// failure classifies a failed call, tells the shield what it should know,
// and rests the route when the failure was the route's.
//
// Any error used to count towards the rest every caller shares, so
// somebody allowed at the model door could keep a route resting with
// requests it would refuse anyway, pushing everyone onto a dearer route
// or another jurisdiction, and the same bad request was sent to every
// route in turn.
func (g *Gateway) failure(ctx context.Context, route string, err error) failureKind {
	if ctx.Err() != nil {
		return cancelled
	}
	var d *assist.Declined
	if errors.As(err, &d) {
		return declined
	}
	if errors.Is(err, assist.ErrCut) || errors.Is(err, assist.ErrSilent) {
		return unfinished
	}
	kind := unavailable
	trouble := Trouble(err)
	var se *assist.StatusError
	if errors.As(err, &se) && trouble == "" {
		switch se.Code {
		case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			kind = refused
		}
	}
	if trouble != "" {
		g.mu.Lock()
		g.trouble[route] = trouble
		g.mu.Unlock()
	}
	if trouble != "" && g.OnTrouble != nil {
		g.OnTrouble(trouble, route)
	}
	if kind == unavailable {
		g.failed(route)
	}
	return kind
}

// Cut is a route the shield does not let be used.
type Cut struct {
	// Until is when it is used again if nobody ends it sooner, and Why what
	// the person who cut it said. Why is empty when it was cut because its
	// provider refused it.
	Until time.Time
	Why   string
}

// cutOff is why a route is not used now, in words for whoever is waiting
// for an answer, and "" when it is.
func (g *Gateway) cutOff(route string) string {
	if g.Cut == nil {
		return ""
	}
	c, cut := g.Cut(route)
	if !cut {
		return ""
	}
	why := c.Why
	if why == "" {
		g.mu.Lock()
		kind := g.trouble[route]
		g.mu.Unlock()
		switch kind {
		case "route-spent":
			why = "its provider says that the allowance or the credit is used up"
		case "route-auth":
			why = "its provider does not accept its key any more"
		default:
			why = "its provider refused it: the allowance or the credit is used up, or the key is not accepted any more"
		}
	}
	return fmt.Sprintf("%s. It is asked again after %s, or when somebody lifts that on the Shield screen", why, c.Until.UTC().Format("15:04 UTC on 2 January"))
}

func (g *Gateway) failed(route string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fails[route]++
	if g.fails[route] >= FailuresBeforeCooldown {
		g.downTil[route] = g.now().Add(Cooldown)
		g.fails[route] = 0
	}
}

// Health is a route's state, for the screen.
type Health struct {
	Route    Route
	KeySet   bool
	Resting  bool
	Until    time.Time
	Failures int
	// Cut is that it refused the key or the account, and is not asked.
	Cut bool
}

// Health reports every route.
func (g *Gateway) Health() []Health {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []Health
	for _, r := range g.cfg.Routes {
		h := Health{Route: r, Failures: g.fails[r.Name], Until: g.downTil[r.Name]}
		h.Resting = g.now().Before(h.Until)
		if g.Cut != nil {
			_, h.Cut = g.Cut(r.Name)
		}
		switch {
		case r.KeySecret != "":
			h.KeySet = g.HasSecret != nil && g.HasSecret(r.KeySecret)
		case r.KeyEnv != "":
			h.KeySet = os.Getenv(r.KeyEnv) != ""
		default:
			h.KeySet = true
		}
		out = append(out, h)
	}
	return out
}

// -- the ledger ---------------------------------------------------------------

// Usage is one call, without its content.
type Usage struct {
	At       time.Time `json:"at"`
	Consumer string    `json:"consumer"`
	// Also are the others it was charged to: the person an agent ran for.
	Also   []string `json:"also,omitempty"`
	Route  string   `json:"route,omitempty"`
	Model  string   `json:"model,omitempty"`
	In     int      `json:"in"`
	Out    int      `json:"out,omitempty"`
	Millis int64    `json:"ms,omitempty"`
	// TokensIn and TokensOut are as the provider reported them, or
	// estimated from the text when it did not (Estimated).
	TokensIn  int  `json:"tokens_in,omitempty"`
	TokensOut int  `json:"tokens_out,omitempty"`
	Estimated bool `json:"estimated,omitempty"`
	// Cost is at the route's prices, in millionths of the currency.
	Cost Money `json:"cost,omitempty"`
	// Masked is how many of each kind of personal data and credential were
	// replaced before the prompt left. Counts, never values.
	Masked  map[string]int `json:"masked,omitempty"`
	Outcome string         `json:"outcome"`
}

func (u Usage) payers() []string { return append([]string{u.Consumer}, u.Also...) }

// Ledger records usage to a file and keeps today's and this month's
// totals in memory.
//
// The file is what a budget is counted from after a restart, so a line that
// cannot be written is not dropped: it waits in memory, every later call
// tries it again first, and until it is written a caller with a budget is
// refused (see Gateway.admitOne). The totals in memory were right all along;
// what failed was the promise that a restart would not refill them.
type Ledger struct {
	path      string
	mu        sync.Mutex
	day       string
	month     string
	used      map[string]int
	tokens    map[string]int
	cost      map[string]Money
	monthCost map[string]Money
	all       []Usage
	// unwritten are lines the file refused, oldest first, and failed why.
	unwritten [][]byte
	failed    error
	// told is whether the owner was last told the file was failing, so
	// each change is reported once, whichever call wrote or failed.
	told bool
}

// MaxUnwritten bounds the lines held while the file cannot be written. A
// ledger that has refused this many is not going to recover by itself, and
// callers with budgets have been refused since the first.
const MaxUnwritten = 10_000

// MaxKept is how many recent calls the ledger keeps in memory for display.
const MaxKept = 500

// OpenLedger opens a ledger, reading today's totals back so a restart does
// not refill every budget.
func OpenLedger(path string, now time.Time) (*Ledger, error) {
	l := &Ledger{path: path, day: now.UTC().Format("2006-01-02"), month: now.UTC().Format("2006-01"),
		used: map[string]int{}, tokens: map[string]int{}, cost: map[string]Money{}, monthCost: map[string]Money{}}
	b, err := atomicfile.Read(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var u Usage
		if json.Unmarshal([]byte(line), &u) != nil {
			continue
		}
		l.keep(u)
	}
	return l, nil
}

func (l *Ledger) keep(u Usage) {
	// Every call that sent a prompt counts against its callers, whatever
	// came back: a request the provider refused or its model declined, or
	// one the caller gave up on, still sent what it sent.
	if u.Outcome == "ok" || u.Outcome == "failed" || u.Outcome == "refused" || u.Outcome == "declined" || u.Outcome == "unfinished" ||
		u.Outcome == "cancelled" {
		for _, who := range u.payers() {
			if u.At.UTC().Format("2006-01-02") == l.day {
				l.used[who] += u.In + u.Out
				l.tokens[who] += u.TokensIn + u.TokensOut
				l.cost[who] += u.Cost
			}
			if u.At.UTC().Format("2006-01") == l.month {
				l.monthCost[who] += u.Cost
			}
		}
	}
	l.all = append(l.all, u)
	if len(l.all) > MaxKept {
		l.all = l.all[len(l.all)-MaxKept:]
	}
}

// record counts a call and writes it down. It reports a change in whether
// the file can be written: started is true on the call that found it could
// not, ended on the call that found it could again.
func (l *Ledger) record(u Usage) (started, ended bool) {
	if l == nil {
		return false, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(u.At)
	l.keep(u)
	b, err := json.Marshal(u)
	if err != nil || l.path == "" {
		return false, false
	}
	if len(l.unwritten) < MaxUnwritten {
		l.unwritten = append(l.unwritten, append(b, '\n'))
	}
	l.flushLocked()
	failing := l.failed != nil
	started, ended = failing && !l.told, !failing && l.told
	l.told = failing
	return started, ended
}

// flushLocked writes what is waiting, oldest first. l.mu is held.
func (l *Ledger) flushLocked() {
	if len(l.unwritten) == 0 || l.path == "" {
		l.failed = nil
		return
	}
	l.failed = l.writeLocked()
}

func (l *Ledger) writeLocked() error {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	f, err := atomicfile.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	for len(l.unwritten) > 0 {
		if _, err := f.Write(l.unwritten[0]); err != nil {
			_ = f.Close()
			return err
		}
		l.unwritten = l.unwritten[1:]
	}
	return f.Close()
}

// Unwritten is how many calls the file has not taken, and why, after one
// more attempt to write them. Zero and nil is a ledger a restart can trust.
func (l *Ledger) Unwritten() (int, error) {
	if l == nil {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.flushLocked()
	return len(l.unwritten), l.failed
}

func (l *Ledger) roll(now time.Time) {
	if day := now.UTC().Format("2006-01-02"); day != l.day {
		l.day, l.used, l.tokens, l.cost = day, map[string]int{}, map[string]int{}, map[string]Money{}
	}
	if month := now.UTC().Format("2006-01"); month != l.month {
		l.month, l.monthCost = month, map[string]Money{}
	}
}

// TodayTokens is how many tokens a caller has used today.
func (l *Ledger) TodayTokens(consumer string, now time.Time) int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	return l.tokens[consumer]
}

// TodayCost is what a caller has spent today.
func (l *Ledger) TodayCost(consumer string, now time.Time) Money {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	return l.cost[consumer]
}

// MonthCost is what a caller has spent this calendar month (UTC).
func (l *Ledger) MonthCost(consumer string, now time.Time) Money {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	return l.monthCost[consumer]
}

// Today is how many characters a caller has used today.
func (l *Ledger) Today(consumer string, now time.Time) int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	return l.used[consumer]
}

// Spend is one caller's day, for the screen.
type Spend struct {
	Consumer string
	Chars    int
	Calls    int
	Failed   int
	Refused  int
	Budget   int
	// Tokens and Cost are today's; Month is this month's cost, and the
	// money budgets what applies.
	Tokens       int
	Cost         Money
	Month        Money
	DayBudget    Money
	MonthBudget  Money
	TokensBudget int
}

// Summary is today's spending by caller, largest first.
func (l *Ledger) Summary(cfg Config, now time.Time) []Spend {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	by := map[string]*Spend{}
	for _, u := range l.all {
		if u.At.UTC().Format("2006-01-02") != l.day {
			continue
		}
		for _, who := range u.payers() {
			s, ok := by[who]
			if !ok {
				s = &Spend{Consumer: who}
				if b, has := cfg.BudgetFor(who); has {
					s.Budget, s.TokensBudget = b.CharsPerDay, b.TokensPerDay
					s.DayBudget, s.MonthBudget, _ = b.caps()
				}
				by[who] = s
			}
			switch u.Outcome {
			case "ok":
				s.Calls++
			case "failed", "refused", "declined", "cancelled", "unfinished":
				s.Failed++
			case "over-budget":
				s.Refused++
			}
		}
	}
	var out []Spend
	for who, s := range by {
		s.Chars, s.Tokens, s.Cost, s.Month = l.used[who], l.tokens[who], l.cost[who], l.monthCost[who]
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Chars != out[j].Chars {
			return out[i].Chars > out[j].Chars
		}
		return out[i].Consumer < out[j].Consumer
	})
	return out
}

// Trouble says whether a provider's refusal is one a person must hear of:
// "route-auth" for a key that is wrong or revoked, "route-spent" for an
// account that has reached its spend cap or run out of credit. Anything
// else, an outage or a slow answer, is the ordinary failure the cooldown
// is for.
func Trouble(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "returned 401"), strings.Contains(msg, "returned 403"):
		return "route-auth"
	case strings.Contains(msg, "returned 429"), strings.Contains(msg, "returned 400"), strings.Contains(msg, "returned 402"):
		for _, w := range []string{"spend_limit", "spend limit", "usage limit", "usage_limit", "credit_balance", "credit balance",
			"insufficient_quota", "billing", "quota exceeded", "free allocation"} {
			if strings.Contains(msg, w) {
				return "route-spent"
			}
		}
	}
	return ""
}

// visible takes out of a prompt what draws nothing, as the last line
// before it leaves: whatever reached here unread is not sent to a model
// either. See internal/plaintext.
func visible(system, user string) (string, string, int) {
	s, a := plaintext.Visible(system)
	u, b := plaintext.Visible(user)
	return s, u, a + b
}
