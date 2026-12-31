// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// agent.go /agent/* 代理运维接口（供外部 agent 管理账号池与代理）。
// 鉴权使用独立密钥 agent_api_key（明文保存），与管理员 api_key 分开；
// 支持 Authorization: Bearer 与 x-api-key；密钥未配置时 /agent/* 一律 403。
// 响应统一带 ok，代理地址打码，账号不返回 token。

package panel

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/httpauth"
	"github.com/yreidev/workbuddy2api-panel/internal/i18n"
	"github.com/yreidev/workbuddy2api-panel/internal/pool"
	"github.com/yreidev/workbuddy2api-panel/internal/proxies"
)

const agentBodyLimit = 32 << 20

// writeAgentJSON /agent/* 的 JSON 响应：先按词典把中文文案翻成英文，再序列化。
// 纯展示层处理——只动字符串值，键、状态码和业务结果都不变；面板接口不走这条路径。
func writeAgentJSON(w http.ResponseWriter, status int, v any) {
	raw, _ := json.Marshal(i18n.JSON(v))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

// writeAgentErr /agent/* 的错误响应，错误文案同样过一遍翻译。
func writeAgentErr(w http.ResponseWriter, status int, msg string) {
	writeAgentJSON(w, status, map[string]any{"ok": false, "error": msg})
}

// writeAgentProxyErr 与 writeProxyErr 同口径（池或代理不存在 404、写不进文件 500、
// 其余 400），只是错误文案要走翻译层。
func writeAgentProxyErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, proxies.ErrNotFound):
		writeAgentErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, proxies.ErrSave):
		writeAgentErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeAgentErr(w, http.StatusBadRequest, err.Error())
	}
}

// AgentHandler 返回 /agent/* 接口的 handler，由主路由挂载在 /agent/ 前缀下。
func (p *Panel) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		p.agentMux.ServeHTTP(w, r)
	})
}

func (p *Panel) agentRoutes() {
	m := p.agentMux
	m.HandleFunc("GET /agent/status", p.agentAuth(p.agentStatus))
	m.HandleFunc("GET /agent/accounts", p.agentAuth(p.agentAccountsList))
	m.HandleFunc("POST /agent/accounts/import", p.agentAuth(p.agentAccountsImport))
	m.HandleFunc("DELETE /agent/accounts", p.agentAuth(p.agentAccountsDelete))
	m.HandleFunc("DELETE /agent/accounts/{uid}", p.agentAuth(p.agentAccountDelete))
	m.HandleFunc("POST /agent/accounts/check", p.agentAuth(p.agentAccountsCheckBatch))
	m.HandleFunc("GET /agent/accounts/{uid}", p.agentAuth(p.agentAccountGet))
	m.HandleFunc("GET /agent/accounts/{uid}/quota", p.agentAuth(p.agentAccountQuota))
	m.HandleFunc("POST /agent/accounts/{uid}/check", p.agentAuth(p.agentAccountCheck))
	m.HandleFunc("POST /agent/accounts/{uid}/liveness", p.agentAuth(p.agentAccountLiveness))
	m.HandleFunc("POST /agent/accounts/{uid}/proxy", p.agentAuth(p.agentAccountSetProxy))
	m.HandleFunc("DELETE /agent/accounts/{uid}/proxy", p.agentAuth(p.agentAccountDeleteProxy))
	m.HandleFunc("GET /agent/providers/usage", p.agentAuth(p.agentProvidersUsage))
	m.HandleFunc("GET /agent/providers/accounts", p.agentAuth(p.agentProvidersList))
	m.HandleFunc("POST /agent/providers/accounts/import", p.agentAuth(p.agentProvidersImport))
	m.HandleFunc("POST /agent/providers/accounts/check", p.agentAuth(p.agentProvidersCheckBatch))
	m.HandleFunc("DELETE /agent/providers/accounts", p.agentAuth(p.agentProvidersDeleteBulk))
	m.HandleFunc("GET /agent/providers/accounts/{id}", p.agentAuth(p.agentProviderGet))
	m.HandleFunc("POST /agent/providers/accounts/{id}", p.agentAuth(p.agentProviderUpdate))
	m.HandleFunc("DELETE /agent/providers/accounts/{id}", p.agentAuth(p.agentProviderDelete))
	m.HandleFunc("GET /agent/providers/accounts/{id}/quota", p.agentAuth(p.agentProviderQuota))
	m.HandleFunc("POST /agent/providers/accounts/{id}/check", p.agentAuth(p.agentProviderCheck))
	m.HandleFunc("POST /agent/providers/accounts/{id}/liveness", p.agentAuth(p.agentProviderLiveness))
	m.HandleFunc("POST /agent/providers/accounts/{id}/checkin", p.agentAuth(p.agentProviderCheckin))
	m.HandleFunc("GET /agent/providers/accounts/{id}/models", p.agentAuth(p.agentProviderModels))
	m.HandleFunc("POST /agent/providers/accounts/{id}/action", p.agentAuth(p.agentProviderAction))
	m.HandleFunc("POST /agent/providers/accounts/{id}/proxy", p.agentAuth(p.agentProviderSetProxy))
	m.HandleFunc("DELETE /agent/providers/accounts/{id}/proxy", p.agentAuth(p.agentProviderUnsetProxy))
	m.HandleFunc("POST /agent/providers/accounts/{id}/raccoon/mobile-reward", p.agentAuth(p.agentProviderRaccoonReward))
	m.HandleFunc("GET /agent/proxies", p.agentAuth(p.agentProxiesList))
	m.HandleFunc("POST /agent/proxies", p.agentAuth(p.agentProxyAdd))
	m.HandleFunc("POST /agent/proxies/assign", p.agentAuth(p.agentProxiesAssign))
	m.HandleFunc("POST /agent/proxies/rebalance", p.agentAuth(p.agentProxiesRebalance))
	m.HandleFunc("POST /agent/proxies/{id}/accounts", p.agentAuth(p.agentProxyAccounts))
	m.HandleFunc("POST /agent/proxies/{id}/test", p.agentAuth(p.agentProxyTest))
	m.HandleFunc("DELETE /agent/proxies/{id}", p.agentAuth(p.agentProxyDelete))
	m.HandleFunc("GET /agent/pools", p.agentAuth(p.agentPoolsList))
	m.HandleFunc("POST /agent/pools", p.agentAuth(p.agentPoolCreate))
	m.HandleFunc("POST /agent/pools/{id}/rebalance", p.agentAuth(p.agentPoolRebalance))
	m.HandleFunc("DELETE /agent/pools/{id}", p.agentAuth(p.agentPoolDelete))
}

