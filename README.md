English · [简体中文](README.zh.md)

<div align="center">

> **English UI fork (unofficial).** This is a modified fork of [yreidev/workbuddy2api-panel](https://github.com/yreidev/workbuddy2api-panel) that adds an English interface. It is based on / contains code from workbuddy2api-panel and is not the original project, an official release, or endorsed by the upstream authors. Licensed under AGPL-3.0-only; see [LICENSE](LICENSE) and [NOTICE](NOTICE).

<img src="https://raw.githubusercontent.com/DGZSbot/ai-icon/refs/heads/main/WorkBuddy.png" alt="WorkBuddy2API" width="112">

# WorkBuddy2API Panel

**English UI fork:** switch between English and Chinese with the language button in the panel header (English is selected automatically unless the browser language is Chinese).

**Install without Docker (user-level systemd, no sudo):** `curl -fsSL https://raw.githubusercontent.com/phonglanvq01/wb2api-panel/main/scripts/install-linux.sh | bash` — installs to `~/.local/share/workbuddy2api` and writes `~/.config/systemd/user/workbuddy2api.service`. See [docs/deployment.md](docs/deployment.md).

**A personal self-hosted WorkBuddy / CodeBuddy protocol adaptation gateway and web admin panel, with OpenAI, Anthropic Messages and Responses compatible endpoints**

OpenAI / Claude Code / Codex protocol adaptation · model routing · primary/backup endpoint network failover · mainland / international realm management · proxy pools and client keys · web admin panel · one-click panel update

[![Build](https://img.shields.io/github/actions/workflow/status/phonglanvq01/wb2api-panel/main-release.yml?branch=main&style=flat-square&label=build)](https://github.com/phonglanvq01/wb2api-panel/actions/workflows/main-release.yml)
[![Release](https://img.shields.io/github/v/release/phonglanvq01/wb2api-panel?style=flat-square&label=release)](https://github.com/phonglanvq01/wb2api-panel/releases/latest)
[![Coverage](https://img.shields.io/badge/coverage-98.8%25-brightgreen?style=flat-square)](docs/deployment.md#build-from-source)
[![Latest build](https://img.shields.io/badge/download-latest%20build-0DBD8B?style=flat-square&logo=github)](https://github.com/phonglanvq01/wb2api-panel/releases/tag/latest)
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

WorkBuddy2API is a personal self-hosted gateway: it adapts your own WorkBuddy accounts into OpenAI / Anthropic Messages / Responses compatible endpoints, with account pool scheduling, rate-limit failover and day-to-day state management. Existing SDKs, chat apps and coding tools can connect with a base URL and key.

## What this fork adds

There are several repositories named workbuddy2api-panel on GitHub. This repository is a fork of [yreidev/workbuddy2api-panel](https://github.com/yreidev/workbuddy2api-panel) that adds an English user interface; that repository is in turn an independently maintained, independently released enhanced edition of the original [linguo2625469/workbuddy2api-panel](https://github.com/linguo2625469/workbuddy2api-panel). The original project stopped maintenance on 2026-10-21; see the [sync log](docs/upstream.md) for the upstream commit this work tracks. Compared with the original:

| | This repository | Original |
|---|---|---|
| **Claude Code / Codex** | Native Anthropic Messages (`/v1/messages`) and Responses (`/v1/responses`) endpoints: fill in a URL and key and you are done. Model routing rewrites their default model names to upstream models, so clients need no model configuration. Claude Code's built-in WebSearch works as-is, and Codex can search the web through the gateway's MCP server. | Chat only through `/v1/chat/completions`; web search only through `/v1/search/messages` for clients such as DSH |
| **Outbound protocol** | Adapts desktop protocol headers, session IDs and trace fields; details and boundaries are in the [official client comparison](docs/official-client.md). | Still uses the old 5.5.4 headers |
| **Network failover** | Falls back to a backup endpoint when the primary errors; switches to multiple candidate IPs on DNS failure or gateway errors, with per-endpoint circuit breaking | Single endpoint, no failover |
| **Conversation privacy** | Declares by default that conversations are not used for model optimisation (`X-Private-Data: true`); configurable in the panel | Not sent |
| **Enterprise accounts** | Pulls the enterprise model catalogue per account; models enabled for the enterprise are dispatched only to accounts with permission | All enterprise accounts probe one legacy endpoint |
| **Per-account proxies** | Supports binding accounts to proxy pools and proxy nodes, bulk import, reachability and expiry checks; a broken proxy pauses the corresponding account without falling back to the default egress | All accounts share one egress |
| **Mainland + international** | Supports mainland / international realm selection by prefix, or cross-realm scheduling on demand (`pool.cross_realm`) | Separated by prefix; plus a cross-realm fallback that is off by default |
| **Session cache** | When a client sends no session ID, maintains a stable UUID v7 session identifier per account, isolated per account on switch | Uses only a computed session key or random values |
| **External device token** | Neutral integration entry only: supports `device_token_file` (single file and per-account directory hot read) and a panel-authenticated push API; the gateway itself contains no closed-source components | Only static single-file reads |
| **Optional task centre** | Web login state, scheduled keep-alive, check-in and other maintenance tasks can all be toggled as needed (new accounts do not check in immediately on joining the pool) | No panel task queue or fine-grained switches |
| **Client keys** | Create separate keys for other people: expiry, daily and total caps, model allow-list, and account-group restrictions; usage and request logs are tracked per key | One shared `api_key` only |
| **Admin panel** | Rewritten in React + HeroUI, with mobile layout, light/dark themes, credential export and bulk export, multi-select bulk actions, and an English / Chinese switch | Plain JavaScript panel |
| **Upgrades** | The panel announces new versions, updates with one click, and automatically rolls back a build that will not run | No one-click update |
| **Engineering quality** | 233 test files, the full suite runs offline, 98.8% coverage; CI runs gofmt, go vet, golangci-lint and commit-rule checks, and all commits are signed | 97 test files |

## Feature highlights

- 🛡️ **Protocol adaptation and network failover**
  - Adapts request formats to the client protocol; falls back to a backup endpoint on primary errors and supports multi-candidate IP circuit breaking.
  - Declares by default that conversations are not used for model optimisation (`X-Private-Data: true`); to attach `X-Device-Token`, provide it yourself only through an external file / per-account directory or the authenticated push API; the gateway itself contains no closed-source components.
- 🔌 **OpenAI, Claude Code and Codex all connect directly**
  - `/v1/chat/completions` and `/v1/models` with streaming, non-streaming, tool calls, image input and reasoning levels.
  - Claude Code uses `/v1/messages`, Codex uses `/v1/responses`, and both share the same account selection, switching and logging as ordinary chat.
  - Web search supports the client retrieval chain: Claude Code's built-in WebSearch works as-is, and Codex can mount the gateway's `/mcp` as an MCP server.
  - Model routing: when a client sends a model name the upstream does not have (such as Claude Code's default model), the gateway rewrites it according to rules configured in the panel.
- 🔄 **Account pool scheduling and fault isolation**
  - Weighted selection by measured cost, remaining credits and idle time.
  - Rate limits, insufficient balance and expired logins are handled separately, with automatic retry on another account.
  - One-click liveness test per account; rate-limited or circuit-broken accounts can be retested on a schedule and recover.
  - Conversations stay on the same account where possible, with per-account in-flight concurrency and per-minute rate limits.
  - Accounts can have priorities; unsupported models are blocked automatically or can be excluded manually.
- 🌐 **Per-account proxies and egress management**
  - Supports binding accounts to independent proxy pools and proxy nodes, with bulk import preview and reachability / expiry checks.
  - A broken or expired proxy pauses the corresponding account without falling back to the default egress, keeping the egress path under control.
- 🌏 **Mainland and international unified management**
  - Prefix a model name with `cn:` or `global:` to pick a realm, or enable cross-realm scheduling in the config as needed.
  - Enterprise accounts connect via their own model catalogue; only models granted to the account are dispatched.
- 🗓️ **Optional scheduled maintenance**
  - Scheduled keep-alive, balance refresh and daily check-in can be toggled as needed (new accounts do not check in immediately on joining the pool; every schedule can be turned off in the panel at any time).
  - The panel provides credit ledger and usage analytics views for checking personal account consumption.
- 🖥️ **A practical admin panel**
  - Account state and cooldown countdowns, model limits, usage and credit analytics, task centre, request logs.
  - Separate client keys for other users, with expiry, usage and model limits, restricted to chosen account groups, and usage tracked per key.
  - Edit configuration online with most changes taking effect immediately; light/dark themes and a mobile layout.
- 📦 **Painless deployment**
  - Download a single executable and run it, use the one-line Linux install script, or build the Docker image locally with `docker compose up -d --build`.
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

**1. Start it** (single binary, Linux x64 shown — packages for Windows / Linux / macOS are on the [latest build](https://github.com/phonglanvq01/wb2api-panel/releases/tag/latest))

```bash
curl -fLO https://github.com/phonglanvq01/wb2api-panel/releases/download/latest/wb2api-panel-linux-amd64.tar.gz
tar xzf wb2api-panel-linux-amd64.tar.gz
./wb2api
```

On Linux servers you can also use the one-line install script (user-level systemd, no sudo):

```bash
curl -fsSL https://raw.githubusercontent.com/phonglanvq01/wb2api-panel/main/scripts/install-linux.sh | bash
```

To run in Docker, clone the repository and build the image locally with `docker compose up -d --build`; see [Deployment and operations](docs/deployment.md).

The first start creates `config.json` in the current directory (the install script and Docker use `data/config.json`) with a random `api_key`. Inspect it with `grep api_key config.json`: the file stores only a SHA-256 hash, while the plaintext value is printed once in the first-start log. If you lose it, set a new one in the panel.

**2. Add accounts:** open `http://localhost:7863/panel/` (opening `http://localhost:7863/` redirects to `/panel/`), enter the key, click "Add account" in the top right and log in with your WorkBuddy account (mainland or international). The account joins the pool immediately, no restart needed.

**3. Connect a client:** set the base URL to `http://localhost:7863/v1` and the API key to the key above. See the next section.

> [!TIP]
> Windows / macOS packages, Docker Compose (local build), building from source, upgrades and backups are covered in [Deployment and operations](docs/deployment.md).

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
| [Deployment and operations](docs/deployment.md) | Docker (local build, x64 / ARM64), Compose, one-line Linux install (systemd), binary, building from source; adding accounts, upgrades, backups, graceful shutdown, helper scripts |
| [Configuration](docs/configuration.md) | Every option and default, upstream timeouts, environment variables, hot-reload rules |
| [Gateway and account selection](docs/gateway.md) | Selection strategy, cross-realm load balancing, session stickiness, error handling, prompts and content moderation, tool-call restoration |
| [Per-account proxies and proxy pools](docs/proxy.md) | Proxy pool groups, bulk import, assignment and caps, unreachable and expired proxies, egress IPs, proxies bound to specific accounts, risk-control waves per egress |
| [External device token](docs/device-token.md) | Neutral external integration spec for `X-Device-Token`: panel-authenticated push API, per-account directory hot read, single file and Docker mount pitfalls, resolution priority and troubleshooting |
| [Scheduled and credit tasks](docs/tasks.md) | Check-in, one-click growth tasks, task centre, streaks, travel, pausing account selection, enterprise accounts |
| [Web admin panel](docs/panel.md) | Views and their functions, time ranges, call sources, update notice and one-click update, panel API, security headers; see also [Export to Cockpit](docs/cockpit-export.md) |
| [Agent API](docs/agent-api.md) | `/agent/*` operations API for external agents: endpoint summary, status, WorkBuddy account list, pushing accounts in via import, deleting accounts (single/bulk), checks/liveness, per-account proxy binding, proxy pools (create/rebalance/delete), and full platform account management (QwenWork / Trae / Qoder / Raccoon: list, import, quota, check, liveness, check-in, models, actions, settings, proxy, delete). All responses English. |
| [API reference](docs/api.md) | Public endpoints, Claude Code and Codex entry points, model names and routing, health checks, request logs, upstream APIs |
| [Official client comparison](docs/official-client.md) | Evidence for aligning outbound requests to the official desktop app, remaining gaps, how to re-check after an upstream release |
| [Multi-platform upstreams (experimental)](docs/multi-platform.md) | TraeWork / Trae Code / Qoder / SenseTime Raccoon / QwenWork experimental integration and maintenance boundaries (the main line focuses on WorkBuddy; no new platforms for now, existing platforms are maintained at low priority) |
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

Open an [issue](https://github.com/phonglanvq01/wb2api-panel/issues/new/choose) and choose "Bug report", "Feature request" or "Usage help". A bug report needs the full version number including any pre-release suffix, the deployment method, the platform and account type involved, plus the exact error text and runtime logs (as text, not just screenshots; when the whole panel errors out, click "Copy error information" on the error page). Missing details get a bot reminder and a "needs info" label; issues are closed automatically after 14 days without the requested details and reopen automatically once you reply with them. Redact tokens, cookies, phone numbers, email addresses and IPs before posting.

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

## Disclaimer and rights notice

This project is an **unofficial** personal self-hosted protocol adaptation tool for WorkBuddy, intended only for learning, research and personal account use; it contains and distributes no upstream closed-source components and offers no public hosting or relay service. The upstream platform may change its interface policies at any time; this project does not guarantee long-term availability. Users must comply with the target platform's terms of service and local laws and bear all risks (including account restrictions, bans or terms violations); the authors and contributors are not liable for any direct or indirect loss.

**Rights-holder notice and takedown response**: If a rights holder believes any code, documentation or content in this repository infringes legitimate rights, please submit a description via the repository's [GitHub Issues](https://github.com/phonglanvq01/wb2api-panel/issues), [GitHub Security Advisory](https://github.com/phonglanvq01/wb2api-panel/security/advisories) or the [GitHub DMCA channel](https://docs.github.com/en/site-policy/content-removal-policies/dmca-takedown-policy); once verified, we will remove the corresponding content or take the repository down as soon as possible.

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
