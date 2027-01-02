// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/provider"
	"github.com/quilzo/quilzo/internal/shield"
)

// Model routes, budgets and the usage ledger, from the command line and for
// the admin's Models screen. See internal/gateway.

func gatewayPath(root string) string { return filepath.Join(root, "gateway.json") }
func usagePath(root string) string   { return filepath.Join(root, "usage", "models.jsonl") }

// One gateway per process and root. Per-minute limits live in its memory, so
// a gateway built per call would never limit anything.
var (
	gatewaysMu sync.Mutex
	gateways   = map[string]*gatewayEntry{}
)

type gatewayEntry struct {
	sum [32]byte
	gw  *gateway.Gateway
	cfg *gateway.Config
}

// modelGateway is this root's gateway, or nil when none is declared. Rebuilt
// when the declaration changes on disk, so a route or a budget edited from
// the admin or the command line takes effect without a restart.
//
// Changed is what the file says, not when it was written: two changes in
// one tick of the file system's clock (a route added, and another a moment
// later) kept the first one's gateway, and a route just added was not
// there to answer.
func modelGateway(root string) (*gateway.Gateway, *gateway.Config, error) {
	raw, err := atomicfile.Read(gatewayPath(root))
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(raw)
	gatewaysMu.Lock()
	defer gatewaysMu.Unlock()
	if e, ok := gateways[root]; ok && e.sum == sum {
		return e.gw, e.cfg, nil
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil || cfg == nil {
		return nil, nil, err
	}
	ledger, err := gateway.OpenLedger(usagePath(root), time.Now())
	if err != nil {
		return nil, nil, err
	}
	gw := gateway.New(*cfg, func(r gateway.Route) (gateway.Model, error) {
		m, err := routeModel(root, r)
		if err != nil {
			return nil, err
		}
		m.Draws = r.Draws
		// What this route's model is sent beside the conversation, and how
		// long a call through it may take: see gateway.RouteParams.
		var timeout time.Duration
		m.Params, timeout = r.Params.Model()
		if m.Params.MaxTokensField == "" {
			m.Params.MaxTokensField = providerMaxTokens(root, r)
		}
		if timeout > 0 {
			m.Client.Timeout, m.Timed = timeout, true
		}
		return m, nil
	}, ledger)
	// The shield: a route it cut is not used, and what the gateway sees
	// that a person must know (a spent budget, a provider refusing a route
	// for its cap or its key) reaches its playbooks.
	gw.HasSecret = func(name string) bool {
		_, err := readSecret(root, name)
		return err == nil
	}
	gw.Cut = func(route string) (gateway.Cut, bool) {
		p, on := shield.Find(root, shield.Route, route, time.Now())
		c := gateway.Cut{Until: p.Until, Why: p.Reason}
		if p.Auto {
			c.Why = "" // a playbook cuts one only when its provider refuses it
		}
		return c, on && p.Reason != shield.Unreadable
	}
	// What was taken out of a prompt before it left, as counts: the
	// record that personal data stayed here, which names none of it.
	gw.OwnDomains = ownDomains(root)
	gw.OnMasked = func(consumer, route string, counts map[string]int) {
		noteMasked(root, consumer, route, counts)
	}
	gw.OnTrouble = func(kind, subject string) {
		switch kind {
		case "ledger", "ledger-written":
			// The ledger's file is what budgets are counted from after a
			// restart. Its failing is a record in the audit log, where the
			// stream carries it to whoever watches, and it is not a route's
			// trouble: until it is written again, callers with budgets wait.
			action, outcome, detail := "gateway.ledger-failed", audit.Failure, map[string]string{"error": onOneLine(subject)}
			if kind == "ledger-written" {
				action, outcome, detail = "gateway.ledger-restored", audit.Success, map[string]string{"path": filepath.Base(subject)}
			}
			record(root, audit.Record{Action: action, Resource: "/gateway", Outcome: outcome,
				Principal: "gateway", Kind: audit.KindService, Verified: true, Detail: detail})
			return
		}
		name := "route-trouble"
		if kind == "spent" {
			name = "model-spend"
		}
		shieldFor(root).engine.Observe(shield.Signal{Name: name, Subject: subject})
	}
	gateways[root] = &gatewayEntry{sum: sum, gw: gw, cfg: cfg}
	return gw, cfg, nil
}

func cmdGateway(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return gatewayStatus(root)
	case "route":
		return gatewayRoute(root, args[1:])
	case "providers", "provider":
		return gatewayProviders(root, args[1:])
	case "budget":
		return gatewayBudget(root, args[1:])
	case "currency":
		if len(args) != 2 {
			return errMisused{fmt.Errorf("usage: quilzo gateway currency USD")}
		}
		code := strings.ToUpper(strings.TrimSpace(args[1]))
		return changeGateway(root, "currency", code, func(c *gateway.Config) error {
			c.Currency = code
			return c.Validate()
		})
	default:
		return errMisused{fmt.Errorf("unknown gateway command %q; try status, route, budget or currency", args[0])}
	}
}

