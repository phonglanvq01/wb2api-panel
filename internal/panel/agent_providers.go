// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// agent_providers.go /agent/providers/* 平台账号（Trae/Qoder/小浣熊/千问办公）运维接口。
// 与 /agent/accounts 同口径：独立 agent 密钥、响应统一带 ok、代理地址打码、不返回凭证。
// 平台账号存在 providers.json，与 WorkBuddy 的 auths/ 号池分开；导入仍可用
// /agent/accounts/import 或本文件的 /agent/providers/accounts/import。

package panel

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/logfmt"
	"github.com/yreidev/workbuddy2api-panel/internal/providers"
	"github.com/yreidev/workbuddy2api-panel/internal/targets"
)

// agentProviderAccount 对外的平台账号视图：脱敏状态 + 代理摘要，不含任何凭证。
type agentProviderAccount struct {
	ID                string                         `json:"id"`
	Targets           []string                       `json:"targets"`
	Name              string                         `json:"name"`
	Groups            []string                       `json:"groups,omitempty"`
	Priority          int                            `json:"priority"`
	Status            string                         `json:"status"`
	Healthy           bool                           `json:"healthy"`
	Enabled           bool                           `json:"enabled"`
	Disabled          bool                           `json:"disabled"`
	ManualDisabled    bool                           `json:"manual_disabled,omitempty"`
	Paused            bool                           `json:"paused"`
	ProxyBlocked      string                         `json:"proxy_blocked,omitempty"`
	Cooling           bool                           `json:"cooling"`
	CoolUntil         time.Time                      `json:"cool_until,omitzero"`
	InFlight          int                            `json:"in_flight"`
	Error             string                         `json:"error,omitempty"`
	BlockedModels     []string                       `json:"blocked_models,omitempty"`
	AutoBlockedModels []providers.AutoBlockedModel   `json:"auto_blocked_models,omitempty"`
	LivenessModel     string                         `json:"liveness_model,omitempty"`
	CheckinDeviceID   string                         `json:"checkin_device_id,omitempty"`
	LastLiveness      *providers.LivenessResult      `json:"last_liveness,omitempty"`
	LastCheckin       *providers.CheckinStatus       `json:"last_checkin,omitempty"`
	Quota             *providers.QuotaStatus         `json:"quota,omitempty"`
	MobileReward      *providers.RaccoonRewardStatus `json:"mobile_reward,omitempty"`
	Proxy             *agentProxyRef                 `json:"proxy,omitempty"`
	HasProxy          bool                           `json:"has_proxy"`
}

func (p *Panel) agentProvidersReady(w http.ResponseWriter) bool {
	if p.cfg.Providers == nil {
		writeAgentErr(w, http.StatusNotImplemented, "平台账号管理未启用")
		return false
	}
	return true
}

func agentProviderStatusOf(av providers.AccountView, ref agentProxyRef, now time.Time) string {
	switch {
	case av.Disabled:
		return "disabled"
	case av.Paused:
		return "paused"
	case ref.Blocked != "":
		return "proxy_blocked"
	case av.CoolUntil.After(now):
		return "cooling"
	default:
		return "healthy"
	}
}

func agentProviderAccountFrom(av providers.AccountView, ref agentProxyRef, hasRef bool, now time.Time) agentProviderAccount {
	status := agentProviderStatusOf(av, ref, now)
	acc := agentProviderAccount{
		ID: av.ID, Targets: av.Targets, Name: av.Name, Groups: av.Groups,
		Priority: av.Priority, Status: status, Healthy: status == "healthy",
		Enabled: !av.Disabled, Disabled: av.Disabled, ManualDisabled: av.ManualDisabled,
		Paused: av.Paused, ProxyBlocked: ref.Blocked,
		Cooling: av.CoolUntil.After(now), CoolUntil: av.CoolUntil,
		InFlight: av.InFlight, Error: av.Error,
		BlockedModels: av.BlockedModels, AutoBlockedModels: av.AutoBlockedModels,
		LivenessModel: av.LivenessModel, CheckinDeviceID: av.CheckinDeviceID,
		LastLiveness: av.LastLiveness, LastCheckin: av.LastCheckin,
		Quota: av.Quota, MobileReward: av.MobileReward,
		HasProxy: hasRef && (ref.ProxyID != "" || ref.Pool != "" || ref.Waiting),
	}
	if hasRef && (ref.ProxyID != "" || ref.Pool != "" || ref.Waiting || ref.Blocked != "" || ref.ProxyName != "") {
		r := ref
		acc.Proxy = &r
	}
	return acc
}