// agentAuth 鉴权：Authorization: Bearer 或 x-api-key，只认独立的 agent_api_key。
// 未配置时 /agent/* 停用（403），管理员 api_key 不能访问这里。
func (p *Panel) agentAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := p.agentAPIKey()
		if key == "" {
			writeAgentErr(w, http.StatusForbidden, "agent api key not configured")
			return
		}
		tok := httpauth.Token(r, true)
		if !httpauth.VerifyTokenAny(tok, key, "") {
			writeAgentErr(w, http.StatusForbidden, "invalid or missing agent api key")
			return
		}
		next(w, r)
	}
}

func decodeAgentJSON(r *http.Request, v any) error {
	err := json.NewDecoder(io.LimitReader(r.Body, agentBodyLimit)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (p *Panel) agentProxiesReady(w http.ResponseWriter) bool {
	if p.cfg.Proxies == nil {
		writeAgentErr(w, http.StatusNotImplemented, "proxy pool not available")
		return false
	}
	return true
}

// agentProxyRef 账号绑定的代理信息（地址已打码）。
type agentProxyRef struct {
	Pool      string `json:"pool,omitempty"`
	PoolName  string `json:"pool_name,omitempty"`
	ProxyID   string `json:"proxy_id,omitempty"`
	ProxyName string `json:"proxy_name,omitempty"`
	URLMasked string `json:"url_masked,omitempty"`
	Manual    bool   `json:"manual,omitempty"`
	ExitIP    string `json:"exit_ip,omitempty"`
	ExitGeo   string `json:"exit_geo,omitempty"`
	Waiting   bool   `json:"waiting,omitempty"`
	Blocked   string `json:"blocked,omitempty"`
}

type agentQuota struct {
	Credits                  int64     `json:"credits"`
	CreditsTotal             int64     `json:"credits_total"`
	CreditsExpiring          int64     `json:"credits_expiring,omitempty"`
	CreditsEarliestExpiry    time.Time `json:"credits_earliest_expiry,omitempty"`
	CreditsEarliestRemaining int64     `json:"credits_earliest_remaining,omitempty"`
}

// agentAccount 对外的账号视图：脱敏状态 + 代理摘要，不含 access/refresh token。
type agentAccount struct {
	UID                      string                  `json:"uid"`
	Nickname                 string                  `json:"nickname,omitempty"`
	Note                     string                  `json:"note,omitempty"`
	Realm                    string                  `json:"realm,omitempty"`
	Enterprise               bool                    `json:"enterprise,omitempty"`
	Status                   string                  `json:"status"`
	Healthy                  bool                    `json:"healthy"`
	Enabled                  bool                    `json:"enabled"`
	Cooling                  bool                    `json:"cooling"`
	CoolKind                 string                  `json:"cool_kind,omitempty"`
	CoolRemainingSec         int64                   `json:"cool_remaining_sec,omitempty"`
	Disabled                 bool                    `json:"disabled"`
	DisabledReason           string                  `json:"disabled_reason,omitempty"`
	Paused                   bool                    `json:"paused"`
	ProxyBlocked             string                  `json:"proxy_blocked,omitempty"`
	Reason                   string                  `json:"reason,omitempty"`
	Credits                  int64                   `json:"credits"`
	CreditsTotal             int64                   `json:"credits_total"`
	CreditsExpiring          int64                   `json:"credits_expiring,omitempty"`
	CreditsEarliestExpiry    time.Time               `json:"credits_earliest_expiry,omitempty"`
	CreditsEarliestRemaining int64                   `json:"credits_earliest_remaining,omitempty"`
	Priority                 int                     `json:"priority"`
	Groups                   []string                `json:"groups,omitempty"`
	BlockedModels            []pool.BlockedModel     `json:"blocked_models,omitempty"`
	RateLimitedModels        []pool.RateLimitedModel `json:"rate_limited_models,omitempty"`
	SuccessCount             int64                   `json:"success_count"`
	ErrTotal                 int64                   `json:"err_total"`
	InFlight                 int                     `json:"in_flight"`
	LastSuccess              time.Time               `json:"last_success,omitempty"`
	LastErr                  time.Time               `json:"last_err,omitempty"`
	LastLiveness             *pool.LivenessResult    `json:"last_liveness,omitempty"`
	Proxy                    *agentProxyRef          `json:"proxy,omitempty"`
	HasProxy                 bool                    `json:"has_proxy"`
}

func agentStatusOf(st pool.Status) string {
	switch {
	case st.Disabled:
		return "disabled"
	case st.Paused:
		return "paused"
	case st.ProxyBlocked != "":
		return "proxy_blocked"
	case st.Cooling:
		return "cooling"
	default:
		return "healthy"
	}
}

func agentAccountFrom(st pool.Status, ref agentProxyRef, hasRef bool) agentAccount {
	status := agentStatusOf(st)
	acc := agentAccount{
		UID: st.UID, Nickname: st.Nickname, Note: st.Note, Realm: st.Realm,
		Enterprise: st.Enterprise, Status: status, Healthy: status == "healthy",
		Enabled: !st.Disabled, Cooling: st.Cooling, CoolKind: st.CoolKind,
		CoolRemainingSec: st.CoolRemaining, Disabled: st.Disabled,
		DisabledReason: st.DisabledReason, Paused: st.Paused,
		ProxyBlocked: st.ProxyBlocked, Reason: st.Reason,
		Credits: st.Credits, CreditsTotal: st.CreditsTotal,
		CreditsExpiring: st.CreditsExpiring, CreditsEarliestExpiry: st.CreditsEarliestExpiry,
		CreditsEarliestRemaining: st.CreditsEarliestRemaining,
		Priority:                 st.Priority, Groups: st.Groups, BlockedModels: st.BlockedModels,
		RateLimitedModels: st.RateLimitedModels,
		SuccessCount:      st.SuccessCount, ErrTotal: st.ErrTotal, InFlight: st.InFlight,
		LastSuccess: st.LastSuccessTime, LastErr: st.LastErrTime,
		LastLiveness: st.LastLiveness,
		HasProxy:     hasRef && (ref.ProxyID != "" || ref.Pool != "" || ref.Waiting),
	}
	if hasRef && (ref.ProxyID != "" || ref.Pool != "" || ref.Waiting || ref.Blocked != "" || ref.ProxyName != "") {
		r := ref
		acc.Proxy = &r
	}
	return acc
}

func agentQuotaFrom(st pool.Status) agentQuota {
	return agentQuota{
		Credits: st.Credits, CreditsTotal: st.CreditsTotal,
		CreditsExpiring: st.CreditsExpiring, CreditsEarliestExpiry: st.CreditsEarliestExpiry,
		CreditsEarliestRemaining: st.CreditsEarliestRemaining,
	}
}

func (p *Panel) agentProxyRefs() map[string]agentProxyRef {
	out := map[string]agentProxyRef{}
	if p.cfg.Proxies == nil {
		return out
	}
	view, accounts := p.proxyAccountsAndView()
	urls := make(map[string]string, len(view.Proxies))
	for _, px := range view.Proxies {
		urls[px.ID] = px.URL
	}
	for uid, av := range accounts {
		ref := agentProxyRef{
			Pool: av.Pool, PoolName: av.PoolName, ProxyID: av.Proxy,
			ProxyName: av.ProxyName, Manual: av.Manual, ExitIP: av.ExitIP,
			ExitGeo: av.ExitGeo, Waiting: av.Waiting, Blocked: av.Blocked,
		}
		if av.Proxy != "" {
			ref.URLMasked = urls[av.Proxy]
		}
		out[uid] = ref
	}
	return out
}

func (p *Panel) agentAccountFor(uid string, refs map[string]agentProxyRef) (agentAccount, bool) {
	st, ok := p.cfg.Pool.Status(uid)
	if !ok {
		return agentAccount{}, false
	}
	ref, has := refs[uid]
	return agentAccountFrom(st, ref, has), true
}

func (p *Panel) agentAccount(uid string) (agentAccount, bool) {
	return p.agentAccountFor(uid, p.agentProxyRefs())
}

func (p *Panel) agentStatus(w http.ResponseWriter, r *http.Request) {
	total, healthy, cooling, disabled, paused, proxyBlocked, inFlightFull := p.cfg.Pool.CountsDetailedWithPaused()
	sticky := 0
	if p.cfg.StickyCount != nil {
		sticky = p.cfg.StickyCount()
	}
	resp := map[string]any{
		"ok":            true,
		"version":       p.cfg.Version,
		"uptime_sec":    int(time.Since(p.started).Seconds()),
		"auth_required": p.apiKeySet(),
		"accounts": map[string]any{
			"total": total, "healthy": healthy, "cooling": cooling,
			"disabled": disabled, "paused": paused, "proxy_blocked": proxyBlocked,
			"in_flight_full": inFlightFull, "sticky_sessions": sticky,
		},
	}
	if p.cfg.Proxies == nil {
		resp["proxies"] = nil
	} else {
		v := p.cfg.Proxies.View()
		usable := 0
		for _, px := range v.Proxies {
			if px.Usable {
				usable++
			}
		}
		resp["proxies"] = map[string]any{
			"pools": len(v.Pools), "proxies": len(v.Proxies),
			"healthy_proxies": usable, "require_bound": v.Settings.RequireBound,
			"warnings": v.Warnings,
		}
	}
	if p.cfg.Providers == nil {
		resp["providers"] = nil
	} else {
		resp["providers"] = p.agentProviderCounts()
	}
	writeAgentJSON(w, http.StatusOK, resp)
}

func agentFilterMatch(acc agentAccount, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, f := range filters {
		switch f {
		case "enabled":
			if acc.Enabled {
				return true
			}
		case "disabled":
			if acc.Disabled {
				return true
			}
		case "healthy":
			if acc.Healthy {
				return true
			}
		case "cooling":
			if acc.Cooling {
				return true
			}
		case "paused":
			if acc.Paused {
				return true
			}
		case "proxy_blocked":
			if acc.ProxyBlocked != "" {
				return true
			}
		case "error":
			if acc.Disabled && acc.DisabledReason != "" {
				return true
			}
		}
	}
	return false
}

func agentCmpTime(a, b time.Time) int {
	switch {
	case a.Before(b):
		return -1
	case a.After(b):
		return 1
	default:
		return 0
	}
}

func sortAgentAccounts(rows []agentAccount, field, order string) {
	if field == "" {
		field = "uid"
	}
	desc := strings.EqualFold(order, "desc")
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		var c int
		switch field {
		case "credits":
			c = cmp.Compare(a.Credits, b.Credits)
		case "credits_total":
			c = cmp.Compare(a.CreditsTotal, b.CreditsTotal)
		case "success_count":
			c = cmp.Compare(a.SuccessCount, b.SuccessCount)
		case "err_total":
			c = cmp.Compare(a.ErrTotal, b.ErrTotal)
		case "priority":
			c = cmp.Compare(a.Priority, b.Priority)
		case "last_success":
			c = agentCmpTime(a.LastSuccess, b.LastSuccess)
		case "last_err":
			c = agentCmpTime(a.LastErr, b.LastErr)
		case "nickname":
			c = strings.Compare(strings.ToLower(a.Nickname), strings.ToLower(b.Nickname))
		default:
			c = strings.Compare(a.UID, b.UID)
		}
		if desc {
			c = -c
		}
		return c < 0
	})
}