func gatewayStatus(root string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	gw, cfg, err := modelGateway(root)
	if err != nil {
		return err
	}
	if gw == nil {
		// Under --json, the document a declared gateway answers with, and
		// empty: no routes, and nothing spent through one today. This wrote
		// only through Human, so a script asking where model calls go was
		// answered with nothing and exit 0.
		if w.JSON(map[string]any{"routes": []gateway.Health{}, "today": []gateway.Spend{}}) {
			return nil
		}
		w.Human("no gateway declared; every model call goes to the one model " +
			"in QUILZO_MODEL_URL.\n  add a route with quilzo gateway route add NAME --url U --model M\n")
		return nil
	}
	ledger, err := gateway.OpenLedger(usagePath(root), time.Now())
	if err != nil {
		return err
	}
	spend := ledger.Summary(*cfg, time.Now())
	routes := gw.Health()
	// An empty list is [] here too, not null, so the two answers have one
	// shape.
	if routes == nil {
		routes = []gateway.Health{}
	}
	if spend == nil {
		spend = []gateway.Spend{}
	}
	if w.JSON(map[string]any{"routes": routes, "today": spend}) {
		return nil
	}
	w.Human("%sroutes, in fallback order%s\n", bold, reset)
	cat, _ := loadProviders(root)
	for _, h := range gw.Health() {
		key := "no key needed"
		if cat != nil {
			if p, ok := cat.Get(h.Route.Provider); ok && p.Identity != nil &&
				(p.Auth == provider.AuthIdentity || h.Route.KeySecret == "" && h.Route.KeyEnv == "") {
				key = "signs in as " + cloudWords(p.Identity.Cloud)
				if h.Route.KeySecret != "" {
					key = "signs in with the service account key sealed as " + h.Route.KeySecret
				}
				if h.Route.Role != "" {
					key += ", as " + h.Route.Role
				}
			}
		}
		switch {
		case key != "no key needed":
		case h.Route.KeySecret != "":
			key = "key sealed as " + h.Route.KeySecret
			if !h.KeySet {
				key += " (not kept: quilzo secret set " + h.Route.KeySecret + ")"
			}
		case h.Route.KeyEnv != "":
			key = "key in $" + h.Route.KeyEnv
			if !h.KeySet {
				key += " (not set)"
			}
		}
		if h.Route.Provider != "" {
			key = h.Route.Provider + ", " + key
		}
		if h.Route.Draws {
			key = "draws pictures; " + key
		}
		privacy := "personal data masked"
		if h.Route.Personal {
			privacy = "may receive personal data"
		}
		privacy += "; data up to " + string(h.Route.AcceptsClass())
		sends := ""
		if p := h.Route.Params.String(); p != "" {
			sends = "; sends " + p
		}
		w.Human("  %s  %s %s  %s%s; %s%s%s\n", h.Route.Name, h.Route.URL, h.Route.Model,
			dim, key, privacy, sends, reset)
	}
	w.Human("%stoday%s\n", bold, reset)
	for _, s := range spend {
		limit := "no daily limit"
		if s.Budget > 0 {
			limit = fmt.Sprintf("of %d", s.Budget)
		}
		w.Human("  %s  %d characters %s, %d call(s), %d failed, %d refused\n",
			s.Consumer, s.Chars, limit, s.Calls, s.Failed, s.Refused)
		money := ""
		if cfg.Currency != "" {
			money = fmt.Sprintf(", %s %s today", s.Cost, cfg.Currency)
			if s.DayBudget > 0 {
				money += fmt.Sprintf(" of %s", s.DayBudget)
			}
			money += fmt.Sprintf(", %s this month", s.Month)
			if s.MonthBudget > 0 {
				money += fmt.Sprintf(" of %s", s.MonthBudget)
			}
		}
		w.Human("    %s%d tokens%s%s\n", dim, s.Tokens, money, reset)
	}
	return nil
}

// changeGateway edits the declaration under the audit log.
//
// Grant, not publish: a route decides where prompts go — what visitors typed
// and what the site holds — and pointing it somewhere new is a decision about
// who receives that, of the same weight as deciding who may sign in.
//
// What the edit says of the change (said) goes in the record beside the
// name, when it says anything.
func changeGateway(root, change, name string, edit func(*gateway.Config) error, said ...map[string]string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		return err
	}
	if cfg == nil {
		cfg = gateway.First()
	}
	if err := edit(cfg); err != nil {
		return err
	}
	if err := gateway.Save(gatewayPath(root), cfg); err != nil {
		return err
	}
	detail := map[string]string{"name": name}
	for _, more := range said {
		maps.Copy(detail, more)
	}
	record(root, audit.Record{Action: "gateway." + change, Resource: "/gateway/" + name,
		Outcome: audit.Success, Principal: caller.Name, Kind: caller.Kind, Model: caller.Model,
		Verified: caller.Verified, Detail: detail})
	// What was set, here for every change to the gateway: the currency, a
	// route and a budget were each set without a word, exit 0, and under
	// --json with nothing, while `config set` and `agent declare` confirm.
	if w.JSON(map[string]any{"change": change, "name": name, "changed": detail}) {
		return nil
	}
	switch change {
	case "currency":
		w.Human("the gateway's currency is %s\n", name)
	case "route.add":
		w.Human("route %s added\n", name)
	case "route.remove":
		w.Human("route %s removed\n", name)
	case "budget":
		if to := detail["to"]; to != "" && to != "none" {
			w.Human("budget for %s: %s\n", name, to)
		} else {
			w.Human("%s has no budget of its own now\n", name)
		}
	default:
		w.Human("gateway %s: %s\n", change, name)
	}
	return nil
}