func (p *Panel) agentProviderView(id string) (agentProviderAccount, bool) {
	if p.cfg.Providers == nil {
		return agentProviderAccount{}, false
	}
	now := time.Now()
	refs := p.agentProxyRefs()
	for _, av := range p.cfg.Providers.List() {
		if av.ID == id {
			ref, has := refs[av.ID]
			return agentProviderAccountFrom(av, ref, has, now), true
		}
	}
	return agentProviderAccount{}, false
}

// agentProviderCounts 给 /agent/status 用的平台账号计数（与列表状态口径一致）。
func (p *Panel) agentProviderCounts() map[string]any {
	now := time.Now()
	refs := p.agentProxyRefs()
	var total, healthy, cooling, disabled, paused, proxyBlocked int
	for _, av := range p.cfg.Providers.List() {
		ref, has := refs[av.ID]
		acc := agentProviderAccountFrom(av, ref, has, now)
		total++
		if acc.Healthy {
			healthy++
		}
		if acc.Cooling {
			cooling++
		}
		if acc.Disabled {
			disabled++
		}
		if acc.Paused {
			paused++
		}
		if acc.ProxyBlocked != "" {
			proxyBlocked++
		}
	}
	return map[string]any{
		"total": total, "healthy": healthy, "cooling": cooling,
		"disabled": disabled, "paused": paused, "proxy_blocked": proxyBlocked,
	}
}

func agentProviderFilterMatch(acc agentProviderAccount, filters []string) bool {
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
			if acc.Error != "" {
				return true
			}
		}
	}
	return false
}

func agentLivenessTime(r *providers.LivenessResult) time.Time {
	if r == nil {
		return time.Time{}
	}
	return r.At
}

func agentCheckinTime(r *providers.CheckinStatus) time.Time {
	if r == nil {
		return time.Time{}
	}
	return r.CheckedAt
}

func sortAgentProviderAccounts(rows []agentProviderAccount, field, order string) {
	if field == "" {
		field = "id"
	}
	desc := strings.EqualFold(order, "desc")
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		var c int
		switch field {
		case "name":
			c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case "priority":
			c = cmp.Compare(a.Priority, b.Priority)
		case "in_flight":
			c = cmp.Compare(a.InFlight, b.InFlight)
		case "last_liveness":
			c = agentCmpTime(agentLivenessTime(a.LastLiveness), agentLivenessTime(b.LastLiveness))
		case "last_checkin":
			c = agentCmpTime(agentCheckinTime(a.LastCheckin), agentCheckinTime(b.LastCheckin))
		default:
			c = strings.Compare(a.ID, b.ID)
		}
		if desc {
			c = -c
		}
		return c < 0
	})
}

func (p *Panel) agentProvidersList(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	q := r.URL.Query()
	refs := p.agentProxyRefs()
	now := time.Now()
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	targetFilter := strings.TrimSpace(q.Get("target"))
	var filters []string
	for _, f := range strings.Split(q.Get("filter"), ",") {
		if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
			filters = append(filters, f)
		}
	}
	accounts := p.cfg.Providers.List()
	rows := make([]agentProviderAccount, 0, len(accounts))
	for _, av := range accounts {
		if targetFilter != "" && !slices.Contains(av.Targets, targetFilter) {
			continue
		}
		ref, has := refs[av.ID]
		acc := agentProviderAccountFrom(av, ref, has, now)
		if search != "" {
			hay := strings.ToLower(acc.ID + " " + acc.Name + " " + strings.Join(acc.Targets, " ") + " " + strings.Join(acc.Groups, " "))
			if !strings.Contains(hay, search) {
				continue
			}
		}
		if !agentProviderFilterMatch(acc, filters) {
			continue
		}
		rows = append(rows, acc)
	}
	sortAgentProviderAccounts(rows, q.Get("sort"), q.Get("order"))
	total := len(rows)
	page, limit, start, end := agentPage(q, total)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "targets": targets.All, "rows": rows[start:end], "total": total, "page": page, "limit": limit,
	})
}