func (p *Panel) agentAccountsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	refs := p.agentProxyRefs()
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	var filters []string
	for _, f := range strings.Split(q.Get("filter"), ",") {
		if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
			filters = append(filters, f)
		}
	}
	states := p.cfg.Pool.List()
	rows := make([]agentAccount, 0, len(states))
	for _, st := range states {
		ref, has := refs[st.UID]
		acc := agentAccountFrom(st, ref, has)
		if search != "" {
			hay := strings.ToLower(acc.UID + " " + acc.Nickname + " " + acc.Note)
			if !strings.Contains(hay, search) {
				continue
			}
		}
		if !agentFilterMatch(acc, filters) {
			continue
		}
		rows = append(rows, acc)
	}
	sortAgentAccounts(rows, q.Get("sort"), q.Get("order"))
	total := len(rows)
	page, limit, start, end := agentPage(q, total)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "rows": rows[start:end], "total": total, "page": page, "limit": limit,
	})
}

// agentPage 解析 page / limit 查询参数并把区间夹到 [0,total]（账号列表接口共用）。
func agentPage(q url.Values, total int) (page, limit, start, end int) {
	page, limit = 1, 100
	if v, err := strconv.Atoi(q.Get("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 {
		limit = v
	}
	if limit > 1000 {
		limit = 1000
	}
	start = (page - 1) * limit
	if start > total {
		start = total
	}
	end = start + limit
	if end > total {
		end = total
	}
	return
}

func (p *Panel) agentAccountGet(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	acc, ok := p.agentAccount(uid)
	if !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	st, _ := p.cfg.Pool.Status(uid)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "account": acc, "quota": agentQuotaFrom(st),
	})
}