func gatewayRoute(root string, args []string) error {
	if len(args) >= 1 && args[0] == "check" {
		return gatewayRouteCheck(root, args[1:])
	}
	if len(args) < 2 || (args[0] != "add" && args[0] != "remove") {
		return errMisused{fmt.Errorf("usage: quilzo gateway route add NAME --provider ID --model M [--param name=value] [--key-secret NAME]\n" +
			"       quilzo gateway route add NAME --provider bedrock-converse --model M [--param region=R] [--role ARN]\n" +
			"         a cloud's route with no key signs with this machine's identity; --role assumes an AWS role\n" +
			"       quilzo gateway route add NAME --url U --model M [--key-env VAR | --key-secret NAME] [--personal]\n" +
			"         [--accepts internal|confidential|restricted]   the highest class of data it may be sent\n" +
			"       quilzo gateway route add NAME ... --draws [--price-picture 0.04] [--ask-base64]   a route that draws pictures\n" +
			"       quilzo gateway route add NAME ... --embeds   a route that makes embeddings (chatbot.embeddings)\n" +
			"       quilzo gateway route add NAME ... --transcribes --personal [--price-minute 0.006]   one that drafts captions\n" +
			"       quilzo gateway route add NAME ... --speaks   one that reads text aloud (quilzo media speak)\n" +
			"       quilzo gateway route add NAME --provider google-veo|fal --model M --films   one that makes video (quilzo media film)\n" +
			"         [--max-tokens-field max_completion_tokens] [--temperature T] [--top-p P] [--timeout 300s] [--auto-tool-choice]\n" +
			"         [--effort low|medium|high|xhigh|max] [--geo us|global] [--server-fallback]   Anthropic's Messages API only\n" +
			"       quilzo gateway route remove NAME\n" +
			"       quilzo gateway route check [NAME]   who a route signs in as, and whether its model answers")}
	}
	verb, name, flags := args[0], args[1], args[2:]
	if isHelpFlag(name) {
		flags = args[1:] // what its flags are, asked of none in particular
	}
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	u := fs.String("url", "", "an OpenAI-compatible base URL")
	model := fs.String("model", "", "the model name at that endpoint")
	keyEnv := fs.String("key-env", "", "the environment variable holding the key (never the key)")
	priceIn := fs.String("price-in", "", "what a million input tokens cost here, like 0.15")
	priceOut := fs.String("price-out", "", "what a million output tokens cost here, like 0.60")
	first := fs.Bool("first", false, "try this route before the others")
	personal := fs.Bool("personal", false, "it may receive personal data: on this machine, or under an agreement to process it")
	accepts := fs.String("accepts", "", "the highest class of data it may be sent: internal (the default), or confidential or "+
		"restricted, which an agent's run that read the security register's records sends only here")
	maxField := fs.String("max-tokens-field", "", "the output-limit field this model takes: max_tokens (the default) or max_completion_tokens")
	temperature := fs.String("temperature", "", "a temperature sent on every call; empty sends none, which current frontier models require")
	topP := fs.String("top-p", "", "a top_p sent on every call; empty sends none")
	timeout := fs.String("timeout", "", "how long one call may take, such as 300s for a model that reasons at length")
	autoTool := fs.Bool("auto-tool-choice", false, "send auto where a caller forces a tool, for a model that refuses a forced choice")
	effort := fs.String("effort", "", "Anthropic's Messages API: how hard the model thinks, low, medium, high, xhigh or max")
	geo := fs.String("geo", "", "Anthropic's Messages API: where the model may run, us or global (the provider's default)")
	serverFallback := fs.Bool("server-fallback", false, "Anthropic's Messages API: a request the model declines is answered by "+
		"another of Anthropic's models, for the models that take it")
	draws := fs.Bool("draws", false, "this route's model draws pictures (an images endpoint), and is used for nothing else")
	askBase64 := fs.Bool("ask-base64", false, "with --draws: ask for the picture itself (response_format=b64_json), "+
		"for an endpoint that otherwise answers with a link")
	transcribes := fs.Bool("transcribes", false, "this route's model turns recordings into captions (an "+
		"/audio/transcriptions endpoint), is used for nothing else, and is sent a recording only with --personal")
	priceMinute := fs.String("price-minute", "", "what a minute of recording costs to transcribe here, like 0.006")
	speaks := fs.Bool("speaks", false, "this route's model reads text aloud (an /audio/speech endpoint), and is used for nothing else")
	films := fs.Bool("films", false, "this route's model makes video from a prompt (--provider google-veo or fal), and is used for nothing else")
	priceVideo := fs.String("price-video", "", "what one video costs here, like 0.75")
	embeds := fs.Bool("embeds", false, "this route's model makes embeddings (an /embeddings endpoint), and is used for nothing else")
	pricePicture := fs.String("price-picture", "", "what one picture costs here, like 0.04")
	prov := fs.String("provider", "", "a provider from quilzo gateway providers: the route reaches it and nothing else")
	keySecret := fs.String("key-secret", "", "the sealed credential holding the key (quilzo secret set NAME)")
	role := fs.String("role", "", "an AWS role the route's calls assume with this machine's AWS identity, arn:aws:iam::ACCOUNT:role/NAME")
	var provParams multiFlag
	fs.Var(&provParams, "param", "a provider's parameter, name=value (an Azure resource, an AWS region)")
	if err := parseFlags(fs, flags, nil, 0); err != nil {
		return err
	}
	params, err := routeParams(*maxField, *temperature, *topP, *timeout, *autoTool)
	if err != nil {
		return err
	}
	params.Effort, params.Geo, params.Fallback = strings.TrimSpace(*effort), strings.TrimSpace(*geo), *serverFallback
	params.AskBase64 = *askBase64
	if err := params.Check(); err != nil {
		return err
	}
	wire, lacks := "", []string(nil)
	// A provider's route: its address from the profile, checked now, and
	// its key's credential named the way the profile suggests.
	var pp map[string]string
	if verb == "add" && *prov != "" {
		cat, cerr := loadProviders(root)
		if cerr != nil {
			return cerr
		}
		p, ok := cat.Get(*prov)
		if !ok {
			return errNotFound{fmt.Errorf("no provider called %q; quilzo gateway providers lists them", *prov)}
		}
		pp = map[string]string{}
		for _, kv := range provParams {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return fmt.Errorf("--param is name=value, not %q", kv)
			}
			pp[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		if *role != "" && (p.Identity == nil || p.Identity.Cloud != provider.CloudAWS) {
			return fmt.Errorf("--role is for a provider that signs with AWS, and %s does not", p.Name)
		}
		if *keySecret == "" && *keyEnv == "" && *role == "" {
			*keySecret = routeKeyFor(root, p)
		}
		sealed := ""
		if *keySecret != "" && p.Identity != nil && p.Identity.Cloud == provider.CloudGoogle {
			sealed, _ = readSecret(root, *keySecret)
		}
		var notes []string
		pp, notes = cloudFill(p, pp, sealed)
		base, _, eerr := p.Endpoint(pp)
		if eerr != nil {
			return eerr
		}
		if pp, eerr = p.Resolve(pp); eerr != nil {
			return eerr
		}
		wire, lacks = p.Wire, p.Lacks
		if *u == "" {
			*u = base
		}
		if len(pp) == 0 {
			pp = nil
		}
		for _, n := range notes {
			w.Human("%s%s%s\n", dim, n, reset)
		}
		if p.Identity != nil && (*keySecret == "" && *keyEnv == "" || p.Auth == provider.AuthIdentity) {
			signs := cloudWords(p.Identity.Cloud)
			if *keySecret != "" {
				signs = "the service account key sealed as " + *keySecret
			}
			w.Human("%ssigns in as %s; quilzo gateway route check %s says whether it works%s\n", dim, signs, name, reset)
		}
	}
	return changeGateway(root, "route."+verb, name, func(c *gateway.Config) error {
		var kept []gateway.Route
		for _, r := range c.Routes {
			if r.Name != name {
				kept = append(kept, r)
			}
		}
		if verb == "remove" {
			if len(kept) == len(c.Routes) {
				return errNotFound{fmt.Errorf("no route called %s", name)}
			}
			c.Routes = kept
			return nil
		}
		r := gateway.Route{Name: name, URL: *u, Model: *model, KeyEnv: *keyEnv, PriceIn: *priceIn, PriceOut: *priceOut,
			Personal: *personal, Accepts: dataclass.Class(strings.TrimSpace(*accepts)), Params: params, Provider: *prov, ProviderParams: pp, KeySecret: *keySecret, Role: strings.TrimSpace(*role),
			Draws: *draws, PricePicture: *pricePicture, Embeds: *embeds,
			Transcribes: *transcribes, PriceMinute: strings.TrimSpace(*priceMinute), Speaks: *speaks,
			Films: *films, PriceVideo: strings.TrimSpace(*priceVideo)}
		if err := r.CheckWire(wire, lacks...); err != nil {
			return err
		}
		if r.Role != "" && !(verb == "add" && *prov != "" && *keySecret == "" && *keyEnv == "") {
			return fmt.Errorf("--role is for a provider's route that signs with this machine's AWS identity, " +
				"with no key")
		}
		if *first {
			c.Routes = append([]gateway.Route{r}, kept...)
		} else {
			c.Routes = append(kept, r)
		}
		return c.Validate()
	})
}

// routeParams reads a route's request fields as people type them.
func routeParams(maxField, temperature, topP, timeout string, autoTool bool) (gateway.RouteParams, error) {
	p := gateway.RouteParams{MaxTokens: maxField, Timeout: timeout, AutoToolChoice: autoTool}
	for _, f := range []struct {
		raw  string
		into **float64
		name string
	}{{temperature, &p.Temperature, "temperature"}, {topP, &p.TopP, "top_p"}} {
		if strings.TrimSpace(f.raw) == "" {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(f.raw), 64)
		if err != nil {
			return p, fmt.Errorf("%s is a number, not %q", f.name, f.raw)
		}
		*f.into = &v
	}
	return p, p.Check()
}

func gatewayBudget(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("budget", flag.ContinueOnError)
	perMinute := fs.Int("per-minute", 0, "calls per minute (0 is unlimited)")
	perDay := fs.Int("chars-per-day", 0, "characters per day, prompt and reply (0 is unlimited)")
	tokens := fs.Int("tokens-per-day", 0, "tokens per day, as providers report them (0 is unlimited)")
	moneyDay := fs.String("money-per-day", "", "spending a day, in the gateway's currency, like 5.00")
	moneyMonth := fs.String("money-per-month", "", "spending a calendar month, in the gateway's currency")
	drop := fs.Bool("remove", false, "remove this caller's budget")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo gateway budget CALLER [--per-minute N] [--chars-per-day N]\n" +
			"         [--tokens-per-day N] [--money-per-day 5.00] [--money-per-month 100]\n" +
			"  CALLER is chatbot:NAME, assist, agent:NAME, person:NAME, or * for everybody else")}
	}
	who := pos[0]
	// Only the limits named change; the others are kept as they are.
	//
	// The budget was rebuilt from the flags given, zero meaning unlimited,
	// so `gateway budget chatbot:help`, typed to see it, wiped every limit
	// on the public chatbot and said nothing, and `--per-minute 10` alone
	// dropped its character and token caps. Asked with nothing to change,
	// it shows the budget; --remove is how one goes.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !*drop && len(set) == 0 {
		return showBudget(root, who)
	}
	// What it was and what it became, for the record: "gateway.budget
	// chatbot:help" was all it said, the same for a cap raised to unlimited
	// as for one lowered.
	changed := map[string]string{"from": "none", "to": "none"}
	return changeGateway(root, "budget", who, func(c *gateway.Config) error {
		var kept []gateway.Budget
		b := gateway.Budget{Consumer: who}
		for _, old := range c.Budgets {
			if old.Consumer == who {
				b = old
				changed["from"] = budgetWords(old)
				continue
			}
			kept = append(kept, old)
		}
		if !*drop {
			if set["per-minute"] {
				b.PerMinute = *perMinute
			}
			if set["chars-per-day"] {
				b.CharsPerDay = *perDay
			}
			if set["tokens-per-day"] {
				b.TokensPerDay = *tokens
			}
			if set["money-per-day"] {
				b.MoneyPerDay = *moneyDay
			}
			if set["money-per-month"] {
				b.MoneyPerMonth = *moneyMonth
			}
			kept = append(kept, b)
			changed["to"] = budgetWords(b)
		}
		c.Budgets = kept
		return c.Validate()
	}, changed)
}

