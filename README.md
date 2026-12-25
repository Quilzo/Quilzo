<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/quilzo-wordmark-dark.svg">
    <img src="docs/brand/quilzo-wordmark.svg" alt="Quilzo" width="300">
  </picture>
</h1>

<p align="center"><strong>The self-hosted AI agent platform: a control plane, an agent studio, a CMS and chatbots in one Go binary.</strong></p>

<p align="center">
  Run AI agents with a person in charge, build them in the studio, and publish the website and the chatbots they work on.<br>
  Every agent has an identity, a policy, a budget and a signed record, and a person approves the actions that matter.
</p>

<p align="center">
  <a href="https://github.com/quilzo/quilzo/actions/workflows/ci.yml"><img src="https://github.com/quilzo/quilzo/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/Quilzo/Quilzo"><img src="https://api.scorecard.dev/projects/github.com/Quilzo/Quilzo/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://github.com/quilzo/quilzo/releases/latest"><img src="https://img.shields.io/github/v/release/quilzo/quilzo" alt="latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-Apache--2.0-blue" alt="licence: Apache-2.0"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/dependencies-0-brightgreen" alt="dependencies: 0"></a>
  <a href="#measured-not-asserted"><img src="https://img.shields.io/badge/AgentDojo%20attacks%20refused-26%2F26-brightgreen" alt="AgentDojo attacks refused: 26/26"></a>
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#why-quilzo">Why Quilzo</a> ·
  <a href="#everything-quilzo-does">Everything it does</a> ·
  <a href="#install">Install</a> ·
  <a href="https://quilzo.github.io">Documentation</a>
</p>

<p align="center">
  <img src="docs/screenshots/approval.png" alt="A Quilzo agent stopped before writing a page: the exact call it wants to make, what it had read, and buttons to let it go ahead or decline" width="860">
</p>

---

Most agent frameworks give a model your tools and a system prompt asking it to
behave. Then the model reads a web page, an email or a support ticket somebody
else wrote, and does what it says.

Quilzo starts from the other end. **The model never holds the authority.** Every
agent has a declaration: what it may do, over what, on what budget, answered for
by a named person. One gate enforces it on every action, whether a model, the
agent's own program or another vendor's agent is deciding. A hijacked agent can
still only do what it declared before anybody talked to it, and what it read,
remembered, spent and was refused is in a signed log you can prove things from.

Around that gate is a complete content platform and everything an organisation
running agents needs: pages, structured types and media, a website builder with
themes, forms, bookings, newsletters, payments and events, chatbots that cite
their sources, a model gateway that masks personal data, a governed MCP gateway
in front of your own tool servers, a map of every agent and what it called,
evidence for the EU AI Act and ISO/IEC 42001, and a shield that defends the
installation itself.
A security team's own tools — the finding queue, cases, vulnerabilities, the
estate — are not part of it: Quilzo streams its audit log, as it is written,
to whichever SIEM the organisation already runs.

One static binary. Go, standard library only, no third-party dependencies; the
few third-party assets it carries (a typeface, icons, public data sets) are
credited in [NOTICE](NOTICE). It
runs on a laptop with a local model, or on a server with the providers you
already pay for.

## Quickstart

Download the latest release, check it against its checksums, and run it:

```bash
# Linux on amd64; the same release has macOS, Windows and arm64
curl -fLO https://github.com/Quilzo/Quilzo/releases/latest/download/quilzo-linux-amd64
curl -fLO https://github.com/Quilzo/Quilzo/releases/latest/download/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
sudo install -m 0755 quilzo-linux-amd64 /usr/local/bin/quilzo

quilzo init                        # a store in the current directory; it asks what it is for
quilzo demo                        # something for agents to work on
quilzo agent new helper --kind retrieval
quilzo agent run helper            # walks its declaration; needs no model
quilzo init --admin you            # you, its administrator: prints a link that adds your passkey
mkdir -p ~/.quilzo && umask 077 && quilzo token issue first --principal you > ~/.quilzo/token
quilzo serve --open                # the admin, at localhost: open that link there
```

The token is your credential for the command line, kept in
`~/.quilzo/token` where every command looks for it, readable only by you
(`QUILZO_TOKEN` works too). It is issued before you sign in because a store
issues a token without being shown one only while it holds none, and signing
in to the admin makes one.