// agentBalance 刷新单号余额并写回池；返回上游错误（由调用方决定 HTTP 状态）。
func (p *Panel) agentBalance(uid string) (agentAccount, agentQuota, error) {
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		return agentAccount{}, agentQuota{}, errAccountNotFound
	}
	remain, total, expiring, earliestAt, earliestRemaining, err := p.cfg.Upstream.UserResourceDetailedWithExpiry(a, p.expiringSoonWindow())
	if err != nil {
		return agentAccount{}, agentQuota{}, err
	}
	p.cfg.Pool.SetCreditsDetailed(uid, remain, total, expiring, earliestAt, earliestRemaining)
	st, ok := p.cfg.Pool.Status(uid)
	if !ok {
		return agentAccount{}, agentQuota{}, errAccountNotFound
	}
	refs := p.agentProxyRefs()
	ref, has := refs[uid]
	return agentAccountFrom(st, ref, has), agentQuotaFrom(st), nil
}

func (p *Panel) agentAccountQuota(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	acc, quota, err := p.agentBalance(uid)
	if err != nil {
		if errors.Is(err, errAccountNotFound) {
			writeAgentErr(w, http.StatusNotFound, "account not found")
		} else {
			writeAgentErr(w, http.StatusBadGateway, "user resource: "+err.Error())
		}
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "alive": true, "account": acc, "quota": quota,
	})
}