// showBudget is `quilzo gateway budget CALLER` with nothing to change: the
// budget that applies to the caller, its own or the one for everybody
// else, under the same authority that changes one, since a budget says
// what a caller is allowed to spend.
//
// A caller with none of its own was told "the one for * applies, if there
// is one", which showed no limit and left whether there was one to be
// looked up.
func showBudget(root, who string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		return err
	}
	b, found := gateway.Budget{Consumer: who}, false
	if cfg != nil {
		if applies, ok := cfg.BudgetFor(who); ok {
			b, found = applies, true
		}
	}
	if w.JSON(b) {
		return nil
	}
	switch {
	case !found && who == "*":
		w.Human("there is no budget for *: nothing limits a caller with no budget of its own\n")
		return nil
	case !found:
		w.Human("%s has no budget of its own and there is none for *: nothing limits it\n", who)
		return nil
	case b.Consumer != who:
		w.Human("%s has no budget of its own; the one for %s applies\n", who, b.Consumer)
	default:
		w.Human("%s%s%s\n", bold, who, reset)
	}
	w.Human("  %s\n", budgetWords(b))
	return nil
}

// budgetWords is a budget's limits on one line, as it is shown and as a
// change to it is recorded.
func budgetWords(b gateway.Budget) string {
	limit := func(n int, what string) string {
		if n == 0 {
			return "unlimited " + what
		}
		return fmt.Sprintf("%d %s", n, what)
	}
	money := func(m string) string {
		if m == "" {
			return "unlimited"
		}
		return m
	}
	return fmt.Sprintf("%s, %s, %s, money %s a day and %s a month", limit(b.PerMinute, "calls a minute"),
		limit(b.CharsPerDay, "characters a day"), limit(b.TokensPerDay, "tokens a day"),
		money(b.MoneyPerDay), money(b.MoneyPerMonth))
}

