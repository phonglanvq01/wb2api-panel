English · [简体中文](README.zh.md)

<div align="center">

> **English UI fork (unofficial).** This is a modified fork of [yreidev/workbuddy2api-panel](https://github.com/yreidev/workbuddy2api-panel) that adds an English interface. It is based on / contains code from workbuddy2api-panel and is not the original project, an official release, or endorsed by the upstream authors. Licensed under AGPL-3.0-only; see [LICENSE](LICENSE) and [NOTICE](NOTICE).

<img src="https://raw.githubusercontent.com/DGZSbot/ai-icon/refs/heads/main/WorkBuddy.png" alt="WorkBuddy2API" width="112">

# WorkBuddy2API Panel

**English UI fork:** switch between English and Chinese with the language button in the panel header (English is selected automatically unless the browser language is Chinese).

**Install without Docker (user-level systemd, no sudo):** `curl -fsSL https://raw.githubusercontent.com/phonglanvq01/workbuddy2api-panel/main/scripts/install-linux.sh | bash` — installs to `~/.local/share/workbuddy2api` and writes `~/.config/systemd/user/workbuddy2api.service`. See [docs/deployment.md](docs/deployment.md).

**Turn your Tencent WorkBuddy accounts into an OpenAI-compatible API that Claude Code and Codex can use directly, with outbound requests aligned to the official client item by item**

Claude Code / Codex native entry points · model routing · headers aligned to official desktop 5.13.1 · automatic primary/backup endpoint and HTTPDNS failover · mainland and international realms in one pool · Claude for enterprise accounts · fully automated credit tasks · one-click panel update

[![Build](https://img.shields.io/github/actions/workflow/status/phonglanvq01/workbuddy2api-panel/main-release.yml?branch=main&style=flat-square&label=build)](https://github.com/phonglanvq01/workbuddy2api-panel/actions/workflows/main-release.yml)
[![Release](https://img.shields.io/github/v/release/phonglanvq01/workbuddy2api-panel?style=flat-square&label=release)](https://github.com/phonglanvq01/workbuddy2api-panel/releases/latest)
[![Coverage](https://img.shields.io/badge/coverage-98.8%25-brightgreen?style=flat-square)](docs/deployment.md#build-from-source)
[![Docker image](https://img.shields.io/badge/ghcr.io-latest-2496ED?style=flat-square&logo=docker&logoColor=white)](https://github.com/phonglanvq01/workbuddy2api-panel/pkgs/container/workbuddy2api-panel)
[![Latest build](https://img.shields.io/badge/download-latest%20build-0DBD8B?style=flat-square&logo=github)](https://github.com/phonglanvq01/workbuddy2api-panel/releases/tag/latest)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![OpenAI compatible](https://img.shields.io/badge/API-OpenAI%20compatible-412991?style=flat-square)](docs/api.md)
[![License](https://img.shields.io/badge/License-AGPL--3.0-blue?style=flat-square)](LICENSE)

[Quick start](#quick-start) · [What this fork adds](#what-this-fork-adds) · [Feature highlights](#feature-highlights) · [Client setup](#client-setup) · [Claude Code](#claude-code) · [Codex](#codex) · [Docs](#docs) · [Acknowledgements](#acknowledgements) · [Licence and attribution](#licence-and-attribution)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/hero-dark.webp">
  <img src="docs/images/hero-light.webp" alt="WorkBuddy2API admin panel: account pool">
</picture>

> [!IMPORTANT]
> This project is only meant for managing **your own** accounts. Bulk registration of throwaway accounts, reselling quota, and wrapping or bundling the project with licence-key sales are strictly forbidden. See the [usage statement](#usage-statement) at the end of this file.

WorkBuddy2API is a self-hosted gateway: it turns several WorkBuddy accounts into a single OpenAI-compatible API, picks a usable account automatically, handles rate limits and account switching, and runs your daily check-in and growth tasks for you. Existing SDKs, chat apps and coding tools just need a base URL and a key.

## What this fork adds

There are several repositories named workbuddy2api-panel on GitHub. This repository is a fork of [yreidev/workbuddy2api-panel](https://github.com/yreidev/workbuddy2api-panel) that adds an English user interface; that repository is in turn an independently maintained, independently released enhanced edition of the original [linguo2625469/workbuddy2api-panel](https://github.com/linguo2625469/workbuddy2api-panel). The original project stopped maintenance on 2026-10-21; see the [sync log](docs/upstream.md) for the upstream commit this work tracks. Compared with the original:

| | This repository | Original |
|---|---|---|
| **Claude Code / Codex** | Native Anthropic Messages (`/v1/messages`) and Responses (`/v1/responses`) endpoints: fill in a URL and key and you are done. Model routing rewrites their default model names to upstream models, so clients need no model configuration. Claude Code's built-in WebSearch works as-is, and Codex can search the web through the gateway's MCP server. | Chat only through `/v1/chat/completions`; web search only through `/v1/search/messages` for clients such as DSH |
| **Outbound requests** | User agent, headers, session id, trace headers and TLS are aligned to the official desktop installers (mainland 5.13.1, international 5.12.5). Added platforms use their own official runtime handshake samples. Every item and every remaining gap is recorded in the [official client comparison](docs/official-client.md). | UA stuck at WorkBuddy 5.5.4, still sending Origin, Referer and other headers the official client no longer sends |
| **Network failover** | Falls back to a backup endpoint when the primary errors; switches to HTTPDNS candidate IPs on DNS failure or gateway errors; per-endpoint circuit breaking with official rules | Single endpoint, no failover |
| **Conversation privacy** | Tells upstream by default not to use your conversations for model training (`X-Private-Data`); configurable in the panel | Not sent |
| **Enterprise accounts** | Pulls the model catalogue per account through the official enterprise directory API; enterprise-only models such as Claude are dispatched only to accounts that have them | All enterprise accounts probe one legacy endpoint |
| **Per-account proxies** | Each account uses its own proxy to spread egress IPs: proxy pools, bulk import, least-bound assignment with a cap; automatic reachability checks, egress IP lookup, expiry reminders; a broken proxy only pauses the accounts bound to it and rebinds them later; risk-control waves are counted per egress | All accounts share one egress IP |
| **Mainland + international** | Can merge both realms into one load-balanced pool, or prefer mainland and fall back to international only when no mainland account is available (`pool.cross_realm`); prefixes can also pin a realm | Separated by prefix; there is a cross-realm fallback that is off by default |
| **Session cache** | When a client sends no session id, the gateway assigns one UUID v7 per conversation (official shape) from the first turn, persists it across restarts and sends it to both realms; on account switch it first returns to accounts that served this conversation | Uses a gateway-computed session key, not the official shape; when even that is missing it generates a random one per request |
| **Growth centre** | Follows the official desktop flow, exchanging a login code for a web cookie before calling the web API; task event fields verified against 5.8.3 | No web login state |
| **Client keys** | Create separate keys for other people: expiry, daily and total caps, model allow-list, and account-group restrictions; usage and request logs are tracked per key | One shared `api_key` only |
| **Admin panel** | Rewritten in React + HeroUI, with mobile layout, light/dark themes, credential export and bulk export, multi-select bulk actions, and an English / Chinese switch | Plain JavaScript panel |
| **Upgrades** | The panel announces new versions, updates with one click, and automatically rolls back a build that will not run | No one-click update |
| **Engineering quality** | 233 test files, the full suite runs offline, 98.8% coverage; CI runs gofmt, go vet, golangci-lint and commit-rule checks, and all commits are signed | 97 test files |

## Feature highlights

- 🛡️ **Requests aligned to the official client**
  - Outbound requests follow the official desktop installers item by item; the evidence and the remaining gaps are in the [official client comparison](docs/official-client.md), which you can re-check after an upstream release.
  - Automatic failover to a backup endpoint on primary errors; HTTPDNS candidate IPs on DNS failure or gateway errors, with official switching rules.
  - Upstream is told by default not to use your conversations for model training.

- 🔌 **OpenAI, Claude Code and Codex all connect directly**
  - `/v1/chat/completions` and `/v1/models` with streaming, non-streaming, tool calls, image input and reasoning levels.
  - Claude Code uses `/v1/messages`, Codex uses `/v1/responses`, and both share the same account selection, switching and logging as ordinary chat.
  - Web search goes through the official search API: Claude Code's built-in WebSearch needs no setup, and Codex can mount the gateway's `/mcp` as an MCP server.
  - Model routing: when a client sends a model name the upstream does not have (such as Claude Code's default model), the gateway rewrites it according to rules configured in the panel.
- 🔄 **A pool of accounts that swaps out broken ones**
  - Weighted selection by measured cost, remaining credits and idle time.
  - Rate limits, insufficient balance and expired logins are handled separately, with automatic retry on another account.
  - One-click liveness test per account; rate-limited or circuit-broken accounts are retested every 30 minutes and recover early when they pass.
  - Conversations stick to the same account where possible.
  - Per-account limits on concurrent and per-minute requests; over the limit, requests switch accounts or queue.
  - Account priorities: primary accounts are used first and backups only when primaries are busy; models an account cannot use are blocked automatically, and you can exclude models manually.
- 🌐 **Per-account proxies to spread egress IPs**
  - Accounts are bound to a proxy pool and assigned to the least-bound proxy, then pinned; proxies can be pasted in bulk, with a preview before import.
  - Automatic reachability checks and egress IP lookup, flagging duplicated egress, the server's own IP and dynamic IPs; proxies can carry an expiry date with advance warnings.
  - If a proxy breaks or expires, only the accounts bound to it are paused (accounts are not penalised) and they are rebound to healthy proxies in the same pool later; the gateway never falls back to the server IP.
- 🌏 **Mainland and international in one pool**
  - Prefix a model name with `cn:` or `global:` to pin a realm.
  - Cross-realm load balancing can let both realms share traffic, or prefer the mainland realm with international as a backup only.
  - Enterprise accounts use their own model catalogue, so enterprise models such as Claude are usable too.
- 🎯 **Fully automated credit tasks**
  - Daily check-in, activity reporting, token keep-alive, streak exchange and lucky draws.
  - **17 of the 18** official growth tasks complete with one click, worth about **+1950 credits** on a new account.
  - Credits from check-in, rewards, compensation and travel are recorded one by one and can be queried by time, account and source on the panel's "Credit earnings" page.
- 🖥️ **A practical admin panel**
  - Account state and cooldown countdowns, model limits, usage and credit analytics, task centre, request logs.
  - Separate client keys for other users, with expiry, usage and model limits, restricted to chosen account groups, and usage tracked per key.
  - Edit configuration online with most changes taking effect immediately; light/dark themes and a mobile layout.
- 📦 **Painless deployment**
  - One `docker run`, or download a single executable and run it.
  - The first start generates a configuration and a random key; add accounts by logging in through the browser panel.
  - The panel announces new versions, updates with one click, and rolls back a build that will not run.

<table>
  <tr>
    <td width="50%" align="center"><b>Usage analytics</b><br><img src="docs/images/usage.webp" alt="Usage analytics"></td>
    <td width="50%" align="center"><b>Models and tiers</b><br><img src="docs/images/models.webp" alt="Models and tiers"></td>
  </tr>
  <tr>
    <td width="50%" align="center"><b>Task centre</b><br><img src="docs/images/tasks.webp" alt="Task centre"></td>
    <td width="50%" align="center"><b>Mobile</b><br><img src="docs/images/mobile-accounts.webp" alt="Mobile account pool" height="292"> <img src="docs/images/mobile-usage.webp" alt="Mobile usage" height="292"></td>
  </tr>
</table>

<sub>Screenshots use demo data.</sub>

## Quick start

**1. Start it** (Docker, Linux x64 / ARM64)

```bash
mkdir -p workbuddy2api/auths workbuddy2api/data && cd workbuddy2api

docker run -d --name workbuddy2api --restart unless-stopped \
  --user "$(id -u):$(id -g)" -p 7863:7863 -e TZ=Asia/Shanghai \
  -v "$PWD/auths:/app/auths" -v "$PWD/data:/app/data" \
  ghcr.io/phonglanvq01/workbuddy2api-panel:latest
```

The first start creates `data/config.json` with a random `api_key`. Inspect it with `grep api_key data/config.json`: the file stores only a SHA-256 hash, while the plaintext value is printed once in the first-start log. If you lose it, set a new one in the panel.

**2. Add accounts:** open `http://localhost:7863/panel/` (opening `http://localhost:7863/` redirects to `/panel/`), enter the key, click "Add account" in the top right and log in with your WorkBuddy account (mainland or international). The account joins the pool immediately, no restart needed.

**3. Connect a client:** set the base URL to `http://localhost:7863/v1` and the API key to the key above. See the next section.

> [!TIP]
> No Docker? On Linux servers use the [one-line install script (systemd)](docs/deployment.md), or download the package for your platform (Windows / Linux / macOS) from the [latest build](https://github.com/phonglanvq01/workbuddy2api-panel/releases/tag/latest) and run `wb2api` after extracting. Docker Compose, building from source, upgrades and backups are covered in [Deployment and operations](docs/deployment.md).

## Client setup

Any client that speaks the OpenAI-compatible API works: Cherry Studio, Chatbox, Open WebUI, SDKs and coding tools — just fill in the base URL and API key. Claude Code and Codex are covered in the two sections below.

```bash
curl http://localhost:7863/v1/chat/completions \
  -H "Authorization: Bearer $API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model": "deepseek-v4-flash", "messages": [{"role": "user", "content": "Hello"}], "stream": true}'
```

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:7863/v1", api_key="sk-...")
resp = client.chat.completions.create(
    model="deepseek-v4-flash",
    messages=[{"role": "user", "content": "Hello"}],
)
print(resp.choices[0].message.content)
```

Available models are listed by `/v1/models` or the panel's "Models and tiers" page. Unprefixed model names go to the mainland realm by default; add a prefix such as `global:gpt-5.5` to use the international realm.

### Claude Code

```bash
export ANTHROPIC_BASE_URL=http://localhost:7863   # no /v1
export ANTHROPIC_AUTH_TOKEN=sk-...                # the gateway api_key
claude
```

You can also put these in `env` in `~/.claude/settings.json` to make them permanent. There are two ways to configure models; pick one:

- **Configure model routing in the panel (recommended):** open "Models and tiers → Model routing" and click "Add Claude Code tiers", then pick an upstream model for opus, sonnet and haiku. Clients need no changes; switching tiers with `/model` switches the routing rule.
- **Set it in the client:** `export ANTHROPIC_MODEL=glm-5.2`, or set `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL` and `ANTHROPIC_DEFAULT_HAIKU_MODEL` separately.

Claude Code's built-in WebSearch tool needs no configuration: the gateway recognises the search requests it sends, bypasses the model and queries the official web search API directly. See the [API reference](docs/api.md).

Upstream models have smaller context windows than Claude models, so set `CLAUDE_CODE_AUTO_COMPACT_WINDOW` to the model's context length (Claude Code accepts no less than 100000) to make it compact conversations earlier. Anthropic does not support "Claude Code with non-Claude models"; please report problems in this repository.

### Codex

Add a provider to `~/.codex/config.toml`:

```toml
model_provider = "wb2api"
# model = "glm-5.2"   # optional when model routing is configured; Codex's default model name is rewritten by the gateway

[model_providers.wb2api]
name = "WorkBuddy2API"
base_url = "http://localhost:7863/v1"
env_key = "WB2API_KEY"   # read the gateway api_key from this environment variable
wire_api = "responses"
```

Then `export WB2API_KEY=sk-...` and run `codex`. `model_provider` can only be set in the user-level config; a project-level `.codex/config.toml` ignores it.

Codex's built-in web search cannot reach the upstream (it is lost in translation). To search the web, add the gateway's `/mcp` as an MCP server in the same file, and the model gains an `mcp__wb2api__web_search` tool:

```toml
[mcp_servers.wb2api]
url = "http://localhost:7863/mcp"
bearer_token_env_var = "WB2API_KEY"   # same variable as env_key above
```

`codex mcp list` shows it once configured.

Translation details for both entry points and model routing rules are in the [API reference](docs/api.md).

### Sharing with other people

Create a client key on the panel's "Keys" page and give that to the other person instead of your `api_key`. Client keys can only call `/v1/*` and `/mcp`, cannot log into the panel, and can have their own expiry, daily and total caps on requests / tokens / credits, allowed models, and account-group restrictions; usage and request logs are tracked per key. The "How to connect" view shows the key and how to fill it in for each client. Once a client key exists, `/v1/*` and `/mcp` require a valid key; see the [API reference](docs/api.md).

## Common configuration

The configuration file is JSON and can be edited directly on the panel's "Config" page.

| Field | Default | Description |
|---|---|---|
| `api_key` | Randomly generated | Admin key (gateway and panel); **empty means no authentication**. Always stored as a SHA-256 hash (`sha256:<hex>`): entering plaintext is hashed automatically on save, and the plaintext is still what you log in with. Create [client keys](#sharing-with-other-people) for other users. |
| `agent_api_key` | Empty (disabled) | Optional separate key for the `/agent/*` management API (stored as plaintext), independent of the admin `api_key`, and it cannot log into the panel. Empty disables `/agent/*` (every request returns 403). See [Agent API](docs/agent-api.md). |
| `pool.max_in_flight` | `3` | Concurrent requests per account |
| `pool.cross_realm` | `off` | How unprefixed model names are split between realms: `off` (mainland only), `merge` (one load-balanced pool), `cn_first` (prefer mainland, fall back to international) |
| `pool.credit_floor` | `0` | Accounts below this balance stop receiving paid models, so a balance cannot be drained |
| `prompt.mode` | `passthrough` | Set to `custom` when upstream content moderation keeps rejecting client system prompts |
| `schedule.*_enabled` | `true` | Switches for scheduled jobs: check-in, keep-alive, growth tasks and so on |

All fields, defaults and environment variables are in [Configuration](docs/configuration.md).

## How it works

```mermaid
flowchart LR
    C["Your clients<br/>SDKs · chat apps · coding tools"] -->|"OpenAI-compatible requests"| GW
    subgraph GW["WorkBuddy2API"]
        direction TB
        P["Account pool<br/>selection · cooldown · circuit breaking · session stickiness"]
        T["Scheduled jobs<br/>check-in · keep-alive · growth tasks"]
        W["Web admin panel"]
    end
    GW --> CN["WorkBuddy mainland"]
    GW --> GL["WorkBuddy international"]
```

## Docs

| Document | Contents |
|---|---|
| [Deployment and operations](docs/deployment.md) | Docker (x64 / ARM64), Compose, one-line Linux install (systemd), binary, building from source; adding accounts, upgrades, backups, graceful shutdown, helper scripts |
| [Configuration](docs/configuration.md) | Every option and default, upstream timeouts, environment variables, hot-reload rules |
| [Gateway and account selection](docs/gateway.md) | Selection strategy, cross-realm load balancing, session stickiness, error handling, prompts and content moderation, tool-call restoration |
| [Per-account proxies and proxy pools](docs/proxy.md) | Proxy pool groups, bulk import, assignment and caps, unreachable and expired proxies, egress IPs, proxies bound to specific accounts, risk-control waves per egress |
| [Scheduled and credit tasks](docs/tasks.md) | Check-in, one-click growth tasks, task centre, streaks, travel, pausing account selection, enterprise accounts |
| [Web admin panel](docs/panel.md) | Views and their functions, time ranges, call sources, update notice and one-click update, panel API, security headers |
| [Agent API](docs/agent-api.md) | `/agent/*` operations API for external agents: endpoint summary, status, account list, pushing accounts in via import, deleting accounts (single/bulk), checks/liveness, per-account proxy binding, proxy pools (create/rebalance/delete). All responses English. |
| [API reference](docs/api.md) | Public endpoints, Claude Code and Codex entry points, model names and routing, health checks, request logs, upstream APIs |
| [Official client comparison](docs/official-client.md) | Evidence for aligning outbound requests to the official desktop app, remaining gaps, how to re-check after an upstream release |
| [Multi-platform upstreams (experimental)](docs/multi-platform.md) | TraeWork / Trae Code / Qoder accounts, authorisation, upstream scope, proxies, usage and migration boundaries |
| [Competitor and multi-platform research](docs/competitor-research.md) | Screening 90 repositories, gateway and platform adapter sources, official auth and quota sources, multi-platform design notes |
| [Security and compliance](docs/security.md) | Credential handling, network exposure, log sensitivity, usage boundaries |
| [FAQ](docs/faq.md) | Permission errors, the 6004 limit, moderation false positives, account recovery and more |
| [Project origin and upstream sync](docs/upstream.md) | Project history, capabilities added over the original project, sync log |
| [Changelog](docs/CHANGELOG.md) | Additions, changes and fixes per release |
| [Releases and versions](docs/releasing.md) | Version numbering, release process, changelog format |
| [Commit rules](docs/commits.md) | Commit message format, types and scopes, CI checks and local hooks |
| [Issue handling](docs/issues.md) | For maintainers: forms, labels, information checks, auto-closing, how to label and close issues |
| [AGENTS.md](AGENTS.md) | Development notes for AI coding tools, and the attribution requirements when copying or adapting this project |

## Feedback

Open an [issue](https://github.com/phonglanvq01/workbuddy2api-panel/issues/new/choose) and choose "Bug report", "Feature request" or "Usage help". A bug report needs the full version number including any pre-release suffix, the deployment method, the platform and account type involved, plus the exact error text and runtime logs (as text, not just screenshots; when the whole panel errors out, click "Copy error information" on the error page). Missing details get a bot reminder and a "needs info" label; issues are closed automatically after 14 days without the requested details and reopen automatically once you reply with them. Redact tokens, cookies, phone numbers, email addresses and IPs before posting.

## Acknowledgements

This project stands on the shoulders of these projects and contributors:

- **[yreidev/workbuddy2api-panel](https://github.com/yreidev/workbuddy2api-panel)**: the direct upstream of this repository (this fork adds an English UI on top of its code). The web admin panel, credit task system, request metrics, Claude Code / Codex entry points and much more come from here.
- **[linguo2625469/workbuddy2api-panel](https://github.com/linguo2625469/workbuddy2api-panel)**: the original enhanced project, unmaintained since 2026-10-21. The web admin panel, credit task system, request metrics and many other capabilities originated here.
- **[Sliverkiss](https://github.com/Sliverkiss)**: author of the original workbuddy2api project, who laid the foundation for the gateway, account pool scheduling, error classification and prompt system (the original repository has been deleted).
- **Related projects**:
  - [EchoPing07/Qoder-2API-Go](https://github.com/EchoPing07/Qoder-2API-Go): origin of the Qoder COSY authentication and codec; see [NOTICE](internal/providers/cosy/NOTICE) for its licence.
  - [autumnsentiment/Trae2api-cn](https://github.com/autumnsentiment/Trae2api-cn) and [Magpie plugins](https://github.com/magpie-community/plugins): public protocol analysis of the TraeWork product channel, text events and platform authorisation flow.
  - [corrinehu](https://github.com/corrinehu)'s dsh-workbuddy-connect: the field test showing enterprise account model catalogues must carry full enterprise identity (issue #123), on which enterprise model support is based (repository deleted).
  - [caigee-cmd/cli2api](https://github.com/caigee-cmd/cli2api): the approach of pulling a model catalogue per account and selecting accounts by catalogue, enterprise chat request headers, the default proxy route, and Trae / Qoder protocol analysis. The COSY codec and signing code are adapted from its qauth with the MIT licence and attribution preserved.
  - [ardeyouxipianyi/workbuddy2api-hub](https://github.com/ardeyouxipianyi/workbuddy2api-hub): sanitising rules for channel fingerprints such as self-introduction sentences, DeepSeek Harness and OhMyOpenCode; the practice of pausing an entire realm when international accounts are hit by risk control 11140 in bulk (issue #629); and recording which accounts served each conversation and returning to them when switching.
  - [ithtelab/workbuddy-manager](https://github.com/ithtelab/workbuddy-manager) and [mmqz/cpa-multi-plugins](https://github.com/mmqz/cpa-multi-plugins): field tests showing channel fingerprints are also blocked in assistant history and user messages; the `proxy_url` field in cpa-multi-plugins credential files, which the credential importer uses to recognise an account's proxy.
  - [sofs2005/w2a](https://github.com/sofs2005/w2a): raw-byte confirmation that the upstream returns the numeric code `11128`.
  - [misakano7545/workbuddy2api-panel](https://github.com/misakano7545/workbuddy2api-panel): its AutoBot.yml list of related projects; its login-alignment commit flagged the authorisation-denied business code and millisecond expiry, which the gateway verified against the official installer and added; its device captures showed `axios/1.16.1` for credits and check-in and `workbuddy-ai` for both UA segments of international background requests, which the gateway verified against the installer and corrected.
  - The WorkBuddy plugin from [magpie-community/plugins](https://github.com/magpie-community/plugins): its headers were compared when aligning to desktop 5.9.3, and its notes pointed out that official conversations go through the OpenAI SDK with `X-Stainless-*` headers, which the gateway verified against the official installer and recorded in the [official client comparison](docs/official-client.md).
- **Other API gateways**:
  - [QuantumNous/new-api](https://github.com/QuantumNous/new-api): a dedicated page for call logs and showing failure reasons directly, plus channel testing (single, all, scheduled tests only of auto-disabled channels, auto-enable when a test passes). Account liveness testing follows this.
  - [router-for-me/Cli-Proxy-API-Management-Center](https://github.com/router-for-me/Cli-Proxy-API-Management-Center): the account card grid layout, and separating service logs from failed requests on the log page.
  - [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api): queueing requests until a slot frees up for at most 30 seconds (`fallback_wait_timeout`), per-account per-minute request caps (`base_rpm`), per-log-type retention that takes effect immediately (`*_retention_days` under `ops.cleanup`), the "Test connection" dialog and automatic recovery after a scheduled test passes (`auto_recover`), and proxy management (proxy table, account binding, proxy expiry, egress IP lookup through a proxy, attributing errors to proxies), which the proxy pool follows; account groups, group-bound API keys and account priorities (`priority`, lower numbers first, chosen only among the highest tier) also follow its approach.
- **Every upstream contributor**:

  <a href="https://github.com/yreidev/workbuddy2api-panel/graphs/contributors"><img src="https://contrib.rocks/image?repo=yreidev/workbuddy2api-panel" alt="Contributors of yreidev/workbuddy2api-panel"></a>

- **Open-source dependencies**:
  - Frontend: [HeroUI](https://github.com/heroui-inc/heroui), [React](https://github.com/facebook/react), [TanStack Query and Router](https://github.com/TanStack), [Recharts](https://github.com/recharts/recharts), [Tailwind CSS](https://github.com/tailwindlabs/tailwindcss), [Gravity UI Icons](https://github.com/gravity-ui/icons), [Vite](https://github.com/vitejs/vite).
  - Backend: [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (the protocol translation layer for the Claude Code and Codex entry points), [go-redis](https://github.com/redis/go-redis), [andybalholm/brotli](https://github.com/andybalholm/brotli), [klauspost/compress](https://github.com/klauspost/compress).
- **Icon**: from [DGZSbot/ai-icon](https://github.com/DGZSbot/ai-icon).

## Usage statement

This project (including the original Sliverkiss/workbuddy2api project and the upstream linguo2625469/workbuddy2api-panel, here and below) exists for exactly one purpose: **to make it easy for individuals to manage their own WorkBuddy accounts**, including automatic check-in, keep-alive, and an OpenAI-compatible entry point for local tools. It is a free, open-source, self-use tool provided "as is".

Recently we have seen the project used for:

- **bulk-registering throwaway accounts or buying up accounts to offer paid APIs, shared pools, top-up services and the like**;
- **re-packaging and bundling it with licence keys for sale**, or distributing it for a fee under names such as "public service" or "cheap relay".

We **oppose these practices in the strongest terms** and state the following:

1. **All commercial or resale activity is unrelated to this project and its authors.** This project does not authorise, support or participate in any public API sales, account pool rental, or paid licence-key distribution; anyone doing so bears all consequences (including but not limited to account bans, terms-of-service violations and legal risk) themselves, with no relation to the author or contributors.
2. **Bulk registration and resale of API quota violate the target platform's terms of service.** Tencent's terms prohibit bulk account registration and commercial resale of APIs. The original repository has been deleted and is no longer public, so we cannot determine the exact reason; the upstream linguo2625469/workbuddy2api-panel also stopped maintenance on 2026-10-21, with illegal resale cited publicly as one reason. This abuse is ruining the environment for every legitimate user; please stop consuming the community's goodwill.
3. **Do not buy any "paid", "licence-key" or "public relay" edition.** This project is and always will be free and open source. Any wrapped, encrypted or for-pay "edition" is someone else's tampered build, unrelated to this project; such distribution cannot be audited and risks a backdoor that exfiltrates your account credentials (`auths/` holds plaintext access and refresh tokens). **What you pay for is not this project; it is the chance to hand your accounts to a stranger.**
4. **An honest note about the licence.** Since v1.4.0 this project is licensed under AGPL-3.0 with an attribution clause (see [Licence and attribution](#licence-and-attribution)); v1.3.0 and earlier remain MIT. The freedom to use, modify and distribute is unchanged — that is the point of open source, and we will not take it back — but anyone who distributes the project or provides a service with it must publish the source and keep the attribution; closed-source wrapping for sale is outside the licence. The licence grants freedom over the code; it does **not** grant the right to promote, sell or bundle-distribute under this project's name, or to require support or endorsement from the authors. The authors provide no support, update commitment or security guarantee for any third-party build.
5. **The authors reserve the right to stop the bleeding.** If abuse continues, the authors may stop maintenance and close or delete the repository at any time without notice.

If your use is managing your own accounts, you are welcome to use it, report issues and send pull requests.

## Disclaimer

This project is an **unofficial** gateway for WorkBuddy. All upstream interfaces are non-public and intended for learning and research only. The vendor may tighten detection and blocking of unofficial clients at any time, which may make this project partially or completely unusable. Users must comply with the target platform's terms of service and local law and accept the risks (including account bans and terms violations). The authors are not liable for any direct or indirect loss arising from the use of this project.

## Licence and attribution

Since v1.4.0 this project is licensed under [AGPL-3.0-only](LICENSE) with an attribution clause under section 7 of the AGPL; the full text of that clause is in [NOTICE](NOTICE). v1.3.0 and earlier remain MIT. Copyright is held jointly by the original author Sliverkiss, the upstream linguo2625469, the authors of this repository and all contributors; MIT notices for code inherited from upstream are preserved in NOTICE.

You may use, modify and distribute it, including commercially. If you copy or adapt this project's code (whole files, parts of files, snippets, or a translation into another language):

- keep LICENSE, NOTICE and the copyright headers at the top of each source file;
- state the origin and link prominently in your README or main documentation, for example:

  ```text
  This project is based on / contains code from workbuddy2api-panel: https://github.com/yreidev/workbuddy2api-panel (AGPL-3.0)
  ```

- if it has a user interface (web panel, desktop app, interactive CLI and so on), state the same origin and link in the "About" window or footer;
- mark modified builds as modified; do not pass them off as the original, an official release, or an author-endorsed version;
- if you distribute it, or let others use a modified version over the network (for example by offering an API), provide those users with the complete source under AGPL-3.0.

If you only referenced implementation ideas, protocol analysis or documentation (such as the [official client alignment notes](docs/official-client.md)) without copying code, the licence does not apply, but please credit it in your acknowledgements with a link. When AI coding tools work on this repository they read [AGENTS.md](AGENTS.md) in the root, which states the same requirements.

This project grants no rights to any upstream (WorkBuddy / Tencent) interface or service.
