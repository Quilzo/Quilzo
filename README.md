<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/quilzo-hello-dark.svg">
    <img src="docs/brand/quilzo-hello.svg" alt="Quilzo" width="300">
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
  <a href="#download"><b>Download</b></a> ·
  <a href="https://quilzo.io">Watch the film</a> ·
  <a href="#what-you-can-make">What it makes</a> ·
  <a href="#how-it-compares">How it compares</a> ·
  <a href="#how-it-keeps-you-safe">Security</a> ·
  <a href="https://quilzo.github.io">Guide</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/build-dark.webp">
  <img src="docs/screenshots/build.webp" alt="On the left, a conversation: “We are Ember & Rye: a bakery by day, and twelve supper tables at night”, and the list of what was made. On the right, the finished site.">
</picture>

**Say what you want, and look at it.** Pages, design, forms, bookings, customer
accounts, a chatbot: you ask in your own words and see each change beside the
conversation. Nothing is public until you press Publish, and you can always go back.

**Or press it, and change it yourself.** Any word, picture or part of
[a page](docs/cms.md#changing-a-page-by-pressing-on-it), with an Undo that is always in
the same place. No model is needed.

**Then the agent stays, and does the work.** It drafts the replies, sorts the enquiries
and writes Friday's newsletter. You approve what goes out.

**You keep all of it.** Quilzo is free and open source. It runs on your own computer or
your own Cloudflare account, with the AI model you choose.

## Download

Paste one line. It gets the program, checks it against the release, puts it with your
other programs and opens it.

**Windows:** open *Terminal* or *PowerShell* from the Start menu, and paste:

```powershell
irm https://quilzo.io/install.ps1 | iex
```

**Mac or Linux:** open *Terminal*, and paste:

```bash
curl -fsSL https://quilzo.io/install.sh | sh
```

**A server:**

```bash
docker run -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 -v quilzo:/srv ghcr.io/quilzo/quilzo
```

It asks for no administrator and no password, and you can
[read what it does](scripts/install.sh) first. The same line again gets a newer version,
and [another takes it away](INSTALL).

<details>
<summary><b>Or take the file yourself</b></summary>

It is one file, with nothing to install beside it.

| Your computer | The file |
|---|---|
| **Windows** | [Download for Windows](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-windows-amd64.exe) · [on ARM](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-windows-arm64.exe) |
| **Mac** | [Download for Apple silicon](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-darwin-arm64) · [for Intel](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-darwin-amd64) |
| **Linux** | [Download for Linux](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-linux-amd64) · [on ARM](https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-linux-arm64) |

Windows and a Mac warn about a file a browser brought until its maker is known to
Microsoft or Apple, and Quilzo's is not yet. The line above brings it another way and
checks it itself. [How to check a file](INSTALL) you took by hand.

</details>

Your browser opens. Then:

1. **Add your passkey,** with your fingerprint, your face or a PIN. There is no password.
2. **Choose the model:** one on this computer, or a provider where you have an account.
3. **Say what you want.** "A site for a bakery in Leeds, with opening hours and a way to
   order a cake."
4. **Press Publish.** To keep it open with your computer off, press **Put it online**: it
   moves to [your own Cloudflare account](docs/cms.md#put-it-online), whose free plan is
   enough to begin.

## What you can make

| | |
|:---:|:---:|
| <img src="docs/screenshots/site.webp" alt="A bakery's home page: “Bread from the night, supper from the coals”, beside a picture of a bowl"> | <img src="docs/screenshots/chatbot.webp" alt="The same page with its chatbot open, answering a question about nuts and naming the page the answer is from"> |
| **A site or an app** that installs on a phone, with [accounts for your customers](docs/cms.md#app-data-what-people-keep-in-your-apps) | **A chatbot** that answers from your pages and shows where each sentence is from |
| <img src="docs/screenshots/jobs.webp" alt="Two jobs: a letter to subscribers every Friday, and a drafted reply whenever somebody writes. Each says what it reads and that it publishes nothing"> | <img src="docs/screenshots/analytics.webp" alt="Analytics: 9,729 views in thirty days, a chart by day, the most read pages and where visitors came from"> |
| **Work done for you:** [jobs](docs/cms.md#work-an-app-does-by-itself) with a time or a cause, tried out before they may write | **Visitors counted without cookies,** and fair A/B tests |

Also a shop through your own payment provider, bookings, forms, events, a blog, a
newsletter, more than one language, and [the site you already
have](docs/cms.md#bringing-a-site-you-already-have) brought across.
[Every feature, and where it is](docs/cms.md#every-feature-and-where-it-is).

## Get found, and get paid

A site nobody finds sells nothing. So Quilzo says each week what is most worth doing,
from your own figures, and does what it can of it.

- **[Be found](docs/cms.md#being-found-by-customers).** Say once when you are open and
  where you are, and search engines, maps and AI assistants read it. Your products go into
  the lists that Google's free listings, Microsoft, Meta and Pinterest read, and ChatGPT's
  where it sells, and a customer's own Claude or ChatGPT can ask your site what it sells and when you are free.
- **[Lose nobody who comes](docs/cms.md#writing-to-customers).** Reminders before a visit,
  thanks after it, reviews only somebody who booked or bought can write, and one inbox with whoever has
  waited longest on top.
- **[Get paid](docs/cms.md#taking-payments).** A Buy button, a deposit on a booking, a
  subscription, a voucher code. The card is taken by Stripe, in your account; Quilzo takes
  no share.
- **[Know what works](docs/cms.md#being-found-by-customers).** Which search, map, post or
  poster brought the people who booked, wrote or went to pay, without a cookie.

It promises no place in anybody's results, because nobody can.

## How it compares

| Instead of | You get with Quilzo |
|---|---|
| **WordPress** | No plugins to choose, update or be broken into through. In 2025, [91% of the new weaknesses around WordPress](https://patchstack.com/whitepaper/state-of-wordpress-security-in-2026/) were in plugins |
| **EmDash,** from Cloudflare | A builder for the owner of the site, today. The one there is [an alpha for hosting companies to run](https://blog.cloudflare.com/emdash-cms-plugin-registry), and a theme is [an Astro project](https://blog.cloudflare.com/emdash-wordpress/). The agent that builds it here stays to run it |
| **Lovable** | No credits to buy. SCIM and a signed audit log are included, where they are in [the Enterprise plan](https://docs.lovable.dev/introduction/subscription-plans) there |
| **Framer** | Company sign-in is included, where it is in [the Enterprise plan](https://www.framer.com/pricing) there |
| **Wix** | A site you can take away in one file, with every version. One there ["needs to be hosted and operated on Wix's servers"](https://support.wix.com/en/article/exporting-or-embedding-your-wix-site-elsewhere), unless it is made in [Studio Two](https://www.wix.com/press-room/home/post/wix-introduces-studio-two-a-truly-open-ai-native-visual-editor-for-professional-web-creation), a new editor for professionals that can export code |

Read on their own pages between 27 and 31 December 2026.
[The longer comparison](docs/cms.md#how-it-compares).

## How it keeps you safe

A model reads what strangers write, and some of that is written to trick it. So the model
never decides what it may do. The program does, at every step.

| | |
|:---:|:---:|
| <img src="docs/screenshots/approval.webp" alt="A change waiting for approval, marked: a model wrote this change"> | <img src="docs/screenshots/security.webp" alt="The security screen: 75 of 75 rules checked, no critical or high findings"> |
| **A person says yes** to the exact change, and never the one who made it | **75 rules check your setup,** and say how to fix what they find |

- **Each job has a list** of what it may do, to what, and for how much money. Everything
  else is refused, whatever the model was talked into.
- **Rules hold.** "Never touch the prices page" is kept by the program.
- **Your team signs in** with passkeys, or your company's own sign-in by OpenID Connect
  or SAML, with SCIM.
- **Two programs.** The one the internet reaches holds no administrator's key and cannot
  publish.
- **Everything is written down,** in a signed log where a missing line shows.
- **Personal details are masked** before a model outside sees them, unless you allow it.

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

[INSTALL](INSTALL) says how to check a file or an image, and where it was built. For a
server, [deploy/](deploy/README.md) has the whole arrangement. The image is built on
`gcr.io/distroless/static-debian12:nonroot`: the program, CA certificates and a passwd
entry, with no shell and no package manager.

From source, with Go and nothing else:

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