// gatewayCapability is the gateway for the admin's Models screen, of an
// admin listening on addr.
func gatewayCapability(root, addr string) *admin.Models {
	return &admin.Models{
		Services: func() []provider.Provider { return connectableModels(root) },
		Here:     lookHere(root, addr),
		Offers: func(ctx context.Context, service, key string) ([]assist.Served, error) {
			return modelOffers(ctx, root, service, key)
		},
		Add: func(ctx context.Context, in admin.ModelAdd) (admin.ModelAdded, error) { return addModel(ctx, root, in) },
		Providers: func() []provider.Provider {
			cat, err := loadProviders(root)
			if err != nil {
				return nil
			}
			return cat.All()
		},
		HasSecret: func(name string) bool {
			_, err := readSecret(root, name)
			return err == nil
		},
		Fill: func(p provider.Provider, values map[string]string, keySecret string) (map[string]string, []string) {
			sealed := ""
			if keySecret != "" && p.Identity != nil && p.Identity.Cloud == provider.CloudGoogle {
				sealed, _ = readSecret(root, keySecret)
			}
			return cloudFill(p, values, sealed)
		},
		Load: func() (*gateway.Config, []gateway.Health, []gateway.Spend, error) {
			gw, cfg, err := modelGateway(root)
			if err != nil || gw == nil {
				return nil, nil, nil, err
			}
			ledger, err := gateway.OpenLedger(usagePath(root), time.Now())
			if err != nil {
				return nil, nil, nil, err
			}
			return cfg, gw.Health(), ledger.Summary(*cfg, time.Now()), nil
		},
		Check: func(ctx context.Context, route, by string) admin.RouteCheck {
			return checkRouteNamed(ctx, root, route, by)
		},
		Save: func(cfg *gateway.Config, by, change, name string) error {
			if err := gateway.Save(gatewayPath(root), cfg); err != nil {
				return err
			}
			record(root, audit.Record{Action: "gateway." + change,
				Resource: "/gateway/" + name, Outcome: audit.Success, Principal: by,
				Kind: audit.KindHuman, Verified: true,
				Detail: map[string]string{"name": name}})
			if change == "route-add" {
				askedAgain(root, name, by)
			}
			return nil
		},
	}
}

