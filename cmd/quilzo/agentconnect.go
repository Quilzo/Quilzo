// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
)

// `quilzo agent connect NAME`: an agent built elsewhere, pointed at the
// model gateway in one step.
//
// It took seven: declare the agent, name its sponsor, grant its principal
// a role, in that order, issue a token after the grant (one issued before
// it carries reader, and the gateway refuses it), and work out which URL
// and which key each SDK reads. Done by hand on a fresh store, each was a
// refusal before it was a step, and an agent built with somebody else's
// framework is where most agents are.
//
// What it does not do is switch the gateway on. models.remote weakens the
// default, takes a reason on the record and may wait for a second
// administrator; a step inside a convenience command would be the place
// that decision stopped being made. So it refuses, and names the command.
//
// The key it issues reaches the model gateway and nothing else
// (auth.Scope's Models). Using a model takes the author role, and an
// author's key would also write drafts through the content API, outside
// the declaration that binds the agent at the gateway.

func agentConnect(root string, args []string) error {
	return agentConnectAs(root, args, resolveCaller(root, flagToken))
}

// agentConnectAs is agentConnect for a caller already known.
func agentConnectAs(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("agent connect", flag.ContinueOnError)
	kind := fs.String("kind", "", "declare it from this template first, when it is not declared yet (quilzo agent templates)")
	ttl := flagDuration(fs, "ttl", 0, "how long its key lasts (default from config)")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo agent connect NAME [--kind KIND] [--ttl 720h]")}
	}
	c, err := connectAgent(root, args[0], *kind, *ttl, "", caller)
	if err != nil {
		return err
	}
	name, tok, expires := c.name, c.tok, c.expires
	if w.JSON(map[string]any{"agent": name, "principal": c.principal, "sponsor": c.sponsor, "declared": c.declared,
		"granted": c.granted, "token": c.secret, "token_id": tok.ID,
		"expires": expires.Format(time.RFC3339), "scope": tok.Scope.String(), "model": "agent/" + name,
		"openai_base_url": c.base + "/v1", "anthropic_base_url": c.base}) {
		return nil
	}
	// The settings on stdout, as KEY=value lines and nothing else, so
	// `quilzo agent connect NAME > NAME.env` is the file the agent reads;
	// what is said about them goes to stderr.
	for _, kv := range c.env {
		fmt.Printf("%s=%s\n", kv[0], kv[1])
	}
	n := w.Notes()
	dim, reset := n.Dim(), n.Reset()
	n.Human("\n%s connected: its key reaches the model gateway and nothing else\n", name)
	if c.declared {
		n.Human("  %sdeclared as %s; `quilzo agent show %s` says what it may do%s\n", dim, c.manifest.Kind, name, reset)
	}
	n.Human("  %sanswered for by %s, who is charged for what it spends%s\n", dim, c.sponsor, reset)
	if c.granted != "" {
		n.Human("  %s%s now holds %s on /, which the gateway needs; it also bounds its runs here%s\n",
			dim, c.principal, c.granted, reset)
	}
	n.Human("  %skey %s, until %s; shown once: `quilzo token revoke %s` ends it%s\n",
		dim, tok.ID, expires.Format("2 January 2006"), tok.ID, reset)
	n.Human("\n  OpenAI's and Anthropic's SDKs, and Claude Code, read these settings by themselves. In Python:\n")
	n.Human("    from openai import OpenAI\n")
	n.Human("    OpenAI().chat.completions.create(model=\"agent/%s\", messages=[{\"role\": \"user\", \"content\": \"hello\"}])\n", name)
	n.Human("  %sany model name it sends is %s's call; agent/%s says so%s\n", dim, name, name, reset)
	n.Human("  %swhat it spent: quilzo gateway status; what it did: quilzo fleet%s\n", dim, reset)
	return nil
}

// connection is an agent connected: what was done, and the settings its
// SDK reads, with the key in them shown this once.
type connection struct {
	name, principal, sponsor string
	// declared is true when connecting declared it, as manifest.
	declared bool
	manifest agent.Manifest
	// granted is the role its principal was given, when it held none.
	granted string
	tok     auth.Token
	secret  string
	expires time.Time
	base    string
	env     [][2]string
}