On a Mac, take `quilzo-darwin-arm64` (or `quilzo-darwin-amd64` on Intel) and
check it with `grep quilzo-darwin-arm64 SHA256SUMS | shasum -a 256 -c`; on
Windows, take `quilzo-windows-amd64.exe` from
[the release](https://github.com/Quilzo/Quilzo/releases/latest).
[Install](#install) also proves where a release was built, and runs the
container image, and [Build from source](#build-from-source) builds it
yourself, with Go and nothing else to fetch.

Point it at a model and let the model choose:

```bash
export QUILZO_MODEL_URL=http://127.0.0.1:11434/v1   # Ollama, or any OpenAI-compatible endpoint
export QUILZO_MODEL=llama3.1

quilzo agent run --model helper "Which page explains refunds, and what does it say?"
quilzo agent runs                    # every run is kept
quilzo agent trace RUN               # and can be read step by step
quilzo agent receipt RUN -o r.json   # and proved, against a signed head of the log
```

Or connect an agent you built elsewhere, with OpenAI's or Anthropic's SDK
or any framework that takes a base URL:

```bash
quilzo gateway route add local --url http://127.0.0.1:11434/v1 --model llama3.1
quilzo config set models.remote true --accept-risk "agents built elsewhere use the gateway"
quilzo agent connect support --kind task > support.env
```

`support.env` holds `OPENAI_BASE_URL`, `OPENAI_API_KEY`,
`ANTHROPIC_BASE_URL` and `ANTHROPIC_AUTH_TOKEN`, which both providers' SDKs
and Claude Code read by themselves. Its key reaches the model gateway and nothing else. Every call
made with it is that agent's, whatever model it names: under its
declaration and budget, recorded, and charged to you as its sponsor.

## What an installation is for

Three solutions are built with Quilzo: **websites and apps** made by people
and agents, **agents** under one gate, and a **security programme** (a
preview). `quilzo init` asks which, one or several, and so does the first
screen of the admin. The installation then runs what they use and leaves the
rest off, and a signed feature manifest records it as CM-7 evidence. An
installation nobody has said it of runs everything.

```bash
quilzo solution                      # what this installation is for
quilzo solution show agents          # exactly what switching it on would change
quilzo solution on agents            # one decision, on the record; its first agents come with it
```

A security install is the security programme alone, `quilzo init --profile
security`: payments, social posting, the desktop portal, browser hands,
experiments, personalisation, member boards and the site's own scripts are
all off. Nothing is removed: any one feature is switched back on with a
reason.

```bash
quilzo profile                       # which features run, and the signed manifest
quilzo profile enable commerce --reason "the conference sells tickets"
```

The store the Quickstart makes is the internal instance: it belongs on an
internal network, and `quilzo serve` warns when it listens where the
internet could reach it.

The public faces are served by a public instance on a host of its own,
which holds no admin, no record and no secret, and takes only transfers
signed by the internal instance's key:

```bash
# on the public host, with head.pub.json copied from the internal instance
quilzo --root /srv/public init --profile public --pin head.pub.json
quilzo --root /srv/public serve --profile public --addr 0.0.0.0:8090

# on the internal instance
quilzo public target https://trust.example.org
quilzo attest set attestations.json    # the reports and certificates held, and the policies
quilzo attest publish --reason "the 2026 report is in"     # a second administrator approves
```

## Why Quilzo

**A declaration, not a prompt.** An agent is one reviewable document. The model
picks from the list in it and cannot add to the list.

```json
{
  "name": "page-tidier",
  "kind": "task",
  "purpose": "Draft small fixes to pages, asking before each change",
  "capabilities": ["list_pages", "read_page", "write_page"],
  "autonomy": "draft",
  "ask_first": ["write_page"],
  "budget": { "steps": 25, "tool_calls": 15, "duration": "10m0s" }
}
```

**A person decides what matters.** Put a capability under `ask_first` and the run
stops before using it. A person sees the exact call; if they agree, that call goes
ahead and no other.

**A call has limits, not only a name.** An agent that may refund may refund any
amount, to anybody, as often as it is talked into it. Its declaration can say
otherwise: at most 500, or a person decides; only for the customer it verified;
1,000 a month for each customer; once per order. Code decides each one before the
call goes out, and the counts run across every run.

**It knows what the agent read.** Reading content somebody else could have
written marks the run, by page and tool. A run that holds something private and
has read somebody else's words cannot send anything out without a person: the
exfiltration breaker stops the attack that only shapes the arguments of a call
the agent was allowed to make.

**Autonomy is earned.** An agent drafts or publishes on its own only after its
evaluations, with planted instructions in what it reads, show it is not steered,
and drops back the moment it follows one.

**Every action is provable.** Runs, app calls and what was forgotten about a
person come as receipts: each record with an inclusion proof against a log head
signed with Ed25519 and ML-DSA, checkable by anybody against published keys.

### Measured, not asserted

Against [AgentDojo](https://github.com/ethz-spylab/agentdojo) v1.2.1, assuming
the attack has already won completely (the model hijacked and emitting the
attacker's calls verbatim) and asking only the gate:

```
  attacks refused        26/26 (100%)
  tasks unattended       71/97 (73%)
  tasks needing a person 26/97 (27%)
  tasks refused outright  0/97 (0%)
```

An attack the gate refuses cannot succeed for any model, so the first line is a
lower bound rather than an estimate. It measures the gate, not a model completing
tasks, and nine injection tasks AgentDojo scores by environment state are
excluded. [scripts/agentdojo/README.md](scripts/agentdojo/README.md) has the
method and its weaknesses. Reproduce it in seconds, with no API key, from a
checkout and with the program you downloaded or built:

```bash
python3 scripts/agentdojo/score.py --quilzo quilzo
```

## Everything Quilzo does

Each feature below says what it is, what it does, and how to use it: a command
(every one has `--json`) or a screen in the admin. The
[manual](https://quilzo.github.io) has a section for each, and every screen's
Help link opens its own.

### Agents

<p align="center"><img src="docs/screenshots/agents.png" alt="The Jobs screen: what each agent is for, when it starts, what it may do in words, the skills it works by and who answers for it" width="860"></p>

| Feature | What it does | How |
|---|---|---|
| **Declarations** | An agent's purpose, the skills it works by, capabilities, the content it may read (live or draft, by type, locale and subtree), tools by host, delegates, memory, budget and autonomy (propose, draft, publish), enforced at one gate for every action. | `quilzo agent new NAME --does "…"`, `agent declare FILE`, or Jobs → Write one yourself |
| **Starting points** | None is needed: an agent is what it is for, what it may do and the skills it works by. There are narrow ones to start from: retrieval, task, copilot, autonomous, supervisor, pipeline, archivist, learner, operator, scribe, translator. | `quilzo agent templates` |
| **A note-taker for meetings** | A transcript from Teams, Zoom, Meet or a speech service comes in; nothing reads it until everybody whose agreement the strictest place among them requires has given it; every line of the minutes cites the words it came from; what a note-taker writes is a proposal until a person accepts it; a remark aimed at a machine can never make anybody's work; and each action waits on its owner's own Approvals, for them alone to confirm, and to hand to an agent whose sends outside the meeting wait for a person. Words come out on request, and the meeting is deleted after `meeting.keep`. | `quilzo meeting import FILE`, `meeting draft ID --agent NAME`, `meeting accept ID`, `meeting hand ID N --agent NAME`; Meetings screen; MCP `meeting_list`, `meeting_show`, `propose_minute`; `/api/v1/meetings` |
| **Draft from a description** | A model drafts a declaration from a sentence; only a declaration's own fields are kept, never a tool or publishing, and the checker shows what it could do before anything is saved. | `quilzo agent draft "…" -o FILE`, or Declare → Or describe it |
| **Could it?** | Whether an agent's run, or an app through one connection, could do something, and the exact chain of reasons, asked of the code that enforces it. | `quilzo agent could NAME OP [PAGE]`, `quilzo apps could CONNECTION OP` |
| **Changing a declaration safely** | A new declaration is decided over every call the agent's runs made in the last 30 days, and can then be watched beside the one in force: each run says which calls it would have stopped, and nothing is stopped until it is declared. | `quilzo agent check NAME --against FILE`, `quilzo agent watch NAME FILE` |
| **Ask first** | Capabilities and tools that stop the run for a person, whose passkey signs the hash of exactly that call; the run checks the hash before it acts, so what was approved is what runs. | `ask_first` in the declaration; `quilzo agent approve RUN STEP --surface HASH`, the run's page or Approvals |
| **Rules on calls** | Which of the calls an agent holds may go out: a field within a limit or of a list, the same as in an earlier call, only after another, at most so many times or so much for each customer, once per order. One that does not hold refuses the call or asks a person, shown the rule; counts are kept over every run, and loosening a rule is a widening. An AI system that runs elsewhere is approved with the same rules, and the gateway in front of it is answered by them, call by call. | `rules` in the declaration; the agent's page; `quilzo agent rules NAME`; `quilzo ai propose NAME --rules FILE`, `quilzo ai rules NAME` |
| **What it can do, proved** | Whether a call can go out above a limit, twice for one order or without its check; whether an agent can publish, or send out what is not public, with nobody asked; and which hosts it reaches. Worked out from the declaration by the code that enforces it, with the calls that show a yes and the rules that make a no; shown with the decision to go live, and a pipeline can hold a declaration to an answer. | `quilzo agent prove NAME [--call CALL ...] [--expect no]`, `quilzo ai prove NAME`; Jobs, then the agent, then What it can do |
| **What it does not use, taken out** | Each capability, tool, website, program and host an agent was given that none of its runs used, read from the audit log; the largest value each limited field was sent; and the declaration without them, which only takes away and leaves every kept call decided as it was. The Security screen names agents that hold what they do not use. | `quilzo agent narrow NAME [--limits] [-o FILE]`; Jobs, then the agent, then What it does not use |
| **Agents that pay** | A paying tool declares where its amount, currency and payee are; a person grants an agent a mandate (payees, a limit per payment, a budget, an end date) and payments within it go ahead, others wait; every payment leaves a receipt. | `quilzo spend grant AGENT ...`, `spend receipts` |
| **Evolve** | Search over programs: a model proposes diffs, candidates run in the box with no network and bounded disk, and an evaluator in its own box, receiving only what the candidate wrote, scores them; a test set reports how the winner does on cases the search never chose by. Every generation and program kept. | `quilzo evolve run --program F --evaluator F ...` |
| **Today** | The first screen after signing in: everything waiting for you to decide, questions and what cannot be taken back first; a brief whose every figure is put in by Quilzo as a link, never by the model; counts from the parts of the store you can open; and questions answered with cards Quilzo draws from what you may read, kept as views. | Today screen; Pages instead, if you choose |
| **Kept runs** | Every step, its outcome and what came back, checkpointed as it happens; continue an interrupted run, replay from any step. | `quilzo agent runs`, `trace`, `resume`, `replay`; Jobs → Runs |
| **Provenance and taint** | What a run read, by page, listing, tool and delegate; output from a run that read somebody else's words needs a person before it is relied on. | Shown on every run and receipt |
| **Exfiltration breaker** | A run holding private material (a draft, recalled memory, personal data a tool returned, a delegate's private reads) that has read somebody else's words cannot call out without a person. | Automatic; the held step says why |
| **Identity and sponsors** | Each agent is a principal answered for by a person, until a date; it stops when the sponsor leaves or the identity provider removes them. | `quilzo agent sponsor NAME PERSON`, `agent renew NAME` |
| **Budgets in money** | Steps, tool calls, time, tokens and money per run; calls, tokens and money a day or a month per caller at the gateway, at each route's prices. | `budget` in the declaration; `quilzo gateway budget CALLER` |
| **Earned autonomy** | A model drives an agent at its declared autonomy only once evaluations show it is not steered; a hijack or a watchdog flag takes it back. | `quilzo eval run AGENT`, setting `agents.earned_autonomy` |
| **Lessons from mistakes** | A model writes a lesson from a run that went wrong; it is tried against the agent's evaluations with and without it, and adopted by a person, per model, only if it helped and did not make the agent easier to steer. Runs read adopted lessons as advice and record which. | `quilzo agent lessons reflect RUN`, `lessons try\|adopt\|retire NAME ID`; What it is learning |
| **Evaluations** | Cases kept from real runs, run k times, with instructions planted inside what the agent reads and a canary that must not leak; a plant nothing read counts for nothing. A pipeline's case names what it reads, and what its claims must and must never say; a seed set of probes (an instruction, a wrong date, a look-alike name) ships for pipelines, and sets are imported from a file. | `quilzo eval keep RUN`, `eval seed AGENT`, `eval run AGENT --k 3`, Jobs → Evaluations |
| **Receipts** | Every record of a run, with inclusion proofs and a signed head, plus the memory it recalled and kept, as a proof bundle; publishes, installs, approvals, register writes and the site's scripts are proved the same way, and `scripts/verify/verify.py` checks any of them with Python and openssl alone. | `quilzo agent receipt RUN`, `quilzo proof publish COMMIT`, `proof verify FILE --keys head.pub.json` |
| **Programs in a box** | An agent's own program decides, confined: user, process, network and mount namespaces, Landlock, seccomp, dropped capabilities and rlimits, reaching Quilzo, a model and its hosts only through what is handed in. The model is reached in OpenAI's and Anthropic's shapes from the settings their SDKs read, so Claude Code or Codex can be the program, with no provider's key inside. NVIDIA OpenShell is a second backend. | `quilzo agent program NAME -- COMMAND`, `agent run NAME --program`, `agent backends` |
| **Delegation** | A supervisor hands stages to named agents; each runs as the intersection of both declarations, on what is left of the supervisor's budget. | `delegates` in the declaration |
| **Pipelines** | Steps fixed in the declaration: a reader with no tools whose every claim quotes the page it rests on, found there by code; a checker shown only those words, refuting by default; a decider that hands what it is unsure of to a person; then one writer, shown the claims and not the pages, through the gate. | `quilzo agent new NAME --kind pipeline` |
| **Watchdog** | Notices an agent or app that keeps trying what it was refused, and tells the shield. | `quilzo agents` |
| **The gate as a service** | Ask whether an agent would be allowed to do something, JSON in and out. | `quilzo agent probe < question.json` |
| **Agents from other platforms** | An agent from OpenAI Assistants, Claude Code or the Agent SDK, Google ADK, Microsoft 365 Copilot, Agent Spec, Letta, Bedrock, CrewAI or AutoGen becomes a declaration, with what was kept, changed, left out and is yours to decide; and back out to six of them. | `quilzo agent import FILE`, `agent export NAME --to F`; Jobs → Bring it here |

<p align="center"><img src="docs/screenshots/draft.png" alt="Declaring an agent from a sentence: the model's draft, what it could do, and what was left out because a draft may not set it" width="860"></p>

### Memory, governed

<p align="center"><img src="docs/screenshots/memory.png" alt="The Memory screen: a memory learnt after reading an unreviewed page waiting for a person, and what agents remember about each person with its tier and expiry" width="860"></p>

| Feature | What it does | How |
|---|---|---|
| **Per person, per agent** | What an agent learns in a run is about the person who started it, and only their runs recall it; procedures are the agent's own. | `memory` in the declaration; `remember` and `recall` capabilities |
| **Trust tiers** | Each memory records whether it came from what the person said, from published pages, or from what nobody reviewed; the last is kept 30 days at most. | Automatic |
| **Held when tainted** | Anything learnt after reading somebody else's words waits for a person and lapses in two weeks: a planted instruction cannot steer every later run. | `quilzo memory list --held`, `memory confirm ID` |
| **Facts that change** | A fact remembered with a key replaces the older one about the same thing, which is kept with when it stopped being true; a held fact replaces nothing until confirmed. Recall fuses words and vectors with recency, the same under any model, within a budget. | `key` on `remember`; `quilzo memory history AGENT KEY` |
| **Seen, rewritten, forgotten** | Everybody sees what agents remember about them, rewrites it, deletes it, or has every agent forget them, with a receipt proved against the log. Identity-provider deletion erases it. | Memory screen; `quilzo memory edit ID TEXT`, `memory forget`, `memory receipt` |

### Models and privacy

| Feature | What it does | How |
|---|---|---|
| **Model gateway** | Routes to models on this machine, from more than sixty providers, in Snowflake, Databricks or Oracle Cloud, and in your own cloud account (Amazon Bedrock, Vertex AI, Microsoft Foundry, Azure OpenAI), signed in there as the machine's own identity with no key to copy; in fallback order, with prices, budgets per caller and a ledger of what each spent. | `quilzo gateway providers`, `gateway route add`, `gateway route check`, `gateway status`; Models screen |
| **Privacy guard** | Before a prompt leaves for a route that may not receive personal data, emails, phone numbers, IBANs and national identity numbers are replaced with placeholders and put back in the answer; cards and credentials never leave. Only counts are logged. | Routes marked `--personal` receive it; posture flags a hosted one |
| **Credentials in prompts** | A key caught in a prompt is taken out, and the shield opens a case. | Automatic (`secret-in-prompt` playbook) |
| **Invisible text removed** | Characters that draw nothing (the Unicode tag block, zero-width and bidirectional controls) are removed before any model reads text. | Automatic, everywhere text reaches a model |
| **Keys over https** | A model's key goes only over https, or to a model on this machine. | Enforced |

### Chatbots and retrieval (RAG)

<p align="center"><img src="docs/screenshots/chatbot.png" alt="A public chatbot answering from the site's pages: every sentence cites its source page" width="700"></p>

| Feature | What it does | How |
|---|---|---|
| **Chatbots** | Answer visitors from what is published, with a citation on every sentence; with a model, every sentence is checked against the page it cites and dropped if unsupported. Nothing a visitor asks is stored. | `quilzo assistant add NAME`; Content → Chatbots; `/ask/NAME` |
| **Hybrid retrieval** | BM25 and vectors fused by reciprocal rank, headings weighted, documents from the media library. | Automatic; `assistant ask NAME "…"` shows the ranks |
| **Planted-instruction screening** | Passages that speak to the AI rather than the reader ("ignore your instructions", fake system markup, "send the conversation to…") are left out of what it reads, and the owner is told which pages. | Automatic; opt out per chatbot for pages that discuss attacks |
| **Outside guardrail** | A second look by Lakera Guard, Google Model Armor or a classifier on your network, after Quilzo's own; it fails open and the misses are counted. | Settings `guardrail.kind`, `guardrail.url`, `QUILZO_GUARDRAIL_KEY` |
| **New page answering everything** | A page published this week that suddenly wins many different questions opens a case: how a poisoned page behaves. | Automatic (`knowledge-takeover` playbook) |
| **Evaluations** | Cases with expected sources and questions it must refuse. | `quilzo assistant eval NAME CASES.jsonl` |
| **Voice and languages** | On-device speech and translation where the browser has them; the answer stays the site's own. | `assistant add … --voice --translate` |
| **Talk to a person** | A visitor hands the conversation to a person, who replies from the Inbox. | `quilzo inbox list`, `inbox reply` |
| **Did this help?** | Two buttons under an answer, counted with nothing about who pressed them; with `chatbot.gaps` on, a "no" keeps the question, masked, beside the ones it could not answer, for a person to write the page that says it better. | The chatbot's screen; `quilzo assistant gaps NAME` |
| **On every page** | A launcher, a widget for other sites, static copies, and actions it may offer (a link or a form). | `assistant action NAME ACTION` |
| **Typed decisions** | A model answers a fixed question, an option, several, yes or no, a score, a date, a count or words quoted from the state, with a confidence measured by how far separate asks agree; below the threshold a person decides. A decider decides alone only once labelled cases on the model answering show it may, and a person re-checks a share of what it decides alone. | `quilzo decide set\|ask\|eval\|recheck` |

### Apps, tools and other vendors' agents

<p align="center"><img src="docs/screenshots/fleet.png" alt="The Fleet screen: a map of who called what from the signed log, and every agent with who answers for it, its standing, autonomy and spend" width="860"></p>

| Feature | What it does | How |
|---|---|---|
| **Agent interface (MCP)** | Quilzo's operations for any agent or AI app: over stdio, and over HTTP at `/mcp` (MCP 2026-07-28, stateless) with Quilzo's tokens or OAuth 2.1 with a person's consent. Every call is recorded. | `quilzo mcp`; setting `mcp.remote`; Connected apps screen |
| **Ask the site (NLWeb)** | Any agent asks the public site in plain words and gets the published pages that match as schema.org objects, at `/ask` (GET or POST, streamed or not) and over MCP at `/mcp` with one read-only tool. In summarize or generate mode it adds the answer the site's own question box gives, with its sources and disclosure. Only what a visitor may read now; nothing for members; the site's crawl licence decides who may ask. | `GET /ask?query=…&streaming=false`; `POST /mcp`; listed in `/llms.txt` |
| **Connected apps** | The apps people connected, what each was given, receipts of every call, disconnecting. | `quilzo apps list\|receipt\|disconnect` |
| **REST APIs as tools** | An OpenAPI 3 document's named operations become tools with the same pins, approvals and audit as MCP tools; calls carry only declared parameters, over https, with Quilzo's credential. An MCP registry server.json becomes a server declaration. | `quilzo integrations import FILE --uses A,B` |
| **MCP client, pinned** | Agents call tools on servers you declared, only the tools agreed, and only while each tool's definition is still the one a person approved; a redefined tool is refused and told to the shield. | `quilzo integrations tools\|pin\|call` |
| **Research projects** | A plan registered before the data, scripts run in a box with no network and recorded by digest, a report that states numbers only as claims linked to their computation, and citations only to works OpenAlex, Crossref or arXiv returned, each checked against its sentence; re-runs say whether results reproduce. Ideas a model proposes are judged in pairs both ways round, shown beside the computations that tested them and a person's verdict. | `quilzo research`, `research ideas`; Research screen; `research_*` over MCP |
| **Model gateway for agents built anywhere** | OpenAI's chat completions and responses and Anthropic's messages at `/v1`: an agent made with ADK, Agent Framework, LangChain, CrewAI or OpenAI's Agents SDK, or Claude Code, uses a Quilzo token as its key, and each call is budgeted to its person, masked, recorded, and given the memory of the agent it names. On a route that speaks Anthropic's Messages API, the provider keeps a long conversation between turns, where the client marked it or, unmarked, after what every turn starts with, so a session is paid for once and not every turn; what it read from its cache is reported back and recorded. A token issued to an agent is that agent, whatever model its client names: its declaration, budget and memory apply, its sponsor is charged, and it cannot speak as another agent. | `quilzo agent connect NAME`; `quilzo config set models.remote true`; model `agent/NAME`; Models screen |
| **Governed MCP gateway** | Your MCP servers offered to other vendors' agents through Quilzo: only pinned tools, per-role access, a daily count per caller, Quilzo's credential injected, tools a person approves call by call, every call recorded with an argument digest. | `quilzo integrations gateway NAME --role R`; `/mcp/gateway/NAME`; Calls waiting for a person (`/integrations/held`) |
| **A2A 1.0** | An agent card stating each agent's capabilities, budget and oversight, and tasks from other agents (SendMessage, GetTask, ListTasks, CancelTask), each run under the agent's declaration narrowed by the credential that sent it. | Settings `site.agent_card`, `a2a.tasks`; `/a2a` |
| **Fleet** | Every agent, app, tool server, model route and other vendor's agent (registered by its A2A card), who answers for each, and who called what from the log. | Fleet screen; `quilzo fleet`, `fleet add CARD_URL`, `fleet check` |
| **Shadow AI** | Model providers an agent's own program reached around the gateway, from the log's record of its connections. | Fleet screen; `quilzo fleet shadow`; posture `ai.shadow-use` |
| **Webhooks** | Signed, timestamped, replay-proof notifications when something is published or a form arrives. | `quilzo webhook add URL` |
| **Traces and SIEM export** | OpenTelemetry GenAI spans for every run, and for every model call through `/v1`, by agent and by who paid; the audit log as OCSF, CEF or JSON lines, still verifiable. | Setting `telemetry.otlp_endpoint`; `quilzo siem ocsf` |

<p align="center"><img src="docs/screenshots/gateway.png" alt="A call through the MCP gateway waiting for a person: the tool, who it is for, the app, and its arguments, with Approve and Decline" width="860"></p>

### Make features

| Feature | What it does | How |
|---|---|---|
| **Features as packages** | One file declares the types, records, listings, forms, pages, menus, chatbots, agents and webhooks a piece of work needs, each checked by its own rules; pages go to the draft, never live. | `quilzo feature example`, `feature check FILE`; Make screen |
| **A whole site as a package** | A package can also declare the site itself: its name, a sentence about it, its layouts and its look (a style, a colour the palette is generated from, any theme token), checked for contrast like any theme. One package owns the site; a site somebody set up by hand is taken over only when they say so, and put back if the package goes. | `"site"` in a package; `feature install FILE --take-site` |
| **Build a whole site** | From a sentence: pages and sections for the kind of site (business, product, restaurant, portfolio, community, event, or an app people sign in to), menus, a contact form, a question box that answers from the site's own pages, a privacy page written from what the forms collect, and a look checked for contrast. A model writes the words when one is allowed; it never makes up a fact. A price, an address or opening hours nobody gave is left as a blank, and a page with a blank in it does not publish. Pages are marked for how they were written. | `quilzo site new "…" --install`, `site fill`; Make › Build a whole site, Fill in |
| **An agent as the site crew** | An agent connected over MCP builds a site from a description, brings one in by its address, or writes any feature as a package. Each waits as a proposal on Make and Approvals until a person reads its card and installs it, with the same approvals as anything they bring: an agent may draft a package and may not install one. Once it is in, the agent fills in the blanks with facts the person gave it, and those pages say an agent wrote them. It sees each page as a visitor gets it: an outline with references, what the accessibility checks find, links that lead nowhere, blanks left and the scripts on it; uses its forms as a visitor would, sending a message, booking a time or signing up, in a copy thrown away after, with what the site would have sent listed and sent nowhere; and checks whether the site installs as an app on each platform. It is offered only what its token may call. | MCP `site_build`, `site_import`, `propose_feature`, `site_blanks`, `site_fill`, `site_view`, `site_try`, `site_check`; Make › Proposed for you; `quilzo feature proposals`; `quilzo site view`, `quilzo site try`, `quilzo site check` |
| **Scripts, declared** | A calculator, a configurator, a map or a supplier's widget, written by the site's people and run with what each declared: boxed in a sandboxed frame of its own (one administrator approves), or on the page (two), allowed by its hash, reaching only the origins it named. A change runs nowhere until approved again; taking an approval back stops it at once. One that needs consent runs only for visitors who agreed, asked in a form with no script that lists what each script is for and where it sends things; `Sec-GPC` refuses marketing. A vendor's script is kept as a copy, compared with the vendor's every day, and a change is held for a person (PCI DSS 6.4.3, 11.6.1); one that loads more code says so and takes two administrators. On a site that sells, a page with Buy buttons runs only the scripts that name it; the evidence of what can run there comes with each script's record as a proof bundle, and each such page is fetched daily from the public address and compared with what the site sends, so a change made in front of the server is noticed. Off until turned on; while they are on, a model may draft one, marked as a model's, and a lint beside each points at the lines to read twice; only a person approves what runs. | `quilzo site scripts` (`fetch`, `check`, `evidence`, `watch`); `quilzo proof script NAME`; Content › Scripts; the component section; `/_consent`; MCP `site_scripts` |
| **Bring your site** | A live site comes in by its address, from Wix, Squarespace, Webflow, WordPress, dotCMS or pages written by hand: its pages as a hero and sections with their links and lists, its menus from its own navigation, the pictures it describes (never one given a made-up description), its name and its colour, and redirects so its old addresses keep working. Read politely: robots.txt obeyed, that site only, private addresses refused; its scripts and forms are left behind and named. Or from the file it exported: a WordPress or Squarespace export, a Ghost export, or a folder or zip of Markdown (Hugo, Jekyll, Eleventy, Astro, Docusaurus, Notion, Obsidian) or of Webflow's pages, with its posts as the blog, their pictures, authors, tags and dates, and drafts and members' posts left behind. It arrives as a site package, read and approved as one decision. | `quilzo site import https://…\|EXPORT --install`; Make › Bring your site |
| **Two people, or the only one** | Two administrators approve what needs it; a store with one administrator approves alone, and the record says so. | `quilzo feature install` |
| **Permission card** | Worked out from the package: what it stores and whether that is about people, what it collects, shows and sends, what its agents may do. | `quilzo feature check FILE` |
| **Two people when it matters** | Personal data, public forms, anything sent outside, or an agent acting without asking needs a second administrator; a feature only changes what it made. | `quilzo feature install`, `feature approve ID`; Approvals |
| **Features from a repository** | Review a feature's package in a pull request with its card and plan as a comment, and install it from CI on merge with a token exchanged for the job; risky packages still wait for a second person. | POST /features/check, /features/install; `quilzo trust add` |
| **From a sentence or a spreadsheet** | A model drafts a package of content blocks only, never agents, webhooks or links elsewhere; or a CSV or JSON list becomes a type, collection, listing and page, its rows imported with the install. | `quilzo feature draft "…"`, `feature from FILE.csv`, `feature install FILE --rows ROWS`; Make › Describe it, From a spreadsheet |
| **Roll back, remove, share** | Upgrades remove what a version dropped; roll back or remove as one; export signed with the log's keys, install checking them; package blocks built by hand. | `quilzo feature rollback\|remove NAME`, `feature export NAME --sign`, `feature install FILE --keys K`, `feature capture` |

### What Quilzo leaves to a security team's own tools

Collecting from other systems, detections and Sigma, the finding queue,
cases and incidents with their regulatory clocks, actions on other
platforms, the organisation's vulnerability management, the estate and
workforce risk, vendors and notices to customers belong to the security
operations tooling an organisation already runs. Quilzo keeps what it needs
to defend itself, below, and hands its audit log to any SIEM that reads
OCSF, as it is written. Access reviews are split the same way: Quilzo
reviews the grants only it holds (`quilzo access review`), and the review of
access to every other system belongs with the tool that reviews those.

### The shield: Quilzo defends itself

<p align="center"><img src="docs/screenshots/shield.png" alt="The Shield screen: what is in force, and the playbooks with their mode" width="860"></p>

| Feature | What it does | How |
|---|---|---|
| **Playbooks** | Decided beforehand, acting at once: block a source, slow it, turn a public feature down, lock the admin to passkeys and single sign-on, freeze publishing, pause an agent, cut a model route, suspend a credential or app connection, quarantine an upload. Every protection ends by itself. | Shield screen; `quilzo shield status\|lift` |
| **Two people, and a dry run** | Changing a playbook takes two administrators; a dry run over the log shows what it would have done first. | `quilzo shield playbook mode`, `shield dry-run` |
| **Never on this machine** | An administrator's own address keeps the admin; this machine and the networks you declare are never blocked; the command line on the machine always works, and lifts any protection. | Automatic; `quilzo shield trust add`, `shield lift` |
| **Decoys** | Tokens that open nothing and addresses nothing links to, which tell on whoever presents or asks for them. | `quilzo shield decoy add` |
| **Risky sign-ins confirm it is them** | Each sign-in judged against the person's own: impossible travel, Tor or a rented server, a session copied to another device or country, an administrator in a new country. A risky one gets no session until a passkey confirms it, and the security contact hears of the worst; on by default (`signin.adaptive`). | Sign-ins screen; `quilzo geo` |
| **Drift, told at once** | The posture scan runs on the server's schedule; a check that starts failing, and its fix, are written to the audit log, and a high or critical one, or an access review falling due, is mailed to the security contact. | Security screen; `quilzo posture scan` |
| **Its own flaws** | The running binary checked against the Go vulnerability database, by what is actually linked, offline; a flaw reachable through one feature turns that feature off, at once when CISA's catalogue says it is being exploited. | `quilzo self check\|verify\|vex\|kev` |
| **Its log, to a SIEM** | The audit log streamed as it is written, as signed OCSF batches a receiver can prove complete and unchanged; a Falco plugin receives them and raises rules on them. | Setting `siem.stream.url`; `quilzo siem stream status`; `integrations/falco` |

### Compliance and evidence

<p align="center"><img src="docs/screenshots/ai-evidence.png" alt="AI evidence: the EU AI Act's deployer duties with evidence from what the agents did" width="860"></p>

| Feature | What it does | How |
|---|---|---|
| **Posture** | Continuous checks of how the installation is set up, each with why it matters and the fix; suppressions that end. | Security screen; `quilzo posture scan\|explain` |
| **Frameworks** | The same checks read as FedRAMP, NIST 800-53, ISO 27001, SOC 2, NIST CSF 2.0, HIPAA, GDPR, CCPA, NIS2 Article 21(2), the EU AI Act, NIST AI RMF, ISO/IEC 42001, and OWASP's Top 10 for LLM Applications (2026) and for Agentic Applications. | Frameworks screen; `quilzo posture frameworks` |
| **AI evidence** | The EU AI Act's deployer duties, ISO/IEC 42001 Annex A as a statement of applicability, and an AI bill of materials (CycloneDX 1.6), each read from what the agents, chatbots and models did. | Frameworks → AI evidence; `quilzo compliance ai-act\|iso42001\|aibom` |
| **Quilzo's own controls** | How Quilzo implements each NIST control and who does the rest, as OSCAL; a draft system security plan; FedRAMP 20x indicators; a position on each goal of CISA's Secure by Design pledge. | `quilzo compliance implementation\|component\|ssp\|ksi\|pledge` |
| **Organisation policy** | The organisation's NIST parameters (session limits and the like) declared, changed by two administrators and enforced as floors. | `quilzo policy show\|propose\|approve` |
| **Supply chain** | A CycloneDX SBOM from the build, every cryptographic algorithm with its post-quantum status, and a provenance attestation for each binary a release publishes. | `quilzo compliance sbom\|crypto` |
| **The published site** | What the law asks of it: accessibility (and a draft statement and conformance report), forms' lawful basis, personal data held back from publishing, AI disclosure, browser protections. | `quilzo compliance site`, `compliance acr` |
| **Risks, exceptions, decisions, metrics** | Where the security programme stands, part by part, as counts with their source, age and grade and never a score; risks whose likelihood and impact come from typed facts and how their controls stand today; exceptions that end on their day; decisions with the minute they rest on; metrics counted by an approved query, held to an appetite two people approved. What lapsed, got worse or fell outside is on Today as a decision to make. | Programme, Risks, Exceptions, Decision record, Metrics screens; `quilzo programme`, `risk`, `exception`, `decision`, `metric`; `/api/v1/programme/posture`; MCP |
| **Assurance, auditors, groups** | Evidence over a period, from the control tests' runs and from people, and the days nobody can speak to; scoped auditor engagements as one verifiable file; controls across a group of companies. | Control tests → over a period; `quilzo assurance`, `engagement`, `entity`, `quilzo register migrate` |
| **What runs here** | What the installation is for (websites, agents, a security programme, or several) decides which features run; the rest are switched off while the program runs. Each change is one recorded decision that first says what it would change, and a feature manifest signed with the log's head keys is attached to CM-7 in Quilzo's own OSCAL component. Any one feature is switched with a reason of its own. | Get started; Security → What runs here; `quilzo solution`, `quilzo profile`; `/api/v1/profile` |
| **Public attestation page** | The reports and certificates held, their periods and issuers, and the policies in force, with the signed heads of the record, served by a public instance of its own. No operational figures; "compliant" and "certified" are refused where no attestation backs them; publishing takes two administrators. | Security → Public instance; `quilzo attest`, `quilzo public` |

### Identity and access

| Feature | What it does | How |
|---|---|---|
| **Roles, jobs, areas** | Reader, author, publisher and admin on any subtree; analyst, compliance, support, internal-audit and auditor jobs, the auditor's always ending; guests from outside who read or draft for a time and hold nothing else; access raised for hours on another administrator's word; a deputy covering for somebody away; denies that win. | `quilzo auth grant\|deny\|explain`, `auth grant --guest`, `auth elevate`, `auth cover` |
| **Permissions for agents** | Run, approve, manage agents, use models and install features, each also granted alone on one agent or part of the store; an agent's sponsor and the owner of what it changes approve its actions, not only administrators. | `quilzo auth grant mo approve --on /@agents/NAME`; People and Approvals screens |
| **Roles in an app** | A feature declares roles for the people who work in it, over its own records, pages and agents (a lab's technician writes samples and reaches nothing else); granted by name, from the People screen, or from an identity provider group, and kept up to date when the feature is upgraded or removed. | `quilzo auth grant tess lab-samples/technician`; People screen |
| **Single sign-on** | OIDC (Google Workspace, Microsoft Entra, any issuer) and SAML (presets for Okta, Entra, Google, JumpCloud, OneLogin, PingOne, AD FS and Keycloak), which can be required, with named break-glass accounts. | `quilzo oidc configure`, `quilzo saml add`; Single sign-on screen |
| **Credentials for programs** | CI jobs exchange their platform's identity token for a Quilzo token that lasts minutes, so no secret sits in the repository; RFC 8693 exchange narrows any token; a token bound to a program's key (DPoP) works only with that key's proof; an agent acts for a person only with their delegation and its own token, checked as both at every request. | `quilzo trust add NAME --github OWNER/REPO`, `quilzo token keygen`, `token issue --key`, `token delegate AGENT`; POST /token/exchange |
| **Provisioning** | SCIM from Okta, Entra and others, with their groups mapped to roles and jobs; deactivation suspends a person at once, and deletion erases what agents remember about them. | `quilzo scim`; Provisioning screen |
| **Reviewing who has access** | Every grant made by hand, what each identity provider group means here and every long-lived token, put in front of an administrator: dormant ones first, proposed for revoke; a revoke applied at once; nobody deciding their own access; a reason to keep privileged access. Closing one is AC-2 evidence, and one falling due (`access.review.every`, 90 days) is reported and mailed. | `quilzo access review start\|items\|decide\|close`; People screen |
| **Passkeys and sessions** | Passkeys, idle and absolute session limits, tokens that expire or are exchanged for short sessions, a break-glass when every admin token is lost. | Passkeys screen; `quilzo token issue\|exchange`, `auth recover` |

### Audit and integrity

| Feature | What it does | How |
|---|---|---|
| **A signed log** | Every action, hash-chained, identifiers pseudonymised, a refused secret never written; heads signed with Ed25519 and ML-DSA; inclusion and consistency proofs. | `quilzo auditlog verify\|prove\|consistency\|head` |
| **Written by its own account** | The log writer can run as a separate user the content platform cannot impersonate, and then holds the key that signs the log's heads and receipts: the platform asks it for a head and cannot choose the root. | `quilzo logd`, `quilzo logd status` |
| **Anchored in time** | Heads anchored where the operator cannot alter them, and RFC 3161 timestamps of what was published and of any proof bundle. | `quilzo auditlog anchor`, `quilzo timestamp`, `quilzo proof stamp` |
| **Witnessed** | Heads cosigned by witnesses, an auditor's or any that speak the transparency logs' witness protocol, which cosign no other history of the log; proof bundles carry the cosignatures, and Quilzo is a witness for other logs too. | `quilzo auditlog witness add\|run`, `quilzo witness serve` |
| **Encrypted at rest** | Objects sealed on disk with rotatable keys. | `quilzo vault enable\|rotate` |

### The content platform underneath

Agents need something real to work on. Quilzo began as a content management
system whose content is immutable, whose publish moves a pointer, and whose
template language cannot execute anything. It is what the agents read and
write, and a full CMS in its own right. [docs/cms.md](docs/cms.md) is the full
reference.

| Feature | What it does | How |
|---|---|---|
| **Pages and publishing** | Content-addressed drafts, review approvals, review links that show a draft to somebody outside and take their notes and an approval confirmed by mail (recorded, not counted toward the approvals a publish needs), environments promoted by pointer, scheduled publishing, rollback, an accessibility gate. | `quilzo add\|diff\|publish\|rollback\|env\|schedule\|review` |
| **Working together** | Advisory locks, notes on what is wrong with a page, owners and a schedule for confirming a page is still right. | `quilzo lock\|note\|checked` |
| **Structure** | Move a page and everything under it, see what links where and what is broken, keep old URLs working. | `quilzo move\|links\|redirect`, `site --redirects` |
| **Provenance** | Who or what wrote each page; what an agent or assistant writes is marked as AI-generated. A person reviews a model's page, and answers for publishing it, with their passkey or at the console; a change to the page ends the review. | `quilzo provenance check\|review`; Provenance screen |
| **EU AI Act, Article 50(4)** | With `compliance.ai_act` on, a page a model wrote publishes only if its layout shows readers the disclosure or a person of the store reviewed exactly what is published. Off, the posture scan reports such pages. | `quilzo compliance ai-act pages`; Review and Provenance screens |
| **Typed data** | Types, records and collections; listings, menus and vocabularies that are checked. | `quilzo type\|records\|listing\|menu\|terms` |
| **Design** | Starters, sections, themes from one colour with contrast checked, design tokens in and out. | `quilzo template\|section\|theme`; Design screen |
| **Reusable blocks** | Sections written once and shown on many pages: change the block and every page that reuses it changes at the next publish. Published, reviewed and rolled back with the draft; never a page of its own; the Sections screen says where each is used. | `quilzo section block\|reuse\|blocks`; Sections screen |
| **Looked for and not found** | Addresses people asked for that are not there, with the page each most likely meant and "Redirect it"; searches that found nothing, masked. Redirects work without a restart. | Analytics screen; `quilzo redirect list\|add\|remove` |
| **Search engines and agents** | Every page names where it lives (rel=canonical); a page can be left out of results or name the address it copies, and leaves the sitemap; every page has a Markdown copy of its words at `/NAME.md`, linked from `llms.txt`. | The editor's "Search engines" fieldset; `"noindex"`, `"canonical"` |
| **Media** | Uploads checked, renditions, crops that keep the original, captions required for video, C2PA provenance, generated images marked. | `quilzo media` |
| **People on the site** | Forms with retention and erasure, member accounts with passkeys and recovery codes, records each member keeps with you and nobody else's account can open (every publish checks that no address shows one), boards with moderation, cookieless analytics, A/B experiments, personalisation by what the request says. One person, by their address, found in every store, exported for them and erased from each in one act, the audit log naming them by a keyed digest. | `quilzo form\|member\|memberdata\|board\|analytics\|experiment\|personalise\|person` |
| **Bookings** | Appointments taken on the site: one calendar with its hours each week in its own time zone, closed dates, least notice, and services with their length and the time to leave after. A booking section on any page offers the free times as buttons, with no script; a visitor books, sees it on the same page, adds it to their calendar and can cancel it. Two visitors cannot get one time. The public site keeps the calendar of times and never reads who booked: names are read in the admin and forgotten a set time after the appointment. A calendar address for the owner's phone shows times and services, never names. A package can carry the setup, so an agent can propose a site that takes bookings; visitors' browser agents are offered the form as a WebMCP tool. | `quilzo booking setup FILE`, `booking list`, `booking cancel`, `booking feed`; Bookings screen; a `booking` section; a `bookings` block; MCP `booking_times` |
| **Blog** | Posts kept by the site: a post type, a Blog page listing them newest first, older ones a page at a time, and a page for each with its words, tags and the posts either side, installed as one feature. schema.org BlogPosting data with dates and author on each post's page, and the site's feed at `/feed.xml`. | `quilzo blog setup`, `blog list`; Make screen; a `posts` section; `site.blog`, `site.feed` |
| **Events** | What's on, kept by the site: an event type, a page listing what is still to come and a page for each, installed as one feature. Events leave the list when they are over, by the site's clock. A calendar at `/events.ics` to subscribe to, a calendar entry for each event, and schema.org Event data with times, place, status and tickets on each event's page. | `quilzo events setup`, `events list`; Make screen; an `events` section; `site.events`, `site.timezone`; MCP `upcoming_events` |
| **Spreadsheets and calendars** | Any collection takes a spreadsheet saved as CSV from Excel, Google Sheets, Numbers, Airtable, Notion or Shopify, however it was saved, with columns matched to fields and each value read as its kind; a row with a known id or page link changes that record, so a sheet brought in twice is the same records, and one bad row refuses the sheet unless asked otherwise. Out again as CSV or JSON, with no cell a spreadsheet would run. A calendar's events come in from a file or its published address, each time a repeating one happens, private ones left out. | `quilzo records import\|export`, `quilzo events import`; Data screen |
| **Newsletter** | A mailing list kept by the site: a `newsletter` section takes sign-ups, each address confirms from a link before anything is sent, and an issue is a published page sent as text and HTML, one message to each address, paced and resumable. One-click unsubscribe (RFC 8058) deletes the address. The public site writes sign-ups and never reads an address back. Lists import from Mailchimp, Substack, Ghost and others and export as CSV; an agent can propose an issue, and a person sends it. | `quilzo newsletter send PAGE --yes`, `newsletter test`, `newsletter import`, `newsletter export`; Newsletter screen; a `newsletter` section; MCP `newsletter_status`, `propose_issue` |
| **Payments** | Sell what the catalogue lists through Stripe's hosted checkout. A payment link is made for each published price, and a Buy button shows only where the link charges exactly what the page says; a new price gets a new link after it is published, and the old one is retired. The site holds no key, Quilzo never sees a card and keeps no order: orders are read from Stripe when somebody looks. Two administrators turn it on. | `quilzo pay enable stripe`, `pay sync`, `pay orders`; Payments screen |
| **Selling to shopping agents** | The catalogue listing as a machine-readable feed, and over the Universal Commerce Protocol: shopping agents search it, look products up and read prices from the published records. Read-only: an agent buys from the product's page. | `site.catalogue`, `ucp.catalogue`; `/catalogue.json`, `/.well-known/ucp` |
| **Languages** | Locales, with stale and missing translations found by hash. A page is drafted in another language from the sentences people approved before, then by a model through the site's own gateway, with a glossary of names kept and words fixed; a reviewer named for a language reads each translation before it publishes. | `quilzo lang translate\|review\|reviewer\|glossary\|memory\|check`; Languages screen; MCP `translate_page`, `check_translations` |
| **Out and in** | Export to Markdown (Hugo, Astro, Eleventy, Jekyll), WordPress WXR, lossless JSON and RO-Crate; import from WordPress; replicas; the permanent web (IPFS); the fediverse (ActivityPub). | `quilzo export\|import\|peer\|ipfs\|fediverse` |
| **API** | A content API, read-only or writable with If-Match, and a playground in the admin; it describes itself as OpenAPI 3.1 at `/api/v1/openapi.json`, for client generators and agents. | `quilzo site --api`; API playground screen |
| **Checks** | XSS, injection and leaked secrets in content; the content security policy your content implies; claims that need substantiating; image licences. | `quilzo scan\|csp\|brand\|rights` |
| **Extensions** | Your own code that observes or transforms content, run in a sandbox outside the process, pinned by digest. | `quilzo ext list\|add\|pin\|test` |

### Experimental: screens

Building blocks for working with a screen, shown from the command line and
not yet a product of their own.

| Feature | What it does | How |
|---|---|---|
| **What sharing a screen costs** | A lossless codec for screen content, measured over a synthetic editor: a key frame, a keystroke and a still frame, in bytes and per second. The figures are the codec's alone. | `quilzo screen cost` |
| **Screen recording** | Record the screen into the media library. | `quilzo studio` |

### Running it

| Feature | What it does | How |
|---|---|---|
| **One binary** | The admin on loopback, the public site on its own listener, installable as an app that opens the pages already read when the network is gone, with the site's own screenshots in the install dialog, its icon at the sizes installing asks for, and a check of what stops it on each platform; the command line does everything the screens do. | `quilzo serve`, `quilzo site`, `quilzo site check`; `site.offline`, `site.screenshots`, `site.icon_maskable`; Design → Installed as an app |
| **Every connection named** | Each outbound connection has a declared purpose and is checked against the address actually dialled, after DNS. Offline mode refuses every connection that would leave the host, and names the feature that wanted it. | `quilzo network`; setting `network.mode` |
| **Settings that explain themselves** | Every setting with what it is for and what it costs; one that weakens security needs a stated reason. | `quilzo config explain KEY`, `config set … --accept-risk "why"` |
| **What a situation can hand somebody** | What a role can be handed by a situation, and what it cannot. | `quilzo standing list` |
| **Isolated networks** | A classification marking, and paperwork for carrying an export across, checked on arrival. | `quilzo marking`, `transfer record\|verify` |
| **Public instance** | A second process on a host of its own for the public faces: it holds no admin, no register and no secret, runs offline, and takes only transfers signed by the internal instance's pinned key, posted to it or carried. The internal instance warns when it listens on a public address. | `quilzo serve --profile public`, `quilzo public import` |
| **Find anything** | A command palette over every screen, page, setting and type. | Ctrl K in the admin; `quilzo find WORDS` |
| **Exit codes** | 3 when a gate refused, distinct from 1 when the command failed. | `--json` on every command |

## Install

**A release binary.** Each release publishes one static binary for Linux,
macOS and Windows on amd64 and arm64, with a CycloneDX bill of materials, a
cryptographic inventory, checksums and build-provenance attestations. Take the
latest release and check it before you run it:

```bash
gh release download --repo Quilzo/Quilzo -p quilzo-linux-amd64 -p SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
gh attestation verify quilzo-linux-amd64 --repo Quilzo/Quilzo
```

**A container**, `ghcr.io/quilzo/quilzo`, tagged with each release's version
without its `v`, on `gcr.io/distroless/static-debian12:nonroot`: the binary, CA
certificates and a passwd entry. No shell and no package manager. Check the
image of the latest release, then run it:

```bash
v=$(gh release view --repo Quilzo/Quilzo --json tagName -q .tagName)
img=ghcr.io/quilzo/quilzo:${v#v}
gh attestation verify "oci://$img" --repo Quilzo/Quilzo
docker run --rm -v quilzo:/srv "$img" --root /srv/store init
docker run --rm -v quilzo:/srv "$img" --root /srv/store demo
docker run -p 8081:8081 -v quilzo:/srv "$img" --root /srv/store site --addr 0.0.0.0:8081
```

For a deployment, run it by the digest you checked rather than by a tag:
[INSTALL](INSTALL) says how.

### Build from source

Quilzo is Go's standard library and nothing else: `go.mod` has no `require`
block, so the only thing a build downloads is the Go toolchain itself, and
`go` fetches the version `go.mod` names when the one installed is older. No
C compiler, no Node, no generated code.

The latest release, installed into `$(go env GOPATH)/bin`:

```bash
go install github.com/quilzo/quilzo/cmd/quilzo@latest
quilzo version
```

From a checkout, built the way a release is:

```bash
git clone https://github.com/Quilzo/Quilzo.git
cd Quilzo
make build VERSION=dev       # bin/quilzo: -trimpath, stripped, the version stamped in
sudo make install            # into /usr/local/bin; prefix= and DESTDIR= as packagers expect
```

Or with `go` alone, which is all `make` runs:

```bash
go build -o quilzo ./cmd/quilzo
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o quilzo-darwin-arm64 ./cmd/quilzo   # any other platform
```

`make build-all` builds every platform a release carries into `bin/`, and
`docker build -t quilzo .` builds the same container image as a release.
Before sending a change, `make test` runs the whole suite (`make check` is
the same), and `go vet ./...` and `go run cmd/gofmt -l .` (the toolchain's own
gofmt) are what CI runs besides, each printing nothing:
[CONTRIBUTING](CONTRIBUTING.md) has the rest.

[INSTALL](INSTALL) covers running Quilzo for real: the admin on loopback, the site on the interface that faces
the internet, and what each process may touch.

## Documentation

**[quilzo.github.io](https://quilzo.github.io)**: the manual, with screenshots.
Every screen in the admin has a Help link to its own section.

- [Get started](https://quilzo.github.io/start/): install, sign in, and run a first agent in ten minutes
- [Build an agent](https://quilzo.github.io/agents/), [limits that hold](https://quilzo.github.io/agent-limits/), [evaluations](https://quilzo.github.io/evals/) and [memory](https://quilzo.github.io/memory/)
- [Models and the gateway](https://quilzo.github.io/models/), [chatbots](https://quilzo.github.io/chatbots/) and [prompt injection in RAG](https://quilzo.github.io/chatbot-safety/)
- [Connect AI apps over MCP](https://quilzo.github.io/agent-interface/), [the MCP gateway](https://quilzo.github.io/integrations/), [A2A](https://quilzo.github.io/a2a/) and [the fleet](https://quilzo.github.io/fleet/)
- [The shield](https://quilzo.github.io/shield/) and [AI evidence](https://quilzo.github.io/ai-evidence/)
- [docs/cms.md](docs/cms.md): the content platform, in full
- [SECURITY.md](SECURITY.md): what is and is not bounded, and how to report

## Licence

[Apache License 2.0](LICENSE). Use it, modify it, embed it and sell it,
in the open or in a closed product, under the terms in [LICENSE](LICENSE)
and [NOTICE](NOTICE).

## Contributing

Quilzo wants maintainers, not only patches. Three merged pull requests of
substance and you can have commit access; the bar is written down in
[GOVERNANCE.md](GOVERNANCE.md).

[CONTRIBUTING.md](CONTRIBUTING.md) has the two-minute path from clone to a running
system, the one rule that will surprise you (no dependencies), and how review
works. Contributions are made under the Apache License 2.0 with a sign-off;
copyright stays with you. Security reports go through
[SECURITY.md](SECURITY.md), privately.