// assistModel is the model a person writes with: the gateway's routes, as
// the assistant and as them, each against its own budget and on the
// record, when the store has a gateway; the one configured model, guarded,
// when it has none. It went straight to the configured model either way,
// so the writing assistant was outside every budget and the ledger.
func assistModel(root, person string) (assist.Model, error) {
	gw, _, err := modelGateway(root)
	if err != nil {
		return nil, err
	}
	if gw != nil {
		return gw.For("assist", alsoCharged(person)...), nil
	}
	return directModel(root)
}

// alsoCharged is who else a call of the assistant's is charged to: the person
// it works for, when there is one.
func alsoCharged(person string) []string {
	if person == "" {
		return nil
	}
	return []string{"person:" + person}
}

// strongerModel is another model connected here, dearer than the one given,
// for work that one could not do; nil when there is none. It is asked as
// that one is, against the same budgets and on the record.
func strongerModel(root, person string, than assist.Model) assist.Model {
	gw, _, err := modelGateway(root)
	if err != nil || gw == nil {
		return nil
	}
	on, ok := than.(interface{ Serves() (route, model string) })
	if !ok {
		return nil
	}
	route, _ := on.Serves()
	if route = gw.Stronger(route); route == "" {
		return nil
	}
	return gw.ForRoute(route, "assist", alsoCharged(person)...)
}

// paintPicture draws a picture: through the gateway's routes that draw,
// charged to "media" and to the person, on the record, when there are
// any; otherwise through the one configured image model, with the prompt's
// personal data and credentials taken out first (unless the model is on
// this network). It went straight to the configured model, unmasked and
// outside every budget.
func paintPicture(ctx context.Context, root, person, prompt, size string) (assist.Picture, error) {
	gw, _, err := modelGateway(root)
	if err != nil {
		return assist.Picture{}, err
	}
	if gw != nil && gw.Draws() {
		consumers := []string{"media"}
		if person != "" {
			consumers = append(consumers, "person:"+person)
		}
		pic, _, err := gw.Paint(ctx, consumers, prompt, size)
		return pic, err
	}
	m, err := assist.NewHTTPModel()
	if err != nil {
		return assist.Picture{}, err
	}
	host := ""
	if u, err := url.Parse(m.BaseURL); err == nil {
		host = u.Hostname()
	}
	if floor := dataclass.Floor(ctx); !dataclass.Accepts(directAccepts(root, host), floor) {
		return assist.Picture{}, fmt.Errorf("%w: the configured model accepts data up to %s, and this picture's "+
			"prompt carries %s data", gateway.ErrNoRoute, directAccepts(root, host), floor)
	}
	mask := &pii.Masker{Allowed: ownDomains(root), Secrets: codescan.SecretSpans}
	prompt = mask.Mask(prompt, hostIsLocal(host))
	if counts := mask.Masked(); len(counts) > 0 {
		noteMasked(root, "media", host, counts)
	}
	return m.Paint(ctx, prompt, size)
}

// directModel is the one model an install configures without the gateway
// (QUILZO_MODEL_URL), behind the gateway's privacy guard: personal data
// reaches it only when it is on this organisation's network.
func directModel(root string) (assist.Model, error) {
	m, err := assist.NewHTTPModel()
	if err != nil {
		return nil, err
	}
	host := ""
	if u, err := url.Parse(m.BaseURL); err == nil {
		host = u.Hostname()
	}
	return gateway.Guarded{Model: m, Personal: hostIsLocal(host), Accepts: directAccepts(root, host), OwnDomains: ownDomains(root),
		OnMasked: func(counts map[string]int) { noteMasked(root, "direct", host, counts) }}, nil
}

// directAccepts is the highest class of data the one configured model may
// be sent. On this network it is the organisation's own, and may be sent
// what the register holds; so may a provider an administrator named for it
// (model.reads_people). Any other is one nobody declared anything for, and
// is sent the working record and no more.
func directAccepts(root, host string) dataclass.Class {
	if hostIsLocal(host) {
		return dataclass.Restricted
	}
	if cfg, err := loadConfig(root); err == nil && host != "" && cfg.Raw("model.reads_people") == strings.ToLower(host) {
		return dataclass.Restricted
	}
	return dataclass.Internal
}