// connectAgent is `quilzo agent connect`, for any surface: the command
// line prints what it returns, and the Models screen shows it once.
//
// base is where the agent's SDK reaches this Quilzo; empty is the admin's
// address when one is set, and otherwise quilzo serve's default, as an
// enrolment link says.
func connectAgent(root, name, kind string, ttl time.Duration, base string, caller *Caller) (*connection, error) {
	principal := agent.Principal(name)
	now := time.Now()

	// Everything is checked before anything changes, so a refusal leaves
	// the store as it was and the command can simply be run again.
	if caller.Kind == audit.KindAI {
		return nil, errors.New("an agent is connected by a person: a model that could connect one could give itself a key")
	}
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return nil, fmt.Errorf("connecting an agent grants its role and issues its key, which is an administrator's: %w", err)
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, err
	}
	if !cfg.Bool("models.remote") {
		return nil, errBlocked{errors.New("the model gateway at /v1 is switched off here. Switching it on is its own " +
			"decision, with the reason on the record:\n" +
			"    quilzo config set models.remote true --accept-risk \"agents built elsewhere use it\"\n" +
			"  then run this again")}
	}
	gw, _, err := modelGateway(root)
	if err != nil {
		return nil, err
	}
	if gw == nil {
		return nil, errBlocked{errors.New("the gateway has no model to send calls to. Add a route, for Ollama or any " +
			"OpenAI-compatible endpoint:\n" +
			"    quilzo gateway route add local --url http://127.0.0.1:11434/v1 --model llama3.1\n" +
			"  then run this again")}
	}

	set, err := loadAgents(root)
	if err != nil {
		return nil, err
	}
	_, declared := set.Agents[name]
	var m agent.Manifest
	switch {
	case !declared && kind == "":
		return nil, errMisused{fmt.Errorf("no agent called %q is declared here: add --kind KIND to declare it "+
			"(quilzo agent templates says what each is for)", name)}
	case declared && kind != "":
		return nil, errMisused{fmt.Errorf("%s is already declared; leave out --kind to connect it as it is", name)}
	case !declared:
		if m, err = manifestOfKind(root, name, kind); err != nil {
			return nil, err
		}
	}

	// Who answers for it. The gateway charges what it spends to its
	// sponsor, and an agent nobody answers for is the thing a fleet view
	// exists to find; connecting one without a sponsor would make another.
	sponsor := ""
	if id := set.identityOf(name); id != nil && id.Sponsor != "" {
		if id.Expired(now) {
			return nil, fmt.Errorf("%s's identity ended on %s; renew it first: quilzo agent renew %s",
				name, id.Expires.UTC().Format("2 January 2006"), name)
		}
		sponsor = id.Sponsor
	} else if caller.Kind != audit.KindHuman || !hasStanding(root, caller.Name) {
		return nil, fmt.Errorf("nobody answers for %s, and this token is not a person's who could: "+
			"quilzo agent sponsor %s PERSON, then run this again", name, name)
	}

	// Its role. The gateway takes author on the whole site. A principal
	// that holds nothing is given exactly that; one that holds something
	// narrower was narrowed by somebody, and widening it is their decision
	// to revisit, not this command's to make in passing.
	pol, err := loadPolicy(root)
	if err != nil {
		return nil, err
	}
	grant := false
	if pol == nil || !pol.Evaluate(principal, auth.ActUseModels, "/").Allowed {
		if pol != nil {
			for _, b := range pol.Snapshot() {
				if b.Principal == principal {
					return nil, fmt.Errorf("%s holds a narrower role here than the gateway needs, which is author "+
						"on /. Widen it deliberately if that is right:\n    quilzo auth grant %s author", principal, principal)
				}
			}
		}
		grant = true
	}

	life := ttl
	if life == 0 {
		life = cfg.Dur("token.ttl.default")
	}
	if max := cfg.Dur("token.ttl.max"); life > max {
		return nil, fmt.Errorf("a %s key is longer than token.ttl.max (%s)", config.FormatDuration(life), config.FormatDuration(max))
	}

	// The changes, each recorded as the command that makes it records it.
	if !declared {
		// declareAgent names whoever declares it as its sponsor.
		if err := declareAgent(root, m, true, false, caller); err != nil {
			return nil, err
		}
		sponsor = caller.Name
	} else if sponsor == "" {
		id, err := agent.NewIdentity(caller.Name, caller.Name, 0, now)
		if err != nil {
			return nil, err
		}
		if err := updateAgents(root, func(set *agentSet) error {
			set.Identities[name] = id
			return nil
		}); err != nil {
			return nil, err
		}
		if err := recordE(root, caller.auditRecord("agent.sponsor", "/", audit.Success, map[string]string{
			"agent": name, "sponsor": caller.Name, "until": id.Expires.UTC().Format(time.RFC3339)})); err != nil {
			return nil, err
		}
		sponsor = caller.Name
	}
	if grant {
		if _, err := updatePolicy(root, func(p *auth.Policy) error {
			return p.Grant(auth.Binding{Principal: principal, Role: auth.RoleAuthor, Resource: "/",
				GrantedBy: caller.Name, Note: "quilzo agent connect: the model gateway takes author"})
		}); err != nil {
			return nil, err
		}
		record(root, audit.Record{Action: "auth.granted", Resource: "/", Outcome: audit.Success,
			Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
			Detail: map[string]string{"subject": principal, "role": string(auth.RoleAuthor), "deny": "false",
				"expires": expiryText(0)}})
	}

	ts, err := loadTokens(root)
	if err != nil {
		return nil, err
	}
	secret, tok, err := ts.IssueScoped(name+"-gateway", principal, auth.RoleAuthor, "/", life, auth.RoleAdmin,
		auth.Scope{Models: true})
	if err != nil {
		return nil, err
	}
	if err := ts.RecordKind(tok.ID, auth.KindProgram); err != nil {
		return nil, err
	}
	if err := saveTokens(root, ts); err != nil {
		return nil, err
	}
	expires := time.Unix(tok.ExpiresAt, 0).UTC()
	record(root, audit.Record{Action: "token.issue", Resource: tok.Resource, Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"issued_id": tok.ID, "for": principal, "role": string(tok.Role),
			"kind": auth.KindProgram, "scope": tok.Scope.String(), "expires": expires.Format(time.RFC3339)}})

	// Anthropic's key as ANTHROPIC_AUTH_TOKEN: its SDKs read either, and
	// Claude Code sends the token without asking whether to trust it, and
	// warns of a conflict when both are set.
	if base == "" {
		base = strings.TrimSuffix(enrolURL(root, ""), "/enrol/")
	}
	env := [][2]string{{"OPENAI_BASE_URL", base + "/v1"}, {"OPENAI_API_KEY", secret},
		{"ANTHROPIC_BASE_URL", base}, {"ANTHROPIC_AUTH_TOKEN", secret}}

	c := &connection{name: name, principal: principal, sponsor: sponsor, declared: !declared, manifest: m,
		tok: tok, secret: secret, expires: expires, base: base, env: env}
	if grant {
		c.granted = string(auth.RoleAuthor)
	}
	return c, nil
}
