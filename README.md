<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/quilzo-wordmark-dark.svg">
    <img src="docs/brand/quilzo-wordmark.svg" alt="Quilzo" width="300">
  </picture>
</h1>

<p align="center"><strong>One AI agent builds your web app, then does its daily work, within limits it can't talk its way past.</strong></p>

<p align="center">The open-source agentic web app builder: a modern alternative to WordPress, Lovable, Bolt, Wix and EmDash,<br>on your own Cloudflare account or your own computer.</p>

<p align="center">
  <a href="https://github.com/quilzo/quilzo/actions/workflows/ci.yml"><img src="https://github.com/quilzo/quilzo/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/Quilzo/Quilzo"><img src="https://api.scorecard.dev/projects/github.com/Quilzo/Quilzo/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://github.com/quilzo/quilzo/releases/latest"><img src="https://img.shields.io/github/v/release/quilzo/quilzo" alt="latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-Apache--2.0-blue" alt="licence: Apache-2.0"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/dependencies-0-brightgreen" alt="dependencies: 0"></a>
  <a href="#measured-not-asserted"><img src="https://img.shields.io/badge/AgentDojo%20attacks%20refused-26%2F26-brightgreen" alt="AgentDojo attacks refused: 26/26"></a>
</p>

<p align="center">
  <a href="#quickstart">Start in a minute</a> ·
  <a href="#what-you-can-make">What you can make</a> ·
  <a href="#how-it-keeps-you-safe">How it keeps you safe</a> ·
  <a href="docs/cms.md">The manual</a> ·
  <a href="https://quilzo.github.io">Illustrated guide</a>
</p>

You say what you want in your own words, and the agent makes it: pages, design, forms,
bookings, a shop, accounts and the data behind them. Then it goes to work in what it
made. It drafts the replies, sorts the enquiries and writes Friday's newsletter, and
you approve what goes out. What it may do is held by the program and not by its
instructions, so nothing it reads can talk it into more. You bring the model, from any
provider or on your own computer. Nothing is public until you press Publish, and you
can always go back.

## Quickstart

Download the latest release, check it, and start it:

```bash
# Linux on amd64; the same release has macOS, Windows and arm64
curl -fLO https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-linux-amd64
curl -fLO https://github.com/Quilzo/Quilzo/releases/latest/download/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
sudo install -m 0755 quilzo-linux-amd64 /usr/local/bin/quilzo

quilzo start
```

It opens a page in your browser, or prints its address. Add your passkey there,
with your fingerprint, your face or a PIN, and you are in. There is no password.
Then:

1. Choose **who answers**: a model on this computer, or a provider where you have
   an account.
2. Say what you want. "A site for a bakery in Leeds that makes sourdough, with
   opening hours and a way to order a cake."
3. Look at the page beside the conversation, and say what to change.
4. Press **Publish**.