// runAccepts is the highest class of data a model an agent's run may use
// accepts: the most any of the gateway's routes accepts, since a call
// carrying a class goes to the first route that accepts it, or the one
// configured model's. A store whose models cannot be read accepts
// internal, the least any model is sent.
func runAccepts(root string) dataclass.Class {
	gw, _, err := modelGateway(root)
	if err != nil {
		return dataclass.Default
	}
	if gw != nil {
		return gw.Accepts()
	}
	m, err := assist.NewHTTPModel()
	if err != nil {
		return dataclass.Default
	}
	host := ""
	if u, err := url.Parse(m.BaseURL); err == nil {
		host = u.Hostname()
	}
	return directAccepts(root, host)
}

// noteMasked records what was taken out of a prompt before it left, as
// counts: the record that personal data stayed here, which names none of
// it. A credential in a prompt is also the shield's: the model never saw
// it, but somebody pasted it, or an agent read it, somewhere it should not
// be.
func noteMasked(root, caller, route string, counts map[string]int) {
	d := map[string]string{"caller": caller, "route": route}
	for k, n := range counts {
		// The log refuses a key that names a secret, and with it the
		// whole record: a credential is counted under another name.
		if k == string(pii.Secret) {
			k = "credential"
		}
		d["masked_"+k] = strconv.Itoa(n)
	}
	record(root, audit.Record{Action: "model.masked", Resource: "/models", Outcome: audit.Success,
		Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: d})
	if counts[string(pii.Secret)] > 0 {
		shieldFor(root).engine.Observe(shield.Signal{Name: "secret-in-prompt", Subject: caller})
	}
}

// providersPath is the operator's own provider profiles, laid over the
// built-in ones (internal/provider).
func providersPath(root string) string { return filepath.Join(root, "providers.json") }

func loadProviders(root string) (*provider.Catalogue, error) {
	return provider.Load(providersPath(root))
}

// routeKey is a route's key: from its sealed credential, or from the
// environment variable it names.
func routeKey(root string, r gateway.Route) (string, error) {
	if r.KeySecret != "" {
		v, err := readSecret(root, r.KeySecret)
		if err != nil {
			return "", fmt.Errorf("route %s's key: %w", r.Name, err)
		}
		return strings.TrimSpace(v), nil
	}
	if r.KeyEnv != "" {
		key := os.Getenv(r.KeyEnv)
		if key == "" {
			return "", fmt.Errorf("%s is not set", r.KeyEnv)
		}
		return key, nil
	}
	return "", nil
}

// routeModel is the model a route reaches.
//
// A route that names a provider reaches that provider's host and nothing
// else, at public addresses for a hosted one and on this network for a
// local one, and sends its key the way the provider takes it. A route with
// only an address is as it was: any https address with a key, this network
// without one.
func routeModel(root string, r gateway.Route) (*assist.HTTPModel, error) {
	m, _, err := routeModelSigner(root, r)
	return m, err
}

// routeModelSigner is routeModel, with the cloud identity the route signs
// with when it signs with one (cloudroute.go).
func routeModelSigner(root string, r gateway.Route) (*assist.HTTPModel, *cloudSigner, error) {
	key, err := routeKey(root, r)
	if err != nil {
		return nil, nil, err
	}
	return routeModelKeyed(root, r, key)
}

// routeModelKeyed is routeModelSigner for a route whose key is in hand,
// which one being connected has before it is kept (modelconnect.go).
func routeModelKeyed(root string, r gateway.Route, key string) (*assist.HTTPModel, *cloudSigner, error) {
	if r.Provider == "" {
		if r.Role != "" {
			return nil, nil, fmt.Errorf("route %s names a role, and no provider that signs with AWS", r.Name)
		}
		if err := r.CheckWire(""); err != nil {
			return nil, nil, err
		}
		m, err := assist.NewHTTPModelAt(r.URL, key, r.Model)
		return m, nil, err
	}
	cat, err := loadProviders(root)
	if err != nil {
		return nil, nil, err
	}
	p, ok := cat.Get(r.Provider)
	if !ok {
		return nil, nil, fmt.Errorf("route %s names %s, which is not a provider here (quilzo gateway providers)", r.Name, r.Provider)
	}
	base, host, err := p.Endpoint(r.ProviderParams)
	if err != nil {
		return nil, nil, fmt.Errorf("route %s: %w", r.Name, err)
	}
	headers, err := p.HeadersFor(r.ProviderParams)
	if err != nil {
		return nil, nil, fmt.Errorf("route %s: %w", r.Name, err)
	}
	if err := r.CheckWire(p.Wire, p.Lacks...); err != nil {
		return nil, nil, err
	}
	identity := signsWithIdentity(p, key)
	switch {
	case r.Role != "" && (p.Identity == nil || p.Identity.Cloud != provider.CloudAWS):
		return nil, nil, fmt.Errorf("route %s names a role, and %s does not sign with AWS", r.Name, p.Name)
	case r.Role != "" && !identity:
		return nil, nil, fmt.Errorf("route %s names both a key and a role: a role is assumed with this machine's "+
			"AWS identity, and a key is sent as it is", r.Name)
	}
	if r.URL != "" {
		u, perr := url.Parse(r.URL)
		if perr != nil || !strings.EqualFold(u.Host, host) || (u.Scheme != "https" && !p.Local) {
			return nil, nil, fmt.Errorf("route %s is at %s and its provider, %s, is at %s: a route reaches its "+
				"provider and nothing else", r.Name, r.URL, p.Name, host)
		}
		base = strings.TrimSuffix(r.URL, "/")
	}
	if p.Auth != "none" && key == "" && !identity {
		return nil, nil, fmt.Errorf("route %s needs its key for %s: quilzo secret set %s < keyfile, then "+
			"--key-secret %s", r.Name, p.Name, p.Key, p.Key)
	}
	reach := fetch.Public
	if p.Local {
		reach = fetch.OnThisNetwork
	}
	m := &assist.HTTPModel{BaseURL: base, APIKey: key, Model: r.Model,
		Client: fetch.Speaking("assistant", reach, assist.RequestTimeout),
		Auth:   p.Auth, Headers: headers, Host: host, Wire: p.Wire, Version: p.VersionFor(r.Model)}
	if p.Auth == "none" && key != "" {
		m.Auth = "bearer"
	}
	if !identity {
		return m, nil, nil
	}
	s, err := routeSigner(p, r, key)
	if err != nil {
		return nil, nil, err
	}
	m.APIKey, m.Authorize = "", s.sign
	return m, s, nil
}

