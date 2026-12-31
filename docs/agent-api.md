# Agent Management API

HTTP API for a local or remote agent to manage the WorkBuddy2API account pool
and per-account egress proxies, modelled after the Accio Pool agent API.

All `/agent/*` routes use a **dedicated agent API key** (`agent_api_key` in
`config.json`, stored as plaintext), independent from the admin `api_key` used
by the panel and `/v1/*`. Like Accio's import API key, the agent key only
grants access to `/agent/*`; the admin key is rejected there and the agent key
cannot log into the panel. If `agent_api_key` is empty, `/agent/*` is disabled
(every request returns `403`).

- [Endpoint summary](#endpoint-summary)
- [Base URL & network access](#base-url--network-access)
- [Authentication](#authentication)
- [Conventions](#conventions)
- [Quick start](#quick-start)
- [Status](#status)
- [Accounts](#accounts)
- [Platform account management (QwenWork, Trae, Qoder, Raccoon)](#platform-account-management-qwenwork-trae-qoder-raccoon)
- [Getting new accounts into the server](#getting-new-accounts-into-the-server)
- [Proxies (egress lanes)](#proxies-egress-lanes)
- [Pools](#pools)
- [Errors](#errors)

## Endpoint summary

| Method | Path | What it does |
| --- | --- | --- |
| `GET` | `/agent/status` | Server version, uptime, pool counters, proxy summary |
| `GET` | `/agent/accounts` | List accounts (search / filter / sort / page) |
| `GET` | `/agent/accounts/{uid}` | One account + stored quota |
| `POST` | `/agent/accounts` | Not routed → `405`. Use `POST /agent/accounts/import` |
| `POST` | `/agent/accounts/import` | Push new WorkBuddy or platform accounts (QwenWork/Trae/Qoder/Raccoon) |
| `DELETE` | `/agent/accounts/{uid}` | Remove one account (out of the pool + delete its auth file) |
| `DELETE` | `/agent/accounts` | Remove accounts in bulk (`uids`, `filter`, `all`) |
| `GET` | `/agent/accounts/{uid}/quota` | Live balance refresh for one account |
| `POST` | `/agent/accounts/{uid}/check` | Refresh balance, optional liveness chat test |
| `POST` | `/agent/accounts/check` | Batch check (up to 3 concurrent) |
| `POST` | `/agent/accounts/{uid}/liveness` | Real liveness chat test |
| `POST` | `/agent/accounts/{uid}/proxy` | Bind account to a pool or a specific proxy |
| `DELETE` | `/agent/accounts/{uid}/proxy` | Unbind account from its proxy/pool |
| `GET` | `/agent/providers/usage` | Platform account usage ledger |
| `GET` | `/agent/providers/accounts` | List platform accounts (search / target / filter / sort / page) |
| `POST` | `/agent/providers/accounts/import` | Push platform accounts (`target` + `credential`) |
| `POST` | `/agent/providers/accounts/check` | Batch check platform accounts (quota + optional liveness) |
| `DELETE` | `/agent/providers/accounts` | Remove platform accounts in bulk (`ids`, `target`, `all`) |
| `GET` | `/agent/providers/accounts/{id}` | One platform account |
| `POST` | `/agent/providers/accounts/{id}` | Partial update of platform account settings |
| `DELETE` | `/agent/providers/accounts/{id}` | Remove one platform account |
| `GET` | `/agent/providers/accounts/{id}/quota` | Refresh platform account quota (`?force=1`) |
| `POST` | `/agent/providers/accounts/{id}/check` | Quota refresh + optional liveness for one platform account |
| `POST` | `/agent/providers/accounts/{id}/liveness` | Real liveness chat test |
| `POST` | `/agent/providers/accounts/{id}/checkin` | Daily check-in |
| `GET` | `/agent/providers/accounts/{id}/models` | Model catalog (`?target=&force=1`) |
| `POST` | `/agent/providers/accounts/{id}/action` | Platform account action (pause / resume / disable / revive / priority / groups / block_models / proxy / remove) |
| `POST` | `/agent/providers/accounts/{id}/proxy` | Bind one proxy (id or name) or unbind |
| `DELETE` | `/agent/providers/accounts/{id}/proxy` | Unbind proxy |
| `POST` | `/agent/providers/accounts/{id}/raccoon/mobile-reward` | Claim the Raccoon mobile sign-in reward |
| `GET` | `/agent/proxies` | Full proxy view: settings, pools, proxies, warnings |
| `POST` | `/agent/proxies` | Add one or more proxies (single URL or batch text) |
| `POST` | `/agent/proxies/assign` | Bind accounts to a pool or proxy (or all unbound) |
| `POST` | `/agent/proxies/rebalance` | Rebalance a pool (changes egress IPs) |
| `POST` | `/agent/proxies/{id}/accounts` | Pin specific accounts to one proxy |
| `POST` | `/agent/proxies/{id}/test` | Test connectivity + exit IP |
| `DELETE` | `/agent/proxies/{id}` | Delete a proxy |
| `GET` | `/agent/pools` | List pools + proxy settings |
| `POST` | `/agent/pools` | Create a pool |
| `POST` | `/agent/pools/{id}/rebalance` | Rebalance a pool by ID or name |
| `DELETE` | `/agent/pools/{id}` | Delete an empty pool (`400` if it still has proxies) |

> **There is no `POST /agent/accounts` (create) endpoint.** Accounts enter the
> pool only through `POST /agent/accounts/import` (same handler as the panel's
> import endpoint). `GET /agent/accounts` is a read-only list.

## Base URL & network access

The API is served by the same HTTP server as the gateway and panel (default
`:7863`). The server listens on all interfaces unless `listen` is changed, so
expose it behind HTTPS (Nginx/Caddy/Cloudflare) when used over the internet.

```bash
export POOL="http://127.0.0.1:7863"
export KEY="<agent_api_key>"
curl -s "$POOL/agent/status" -H "x-api-key: $KEY"
```

## Authentication

Send the agent key with either header:

```http
x-api-key: <agent_api_key>
```

or

```http
Authorization: Bearer <agent_api_key>
```

- Missing/invalid key → `403 {"ok":false,"error":"invalid or missing agent api key"}`.
- `agent_api_key` empty → `403 {"ok":false,"error":"agent api key not configured"}`.
- `agent_api_key` is stored as plaintext in `config.json`; the admin `api_key`
  is stored hashed and can be set as plaintext (auto-hashed on load/save).
- The same `/agent/*` paths are also under the panel's security headers
  (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, CSP).
- **All `/agent/*` responses are in English**, including backend error and
  reason strings (they are run through the Go-side dictionary in
  `internal/i18n`). Regenerate that dictionary with
  `node scripts/gen-i18n-go.mjs` after editing
  `web/src/lib/i18n-server.ts`.

## Conventions

- Request/response bodies are JSON (`Content-Type: application/json`).
- Success responses include `"ok": true`; errors are
  `{"ok": false, "error": "..."}` with an HTTP 4xx/5xx status.
- Account references (`{uid}`) are WorkBuddy account UIDs (URL-encoded).
  Platform account references (`{id}`) are `pa_...` account IDs from the
  platform account store (URL-encoded).
- Proxy references are proxy IDs or proxy names; pool references are pool IDs
  or pool names.
- Proxy passwords are masked (`http://user:***@host:8080`); account rows never
  include `access_token` / `refresh_token`.
- Account `status` values: `healthy`, `cooling`, `disabled`, `paused`,
  `proxy_blocked`.
- Account fields include `uid`, `nickname`, `note`, `realm`, `enterprise`,
  `status`, `healthy`, `enabled`, `cooling`, `cool_kind`, `cool_remaining_sec`,
  `disabled`, `disabled_reason`, `paused`, `proxy_blocked`, `reason`, `credits`,
  `credits_total`, `credits_expiring`, `credits_earliest_expiry`,
  `credits_earliest_remaining`, `priority`, `groups`, `blocked_models`,
  `rate_limited_models`, `success_count`, `err_total`, `in_flight`,
  `last_success`, `last_err`, `last_liveness`, `has_proxy`, `proxy`.
- `proxy` (when present) contains `pool`, `pool_name`, `proxy_id`,
  `proxy_name`, `url_masked`, `manual`, `exit_ip`, `exit_geo`, `waiting`,
  `blocked`.

## Quick start

```bash
# 1. Check server + pool state
curl -s "$POOL/agent/status" -H "x-api-key: $KEY"

# 2. Create a proxy pool (if none exists) and add a proxy
curl -s -X POST "$POOL/agent/pools" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{"name":"cn","max_per_proxy":5,"default_cn":true}'

curl -s -X POST "$POOL/agent/proxies" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{"url":"http://user:pass@1.2.3.4:8080","name":"hk1","pool":"cn"}'

# 3. List proxies (masked URLs, get the proxy id)
curl -s "$POOL/agent/proxies" -H "x-api-key: $KEY"

# 4. List accounts and inspect one
curl -s "$POOL/agent/accounts?limit=100" -H "x-api-key: $KEY"
curl -s "$POOL/agent/accounts/<uid>" -H "x-api-key: $KEY"

# 5. Pin an account to a proxy or a pool
curl -s -X POST "$POOL/agent/accounts/<uid>/proxy" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{"proxy_id":"<proxy id>"}'

# 6. Check balance and run a liveness chat test
curl -s -X POST "$POOL/agent/accounts/<uid>/check" -H "x-api-key: $KEY"
curl -s -X POST "$POOL/agent/accounts/<uid>/liveness" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" -d '{}'
```

## Status

### `GET /agent/status`

```json
{
  "ok": true,
  "version": "1.17.0-beta.1",
  "uptime_sec": 123,
  "auth_required": true,
  "accounts": {
    "total": 10, "healthy": 8, "cooling": 1, "disabled": 1,
    "paused": 0, "proxy_blocked": 0, "in_flight_full": 0,
    "sticky_sessions": 2
  },
  "proxies": {
    "pools": 2, "proxies": 5, "healthy_proxies": 4,
    "require_bound": false,
    "warnings": { "down": 1, "expired": 0, "expiring": 0, "waiting": 0, "blocked": 0 }
  },
  "providers": {
    "total": 3, "healthy": 2, "cooling": 0,
    "disabled": 1, "paused": 0, "proxy_blocked": 0
  }
}
```

`proxies` is `null` when no proxy pool is configured; `providers` is `null`
when the platform account manager is not enabled.

## Accounts

### `GET /agent/accounts`

Read-only account list. Query parameters:

| param | default | description |
| --- | --- | --- |
| `page` | `1` | Page number |
| `limit` | `100` | Page size (max 1000) |
| `q` | – | Search UID, nickname or note (case-insensitive substring) |
| `filter` | – | Comma-separated filters (OR): `enabled`, `disabled`, `healthy`, `cooling`, `paused`, `proxy_blocked`, `error` |
| `sort` | `uid` | `uid`, `nickname`, `credits`, `credits_total`, `success_count`, `err_total`, `priority`, `last_success`, `last_err` |
| `order` | `asc` | `asc` or `desc` |

Response: `{"ok":true,"rows":[account...],"total":42,"page":1,"limit":100}`.

### `GET /agent/accounts/{uid}`

One account plus its stored quota summary.

```json
{
  "ok": true,
  "account": { "uid": "u1", "status": "healthy", "credits": 55, "...": "..." },
  "quota": {
    "credits": 55, "credits_total": 100,
    "credits_expiring": 10, "credits_earliest_expiry": "2026-12-20T00:00:00Z"
  }
}
```

`404 {"ok":false,"error":"account not found"}` when the UID is not in the pool.

### `GET /agent/accounts/{uid}/quota`

Live balance refresh (calls the upstream resource endpoint and writes the
result back into the pool). Returns `alive`, `account`, `quota`. Upstream
failure returns `502`.

### `POST /agent/accounts/{uid}/check`

Refreshes the balance (does not spend credits). Optional body:

| field | type | description |
| --- | --- | --- |
| `liveness` | boolean | Also run a real liveness chat test (may spend a few credits) |
| `model` | string | Model for the liveness test; omitted = cheapest available |

Response is HTTP 200 with `ok: true`, `alive: true/false`, optional `error`,
`account`, `quota`, and (when `liveness: true`) `liveness` + `reply`
(or `liveness_error` if the test could not run).

### `POST /agent/accounts/check`

Batch check. Body accepts `uids` (or `ids`), or `{"all": true}` for every
account, plus optional `liveness` and `model`. Runs up to 3 checks concurrently.

```json
{
  "ok": true,
  "results": [
    { "ok": true, "uid": "u1", "alive": true, "account": {}, "quota": {} },
    { "ok": false, "uid": "missing", "error": "account not found" }
  ]
}
```

### `POST /agent/accounts/{uid}/liveness`

Real liveness chat test (same as the panel's test button). Optional body
`{"model":"..."}`. Returns `{"ok":true,"result":{...},"reply":"...","account":{...}}`.
Requires the scheduler; returns `501` when unavailable. A test that cannot
start returns `422`.

### `POST /agent/accounts/import`

**This is how new accounts get into the server.** It is the only write path
that creates/updates accounts and is shared with the panel's import endpoint.

Body is JSON in either of the two WorkBuddy credential formats the panel
accepts, or in the platform account format:

- gateway auth export format (`auth` nested object or flat `accessToken` fields),
- cockpit tools format (`uid`, `access_token`, `refresh_token`, `domain`, …),
- platform account records (`target` + `credential`, see
  [Platform accounts](#platform-accounts-qwenwork-trae-qoder-raccoon)).

An object with a `target` field goes to the platform account manager;
everything else goes to the WorkBuddy pool. A batch can mix both kinds.

The body can be:

- a single credential object,
- an array of credential objects (nested or consecutive arrays are also accepted),
- an object wrapping them: `{"accounts":[...], "proxy_pool":"cn"}`.

Optional proxy routing:

| field | where | description |
| --- | --- | --- |
| `proxy_pool` | JSON body (inside the wrapper) or `?proxy_pool=` query | Pool ID or name (WorkBuddy accounts only). Omit = domain default pool; `"-"` = no proxy binding. |

There is **no** `proxy_id` / `proxy` option on WorkBuddy import: imported
accounts are placed in a pool and get a proxy from that pool's least-bound
assignment. To pin a WorkBuddy account to one specific proxy, import it first
and then call `POST /agent/accounts/{uid}/proxy` (or
`POST /agent/proxies/{id}/accounts`). Platform account records take `proxy_id`
on the item instead.

Response:

```json
{
  "ok": true,
  "total": 1,
  "imported": 1,
  "skipped": 0,
  "duplicates": 0,
  "failed_files": 0,
  "errors": [],
  "notes": []
}
```

When a batch contains platform accounts, the response also has
`platform_accounts`:

```json
{
  "where": "array 1[1]",
  "target": "qwenwork:global",
  "account_id": "pa_..."
}
```

Rules and side effects for WorkBuddy items (same as the panel import):

- Each credential is validated (`uid` must match `[A-Za-z0-9_-]{1,64}`),
  saved atomically into `auths/`, added to the pool and revived (old
  disable/cooldown state cleared). Duplicate UIDs in one batch are skipped
  after the first successful item and counted in `duplicates`.
- Existing accounts keep their previous proxy binding when the credential
  carries none; new accounts go into the selected pool (or default pool) or
  stay unbound.
- Global accounts get registration activation + trial claim; non-enterprise
  accounts get a daily check-in; the balance is fetched when possible.
  Failures are logged and reported in `notes`, they do not abort the import.
- Accounts blocked by the proxy pool (no slot, broken proxy) skip check-in
  until the proxy recovers (`notes` explains why).
- `400` for invalid JSON / empty array; `404` for an unknown pool.

Example:

```bash
curl -s -X POST "$POOL/agent/accounts/import" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{
    "accounts": [
      {
        "uid": "u-1234",
        "nickname": "nine",
        "access_token": "at-...",
        "refresh_token": "rt-...",
        "expires_at": 1900000000,
        "domain": "copilot.tencent.com"
      }
    ],
    "proxy_pool": "cn"
  }'
```

#### Platform accounts (QwenWork, Trae, Qoder, Raccoon)

An item with a `target` field is imported through the platform account manager
(the same `providers.AccountInput` structure as the admin endpoint
`POST /panel/api/providers/import`):

| field | type | description |
| --- | --- | --- |
| `target` | string | `qwenwork:cn`, `qwenwork:global`, `traework:cn`, `traecode:cn`, `qoder:cn`, `qoder:global` or `raccoon:cn` |
| `name` | string | Display name (optional) |
| `credential` | object | Provider credential (`uid`, `access_token`, `refresh_token`, `expires_at`, `machine_id`, …) |
| `proxy_id` | string | Optional proxy ID or name to bind directly |
| `groups`, `priority`, `disabled`, `paused`, `liveness_model`, `checkin_device_id`, `blocked_models` | | Same meaning as the admin endpoint |

- Storage: platform accounts live in `<state_file dir>/providers.json`
  (default `./data/providers.json`), shared by QwenWork, Trae, Qoder and
  Raccoon. WorkBuddy credentials live in
  `<auth_dir>/workbuddy-<uid>.json` (default `./auths/`).
- `proxy_pool` in the wrapper applies to WorkBuddy accounts only. Platform
  accounts use `proxy_id` on the item; otherwise they stay unbound (or use the
  default route).
- Each successful item appears in `platform_accounts` with its `where`
  location, `target` and `account_id`. Re-importing the same identity updates
  the existing account and returns the same `account_id`.
- A `target` of `workbuddy:cn` / `workbuddy:global` is rejected: send
  WorkBuddy credentials in the gateway or cockpit format without `target`.
- Platform accounts can be mixed with WorkBuddy items in one batch.
- Platform accounts can also be imported through the platform-only endpoint
  `POST /agent/providers/accounts/import`; WorkBuddy credentials sent there are
  skipped with an error pointing at `/agent/accounts/import`.
- After import, manage them through
  [Platform account management](#platform-account-management-qwenwork-trae-qoder-raccoon)
  under `/agent/providers/accounts/*`.

Example (QwenWork international):

```bash
curl -s -X POST "$POOL/agent/accounts/import" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{
    "accounts": [
      {
        "target": "qwenwork:global",
        "name": "qwenwork main",
        "credential": {
          "uid": "u-1234",
          "access_token": "at-...",
          "refresh_token": "rt-...",
          "machine_id": "m-...",
          "expires_at": 1900000000
        }
      }
    ]
  }'
```

To pin an imported account to one specific egress lane instead of letting the
pool assign one, import it first and then move it:

```bash
# 1) import into the pool
curl -s -X POST "$POOL/agent/accounts/import" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{"accounts":[{"uid":"u-1234","access_token":"at-...","refresh_token":"rt-...","domain":"copilot.tencent.com"}],"proxy_pool":"cn"}'

# 2) pin it to one lane (proxy id or name)
curl -s -X POST "$POOL/agent/accounts/u-1234/proxy" \
  -H "x-api-key: $KEY" -H "Content-Type: application/json" \
  -d '{"proxy_id":"hk1"}'

# 3) verify
curl -s "$POOL/agent/accounts/u-1234" -H "x-api-key: $KEY"
```

There is no per-account "create" endpoint: import first, then use
`POST /agent/accounts/{uid}/proxy` if you need to move it afterwards.

### `DELETE /agent/accounts/{uid}`

Remove one account from the pool: it is dropped from the pool, its auth file
(`auths/workbuddy-<uid>.json`) is deleted and its proxy slot is freed for
accounts waiting for a proxy.

```json
{"ok": true, "deleted": 1, "uid": "u1"}
```

If the auth file could not be deleted the response also has `file_error`
(the account is already out of the pool). `404 {"ok":false,"error":"account not found"}`
when the UID is not in the pool.

### `DELETE /agent/accounts`

Bulk removal. Body fields (all optional, combined as a union):

| field | type | description |
| --- | --- | --- |
| `uids` | string[] | Account UIDs (alias: `ids`) |
| `filter` | string | Same comma-separated filter as `GET /agent/accounts`; every matching account is removed |
| `all` | boolean | Remove every account in the pool |

At least one of `uids`, `filter` or `all` is required, otherwise `400`.
Removal runs account by account; one failure does not stop the rest.

```json
{
  "ok": true,
  "deleted": 2,
  "failed": [{ "uid": "missing", "error": "account not found" }],
  "file_errors": []
}
```

`ok` is `true` when at least one account was removed; `file_errors` lists
accounts whose auth file could not be deleted (they are already out of the
pool).

## Getting new accounts into the server

Short answer: there is no `POST /agent/accounts`; push credentials with
`POST /agent/accounts/import`. Typical agent flows:

1. **Push credentials you already have** — export from another tool in
   gateway JSON or cockpit format, POST the array (optionally with
   `proxy_pool`). For QwenWork / Trae / Qoder / Raccoon, POST records with
   `target` + `credential` (and optional `proxy_id`); they land in
   `data/providers.json` and come back in `platform_accounts`. The response
   tells you which entries were imported/skipped.
2. **Import into a pool** — pass `"proxy_pool":"<id or name>"` in the wrapper
   (or `?proxy_pool=` in the URL); accounts are registered and assigned a
   proxy from that pool. Use `"-"` to import without any proxy binding.
3. **Pin / move to a lane** — after import, `POST /agent/accounts/{uid}/proxy`
   with `{"proxy_id":"..."}` / `{"pool":"..."}` / `{"unbind":true}`, or bulk
   with `POST /agent/proxies/{id}/accounts` / `POST /agent/proxies/assign`.

## Platform account management (QwenWork, Trae, Qoder, Raccoon)

Platform accounts live in `<state_file dir>/providers.json` (default
`./data/providers.json`) and are addressed by their `pa_...` account ID. All
endpoints below require the agent key and return English JSON with `ok`; no
credential is ever returned. `501` when the platform account manager is not
enabled.

### Account object

`GET /agent/providers/accounts` rows and the `account` field in other
responses use this shape:

```json
{
  "id": "pa_...",
  "targets": ["qwenwork:global"],
  "name": "qwenwork main",
  "groups": ["g1"],
  "priority": 0,
  "status": "healthy",
  "healthy": true,
  "enabled": true,
  "disabled": false,
  "paused": false,
  "cooling": false,
  "cool_until": "2026-12-31T08:00:00Z",
  "in_flight": 0,
  "error": "",
  "blocked_models": [],
  "auto_blocked_models": [],
  "liveness_model": "qwenwork:global:qwen3.8-flash",
  "checkin_device_id": "",
  "last_liveness": {},
  "last_checkin": {},
  "quota": { "snapshot": {}, "checked_at": "...", "error": "" },
  "mobile_reward": {},
  "proxy": { "proxy_id": "hk1", "proxy_name": "hk1", "url_masked": "http://user:***@host:8080", "exit_ip": "203.0.113.10" },
  "has_proxy": true
}
```

`status` values: `healthy`, `cooling`, `paused`, `proxy_blocked`,
`disabled` (manual disable or runtime block; `error` explains runtime blocks).
`disabled` is true for both manual and runtime disables; `manual_disabled`
records the manual flag.

### `GET /agent/providers/accounts`

Query parameters:

| param | description |
| --- | --- |
| `q` | Case-insensitive search over id, name, targets and groups |
| `target` | Exact target filter, e.g. `qwenwork:global` |
| `filter` | Comma-separated status filter: `enabled`, `disabled`, `healthy`, `cooling`, `paused`, `proxy_blocked`, `error` |
| `sort` | `id` (default), `name`, `priority`, `in_flight`, `last_liveness`, `last_checkin` |
| `order` | `asc` (default) or `desc` |
| `page` / `limit` | Default `1` / `100`; `limit` is capped at `1000` |

Response: `{"ok":true,"targets":[...],"rows":[...],"total":N,"page":1,"limit":100}`.

### `GET /agent/providers/accounts/{id}`

One platform account: `{"ok":true,"account":{...}}`. `404` if unknown.

### `GET /agent/providers/usage`

Platform account usage ledger rows: `{"ok":true,"usage":[...]}` (same rows as
the admin `GET /panel/api/providers` response).

### `POST /agent/providers/accounts/import`

Platform-only import. Accepts the same body forms as
`POST /agent/accounts/import` (single record, array, or
`{"accounts":[...]}`) and the same `target` + `credential` records. WorkBuddy
credentials are skipped with an error pointing at `/agent/accounts/import`.
Response is the import summary, including `platform_accounts`.

### `GET /agent/providers/accounts/{id}/quota`

Refresh the quota snapshot. `?force=1` skips the one-minute cache. Response:

```json
{
  "ok": true,
  "alive": true,
  "account": { "...": "..." },
  "quota": { "snapshot": { "unit": "credits", "balance": 100 }, "checked_at": "...", "error": "" }
}
```

Upstream failures keep the previous snapshot and report `alive:false` with the
reason in `quota.error` (HTTP 200). `404` unknown account; `409` when the
platform is disabled (`qwenwork.enabled=false`) or the account is busy.

### `POST /agent/providers/accounts/{id}/check`

Body (optional): `{"liveness":false,"model":""}`. Refreshes the quota
(forced), and when `liveness` is true runs a real liveness chat test with
`model` (defaults to the account's `liveness_model`). Returns the same fields
as `/quota` plus `id`, `liveness`, `reply` and `liveness_error`. `501` when
`liveness` is requested without the provider liveness chain.

### `POST /agent/providers/accounts/check`

Batch check (up to 3 concurrent). Body: `ids` (alias `uids`), `target`, or
`all: true`; plus optional `liveness` and `model`. Response:
`{"ok":true,"results":[{...}]}` where each result has the single-check shape
(`ok:false` with `error` for unknown IDs).

### `POST /agent/providers/accounts/{id}/liveness`

Body: `{"model":"qwenwork:global:qwen3.8-flash"}`; when `model` is omitted the
account's `liveness_model` is used. Response:
`{"ok":true,"result":{...},"reply":"...","account":{...}}`. `400` when no
model is available, `501` when the provider liveness chain is not configured,
`422` when the test cannot be saved or started. QwenWork targets are rejected
without any upstream request while `qwenwork.enabled=false` or
`qwenwork.liveness_enabled=false` (`/check` reports the same in
`liveness_error`).

### `POST /agent/providers/accounts/{id}/checkin`

Run the daily check-in for one account (Trae mainland and QwenWork
international support it). Response: `{"ok":true,"checkin":{...}}`. `404`
unknown account; `422` platform does not support check-in; `409` / `502`
upstream failure; `500` when the check-in completed but could not be saved.

### `GET /agent/providers/accounts/{id}/models`

Query: `target` (defaults to the account's first target) and `force=1`.
Response: `{"ok":true,"target":"...","models":[...]}`. `400` when `target` is
not one of the account's targets.

### `POST /agent/providers/accounts/{id}/action`

Account action (same semantics as the admin batch endpoint). Body:

| field | description |
| --- | --- |
| `action` | `pause`, `resume`, `disable`, `revive`, `priority`, `join_group`, `leave_group`, `block_models`, `unblock_models`, `proxy`, `remove` |
| `group` | Group ID for `join_group` / `leave_group` |
| `priority` | Priority (-99..99) for `priority` |
| `models` | Model names for `block_models` / `unblock_models` |
| `proxy_id` / `proxy` | Proxy ID or name for `proxy` (empty = unbind) |

Response: `{"ok":true,"account":{...}}`; `remove` returns
`{"ok":true,"deleted":1,"id":"pa_..."}`.

### `POST /agent/providers/accounts/{id}`

Partial update of account settings; omitted fields keep their current value.
Fields: `name`, `groups`, `priority`, `disabled`, `paused`, `blocked_models`,
`liveness_model`, `checkin_device_id`, `proxy_id` (empty string unbinds).
Response: `{"ok":true,"account":{...}}`. Validation matches the admin endpoint
(proxy must exist, groups must exist, `liveness_model` must belong to the
account's target, `checkin_device_id` is Trae mainland only).

### `POST /agent/providers/accounts/{id}/proxy`

Bind the account directly to one proxy (id or name): `{"proxy_id":"hk1"}` or
`{"unbind":true}`. `proxy_pool` is not supported for platform accounts (there
is no pool waiting queue for them): `{"pool":"..."}` returns `400`; use
`proxy_id`. Response: `{"ok":true,"account":{...}}`. `501` when no proxy
registry is configured.

### `DELETE /agent/providers/accounts/{id}/proxy`

Unbind the account's proxy: `{"ok":true,"account":{...}}`.

### `DELETE /agent/providers/accounts/{id}`

Remove one platform account from the store: `{"ok":true,"deleted":1,"id":"pa_..."}`.

### `DELETE /agent/providers/accounts`

Bulk removal. Body selectors (combined as a union): `ids` (alias `uids`),
`target` (remove every account with that target), `all: true`. At least one
selector is required, otherwise `400`.

```json
{ "ok": true, "deleted": 2, "failed": [{ "id": "pa_missing", "error": "Platform account not found" }] }
```

### `POST /agent/providers/accounts/{id}/raccoon/mobile-reward`

Claim the one-time Raccoon mobile sign-in reward: `{"ok":true,"reward":{...}}`.
`422` for non-Raccoon accounts.

## Proxies (egress lanes)

### `GET /agent/proxies`

Returns `settings`, `pools`, `proxies` (masked URLs, health, bound accounts),
`default_exit` and `warnings`. `501` if no proxy pool is configured.

### `POST /agent/proxies`

Add one or more proxies. Body fields:

| field | type | description |
| --- | --- | --- |
| `url` | string | Proxy URL (alias: `proxy`) |
| `name` | string | Optional display name |
| `pool` | string | Pool ID or name; optional when exactly one pool exists |
| `scheme` | string | Default scheme for lines without one (`http` / `socks5`) |
| `expires_at` | string | Optional RFC 3339 expiry time |
| `text` | string | Batch import text, one proxy per line (overrides `url`) |

Response: `{"ok":true,"added":["id"],"id":"id","url":"http://user:***@host:8080","lines":[...],"existing":false}`.
Duplicates are skipped; `existing` is `true` when nothing was added.

### `POST /agent/proxies/assign`

Bind accounts to a pool or a specific proxy. Body:
`{"pool":"cn","uids":["u1"]}` or `{"proxy_id":"<id>","uids":["u1"]}`.
Omit `uids` to bind every account that currently has no proxy binding.
Returns `{"ok":true,"assigned":N,"skipped":N,"results":[...]}`.

### `POST /agent/proxies/rebalance`

Re-distribute accounts in a pool (changes egress IPs). Body `{"pool":"cn"}`.
Returns `{"ok":true,"moved":N}`.

### `POST /agent/proxies/{id}/accounts`

Pin accounts to one proxy. Body `{"uids":["u1"]}`. Returns per-account
`results`; accounts already at the proxy capacity report an `error` item.

### `POST /agent/proxies/{id}/test`

Test connectivity and exit IP (up to 40 seconds). Returns the refreshed proxy
view.

### `DELETE /agent/proxies/{id}`

Delete a proxy. Accounts bound to it are re-assigned inside the same pool, or
wait if no slot is free. Returns `{"ok":true,"deleted":1}`.

## Pools

### `GET /agent/pools`

Returns pool summaries and proxy settings.

### `POST /agent/pools`

Create a pool. Fields: `name`, `max_per_proxy`, `default_cn`,
`default_global`, `adopt_unbound`. Returns `{"ok":true,"id":"..."}`.

### `POST /agent/pools/{id}/rebalance`

Same as `POST /agent/proxies/rebalance` for a pool ID or name.

### `DELETE /agent/pools/{id}`

Delete a pool by ID or name. Returns `{"ok":true,"deleted":1,"id":"..."}`.
`400` when the pool still contains proxies (delete or move them first);
`404` when the pool does not exist. Accounts bound to the pool are unbound
when the pool goes away.

## Errors

| status | meaning |
| --- | --- |
| `400` | Bad input (invalid JSON, missing fields, unknown pool/proxy when required) |
| `403` | Missing/invalid API key, or `agent_api_key` not configured |
| `404` | Account, proxy or pool not found |
| `409` | Conflict (e.g. pool delete with proxies still in it) |
| `422` | Liveness could not be started (e.g. no model available) |
| `501` | Feature unavailable (no proxy pool / scheduler) |
| `502` | Upstream error while refreshing quota |
