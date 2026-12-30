// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package panel

import (
	"net/http"
	"sort"
	"strconv"
	"time"
)

// liveSnapshot 「实时路由」页的数据：在途请求、最近窗口内完成的请求、冷却中的账号与池子状态。
// 数据来源：reqlog 的在途实时视图与内存最近记录、账号池状态、平台账号视图。
func (p *Panel) live(w http.ResponseWriter, r *http.Request) {
	window := 60
	if v := r.URL.Query().Get("window"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			window = n
		}
	}
	if window < 10 {
		window = 10
	}
	if window > 300 {
		window = 300
	}
	now := time.Now()
	since := now.Add(-time.Duration(window) * time.Second)
	asOf := now.UnixMilli()

	inFlight := []map[string]any{}
	recent := []map[string]any{}
	if p.cfg.RequestLog != nil {
		for _, a := range p.cfg.RequestLog.ActiveRequests() {
			elapsed := asOf - a.StartedAt.UnixMilli()
			if elapsed < 0 {
				elapsed = 0
			}
			inFlight = append(inFlight, map[string]any{
				"request_id": a.RequestID, "path": a.Path, "model": a.Model, "target": a.Target,
				"account": a.Account, "account_id": a.AccountID, "proxy": a.Proxy,
				"api_key": a.APIKey, "client_ip": a.ClientIP, "user_agent": a.UserAgent,
				"stream":     a.Stream,
				"started_at": a.StartedAt.Format(time.RFC3339Nano), "elapsed_ms": elapsed,
			})
		}
		for _, e := range p.cfg.RequestLog.Snapshot().Recent {
			if e.Time.Before(since) {
				continue
			}
			recent = append(recent, map[string]any{
				"request_id": e.RequestID, "ts_ms": e.Time.UnixMilli(), "time": e.Time.Format(time.RFC3339Nano),
				"path": e.Path, "target": e.Target, "model": e.Model, "account": e.Account, "account_id": e.AccountID,
				"proxy": e.Proxy, "api_key": e.APIKey, "client_ip": e.ClientIP, "user_agent": e.UserAgent,
				"status": e.Status, "ok": e.OK, "outcome": e.Outcome, "duration_ms": e.DurationMs,
				"ttfb_ms": e.TTFBMs, "attempts": e.Attempts, "prompt_tokens": e.PromptTokens,
				"completion_tokens": e.CompletionTokens, "total_tokens": e.TotalTokens, "credit": e.Credit,
				"credit_known": e.HasCredit, "error": e.Error,
			})
			if len(recent) >= 300 {
				break
			}
		}
	}

	cooldowns := []map[string]any{}
	pool := []map[string]any{}
	if p.cfg.Pool != nil {
		for _, a := range p.cfg.Pool.List() {
			status := "healthy"
			switch {
			case a.Disabled:
				status = "disabled"
			case a.Paused:
				status = "paused"
			case a.ProxyBlocked != "":
				status = "proxy_blocked"
			case a.Cooling:
				status = "cooling"
			}
			pool = append(pool, map[string]any{
				"id": a.UID, "label": a.Nickname, "note": a.Note, "kind": "workbuddy", "realm": a.Realm,
				"in_flight": a.InFlight, "ok": a.SuccessCount, "fail": a.ErrTotal, "status": status,
				"credits": a.Credits, "credits_total": a.CreditsTotal,
				"until_ms": millisOr(a.Until), "reason": a.Reason, "cool_kind": a.CoolKind,
			})
			if a.Cooling {
				cooldowns = append(cooldowns, map[string]any{
					"kind": "workbuddy", "account_id": a.UID, "label": a.Nickname, "note": a.Note,
					"until_ms": millisOr(a.Until), "reason": a.Reason, "cool_kind": a.CoolKind,
					"in_flight": a.InFlight, "cool_remaining_sec": a.CoolRemaining,
				})
			}
		}
	}
	if p.cfg.Providers != nil {
		for _, a := range p.cfg.Providers.List() {
			status := "active"
			switch {
			case a.Disabled:
				status = "disabled"
			case a.Paused:
				status = "paused"
			case !a.CoolUntil.IsZero() && a.CoolUntil.After(now):
				status = "cooling"
			}
			row := map[string]any{
				"id": a.ID, "label": a.Name, "kind": "provider", "targets": a.Targets,
				"in_flight": a.InFlight, "status": status, "error": a.Error,
				"until_ms": millisOr(a.CoolUntil),
			}
			if a.Quota != nil && a.Quota.Snapshot != nil && a.Quota.Snapshot.Balance != nil {
				row["credits"] = *a.Quota.Snapshot.Balance
			}
			pool = append(pool, row)
			if status == "cooling" {
				cooldowns = append(cooldowns, map[string]any{
					"kind": "provider", "account_id": a.ID, "label": a.Name,
					"until_ms": millisOr(a.CoolUntil), "reason": a.Error, "in_flight": a.InFlight,
				})
			}
		}
	}
	sort.SliceStable(cooldowns, func(i, j int) bool {
		a, _ := cooldowns[i]["until_ms"].(int64)
		b, _ := cooldowns[j]["until_ms"].(int64)
		return a < b
	})
	sort.SliceStable(pool, func(i, j int) bool {
		a, _ := pool[i]["in_flight"].(int)
		b, _ := pool[j]["in_flight"].(int)
		if a != b {
			return a > b
		}
		la, _ := pool[i]["label"].(string)
		lb, _ := pool[j]["label"].(string)
		return la < lb
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"as_of": asOf, "window_s": window,
		"in_flight": inFlight, "recent": recent, "cooldowns": cooldowns, "pool": pool,
	})
}

// millisOr 时间转 Unix 毫秒；零值返回 0（前端据此判断未设置）。
func millisOr(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
