# Changelog

This file records user-facing changes for each release, following the format of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); version numbers follow [Semantic Versioning 2.0.0](https://semver.org/):

- Major version: incompatible changes to configuration, APIs, or deployment that require manual handling when upgrading;
- Minor version: backwards-compatible new features;
- Patch version: backwards-compatible bug fixes.

Entries are grouped under "Added / Changed / Deprecated / Removed / Fixed / Security". The panel's update notice reads this file; see [Releases and version numbers](releasing.md) for release rules.

## [1.17.0-beta.5] - 2026-12-31

Prerelease beta (English UI fork), backwards-compatible with `1.17.0-beta.4`. Fixes platform session stickiness getting pinned to dead or quota-exhausted accounts (QwenWork and other non-WorkBuddy platforms) and syncs upstream to `1a3bc36` (`1.16.3-beta.1`). Includes token-refresh/session-isolation and pool cooldown changes that have only been tested against local mock upstreams (real-account online verification not yet confirmed); `state.json` gains an optional `credits_frac` field (defaults to `0` for old data), and account credentials, API keys and logs are preserved as-is.

### Added

- Synced upstream to `1a3bc36` (`1.16.3-beta.1`): account status exposes `credits_estimated` (real-time credit balance estimated by subtracting local fractional `usage.credit` deductions from the last fetched balance) and model rate-limit rows expose `reset_at`; the panel shows credit balances to two decimals and model rate-limit / model lock rows display the upstream reset time with its remaining countdown.

### Changed

- Synced upstream to `1a3bc36` (`1.16.3-beta.1`): reduces repeated JSON scanning and regex prechecks on long-context chat requests (linear ASCII fingerprint precheck, merged `ensureConsoleSystem` pass, in-place `gjson` `rewriteModel` replacement, and unescaped session string fast paths). Only benchmarked locally so far (multi-environment online performance not confirmed).

### Fixed

- Platform accounts (QwenWork COSY / MaaS, Qoder, Trae, Raccoon) whose upstream session dies with HTTP 401 (e.g. `qwenwork_auth_expired`) no longer pin a conversation to that dead account for 24 hours: when the failure happens before any output or billable session is created, the gateway first forces one credential refresh on that account and retries in place (reusing tokens already refreshed by concurrent requests); if it still fails, it cools the account down for 5 minutes (or applies refresh protection if the refresh endpoint itself rejected the credentials, until re-imported), clears the stale session binding (persisted in the activity ledger so restarts do not restore it) and rotates to another healthy account within the rotation budget. Multi-candidate model routes also fall through on upstream 401 `qwenwork_auth_expired` instead of aborting. Liveness probes and partially streamed responses never rotate or replay.
- Quota exhaustion on platform accounts no longer behaves like a generic 30-second retry failure: account-wide insufficient credits (`balance_insufficient` 402, credit codes `110` / `116`–`119` / `122` / `402`, or insufficient-balance messages) get a dedicated 1-hour account quota cooldown (or `retryAfterSeconds` / `Retry-After`, capped at 24h), unbind the session and rotate to other accounts beyond the default 3-attempt `MaxRotate` limit (up to 32 extra untried accounts per request, each account tried at most once). Per-model quota limits (`qwenwork_quota_limited` or QwenWork international code `48713`) now only cool that specific model on that account (default 30 minutes, or `retryAfterSeconds`) instead of permanently writing the model into `auto_blocked_models` — other models on the same account keep working. Accounts already known to be over quota (cached `exceeded=true` snapshot before `refresh_at`, or within 15 minutes when no reset time is known) or in quota cooldown are skipped during selection with zero upstream requests, and refreshing quota via "check quota" clears the cooldown as soon as quota recovers or the reset time arrives.
- Synced upstream to `1a3bc36` (`1.16.3-beta.1`): model catalog refreshes (scheduled CN/global, enterprise catalogs, `/v1/models` and `/panel/api/models`) encountering `12153` session revocation now disable the offending account immediately and rotate to another healthy account instead of swallowing the error and retrying the revoked `refresh_token` every minute; the same revoked `refresh_token` is permanently blocked from automatic on-demand refresh until re-login issues a new one. Model-level rate limits such as `6004` with an upstream reset time now cool until that reset wall-clock time (no longer truncated by `cooldown.soft_rate_max`, with a 7-day safety ceiling only for extreme values), and `credit_floor` evaluates real-time estimated balances with a 30-second throttled cloud balance refresh when estimated credits drop below the floor.

## [1.17.0-beta.4] - 2026-12-31

Prerelease beta (English UI fork), backwards-compatible with `1.17.0-beta.3`. Adds QwenWork image input, one-click platform quota refresh and fixes for live routing and the models page; no configuration changes are needed after upgrading.

### Added

- QwenWork (`qwenwork:cn` / `qwenwork:global`) accepts OpenAI `image_url` content parts (a `data:image/…` URL or an HTTP(S) URL): the COSY channel keeps them in the `image_url` part and the international MaaS channel forwards them as-is to `/v1/chat/completions` or `/v1/messages`; images inside OpenAI `role: tool` results are forwarded to international MaaS models while COSY models (QwenWork CN and the international qwork models) reject them with 400, and audio, file or other multimodal parts return 400. Trae, Qoder and Raccoon stay text-only. Image inference with a real account has not been verified yet.
- The platform account header gains a "check quota" button that force-refreshes the official quota for every filtered platform account, writes back the snapshot and reports per-account failures; `POST /panel/api/providers/batch` accepts the `quota` action.

### Changed

- `qwenwork.liveness_enabled=false` now stops every QwenWork liveness check: scheduled liveness, cooling probes and manual single / bulk liveness in the panel and the `/agent/*` API are all rejected without any upstream request, while other platforms are unaffected; the config label and docs match.

### Fixed

- Live routing now shows the model and the chosen account for in-flight platform (QwenWork, Trae, Qoder, Raccoon) requests instead of "Unknown model" / "Unknown account": the account is synced as soon as it is picked (and on each retry rotation), multi-candidate model routes show the current hop while running, and requests rejected early (a key not allowed to use the target, or a Claude Code / Codex bridge failure before dispatch) keep their model name in the request log and flow map.
- The Models & tiers page no longer queries the upstream model catalog on entering: the catalog is fetched only when pressing "Fetch models" / "Fetch again" and reused for the rest of the session (other pages' model pickers share the same cache); the liveness dialog hints follow the same state.

## [1.17.0-beta.3] - 2026-12-31

Prerelease beta (English UI fork), backwards-compatible with `1.17.0-beta.2`. Adds full platform account management to the `/agent/*` API; no configuration changes are needed after upgrading.

### Added

- `POST /agent/accounts/import` now accepts platform account records (`target` + `credential`) for QwenWork, Trae, Qoder and Raccoon and routes them to the platform account store (`data/providers.json`); WorkBuddy and platform accounts can be mixed in one batch and successful platform imports are returned in `platform_accounts` with their `account_id`.
- New `/agent/providers/*` endpoints for external agents using the agent key: platform account list (`GET /agent/providers/accounts`), single account, platform-only import, quota refresh (`?force=1`), single and batch check, liveness test, daily check-in, model catalog, partial settings update, account actions (pause / resume / disable / revive / priority / groups / block models / proxy / remove), per-account proxy bind/unbind, single and bulk delete, Raccoon mobile reward claim and the platform usage ledger.
- `GET /agent/status` now includes a `providers` block with platform account counters (`null` when platform account management is disabled).

### Changed

- `docs/agent-api.md` documents the platform account object, every `/agent/providers/*` endpoint and the storage split (`auths/workbuddy-<uid>.json` for WorkBuddy vs `data/providers.json` for platform accounts); the README documentation index was updated to match.

## [1.17.0-beta.2] - 2026-12-30

Prerelease beta (English UI fork), backwards-compatible with `1.17.0-beta.1`. Adds the QwenWork (千问办公) CN and international providers as experimental channels; no configuration changes are needed after upgrading.

### Added

- Experimental providers `qwenwork:cn` (QwenWork CN) and `qwenwork:global` (QwenWork international): device PKCE login, token refresh, COSY-signed model catalog and chat, and quota snapshots, managed in the account pool like the other platforms.
  - International accounts follow the 2.1.0 desktop client: device authorization, OpenAPI client headers, the `state` query on the login link, account context and refresh (carrying the account route's real egress IP — a bound proxy's exit IP is probed on demand through that proxy), a COSY 1.1.75 identity payload with the account's data-sharing policy and organization tags, normalized `Cosy-MachineHostname`, and UMID machine identity (`MachineToken` / `MachineType` / `MachineCode`) generated on Linux through the same official helper as Qoder (environment 0 for CN, 4 for international; imported identities pass through and an unavailable helper keeps the old credential).
  - Enterprise accounts read quota from `/api/v2/quota/usage` with daily/monthly/other/add-on/organization breakdowns and show the enterprise quota reset time; personal accounts keep the account-context quota.
  - Device token polling retries transient 502/503/504 up to three times per poll (honouring `retry-after` and the device-flow state headers) and reads the token and binding fields from the response root first.
- Account import accepts QwenWork device tokens and credential JSON (including the official plugin's camelCase fields and `rt|user|machine` packed refresh tokens); the panel lists QwenWork in "Add account", product/region filters, quota cards and the English/Chinese dictionaries.

### Changed

- Proxy pools can probe a proxy's exit IP on demand (single-flight per proxy with a short failure backoff) and persist the result, so login-state parameters use the actual egress IP even before the periodic health check has run.

## [1.17.0-beta.1] - 2026-12-30

Prerelease beta (English UI fork), backwards-compatible with `1.16.2` and earlier `1.16.2-beta.*`. This release merges upstream `v1.16.2` (`4e88870`) while keeping this fork's English UI, SHA-256 hashed admin `api_key`, separate `agent_api_key` / `/agent/*` API and the WorkBuddy logo.

### Added

- Synced upstream `4e88870` (1.16.2): per-account active sticky session limit and per-account credit floor override, short-window multi-account `12153` stop-loss circuit breaker, `>2 MiB` edge reset read-only probe, mainland anti-risk conservative preset, spread check-ins and task account shuffling, keep-alive per-account long delay, desktop session report / heartbeat / status probe, dual-platform external device token profiles with `device_token_max_age` hard expiry and international/mainland token isolation, `/v1/models` display allowlist and standard `meta` object, and the 1.16.2 fixes; see the `1.16.2` … `1.16.2-beta.13` entries below and the corresponding docs.

### Changed

- English UI covers every string added by the new upstream features: the anti-risk conservative preset dialog, the public list allowlist card on the models page, the session lifecycle card and per-account limit / floor controls in the account drawer, the bulk limit / floor actions, the device profile and token age settings, the new import file picker and export format options, and the spread check-in / keep-alive delay / session heartbeat settings.
- Backend messages added upstream (import batch errors, per-account limits, visible models, session heartbeat and circuit breaker logs) are translated in `web/src/lib/i18n-server.ts` and regenerated into `internal/i18n/en_gen.go`; the composite import messages (`File 1 · Object: ...`) are covered by recursive templates.
- `docs/announcements.json` follows upstream's revision 4 content, translated into English with links to this fork.
- The `dockerImageTag` helper (GHCR image tag) stays removed since this fork does not publish Docker images; `isAheadOfLatest` and `stripBuildMetadata` were adopted from upstream.
- `docs/CHANGELOG.md` keeps upstream's new entries translated into English.

### Fixed

- English UI now translates cache-miss reasons built from string fragments (`Switched account (previous round on …)`, `Switched model (previous was …)`) and other concatenated backend messages (such as `Proxy pool not found: …`): added the missing templates and gave the frontend translator the same colon-prefix fallback the Go side already had.

## [1.16.2-beta.12] - 2026-12-29

Prerelease beta (English UI fork), backwards-compatible with `1.16.2-beta.11`. No configuration changes are needed after upgrading; account credentials, API keys and log data are preserved as-is.

### Changed

- Every remaining backend log line and error message is now translated to English in the English UI: task and runtime logs, announcement fetching, proxy pool and proxy parsing, self-update, the log archive, and the `login` / `signin` / `credit` command-line tools, including the error text nested inside log lines (for example `checkin <uid>(<nick>): ...` and `travel <uid>(<nick>): ...`).
- CI no longer builds or publishes a Docker image to GHCR: the Docker image is built locally from the repository's `Dockerfile` / `docker-compose.yml` (`docker compose up -d --build`). The panel's manual upgrade instructions, the README and the deployment and release docs were updated accordingly.

## [1.16.2-beta.11] - 2026-12-29

Prerelease beta (English UI fork), backwards-compatible with `1.16.2-beta.10`. No configuration changes are needed after upgrading; account credentials, API keys and log data are preserved as-is.

### Changed

- Large account pools (around 1000 accounts) are much less sluggish when background tasks run: pool state is serialized and written to disk outside the pool lock, batch removal writes the state file once, account selection no longer re-sorts and re-scans the whole pool on every pick, the sticky-session fast path checks only the bound account, model-catalog lookups use a cached union, background task scans and queues are concurrency-limited, and the panel's JSON responses are gzip-compressed (the accounts overview shrinks from roughly 840 KB to about 60 KB).
- The panel UI is lighter with big pools: the credit earnings page no longer subscribes to the account list once per table row and paginates both tables, the task centre paginates accounts, and the request log defaults to the last 24 hours instead of all history.
- Usage snapshots are cached until the underlying data changes, so reopening the usage page no longer re-aggregates every bucket each time.
- Runtime logs, task logs and startup messages are translated to English in the English UI: all gateway log templates now have English translations, the log level filter recognises the English keywords, and `DEBUG: ` lines are translated too.
- Background balance refresh and liveness concurrency raised (3→8 and 2→8) and the outbound connection pool keeps more idle connections (20→100), so large-pool tasks no longer queue behind connection setup.

## [1.16.2-beta.10] - 2026-12-27

Prerelease beta (English UI fork), backwards-compatible with `1.16.0-beta.19`. This release merges upstream `v1.16.2-beta.9` (`70508fb`) while keeping this fork's English UI, SHA-256 hashed admin `api_key`, separate `agent_api_key` / `/agent/*` API and the WorkBuddy logo.

### Added

- Synced upstream `70508fb` (1.16.2-beta.9): connection status card for the external device token (`X-Device-Token`) in "Config → Upstream & advanced" with hot-reloadable `upstream.device_token_file` path, and per-account device token match status in the account detail drawer with the new `GET /panel/api/accounts/{uid}/device_token` endpoint; see the `1.16.2-beta.9` entry below.
- Synced upstream `750ead6` (1.16.2-beta.8): re-login directly on an existing account with identity verification, the external device token access document, global announcement pop-ups and announcement centre, external device token panel push API and per-account directory hot read, debug mode, TTFB and tokens/s in request records, liveness model selection for bulk / all tests, on-demand outbound gzip, and the session / 401 / refresh-token isolation and watchdog fixes; see the `1.16.2-beta.8` … `1.16.0-rc.1` entries below and the corresponding docs.

### Changed

- English UI covers every string added by the new upstream features: the announcement pop-ups and announcement centre, the device token status card and account drawer section, the re-login dialog and account actions, the debug mode / receive official announcements / check-in-on-add switches, the liveness model picker, and the TTFB and rate labels.
- Backend messages added upstream (device token, announcements, re-login, liveness) are translated in `web/src/lib/i18n-server.ts` and regenerated into `internal/i18n/en_gen.go`.
- Default announcement source URLs and the device token documentation link point to this fork (`phonglanvq01/wb2api-panel`), and `docs/announcements.json` is translated into English with links to this fork.
- `README.md` and `README.zh.md` follow upstream's neutral wording (external device token row, experimental multi-platform scope, rights-holder notice) while keeping this fork's WorkBuddy logo, English-first README and install-script note.

## [1.16.3-beta.1] - 2026-12-30

Upstream `1.16.3-beta.1` (merged into the fork's `1.17.0-beta.x` line; items below are also listed in the fork's English release notes on next release).

预发布测试版，在 `1.16.2` 的基础上修复后台模型目录遇 `12153` 持续空刷问题，优化 `6004` 模型级限流重置时间与积分保底本地实时估算，并削减长上下文对话热路径的 CPU 开销。本版包含令牌刷新阻断、后台会话隔离、选号冷却与实验性热路径性能改动，均已通过前后端静态检查、竞态与本地假上游全量测试，尚未经真实账号在线与多机器配置回归（未确认），按规范先发预发布版供 `prerelease` 通道验证；向下兼容 `1.16.2`，无配置项变更，`state.json` 仅新增可选字段 `credits_frac`（旧数据缺省为 `0`），原有账号凭证、密钥与日志数据原样保留。Docker 镜像仅推送完整版本标签 `1.16.3-beta.1`（`linux/amd64` 与 `linux/arm64`），固定下载链接与 `latest` 仍指向 `1.16.2`；面板将更新通道切至 `prerelease` 后可检测并一键更新本版本。

### 变更

- **削减长上下文请求热路径的重复 JSON 扫描与正则预检（实验性）**：在对话请求预处理、模型字段改写与会话签名分析中引入线性预检、合并重复对象改写与无转义字符串快路径，降低大上下文请求（约 1 MiB 级正文）发往上游前的 CPU 占用与内存分配（仅在本地合成基准测试验证，多机器线上表现尚未确认，[#50](https://github.com/yreidev/workbuddy2api-panel/issues/50)、[#51](https://github.com/yreidev/workbuddy2api-panel/pull/51)）。
- **面板与状态接口支持本地实时小数积分与模型上游重置时刻展示**：账号状态新增 `credits_estimated`，面板账号积分列、详情与分域积分合计按两位小数展示实时估算余额；模型锁池与账号限流台账透出 `reset_at`，直接显示上游重置钟点与剩余倒计时（[#54](https://github.com/yreidev/workbuddy2api-panel/issues/54)、[#55](https://github.com/yreidev/workbuddy2api-panel/pull/55)）。

### 修复

- **修复模型目录刷新遇 `12153`（`refresh token revoked`）未隔离账号且每分钟空刷的问题**：对收到 401 后按需刷新返回 `12153` 的同一刷新令牌永久阻断后续自动重刷，直到重新登录换发新令牌或主动刷新成功；定时域目录刷新（国内版与国际版）、企业号目录刷新、`/v1/models` 与 `/panel/api/models` 遇 `12153` 时立即按刷新会话失效禁用该账号、触发异步只读会话状态探测并切到其他可用账号补拉，国际版单号 `12153` 或代理线路错误不再污染全域 5 分钟负缓存；非 `12153` 单号失败记短退避以免长期卡死目录更新；定时签到遇 `12153` 同步计入会话失效并跳过同轮后续余额查询（[#53](https://github.com/yreidev/workbuddy2api-panel/issues/53)），详见[网关与选号](gateway.md#错误分类与账号处置)与[定时任务](tasks.md#余额刷新)。
- **修复 `6004` 模型级限流被软冷却上限截断提前放行与积分保底两次刷新间不生效的问题**：带上游重置时间的模型级限流直接对齐上游重置墙钟（不再被 `cooldown.soft_rate_max` 截断，仅对超过 7 天的极端异常时间保留护栏）；本地逐笔累计小数 `usage.credit` 零头并持久化，积分保底按实时估算余额判定，估算跌破保底时按 30 秒节流异步向云端刷新真实余额（跳过已禁用与被代理拦截账号、同号在途去重），并原子合并余额解冻与明细提交；余额查询与 401 按需刷新同步支持调用方取消等待（后台安全跑完一次性刷新令牌轮换）（[#54](https://github.com/yreidev/workbuddy2api-panel/issues/54)、[#55](https://github.com/yreidev/workbuddy2api-panel/pull/55)），详见[网关与选号](gateway.md#选号策略)与[配置](configuration.md#冷却与熔断)。

## [1.16.2] - 2026-12-29

Stable release aggregating every user-visible change since `1.16.1` (code identical to `1.16.2-rc.1`; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*` / `rc.1`; existing account credentials, keys and log data are preserved as-is with no data-structure migration; when upgrading directly from the `1.16.1` stable release, the panel's "What's new" automatically skips intermediate pre-release entries). Core main paths (two-realm three-protocol chat, gzip bodies, HTTP/1.1 header ordering, per-account external device token, desktop session report and heartbeat, per-account sticky session limit and per-account credit floor override, standard `meta` in `/v1/models`) have been verified online with real accounts; some edge scenarios (real cascading `12153` circuit waves, `>2 MiB` edge resets, Windows / Wine external token profile, multi-hour automatic spread check-ins and real Cockpit client imports) are still marked "unconfirmed" for online testing. Docker images are provided for `linux/amd64` and `linux/arm64` (`1.16.2`, `1.16`, `1`, `latest`, `main` and `sha-xxxxxxx`).

### Added

- **Per-account active sticky session limit and per-account credit floor override**: adds the hot-reloadable config `session_sticky.max_per_account` (default `0` = unlimited, env `WB2A_SESSION_MAX_PER_ACCOUNT`) and the per-account persisted override `max_sticky_sessions` (`null` follows global, `0` explicitly unlimited, `>0` independent limit); existing sessions keep working without being blocked, accounts at the limit are skipped for new-session assignment, warm returns and failover fallbacks (a full higher-priority account automatically falls through to the next priority), old sessions free their slot as soon as the TTL expires, and when the whole pool is full it returns `503` (`code: sticky_session_limit_reached`, with `Retry-After`) with zero upstream requests; the credit floor likewise gains the per-account persisted override `credit_floor` (`null` follows global `pool.credit_floor`, `0` explicitly disables the floor for this account, `>0` independent floor for this account, applies to paid models only). The panel Config page, account detail drawer, bulk action menu and `/panel/api/accounts/{uid}/{credit_floor,sticky_limit}` endpoints are updated accordingly (verified online with real accounts, [#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)), see [Configuration](configuration.md#会话粘性与-redis), [Gateway and account selection](gateway.md#会话粘性) and [Admin panel](panel.md#面板接口).
- **Short-window multi-account `12153` stop-loss circuit breaker for chat and web search**: maintains a sliding window per "realm + egress"; when 2 different, previously enabled accounts die within 60 seconds, dispatch to that egress pauses for 2 minutes (skips the rest of the egress; with no other egress it returns `503 session_dead_circuit_open` with `Retry-After` and zero upstream requests; auto-recovers on expiry or clears early after a single-account liveness test passes; online behaviour in a real cascading `12153` scenario is unconfirmed), see [Gateway and account selection](gateway.md#错误分类与账号处置) and [Per-account proxies and proxy pools](proxy.md#风控波和-waf-按出口分开算).
- **Detect >2 MiB edge connection resets and close the 401 loop via a read-only probe**: when the body actually sent exceeds 2 MiB and the connection is reset repeatedly before the first byte, at most one 5-second read-only balance summary probe per request confirms whether it is an edge `401`; if so it enters the existing refresh / `12153` loop, otherwise it logs a diagnostic line without polluting the front-door circuit breaker or multi-IP retries (real online behaviour of `>2 MiB` edge resets is unconfirmed, [#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Official client comparison](official-client.md#刷新令牌).
- **Config page adds a mainland "anti-risk conservative preset" dialog and parameter quick reference**: one-click comparison that only fills the draft (never saves), setting mainland `pool.max_rpm` to `6`, `balance_refresh_minutes` to `30`, `keepalive_account_delay` to `3m`, `task_account_delay / jitter` to `15s`, turning `checkin_on_add` off, and filling `device_token_max_age = 5m` when a dynamic external token is enabled ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#国内版防风控保守参数参考).
- **Background scheduled tasks shuffle account order each round and optional "spread check-ins" (`schedule.checkin_spread`)**: several background tasks shuffle an account copy first each round; with spread check-ins enabled and at least two different check-in hours, WorkBuddy personal accounts are split randomly across the remaining valid hours of the day, mainland personal accounts run the streak manager right after check-in (failed compensation retries at later hours the same day), and the last hour queries enterprise quotas and runs Trae mainland check-ins (real online behaviour across multiple hours is unconfirmed, [#49](https://github.com/yreidev/workbuddy2api-panel/pull/49)), see [Configuration](configuration.md#定时任务) and [Check-ins and streak manager](tasks.md#签到与连登管家).
- **Dedicated long per-account delay for keep-alive (`schedule.keepalive_account_delay`) and check-in on add switch (`schedule.checkin_on_add`)**: large pools can set `3m`–`5m` so keep-alive renews asynchronously off the hourly slots; `checkin_on_add` is off by default, letting scheduled check-ins stagger ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#定时任务).
- **WorkBuddy desktop session lifecycle alignment and revocation probe**: login or re-login automatically sends `sessions/report`, at runtime `sessions/heartbeat` is sent periodically per `schedule.session_heartbeat_enabled` / `session_heartbeat_minutes`, and when disabled by `12153` a read-only `sessions/status` probe persists the server-side revocation reason; the account drawer adds a "Session lifecycle" card and a "Probe session status" button, see [Admin panel](panel.md#视图一览) and [Scheduled tasks](tasks.md#定时任务一览).
- **Neutral external device token (`X-Device-Token`) access, dual-platform device profiles and self-check**: adds the panel-authenticated push API, 5-second hot read of per-account directory / single file (64 KiB limit end to end, supports JSON `platform` declaration), complete isolation of international vs mainland global tokens, zero-decryption parsing of the `v3:` outer issue time and offline-degraded state, `upstream.device_token_max_age` hard expiry, hot switching of `upstream.device_platform` (`macos` / `windows`), and masked self-check cards in the Config page and account drawer (anti-risk effect of the Windows / Wine token profile is unconfirmed, [#38](https://github.com/yreidev/workbuddy2api-panel/issues/38), [#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [External device token access](device-token.md).
- **Re-login directly on an existing account in the account pool with identity verification**: session-dead accounts keep both "Re-login" and "Unfreeze"; re-login keeps the original realm, proxy and stable `device_id` and resolves the external token by target UID, verifies UID and enterprise ID before writing, and preserves group, note, priority and usage records ([#41](https://github.com/yreidev/workbuddy2api-panel/issues/41)), see [Admin panel](panel.md#原账号重新登录).
- **Global `/v1/models` public display allowlist and standard `meta` metadata object**: adds hot-reloadable `models.visible_mode` / `models.visible` (display only, does not block calls) and a panel management entry, and adds the standard `meta` object plus multi-platform metadata to `/v1/models` ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), see [Configuration](configuration.md#对外展示白名单) and [API reference](api.md#模型名).
- **Global pop-up announcements and announcement centre** (`panel.announcements`, with local version/channel targeting, urgent alerts and jsDelivr mirror fallback), **debug diagnostic mode (`debug` / `WB2A_DEBUG`) and request log TTFB / rate (`tok/s`)** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), **liveness model selection for bulk / all tests** ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)) and the **Cockpit array export format** (real Cockpit client import unconfirmed), see [Admin panel](panel.md) and [Export to Cockpit](cockpit-export.md).

### Changed

- **WorkBuddy outbound protocol and isolation fully aligned with the official desktop `5.13.2` / `5.13.4`**: adds HTTP/1.1 header ordering and original casing for five runtime classes, per-account isolated TCP/TLS keep-alive pools, per-account persistent stable `device_id` with a coherent hardware profile, `Content-Encoding: gzip` on chat bodies for both realms by default (`WB2A_UPSTREAM_GZIP=0` disables; falls back to plaintext on rejection), and field alignment for `X-Feature-Module`, `X-Userinfo`, 8-segment W3C `baggage` and `harnessMetadata` ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)), see [Official client comparison](official-client.md).
- **Long-context request preprocessing optimised and bulk liveness made serial and staggered**: merges duplicate JSON parsing between account selection and rewriting and stops escaping HTML ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)); all / bulk liveness becomes single-concurrency staggered with lightly randomized probe phrases.

### Fixed

- **Strict per-account isolation of session, turn, message, chain, `prompt_cache_key` and `harnessMetadata` on account switch** (including web-search isolation across restarts), preventing correlation exposure when switching accounts in a multi-account pool ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)).
- **Fixes intermittent `503` on international chat and web search caused by reusing stale idle connections**, and keeps redacted transport disconnects, timeouts and empty-body upstream errors in "Request logs" and "Liveness" ([#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)).
- **Client mid-stream cancellation protection (`interrupted` classification does not penalize the account), concurrent non-`12153` 401 short-window merging and re-login concurrency race protection** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)).
- **Fixes WorkBuddy account JSON multi-file import only taking the first item and supports multiple arrays in one file**, see [Deployment and importing accounts](deployment.md#添加账号).
- **Supports local SemVer versions with `+build` metadata** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), fixes the header-ordering comparator in the bundled `third_party/req` and collapses multi-line upstream error bodies into a single line.

## [1.16.2-rc.1] - 2026-12-29

Release candidate, completing the per-account active sticky session limit and per-account credit floor override on top of `1.16.2-beta.20` and aggregating every user-visible change since `1.16.1`, entering the `1.16.2` freeze acceptance phase. Backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; default config behaviour unchanged; existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-rc.1` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Per-account active sticky session limit and per-account credit floor override**: adds the hot-reloadable config `session_sticky.max_per_account` (default `0` = unlimited, env `WB2A_SESSION_MAX_PER_ACCOUNT`) and the per-account persisted override `max_sticky_sessions` (`null` follows global, `0` explicitly unlimited, `>0` independent limit); existing sessions keep working without being blocked, accounts at the limit are skipped for new-session assignment, warm returns and failover fallbacks (a full higher-priority account automatically falls through to the next priority), old sessions free their slot as soon as the TTL expires, and when the whole pool is full it returns `503` (`code: sticky_session_limit_reached`, with `Retry-After`) with zero upstream requests; the credit floor likewise gains the per-account persisted override `credit_floor` (`null` follows global `pool.credit_floor`, `0` explicitly disables the floor for this account, `>0` independent floor for this account). The panel Config page, account detail drawer (including the account's current active sticky session count and effective floor display), bulk action menu and `/panel/api/accounts/{uid}/{credit_floor,sticky_limit}` endpoints are updated accordingly (not yet verified online with real accounts, unconfirmed, [#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)), see [Configuration](configuration.md#会话粘性与-redis), [Gateway and account selection](gateway.md#会话粘性) and [Admin panel](panel.md#面板接口).
- **Short-window multi-account `12153` stop-loss circuit breaker for chat and web search**: maintains a sliding window per "realm + egress"; when 2 different, previously enabled accounts die within 60 seconds, dispatch to that egress pauses for 2 minutes (skips the rest of the egress; with no other egress it returns `503 session_dead_circuit_open` with `Retry-After` and zero upstream requests; auto-recovers on expiry or clears early after a single-account liveness test passes), see [Gateway and account selection](gateway.md#错误分类与账号处置) and [Per-account proxies and proxy pools](proxy.md#风控波和-waf-按出口分开算).
- **Detect >2 MiB edge connection resets and close the 401 loop via a read-only probe**: when the body actually sent exceeds 2 MiB and the connection is reset repeatedly before the first byte, at most one 5-second read-only balance summary probe per request confirms whether it is an edge `401`; if so it enters the existing refresh / `12153` loop, otherwise it logs a diagnostic line without polluting the front-door circuit breaker or multi-IP retries ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Official client comparison](official-client.md#刷新令牌).
- **Config page adds a mainland "anti-risk conservative preset" dialog and parameter quick reference**: one-click comparison that only fills the draft (never saves), setting mainland `pool.max_rpm` to `6`, `balance_refresh_minutes` to `30`, `keepalive_account_delay` to `3m`, `task_account_delay / jitter` to `15s`, turning `checkin_on_add` off, and filling `device_token_max_age = 5m` when a dynamic external token is enabled ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#国内版防风控保守参数参考).
- **Background scheduled tasks shuffle account order each round and optional "spread check-ins" (`schedule.checkin_spread`)**: several background tasks shuffle an account copy first each round; with spread check-ins enabled and at least two different check-in hours, WorkBuddy personal accounts are split randomly across the remaining valid hours of the day, mainland personal accounts run the streak manager right after check-in (failed compensation retries at later hours the same day), and the last hour queries enterprise quotas and runs Trae mainland check-ins ([#49](https://github.com/yreidev/workbuddy2api-panel/pull/49)), see [Configuration](configuration.md#定时任务) and [Check-ins and streak manager](tasks.md#签到与连登管家).
- **Dedicated long per-account delay for keep-alive (`schedule.keepalive_account_delay`) and check-in on add switch (`schedule.checkin_on_add`)**: large pools can set `3m`–`5m` so keep-alive renews asynchronously off the hourly slots; `checkin_on_add` is off by default, letting scheduled check-ins stagger ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#定时任务).
- **WorkBuddy desktop session lifecycle alignment and revocation probe**: login or re-login automatically sends `sessions/report`, at runtime `sessions/heartbeat` is sent periodically per `schedule.session_heartbeat_enabled` / `session_heartbeat_minutes`, and when disabled by `12153` a read-only `sessions/status` probe persists the server-side revocation reason; the account drawer adds a "Session lifecycle" card and a "Probe session status" button, see [Admin panel](panel.md#视图一览) and [Scheduled tasks](tasks.md#定时任务一览).
- **Neutral external device token (`X-Device-Token`) access, dual-platform device profiles and self-check**: adds the panel-authenticated push API, 5-second hot read of per-account directory / single file (64 KiB limit end to end, supports JSON `platform` declaration), complete isolation of international vs mainland global tokens, zero-decryption parsing of the `v3:` outer issue time and offline-degraded state, `upstream.device_token_max_age` hard expiry, hot switching of `upstream.device_platform` (`macos` / `windows`), and masked self-check cards in the Config page and account drawer ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38), [#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [External device token access](device-token.md).
- **Re-login directly on an existing account in the account pool with identity verification**: session-dead accounts keep both "Re-login" and "Unfreeze"; re-login keeps the original realm, proxy and stable `device_id` and resolves the external token by target UID, verifies UID and enterprise ID before writing, and preserves group, note, priority and usage records ([#41](https://github.com/yreidev/workbuddy2api-panel/issues/41)), see [Admin panel](panel.md#原账号重新登录).
- **Global `/v1/models` public display allowlist and standard `meta` metadata object**: adds hot-reloadable `models.visible_mode` / `models.visible` (display only, does not block calls) and a panel management entry, and adds the standard `meta` object plus multi-platform metadata to `/v1/models` ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), see [Configuration](configuration.md#对外展示白名单) and [API reference](api.md#模型名).
- **Global pop-up announcements and announcement centre** (`panel.announcements`, with local version/channel targeting, urgent alerts and jsDelivr mirror fallback), **debug diagnostic mode (`debug` / `WB2A_DEBUG`) and request log TTFB / rate (`tok/s`)** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), **liveness model selection for bulk / all tests** ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)) and the **Cockpit array export format**, see [Admin panel](panel.md) and [Export to Cockpit](cockpit-export.md).

### Changed

- **WorkBuddy outbound protocol and isolation fully aligned with the official desktop `5.13.2` / `5.13.4`**: adds HTTP/1.1 header ordering and original casing for five runtime classes, per-account isolated TCP/TLS keep-alive pools, per-account persistent stable `device_id` with a coherent hardware profile, `Content-Encoding: gzip` on chat bodies for both realms by default (`WB2A_UPSTREAM_GZIP=0` disables; falls back to plaintext on rejection), and field alignment for `X-Feature-Module`, `X-Userinfo`, 8-segment W3C `baggage` and `harnessMetadata` ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)), see [Official client comparison](official-client.md).
- **Long-context request preprocessing optimised and bulk liveness made serial and staggered**: merges duplicate JSON parsing between account selection and rewriting and stops escaping HTML ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)); all / bulk liveness becomes single-concurrency staggered with lightly randomized probe phrases.

### Fixed

- **Strict per-account isolation of session, turn, message, chain, `prompt_cache_key` and `harnessMetadata` on account switch** (including web-search isolation across restarts), preventing correlation exposure when switching accounts in a multi-account pool ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)).
- **Fixes intermittent `503` on international chat and web search caused by reusing stale idle connections**, and keeps redacted transport disconnects, timeouts and empty-body upstream errors in "Request logs" and "Liveness" ([#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)).
- **Client mid-stream cancellation protection (`interrupted` classification does not penalize the account), concurrent non-`12153` 401 short-window merging and re-login concurrency race protection** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)).
- **Fixes WorkBuddy account JSON multi-file import only taking the first item and supports multiple arrays in one file**, see [Deployment and importing accounts](deployment.md#添加账号).
- **Supports local SemVer versions with `+build` metadata** ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), fixes the header-ordering comparator in the bundled `third_party/req` and collapses multi-line upstream error bodies into a single line.

## [1.16.2-beta.20] - 2026-12-29

Prerelease test build adding background scheduled task account shuffling and optional personal-account "spread check-ins" on top of `1.16.2-beta.19` ([#49](https://github.com/yreidev/workbuddy2api-panel/pull/49)). The spread check-in and streak-with-account changes use a local fake upstream for full and race tests and have not been verified online with real accounts; per policy this pre-release is published for `prerelease` channel verification; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`, default config behaviour unchanged (spread check-ins off by default), existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.20` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Scheduled tasks add optional "spread check-ins" (`schedule.checkin_spread`)**: off by default, enabled on the panel "Config → Scheduled tasks → Auto check-in" and hot-reloadable. With at least two different check-in hours (`schedule.checkin_hours`), the gateway splits unchecked WorkBuddy mainland and international personal accounts randomly across the remaining valid hours of the day, still rate-limited by the per-account delay within an hour; after failures, accounts added mid-day, late catch-up runs, restarts or changes to hours/switch, it re-plans from the next hour over the remaining hours. Mainland personal accounts run their streak manager (newcomer pack and credit compensation, failed attempts retried at later hours the same day) right after check-in and balance query; international personal accounts skip streaks; the last valid hour queries enterprise quotas and runs Trae mainland check-ins as usual instead of a full streak scan. Single-hour setups, manual "Check in all", check-in-on-add and the conservative preset keep the old behaviour (real online behaviour unconfirmed, [#49](https://github.com/yreidev/workbuddy2api-panel/pull/49)), see [Configuration](configuration.md#定时任务) and [Check-ins and streak manager](tasks.md#签到与连登管家).

### Changed

- **Background scheduled tasks shuffle account order each round**: check-in, streak manager, token keep-alive, cat travel, activity report, night owl, background balance refresh, scheduled liveness and desktop session heartbeat shuffle an account snapshot first each round, avoiding fixed-order upstream requests on large pools; account selection order and manual bulk liveness order are unchanged ([#49](https://github.com/yreidev/workbuddy2api-panel/pull/49)), see [Scheduled tasks](tasks.md#定时任务一览).

## [1.16.2-beta.19] - 2026-12-29

Prerelease test build adding the "short-window multi-account `12153` stop-loss circuit breaker" isolated per "realm + egress" on top of `1.16.2-beta.18`, preventing stale/degraded external device tokens, mismatched platform profiles or live egress device risk control from sending the whole healthy pool into the fire one by one through automatic account switching and client retries. This version includes anti-risk stop-loss strategy changes not yet verified online in a real cascading `12153` scenario, so per policy a pre-release is published first for `prerelease` channel verification; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`, default config behaviour unchanged, existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.19` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Chat and web search add a short-window multi-account `12153` stop-loss circuit breaker**: maintains an in-process sliding decision window per "realm + egress" — when 2 different, previously enabled accounts in the same realm and egress hit `12153` consecutively on chat or web search (covering proactive refresh near expiry, on-demand refresh after 401 and direct `12153`), dispatch to that egress pauses for 2 minutes (not extended while active). The request that triggers the breaker skips the remaining accounts of the same realm and egress (switches seamlessly to other proxy egresses or when cross-realm balancing is on, with multi-candidate routes de-prioritized); with no other egress available it immediately returns `503` (`code: session_dead_circuit_open`, with `Retry-After` and troubleshooting hints and the original upstream `12153` text); subsequent client retries during the circuit are blocked before account selection (zero upstream requests), protecting the remaining healthy accounts. Already-disabled accounts re-tested to `12153` do not count; mainland and international, and different proxy pool egresses are strictly isolated; auto-recovers on expiry, and after fixing the config a single-account liveness test on any healthy account in the panel clears it early (real online cascading `12153` scenario not yet verified, unconfirmed), see [Gateway and account selection](gateway.md#错误分类与账号处置) and [Per-account proxies and proxy pools](proxy.md#风控波和-waf-按出口分开算).

## [1.16.2-beta.18] - 2026-12-29

Prerelease test build adding, on top of `1.16.2-beta.17`, the read-only 401 probe loop and circuit-breaker mis-fire protection for chat requests over 2 MiB that trigger edge connection resets (`ECONNRESET` / `EPIPE` / `EOF`), plus the mainland "anti-risk conservative preset" dialog and parameter quick-reference document on the panel Config page ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)). This version includes >2 MiB edge reset probe changes not verified online with real accounts, so per policy a pre-release is published first for `prerelease` channel verification; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`, default config behaviour unchanged, existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.18` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Detect >2 MiB edge resets and close the 401 loop via a read-only billing probe**: when a chat request whose actual body (after gzip) exceeds 2 MiB encounters a connection reset before the first byte, and keeps resetting after the existing single stale-connection redial, at most one 5-second read-only probe `POST /billing/meter/get-user-resource-summary` is sent within the request (reusing the account's proxy, skipping unrelated custom relays, not triggering auto-refresh); if the probe confirms `401` it is promoted to a standard upstream `401` error and enters the existing token refresh and `12153` disable/failover flow; otherwise a redacted diagnostic log and panel request record are kept, and front-door domain circuit counting and same-domain multi-IP retry bombing are skipped (real online `>2 MiB` edge reset results unconfirmed), see [Official client comparison](official-client.md#刷新令牌).
- **Panel Config page adds the mainland "anti-risk conservative preset" dialog and quick-reference doc**: adds an "Anti-risk conservative preset" button to the Config top bar; opening it compares current vs conservative target values item by item, and "Fill draft" only writes the unsaved draft without saving — it only adjusts mainland `pool.max_rpm = 6` (international limits and per-account concurrency `3` unchanged), sets `schedule.balance_refresh_minutes` to `30`, `keepalive_account_delay` to `3m`, `task_account_delay` and `task_account_jitter` to `15s`, turns `checkin_on_add` off, and fills `upstream.device_token_max_age = 5m` only when the dynamic external device token mode is enabled ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#国内版防风控保守参数参考) and [Admin panel](panel.md#视图一览).

### Changed

- **Sync official client comparison and external device token docs**: checks and aligns the request headers and device profile notes in [Official client comparison](official-client.md#几类请求), and adds general integration pitfalls and community discussion links to [External device token access](device-token.md#3-外部脚本对接通用避坑) ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)).

## [1.16.2-beta.17] - 2026-12-29

Prerelease test build fixing, on top of `1.16.2-beta.16`, parsing of the outer issue time of real segmented `v3:` device tokens, the config platform being overwritten when a minimal config omits the timeout, and original-account "Re-login" not passing through the external device token and platform profile by target account in per-account token mode ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)). Backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no config changes needed after upgrading; existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.17` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Fixed

- **Compatible with the outer issue time and offline-degraded state parsing of real `#`-segmented `v3:` external device tokens**: fixes real mainland `v3:` tokens with a `#0#` segment suffix failing to parse `issued_at` and `downgraded`, so the panel status self-check and `upstream.device_token_max_age` hard expiry work on real samples, and records the online verification results, see [External device token access](device-token.md) and [Official client comparison](official-client.md#设备与平台).
- **Fixes original-account "Re-login" not resolving the external device token and platform profile by target account**: in per-account directory (no `default.txt`) or per-account push mode, panel "Re-login" now passes the matching `X-Device-Token` through all three steps (authorize, poll token, fetch account) by target account `uid` and follows an explicitly declared `platform` profile; when a known account is missing a token or the token is expired, or the login env var is expired, sending is strictly stopped and no longer falls back to `default.txt` or global static config; the mainland re-login dialog's top self-check banner also checks by target account and explicitly warns on a miss, see [External device token access](device-token.md#五面板自检与常见排查).
- **Fixes `upstream.device_platform` being reset to `macos` when the request timeout field is omitted**: when the config file or partial config submission omits `upstream.timeout_seconds` (or sets it to `0`), an explicitly specified `windows` platform is no longer overwritten back to `macos`, and invalid platform values are rejected with an error.

## [1.16.2-beta.16] - 2026-12-29

Prerelease test build adding, on top of `1.16.2-beta.15`, five improvements around mainland large-pool anti-risk and cross-platform external device token (`X-Device-Token`) supply: the officially checked Windows x64 device profile and automatic platform following for token supply, strict isolation of international vs mainland global external tokens, zero-decryption parsing of the `v3:` outer issue time and hard expiry, dedicated long keep-alive per-account delay, and serial staggered bulk liveness with multi-line upstream errors collapsed to one line ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38), [#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)). This version includes Windows device profile changes not verified online in a real Windows / Wine token supply environment, so per policy a pre-release is published first for `prerelease` channel verification; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`, default config behaviour unchanged, existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.16` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Windows x64 device profile and automatic platform following for external token supply**: checked against the official Windows `5.13.2.46730741` installer, adds hot-reloadable config `upstream.device_platform` (`macos` default / `windows`, env `WB2A_DEVICE_PLATFORM`, switchable instantly on panel "Config → Upstream & advanced → Outbound requests"), aligning `X-Client-Platform`, `X-Stainless-OS` / `Arch`, `X-Client-Platform-Version`, `DESKTOP-` / `LAPTOP-` device names, Windows hardware spec reporting and the official website UA; when the external push API (JSON `platform` field or optional `X-Device-Platform` header) and JSON token file (`{"token":"v3:...","platform":"windows|macos"}`) explicitly declare a platform, the profile follows per account (anti-risk effect of the Windows profile under real Windows / Wine token supply awaits community testing, unconfirmed), see [External device token access](device-token.md) and [Official client comparison](official-client.md#设备与平台).
- **Zero-decryption parsing of `v3:` token issue time / offline-degraded state and hard-expiry switch**: only reads the first 9 unencrypted outer bytes of `v3:` to extract the real issue time (`issued_at`) and offline-degraded state (`downgraded`, `0x01`), never touching keys or ciphertext; adds hot-reloadable config `upstream.device_token_max_age` (default `0` off, env `WB2A_DEVICE_TOKEN_MAX_AGE`, configurable on panel "Config → Upstream & advanced → Outbound requests"); when greater than `0` (e.g. `5m`), tokens whose issue or update time is stale are hard-expired and stopped (better none than stale; never falls back to an older static cache); the panel status card, account details and add-account dialog show the issue time, offline degradation, expired stop and cross-platform profile hints, see [External device token access](device-token.md) and [Configuration](configuration.md#上游).
- **Keep-alive supports a dedicated long per-account delay without blocking the hourly slots**: adds hot-reloadable config `schedule.keepalive_account_delay` (default `0` follows `task_account_delay`; large pools can set `3m`–`5m`; configurable on panel "Config → Scheduled tasks → Token keep-alive"), spacing keep-alive renewals by that base delay plus random jitter to avoid same-second RT rotation across accounts; with the dedicated long delay enabled, the hourly keep-alive runs asynchronously off-slot without delaying subsequent night owl and growth tasks, with re-entrancy protection ([#47](https://github.com/yreidev/workbuddy2api-panel/issues/47)), see [Configuration](configuration.md#定时任务).

### Fixed

- **Bulk / all liveness changed to serial staggered with lightly randomized probe phrases**: all liveness and multi-select bulk liveness change from concurrency 2 with no pause to single-concurrency serial reusing `schedule.task_account_delay` / `task_account_jitter`, and probe phrases are randomly picked from short everyday greetings (still limited to `max_tokens=16`), lowering the risk of same-model concentrated probing triggering session revocation on large pools, see [Admin panel](panel.md#测活).
- **International accounts and login fully isolated from the mainland global external device token**: international (`realm=global`) accounts and international OAuth login no longer inherit the single file `upstream.device_token_file`, directory `default.txt`, global HTTP push or static `upstream.device_token`, avoiding sending a mainland `X-Device-Token` to `www.workbuddy.ai`; only explicit per-account push, per-account directory `<uid>.txt`, account credential `device_token` or the command-line login env var still pass through, see [External device token access](device-token.md#四解析优先级与发送范围).
- **Multi-line upstream error bodies collapsed to one line**: folds newlines and extra whitespace in multi-line HTML error pages such as APISIX / openresty 401 and 5xx before truncating, so a single upstream error no longer breaks the runtime log into out-of-order fragments.

## [1.16.2-beta.15] - 2026-12-28

Prerelease test build adding, on top of `1.16.2-beta.14`, the global `/v1/models` display allowlist mode and a panel visual switch, and adding the standard `meta` object plus multi-platform metadata to `/v1/models` for third-party config-switching tools ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)); also records the two-realm full-chain regression results of `1.16.2-beta.14` on real online accounts. Backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no config changes needed after upgrading; existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.15` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Global `/v1/models` public display allowlist and panel switch**: adds hot-reloadable config `models.visible_mode` (`all` show everything, default / `whitelist` show allowlist only) and `models.visible` (supports `*` wildcards, case-insensitive; entries can be exact route aliases, cross-realm bare names or channel-prefixed model names). The allowlist **only controls the `/v1/models` list display and does not block explicit model names or model-routed calls**; it filters after cross-realm bare names and exact route aliases are generated and intersects with the client key allowlist; existing `models.hidden` and `models.blocked` behaviour is unchanged. The panel "Models & tiers" adds a "Public list (/v1/models)" card for instant switching and maintenance, and the model capability table marks available models not matching the allowlist as "Not in allowlist" ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), see [Configuration](configuration.md#对外展示白名单), [API reference](api.md#对外展示白名单) and [Admin panel](panel.md#视图一览).
- **`/v1/models` adds the standard `meta` metadata object and multi-platform capability exposure**: keeps all existing top-level fields unchanged and attaches a `meta` object to each `/v1/models` entry (outputting `name`, `context_length`, `max_output_tokens`, `tool_call`, `reasoning`, `reasoning_options`, `input_modalities`, `output_modalities` from confirmed sources only, never inventing unknown capabilities; cross-realm bare names and route aliases inherit the capability intersection), making it easier for config-switching tools such as CC Switch to detect context size, output limits and thinking tiers; also adds plain-text `modalities`, optional output limits and SenseTime Raccoon thinking-tier mapping for Qoder / TraeWork / Trae Code / SenseTime Raccoon (also shown in the panel "Model capabilities" table, [#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)), see [API reference](api.md#模型名).

### Changed

- **Sync records of `1.16.2-beta.14` real-account two-realm online tests**: updates [Official client comparison](official-client.md#没对齐或没实测的) and [Configuration](configuration.md#环境变量), recording that the five WorkBuddy HTTP/1.1 header-order configurations, per-account connection pools and default two-realm chat body `Content-Encoding: gzip` all returned HTTP 200 directly on real online accounts with zero plaintext fallback, while keeping the unconfirmed boundaries of no line-by-line macOS MITM verification and no new-account / enterprise-account regression.

## [1.16.2-beta.14] - 2026-12-28

Prerelease test build further aligning, on top of `1.16.2-beta.13`, the outbound protocol layer and anti-risk isolation with the WorkBuddy official desktop `5.13.2` (mainland) / `5.13.4` (international): adds HTTP/1.1 header ordering, original casing and explicit `Connection: keep-alive` for the five official runtimes, per-account isolated TCP/TLS keep-alive pools, per-account deterministic coherent Apple Silicon macOS hardware profiles, and defaults to the official two-realm chat body `Content-Encoding: gzip` compression (with automatic plaintext fallback on rejection and an env switch). This version includes protocol header ordering, connection pool isolation, device profile and body compression changes not verified online with real accounts, for `prerelease` channel online verification; backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no config changes needed after upgrading; existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.14` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Added

- **Align WorkBuddy official HTTP/1.1 header ordering, original casing and explicit `Connection: keep-alive`**: with `upstream.tls_fingerprint` on (default on; can be hot-disabled to fall back to the standard library), the WorkBuddy outbound chain forces HTTP/1.1 and emits exact header ordering and casing for five runtime classes — chat (OpenAI SDK `7.39.0` + axios `1.16.1` + Node 22), request framework, background direct axios, Node built-in `fetch` (undici; web search and web login code) and official website / mini-program (restoring all-lowercase `x-stainless-*`, `traceparent` / `b3` / `baggage`, `X-B3-TraceId` / empty `X-B3-ParentSpanId`, `X-Request-ID` / `X-IDE-*` and undici's top lowercase `host`/`connection`, keeping `/v3/config`'s `Connection: close` and the empty-body POST tail order `Host → Connection → Content-Length: 0`); the old `client_name="SaaS"` behaviour and third-party requests stay passthrough, and Qoder / Trae / SenseTime Raccoon platform transport config is untouched (not yet verified with real-device MITM or real online accounts, unconfirmed), see [Official client comparison](official-client.md#没对齐或没实测的).
- **WorkBuddy chain isolates TCP/TLS keep-alive pools per account**: direct connections, shared proxy and pinned-IP lines all split independent `Transport` and keep-alive pools by account UID (tightening per-account idle connection caps and adding LRU eviction of the cache), avoiding multiple `X-User-Id` interleaving on the same TCP connection under one server / proxy egress; when an account hits a transport failure only its own idle connections are cleared, not affecting healthy accounts' keep-alive reuse, see [Official client comparison](official-client.md#出站代理).
- **Per-account deterministic coherent Apple Silicon macOS hardware and OS version profiles**: using the account's stable device identifier (preferring the `device_id` persisted by login `/auth/state`, and syncing its uppercase form to `/v2/report`'s `machineId`) as the common seed, deterministically derives consistent `X-Device-Name`, `X-Client-Platform-Version` and reported hardware fields from 27 real M1–M4 Mac model/core/memory configurations and 7 real macOS `15.2`–`15.6.1` ↔ Darwin `24.2.0`–`24.6.0` versions, eliminating the aggregate trait of every account reporting the same `Apple M2 / 8-core / 16 GB / macOS 15.6`, and keeping the same source consistent across login, session report and behaviour report throughout the lifecycle, see [Official client comparison](official-client.md#设备与平台).

### Changed

- **Default alignment with the official two-realm chat body `Content-Encoding: gzip` compression**: matching the official `5.13.2` / `5.13.4` bundled CLI's `GzipRequestProcessor` (both realms have `productFeatures.RequestBodyGzip` = `true` with no minimum size threshold), non-empty chat POSTs to both official realms are gzip-compressed by default with `Content-Encoding: gzip` placed between `X-Agent-Purpose` and `traceparent` (custom relays and the old `client_name="SaaS"` behaviour are skipped automatically); if upstream returns HTTP `415` or `400` (`11101` gzip cannot be parsed), it automatically retries once in plaintext, and can be disabled with `WB2A_UPSTREAM_GZIP=0` (acceptance on real online accounts in both realms awaits verification in this pre-release, unconfirmed), see [Configuration](configuration.md#环境变量).

### Fixed

- **Fixes header-ordering sort and lowercase system header writing bugs in the bundled `third_party/req`**: fixes the `SortKeyValues` strict weak ordering comparator and switches to case-insensitive checks for `Accept-Encoding` / `User-Agent` / `Connection` and other protocol headers, avoiding duplicate header writes or default UA leakage triggered by lowercase headers.

## [1.16.2-beta.13] - 2026-12-28

Prerelease test build fixing, on top of `1.16.2-beta.12`, intermittent `503` on the WorkBuddy international edition (`www.workbuddy.ai`) caused by reusing a closed HTTP/1.1 idle connection (`write tcp ...: use of closed network connection`, [#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)). Backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no config changes needed after upgrading; existing account credentials, keys and log data preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.13` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease` you can detect and one-click update to this version.

### Fixed

- **Fixes intermittent `503` on international chat and web search caused by reusing stale idle connections**: tightens the outbound HTTP/1.1 idle pool timeout from 30 seconds to 10 seconds to avoid the 10–15 second edge node active disconnect window, and adds a transparent single redial on the chat and web search outbound chain based on connection reuse state and write-phase detection — only when confirmed to reuse an idle connection closed by the peer, before the first response byte and with no double-charge risk, it clears the idle pool and retries once on a new connection with the same request headers/body (never retries on new-connection failure, first byte already received, timeout or proxy error); also fixes the stream idle monitor shutdown order (close the underlying stream before cancelling the request context), removing the normal-completion race ([#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)).

## [1.16.2-beta.12] - 2026-12-27

预发布测试版，在 `1.16.2-beta.11` 的基础上补齐管理面板「请求记录」与「测活」在末端 `503` 场景下的失败根因留痕，便于排查国际版／国内版上游偶发断流与空正文回包（[#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)）。向下兼容 `1.16.1` 与此前 `1.16.2-beta.*`，升级后不用改配置，原有账号凭证、密钥与日志数据原样保留。Docker 镜像仅推送完整版本标签 `1.16.2-beta.12`（`linux/amd64` 与 `linux/arm64`），固定下载链接与 `latest` 仍指向 `1.16.1`；面板更新通道为 `prerelease` 时可检测并一键更新本版本。

### 修复

- **修复传输层断流、上游超时与空正文上游错误在请求记录中被泛化 `503` 掩盖的问题**：对话、测活与联网搜索（含 MCP 路径）轮转耗尽遇到传输层抖动（如 `EOF`、`connection reset`、TLS／HTTP2 断流）、上游超时或空正文 `5xx`/`4xx` 时，对外 HTTP 响应仍保持安全泛化文案不泄露内部地址，而面板「请求记录」与「测活」结果自动写入脱敏后的真实根因（遮蔽 IP 与 URL 认证信息，如 `upstream transport error: ...`、`upstream server (http 502, empty body)` 或 `upstream timeout: ...`），与真正的本地无可用号（`all accounts are temporarily unavailable`）清晰区分（[#44](https://github.com/yreidev/workbuddy2api-panel/issues/44)），详见[管理面板](panel.md#视图一览)。

## [1.16.2-beta.11] - 2026-12-27

预发布测试版，在 `1.16.2-beta.10` 的基础上对齐 WorkBuddy 官方桌面端 `5.13.x` / `5.14.1` 的在线会话生命周期（登录后会话上报、后台定时心跳与会话吊销只读探测），补齐按账号持久化的稳定设备标识（`device_id`）及管理面板配置与诊断视图，并兼容带构建元数据后缀的本机版本号。本版包含未经真实账号在线回归的上游会话协议与请求头补齐，仍保持轻量 Alpine 3.20 镜像且不含任何闭源组件；向下兼容 `1.16.1` 与此前 `1.16.2-beta.*`，升级后不用改配置，原有账号凭证、密钥与日志数据原样保留。Docker 镜像仅推送完整版本标签 `1.16.2-beta.11`（`linux/amd64` 与 `linux/arm64`），固定下载链接与 `latest` 仍指向 `1.16.1`；面板更新通道为 `prerelease` 时可检测并一键更新本版本。

### 新增

- **对齐 WorkBuddy 桌面端会话上报、后台心跳保活与吊销状态探测**：登录或原账号重登后自动发送 `POST /v2/plugin/auth/sessions/report` 登记在线会话并紧随首次心跳，运行期按热生效配置 `schedule.session_heartbeat_enabled`（默认 `true`）与 `schedule.session_heartbeat_minutes`（默认 `30`，优先遵循服务端建议的 `next_heartbeat_seconds` 并夹逼在 10 秒–60 分钟）发送空体 `POST /v2/plugin/auth/sessions/heartbeat`；全程不因会话接口自动触发 `refreshToken` 轮换，也不能单独替代外部 `X-Device-Token`；账号因 `12153` 或刷新失效禁用时自动只读探测 `GET /v2/plugin/auth/sessions/status` 并持久化服务端吊销详情（新增接口与设备上报头组合尚未经真实账号在线回归，未确认），详见[官方客户端对照](official-client.md)、[配置](configuration.md#定时任务)与[定时任务](tasks.md#定时任务一览)。
- **面板新增桌面端会话心跳配置、生命周期卡片与单号只读探测**：配置页「定时任务 → 桌面端会话心跳」可热调整开关与心跳间隔；账号详情抽屉新增「会话生命周期」卡片展示最近会话上报、最近心跳与服务端吊销原因／标题／正文／时间，并提供「探测会话状态」按钮（对应 `POST /panel/api/accounts/{uid}/session_status`）；会话失效判定同步识别服务端 `session_revoked`，引导使用原账号「重新登录」，详见[管理面板](panel.md#视图一览)与[面板接口](panel.md#面板接口)。

### 变更

- **每账号持久化稳定设备标识（`device_id`）并补齐登录系统版本头**：面板登录与命令行登录（`cmd/login`、`login.sh`）发起 `/v2/plugin/auth/state` 时补齐 `X-Client-Platform-Version: macos/15.6` 并将生成的 `device_id` 写入账号凭证（旧号无该字段时按 UID 稳定派生，原账号重登自动沿用），确保登录与 `sessions/report` 使用同一套设备标识，详见[官方客户端对照](official-client.md#设备与平台)。

### 修复

- **兼容带构建元数据后缀的本机版本号**：按 SemVer 2.0.0 规范在公告版本定向、面板「本次更新」历史匹配、版本信息弹窗与预发布判定中兼容并忽略本机运行版本携带的 `+build` 构建元数据后缀，避免同版本带后缀时误报「当前版本较新」或将正式版误判为预发布（发布标签、更新日志与一键更新目标仍保持严格无后缀校验）。

## [1.16.2-beta.10] - 2026-12-27

预发布测试版，在 `1.16.2-beta.9` 的基础上放宽外部设备令牌（`X-Device-Token`）长度上限以兼容桌面端长令牌，补齐 WorkBuddy 多文件／多数组 JSON 导入与 Cockpit 数组格式导出，并优化会话失效账号的「重新登录」与「解冻」按钮布局。向下兼容 `1.16.1` 与此前 `1.16.2-beta.*`，升级后不用改配置，原有账号凭证、密钥与日志数据原样保留。Docker 镜像仅推送完整版本标签 `1.16.2-beta.10`（`linux/amd64` 与 `linux/arm64`），固定下载链接与 `latest` 仍指向 `1.16.1`；面板更新通道为 `prerelease` 时可检测并一键更新本版本。

### 新增

- **账号凭证导出新增可选「Cockpit（WorkBuddy）」数组格式**：在账号池多选「导出凭证」或账号详情抽屉导出时，默认仍为完整「网关备份」格式，可按需切为 Cockpit 数组格式导出单个 `workbuddy-cockpit-*.json` 文件（在浏览器端仅投影登录必需字段，不带代理密码、设备凭证或原始文档；基于兼容格式合成数据核对，尚未经真实 Cockpit 客户端登录回归，未确认），详见[导出到 Cockpit](cockpit-export.md)。

### 变更

- **放宽外部设备令牌（`X-Device-Token`）全链路长度上限至 64 KiB、面板推送请求体上限至 128 KiB**：覆盖静态配置、文件／按号目录热读、登录环境变量及面板推送 API，兼容桌面端含完整特征块时的数十 KiB 长令牌，仍严格拒绝换行与控制字符，详见[外部设备令牌接入](device-token.md)与[配置](configuration.md#上游)。
- **会话失效账号同时保留「重新登录」与「解冻」操作**：因 `12153 session dead` 或 `refresh session dead` 禁用时，优先高亮展示「重新登录」，同时保留「解冻」入口（表格视图收进「更多操作」，卡片与详情抽屉并列展示），便于排查确认仍可用但需手动解除限制的账号，详见[管理面板](panel.md#原账号重新登录)。

### 修复

- **修复 WorkBuddy 账号 JSON 多文件导入只取首项的问题并支持单文件多组数组**：选择或拖拽多个 JSON 文件时按批依次解析上传（每批最多 1000 个文件、合计 32 MiB、50000 项，支持嵌套数组与紧邻多数组，服务端流式解析并在面板按原文件名标注定位），同批重复 UID 去重并分项列出成功、失败、重复与坏文件计数，详见[部署与导入账号](deployment.md#添加账号)。

## [1.16.2-beta.9] - 2026-12-27

Prerelease test build, backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.9` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- **The panel's "Config → Upstream & advanced" adds an external device token connection status card and a hot device token path setting**: the top shows the global connection status, active mode, masked prefix and byte length, accounts covered, last update and TTL expiry, with "Check now", a confirmed "Clear push" and a copyable placeholder push `curl`; on the same page, "Outbound requests → External device token path" (`upstream.device_token_file`) takes effect immediately on save by clearing the file cache without restarting the gateway, and clearing it removes the path. See [External device token access](device-token.md#五面板自检与常见排查).
- **The panel's account detail drawer adds per-account external device token match status and a check endpoint**: the new `GET /panel/api/accounts/{uid}/device_token` shows, strictly following the gateway's real outbound priority, whether the account matches per-account push, per-account directory, single file, global push, account credential cache or static config; explicitly notes a miss for per-account directory / per-account push; supports "Check now", copying the account's own push `curl` and a confirmed clear of the account's memory push (only masked information is shown, the plaintext is never echoed).

## [1.16.2-beta.8] - 2026-12-27

Prerelease test build, backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.8` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- **Re-login directly on an existing account in the account pool with identity verification**: when a WorkBuddy account is disabled due to `12153 session dead` or `refresh session dead`, the account row (table, cards and detail drawer) shows a "Re-login" entry directly; other accounts can also start it from "More actions" or the detail view, while temporary cooldowns keep "Unfreeze". Authorization keeps the original account's realm and egress proxy and skips new-account check-in and trial claims; before writing to disk the UID, enterprise ID and the original account record are checked, and a wrong account, mismatched enterprise or removed / replaced record is rejected; after the update the group, note, priority and usage records are preserved, and non-session disable states such as manual disable or upstream restriction (`11140`) are not lifted automatically and are shown in the dialog (not yet verified with a real account scan, unconfirmed, [#41](https://github.com/yreidev/workbuddy2api-panel/issues/41)). See [Admin panel](panel.md#原账号重新登录).

### Changed

- Added the [external device token access document](device-token.md), covering the panel-authenticated push API, per-account directory hot read, single-file and Docker mount pitfalls, resolution priority and panel self-check troubleshooting.

### Fixed

- Fixed concurrency races during re-login and credential replacement: after replacing credentials the old credential object is retired so an in-flight old refresh cannot overwrite the new credentials on disk or adopt and consume the new session refresh token from disk; chat, web search, keep-alive and balance refresh check the current credential object on `12153` so an old request cannot disable the freshly re-logged-in session; handing over the proxy pool credential pointer preserves concurrent proxy rebinds; re-login resets and persists the old session's `12153` consecutive count.

## [1.16.2-beta.7] - 2026-12-27

Prerelease test build, backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. It remains a lightweight Alpine 3.20 image containing no closed-source components. Docker images are pushed only with the full version tag `1.16.2-beta.7` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Changed

- **External `X-Device-Token` injected throughout the OAuth login flow and saved with credentials**: unified external device token resolution for panel login and command-line login (`cmd/login` / `login.sh`), supporting optional environment variables `CODEBUDDY_LOGIN_DEVICE_TOKEN` / `CODEBUDDY_LOGIN_DEVICE_TOKEN_FILE` (4096-byte limit) and, when unset, automatically reusing `upstream.device_token_file`, the panel push and `upstream.device_token`, covering the authorize request, token polling and account fetch steps; after a successful login the used `device_token` is written to the account file, and an existing account re-login keeps the original value when no external live source is configured. See [Configuration](configuration.md#环境变量).
- **Aligned desktop `5.13.2` / `5.13.4` (bundled CLI `2.185.0`) chat request body extension fields**: `extra_vars.harnessMetadata` adds a per-account and per-session stable UUIDv7 `contextWindowId` (isolated on account switch); `extra_vars` adds `interactionType: "prompt"` and sets `initiator` to `"agent"` when the last message is a continuation (e.g. `tool` / `assistant`); the `reasoning_summary: "auto"` trigger now also supports camelCase `reasoningEffort` and `thinking.type: "enabled"` (`disabled` does not trigger); fields already sent explicitly by the client are preserved (the new field combination has not yet been verified online with a real account, unconfirmed). See [Official client comparison](official-client.md).

### Fixed

- Closed remaining isolation gaps when switching accounts in a multi-account pool: when the client explicitly sends `prompt_cache_key`, the first owning account passes it through unchanged and a switch to another account derives a stable UUIDv7 per account (including historical ownership protection across restarts, and never adding the key automatically to requests without it); web search carrying an explicit `X-Conversation-ID` now also joins the historical ownership record, closing cross-account session isolation after a gateway restart. See [Gateway and account selection](gateway.md#会话粘性).

## [1.16.2-beta.6] - 2026-12-26

Prerelease test build, backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Keeps the lightweight Alpine 3.20 dual-architecture image (no closed-source components). Docker images are pushed only with the full version tag `1.16.2-beta.6` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- The admin panel adds **global announcement pop-ups and an announcement centre** (hot config `panel.announcements`, enabled by default): on startup and every 15 minutes the gateway syncs from the repository's `docs/announcements.json` incrementally by ETag (falling back to the jsDelivr mirror when GitHub Raw fails), without sending the local version or account data; version and update-channel targeting is filtered locally; supports normal and strong-reminder pop-ups, a top announcement centre entry and command palette search, zero-dependency safe Markdown rendering and allow-listed action buttons. See [Admin panel](panel.md#全局公告), [Configuration](configuration.md#管理面板) and [Security and compliance](security.md).
- External device token (`X-Device-Token`) adds a neutral **panel-authenticated push API** (`PUT/DELETE /panel/api/device_token`, `PUT/DELETE /panel/api/accounts/{uid}/device_token`) and redacted status endpoints (`GET /panel/api/device_token`, `POST /panel/api/device_token/refresh`): pushed tokens live only in process memory, are never written to disk or echoed, support an optional 0–86400 second TTL, are cleaned up when an account is deleted and are shown in the add-account dialog; `upstream.device_token_file` is upgraded to a 5-second hot read with a 4 KB limit and per-account directory `<dir>/<uid>.txt` strict isolated reads. See [Configuration](configuration.md#上游) and [Admin panel](panel.md#面板接口).
- New hot switch `schedule.checkin_on_add` (default `false`): after adding or importing an account from the panel, the daily check-in is no longer triggered immediately and is left to the staggered scheduled check-in; bulk import adds a random gap between accounts and cancellation-aware outbound skipping. See [Configuration](configuration.md#定时任务).

### Changed

- Chat outbound requests add desktop `5.13.2` protocol headers (`X-Feature-Module: local-task`, `X-Root-Request-ID`, `X-Auth-Method: bearer`, `X-Userinfo` and the 8-segment W3C `baggage` ending in `x-agent-intent=craft`); refresh-token rotation and `12153` warning logs add a 12-character SHA-256 short fingerprint (`rt_fp`) for concurrency diagnosis.
- Replaced the README top icon with an original neutral SVG icon in the repository, tightened public documentation wording, and added rights-holder notice and takedown channels to the README and [Security and compliance](security.md).

### Fixed

- Multiple concurrent non-`12153` gateway `401` responses for the same account within a 5-second window are merged and counted as a single failure, preventing concurrent requests from instantly reaching the degrade threshold and dropping a healthy account from the pool (the immediate disable logic for `12153` is unaffected); also removed a small concurrency race in the `RefreshAfter401` failure cooldown write.

## [1.16.2-beta.3] - 2026-12-26

Prerelease test build, backwards-compatible with `1.16.1` and earlier `1.16.2-beta.*`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.3` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- The panel's "Config → Services" adds a hot "Debug mode" switch (config `debug` and environment variable `WB2A_DEBUG`, off by default): when enabled, "Runtime logs → System" (live and history) additionally prints `DEBUG: ` diagnostic lines for account selection, upstream response-header timing, stream first frame/end stats, idle watchdog cut-offs and cancellation source, without prompts, response bodies, request headers or tokens ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)). See [Configuration](configuration.md) and [Admin panel](panel.md).
- The "Request log" page's "Duration" column and mobile summary add time to first byte (TTFB) and tokens/s (same definition as the usage page and gateway log lines) ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)). See [Admin panel](panel.md).
- New optional outbound chat request body gzip env switch `WB2A_UPSTREAM_GZIP` (`1`/`true`/`on`/`yes`, off by default): only for the official WorkBuddy entry, when the body is ≥ 64 KB and compression actually shrinks it, sends `Content-Encoding: gzip`; falls back to plaintext for custom relays, no gain or compression errors (real-account acceptance on the gateway side awaits grey verification, unconfirmed, [#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)). See [Configuration](configuration.md#环境变量).

### Changed

- Improved outbound preprocessing performance for long-context chat requests: merged the multiple full JSON parses and rewrites before account selection into a single pass, and now matches official `JSON.stringify` by no longer HTML-escaping `<`, `>`, `&` (including the international fallback system message path), significantly reducing CPU usage and outbound size for large contexts ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)).

### Fixed

- Improved account protection and outcome classification for mid-request client cancellations: transport-level unwrapped `context canceled` errors while waiting for upstream headers, and client disconnects during rotation backoff or queue waiting, no longer count as failures for healthy accounts or unbind session stickiness, and the outcome is recorded as `interrupted` rather than gateway `http_error` ([#40](https://github.com/yreidev/workbuddy2api-panel/issues/40)). See [Gateway and account selection](gateway.md#错误分类与账号处置).

## [1.16.2-beta.2] - 2026-12-26

Prerelease test build, backwards-compatible with `1.16.1` and `1.16.2-beta.1`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.2-beta.2` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- The "Test all" button in the WorkBuddy account pool and the multi-select "Bulk actions → Liveness test" support choosing a liveness model: a model picker pops up, defaulting to "Auto (cheapest)" (picks the cheapest available model in each account's catalogue, filtering hidden, channel-disabled, group-blocked and manually blocked models), or you can set one model for the whole batch; when mainland and international accounts are mixed, single-realm models are marked. The `POST /panel/api/liveness_all` and `POST /panel/api/accounts/batch` (`action: "liveness"`) endpoints support an optional `model` field ([#38](https://github.com/yreidev/workbuddy2api-panel/issues/38)). See [Admin panel](panel.md#测活).

## [1.16.2-beta.1] - 2026-12-26

Prerelease test build for validating 401 and token revocation troubleshooting around [#38](https://github.com/yreidev/workbuddy2api-panel/issues/38). Backwards-compatible with `1.16.1`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. This build includes upstream request-header completion and account-switch isolation not yet verified online with a real account; Docker images are pushed only with the full version tag `1.16.2-beta.1` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to `1.16.1`; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Changed

- WorkBuddy desktop chat requests add the official `5.13.2` (mainland) / `5.13.4` (international) W3C `baggage` context header (session ID, turn ID, prompt request ID, client send timestamp and platform identifier), and when an account has `device_token` configured, `X-Device-Token` injection is extended to all first-party desktop endpoints: chat, web search, token refresh, config and model catalogue fetches, capacity queueing and event reporting (not sent when unconfigured, and never to web or mini-program endpoints; the new header combination has not yet been verified online with a real account). See [Official client comparison](official-client.md) and [Configuration](configuration.md).

### Fixed

- On account switch, outbound session, turn, message, trace and proxy-continuation context (`X-Conversation-ID`, `X-Conversation-Request-ID`, `X-Conversation-Message-ID`, `X-Trace-ID`, `traceparent`, `baggage` and `harnessMetadata`) is now strictly isolated per account: sticky multi-turn chats and same-account retries keep the original session and prefix cache; when switching accounts due to rate limit or failure, auto and explicitly passed session / trace identifiers are reassigned per the new account (including cross-account protection across restarts), avoiding multi-account pools sharing the same session and message chain and being identified as a pool anomaly (troubleshooting around [#38](https://github.com/yreidev/workbuddy2api-panel/issues/38); real-world effect yet to be verified). See [Gateway and account selection](gateway.md#会话粘性) and [Official client comparison](official-client.md).

## [1.16.1] - 2026-12-26

Backwards-compatible with `1.16.0`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is.

### Changed

- Synced the official client default request identities and headers: WorkBuddy mainland updated to `5.13.2` (bundled CLI `2.185.0`) and international updated to `5.13.4` (bundled CLI upgraded to `2.185.0`); both realms send `X-Agent-Core: agent-cli` for chat and web search; both realms add device identity headers when starting authorization login; desktop chat model requests send an empty `X-Feature-Module` header and follow the official split of `X-Request-ID` formats between framework and billing service requests; Qoder both-realm CLI and the Linux native UMID extraction package updated to `1.2.6`; Trae mainland updated to `3.4.44` (build `2.3.124243`) (the new version combination has not yet been verified online with a real account). See [Official client comparison](official-client.md).

### Fixed

- Fixed the idle watchdog (`upstream.idle_timeout_seconds`) cutting a stream after long upstream silence being misread as a client disconnect (recorded `interrupted`, still billed as success with a missing stream terminal state) and non-streaming requests being misreported as `502`: when the client is still online, a streaming request that has already written response bytes now completes the truncated terminal state (`finish_reason: "length"` and `[DONE]`) and is recorded as `stream_error`; requests that have not written their first byte or non-streaming aggregation timeouts return `503 upstream_timeout`; also fixed client cancellation before the first byte being recorded as healthy-account failures, unbinding stickiness and entering rotation backoff (now `499 interrupted`). See [Gateway and account selection](gateway.md#流式输出) and [FAQ](faq.md) ([#35](https://github.com/yreidev/workbuddy2api-panel/issues/35)).
- Fixed the panel still counting old trial free packages excluded from the upstream summary into the earliest expiry batch and expiring stats after a free personal account upgraded or topped up a plan, and aligned with the official summary definition; the account list and detail drawer expiry countdown is now calculated by Beijing calendar day (minutes / hours kept within 24 hours), no longer showing one extra day due to rounding up ([#34](https://github.com/yreidev/workbuddy2api-panel/issues/34)).
- Added runtime logs for on-demand token refresh triggered by HTTP 401 (success / failure, including remaining expiry before and after refresh) and warning logs when an account is disabled due to `12153`, and enabled a 60-second debounce when a resend with the new token still returns a non-`12153` 401 (cleared immediately after re-login with a new token or a successful manual refresh), avoiding repeatedly rotating the one-time refresh token when the upstream keeps returning 401. See [Official client comparison](official-client.md#刷新令牌).

## [1.16.0] - 2026-12-17

Stable release aggregating all user-visible changes since `1.15.3` (code identical to `1.16.0-rc.1`; existing account credentials, API keys and log data are preserved as-is, with no data structure migration; when upgrading directly from `1.15.x`, the panel's "what's new" skips intermediate prerelease entries automatically). Upgrade note: existing `socks5://` proxies (including the proxy pool and environment variables) now resolve domain names locally in the gateway (matching `curl`) since this release; to keep the previous behaviour of resolving domain names through the proxy, switch to `socks5h://` (the panel's "Proxy Pool" supports multi-select and one-click switching with automatic retesting; see [Deployment](deployment.md) and [Per-account proxy and proxy pool](proxy.md)). Docker images are provided for `linux/amd64` and `linux/arm64` (`1.16.0`, `1.16`, `1`, `latest`, `main` and `sha-xxxxxxx`).

### Added

- Enabled daily check-in for WorkBuddy international-edition personal accounts: scheduled check-in, per-account panel actions, panel login and import, `cmd/signin` and `login.sh` (after credentials are written to disk, check-in runs against the login realm, skipping enterprise accounts and accounts with a bound proxy; recompiles automatically when the source changes) now all support daily check-in for international-edition personal accounts; international-edition enterprise accounts, international-edition growth tasks and consecutive check-in redemption continue to be skipped (real international-edition personal free accounts verified; paid and enterprise accounts not yet verified, [#30](https://github.com/yreidev/workbuddy2api-panel/issues/30)). See [Scheduled tasks](tasks.md) and [Management panel](panel.md).
- Account priority now supports negative numbers, widened from `0～99` to `-99～99` (default still `0`, lower numbers used first), covering single and bulk settings for WorkBuddy and multi-platform accounts; the panel priority input adds quick presets "Pin -99", "High priority -1", "Default 0" and "Backup +10", the account table adds a sortable priority column, and the card view dropdown supports sorting by priority ([#29](https://github.com/yreidev/workbuddy2api-panel/issues/29)). See [Gateway and account selection](gateway.md) and [Management panel](panel.md).
- Panel pagination and per-realm statistics for large account pools: complete pagination for WorkBuddy accounts, multi-platform accounts, platform historical usage, expiry reminder details, proxy list, credits breakdown, per-package details and platform quota (regular lists default to 24 items per page, details and platform quota 12; page size stored in the browser, filters reset to the first page, platform quota queries only the current page's uncached accounts); multi-select unified as "Select all on this page / Clear this page → Select all N → Clear selection" with selections kept across pages; when both realms exist, the account pool and credits breakdown show each realm's counts and credits and allow clicking to switch the region filter; the credits expiry distribution chart folds extra series beyond 12 active accounts ([#31](https://github.com/yreidev/workbuddy2api-panel/issues/31)). See [Management panel](panel.md) and [Per-account proxy and proxy pool](proxy.md).
- Experimental "SenseTime Raccoon mainland (`raccoon:cn`)" upstream (official desktop `1.3.2`): dual runtime fingerprint emulation, streaming / non-streaming text on all three protocol entry points, thinking tier normalisation and client tool calls, model catalogue and credit balance queries; panel supports Loopback web authorization, WeChat QR login and official credential import, desktop login bonus and a manual "claim mobile credits" button with `22:00` keep-alive renewal (captcha-protected check-in and SMS login are not automated; long-term token rotation, WeChat QR end-to-end and mobile credit risk-control clawbacks still need more feedback, [#25](https://github.com/yreidev/workbuddy2api-panel/issues/25)). See [Multi-platform upstream](multi-platform.md) and [Official client comparison](official-client.md).
- Model routing (`model_routes`) adds an ordered multi-target candidate pool (`targets`, compatible with single `target`), single `*` prefix capture mapping (e.g. `trae:*`) and an "override catalogue" (`override_catalog`) switch: automatic fall-through to the next candidate on a `6004` model-level quota, plan denial or channel saturation within the same request, locked after the first byte or a billing session is created to prevent double charging; exact route names without `*` visible to the caller are exposed in `GET /v1/models` (with `routed_to`); the panel supports adding, sorting fallback targets and a "Try it" live preview of the candidate chain ([#20](https://github.com/yreidev/workbuddy2api-panel/issues/20), [#21](https://github.com/yreidev/workbuddy2api-panel/issues/21), [#24](https://github.com/yreidev/workbuddy2api-panel/issues/24)). See [Configuration](configuration.md#模型路由) and [API reference](api.md#模型路由).
- Channel-level blocked models (`models.blocked`) and account-group-level "models this group does not accept" (`blocked_models`), supporting `*` wildcards and taking effect on save; `/v1/models` filters models deterministically refused by all available accounts within the current key scope; "Models & tiers → Model capabilities" and platform account details add a "Show blocked" filter (off by default), and filter liveness, blocking and routing candidate dropdowns accordingly ([#20](https://github.com/yreidev/workbuddy2api-panel/issues/20), [#21](https://github.com/yreidev/workbuddy2api-panel/issues/21)). See [Configuration](configuration.md#隐藏模型与渠道级禁用) and [Management panel](panel.md).
- Qoder / Trae automatically record explicit plan or model-permission errors before the first byte (e.g. `MODEL_PAID_CONFIRM_REQUIRED`, `10404`, `100403`) into the account's `auto_blocked_models` and switch account immediately (without cooling the whole account); Qoder quota-exhausted codes (`110`, `112`–`119`, `122`) align with the official CLI as a `429` cooldown switch ([#20](https://github.com/yreidev/workbuddy2api-panel/issues/20)).
- The panel's "Config → Scheduled tasks" adds token keep-alive "renew ahead window" (`schedule.keepalive_renew_before`, default `168h`) and "task interval and random jitter" settings (`task_slot_jitter`, `task_kind_stagger`, `task_account_delay`, `task_account_jitter`, effective on save, `0` disables), with scheduled keep-alive by default refreshing only accounts expiring within 7 days or with no expiry ([#22](https://github.com/yreidev/workbuddy2api-panel/issues/22)). See [Configuration](configuration.md) and [Scheduled tasks](tasks.md).
- The panel's "Keys" page adds a read-only "Admin key" usage card showing today's and cumulative requests, known tokens and billed credits isolated per platform unit by Beijing midnight, with one-click jumps to `#/usage?key=...` for both admin and client keys ([#13](https://github.com/yreidev/workbuddy2api-panel/issues/13)). See [Management panel](panel.md).
- Trae mainland accounts (`traework:cn` / `traecode:cn`, both channels of the same account check in once) support daily automatic and manual check-in (including "Trae one-click check-in", bulk check-in, refreshing official quota after claiming and clearing temporary cooldown); Qoder is not integrated for now since the official service discontinued free-account daily credits on 2026-11-19 and device risk control applies ([#14](https://github.com/yreidev/workbuddy2api-panel/issues/14)). See [Multi-platform upstream](multi-platform.md) and [Scheduled tasks](tasks.md).
- `/v1/models` adds `modalities` and `supported_reasoning_levels` for generic-field clients such as Magpie; existing `supports_images` and `reasoning_supported_efforts` are unchanged ([#15](https://github.com/yreidev/workbuddy2api-panel/issues/15)). See [API reference](api.md).

### Changed

- Distinguished `socks5://` and `socks5h://` resolution semantics: in gateway env proxies, the proxy pool and egress probing, `socks5://` resolves domain names locally in the gateway (IPv4 first, IPv6 fallback, automatic fallback on multiple IP failures) while `socks5h://` is resolved by the proxy; HTTP `Host`, TLS SNI and certificate verification in the tunnel keep the original domain; the panel "Proxy Pool" bulk import adds `SOCKS5 (resolve locally)` and `SOCKS5H (resolve via proxy)` default protocol options with one-click batch switching (preserving the original password and retesting immediately, whole-batch rollback on conflict with an existing proxy); when the port actually returns an HTTP response, a Chinese troubleshooting hint is added (not yet verified online with a real proxy, [#28](https://github.com/yreidev/workbuddy2api-panel/issues/28)). See [Per-account proxy and proxy pool](proxy.md), [Configuration](configuration.md) and [Deployment](deployment.md).
- Optimised large-pool performance: backend indexes the proxy view and account-proxy mapping to remove quadratic query overhead; the account pool and proxy pages relax polling intervals by scale (5 s / 15 s / 30 s) and refresh every second only while cooldown or rate-limit countdowns exist ([#31](https://github.com/yreidev/workbuddy2api-panel/issues/31)).
- Synced official client default request identities: WorkBuddy mainland updated to `5.13.1` (bundled CLI `2.185.0`, `X-Agent-Core: agent-cli` for chat and web search, device identity headers on login, `X-Stainless-Package-Version` upgraded to `7.39.0`), WorkBuddy international updated to `5.12.5` (bundled CLI stays `2.181.0`, one-time free credits package `TCACA_code_053_E7ena9i4Ov` classified as free / one-time), Trae mainland updated to `3.4.36` (build `2.3.118016`), Qoder both-realm CLI and Linux native UMID package updated to `1.1.112`. See [Official client comparison](official-client.md).
- When the upstream returns a model-pool usage limit (business code `14024`), only that single model on that account is cooled and another account is used, no longer disabling the whole account as balance exhausted. See [Gateway and account selection](gateway.md#错误分类与账号处置).
- Revamped layout and interaction of all 11 admin panel pages for desktop, mobile and dark mode (keeping the light cool-grey canvas, floating cards, soft badge backgrounds and coloured pill charts): compact account pool first screen, expiry reminders collapsed into a single expiring summary line, filters and status synced to the address bar, low-frequency and risky per-account actions moved into a more menu, the proxy pool shows which accounts are waiting for a proxy; "Credits composition" keeps per-account colours and highlights expiring batches in red / orange on the left axis. See [Management panel](panel.md).
- With cross-realm load balancing enabled, unprefixed same-name models in `/v1/models` declare only visual and thinking capabilities shared by all selectable realms, avoiding routing to an unsupported realm; choose the `cn:` / `global:` prefixed model for realm-specific capabilities ([#15](https://github.com/yreidev/workbuddy2api-panel/issues/15)).

### Fixed

- Fixed single-account check-in failures being reported as success when a balance was found, some non-"already checked in" business errors or mid-sentence fragments being misjudged as checked in today (compatible with international duplicate check-in business code `10001` `今天已签到，请明天再来`), and `login.sh` sending international-edition check-ins to the mainland site; also compatible with the credits statistics fallback when the check-in API returns `daily_credit` and `bonus_credit` ([#30](https://github.com/yreidev/workbuddy2api-panel/issues/30)).
- Fixed the panel credits statistics including cached balances of disabled accounts: the account pool total, expiry reminders and "Credits composition" (including `GET /panel/api/packages`) exclude disabled accounts and stopped Trae / Qoder accounts (noting "excluding disabled" when any exist), refreshing automatically after recovery ([#26](https://github.com/yreidev/workbuddy2api-panel/issues/26)).
- Fixed one-time refresh tokens being revoked as `12153` due to timeout / 5xx resends, profile sync failures or concurrent rotation replays: new tokens are written to disk immediately and safe retries happen only on connection failures before the request was sent or on `429`, avoiding near-simultaneous duplicate rotation under high concurrency ([#22](https://github.com/yreidev/workbuddy2api-panel/issues/22)).
- Fixed Trae mainland check-in consistently failing with `code=9004` / `9074` due to the web protocol and UUIDv4 device ID: aligned with the official desktop protocol, new authorizations generate a 16-digit numeric `device_id` by default, and existing accounts can re-login or paste the local client `did` in "Account pool → Settings" (each device can check in only 1 account per day, a second account reports `code=9095`, [#19](https://github.com/yreidev/workbuddy2api-panel/issues/19)).
- Fixed a stray DSML closing tag leaking into content or making an empty-reply turn spin silently: stripped when visible content or a tool call exists, and an entirely empty reply is finished as an upstream stream error (Responses `response.failed`, Anthropic `error`, non-streaming `502`) without cooling the account and with the key count refunded ([#16](https://github.com/yreidev/workbuddy2api-panel/issues/16)).
- Fixed local timezone alignment when writing usage ledger samples in other timezones (e.g. UTC no longer produces an 8-hour bucket shift for Beijing-time samples).
- Fixed new WorkBuddy mainland personal accounts added via panel import or QR login not marking "checked in today" after the accompanying check-in, the idempotent message blocking the dialog close, and the initial balance not syncing expiring credits and the earliest expiry batch; also fixed the "Credits composition → Credits expiry distribution" hover card being clipped by the scroll container ([#17](https://github.com/yreidev/workbuddy2api-panel/issues/17)), right-side clipping on 1440px wide screens, usage average labels covering bars, mobile navigation drawer and config tab layout, per-account proxy rebinding not echoing the current bound pool, losing a draft when clicking the drawer backdrop, residual cooldown text after unfreezing, and runtime log level highlighting being case-sensitive.

## [1.16.0-rc.1] - 2026-12-16

Release candidate with the same code as `1.16.0-beta.15`, entering the frozen `1.16.0` acceptance stage. It aggregates all user-visible changes since `1.15.3` (existing account credentials, API keys and log data are preserved as-is, with no data structure migration). Upgrade note: existing `socks5://` proxies (including the proxy pool and environment variables) now resolve domain names locally in the gateway (matching `curl`); switch to `socks5h://` to keep proxy-side resolution (the panel's "Proxy Pool" supports multi-select and one-click switching with automatic retesting). Docker images are pushed only with the full version tag `1.16.0-rc.1` (`linux/amd64` and `linux/arm64`); the pinned download links and `latest` still point to the most recent stable release; after switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- See the `1.16.0` entry above for the full list: WorkBuddy international-edition personal daily check-in, negative account priorities, panel pagination and per-realm statistics, the experimental SenseTime Raccoon upstream, model routing candidate pools, channel-level and group-level blocked models, Qoder / Trae permission-error handling, keep-alive renewal window and task jitter, admin key usage card, Trae mainland check-in, and `/v1/models` `modalities` / `supported_reasoning_levels`.

### Changed

- See the `1.16.0` entry above: `socks5://` vs `socks5h://` semantics, large-pool performance, official client default identities, `14024` model-pool limit handling, full admin panel layout refresh, and cross-realm `/v1/models` capability declaration.

### Fixed

- See the `1.16.0` entry above for all fixes since `1.15.3`.

## [1.16.0-beta.19] - 2026-12-17

Prerelease beta (English UI fork), backwards-compatible with `1.16.0-beta.18`.

### Changed

- The fork repository is now `phonglanvq01/wb2api-panel` (the old GitHub URLs redirect): panel repository links, the update check and changelog URL, the self-update download base, the install script's default repository, the GHCR image name and issue templates all use the new name.
- Web favicons and the sidebar logo now use the WorkBuddy logo.
- `docs/CHANGELOG.md` is now written in English; group headings are `Added` / `Changed` / `Deprecated` / `Removed` / `Fixed` / `Security`.

## [1.16.0-beta.18] - 2026-12-17

Prerelease beta (English UI fork), backwards-compatible with `1.16.0-beta.17`.

### Changed

- Chinese content in the upstream model catalogue / promotions is now also shown in English in the English UI: the upstream-provided `descriptionEn` / `badge.labelEn` / `hover.textEn` are parsed and shown with priority (the API also exposes `description_en` / `promo_label_en` / `promo_note_en`), and when the upstream provides no English, the original Chinese is run through a dictionary (including date ranges such as `12月1日–12月31日` (Dec 1–Dec 31), flagship model descriptions, and badge text such as limited-time free / night discount / off-peak usage). Upstream task titles and descriptions in the task dialog use the same fallback.

## [1.16.0-beta.17] - 2026-12-16

Prerelease beta (English UI fork), backwards-compatible with `1.16.0-beta.16`.

### Added

- New deletion endpoints under `/agent/*`: `DELETE /agent/accounts/{uid}` removes a single account (removes it from the pool, deletes its credentials file, frees its proxy slot), `DELETE /agent/accounts` removes accounts in bulk (by `uids` / `filter` / `all`), and `DELETE /agent/pools/{id}` deletes a pool (returns 400 if the pool still has proxies). The existing `DELETE /agent/proxies/{id}` is kept.

### Changed

- Response messages under `/agent/*` are now consistently in English: added `internal/i18n` (generated by `scripts/gen-i18n-go.mjs` from `web/src/lib/i18n-server.ts`), and `/agent/*` JSON and error messages are run through the dictionary before serialization; after changing the dictionary, run `node scripts/gen-i18n-go.mjs` to regenerate.
- Panel English coverage now includes proxy pool messages: waiting for a proxy, proxy expired / unreachable, proxy address parse errors, and duplicate name / limit / deletion restrictions for pools and proxies.

## [1.16.0-beta.16] - 2026-12-16

Prerelease beta (English UI fork), backwards-compatible with `1.16.0-beta.15`. This release merges upstream `v1.16.0-beta.15` while keeping this fork's English UI and separate `agent_api_key`.

### Added

- Synced upstream `1.16.0-beta.15`: WorkBuddy international edition personal account daily check-in, account priority now supports negative values (`-99～99`): panel large account pool pagination and per-realm statistics, local resolution for `socks5://` vs. proxy resolution for `socks5h://`, plus related performance optimizations and check-in fixes; see the `1.16.0-beta.15` entries below and the corresponding docs.

### Fixed

- Filled in remaining Chinese in the panel's English UI: growth task queue title / concurrency selector (also fixes `[object Object]`), model capability descriptions and catalogue warnings, add-account success message, config change count, API key expiry / creation time / count, proxy pool statistics, update notice, and licence notice.
- Repository links in the panel (sidebar, About window, update docs link, self-update download URL and changelog URL, Docker image name) now point to this fork, `phonglanvq01/wb2api-panel`.

### Changed

- Added an English `README.md` as the main README; the original Chinese README is renamed to `README.zh.md`.

## [1.16.0-beta.15] - 2026-12-16

Prerelease test build; existing account credentials, API keys and log data are preserved as-is. Upgrade note: starting with this release, existing `socks5://` proxies (including the proxy pool and environment variables) resolve domain names locally in the gateway (matching `curl`); to keep the previous behaviour of resolving domain names through the proxy, switch to `socks5h://` (the panel's "Proxy Pool" supports multi-select and one-click switching with automatic retesting). Docker images are pushed only with the full version tag `1.16.0-beta.15`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- Enabled daily check-in for WorkBuddy international-edition personal accounts: scheduled check-in, per-account panel actions, panel login and import, `cmd/signin` and `login.sh` (after credentials are written to disk, check-in runs against the login realm, skipping enterprise accounts and accounts with a bound proxy; recompiles automatically when the source changes) now all support daily check-in for international-edition personal accounts; international-edition enterprise accounts, as well as international-edition growth tasks and consecutive check-in redemption, continue to be skipped ([#30](https://github.com/yreidev/workbuddy2api-panel/issues/30)). See [Scheduled tasks](tasks.md) and [Management panel](panel.md).
- Account priority now supports negative numbers, with the range widened from `0～99` to `-99～99` (the default is still `0`, and lower numbers are used first). This covers single-account and bulk settings for WorkBuddy and multi-platform accounts, so an individual account can be promoted without raising all other default accounts one by one. The panel's priority input adds quick presets "Pin -99", "High priority -1", "Default 0" and "Backup +10"; the account table adds a sortable priority column, and the card view dropdown supports sorting by priority ([#29](https://github.com/yreidev/workbuddy2api-panel/issues/29)). See [Gateway and account selection](gateway.md) and [Management panel](panel.md).
- Panel pagination and per-realm statistics for large account pools: pagination is now complete across WorkBuddy accounts, multi-platform accounts, platform historical cumulative usage, expiry reminder details, the proxy list, credits breakdown account comparison, per-package details and platform quota (regular lists default to 24 items per page, details and platform quota default to 12 items per page; the page size is stored in the browser, changing a filter returns to the first page automatically, and platform quota only queries accounts on the current page that lack a cache). Multi-select is unified as "Select all on this page / Clear this page → Select all N → Clear selection", and selections are kept across pages. When both mainland-edition and international-edition accounts exist, the account pool and credits breakdown pages show each realm's account count, available count and remaining / total credits, follow search and grouping, and support clicking to switch the region filter; the credits expiry distribution bar chart automatically folds additional series when there are more than 12 active accounts ([#31](https://github.com/yreidev/workbuddy2api-panel/issues/31)). See [Management panel](panel.md) and [Per-account proxy and proxy pool](proxy.md).

### Changed

- The default desktop identity for WorkBuddy international-edition outbound requests is updated to `5.12.5` (the bundled CLI stays at `2.181.0`), with the international-edition desktop build commit and release time updated accordingly; the one-time free credits package `TCACA_code_053_E7ena9i4Ov` issued by international-edition daily check-in is now classified as a free / one-time package. See [Official client comparison](official-client.md).
- Distinguished the resolution semantics of `socks5://` and `socks5h://`: for gateway environment-variable proxies, the proxy pool and egress probing, `socks5://` now resolves domain names locally in the gateway (IPv4 first, IPv6 as fallback, with automatic fallback when multiple IPs fail), while `socks5h://` keeps proxy-side resolution; HTTP `Host`, TLS SNI and certificate verification inside the tunnel all continue to use the original domain name. The panel's "Proxy Pool" bulk import adds default protocol options `SOCKS5 (resolve locally)` and `SOCKS5H (resolve via proxy)`; after multi-select, you can switch between `socks5://` and `socks5h://` with one click at the bottom (preserving the original password and retesting immediately; if there is a conflict with an existing proxy, the whole batch is rolled back). When a port actually returns an HTTP response, a Chinese troubleshooting hint is added ([#28](https://github.com/yreidev/workbuddy2api-panel/issues/28)). See [Per-account proxy and proxy pool](proxy.md), [Configuration](configuration.md) and [Deployment](deployment.md).
- Improved frontend and backend performance for large account pools: the backend builds indexes for the proxy view and the account-proxy mapping to eliminate query overhead that grew quadratically with the number of accounts and proxies; the account pool and proxy pages adaptively relax their polling interval by scale (5 s / 15 s / 30 s), refreshing every second only when a cooldown or rate-limit countdown is present ([#31](https://github.com/yreidev/workbuddy2api-panel/issues/31)).

### Fixed

- Fixed single-account check-in failures being falsely reported as successful when a balance was found, some non-"already checked in" business errors or mid-sentence fragments being misjudged as already checked in today (compatible with business code `10001` `今天已签到，请明天再来` ("Already checked in today, please come back tomorrow") returned by duplicate international-edition check-ins), and `login.sh` still sending check-ins to the mainland site when logging in to the international edition; also added compatibility for the credits statistics fallback when the check-in API returns `daily_credit` and `bonus_credit` ([#30](https://github.com/yreidev/workbuddy2api-panel/issues/30)).

## [1.16.0-beta.14] - 2026-12-14

Prerelease test build, backward compatible with `1.16.0-beta.13`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.0-beta.14`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Changed

- The default desktop identity for WorkBuddy mainland-edition outbound requests is updated to `5.13.1` (the bundled CLI is synced to `2.185.0`), with the mainland-edition desktop build commit and release time updated accordingly; dual-realm chat requests upgrade `X-Stainless-Package-Version` to `7.39.0`, mainland-edition chat and web search add `X-Agent-Core: agent-cli`, and mainland-edition login authorization adds device identity headers (`X-Device-Id`, `X-Channel-Device-Id`, `X-Device-Name`); Trae mainland edition is synced to `3.4.36` (build `2.3.118016`), and the Qoder dual-realm CLI and Linux native UMID extraction package are synced to `1.1.112`. See [Official client comparison](official-client.md).
- When the upstream returns a model pool usage limit (business code `14024`), only the single model on that account is put on cooldown and another account is selected automatically, instead of disabling the whole account as out of balance; the same account can still use other models normally. See [Gateway and account selection](gateway.md#错误分类与账号处置).

## [1.16.0-beta.13] - 2026-12-14

Prerelease test build, backward compatible with `1.16.0-beta.12`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.0-beta.13`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Changed

- The default desktop identity for WorkBuddy international-edition outbound requests is updated to `5.12.4` (the bundled CLI stays at `2.181.0`), with the international-edition desktop build commit and release time updated accordingly; the Trae mainland-edition client version, build number and inference-side TTNet UA are synced to `3.4.35` (build `2.3.117616`, `TTNetVersion:5cd600d7 2026-09-15`); the Qoder mainland / international-edition OpenAPI and COSY request identity and the Linux native UMID extraction package are synced to official CLI `1.1.111`. See [Official client comparison](official-client.md).

## [1.16.0-beta.12] - 2026-12-14

Prerelease test build, backward compatible with `1.16.0-beta.11`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.0-beta.12`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Added

- Experimentally added the "SenseTime Raccoon mainland (`raccoon:cn`)" upstream, implementing dual-runtime TLS and HTTP/1.1 wire-order fingerprint emulation based on the official desktop client `1.3.2` (Electron `41.0.1` + bundled `box-agent-acp 1.0.8`); it supports streaming and non-streaming text, thinking-level normalisation and client tool calls on all three protocol entry points (Chat Completions, Anthropic Messages, Responses), and fully retains all chat models in the official model catalogue (including 3 default internal models) and the itemised credits balance query ([#25](https://github.com/yreidev/workbuddy2api-panel/issues/25)). See [Multi-platform upstreams](multi-platform.md) and [Official client comparison](official-client.md).
- The management panel's "Account pool → Add account" supports SenseTime Raccoon browser loopback authorization (a random free local port, no conflict with the Trae port), WeChat QR code login and official credentials JSON import (re-login or re-import automatically preserves the original persisted device profile); after login, trusted device binding, the first heartbeat and the one-time desktop login reward (`+3000` credits, skipped automatically if already claimed) are completed automatically. The account card and details drawer additionally provide a manual "Claim mobile credits" button (one-time `+3000` credits, without changing the desktop trusted device binding); the `22:00` keepalive schedule and "Keep all alive" also cover SenseTime Raccoon's on-demand token renewal and low-frequency device heartbeat (daily check-in and SMS login protected by verification codes are not executed automatically). See [Scheduled tasks](tasks.md) and [Management panel](panel.md).

## [1.16.0-beta.11] - 2026-12-14

Prerelease test build, backward compatible with `1.16.0-beta.10`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.0-beta.11`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Fixed

- Fixed the management panel's credits statistics including cached balances of disabled accounts in the summary, which made it hard to tell whether credits on normal available accounts were about to run out: the total credits and relative progress cap at the top of the account pool now exclude disabled accounts (including disabled enterprise unlimited accounts, with a note "excluding disabled" when disabled accounts exist; individual account cards still show their own balances); the account pool's "Credits expiry reminders" and "Credits breakdown" pages (including the backend `GET /panel/api/packages`) also exclude disabled accounts and Trae / Qoder accounts that are no longer being issued, no longer send upstream package queries for disabled accounts, and refresh automatically after an account is restored by unfreezing, re-login, import or a liveness test ([#26](https://github.com/yreidev/workbuddy2api-panel/issues/26)). See [Management panel](panel.md).

## [1.16.0-beta.10] - 2026-12-14

Prerelease test build, backward compatible with `1.16.0-beta.9`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. Docker images are pushed only with the full version tag `1.16.0-beta.10`; the pinned download links and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, you can detect and one-click update to this version.

### Fixed

- Restored the management panel's original light cool-grey canvas, pure white raised card shadows, soft grey secondary cards, bright green / orange / red / blue theme colours and soft blue highlight for segmented controls, fixing the washed-out whitish light interface and the darkened, brownish API key quota warning progress bar in `1.16.0-beta.9`, while fully retaining the above-the-fold layout, 1440px table adaptation, dark form borders, light checkbox outlines, mobile drawer / tab bar fixes and all interaction error-prevention improvements. See [Management panel](panel.md).
- Restored the soft coloured-background rounded icon badges on the statistics bar, and the soft status / usage pills on account cards and the proxy pool, API keys and request logs pages (when there is no call data, they remain a light hint without empty shells); the "Credits breakdown" page restores the multi-colour expiry distribution bar chart coloured per account and the account comparison progress bars, and highlights near-expiry batches in red (within 3 days) and orange (4 to 7 days) on the left axis.

## [1.16.0-beta.9] - 2026-12-14

Prerelease beta, backward-compatible with `1.16.0-beta.8`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.9`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Changed

- Overhauled the admin panel's visual hierarchy and the desktop, mobile and dark-mode typography of all 11 pages across the site: the top bar's primary button is calmer and highlighted only on the account pool page, segmented switches, compact metric bars and edit/delete action labels are unified, multi-level nesting in account cards and the noise of regular status pills are flattened, and the underlying storage and raw timestamps of usage, request logs and the credits ledger are tucked into tooltip bubbles. See [Admin panel](panel.md).
- The account pool first screen compresses the top overview and filter area; the credits expiry reminder is collapsed by default into a single-line expiring-soon summary and accounts with no expiring batches are hidden, so the desktop first screen shows the account list directly; filter conditions and status filters are synced to address-bar query parameters (preserved when navigating back across pages), the list toolbar now shows the active status filter tag and a one-click clear, low-frequency and high-risk per-account actions are tucked into a more menu, and proxy pool cards and metrics now show the specific account names currently waiting for a proxy.
- On the credits composition page, the expiry distribution chart and the account comparison dual progress bars are uniformly coloured by expiry urgency (red within 3 days, orange for 4 to 7 days, grey for more than 7 days), with legends added; in the task centre, when no scan has been run or there are 0 pending items, "Scan pending" is the primary button and bulk execution is disabled; model routing separates rule-level and candidate-target action buttons, improves mobile fallback list stacking and widens the test input box.

### Fixed

- Fixed low contrast in light mode for warning yellow text, secondary descriptions, placeholder text and checkbox/radio outlines, and in dark mode for danger red text and filter box borders; also loosened the line height of Chinese descriptions and slimmed the progress bar track.
- Fixed right-side column clipping in the account pool table and request logs on 1440px-wide screens, usage bar chart average labels obscuring the bars, the right arrow in the configuration page's mobile horizontal tab bar overlapping text, the mobile navigation drawer not fully covering the top bar and lacking a close button, and unclear `Esc` shortcut hints in the command palette.
- Fixed the per-account "Rebind proxy" dialog not showing the currently bound proxy pool (now preselects the region's default pool when unbound), the account details drawer silently discarding unsaved notes or priority when the overlay is clicked by mistake, the whole-account cooldown hint text remaining after a whole-account unfreeze, and runtime log level highlighting being case-sensitive so `[ERROR]`/`[WARN]` were not coloured.

## [1.16.0-beta.8] - 2026-12-10

Prerelease beta, backward-compatible with `1.16.0-beta.7`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.8`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Added

- Model routing rules (`model_routes`) add an ordered multi-target candidate pool (`targets`; a single `target` remains compatible and is normalized automatically) and single-`*` prefix capture mapping (e.g. `trae:*` → `["traecode:cn:*", "cn:*"]`, preserving original case): the same account can use a free model first and, after hitting a `6004` model-level quota, automatically fall through to a paid-suffix model (e.g. international edition `deepseek-v4.1-flash` → `deepseek-v4.1-flash-sg`), and cross-platform account pools can also fall back in priority order and overflow when full; before dispatch, incompatible candidates are automatically filtered by client key permissions, hidden and channel-disabled lists, and image/tool/web-search protocol capabilities; once the first byte is sent or the upstream has created a billing session, the candidate is locked immediately to prevent double billing; the whole request keeps 1 request log and at most 1 key request count; exact route entries in `GET /v1/models` also expose `routed_targets` and automatically fall through `routed_to` when the first target is unavailable; the panel's "Models & tiers → Model routing" supports adding and ordering multiple fallback targets and previewing the expanded candidate attempt chain in real time ([#24](https://github.com/yreidev/workbuddy2api-panel/issues/24)). See [Configuration](configuration.md#模型路由), [API reference](api.md#模型路由), [Multi-platform upstream](multi-platform.md) and [Admin panel](panel.md).

## [1.16.0-beta.7] - 2026-12-10

Prerelease beta, backward-compatible with `1.16.0-beta.6`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.7`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Added

- The panel's "Configuration → Scheduled tasks" adds a Token keepalive "renew-ahead window" (`schedule.keepalive_renew_before`, default `168h`, set `0` to refresh everything every time) and a "Task interval and random jitter" card (startup random delay cap `task_slot_jitter` default `5m`, upper limit `55m`; same-slot multi-task staggering `task_kind_stagger` default `10s`; base interval between accounts `task_account_delay` default `2s`; random jitter cap between accounts `task_account_jitter` default `3s`): all take effect on save and can be disabled by setting `0`, covering check-in (including Trae mainland edition), login streak manager, keepalive, travel, activity reporting, night owl, background balance refresh and scheduled liveness test (including Trae/Qoder); scheduled keepalive by default refreshes only accounts expiring within 7 days or with no expiry time, while the panel's manual "Keepalive all" still forces a full refresh ([#22](https://github.com/yreidev/workbuddy2api-panel/issues/22)). See [Configuration](configuration.md) and [Scheduled tasks](tasks.md).

### Fixed

- Fixed an issue where the upstream performs one-time rotation and replay revocation on refresh tokens: a refresh request resent after a timeout/5xx, a failure to sync account profile after refresh, or an identity field change that did not save the new token caused the next replay of the old refresh token to trigger `12153: invalid_grant: refresh token revoked`, invalidating the whole token chain and requiring a fresh QR-code login. New tokens are now written to disk immediately upon receipt; retries happen safely only on connection failures before the request was sent or on `429` rate limiting, and near-simultaneous duplicate rotation under high concurrency is avoided ([#22](https://github.com/yreidev/workbuddy2api-panel/issues/22)). See [Official client comparison](official-client.md).

## [1.16.0-beta.6] - 2026-12-09

Prerelease beta, backward-compatible with `1.16.0-beta.5`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.6`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Added

- The panel's "Models & tiers → Model capabilities" adds a "Show blocked" filter switch (off by default): by default it collapses models disabled at channel level (`models.blocked`), hidden externally (`models.hidden`), or blocked by all available accounts in that channel's pool; when expanded, the corresponding models are labelled "Channel disabled", "Hidden externally" and "Pool-blocked" respectively and marked in the status column as well; the model catalogue in the platform account details drawer also supports collapsed by default and expansion via the switch. Model dropdown lists for per-account/scheduled liveness tests of WorkBuddy and platform accounts, as well as model blocking, hiding and routing target candidate lists elsewhere, now automatically filter out models that are disabled or already covered ([#21](https://github.com/yreidev/workbuddy2api-panel/issues/21)). See [Admin panel](panel.md).

### Changed

- The default outbound request identity of WorkBuddy mainland and international editions is aligned with the official desktop client `5.12.3` and bundled CLI `2.181.0`; Qoder OpenAPI/COSY request identity and the Linux native device UMID component are updated to official CLI `1.1.106`. See [Official client comparison](official-client.md).

### Fixed

- Fixed an issue where, when bulk-importing credentials or adding a WorkBuddy mainland personal account via browser QR-code login in the panel, a successful incidental check-in was not marked "Checked in today" in the panel, the idempotent already-checked-in-today response was written into the login hint and blocked the add-account modal from closing automatically, and the initial balance query did not sync expiring-soon credits or the earliest expiring batch.

## [1.16.0-beta.5] - 2026-12-07

Prerelease beta, backward-compatible with `1.16.0-beta.4`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.5`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Added

- Added channel-level blocked models (`models.blocked`, channel prefix required) and account-group-level "models this group does not accept" (`blocked_models`, supporting bare wildcards across all channels or channel-prefixed wildcards); both support `*` wildcards and take effect on save, and can be maintained directly in the panel under "Models & tiers → Channel-level blocked models" and "Account pool → Account groups"; `/v1/models` also filters out models that all accounts within the current key's permission scope deterministically refuse, while temporary soft cooldown does not hide models ([#20](https://github.com/yreidev/workbuddy2api-panel/issues/20), [#21](https://github.com/yreidev/workbuddy2api-panel/issues/21)). See [Configuration](configuration.md#隐藏模型与渠道级禁用), [API reference](api.md#隐藏模型与渠道级禁用) and [Admin panel](panel.md).
- Model routing rules (`model_routes`) add an "Override catalogue models" (`override_catalog`) switch: when enabled, even if a bare model name already exists in the upstream catalogue, it is forcibly rerouted to the specified target channel (requests with an explicit channel prefix still go straight through with priority); exact route names without a `*` wildcard whose target is visible to the current caller are also automatically exposed in `GET /v1/models` (with `routed_to`), so downstream aggregation gateways can pull route aliases directly ([#21](https://github.com/yreidev/workbuddy2api-panel/issues/21)). See [API reference](api.md#模型路由).
- When new platforms (Qoder/Trae) encounter an explicit plan or model-permission error before the first byte (e.g. Qoder `MODEL_PAID_CONFIRM_REQUIRED`, `10404`, `100403`), the full model name is automatically recorded and persisted in the account's `auto_blocked_models`, without putting the whole account into cooldown, and the next account is used on the spot; when the whole pool lacks permission it returns `400 model_unavailable`; the block is lifted by a successful per-account liveness test or by removing it in the panel's account details/settings; Qoder quota-exhausted codes (`110`, `112`–`119`, `122`) are aligned with the official CLI and trigger a `429` cooldown account switch ([#20](https://github.com/yreidev/workbuddy2api-panel/issues/20)). See [Multi-platform upstream](multi-platform.md) and [Official client comparison](official-client.md#模型套餐权限与推理错误码2026-12-07).

## [1.16.0-beta.4] - 2026-12-06

Prerelease beta, backward-compatible with `1.16.0-beta.3`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.4`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Fixed

- Fixed Trae mainland edition accounts' daily check-in consistently failing with `code=9004` because it reused the web request headers and `req_source=3`, and 36-character UUIDv4 device IDs failing the upstream's 15/16-digit numeric `did` validation with `code=9074`: the check-in request is aligned with the official desktop protocol, and newly initiated Trae web authorization generates a 16-digit decimal `device_id` by default; existing accounts can re-authorize via web login, or paste the local Trae CN/TRAE SOLO CN client's `User/globalStorage/storage.json` directly in "Account pool → Settings → Trae check-in device ID (did)" (or `iCubeAuthInfo://icube-dc:<did>`; changes do not affect the refresh key of saved credentials; each device can check in only 1 account per day, and checking in a second account on the same device is blocked with `code=9095`) ([#19](https://github.com/yreidev/workbuddy2api-panel/issues/19)). See [Multi-platform upstream](multi-platform.md) and [Official client comparison](official-client.md).

## [1.16.0-beta.3] - 2026-12-05

Prerelease beta, backward-compatible with `1.16.0-beta.2`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.3`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Fixed

- Fixed an issue where, during long-context or chain-of-thought splitting, the upstream occasionally emitted only a stray DSML closing tag into the content, causing raw tags to mix into the client's session history or a turn to spin silently empty: a stray closing tag is now automatically stripped when there is visible content or a tool call, and when the whole reply has neither visible content nor a tool call it is finished as an upstream stream error (Responses returns `response.failed`, Anthropic returns `error`, non-streaming returns `502`) and written to request logs, without cooling down the account and with the client key count refunded ([#16](https://github.com/yreidev/workbuddy2api-panel/issues/16)). See [Gateway and account selection](gateway.md#原生工具调用标记还原).
- Fixed an issue in the panel's "Credits composition → Credits expiry distribution" where hovering over multi-batch credit packs caused the tooltip card to be clipped top and bottom by the list container, produce horizontal and vertical scrollbars and misalign the dual-axis cursors: the tooltip card is now mounted at the viewport level, supports automatic flipping at edges and automatically hides when scrolled out of view ([#17](https://github.com/yreidev/workbuddy2api-panel/issues/17)).

## [1.16.0-beta.2] - 2026-12-04

Prerelease beta, backward-compatible with `1.16.0-beta.1`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.2`; the fixed download link and `latest` still point to the most recent stable release. After switching the panel's update channel to `prerelease`, this version can be detected and installed with one-click update.

### Added

- For compatibility with clients such as Magpie that detect capabilities from generic fields, `/v1/models` now additionally returns `"modalities": {"input": ["text", "image"]}` for models that support image input, and additionally returns optional thinking levels as a `supported_reasoning_levels` array (omitting the off thinking level); existing fields such as `supports_images` and `reasoning_supported_efforts` are returned as before (#15). See [API reference](api.md).

### Fixed

- When cross-realm load balancing was enabled, unprefixed same-name models in `/v1/models` previously inherited the vision and thinking levels of the mainland edition entry, so clients could send image or specific-level requests based on that and be routed to a realm that does not support them; bare names now declare only capabilities shared by all selectable realms, and are explicitly marked text-only when any realm does not support images; to use a capability specific to a realm, choose the model with a `cn:`/`global:` prefix (#15).

## [1.16.0-beta.1] - 2026-12-03

Prerelease beta, backward-compatible with `1.15.3`; no configuration changes are needed after upgrading, and existing account credentials, API keys and log data are preserved as-is. The Docker image is pushed only with the full version tag `1.16.0-beta.1`; the fixed download link and `latest` still point to the most recent stable release. After switching the update channel to `prerelease` in "Configuration → Service" or "Version info" in the panel, this version can be detected and installed with one-click update.

### Added

- The panel's "Keys" page adds a read-only "Admin key" usage card: when `api_key` is configured or historical admin calls exist, it shows today's and cumulative request counts, known tokens and billed credits isolated by platform unit, with day boundaries at midnight Beijing time (without exposing the `api_key` plaintext); both admin and client keys support one-click navigation to `#/usage?key=...` to view details filtered by key (#13). See [Admin panel](panel.md).
- Trae mainland edition accounts (`traework:cn`/`traecode:cn`, dual channels of the same account check in only once) support daily automatic and manual check-in: they follow `schedule.checkin_enabled`, `checkin_hours`, `include_disabled_in_tasks` and "Check in all" for automatic execution, the panel's platform account bar offers "Trae one-click check-in", and cards and the bulk menu support per-account and bulk check-in; after a successful new claim, the account's official quota snapshot is automatically refreshed and temporary cooldown is lifted; check-in records are saved in `last_checkin` of `providers.json` and written to task logs (real-account online check-in and multi-day tiered credit behaviour await trial verification; Qoder is not integrated for now because the official service discontinued daily credits for free accounts on 2026-11-19 and device risk-control restrictions apply, #14). See [Multi-platform upstream](multi-platform.md) and [Official client comparison](official-client.md).

## [1.15.3] - 2026-12-03

Backward compatible with `1.15.2`. No configuration changes are needed after upgrading; existing account credentials, API keys, and log data are preserved as-is.

### Changed

- Qoder mainland and international edition client protocol versions synced to `1.1.104` (runtime `Bun/1.4.4`); international central-node discovery upgraded to the new API and now routes by region header; default endpoints for the international and mainland editions switched to `https://api.qoder.sh` and `https://gateway.qoder.com.cn` respectively. See [official client comparison](official-client.md) for details.
- Trae mainland edition desktop client version and build info synced to `3.4.28` (build `2.3.110868`). See [official client comparison](official-client.md) for details.

## [1.15.2] - 2026-11-29

Backward compatible with `1.15.1`. No configuration changes are needed after upgrading; existing account credentials, API keys, and log data are preserved as-is, and existing historical billing data returns to normal display without needing to be cleared.

### Fixed

- Fixed an issue in the panel's "Usage → Credit deduction history", platform cumulative billing, request logs, single-account liveness test, and account drawer where accumulated decimal charges showed floating-point tails (such as `181.52000000000004`) or extremely small charges were displayed in scientific notation, while preserving small-charge precision across platforms; also corrected the client key credits cap check near the threshold and the sorting of rows with equal credits (#12).

## [1.15.1] - 2026-11-26

Backward compatible with `1.15.0`. No configuration changes are needed after upgrading; existing account credentials, API keys, and log data are preserved as-is.

### Changed

- WorkBuddy international edition desktop client version and build info synced to `5.11.7` (bundled CLI `2.176.0`). See [official client comparison](official-client.md) for details.

### Fixed

- Fixed an issue where, when a WorkBuddy account's `accessToken` expired early but its local `expiresAt` had not yet passed, chat, web search, balance and check-in, reporting, and the model catalogue only returned an APISIX `401` HTML page without auto-renewing or exposing the real reason for the failure. The refresh token is now refreshed on demand with single-flight and retried once in place, so a valid token recovers transparently and is persisted to disk; if the refresh API returns `12153` (for example, the refresh token has been revoked by upstream), the reason is surfaced directly and the account is counted toward session-invalid disable. See [Gateway and account selection](gateway.md#错误分类与账号处置) and [Scheduled tasks](tasks.md#余额刷新) for details.
- Fixed issues when importing third-party (cockpit format) credentials: a missing `expires_at` was written as expiring one year later, second-level timestamps were mistakenly divided by 1000, and the `codebuddy.ai` domain was not recognized as the international edition.

## [1.15.0] - 2026-11-25

Backward compatible with `1.14.0`. No configuration changes are needed after upgrading; existing account credentials, API keys, and log data are preserved as-is.

### Added

- The panel desktop app now supports a collapsible grouped sidebar: the 11 views are grouped into "Core resources / Observability & statistics / Tasks & system", and clicking the top bar button or pressing `⌘B` (`Ctrl+B` on Windows / Linux) switches between full navigation and a compact icon bar while remembering the preference. See [Management panel](panel.md) for details.
- Added a global command palette to the panel: click "Quick jump" in the top bar or press `⌘K` (`Ctrl+K` on Windows / Linux) to fuzzy-search all pages in Chinese and English and run quick actions such as adding an account, refreshing balances, switching light/dark theme, collapsing the sidebar, and viewing Version info; select with the arrow keys and press Enter to jump straight there.
- JSON credential import in the account pool and `txt` import on the proxy page are now visual drag-and-drop upload areas that accept dropped files or click-to-select, with real-time file type validation.

### Changed

- Account pool multi-select, proxy pool multi-select, and unsaved changes on the configuration page are now unified into a floating bottom action bar that stays within reach while scrolling long lists or long forms and does not cause page jumps.
- The panel top bar now has a translucent frosted-glass style; sidebar navigation, page transitions, stat cards, and the usage / credits breakdown charts gained micro-interaction transitions and unified tooltips; all animations automatically follow the system's "Reduce motion" preference.

## [1.14.0] - 2026-11-25

Stable release summarizing all user-visible changes since `1.13.2`. Before upgrading from `1.13.x`, back up the entire data directory first (client keys are automatically migrated to the v2 format that supports multi-platform permissions; rolling back across formats requires stopping the service and restoring the backup first — see [Multi-platform upstream](multi-platform.md#文件升级与恢复)). Upgrading from `1.14.0-rc.1` / `1.14.0-rc.2` is backward compatible and requires no configuration changes. The Docker image provides both `linux/amd64` and `linux/arm64` architectures (`1.14.0`, `1.14`, `1`, `latest`).

### Added

- Multi-platform account integration (experimental): the panel can manage Trae Work mainland, Trae Code mainland, and Qoder mainland / international accounts in one place, with client keys authorized by product and region; the model catalogue, proxies, single-account liveness test, usage, and request logs can be viewed and attributed per platform. Existing WorkBuddy model names, API keys, and dedicated tasks continue to work. See [Multi-platform upstream](multi-platform.md) for details.
- Optional update channel (`panel.update_channel`, hot-applied): the default `stable` tracks stable releases only; in "Configuration → Service" or the "Version info" dialog you can switch with one click to `prerelease` to track `alpha` / `beta` / `rc` prereleases with one-click update; when upgrading directly to a stable release, "This update" automatically skips intermediate prerelease entries. See [Management panel](panel.md#更新提醒) and [Configuration reference](configuration.md) for details.
- The account pool now supports separate per-account per-minute Token caps for WorkBuddy mainland and international editions (`pool.max_tpm`, `pool.max_tpm_global`; unlimited by default, hot-applied when saved in the panel), and queue and 503 messages can clearly distinguish Token saturation. See [Configuration reference](configuration.md) for details.
- Docker images now include a `linux/arm64` build for dual-architecture support, along with a Linux one-click install script `scripts/install-linux.sh` and a systemd service template. See [Deployment guide](deployment.md) for details.

### Changed

- WorkBuddy international edition desktop client aligned to `5.11.4` (bundled CLI `2.176.0`); mainland and international desktop outbound requests now include client identity headers, and chat request bodies now include `cache_retention`, `extra_vars.harnessMetadata`, and the first-turn `extra_vars.initiator`. See [Official client alignment](official-client.md) for details.
- Trae mainland edition desktop client aligned to `3.4.24` (build `2.3.106768`); Qoder protocol version and runtime fingerprint aligned to `1.1.96` / `Bun/1.4.4`.
- Prerelease candidates and stable releases now have separate distribution artifacts: candidates only push a standalone prerelease Release and a full-version image tag, while stable releases advance Latest, the fixed download links, and the `latest` image tag.

### Fixed

- Fixed issues where hourly concurrent check-in / travel tasks and back-to-back keepalive easily hit upstream 429s, and where unbounded concurrent balance queries across the whole pool overwhelmed container DNS and caused timeouts: multiple task types in the same slot are now staggered in order, check-in and keepalive are rate-limited between accounts with bounded retries added (excluding 12153 and proxy connection errors), balance refresh is capped at 3 concurrent requests, and upstream billing maintenance retries also exclude proxy connection errors and active cancellations.
- Fixed an issue where, when the client compressed or rewrote history content without changing the message count, a whole-prefix cache miss caused by fewer input tokens was incorrectly reported as an upstream cache loss WARN; it is now logged as an expected INFO.
- Fixed an issue where saving partial configuration could overwrite `WB2A_*` environment variable overrides (including `WB2A_API_KEY`) back to stale disk values or empty values, and added concurrency protection between configuration writes and reads.
- Fixed API key rollback protection and recovery paths after cross-version upgrades, false directory sync errors when saving platform accounts and ledgers on Windows, and permission re-verification before queued resend plus redirect token-leak prevention for WorkBuddy and Qoder.
- Fixed issues where Qoder automatic device identity refresh through a proxy failed and exposed the raw proxy address, SDK caches were read across regions, tokens were not renewed during long queues, and concurrent cancellation of quota queries polluted the cache. See [Qoder device identity](qoder-device-identity.md) for details.
- Fixed issues where Trae Work pre-stream failures were misjudged as HTTP 200 empty streams or caused duplicate billing, internal billing fields leaked in all three protocols, Trae local callback conflicts occurred and listeners were not released on shutdown, and in-place recovery under refresh protection failed and deleting a group did not remove its platform accounts together.
- Fixed panel request logs truncating `credits` on desktop, bare model names being allowed in the platform's "unsupported models" list, the proxy page undercounting platform accounts without a bound proxy, zero-value platform quota timestamps, and priority decimal validation; improved the historical cumulative usage table and cache sync.

## [1.14.0-rc.2] - 2026-11-24

Candidate release update, backward compatible with `1.14.0-rc.1`, no configuration changes required. The Docker image now provides dual-architecture `linux/amd64` and `linux/arm64` tags for `1.14.0-rc.2`; the fixed download links and `latest` still point to the most recent stable release.

### Added

- Docker images now include a `linux/arm64` build, making image deployment easy on ARM64 NAS devices; also provides a Linux one-click install script `scripts/install-linux.sh` and a systemd service template. See [Deployment guide](deployment.md) for details.
- The account pool now supports separate per-account per-minute Token caps for WorkBuddy mainland and international editions (`pool.max_tpm`, `pool.max_tpm_global`; unlimited by default, hot-applied when saved in the panel), and queue and 503 messages can clearly distinguish Token saturation. See [Configuration reference](configuration.md) for details.

### Changed

- WorkBuddy international edition desktop client aligned to `5.11.4` (bundled CLI `2.176.0`); mainland and international desktop outbound requests now include client identity headers, and chat request bodies now include `cache_retention`, `extra_vars.harnessMetadata`, and the first-turn `extra_vars.initiator`. See [Official client alignment](official-client.md) for details.
- Qoder protocol version and runtime fingerprint synced to the official `1.1.96` / `Bun/1.4.4`.

### Fixed

- Fixed an issue where Qoder automatic device identity refresh through a proxy could expose the raw proxy address, fail to report proxy status, and penalize healthy accounts in the same region; SDK caches are now persisted separately for mainland / international to avoid cross-region reads causing proxy mode to be misjudged and falling back offline. See [Qoder device identity](qoder-device-identity.md) for details.
- Fixed an issue where Trae Work pre-stream failures were misjudged as HTTP 200 empty streams by billing lookups or triggered duplicate billing across multiple accounts, and filtered internal billing fields leaked in the three protocols' responses; fixed Trae local authorization callback duplicate-login conflicts and listeners not released on shutdown.
- Fixed issues where in-place recovery with a new `refresh_token` or Qoder `PAT` was impossible under refresh protection, re-import was blocked when the old bound proxy had been deleted, Qoder long-queue tokens were not renewed near expiry, and concurrent cancellation of quota queries polluted the cache; deleting an account group now also removes the platform accounts in it, and the proxy overview and request logs now include platform account egress and proxy names consistently.
- Fixed issues where panel request logs on desktop mistakenly truncated `credits` to `s`, the platform's "unsupported models" allowed invalid bare model names, "account-only proxies" on the proxy settings page undercounted platform accounts without a bound proxy, platform quota zero-value time displayed abnormally, and priority accepted decimals; the historical cumulative usage table now includes account and API key columns and improved cache sync.

## [1.14.0-rc.1] - 2026-11-19

This release is for limited trial. Back up the entire data directory before upgrading, especially for instances that previously used a development build to connect other platforms. Platform accounts and the usage ledger must be backed up and restored together. See [Multi-platform upstream](multi-platform.md#文件升级与恢复) for details.

### Added

- The panel can manage Trae Work mainland, Trae Code mainland, and Qoder mainland / international accounts. Client keys can be restricted by product and region, and the model catalogue, proxies, liveness test, and request logs can be viewed per platform. Existing WorkBuddy model names and API key settings continue to work.
- Request logs and the usage page distinguish known costs, confirmed zero costs, and costs not yet settled. Trae Work mainland per-request costs have been verified against real charges; actual per-request deductions for Trae Code and Qoder are still to be confirmed.
- Qoder mainland and international are both experimental integrations. Recently, mainland generation has been encountering resource queues, and the international catalogue has no enabled models. For the trial scope and verified capabilities of each channel, see [Real account verification checklist](multi-platform.md#真实账号验收待办).

### Fixed

- After the API key file is upgraded, the panel blocks incompatible manual rollbacks. If one-click update fails to start, the old panel can restore the management entry, and revoked client keys remain invalid. After manually restoring v1 and continuing to use it, you can upgrade again, retaining the first backup and the key counts from this migration.
- WorkBuddy and Qoder re-verify permissions before queued resend; platform HTTP requests abort on redirects to protect account tokens.
- Fixed an issue on Windows where saving platform accounts, refreshing credentials, and migrating the ledger could still report a directory sync failure after the file had already been replaced.
- Candidate releases use a standalone Release and a full-version image tag. The fixed download links and Docker's `latest` continue to point to the most recent stable build.

## [1.13.2] - 2026-11-14

Upgrade note: backward compatible, no configuration changes needed.

### Fixed

- When the system prompt of a client such as DeepSeek contains `workspace root`, upstream may reject it with `400 / 11-128`: with fingerprint redaction enabled, this phrase in system / developer messages is rewritten to `root of the workspace`, reducing the resulting rejections and system prompt downgrades; the phrase is left as-is in user, assistant and tool messages as well as tool call arguments.

## [1.13.1] - 2026-11-04

On some setups the "Models and Tiers" page fails entirely with "childNodes is not supported" as soon as it opens; this release works around the component-library code that throws this error. When a page fails entirely, copyable error details are now shown directly, so reporting a problem no longer needs a screenshot.

Upgrade note: backward compatible, no configuration changes needed.

### Changed

- When a page fails entirely, list the version, page, browser, error and stack trace: click "Copy error info" and paste the whole thing into an issue, no screenshot or browser devtools needed; click "Retry" to reload the page while the sidebar keeps working.

### Fixed

- On some setups the "Models and Tiers" page fails entirely with "childNodes is not supported": the model dropdowns for model routing, hidden models, account details and client keys now filter by input inside the panel itself instead of using the component-library code that throws this error.
- When the model catalogue of an international edition enterprise account falls back to the enterprise API, a model listed twice was passed through as-is to the model page and `/v1/models`, leaving the model table short of rows and freezing the page on any filter click; now each model is kept only once.
- When fetching the model catalogue for an international edition personal account fails, a warning with the reason is now recorded in the runtime logs; previously nothing was logged at all.

## [1.13.0] - 2026-11-01

Accounts can now be grouped and given priorities: primary accounts are used first, backups only when all of those are busy; client keys can be limited to accounts in certain groups. Models that upstream says this kind of account cannot use (`11158`) are now blocked for good, instead of being hit again every few hours.

Upgrade note: backward compatible. Account priorities default to 0, so without groups or priorities nothing changes; models that were being avoided because of `11158` in 1.12.0 and earlier move straight into the account's "Excluded models" list after upgrading.

### Added

- Account groups: create, rename, annotate and delete groups at the bottom of the account pool page; an account can belong to several groups. Assign accounts in account details, or select multiple and use "Bulk actions → Add to group / Remove from group"; the account pool can be filtered by group.
- Client keys can select account groups: requests using the key only use accounts in those groups, returning 503 when no account in the groups can take them (`gateway_hint` starts with `key_groups`) without borrowing other accounts; leaving it unchecked means no restriction. See [Gateway and account selection](gateway.md#选号策略).
- Account priority: set in account details, 0–99, lower values are used first, default 0; can be set in bulk after multi-selecting. Account selection only picks from the highest-priority layer that can take the request right now, falling to the next layer only when that layer is busy, cooling down or unable to accept; once a primary account frees up, conversations return to it.
- Each account has an "Excluded models" list: account selection never assigns these models to it. Models are added automatically when upstream returns `11158`, and can be added manually in account details (supports `*` wildcards), or added and removed in bulk after multi-selecting. See [Management panel](panel.md).

### Changed

- When upstream returns `11158` (this kind of account cannot use this model), that model is blocked for the account until you click × in account details to clear it, or run a liveness test for that specific model and it passes; previously it was avoided for 6 hours and then retried. `11102` is unchanged.
- The proxy page no longer calls the proxy pool a "group of accounts", to avoid confusion with account groups.

### Fixed

- Automatic model selection for liveness tests could pick a model the account cannot use (for example an international edition free account picking deepseek), recording a failure even though the account itself was fine. It now skips models on the account's excluded list, and if upstream rejects one, retries with the next cheapest, at most 2 switches.

## [1.12.0] - 2026-11-01

You can now cap how many requests each account takes per minute; selecting accounts in the account pool allows bulk liveness testing, pausing, unfreezing, disabling and removing. Also fixed the model catalogue staying empty when it could not be fetched at startup.

Upgrade note: backward compatible. The per-account per-minute request cap defaults to unlimited, so leaving it unset behaves as before and existing configurations need no changes.

### Added

- Per-account per-minute request cap: `pool.max_rpm` applies to the mainland edition and `pool.max_rpm_global` to the international edition, default `0` unlimited. Counted over the last 60 seconds; an account at its cap is treated as busy just like one with all slots in flight: another account is tried, and when every available account is busy the request queues for up to `pool.in_flight_wait`, returning 503 when the wait is used up, with the error stating that the per-minute request cap was reached (`gateway_hint` starts with `rpm_full`). Configurable in the panel under "Config → Account pool and traffic governance"; takes effect on save. See [Gateway and account selection](gateway.md#选号策略).
- Selecting accounts in the account pool now offers "Bulk actions": liveness test, pause account selection, resume account selection, unfreeze, disable, remove, executed account by account, with a summary of how many succeeded and failed and the reasons for failures; disable and remove ask for confirmation first. To clear restricted accounts: click "Disabled" to filter them, select all, then "Bulk actions → Remove". See [Management panel](panel.md).

### Changed

- The description of "Config → Account pool and traffic governance → Cross-realm load balancing" is now plainer: when enabled, `/v1/models` also lists model names without the `cn:` / `global:` prefix, and requests using those names select accounts from both the mainland and international editions; prefixed names still go only to that realm.
- "N accounts with all slots in flight" at the top of the account pool is now "N accounts at capacity", counting accounts at their per-minute request cap as well.

### Fixed

- If the model catalogue could not be fetched at startup (no usable accounts, upstream error), it used to wait until someone called `/v1/models` or opened the model page to retry: during that time, with cross-realm load balancing enabled, unprefixed model names all fell to the mainland edition (staying at 503 with no mainland accounts), and the credits floor could not tell whether a model charges credits. Realms not yet fetched are now retried every minute, and fetched ones refresh every 30 minutes.

## [1.11.0] - 2026-11-01

Each account can now use its own proxy: bind an account to a proxy pool, the pool assigns one proxy for it to stick with, and the account connects to the official service from that proxy's IP instead of all accounts crowding behind the server's single IP. A broken or expired proxy only stops the accounts bound to it; after a while they are rebound automatically and never fall back to the server IP.

Upgrade note: backward compatible. Without creating a proxy pool, behaviour is as before: accounts use the proxy from the environment variable or connect directly; even with a pool, only bound accounts use a proxy and existing accounts are not added automatically.

### Added

- New "Proxies" page in the panel: create proxy pools (groups of accounts), import proxies by bulk paste or txt upload with a preview of which lines are unrecognised and which duplicate existing ones before importing; export a password-protected backup, set expiry times, and test, edit or delete individual proxies. See [Per-account proxy and proxy pool](proxy.md).
- An account bound to a pool gets one proxy fixed to it, chosen as the one with the fewest bound accounts; a single account can also be pointed at a proxy directly. The mainland and international editions can each have a default pool that newly logged-in or imported accounts join automatically. A pool can cap how many accounts each proxy takes; when full, new accounts wait and are assigned automatically once a proxy is added or the cap is raised.
- Binding entry points: select accounts in the account pool and click "Bind proxy" (bind to pool, assign individually, unbind), rebind in account details, or use "Rebalance" on a pool card in the Proxies page; choose a pool when adding an account so the login request itself goes through the assigned proxy; a pool can also be chosen when importing credentials, credentials containing `proxy_url` are recognised as using that proxy, and exported credentials carry it too.
- Automatic proxy checks: by default, connect to the official entry point through each proxy every 5 minutes to test reachability and latency, and look up the egress IP through the proxy every hour (ip-api.com first, then ipify; the addresses are configurable), flagging proxies with duplicate egress, the same IP as the server, or a changed IP.
- When a proxy cannot be reached, fails checks or expires, accounts bound to it are paused from account selection without being penalised, and requests move to other accounts; the account pool gains a "Paused due to proxy" column and the card states the reason. If a proxy stays unavailable for more than 30 minutes and a working proxy exists in the same pool, accounts are rebound automatically. Reminders appear on the Proxies and account pool pages 3 days before expiry.
- "Account proxies only" switch (off by default): when on, accounts without a bound proxy take no requests and run no scheduled tasks.
- Account cards, tables and details show the proxy and egress IP an account uses; request logs gain the proxy name and can be searched by proxy name.
- The check-in, credit lookup, trial claim and command-line login tools also use each account's proxy; `login.sh` accepts `--pool=<pool name>` to choose a pool.

### Changed

- Restriction wave pauses and WAF blocks are now counted per egress: when the restricted accounts all share one egress, only accounts on that egress are paused; without proxy pools behaviour is as before.
- For accounts bound to a proxy, resending through an HTTPDNS address or backup IP after a mainland edition main entry point error also goes through the account's proxy, no longer leaving from the server IP.

## [1.10.0] - 2026-10-31

Every account can now be liveness-tested: send the shortest real conversation to see whether it works right now; accounts in rate-limit cooldown or with a tripped breaker are tested automatically every 30 minutes and recover early if the test passes, instead of waiting out the cooldown.

Upgrade note: scheduled liveness tests are on by default and start running automatically after upgrading. They only test accounts as a whole that are in rate-limit cooldown or have a tripped breaker, but they do send a real conversation and may spend a few credits; turn them off in "Config → Scheduled tasks" or set `schedule.liveness_enabled: false` if you do not want them. Everything else is backward compatible and existing configurations need no changes.

### Added

- Account liveness test: "Liveness test" on account cards, tables and details sends the account a minimal real conversation ("hi") through the same path as real requests, just without switching accounts. The model in the dialog defaults to the one with the lowest credit multiplier in the account's catalogue and can be changed for the test; the result shows whether it passed, time to first token and total time, credits charged, failure reason and upstream reply. "Test all" in the account pool tests every account not manually disabled in the background. Cards, tables and details show the last liveness test and it survives restarts. See [Liveness test](panel.md#测活).
- Scheduled liveness tests (`schedule.liveness_enabled`, `schedule.liveness_minutes`, on by default, every 30 minutes): only test accounts as a whole that are in rate-limit cooldown, have a tripped breaker, or are demoted after consecutive failures; accounts with insufficient balance, paused by a restriction wave, rate-limited on only one model, disabled, or paused from account selection are not tested.
- A passing test clears the account's cooldown and breaker early, and also clears disables added automatically by the gateway; manual disables, paused account selection and whole-realm restriction wave pauses are left alone. A failing test is handled like a real request, but a manually disabled account is never changed to a gateway-auto-disabled one, and an already disabled account returning `11140` again does not trigger a whole-realm restriction wave pause.
- Liveness tests are recorded in request logs (the key column reads "Liveness test") and in the account's usage (called "Liveness test" in the usage page's per-key breakdown), and do not count towards any client key's usage.

## [1.9.1] - 2026-10-31

### Removed

- Removed the "Enterprise session switch" added in 1.9.0: accounts whose tokens carry this marker actually still earn points for consecutive check-ins, growth tasks and Cat Travel as usual, yet 1.9.0 skipped their activity reporting, consecutive check-ins, travel, night owl and growth tasks. The "Enterprise session switch" label on accounts is removed as well.

## [1.9.0] - 2026-10-31

Picked up the last batch of changes from the original linguo2625469 before it stopped being updated (see [Sync log](upstream.md#停更前最后一批)): Claude Code's built-in web search works out of the box, and Codex can search through the gateway's MCP server; added credit earnings ledger, account notes, hidden models, outbound proxy and DNS, and cross-realm "mainland edition first"; upstream capacity queuing now waits for a slot before sending, like the official client. Outbound requests now match international edition desktop 5.9.4, and the credit and check-in requests now use the shape the official client actually sends.

Upgrade note: deployments that already set proxy variables such as `HTTPS_PROXY`, `HTTP_PROXY`, or `ALL_PROXY` in the environment will start routing requests to the official servers through the proxy after upgrading; to opt out, remove these variables or exclude with `NO_PROXY`. Everything else is backward compatible; existing configs need no changes.

### Added

- Web search: Claude Code's built-in WebSearch works with no configuration; new MCP endpoint `/mcp` (with a single `web_search` tool), so Codex can search the web once hooked up per the README; `/v1/search/messages` can also be called directly. Account selection and account switching work the same as for chat, and the client key counts one request per search. The panel key's "How to connect" section includes a Codex config snippet. Whether a search deducts upstream credits has not been tested yet. See [Web search](api.md#联网搜索).
- New "Credit earnings" page in the panel: every credit earned from check-in, growth task rewards, credit compensation, Cat Travel, newbie gift pack, and consecutive check-in redemption is recorded individually and can be queried by time, account, and source. Retention is set in "Config → Log retention" (`logging.credit_log_*`, defaults to keep forever). Credits claimed before upgrading have no records.
- Account notes: write a short note for an account in the account details; stored on the gateway, and account names show the note first on every page.
- Hidden models (`models.hidden`): add them under "Models & tiers → Hidden models"; `/v1/models` omits them, and calling one by name returns 400 `model_unavailable`. See [Hidden models](api.md#隐藏模型).
- Added a "Status" column to the models page: shows whether each model is currently usable based on model locks and the latest real request, for both realms, with the reason on hover.
- Outbound proxy: requests to the official servers read `HTTPS_PROXY`, `HTTP_PROXY`, `ALL_PROXY`, and `NO_PROXY` just like the official client, supporting http, https, and socks5 proxies; when going through a proxy, the TLS handshake fingerprint is still spoofed. See [Outbound proxy](configuration.md#出站代理).
- Outbound DNS can be specified: `dns_servers` (environment variable `WB2A_DNS`), for environments without `/etc/resolv.conf`; requires a restart.
- `pool.cross_realm` gains a `cn_first` option (mainland edition first): if the mainland edition has an account that can take the request right now, only the mainland edition is used; otherwise the international edition is used. An old config value of `true` is read as `merge` (merged pool). Selectable in the panel under "Config → Account pool & traffic governance"; see [Cross-realm load balancing](gateway.md#跨域负载均衡).
- Detect accounts with "enterprise switched session" (personal accounts logged in while the browser was in an enterprise workspace): growth tasks, consecutive check-in, and travel do not earn points even if performed, so the gateway skips them, marks the account, and prompts to log in again.

### Changed

- When upstream returns `6020` (capacity queuing), queue on the same account and resend once a slot is available, like the official client, waiting at most `pool.in_flight_wait` (default 30 seconds), and return 503 if it doesn't come up in time; on `6022` (this account's queue is full), switch to the next account.
- Growth task scheduling and "Run all pending" now also claim rewards that are already earned but unclaimed, including tasks lit up by real usage; "Complete all" also claims them first when it encounters such tasks.
- Credit pack expiry times now follow the official client and depend on pack type: subscription and trial packs that refresh on a cycle use the refresh time, so they no longer show as expiring years later; expiry reminders and near-expiry weighting use the same rule.
- Outbound requests now match international edition desktop 5.9.4: the international edition sends `5.9.4` / CLI `2.165.0` as UA and `X-IDE-Version`, and chat in both realms carries `X-Agent-Runtime`.
- Credit queries, check-in, and enterprise usage are now sent with the request shape the official backend service actually uses (UA `axios/1.16.1`, no longer sending `X-Requested-With`, `X-Product`, or `X-Department-Info`); the UA for international edition backend requests and refresh tokens is now `workbuddy-ai/<version> workbuddy-ai/<version> CLI/<version>`. Credit queries follow the new official version: pure free accounts on the mainland edition no longer query paid packs, and paid packs now include the BuddyOne membership. See [Official client comparison](official-client.md).
- The `Accept-Language` for growth centre endpoints is now set to `zh-CN`, matching the official site.
- In the credit compensation dialog, items with less than 48 hours until the claim deadline are shown in red with the remaining hours stated.

### Fixed

- When department quota or enterprise resource pack is exhausted (`14022`, `14023`), treat it as insufficient balance and cool down until 04:00 the next day; previously it was handled as an ordinary error and switched accounts.
- After a cooldown expires, the account status no longer keeps showing the expired cooldown reason.
- Model-level quota errors now show both the gateway retry time and the upstream recovery time, and the countdown follows the gateway.
- Only one refresh token request is sent per account at a time; when a refresh returns `12153`, retry with a token refreshed by another process from the credentials file.
- When the upstream queue is full (`6021`), do not penalize or switch the account; return 503 directly.
- Model permission denied (`11158`) is avoided per account; when no selectable account has permission, return 400 `model_unavailable`, and the panel shows "model unavailable".
- Reasoning fragments (`reasoning_text`) in messages are stripped before sending upstream to avoid `11101`.
- When cache hits are 0 and misses are very small, infer hits from the prompt instead of falsely reporting the whole prompt as missed.
- Log a WARN line when fetching the mainland edition model catalogue fails.

## [1.8.0] - 2026-10-28

Outbound requests are aligned once more with the new official desktop versions (mainland edition 5.9.3, international edition 5.8.4): version numbers, link and risk control request headers all follow, and the TLS handshake is now spoofed to the official client fingerprint by default, making the whole thing harder to identify by client characteristics. All changes are backward compatible; no config changes are needed to upgrade.

### Added

- Outbound TLS handshakes now spoof the official desktop client's handshake fingerprint by default, reducing the chance of being identified by handshake characteristics. New config item `upstream.tls_fingerprint` (on by default, environment variable `WB2A_TLS_FINGERPRINT`); turning it off falls back to the old standard-library handshake. Changes take effect after a restart and apply to new connections. See [Configuration](configuration.md).

### Changed

- Outbound version numbers and request headers now match the new official desktop versions: the mainland edition sends User-Agent and `X-IDE-Version` as `5.9.3` / CLI `2.165.0`, the international edition as `5.8.4` / CLI `2.161.0`, and mainland edition chat now also sends `X-Agent-Runtime`. They can still be overridden with `upstream.client_version` / `upstream.cli_version` if needed. See [Official client comparison](official-client.md).
- Chat now includes the `Accept` and `X-Stainless-*` headers the OpenAI SDK sends, matching the official desktop's built-in runtime environment.
- Chat also carries the device risk control header `X-Device-Token`, but only when `upstream.device_token` (or `device_token` in the credentials file) is set; it is omitted otherwise. See [Configuration](configuration.md).
- Chat with cloud / paid experts now includes the content moderation header `X-Moderation-Type`, matching the official client; ordinary chat is unaffected.
- The `X-Private-Data` judgment (whether upstream may use conversations for model optimization) is adjusted per the new official version: it still sends "not allowed" by default; when `upstream.model_optimization` is on, personal accounts send "allowed" while enterprise accounts still send "not allowed". See [Configuration](configuration.md).

### Fixed

- `WorkBuddy_Valorant` (Valorant bead art expert) task: tested on a real account on 2026-10-28; after searching by name it can be summoned, chatted with, and lit up, so the previous "may require the official client" tentative notice was removed.

## [1.7.0] - 2026-10-28

Added log retention: request logs, task logs, system logs, and usage stats each get a retention period in days, and runtime logs can query history by time range. When all accounts eligible for a request are at their in-flight limit, the request now queues for a free slot instead of immediately returning 503. Conversations where the client sent no session id now keep using the original upstream session id after switching accounts. `WorkBuddy_Valorant` now searches for the expert by name, matching the official expert page.

### Added

- Log retention: request logs, task logs, system logs, and usage stats each have a retention period in days, changed in the new "Log retention" group on the config page and taking effect on save. Task logs and system logs are written daily into `runtime-logs/` in the data directory, retained for 30 days by default with size caps of 20 MiB and 50 MiB respectively, and can be turned off separately; usage stats are kept forever by default. Each card shows the current file count, size, and earliest date, and can be cleared with one click (with a confirmation prompt). See [Log retention](configuration.md#日志留存).
- The runtime logs page gains a "History" view: query task and system logs from the retention files on disk by time range (today, last 7 days, custom, etc.), with the same channel, level, and keyword filters, up to 5000 lines at a time, with dates shown on lines not from today. "Live" still shows the latest 500 lines.
- Queue when all accounts are full (`pool.in_flight_wait`, default 30 seconds): when every account eligible for the request is healthy but at its in-flight limit, the request waits for one of them to free a slot before forwarding, for at most this long in total per request, and the waiting time does not count toward account-switch attempts. Only when the wait is exhausted with no slot available does it return 503, with an error message saying all accounts are busy (`all accounts are busy`). Accounts in cooldown, disabled, paused, or blocked by a model-level cooldown or credit floor do not queue and still fail immediately; set to `0` to revert to the old behavior. Changeable in the panel under "Config → Account pool & traffic governance", taking effect on save; see [Gateway & account selection](gateway.md#选号策略).

### Changed

- When the client sends no `conversation_id`, account-switch retries and continued chats on another account now keep using the conversation's original `X-Conversation-ID` instead of each account using its own. A 2026-10-28 test found that `glm-5.3-flash` cache follows the session id, not the account: the same id switched to another account hit 4/4 times, while a new id missed all 12 times. The 1.6.0 notes said it "needs the same account and the same session id to hit"; the account half was wrong. Conversations started before upgrading continue to use the session id recorded by 1.6.0. See [Session stickiness](gateway.md#会话粘性).
- In the INFO log for "large prefix miss", the account-switch reason now reads "some models cache per account" (previously "upstream caches per account").
- The four `expert_use_*` tasks have been lit up on real accounts, so when progress does not move after a run, the notice "this task may require the official client" is no longer shown.
- The request log archive toggle, retention days, and size cap now take effect on save without a restart. "Record call source" moved from "Upstream & advanced" to "Log retention → Request logs".
- Setting `logging.request_retention_days` to `0` now means keep forever (still subject to the size cap). Previously `0` fell back to 7 days; if your config has `0`, old files will no longer be deleted by age after upgrading, so change it to `7` to keep the 7-day behavior.
- After turning off request archiving, existing files are still deleted when they reach the retention period; previously old files were kept indefinitely once it was off.
- The data directory now has a `runtime-logs/` folder; include it in backups. See [Deployment](deployment.md).

### Fixed

- `WorkBuddy_Valorant` could not be completed: 1.6.0 looked for "Valorant bead art expert" in the first 5 pages of the expert list and did not find it. It now searches the expert page by name and reports a search event as the official desktop 5.9.3 does, then summons and chats; if not found, it does nothing and does not summon another expert. Whether it can be lit up after the change has not been verified on a real account yet. See [Tasks](tasks.md).
- When the expert list endpoint returns `items`, the gateway previously only recognized `experts` and read it as an empty list; it now reads `items` first, matching the official client.

## [1.6.0] - 2026-10-28

The task centre now covers the official new “Try a specialist” tasks. For conversations where the client does not send a session ID, the upstream session ID stays the same from the first turn onward, and continues to be used across gateway restarts and account switches back and forth; models like `glm-5.3-flash`, which only hit the cache with the same account and the same session ID, no longer recompute the whole segment because the gateway changed the ID.

### Added

- The task centre and “One-click complete” support the 5 official “Try a specialist” tasks newly launched in 2026-10 (`WorkBuddy_Valorant` and four `expert_use_*`): the gateway finds the matching specialist, summons it, and holds one real conversation. These tasks have not yet been completed on a real account; if progress does not move after running, the panel will note that the official client may be required. The follow-official-account tasks in the same batch must be done in WeChat, which the panel cannot do. See [Tasks](tasks.md).
- The gateway records the 3 most recently used accounts for each conversation. When a sticky binding expires, the current account is unusable, or it retries on another account, it returns to these accounts first, which still hold the prefix cache for the conversation. See [Session stickiness](gateway.md#会话粘性).

### Changed

- When the client sends no `conversation_id`, the outbound `X-Conversation-ID` is fixed from the first turn and stays the same for the whole conversation. Previously it changed on the second turn, so `glm-5.3-flash` missed the whole prefix on the second turn. Requests whose opening (system prompt and first message) is identical share one session ID on the same account for the first turn, and split once the replies differ on the second turn.
- Session ID records and the accounts used by each conversation are stored in `sessions.json` in the same directory as `state_file`, with an extra copy in Upstash when configured, kept for 7 days and reused after a gateway restart. Docker deployments that already mount the data directory as a volume need no changes; include this file in backups. See [Deployment](deployment.md).
- The “large prefix miss” log now compares each conversation against its previous turn: if the model changed, the account changed, the session ID changed, or the client compacted the history, it logs at INFO and states the reason; only when the account and session ID are unchanged and it still misses does it log at WARN, including how long since the previous turn. Previously, as long as the model had hit once, any later full-prefix miss logged at WARN, making it impossible to tell an account switch from the upstream not keeping the cache.

### Fixed

- Clicking “One-click complete” on a single task now accepts the task first. The upstream does not record progress for unaccepted tasks; previously only the task centre queue and the bulk “One-click complete auto tasks” accepted first.

## [1.5.1] - 2026-10-24

Checked login against the official CLI 2.174.0 newly published on npm: the login and refresh token endpoints have not changed, so the gateway does not need to follow. Also fixed two places where it differed from the official client.

### Fixed

- When adding an account, if the upstream rejects login with “seat full / authorization expired / trial expired” (`12005` / `11212` / `11216`), the panel shows the reason and the upstream message directly, for example “Login rejected: seat full (code=12005): …”. Previously it only showed `http_error: upstream 403`, so the reason was unclear. Other login request errors now also include the upstream business code and message.
- When importing credentials in the official client format, the expiry time is now interpreted as milliseconds: the official client stores milliseconds, but it used to be treated as seconds, so the gateway always thought the token had plenty of time left and never refreshed it; once the token actually expired, every conversation on that account returned 401. Credentials written by the gateway's own login and refresh are unaffected.

## [1.5.0] - 2026-10-24

When the upstream puts accounts in one realm through a restriction wave in bulk, the gateway pauses that realm instead of feeding the remaining accounts into risk control one by one; accounts restricted with 11140 are prompted to appeal through the official channel. Channel fingerprint cleaning now covers more common client prompts. The account pool defaults to cards on wide screens; request logs and runtime logs are split into two pages, and failed requests show the reason directly.

### Added

- Restriction-wave pause: when 2 accounts in the same realm are restricted by the upstream with `11140` “abnormal account behaviour” within 15 minutes, the remaining accounts in that realm are paused for 30 minutes, shown as “Paused by risk control” in the account pool, and resume automatically when the time is up; clicking “Unfreeze” restores a single account early. The other realm remains usable as usual. The threshold, counting window, and pause duration can be changed on the configuration page under “Account pool and traffic governance”; set the threshold to `0` to disable. See [Gateway and account selection](gateway.md#错误分类与账号处置).
- Request logs show failure reasons: failed requests get an extra “Reason” column containing the error message returned to the client (the upstream error frame if the stream failed midway), up to 200 characters, with hover for the full text and support in the search box; it is saved in archives as well.
- Channel fingerprint cleaning now recognises several more kinds of content blocked by the upstream with `code 11-128`, applied in system prompt, user, assistant, and tool messages:
  - Self-introduction sentences like “You are … powered by / built on / created by …” are replaced whole with a neutral sentence;
  - DeepSeek prompts;
  - Identity sentences from the OhMyOpenCode plugin.

### Changed

- “Request logs” is split out of the “Runtime logs” page into its own sidebar entry. “Runtime logs” now holds only gateway system and task logs, and per-call traffic lines are no longer written there (the terminal and `docker logs` still print them as usual): previously the three log types shared the latest 500 lines, so with heavy traffic check-in results and alerts were quickly pushed out. The channel filter is now “All / Tasks / System”, and old “Conversation” channel links redirect to request logs.
- The account pool defaults to card view on wide screens, with as many columns as fit; cards in cooldown have an orange outline and disabled cards a red outline, cooldown reasons and rate-limited models are listed separately, and clicking the arrow in the top-right corner of a card opens details. The row with the search box lets you switch back to the table view, with the choice remembered in this browser; the card view sorts via the adjacent dropdown, so sorting now works on mobile too.
- For accounts disabled by `11140`, the reason changes from “Log in again” to “Appeal through the official channel”: the token on such accounts is valid, and logging in again generally does not lift the restriction.
- Hover tips in the panel (credits, rate-limit unblock time, User-Agent, credits breakdown segments, etc.) no longer use the browser's native small-text tooltips, but custom tooltips matching the panel colours that fade in after a short hover and also appear when focused with the keyboard Tab key; the background colour of code, key, and log boxes now consistently follows the light / dark theme.

## [1.4.0] - 2026-10-21

The panel now has a favicon.

### Added

- The panel now has a favicon, recognisable in browser tabs and on mobile home screens.

### Changed

- Open-source licence updated, see the repository's [NOTICE](https://github.com/yreidev/workbuddy2api-panel/blob/main/NOTICE); release packages and Docker images include the licence files, and the “Version info” window lists the licence and source code URL.

## [1.3.0] - 2026-10-21

You can now issue client keys to others: each key has its own expiry, usage, and model limits, with usage counted per key. When the Base URL has an extra `/v1`, clients can now see directly how to fix it.

### Added

- The panel adds a “Keys” page for managing [client keys](api.md#客户端密钥): to share access, create one and send it instead of handing out `api_key`.
  - Client keys can only call `/v1/*` and cannot log in to the panel. `api_key` is now called the admin key and still logs in to the panel and calls all endpoints, unaffected by the restrictions below.
  - Each key can be disabled, given an expiry time, per-day (reset at 00:00 Beijing time) and total request / token / credits limits, and a model whitelist.
  - The whitelist matches the model name actually sent upstream after model routing rewrites it, supporting only the `*` wildcard; `/v1/models` lists only permitted models.
  - The raw key can be copied at any time and regenerated; “How to connect” shows how to fill it in for each client.
- Blocked requests return errors in the entry protocol's format with the reason:
  - Disabled, expired, or deleted keys return 401;
  - Models outside the whitelist return 403;
  - Reaching a limit returns 429 with `X-Should-Retry: false` so SDKs do not retry automatically, and the daily limit also carries a `Retry-After` until 00:00.
- Request counts include only successful requests: requests that had no available account or failed upstream are refunded afterwards, so client auto-retries do not burn through the quota when the account pool has problems.
- Usage statistics gain a key dimension:
  - The usage page adds a “By key” breakdown and can filter by key, with the whole page counting only that key's requests;
  - Request logs add a “Key” column, and search also matches key names;
  - Data from before 1.3.0 is shown as “Unattributed”.
- Once any client key has been created, `/v1/*` requires a valid key, even when `api_key` is empty, so the whitelist and limits cannot simply be bypassed. When `api_key` is empty anyone can open the panel and see raw keys, and the “Keys” page reminds you to set an admin key first.
- Keys are stored in `api_keys.json` (`0600`) in the data directory; remember to include it in backups.

### Fixed

- When a request arrives at `/v1/v1/...` (the client adds `/v1` itself and the Base URL also includes `/v1`), the gateway returns 400 with the message “Do not include /v1 in the Base URL”. Previously it returned 404, and Claude Code treats any 404 as the selected model not existing or lacking permission, hiding the misconfigured URL. The Claude Code path returns errors in Anthropic format, other entries in OpenAI format; such requests skip key validation and are not sent upstream.

## [1.2.1] - 2026-10-20

Upstream errors are reclassified according to the official client's error code table, so the international edition deepseek no longer stops the whole account for ten minutes after a single “model busy”; compressed request bodies from clients are now handled properly too.

### Changed

- Upstream errors now check the business code first, then the status code and message, with the code table and classification following the official client (the built-in CLI error code enum); see the comparison in [Official client comparison · Error codes](official-client.md#错误码):
  - When `14003` “model busy” and per-second / per-minute limits (`6001` `6002` `6005` `6006`) come without a reset time, only that account's model is cooled down for about 30 seconds, and the request retries on another account immediately. Previously these fell into the generic 429, cooling the entire account for about 10 minutes: in production on 10-20, two international edition accounts each hit 14003 once and both stopped completely. When every account's model is in cooldown, it returns 429 with `Retry-After`, and the client can wait briefly and retry;
  - Per-model limits now cover `6000`–`6008` instead of only `6004`, cooling until the reset time given by the upstream, while other models remain usable;
  - Out-of-quota business codes (`14001` `14012` `14013` `14014` `14019`, previously only `14018`) are treated as insufficient balance and cooled until 04:00 the next day, instead of being cooled for ten minutes and then selected again;
  - `14015` (authorization expired) and `14016` (enterprise not activated) get a soft cooldown as an account fault, with the business code in the reason; `10105` (too many concurrent sessions) cools the account for about 60 seconds;
  - Error frames mid-stream are handled by business code in the same way;
  - The error response's `gateway_hint` is broken down by business code: model busy, per-model limit, and too many sessions each have their own explanation.
- Context length exceeded is now recognised using the official word list across model vendors' wording (`maximum context length`, `Input length too long`, 413 `Request Entity Too Large`, etc.), with no account penalty, no account switch, and the original text returned; previously only `11115` and `prompt is too long` were recognised, and the rest were treated as rate limits or ordinary errors and retried on another account.

### Fixed

- When a client sends a compressed request body (`Content-Encoding` is gzip, deflate, br, or zstd, or there is no header but the content is gzip), the gateway decompresses it before processing. Previously it forwarded the body as-is and the upstream returned `11101` (`invalid character '\x1f'`), more than forty times in production from 10-19 to 10-20. Requests that cannot be decompressed or are not valid JSON now get a 400 from the gateway without hitting the upstream.

## [1.2.0] - 2026-10-20

Claude Code and Codex can now connect to the gateway directly, and with model routing configured the client does not need to configure a model. The two entries have so far only been verified for translation and forwarding with offline tests, and have not been run through long conversations with real Claude Code or Codex.

### Added

- Claude Code entries `POST /v1/messages` (Anthropic Messages format) and `POST /v1/messages/count_tokens`, Codex entry `POST /v1/responses` (OpenAI Responses format). Requests are translated into the OpenAI chat format and go through exactly the same flow as `/v1/chat/completions`: account selection, retries on another account, session stickiness, outbound alignment, usage, and request logs are all the same, and replies are translated back into the client's format, with streaming converted frame by frame. Protocol translation uses the translation layer of [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI). Errors are returned in the client's protocol; when a model name is not in the upstream catalogue, it returns 404 directly and explains which variable to set instead of trying every account. `count_tokens` only estimates by character count. The `x-api-key` header sent by Claude Code with `ANTHROPIC_API_KEY` is also recognised. For setup see [Connecting clients](../README.md#接入客户端) in the README, and [API reference](api.md#claude-code-与-codex-入口) for details.
- Model routing: the panel adds a rule table at the top of “Models and tiers”; when the client sends a model name not in the upstream catalogue, it finds the first matching rule from top to bottom and switches to the target model, effective on all three chat endpoints. Only the `*` wildcard is supported, case-insensitive; names present in the catalogue and names with `cn:` / `global:` prefixes are left unchanged. One click adds the three Claude Code tiers (opus, sonnet, haiku) to the top; rules shadowed by a broader rule above and never reachable are highlighted in red; “Try it” lets you enter a model name to see how it would be handled. Rules are stored in `config.json` under [`model_routes`](configuration.md#模型路由), take effect on save, and there are no rules by default.

### Changed

- The one-click update progress window is now three steps: “Download package → Verify and test run → Restart gateway”, with a total progress bar spanning the whole flow: the download advances by bytes, and completing each step fills one segment; after the download step finishes it still shows how much was downloaded, and during the restart it shows how many seconds have elapsed; progress refreshes every 0.8 seconds (previously 1.5 seconds — on servers the package downloads in a second or two, so progress was often invisible). The progress window is part of the currently running version's page, so it is only visible when updating from 1.2.0 onward.
- Building from source now requires Go 1.26 (previously 1.22); the build environment for Docker images is upgraded accordingly. The translation layer makes the program larger: the Linux x64 release package goes from about 4.4 MB → 7.6 MB, and the unpacked executable from about 11.5 MB → 21.3 MB.

## [1.1.2] - 2026-10-20

Outbound requests are aligned with the official WorkBuddy desktop installers (mainland edition 5.8.3, international edition 5.8.4, both bundling CLI 2.161.0); the rationale and the items not aligned are in the [official client comparison](official-client.md). Testing used only a few personal free accounts each from the mainland and international editions and a handful of models (deepseek, glm, kimi); enterprise accounts, paid accounts, and GPT, Gemini, and Grok were not tested.

### Added

- When a mainland edition request fails, switch entry points and addresses as the official built-in CLI does (the official international edition has no such mechanism, and the gateway does not do it either):
  - Chat entry-point switch: when `www.workbuddy.cn` (or `copilot.tencent.com`) returns 408, 502, 503, or 504, fails to connect, times out (including response-header timeout), or returns 2xx with no content, resend the same request once to the backup entry point `wb.tencentbuddy.com`; do not switch when `retry_policy.retry` in the response body is `false`. 3 consecutive infrastructure-class failures within 60 seconds trip a 15-second breaker, during which requests go directly to the backup entry point;
  - Chat address switch: on DNS resolution failure, switch the address first and then the entry point; for 408, 502, 503, and transport errors, switch the address when the entry point cannot be switched (not for 504). Candidate addresses are the IPs resolved via Tencent Cloud HTTPDNS, plus the official built-in backup IP for the backup entry point; requests are pinned to that IP, with domain and certificate validation unchanged. IPs that failed within 30 seconds are skipped, and the last successful one is tried first; addresses switched to for the same request are remembered and reused on later resends;
  - HTTPDNS as the official client does: callers wait at most 600 milliseconds; the query itself is not cancelled and writes to the cache when it completes; a single request times out only after 300 milliseconds with no send or receive; results are cached for 300 seconds and renewed in the background after 225 seconds, fetching the service IP list at renewal time; on a cache miss, each query goes out separately;
  - Model catalogue fetch: within a 5-second total budget, try the primary entry point, backup entry point, and backup IP in turn, moving to the next on 408, 502, 503, transport errors, or an invalid returned catalogue;
  - Login and refresh token do not switch entry points (nor does the official client); starting authorization and refreshing tokens switch to the next HTTPDNS address and resend in turn on 408, 502, 503, transport errors, or invalid content returned. Each attempt is timed separately: 8 seconds for starting authorization and refreshing tokens, 4 seconds for polling and fetching the account;
  - When `chat_base_cn` is set to the backup entry point, only the address is switched; when it is set to any other address, the entire mechanism does not take effect;
  - Measured in production (US data centre): HTTPDNS resolved the IPs of all three entry points, and pinning to each IP (including the backup IP) succeeded in fetching the model catalogue. On such a network one complete query takes about 1.4 seconds; the first returns as no result, and later ones hit the cache.

  See [official client comparison](official-client.md#备用入口).
- Config option `upstream.model_optimization` (the panel's "Allow upstream to use chat for model optimization" under "Upstream & Advanced → Outbound Requests"), off by default: every conversation carries `X-Private-Data: true`. The product configuration of both installers has "Model Optimization" off by default, so this is how the official client behaves when the switch has not been touched. Turning it on is equivalent to turning this switch on in the desktop client: personal accounts send `false`, enterprise accounts still send `true` (the new official CLI does not allow it for enterprise accounts at all). Takes effect on save; see [configuration](configuration.md).

### Changed

- When the client does not pass `conversation_id`, `X-Conversation-ID` for the same conversation no longer changes every turn: the first request of a conversation generates a new one; once the first assistant reply appears in the history, the conversation is identified by "account + system prompt + first user message + first assistant reply", an id is generated and kept in memory the first time it is recognised, and it stays the same for the rest of the conversation, identical in both realms. The record is kept for 2 hours after last use; if the gateway restarts or the chat resumes after a longer gap, a new id is used and the upstream cache misses once. The official client also uses the same session id for the whole conversation, and the upstream prefix cache hits on it: in testing, `glm-5.2` with a stable session id hit 8 out of 8 times on the second turn, while a new id each turn hit only 3/10, and a missed turn cost more than 3 times the credits of a hit. Including the first assistant reply, two unrelated conversations with identical prefixes still get different ids; across 29 cross-conversation tests covering both realms and 4 models, none leaked content from another conversation. This replaces the "generate a new one each turn" and "do not send it for mainland edition clients if not provided" behaviour in 1.1.0 and 1.1.1; see [Session stickiness](gateway.md#会话粘性).
- Session ids, turn ids and message ids now use the official shape (the built-in CLI 2.161.0's `uuidv7()`): session ids are 36-character hyphenated UUID v7s, turn ids and message ids are UUID v7s without hyphens, and the first 48 bits are the generation time in milliseconds. They used to be random or hashed 32-character hex strings; content-derived session ids and turn ids are now generated on first derivation and kept in memory. The trace header's span id is now randomised separately for each message instead of being truncated from the message id.
- The task centre and various reports no longer send gateway-named ids: previously, in conversation activity reports, night conversations, adoption prerequisites, consecutive check-in reports and task centre event chains, session ids and turn ids were made-up values such as `wb2api-rm-…`, `wb2api-tpl-…` and `wb2api-<milliseconds>`, message ids were values such as `msg-pb` and `msg-…-assistant`, and scheduled tasks were named "wb2api automation". They now use the official-shaped ids above, the three `chat_message_*` events carry the same model message id, and the scheduled task is renamed to "Daily news briefing". Where conversations are actually sent (night conversations, conversation tasks for trial models), reports use the same session id and turn id as that conversation.
- The gateway no longer adds `prompt_cache_key` automatically (a value sent by the client is forwarded as-is). The official client does not send this field, and in testing it did not increase cache hits for any model; with `glm-5.2` rotating the session id every turn, sending it actually reduced hits. The 1.0.0 behaviour synced from upstream ("`prompt_cache_key` falls back to the session key") and the 1.1.0 behaviour ("`prompt_cache_key` still distinguishes conversations by session key") are both removed.
- New session account assignment now also considers cost tiers: first keep only the cheapest tier for that model (measured free > not yet observed > measured paid; cost exploration continues as usual), then pick an account by session key. Previously new sessions ignored cost tiers and could bind to a measured-paid account even when free accounts were still in the pool. Already-bound sessions do not switch accounts because of this; see [Account selection strategy](gateway.md#选号策略).
- Enterprise accounts now carry the full department name: for accounts with a full department name, the official client sends `X-Department-Info` on desktop requests and `enterprise` in report events, but the gateway did not store this field before. It is now stored in the credentials file as `account.departmentFullName` when fetching the account at login (the CLI login tool and `login.sh` write it too), and credentials files from before 1.1.2 are filled in on the next refresh token; it is only sent when present, and personal accounts are unchanged. There are no enterprise accounts with a department in the pool, so this has not been tested live.
- All mainland edition requests now go to the official product entry point `www.workbuddy.cn`. Previously conversations, refresh token, login, model catalogue, growth tasks and task centre went to `copilot.tencent.com` (the official fallback entry point), while credits, check-in, credit compensation, back-to-school campaign and miniprogram reports went to `www.codebuddy.cn` (used only for web links in the desktop client). In production the two domains were compared: conversations, model catalogue, credits and check-in status, growth tasks and cat trip queries, task centre expert lists, login authorization initiation and polling all returned identical results. For requests that change account state, the few the gateway already does automatically were actually run in production with the new code: refreshing one account's token in each realm, trip reward claims for 3 accounts and a trip start for 1 account all succeeded; the rest were sent in the new shape with parameters guaranteed to fail (a check-in already done today, claiming an unfinished task, a non-existent redemption tier, a lucky draw with no attempts left, credit compensation already claimed, a miniprogram request for a non-existent task, etc.) and all returned business errors, confirming the paths and authentication were correct. The authorization page opened by the panel when adding a mainland edition account consequently now points to `www.workbuddy.cn`. See [Official client comparison](official-client.md#国内版域名).
- Chat requests:
  - Add `X-Agent-Intent`, `X-Agent-Type`, `X-Private-Data`, W3C `traceparent` and single-line `b3`, which the official client sends on every request; enterprise accounts additionally send `X-Tenant-Id` equal to the enterprise ID;
  - When a thinking level is sent, add `reasoning_summary: "auto"`;
  - `X-Product` changed from `WorkBuddy` to `SaaS`: the official request framework adds the deployment type to every request passing through it, and both installers use `SaaS`;
  - Remove headers not present in official chat requests: `Origin`, `Referer`, `Accept-Language`, `X-CodeBuddy-Request`, `X-Machine-ID`, `X-Session-ID`, `X-Root-Request-ID`, `X-Device-Token`, plus `X-No-Enterprise-Id` for personal accounts and `X-No-Department-Info` when there is no login domain;
  - User-Agent changed to the built-in CLI values: `WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0` for the mainland edition and `WorkBuddy/5.8.4 workbuddy-ai/5.8.4 CLI/2.161.0` for the international edition; `X-IDE-Version` changes to 5.8.3 / 5.8.4 accordingly.
- Requests for credits, check-in, reports, appearance and expert lists now use the desktop background service shape:
  - User-Agent changed from the single-segment `WorkBuddy/5.5.4` to `<app name>/<version> WorkBuddy/<version> CLI/2.161.0`, where the application name is `WorkBuddy` for the mainland edition and `workbuddy-ai` for the international edition;
  - Add `X-Requested-With`, `X-Product: SaaS` and `X-Request-ID` (32-character hex, newly generated each time), which the official request framework sends on every request; `X-Domain` changed to the login domain (several task centre requests previously filled in the full address with `https://`);
  - No longer send `X-CodeBuddy-Request`;
  - `Accept-Language` is sent only on credits queries, with value `zh` or `en` (previously every request sent `zh-CN` / `en-US`);
  - `X-Device-Token` is sent only on check-in.
- `Accept-Encoding` on each type of request now matches the official values (previously all were Go's default `gzip`):
  - Desktop requests (chat, refresh token, login, model catalogue, credits, check-in, reports, etc.) use the request framework axios's `gzip, compress, deflate, br`;
  - Web login code requests use Node's built-in fetch value `br, gzip, deflate`, plus its default `Accept-Language: *` and `Sec-Fetch-Mode: cors`;
  - Official website pages and the international edition sign-up page use Chrome's `gzip, deflate, br, zstd`, and miniprogram pages use iOS WebKit's `gzip, deflate, br`;
  - Responses are decompressed according to `Content-Encoding`, with br and zstd handled by [andybalholm/brotli](https://github.com/andybalholm/brotli) and [klauspost/compress](https://github.com/klauspost/compress). Production testing shows the upstream currently does not compress responses, and chat streams work as usual.
- Device and platform details are aligned with the macOS official client (both installers compared were macOS builds). Report events previously said Windows; the Windows official client sends the device identifier qimei36 computed by Tencent's closed-source SDK, which the gateway cannot produce, while the macOS official client does not send it or `X-Device-Id-List` in the first place. Specifically:
  - Common fields of desktop reports and conversation activity reports now match the 5.8.3 event handler: OS `darwin` / `arm64` / `24.6.0`, `cpuModel: Apple M2`, 8 cores, 16 GB, `machineId` changed to macOS's uppercase UUID shape, added `cpuModel` and `enterpriseId` for enterprise accounts, `sessionId` in background service events set to an empty string, and `presentAt` (only present since 5.5.6) removed; conversation activity reports previously had only business fields and now carry these common fields too;
  - User-Agent for official website pages, client-login and the international edition sign-up page changed to Chrome 152 on Mac (international edition sign-up was previously Chrome 120 on Windows), and `Sec-CH-UA-Platform` changed to `"macOS"`;
  - Web reports follow the official website frontend's common parameters: `os` / `osVersion` parsed from the User-Agent (`macOS` / `10.15.7`, previously `Win32` / `10.0`), added `sessionId`, `username`, `type` and `product: UserCenter`, `machineId` changed to 32-character hex, and `arch` removed;
  - Production testing shows all these report types return success and the growth task list works normally. See [Official client comparison](official-client.md#设备与平台).
- Credits queries now use the official desktop client's three endpoints: summary, paid packs and free packs are queried together, with the same paths in both realms. The balance comes from the summary, and per-pack quotas use the official exact-value fields. The old `/v2/billing/meter/get-user-resource` no longer exists in official 5.8.3; in production comparison, the balance computed from the old endpoint's integer fields did not match the official summary, while the new algorithm matches. The CLI credits tool `cmd/credit` uses the same queries, enterprise accounts query enterprise quotas instead, and unlimited enterprise accounts are marked `unlimited` and excluded from the total. See [Official client comparison](official-client.md#积分与签到).
- Check-in status is queried before checking in: if the campaign is not active or today is already checked in, no check-in request is sent (the official desktop client also checks status first and only checks in after the user clicks). The international edition no longer tries the check-in path without `/v2` first.
- Growth centre (tasks, cat trip, consecutive check-in, lucky draw, make-up check-in card, redemption), credit compensation, newbie gift pack, trial and account profile (nickname sync) now use the official website web shape: the official client only calls these endpoints from the website, and clicking "Growth centre" in the desktop client just opens the browser. Requests go to the website domain with `X-Client-Platform: web` and browser User-Agent, client hints (`Sec-CH-UA*`) and `Sec-Fetch-*`, without desktop headers such as `X-User-Id` and `X-Domain`. Identity follows the official web login flow: exchange the account token for a one-time login code (`POST /v2/plugin/device/auth/code`), then open `/console/client-login` to obtain a session Cookie (opening the target page by following its redirects as a browser does), after which these requests carry only the Cookie and no `Authorization`; when the Cookie expires (401) it is fetched once more automatically. Each account has one login state kept only in memory and re-fetched after restart. In addition: the task list queries subscription task status first; accepting a task uses the path without `/v2`; reward claims, adoption and similar no longer send an empty request body, and trip reward claims send `{}`; `client_token` for redemption and lucky draws carries the web prefix; the newbie gift pack queries claim status first and is only claimed when open and not yet claimed. The international edition has no growth system, so the task list returns empty directly without requesting upstream. See [Official client comparison](official-client.md#官网网页的请求).
- Miniprogram-only tasks (list, accept, claim) now use the shape of the official website embedded in the WeChat miniprogram: requests go to the website domain (previously the chat domain) with `X-Client-Platform: miniprogram`, `Authorization: Bearer` and the WeChat miniprogram web-view User-Agent, with the rest the same as the web; the old CLI's `X-CodeBuddy-Request`, `X-User-Id`, `X-Domain` and `X-Device-Token` are no longer sent. The back-to-school campaign endpoints and miniprogram analytics reports previously set no User-Agent (sending Go's default `Go-http-client/1.1`) and now use the same miniprogram User-Agent. Reward claims no longer fall back to a web claim on 400 (the official miniprogram only has this one shape). Production testing shows the task list works normally, and claiming a non-existent task returns "task not completed".
- Login (panel add account and the CLI login tool) now uses the official desktop background service shape: the authorization initiation `platform` is `workbuddy` for the mainland edition and `workbuddy-ai` for the international edition; it carries official markers such as `X-No-Authorization`, `X-Custom-Channel-Id` and the background service User-Agent; the old CodeBuddy CLI User-Agent, `Origin` and `Referer` are no longer sent; the mainland edition fetches the account from `/v2/plugin/account`; the international edition additionally fetches the account list `/v2/plugin/accounts` after fetching the account, as the official client does (failures are only logged). Trace headers follow the official client: each login generates a login session id, and authorization initiation, polling and account fetching carry the same trace's `X-Trace-ID`, `b3`, `X-B3-*` (the international edition does not send these on authorization initiation, nor does the official client) and each sub-span's `traceparent`; the authorization page URL appends `version=<client version>`, and the mainland edition also adds `traceparent`, `loginSessionId` and `login_owner_id`. Production testing shows authorization initiation, polling and account fetching all work, and the authorization page with the added parameters opens in both realms; the mainland edition QR code login completed the whole flow: after scanning, the token and account were obtained, saved and read back the way the panel does, and using them to fetch the model catalogue and query credit packs both succeeded. See [Official client comparison](official-client.md#登录).
- Refresh token now follows the official shape and flow:
  - Request body is `{}` (previously no body), still with `X-Auth-Refresh-Source: plugin`, adding `X-Product: SaaS`, `X-Request-ID` and root span trace headers, and removing `Origin`, `Referer`, `Accept-Language`, `X-CodeBuddy-Request`, `X-Machine-ID` and `X-Session-ID` which the official client does not send;
  - After a successful refresh, fetch the account once with the new token (mainland edition `/v2/plugin/account`, international edition `/v2/plugin/accounts`), pick out the corresponding account as the official client does, merge nickname, full department name and so on into local state, then compare identity as the official client does (account type, enterprise id, `oneidAccountId`, full department name, `idp`, the token's `tokenType` and login domain); any change is treated as a refresh failure. Failure to fetch the account, or a new token identical to the old one, is also treated as a failure and the new token is not written back. To support this, the credentials file stores the account's `type`, `oneidAccountId`, `idp` and the token's `tokenType`; files from before 1.1.2 are filled in on the first refresh without comparison. When the uid does not match, the local account is kept and the new token used as usual, as the official client does (previously treated as a refresh failure);
  - Production testing refreshed one account in each realm: both tokens were replaced, and the old access token still worked after refresh; validity is 30 days for the mainland edition and about 1 year for the international edition.
- Model catalogue:
  - Personal accounts fetch `/v3/config` once using only the built-in CLI User-Agent, getting the same data as the official desktop client; request headers also have the official request framework shape;
  - It no longer fetches once each with the IDE and CLI User-Agents, and no longer calls the enterprise model endpoint that is only for enterprise accounts;
  - Enterprise accounts now use the official enterprise model endpoint `/console/enterprises/{enterprise ID}/config/models` (in both realms); models with the `chat` tag are added to the list and merged with `/v3/config`. Previously the mainland edition used `/console/enterprises/personal/models` and the international edition used `/v2/enterprises/personal/models`, neither of which is an official endpoint. There are no enterprise accounts in the pool, so this has not been tested live;
  - More accurate list: the removed `glm-4.7`, `glm-5.0`, `o4-mini`, `auto-chat` and `deep-model` all turned out to be unusable in testing; the mainland edition gains 18 models and the international edition gains 8; models with a thinking level increase from 12 to 18 in the mainland edition and from 10 to 18 in the international edition.

  There are three costs:
  - The selectable levels for a few models narrow to the desktop range; for example, in the mainland edition `deepseek-v4-pro` only offers high / xhigh, and a request for low is raised to high, which bills more;
  - Models that appeared only in the old catalogue (mainland edition `default`; international edition `gpt-5.3-codex`, `enhance-1.0`) are no longer listed, but direct requests are still forwarded; names exclusive to the international edition default to the mainland edition when unprefixed and need the `global:` prefix;
  - For several mainland-edition models, the maximum output shown in `/v1/models` changes from 393,216 to 128,000 from the desktop catalogue; this value is for display only and does not truncate requests.
- Task centre:
  - The UA, `X-IDE-Version`, and the version and commit numbers in events reported by the desktop client all change from 5.5.6 to mainland edition 5.8.3, using the same version as other requests; for the common event fields see "Device and platform" above;
  - Expert chat now uses the shape of a normal chat request, only adding the official `X-Expert-Id`, with team experts also carrying `X-Expert-Team-Task: true`, and no longer sends `x-codebuddy-request`; it goes through the fallback entry switching described above;
  - Web reporting is sent via the official site's `sendBeacon` (`Content-Type: text/plain;charset=UTF-8`), using the web login state (Cookie), with the UA in events matching the request header;
  - The business fields of each event have been checked and aligned one by one against 5.8.3 (previously based on a 5.5.6 packet capture):
    - The chat chain now includes the official session id, turn id, model and other fields, and drops the empty `buddyId` and `buddyName` that the official normal chat does not have;
    - `isFirstPage` in `buddyapp_enter_click` changes from the string `"1"` to a boolean;
    - Events for the design canvas and scheduled tasks now include the official fields;
    - UI-reported events (templates, inspiration case clicks, theme switching, expert summoning, scheduled tasks, Buddy apps) now include `mode: LOCAL` and empty `buddyId` and `buddyName` as in the official client. The three Buddy app events for discovery, impression and entry previously put the app id into `buddyId`, while the official client uses an empty string and only the authorization confirmation and skip-binding events carry the app;
    - The inspiration case task now fetches real cases live from the official static site (the same set as the discovery page); the case id, name, type, category, prompt length and position within the category in the event are all real values, whereas previously it was one hard-coded case with a prompt length of 0. Added the discovery page's three clicks (category, card, make-the-same button) and `query_recommend_prompt_send` when sending after returning to the home page; the source is now the category list `scene`, since the previous `discover` is not an official value. If the site cannot be reached, this task is not reported;
    - The template task now uses the official home page's template list, taking the real id and name of the first 5 buttons in work mode, whereas previously they were fabricated as 1 to 5. `template_id` in `template_used` is now a number as in the official client, the template button click tracking was added, and the task creation event carries `has_template`, the template id and name. If the list cannot be fetched, this task is not reported;
    - `fileCount` in the try-out skill task is now calculated from the number of built-in skills in 5.8.3 (49), whereas it was written as 56 based on the packet capture;
    - `type` for expert summoning now takes the expert's first category (`all` when there is no category), and the page address for the summon button changes to the expert centre `#/experts`;
    - When chatting with an expert, the chat chain carries the expert id (the four fields including `has_expert` in the task creation event, and `expertId` in the four chat events); the expert usage event's `cost` (milliseconds from summoning to use) and `characterCount` (prompt length) are now calculated from actual values, whereas they were previously fixed at 9000 and 14;
    - The theme switching task follows the order of the appearance settings page: first fetch the theme list, then pick the version tier from the account's subscription pack, then set the theme and report the event. `vipLevel`, `series` and `type` in the event use real values, whereas previously they were `free`, an empty string and `unknown`; in production `theme-tkmw7j` was found to be `free` and `craft`. This theme is time-limited until 2026-11-02; after it is taken down the task reports "not in the theme list" and no longer sets it blindly.

    For fields that still use typical values, see [official client comparison](official-client.md#没对齐或没实测的).
  - Removed the debug switch `WB2A_DEBUG_CHAT`: it printed request headers containing tokens to standard output.

### Fixed

- The docs for `upstream.client_name` said leaving it empty sends only `X-Product: SaaS`, but leaving it empty actually means `WorkBuddy`; this has been corrected. The defaults for `upstream.client_version` and `upstream.cli_version`, the description of `upstream.user_agent`, and the placeholder text in the panel have also been corrected to the new values.

## [1.1.1] - 2026-10-19

### Fixed

- International edition account conversations were rejected by upstream with 400 `code 11-128` "request illegal": since 1.1.0, when the client does not send `conversation_id`, the gateway no longer sends `X-Conversation-ID`. The mainland edition was unaffected, but the international edition upstream requires it. Now, for the international edition, when the client does not provide one, the gateway fills it in with a turn id newly generated for this turn, different each turn, so two conversations that start the same way do not collide into the same session; if the client provides one, it is forwarded unchanged as before. For the mainland edition, it is still not sent when the client does not provide it.
- Upstream 400 `code 11-128` is no longer treated as a ban: this code means upstream blocked this particular request and has nothing to do with account status, but its message, "request illegal", is the same as ban code 11140, so they were previously mixed up and a single request could disable an account. It is now handled as content blocking: the request returns an error, and the account is not disabled or cooled down. International edition accounts disabled because of this before upgrading can be restored by clicking "Unfreeze" in the account pool.
- International edition accounts no longer show the "Check-in" button: the international edition has no check-in campaign, and upstream returns "Check-in campaign not started or expired". Background scheduled check-in already skipped international edition accounts; when calling the single-account check-in API directly, it now only refreshes the balance and no longer requests upstream.

## [1.1.0] - 2026-10-19

### Added

- Export credentials: in the account pool, select accounts and click "Export credentials"; the header checkbox selects all current filter results at once, and on mobile there is "Select all" next to the search box; a single account can be exported from its details. A single account produces `workbuddy-<uid>.json`, identical to the credentials file in the data directory; multiple accounts produce a JSON array file. The file contains credentials that can log in directly, so keep it safe.
- Enterprise models: each mainland edition enterprise account fetches its own model catalogue separately, including its full enterprise identity (otherwise upstream returns the personal account list). Models that appear only in an enterprise account's catalogue, such as Claude enabled for the enterprise, appear in `/v1/models` and the panel's "Models & tiers" and are marked "Enterprise exclusive"; requests are dispatched only to enterprise accounts whose catalogue contains them. Models that other accounts can use but that are absent from an enterprise account's own catalogue are no longer dispatched to that enterprise account. The approach references dsh-workbuddy-connect and cli2api; see [Enterprise models](tasks.md#禁用暂停与企业版账号).
- Import recognizes the gateway's own credentials: "Add account → Import JSON" now accepts the files exported above (single or bulk) in addition to cockpit tools files; enterprise ID, mainland edition / international edition, and device token are preserved as-is, making it suitable for backup or migration to another gateway.

### Changed

- The Go module path changed to `github.com/yreidev/workbuddy2api-panel`. This only affects those building from source or importing this repository's code; images, binaries, and configuration are unaffected.

### Fixed

- With cross-realm load balancing enabled, international edition accounts almost never received requests without a prefix: session-bearing requests (the gateway computes a session id itself when the client does not send one, so this is nearly all requests) only picked accounts from the mainland edition when assigning an account. Sessions are now also assigned from the combined pool of both realms, so a new session may bind to an international edition account; already-bound sessions keep their account and are only reassigned when the binding expires (no requests for 30 minutes by default), the request fails, or the bound account is temporarily unavailable.
- Importing an enterprise account no longer triggers a check-in (the enterprise edition has no check-in, and upstream rejects it).
- International edition enterprise accounts no longer declare "no enterprise" in conversations and now include the enterprise ID, consistent with cli2api and dsh-workbuddy-connect (international edition enterprise accounts have not yet been tested in practice).
- When the client does not send `conversation_id`, the gateway no longer sends its own computed session key upstream as `X-Conversation-ID`. This session key is determined only by the system prompt and the first user message, so two unrelated conversations that start the same way get the same value, and upstream may treat them as the same session. `prompt_cache_key` still distinguishes different conversations by session key, so prefix cache hits are unaffected.
- Also when the client does not send `conversation_id`, two conversations whose content collides no longer share the same `X-Conversation-Request-ID`: previously, two conversations that started the same way but diverged later could send the same sentence at the same position (for example "continue"), or have byte-identical first turns (same system prompt and first message, as in relay station channel tests), and upstream would merge them into one turn. Now a new value is generated for each user message; tool-call continuation turns within the same turn retrieve it via the tool call id forwarded by the gateway, and it is reused when retrying on a different account. Upstream usage details are still merged per turn; a turn in progress during a gateway restart is split into two records. See [Session stickiness](gateway.md#会话粘性).
- Non-streaming requests: when upstream provides both structured tool calls and tool-call markers in the body text, calls reconstructed from the body text no longer overwrite the real calls.
- Task list "Accept all": when all regular tasks have been accepted, it no longer immediately returns "All tasks already accepted" and misses unaccepted mini-program tasks (such as the mini-program first conversation).
- Task centre "Use platform expert" tasks: when the same data block in an upstream reply contains another id first and the server request id later, it no longer falsely reports "Server requestId not found".
- International edition model list: when all `/v3/config` probes fail and only the enterprise endpoint remains, returning only model names, it is no longer treated as a probe failure (previously this emptied the international edition account's model list); detected models are also now sorted by id, no longer changing on every refresh.
- Consecutive check-in reward logs: when prize content is truncated for being too long, Chinese characters are no longer cut in half (which produced garbled text in logs).
- Command-line check-in tool `signin_bin`: tokens expiring within two hours are now refreshed before check-in. Previously a wrong duration unit meant only already-expired tokens were refreshed, so soon-to-expire tokens could become invalid during check-in.

## [1.0.0] - 2026-10-17

The first independently numbered release. Previously the version number followed upstream (the last was `1.13.0-panel`); from this release onward it is numbered separately using semantic versioning. For the full capabilities relative to upstream and the original project, see [Project origin and upstream sync](upstream.md).

### Added

- Independent versioning: each version has a corresponding Release on GitHub (with binaries for five platforms and the changes in that release), and the Docker image is tagged with all three version tags `1.0.0`, `1.0`, and `1`.
- Update notifications: the gateway reads the changelog in the repository every 6 hours; when a new version is available, the panel shows a pop-up listing the changes and upgrade instructions for the new version, and until you upgrade, "Update available" stays displayed next to the version number in the sidebar; this can be turned off under "Service" on the configuration page (`panel.update_check`).
- One-click update: clicking "Update to vX" in the "Update available" pop-up makes the gateway download the current platform's program from the GitHub Release, verify its sha256, run a trial, and place it in the data directory's `bin/`; it then shuts down gracefully, restarts in place on the new version, and the page refreshes automatically. The program's bundled version stays unchanged: if the new version fails to run stably 3 times in a row, it automatically rolls back; click the version number in the sidebar to open "Version info" and check for updates or roll back manually at any time. Supports Linux and macOS; Windows still requires manual upgrades. See [One-click update](panel.md#一键更新).
- What's new: the first time you open the panel after upgrading, a pop-up lists the changes included in this upgrade.
- Credits compensation: the "Credits compensation" pop-up in the task centre queries official compensation campaigns per account, and you can claim for a single account or claim all; the check-in schedule checks and claims automatically. Disabled accounts are still listed and can be claimed individually, but are excluded from "Claim all".

### Changed

- Expiry reminders now first show each account's earliest-expiring batch of credits from the account pool's local snapshot before "Check" is clicked.
- Synced upstream to `6b31db6`: when the client does not send `conversation_id`, `prompt_cache_key` falls back to the session key; tool calls with an empty tool name are removed before the request is sent.