func (p *Panel) agentProviderGet(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	acc, ok := p.agentProviderView(r.PathValue("id"))
	if !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (p *Panel) agentProvidersUsage(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "usage": p.cfg.Providers.Usage()})
}

// agentProvidersImport 平台账号专用导入入口：只接受带 target 的项，WorkBuddy 凭证走 /agent/accounts/import。
func (p *Panel) agentProvidersImport(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	items, _, status, msg := readAgentImportBody(r)
	if msg != "" {
		writeAgentErr(w, status, msg)
		return
	}
	summary := &importSummary{OK: true, Total: len(items), Errors: []string{}}
	var platform []importItem
	for _, it := range items {
		if _, ok := providerImportItem(it.raw); ok {
			platform = append(platform, it)
		} else {
			summary.Skipped++
			summary.Errors = append(summary.Errors, agentImportErr(it.where, "WorkBuddy 账号请使用 /agent/accounts/import"))
		}
	}
	if len(platform) > 0 {
		imported, skipped, errs, out := p.importProviderItems(r.Context(), platform)
		summary.Imported += imported
		summary.Skipped += skipped
		summary.Errors = append(summary.Errors, errs...)
		summary.PlatformAccounts = out
	}
	log.Printf("panel: import finished total=%d imported=%d skipped=%d", summary.Total, summary.Imported, summary.Skipped)
	writeAgentJSON(w, http.StatusOK, summary)
}

func (p *Panel) agentProviderQuota(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	force := agentQueryBool(r, "force")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
	defer cancel()
	status, err := p.cfg.Providers.Quota(ctx, id, force)
	if err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	acc, _ := p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "alive": status.Error == "", "account": acc, "quota": status,
	})
}

// agentProviderCheckResult 单号检查：刷新额度（force），可选再跑一次真实测活。
func (p *Panel) agentProviderCheckResult(ctx context.Context, id string, liveness bool, model string) map[string]any {
	res := map[string]any{"ok": true, "id": id, "alive": false}
	if p.cfg.Providers == nil {
		return map[string]any{"ok": false, "id": id, "error": "平台账号管理未启用"}
	}
	acc, ok := p.agentProviderView(id)
	if !ok {
		return map[string]any{"ok": false, "id": id, "error": "平台账号不存在"}
	}
	status, err := p.cfg.Providers.Quota(ctx, id, true)
	if err != nil {
		res["error"] = err.Error()
	} else {
		res["quota"] = status
		res["alive"] = status.Error == ""
		if status.Error != "" {
			res["error"] = status.Error
		}
	}
	if liveness {
		lm := strings.TrimSpace(model)
		if lm == "" {
			lm = acc.LivenessModel
		}
		switch {
		case p.cfg.ProviderLiveness == nil:
			res["liveness_error"] = "平台测活未启用"
		case lm == "":
			res["liveness_error"] = "请选择要测试的模型"
		default:
			out, lerr := p.cfg.ProviderLiveness(ctx, id, lm)
			if lerr != nil {
				res["liveness_error"] = lerr.Error()
			} else {
				res["liveness"] = out.Result
				res["reply"] = out.Reply
			}
		}
	}
	if latest, ok := p.agentProviderView(id); ok {
		res["account"] = latest
	}
	return res
}

func (p *Panel) agentProviderCheck(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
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
	if in.Liveness && p.cfg.ProviderLiveness == nil {
		writeAgentErr(w, http.StatusNotImplemented, "平台测活未启用")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 150*time.Second)
	defer cancel()
	writeAgentJSON(w, http.StatusOK, p.agentProviderCheckResult(ctx, id, in.Liveness, in.Model))
}

