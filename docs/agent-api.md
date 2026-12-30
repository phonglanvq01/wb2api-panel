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
| `POST` | `/agent/accounts/import` | Push new accounts (credentials JSON) into the pool |
| `DELETE` | `/agent/accounts/{uid}` | Remove one account (out of the pool + delete its auth file) |
| `DELETE` | `/agent/accounts` | Remove accounts in bulk (`uids`, `filter`, `all`) |
| `GET` | `/agent/accounts/{uid}/quota` | Live balance refresh for one account |
| `POST` | `/agent/accounts/{uid}/check` | Refresh balance, optional liveness chat test |
| `POST` | `/agent/accounts/check` | Batch check (up to 3 concurrent) |
| `POST` | `/agent/accounts/{uid}/liveness` | Real liveness chat test |
| `POST` | `/agent/accounts/{uid}/proxy` | Bind account to a pool or a specific proxy |
| `DELETE` | `/agent/accounts/{uid}/proxy` | Unbind account from its proxy/pool |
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
  "version": "1.16.2-beta.12",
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
  }
}
```

`proxies` is `null` when no proxy pool is configured.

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

Body is JSON in either of the two credential formats the panel accepts:

- gateway auth export format (`auth` nested object or flat `accessToken` fields),
- cockpit tools format (`uid`, `access_token`, `refresh_token`, `domain`, …).

The body can be:

- a single credential object,
- an array of credential objects (nested or consecutive arrays are also accepted),
- an object wrapping them: `{"accounts":[...], "proxy_pool":"cn"}`.

Optional proxy routing:

| field | where | description |
| --- | --- | --- |
| `proxy_pool` | JSON body (inside the wrapper) or `?proxy_pool=` query | Pool ID or name. Omit = domain default pool; `"-"` = no proxy binding. |

There is **no** `proxy_id` / `proxy` option on import: imported accounts are
placed in a pool and get a proxy from that pool's least-bound assignment. To
pin an account to one specific proxy, import it first and then call
`POST /agent/accounts/{uid}/proxy` (or `POST /agent/proxies/{id}/accounts`).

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

Rules and side effects (same as the panel import):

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
   `proxy_pool`). The response tells you which entries were imported/skipped.
2. **Import into a pool** — pass `"proxy_pool":"<id or name>"` in the wrapper
   (or `?proxy_pool=` in the URL); accounts are registered and assigned a
   proxy from that pool. Use `"-"` to import without any proxy binding.
3. **Pin / move to a lane** — after import, `POST /agent/accounts/{uid}/proxy`
   with `{"proxy_id":"..."}` / `{"pool":"..."}` / `{"unbind":true}`, or bulk
   with `POST /agent/proxies/{id}/accounts` / `POST /agent/proxies/assign`.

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