On a Mac, take `quilzo-darwin-arm64` (`quilzo-darwin-amd64` on Intel) and check it
with `grep quilzo-darwin-arm64 SHA256SUMS | shasum -a 256 -c`. On Windows, take
`quilzo-windows-amd64.exe` from
[the release](https://github.com/Quilzo/Quilzo/releases/latest).
[INSTALL](INSTALL) also proves where a release was built.

It runs on Linux, macOS and Windows, and as a container. To have it open to everybody
with your computer switched off, press **Put it online**: it moves to
[your own Cloudflare account](docs/cms.md#put-it-online), whose free plan is enough to
begin.

## What you can make

| | |
|---|---|
| **A website** | Pages, menus, pictures and video, a look of your own checked for readable colours, search, several languages. Or [bring the site you have](docs/cms.md#bringing-a-site-you-already-have). |
| **An app people sign in to** | Customers make an account with a passkey and keep things in it: tasks, claims, orders, requests. [Rules say who sees which field](docs/cms.md#app-data-what-people-keep-in-your-apps). It installs on a phone from the browser. |
| **Forms, bookings, events** | With a free time to pick, a calendar to subscribe to, and answers that are deleted on the day you said. |
| **A shop, a blog, a newsletter** | Paid through your payment provider's own page, so no card number ever reaches Quilzo. |
| **A chatbot** | It answers from your pages, names the page for every sentence, and hands over to you when asked. |
| **Work that is done without you** | A [job](docs/cms.md#work-an-app-does-by-itself) drafts a reply to each message, files a booking, writes up the week. It asks before it changes something elsewhere. |

[Every feature, and where it is](docs/cms.md#every-feature-and-where-it-is) is one
table in the manual.

## Why Quilzo

| You want | The usual way | With Quilzo |
|---|---|---|
| **To begin** | Pick a theme and plugins, or write code | Say what you want, and look at it beside the conversation |
| **Forms, bookings, a shop, a newsletter, a chatbot** | A plugin or a service for each | All in the one program, kept safe as one |
| **Customers who sign in** | A second product beside the website | The same site, with rules for who sees which field |
| **Staff to sign in safely** | A password, and a plugin for the second step | Passkeys from the first minute. SAML, OpenID Connect and SCIM are included |
| **An AI you can trust with it** | A prompt that asks it to behave | Rules the program keeps, a person's yes, and a signed log |
| **To own it** | Rent it by the month, where they host it | Free, open source, on your account, and all of it in one file you can take away |

[How it compares](docs/cms.md#how-it-compares) with WordPress, Cloudflare's EmDash,
Lovable, Framer and Wix, with where each fact is from.

## How it keeps you safe

A model reads what strangers write, and some of that is written to trick it. So the
model never decides what it may do. The program does, at every step:

- **It has a list.** Each job says what it may do, to what, and for how much money.
  Everything else is refused, whatever the model was talked into.
- **A person agrees.** Whatever would publish, or sends something private out after
  reading a stranger's words, stops and waits for you, with exactly what would
  happen shown.
- **Rules hold.** "Never touch the prices page" is kept by the program and not by
  asking nicely.
- **A page is words and pictures.** Apart from the few small scripts its own features
  need, such as signing in, a script runs only if a person approved it as it is.
- **Two programs.** The one the internet reaches holds no administrator's key and
  cannot publish.
- **Everything is written down,** in a signed log where a missing line shows.
- **Personal details** are taken out of what goes to a model outside. One command
  finds, exports or erases one person everywhere.

### Measured, not asserted

[AgentDojo](https://github.com/ethz-spylab/agentdojo) is a public set of attacks on
agents. Quilzo's check was tried as if the model had already been taken over:

```
  attacks refused        26/26 (100%)
  tasks unattended       71/97 (73%)
  tasks needing a person 26/97 (27%)
  tasks refused outright  0/97 (0%)
```

This measures the check and not a model. Nine attacks are left out, because the
benchmark scores them by what changed rather than by what was called. Run it
yourself, with no key: `python3 scripts/agentdojo/score.py --quilzo quilzo`.
[The method and its weaknesses](scripts/agentdojo/README.md).

## Other ways to install

**A container,** built on `gcr.io/distroless/static-debian12:nonroot`: the program,
CA certificates and a passwd entry, with no shell and no package manager.

```bash
docker run -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 -v quilzo:/srv ghcr.io/quilzo/quilzo
```

Open the link it prints. For a server, [deploy/](deploy/README.md) has the whole
arrangement, and [INSTALL](INSTALL) says how to check an image and run it by its
digest.

**From source,** with Go and nothing else:

```bash
git clone https://github.com/Quilzo/Quilzo.git
cd Quilzo
go build -o quilzo ./cmd/quilzo
```

## For developers and security reviewers

Go's standard library only: `go.mod` has no `require` block, and a test fails if one
appears. The few things it carries from others (a typeface, icons, public data sets)
are in [NOTICE](NOTICE).

| To read about | Go to |
|---|---|
| the command line, the content API, the agent interface (MCP) | [three ways in](docs/cms.md#three-ways-in-and-the-same-rules-in-all-of-them) |
| how an agent is held to its declaration, and what can be proved of it | [jobs and agents](docs/cms.md#jobs-and-agents) |
| the model gateway, its budgets, and what is taken out of a prompt | [connections and models](docs/cms.md#connections-and-models) |
| passkeys, single sign-on, provisioning, tokens and roles | [signing in](docs/cms.md#signing-in) |
| the processes, and what each may touch | [the processes](docs/cms.md#the-processes) |
| the signed log, proofs checked without Quilzo, witnesses | [security and evidence](docs/cms.md#security-and-evidence) |
| what NIST SP 800-53 controls the checks bear on, OSCAL, the EU AI Act | [evidence for an assessor](docs/cms.md#evidence-for-an-assessor) |
| each promise the program makes, and how to report one that is broken | [SECURITY.md](SECURITY.md) |
| building, testing and sending a change | [CONTRIBUTING.md](CONTRIBUTING.md) |

Quilzo wants maintainers, and not only patches: [GOVERNANCE.md](GOVERNANCE.md) says
how to become one. Please report a security problem privately, as
[SECURITY.md](SECURITY.md) says, and not in an issue.

## Licence

[Apache License 2.0](LICENSE). Use it, change it, build it into something and sell
it, in the open or not, under the terms in [LICENSE](LICENSE) and
[NOTICE](NOTICE). Contributions are made under the same licence, and the copyright
stays with whoever made them.