func (p *Panel) agentProvidersCheckBatch(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	var in struct {
		IDs      []string `json:"ids"`
		UIDs     []string `json:"uids"`
		Target   string   `json:"target"`
		All      bool     `json:"all"`
		Liveness bool     `json:"liveness"`
		Model    string   `json:"model"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if in.Liveness && p.cfg.ProviderLiveness == nil {
		writeAgentErr(w, http.StatusNotImplemented, "平台测活未启用")
		return
	}
	target := strings.TrimSpace(in.Target)
	ids := make([]string, 0, len(in.IDs)+len(in.UIDs))
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range in.IDs {
		add(id)
	}
	for _, id := range in.UIDs {
		add(id)
	}
	selected := len(ids) > 0 || in.All || target != ""
	if in.All || target != "" {
		for _, av := range p.cfg.Providers.List() {
			if in.All || slices.Contains(av.Targets, target) {
				add(av.ID)
			}
		}
	}
	if !selected {
		writeAgentErr(w, http.StatusBadRequest, "ids or all is required")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	results := make([]map[string]any, len(ids))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = p.agentProviderCheckResult(ctx, id, in.Liveness, in.Model)
		}(i, id)
	}
	wg.Wait()
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}

func (p *Panel) agentProviderLiveness(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	acc, ok := p.agentProviderView(id)
	if !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	if p.cfg.ProviderLiveness == nil {
		writeAgentErr(w, http.StatusNotImplemented, "平台测活未启用")
		return
	}
	var in struct {
		Model string `json:"model"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "测活请求格式错误："+err.Error())
		return
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = acc.LivenessModel
	}
	if model == "" {
		writeAgentErr(w, http.StatusBadRequest, "请选择要测试的模型")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 120*time.Second)
	defer cancel()
	out, err := p.cfg.ProviderLiveness(ctx, id, model)
	if err != nil {
		writeAgentErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	acc, _ = p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{
		"ok": true, "result": out.Result, "reply": out.Reply, "account": acc,
	})
}

func (p *Panel) agentProviderCheckin(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
	defer cancel()
	out, err := p.cfg.Providers.Checkin(ctx, id)
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	case errors.Is(err, providers.ErrCheckinUnsupported):
		writeAgentErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	case errors.Is(err, providers.ErrCheckinPersist):
		writeAgentErr(w, http.StatusInternalServerError, logfmt.MaskIPs(err.Error()))
		return
	case err != nil && out.Status == "":
		writeAgentErr(w, http.StatusConflict, logfmt.MaskIPs(err.Error()))
		return
	case err != nil:
		writeAgentErr(w, http.StatusBadGateway, logfmt.MaskIPs(err.Error()))
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "checkin": out})
}