// agentCheckResult 单号检查：刷新余额（不消耗积分），可选再跑一次真实测活。
func (p *Panel) agentCheckResult(ctx context.Context, uid string, liveness bool, model string) map[string]any {
	res := map[string]any{"ok": true, "uid": uid, "alive": false}
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		return map[string]any{"ok": false, "uid": uid, "error": "account not found"}
	}
	acc, quota, err := p.agentBalance(uid)
	if err != nil {
		res["error"] = err.Error()
	} else {
		res["alive"] = true
		res["account"] = acc
		res["quota"] = quota
	}
	if liveness {
		lres, reply, lerr := p.cfg.Scheduler.TestAccount(ctx, uid, strings.TrimSpace(model))
		if lerr != nil {
			res["liveness_error"] = lerr.Error()
		} else {
			res["liveness"] = lres
			res["reply"] = reply
		}
		if st, ok := p.cfg.Pool.Status(uid); ok {
			refs := p.agentProxyRefs()
			ref, has := refs[uid]
			res["account"] = agentAccountFrom(st, ref, has)
			res["quota"] = agentQuotaFrom(st)
		}
	}
	return res
}

func (p *Panel) agentAccountCheck(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	var in struct {
		Liveness bool   `json:"liveness"`
		Model    string `json:"model"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if in.Liveness && p.cfg.Scheduler == nil {
		writeAgentErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	writeAgentJSON(w, http.StatusOK, p.agentCheckResult(context.WithoutCancel(r.Context()), uid, in.Liveness, in.Model))
}

func (p *Panel) agentAccountsCheckBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UIDs     []string `json:"uids"`
		IDs      []string `json:"ids"`
		All      bool     `json:"all"`
		Liveness bool     `json:"liveness"`
		Model    string   `json:"model"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if in.Liveness && p.cfg.Scheduler == nil {
		writeAgentErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	uids := in.UIDs
	if len(uids) == 0 {
		uids = in.IDs
	}
	if in.All {
		uids = uids[:0]
		for _, st := range p.cfg.Pool.List() {
			uids = append(uids, st.UID)
		}
	}
	if len(uids) == 0 {
		writeAgentErr(w, http.StatusBadRequest, "uids or all is required")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	results := make([]map[string]any, len(uids))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, uid := range uids {
		wg.Add(1)
		go func(i int, uid string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = p.agentCheckResult(ctx, uid, in.Liveness, in.Model)
		}(i, uid)
	}
	wg.Wait()
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}

func (p *Panel) agentAccountLiveness(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	if p.cfg.Scheduler == nil {
		writeAgentErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	var in struct {
		Model string `json:"model"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	res, reply, err := p.cfg.Scheduler.TestAccount(context.WithoutCancel(r.Context()), uid, strings.TrimSpace(in.Model))
	if err != nil {
		writeAgentErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	acc, _ := p.agentAccount(uid)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "result": res, "reply": reply, "account": acc,
	})
}

func (p *Panel) agentProxyID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || p.cfg.Proxies == nil {
		return ""
	}
	for _, px := range p.cfg.Proxies.View().Proxies {
		if px.ID == s || px.Name == s {
			return px.ID
		}
	}
	return ""
}

func (p *Panel) agentProxyView(id string) *proxies.ProxyView {
	if p.cfg.Proxies == nil {
		return nil
	}
	view := p.cfg.Proxies.View()
	for i := range view.Proxies {
		if view.Proxies[i].ID == id {
			px := view.Proxies[i]
			return &px
		}
	}
	return nil
}

type agentProxyBindBody struct {
	Pool    string `json:"pool"`
	PoolID  string `json:"pool_id"`
	ProxyID string `json:"proxy_id"`
	Proxy   string `json:"proxy"`
	Unbind  bool   `json:"unbind"`
}

func (p *Panel) agentBindTarget(in agentProxyBindBody) (proxies.BindTarget, int, string) {
	if in.Unbind {
		return proxies.BindTarget{Unbind: true}, http.StatusOK, ""
	}
	pool := strings.TrimSpace(in.Pool)
	if pool == "" {
		pool = strings.TrimSpace(in.PoolID)
	}
	if pool != "" {
		id := p.cfg.Proxies.PoolByName(pool)
		if id == "" {
			return proxies.BindTarget{}, http.StatusNotFound, "pool not found"
		}
		return proxies.BindTarget{Pool: id}, http.StatusOK, ""
	}
	px := strings.TrimSpace(in.ProxyID)
	if px == "" {
		px = strings.TrimSpace(in.Proxy)
	}
	if px != "" {
		id := p.agentProxyID(px)
		if id == "" {
			return proxies.BindTarget{}, http.StatusNotFound, "proxy not found"
		}
		return proxies.BindTarget{Proxy: id}, http.StatusOK, ""
	}
	return proxies.BindTarget{}, http.StatusBadRequest, "pool or proxy_id is required"
}

func (p *Panel) agentAccountSetProxy(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if !p.agentProxiesReady(w) {
		return
	}
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	var in agentProxyBindBody
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	target, status, msg := p.agentBindTarget(in)
	if msg != "" {
		writeAgentErr(w, status, msg)
		return
	}
	res, err := p.cfg.Proxies.Bind([]string{uid}, target)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	acc, _ := p.agentAccount(uid)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res[0], "account": acc})
}

func (p *Panel) agentAccountDeleteProxy(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if !p.agentProxiesReady(w) {
		return
	}
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	res, err := p.cfg.Proxies.Bind([]string{uid}, proxies.BindTarget{Unbind: true})
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	acc, _ := p.agentAccount(uid)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res[0], "account": acc})
}

func (p *Panel) agentProxiesList(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	v := p.cfg.Proxies.View()
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "settings": v.Settings, "pools": v.Pools, "proxies": v.Proxies,
		"default_exit": v.DefaultExit, "warnings": v.Warnings,
	})
}

func (p *Panel) agentProxyAdd(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	var in struct {
		URL       string     `json:"url"`
		Proxy     string     `json:"proxy"`
		Name      string     `json:"name"`
		Pool      string     `json:"pool"`
		Scheme    string     `json:"scheme"`
		ExpiresAt *time.Time `json:"expires_at"`
		Text      string     `json:"text"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	text := strings.TrimSpace(in.Text)
	rawURL := strings.TrimSpace(in.URL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(in.Proxy)
	}
	if text == "" {
		if rawURL == "" {
			writeAgentErr(w, http.StatusBadRequest, "url or text is required")
			return
		}
		text = rawURL
		if name := strings.TrimSpace(in.Name); name != "" {
			text += " " + name
		}
	}
	pool := strings.TrimSpace(in.Pool)
	if pool == "" {
		view := p.cfg.Proxies.View()
		if len(view.Pools) == 1 {
			pool = view.Pools[0].ID
		} else {
			writeAgentErr(w, http.StatusBadRequest, "pool is required")
			return
		}
	}
	if id := p.cfg.Proxies.PoolByName(pool); id != "" {
		pool = id
	}
	scheme := strings.ToLower(strings.TrimSpace(in.Scheme))
	if scheme == "" {
		scheme = "http"
	}
	res, err := p.cfg.Proxies.Import(text, scheme, pool, in.ExpiresAt)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	resp := map[string]any{
		"ok": true, "added": res.Added, "lines": res.Lines, "existing": len(res.Added) == 0,
	}
	if len(res.Added) > 0 {
		resp["id"] = res.Added[0]
		if pv := p.agentProxyView(res.Added[0]); pv != nil {
			resp["url"] = pv.URL
		}
	}
	writeAgentJSON(w, http.StatusOK, resp)
}

func (p *Panel) agentProxiesAssign(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	var in struct {
		UIDs    []string `json:"uids"`
		IDs     []string `json:"ids"`
		Pool    string   `json:"pool"`
		PoolID  string   `json:"pool_id"`
		ProxyID string   `json:"proxy_id"`
		Proxy   string   `json:"proxy"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	target, status, msg := p.agentBindTarget(agentProxyBindBody{
		Pool: in.Pool, PoolID: in.PoolID, ProxyID: in.ProxyID, Proxy: in.Proxy,
	})
	if msg != "" {
		writeAgentErr(w, status, msg)
		return
	}
	uids := in.UIDs
	if len(uids) == 0 {
		uids = in.IDs
	}
	if len(uids) == 0 {
		for _, st := range p.cfg.Pool.List() {
			if p.cfg.Proxies.Binding(st.UID).Empty() {
				uids = append(uids, st.UID)
			}
		}
	}
	for _, uid := range uids {
		if _, ok := p.cfg.Pool.Status(uid); !ok {
			writeAgentErr(w, http.StatusNotFound, "account not found: "+uid)
			return
		}
	}
	res, err := p.cfg.Proxies.Bind(uids, target)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	assigned, skipped := 0, 0
	for _, one := range res {
		if one.Error != "" {
			skipped++
		} else {
			assigned++
		}
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "assigned": assigned, "skipped": skipped, "results": res,
	})
}

func (p *Panel) agentProxiesRebalance(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	var in struct {
		Pool   string `json:"pool"`
		PoolID string `json:"pool_id"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	pool := strings.TrimSpace(in.Pool)
	if pool == "" {
		pool = strings.TrimSpace(in.PoolID)
	}
	if pool == "" {
		writeAgentErr(w, http.StatusBadRequest, "pool is required")
		return
	}
	id := p.cfg.Proxies.PoolByName(pool)
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "pool not found")
		return
	}
	n, err := p.cfg.Proxies.Rebalance(id)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "moved": n})
}

func (p *Panel) agentProxyAccounts(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	id := p.agentProxyID(r.PathValue("id"))
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	var in struct {
		UIDs []string `json:"uids"`
		IDs  []string `json:"ids"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	uids := in.UIDs
	if len(uids) == 0 {
		uids = in.IDs
	}
	if len(uids) == 0 {
		writeAgentErr(w, http.StatusBadRequest, "uids is required")
		return
	}
	for _, uid := range uids {
		if _, ok := p.cfg.Pool.Status(uid); !ok {
			writeAgentErr(w, http.StatusNotFound, "account not found: "+uid)
			return
		}
	}
	res, err := p.cfg.Proxies.Bind(uids, proxies.BindTarget{Proxy: id})
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "proxy_id": id, "results": res})
}

func (p *Panel) agentProxyTest(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	id := p.agentProxyID(r.PathValue("id"))
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), proxyTestTimeout)
	defer cancel()
	if err := p.cfg.Proxies.TestNow(ctx, id); err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	resp := map[string]any{"ok": true, "id": id}
	if pv := p.agentProxyView(id); pv != nil {
		resp["proxy"] = pv
		resp["url"] = pv.URL
	}
	writeAgentJSON(w, http.StatusOK, resp)
}

func (p *Panel) agentProxyDelete(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	id := p.agentProxyID(r.PathValue("id"))
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	n, err := p.cfg.Proxies.DeleteProxies([]string{id})
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": n})
}

func (p *Panel) agentPoolsList(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	v := p.cfg.Proxies.View()
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "pools": v.Pools, "settings": v.Settings})
}

func (p *Panel) agentPoolCreate(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	var in proxies.PoolInput
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	id, err := p.cfg.Proxies.CreatePool(in)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (p *Panel) agentPoolRebalance(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	id := p.cfg.Proxies.PoolByName(r.PathValue("id"))
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "pool not found")
		return
	}
	n, err := p.cfg.Proxies.Rebalance(id)
	if err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "moved": n})
}

// agentAccountDelete DELETE /agent/accounts/{uid}：把一个号从号池移除（出池 + 删凭证文件）。
// 号占的代理位子会立刻补给等代理的号。凭证文件删不掉不算失败，原因放在 file_error。
func (p *Panel) agentAccountDelete(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := p.cfg.Pool.Status(uid); !ok {
		writeAgentErr(w, http.StatusNotFound, "account not found")
		return
	}
	fileErr, err := p.doAccountAction("remove", uid)
	if err != nil {
		writeAgentErr(w, http.StatusNotFound, err.Error())
		return
	}
	resp := map[string]any{"ok": true, "deleted": 1, "uid": uid}
	if fileErr != "" {
		resp["file_error"] = fileErr
	}
	writeAgentJSON(w, http.StatusOK, resp)
}

// agentAccountsDelete DELETE /agent/accounts：批量移除。Body（都可省）：
//
//	{"uids":["u1","u2"]}   指定号
//	{"filter":"disabled"}  先按列表同一套 filter 筛，再全删（配合 uid 取并集）
//	{"all":true}           池里全部号
//
// 逐号执行，一个号失败不影响其余的号，返回 {ok:成功个数, deleted, failed:[{uid,error}], file_errors:[{uid,error}]}。
func (p *Panel) agentAccountsDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UIDs   []string `json:"uids"`
		IDs    []string `json:"ids"`
		Filter string   `json:"filter"`
		All    bool     `json:"all"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	uids := in.UIDs
	if len(uids) == 0 {
		uids = in.IDs
	}
	var filters []string
	for _, f := range strings.Split(in.Filter, ",") {
		if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
			filters = append(filters, f)
		}
	}
	if in.All || len(filters) > 0 {
		refs := p.agentProxyRefs()
		for _, st := range p.cfg.Pool.List() {
			ref, has := refs[st.UID]
			if !agentFilterMatch(agentAccountFrom(st, ref, has), filters) {
				continue
			}
			uids = append(uids, st.UID)
		}
	}
	if len(uids) == 0 {
		writeAgentErr(w, http.StatusBadRequest, "uids, filter or all is required")
		return
	}
	seen := make(map[string]bool, len(uids))
	var failed, fileErrs []map[string]any
	deleted := 0
	for _, uid := range uids {
		if seen[uid] {
			continue
		}
		seen[uid] = true
		fileErr, err := p.doAccountAction("remove", uid)
		switch {
		case err != nil:
			failed = append(failed, map[string]any{"uid": uid, "error": err.Error()})
		case fileErr != "":
			deleted++
			fileErrs = append(fileErrs, map[string]any{"uid": uid, "error": fileErr})
		default:
			deleted++
		}
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": deleted > 0, "deleted": deleted,
		"failed": failed, "file_errors": fileErrs,
	})
}

// agentPoolDelete DELETE /agent/pools/{id}：删池（池里还有代理时回 400）。
func (p *Panel) agentPoolDelete(w http.ResponseWriter, r *http.Request) {
	if !p.agentProxiesReady(w) {
		return
	}
	id := p.cfg.Proxies.PoolByName(r.PathValue("id"))
	if id == "" {
		writeAgentErr(w, http.StatusNotFound, "pool not found")
		return
	}
	if err := p.cfg.Proxies.DeletePool(id); err != nil {
		writeAgentProxyErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": 1, "id": id})
}

// readAgentImportBody 读取并解析 /agent 导入请求体（单个对象、数组或 {"accounts":[...]} 包装）。
// pool 取自查询参数或包装里的 proxy_pool，只对 WorkBuddy 账号生效。
func readAgentImportBody(r *http.Request) (items []importItem, pool string, status int, msg string) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, agentBodyLimit))
	if err != nil {
		return nil, "", http.StatusBadRequest, "read body: " + err.Error()
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, "", http.StatusBadRequest, "empty body"
	}
	pool = strings.TrimSpace(r.URL.Query().Get("proxy_pool"))
	if raw[0] == '{' {
		var probe map[string]json.RawMessage
		if json.Unmarshal(raw, &probe) == nil {
			if inner, ok := probe["accounts"]; ok {
				raw = bytes.TrimSpace(inner)
				if pp, ok := probe["proxy_pool"]; ok {
					var s string
					if json.Unmarshal(pp, &s) == nil && strings.TrimSpace(s) != "" {
						pool = strings.TrimSpace(s)
					}
				}
			}
		}
	}
	items, err = splitImportItems(raw)
	if err != nil {
		return nil, "", http.StatusBadRequest, err.Error()
	}
	if len(items) == 0 {
		return nil, "", http.StatusBadRequest, "文件为空或数组没有账号"
	}
	return items, pool, http.StatusOK, ""
}

func (p *Panel) agentAccountsImport(w http.ResponseWriter, r *http.Request) {
	items, pool, status, msg := readAgentImportBody(r)
	if msg != "" {
		writeAgentErr(w, status, msg)
		return
	}
	resp, status, msg := p.importAgentItems(r.Context(), items, pool)
	if msg != "" {
		writeAgentErr(w, status, msg)
		return
	}
	writeAgentJSON(w, status, resp)
}