// providerMaxTokens is the output-limit field a route uses: its own, or
// its provider's.
func providerMaxTokens(root string, r gateway.Route) string {
	if r.Params.MaxTokens != "" || r.Provider == "" {
		return r.Params.MaxTokens
	}
	if cat, err := loadProviders(root); err == nil {
		if p, ok := cat.Get(r.Provider); ok {
			return p.MaxTokens
		}
	}
	return ""
}

// gatewayProviders lists the providers a route can name, or one of them.
func gatewayProviders(root string, args []string) error {
	// One provider, or all of them: a second was not read.
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	cat, err := loadProviders(root)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		p, ok := cat.Get(args[0])
		if !ok {
			return errNotFound{fmt.Errorf("no provider called %q; quilzo gateway providers lists them", args[0])}
		}
		if w.JSON(p) {
			return nil
		}
		w.Human("%s%s%s  (%s)\n", bold, p.Name, reset, p.ID)
		w.Human("  %s, %s\n", provider.GroupName(p.Group), p.Where)
		w.Human("  address   %s\n", p.Base)
		switch {
		case provider.Anthropic(p.Wire):
			takes := "--effort, --geo and --server-fallback apply"
			if len(p.Lacks) > 0 || p.Wire != provider.WireAnthropic {
				takes = "--effort applies; --geo and --server-fallback do not here"
			}
			w.Human("  speaks    Anthropic's Messages API: %s\n", takes)
		case p.Wire == provider.WireBedrockConverse:
			w.Human("  speaks    Amazon Bedrock's Converse API: any text model Bedrock serves, by its id or inference profile\n")
		}
		auth := "Authorization: Bearer"
		switch {
		case p.Auth == "none":
			auth = "no key"
		case p.Auth == provider.AuthIdentity:
			auth = "none: it takes only a Google Cloud identity"
		case strings.HasPrefix(p.Auth, "header:"):
			auth = strings.TrimPrefix(p.Auth, "header:") + " header"
		}
		w.Human("  key       %s\n", auth)
		if p.Identity != nil {
			w.Human("  or signs in as %s, with no key\n", cloudWords(p.Identity.Cloud))
		}
		w.Human("  trains on what it is sent: %s\n", p.Data.Trains)
		w.Human("  keeps it: %s", p.Data.Retention)
		if p.Data.ZeroRetention != "" {
			w.Human(" (zero retention: %s)", p.Data.ZeroRetention)
		}
		w.Human("\n  where it is processed: %s\n", p.Data.Residency)
		w.Human("  %saddress from %s; %s%s\n", dim, p.Verified, p.Docs, reset)
		add := "quilzo gateway route add NAME --provider " + p.ID + " --model MODEL"
		for _, prm := range p.Params {
			if prm.Default == "" {
				add += " --param " + prm.Name + "=..."
			}
		}
		switch {
		case p.Identity != nil:
			w.Human("\n  on the cloud, with its identity:\n  %s\n", add)
			w.Human("  %selsewhere, with a key: quilzo secret set %s < %s, then add --key-secret %s%s\n", dim, p.Key,
				map[bool]string{true: "service-account.json", false: "keyfile"}[p.Identity.Cloud == provider.CloudGoogle], p.Key, reset)
			return nil
		case p.Auth != "none":
			w.Human("\n  quilzo secret set %s < keyfile\n", p.Key)
			add += " --key-secret " + p.Key
		default:
			w.Human("\n")
		}
		w.Human("  %s\n", add)
		return nil
	}
	all := cat.All()
	if w.JSON(all) {
		return nil
	}
	group := ""
	for _, p := range all {
		if p.Group != group {
			group = p.Group
			w.Human("\n%s%s%s\n", bold, provider.GroupName(group), reset)
		}
		w.Human("  %-16s %-48s %s%s%s\n", p.ID, clip(p.Name, 48), dim, p.Where, reset)
	}
	w.Human("\n%squilzo gateway providers ID for one, with what it keeps and how to add it%s\n", dim, reset)
	return nil
}