func (p *Panel) agentProviderModels(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	acc, ok := p.agentProviderView(id)
	if !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	q := r.URL.Query()
	target := strings.TrimSpace(q.Get("target"))
	if target == "" {
		if len(acc.Targets) == 0 {
			writeAgentErr(w, http.StatusBadRequest, "target is required")
			return
		}
		target = acc.Targets[0]
	}
	if !slices.Contains(acc.Targets, target) {
		writeAgentErr(w, http.StatusBadRequest, "账号不属于该上游")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
	defer cancel()
	models, err := p.cfg.Providers.Models(ctx, id, target, agentQueryBool(r, "force"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		} else if errors.Is(err, providers.ErrQwenWorkDisabled) {
			writeAgentErr(w, http.StatusConflict, err.Error())
		} else {
			writeAgentErr(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "target": target, "models": models})
}

func (p *Panel) agentProviderSetProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !p.agentProvidersReady(w) {
		return
	}
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	if p.cfg.Proxies == nil {
		writeAgentErr(w, http.StatusNotImplemented, "proxy pool not available")
		return
	}
	var in agentProxyBindBody
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	proxyID := ""
	switch {
	case in.Unbind:
	case strings.TrimSpace(in.Pool) != "" || strings.TrimSpace(in.PoolID) != "":
		writeAgentErr(w, http.StatusBadRequest, "平台账号不支持绑定代理池，请使用 proxy_id")
		return
	default:
		px := strings.TrimSpace(in.ProxyID)
		if px == "" {
			px = strings.TrimSpace(in.Proxy)
		}
		if px == "" {
			writeAgentErr(w, http.StatusBadRequest, "proxy_id is required")
			return
		}
		proxyID = p.agentProxyID(px)
		if proxyID == "" {
			writeAgentErr(w, http.StatusNotFound, "proxy not found")
			return
		}
	}
	if err := p.cfg.Providers.Change(id, "proxy", "", 0, nil, proxyID); err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	acc, _ := p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (p *Panel) agentProviderUnsetProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !p.agentProvidersReady(w) {
		return
	}
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	if p.cfg.Proxies == nil {
		writeAgentErr(w, http.StatusNotImplemented, "proxy pool not available")
		return
	}
	if err := p.cfg.Providers.Change(id, "proxy", "", 0, nil, ""); err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	acc, _ := p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (p *Panel) agentProviderAction(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	var in struct {
		Action   string   `json:"action"`
		Group    string   `json:"group"`
		Priority int      `json:"priority"`
		Models   []string `json:"models"`
		ProxyID  string   `json:"proxy_id"`
		Proxy    string   `json:"proxy"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	in.Action = strings.TrimSpace(in.Action)
	if in.Action == "" {
		writeAgentErr(w, http.StatusBadRequest, "action is required")
		return
	}
	switch in.Action {
	case "join_group", "leave_group":
		in.Group = strings.TrimSpace(in.Group)
		if in.Group == "" {
			writeAgentErr(w, http.StatusBadRequest, "请选择分组")
			return
		}
		if err := p.checkGroups([]string{in.Group}); err != nil {
			writeAgentErr(w, http.StatusBadRequest, err.Error())
			return
		}
	case "proxy":
		px := strings.TrimSpace(in.ProxyID)
		if px == "" {
			px = strings.TrimSpace(in.Proxy)
		}
		in.ProxyID = ""
		if px != "" {
			if p.cfg.Proxies == nil {
				writeAgentErr(w, http.StatusBadRequest, "代理管理未启用")
				return
			}
			resolved := p.agentProxyID(px)
			if resolved == "" {
				writeAgentErr(w, http.StatusNotFound, "proxy not found")
				return
			}
			in.ProxyID = resolved
		}
	}
	if err := p.cfg.Providers.Change(id, in.Action, in.Group, in.Priority, in.Models, in.ProxyID); err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	if in.Action == "remove" {
		writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": 1, "id": id})
		return
	}
	acc, _ := p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (p *Panel) agentProviderUpdate(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	var cur providers.AccountView
	found := false
	for _, av := range p.cfg.Providers.List() {
		if av.ID == id {
			cur, found = av, true
			break
		}
	}
	if !found {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	var in struct {
		Name            *string   `json:"name"`
		Groups          *[]string `json:"groups"`
		Priority        *int      `json:"priority"`
		Disabled        *bool     `json:"disabled"`
		Paused          *bool     `json:"paused"`
		BlockedModels   *[]string `json:"blocked_models"`
		LivenessModel   *string   `json:"liveness_model"`
		CheckinDeviceID *string   `json:"checkin_device_id"`
		ProxyID         *string   `json:"proxy_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeAgentErr(w, http.StatusBadRequest, "平台账号请求格式错误："+err.Error())
		return
	}
	upd := providers.AccountInput{
		Name:            cur.Name,
		Groups:          slices.Clone(cur.Groups),
		Priority:        cur.Priority,
		Disabled:        cur.ManualDisabled,
		Paused:          cur.Paused,
		BlockedModels:   slices.Clone(cur.BlockedModels),
		LivenessModel:   cur.LivenessModel,
		CheckinDeviceID: cur.CheckinDeviceID,
		ProxyID:         cur.ProxyID,
	}
	if in.Name != nil {
		upd.Name = *in.Name
	}
	if in.Groups != nil {
		if err := p.checkGroups(*in.Groups); err != nil {
			writeAgentErr(w, http.StatusBadRequest, err.Error())
			return
		}
		upd.Groups = cleanProviderGroups(*in.Groups)
	}
	if in.Priority != nil {
		upd.Priority = *in.Priority
	}
	if in.Disabled != nil {
		upd.Disabled = *in.Disabled
	}
	if in.Paused != nil {
		upd.Paused = *in.Paused
	}
	if in.BlockedModels != nil {
		upd.BlockedModels = slices.Clone(*in.BlockedModels)
	}
	if in.LivenessModel != nil {
		upd.LivenessModel = strings.TrimSpace(*in.LivenessModel)
	}
	if in.CheckinDeviceID != nil {
		upd.CheckinDeviceID = strings.TrimSpace(*in.CheckinDeviceID)
	}
	if in.ProxyID != nil {
		pid := strings.TrimSpace(*in.ProxyID)
		if pid == "" {
			upd.ProxyID = ""
		} else {
			if p.cfg.Proxies == nil {
				writeAgentErr(w, http.StatusBadRequest, "代理管理未启用")
				return
			}
			resolved := p.agentProxyID(pid)
			if resolved == "" {
				writeAgentErr(w, http.StatusNotFound, "proxy not found")
				return
			}
			upd.ProxyID = resolved
		}
	}
	if err := p.cfg.Providers.Update(id, upd, false); err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	acc, _ := p.agentProviderView(id)
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (p *Panel) agentProviderDelete(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	if err := p.cfg.Providers.Update(id, providers.AccountInput{}, true); err != nil {
		writeAgentProviderErr(w, err)
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": 1, "id": id})
}

func (p *Panel) agentProvidersDeleteBulk(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	var in struct {
		IDs    []string `json:"ids"`
		UIDs   []string `json:"uids"`
		Target string   `json:"target"`
		All    bool     `json:"all"`
	}
	if err := decodeAgentJSON(r, &in); err != nil {
		writeAgentErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	target := strings.TrimSpace(in.Target)
	ids := make([]string, 0, len(in.IDs)+len(in.UIDs))
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range in.IDs {
		add(id)
	}
	for _, id := range in.UIDs {
		add(id)
	}
	selected := len(ids) > 0 || in.All || target != ""
	if in.All || target != "" {
		for _, av := range p.cfg.Providers.List() {
			if in.All || slices.Contains(av.Targets, target) {
				add(av.ID)
			}
		}
	}
	if !selected {
		writeAgentErr(w, http.StatusBadRequest, "ids or all is required")
		return
	}
	deleted := 0
	failed := []map[string]string{}
	for _, id := range ids {
		err := p.cfg.Providers.Update(id, providers.AccountInput{}, true)
		if err != nil {
			msg := logfmt.MaskIPs(err.Error())
			if errors.Is(err, os.ErrNotExist) {
				msg = "平台账号不存在"
			}
			failed = append(failed, map[string]string{"id": id, "error": msg})
			continue
		}
		deleted++
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": deleted > 0, "deleted": deleted, "failed": failed})
}

func (p *Panel) agentProviderRaccoonReward(w http.ResponseWriter, r *http.Request) {
	if !p.agentProvidersReady(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := p.agentProviderView(id); !ok {
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
	defer cancel()
	out, err := p.cfg.Providers.ClaimRaccoonMobileReward(ctx, id)
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
		return
	case errors.Is(err, providers.ErrMobileRewardUnsupported):
		writeAgentErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	case err != nil && out.Status == "":
		writeAgentErr(w, http.StatusConflict, logfmt.MaskIPs(err.Error()))
		return
	case err != nil:
		writeAgentErr(w, http.StatusBadGateway, logfmt.MaskIPs(err.Error()))
		return
	}
	writeAgentJSON(w, http.StatusOK, map[string]any{"ok": true, "reward": out})
}

// agentQueryBool 解析 ?flag=1 / true / yes 形式的布尔查询参数。
func agentQueryBool(r *http.Request, key string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// writeAgentProviderErr 把平台账号管理器的错误映射成 /agent/* 的状态码。
func writeAgentProviderErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeAgentErr(w, http.StatusNotFound, "平台账号不存在")
	case errors.Is(err, providers.ErrQwenWorkDisabled):
		writeAgentErr(w, http.StatusConflict, err.Error())
	default:
		writeAgentErr(w, http.StatusConflict, logfmt.MaskIPs(err.Error()))
	}
}
