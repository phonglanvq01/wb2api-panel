// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/providers"
	"github.com/yreidev/workbuddy2api-panel/internal/proxies"
)

// importQwenWorkAccount 往平台账号管理器导入一个不会触发上游出站的千问办公账号。
func importQwenWorkAccount(t *testing.T, m *providers.Manager, target, uid, name string) string {
	t.Helper()
	id, err := m.Import(context.Background(), providers.AccountInput{
		Target: target,
		Name:   name,
		Credential: providers.Credential{
			UID: uid, AccessToken: "at-" + uid, RefreshToken: "rt-" + uid,
			MachineID: "m-" + uid, ExpiresAt: time.Now().Add(2 * time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAgentProvidersListAndGet(t *testing.T) {
	manager, err := providers.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	id1 := importQwenWorkAccount(t, manager, "qwenwork:global", "u1", "QW Global")
	id2 := importQwenWorkAccount(t, manager, "qwenwork:cn", "u2", "QW CN")

	rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["total"] != float64(2) {
		t.Fatalf("list total: %v", out)
	}
	if targets, _ := out["targets"].([]any); len(targets) == 0 {
		t.Fatalf("list should expose targets: %v", out)
	}
	byID := map[string]map[string]any{}
	for _, raw := range out["rows"].([]any) {
		row := raw.(map[string]any)
		byID[fmt.Sprint(row["id"])] = row
	}
	if row := byID[id1]; row == nil || row["name"] != "QW Global" || row["status"] != "healthy" || row["healthy"] != true || row["enabled"] != true {
		t.Fatalf("row %s: %v", id1, row)
	}
	if row := byID[id2]; row == nil || row["targets"].([]any)[0] != "qwenwork:cn" {
		t.Fatalf("row %s: %v", id2, row)
	}
	if strings.Contains(rec.Body.String(), "at-u1") || strings.Contains(rec.Body.String(), "rt-u1") {
		t.Fatalf("list leaked credentials: %s", rec.Body)
	}

	// 目标筛选、搜索、分页。
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts?target=qwenwork:cn", "", "x-api-key", "secret")
	if out = agentDecode(t, rec); out["total"] != float64(1) || out["rows"].([]any)[0].(map[string]any)["id"] != id2 {
		t.Fatalf("target filter: %v", out)
	}
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts?q=global", "", "x-api-key", "secret")
	if out = agentDecode(t, rec); out["total"] != float64(1) || out["rows"].([]any)[0].(map[string]any)["id"] != id1 {
		t.Fatalf("search: %v", out)
	}
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts?limit=1&page=2", "", "x-api-key", "secret")
	if out = agentDecode(t, rec); out["total"] != float64(2) || len(out["rows"].([]any)) != 1 || out["page"] != float64(2) {
		t.Fatalf("paging: %v", out)
	}

	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id1, "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["account"].(map[string]any)["id"] != id1 {
		t.Fatalf("get: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts/missing", "", "x-api-key", "secret")
	if rec.Code != http.StatusNotFound || agentDecode(t, rec)["error"] != "Platform account not found" {
		t.Fatalf("missing get: HTTP %d %s", rec.Code, rec.Body)
	}

	// /agent/status 带平台账号计数。
	rec = agentCall(t, p, http.MethodGet, "/agent/status", "", "x-api-key", "secret")
	providersInfo, _ := agentDecode(t, rec)["providers"].(map[string]any)
	if providersInfo["total"] != float64(2) || providersInfo["healthy"] != float64(2) {
		t.Fatalf("status providers: %v", providersInfo)
	}

	// 没启用平台账号管理：列表 501，状态里为 null。
	pNo, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
	if rec := agentCall(t, pNo, http.MethodGet, "/agent/providers/accounts", "", "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("no providers manager list: HTTP %d", rec.Code)
	}
	rec = agentCall(t, pNo, http.MethodGet, "/agent/status", "", "x-api-key", "secret")
	if v, ok := agentDecode(t, rec)["providers"]; !ok || v != nil {
		t.Fatalf("status providers should be nil: %v", rec.Body)
	}
}

func TestAgentProviderActionsUpdateDelete(t *testing.T) {
	manager, err := providers.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	id := importQwenWorkAccount(t, manager, "qwenwork:global", "u1", "QW")
	group := createGroup(t, p, `{"name":"g1"}`)
	action := func(body string) map[string]any {
		t.Helper()
		rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/action", body, "x-api-key", "secret")
		if rec.Code != http.StatusOK {
			t.Fatalf("action %s: HTTP %d %s", body, rec.Code, rec.Body)
		}
		return agentDecode(t, rec)
	}

	if out := action(`{"action":"pause"}`); out["account"].(map[string]any)["paused"] != true || out["account"].(map[string]any)["status"] != "paused" {
		t.Fatalf("pause: %v", out)
	}
	if out := action(`{"action":"resume"}`); out["account"].(map[string]any)["paused"] != false {
		t.Fatalf("resume: %v", out)
	}
	if out := action(`{"action":"priority","priority":7}`); out["account"].(map[string]any)["priority"] != float64(7) {
		t.Fatalf("priority: %v", out)
	}
	if out := action(`{"action":"join_group","group":"` + group + `"}`); len(out["account"].(map[string]any)["groups"].([]any)) != 1 {
		t.Fatalf("join_group: %v", out)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/action", `{"action":"join_group","group":"missing"}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("join missing group: HTTP %d %s", rec.Code, rec.Body)
	}
	if out := action(`{"action":"leave_group","group":"` + group + `"}`); out["account"].(map[string]any)["groups"] != nil {
		t.Fatalf("leave_group: %v", out)
	}
	if out := action(`{"action":"block_models","models":["qwenwork:global:qwen3.8-flash"]}`); len(out["account"].(map[string]any)["blocked_models"].([]any)) != 1 {
		t.Fatalf("block_models: %v", out)
	}
	if out := action(`{"action":"unblock_models","models":["qwenwork:global:qwen3.8-flash"]}`); out["account"].(map[string]any)["blocked_models"] != nil {
		t.Fatalf("unblock_models: %v", out)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/action", `{"action":"nope"}`, "x-api-key", "secret"); rec.Code != http.StatusConflict {
		t.Fatalf("unknown action: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/missing/action", `{"action":"pause"}`, "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing account action: HTTP %d", rec.Code)
	}

	// 局部更新只改传入的字段，其余保持原值。
	action(`{"action":"pause"}`)
	rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"name":"Renamed","priority":3}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("update: HTTP %d %s", rec.Code, rec.Body)
	}
	acc := agentDecode(t, rec)["account"].(map[string]any)
	if acc["name"] != "Renamed" || acc["priority"] != float64(3) || acc["paused"] != true {
		t.Fatalf("partial update: %v", acc)
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"liveness_model":"qwenwork:global:qwen3.8-flash"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["account"].(map[string]any)["liveness_model"] != "qwenwork:global:qwen3.8-flash" {
		t.Fatalf("update liveness model: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"liveness_model":"qwenwork:cn:qwen3.8-flash"}`, "x-api-key", "secret"); rec.Code != http.StatusConflict {
		t.Fatalf("bad liveness model: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"groups":["missing"]}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad groups: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"proxy_id":"px1"}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("proxy without registry: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/missing", `{"name":"x"}`, "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("update missing: HTTP %d", rec.Code)
	}

	// 删除单个账号。
	rec = agentCall(t, p, http.MethodDelete, "/agent/providers/accounts/"+id, "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["deleted"] != float64(1) {
		t.Fatalf("delete: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id, "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: HTTP %d", rec.Code)
	}

	// 批量删除：按 ids、按 target、all；一个选择器都没给回 400。
	a := importQwenWorkAccount(t, manager, "qwenwork:global", "u10", "A")
	b := importQwenWorkAccount(t, manager, "qwenwork:cn", "u11", "B")
	c := importQwenWorkAccount(t, manager, "qwenwork:global", "u12", "C")
	rec = agentCall(t, p, http.MethodDelete, "/agent/providers/accounts", `{"ids":["`+a+`","missing"]}`, "x-api-key", "secret")
	out := agentDecode(t, rec)
	if rec.Code != http.StatusOK || out["deleted"] != float64(1) || len(out["failed"].([]any)) != 1 {
		t.Fatalf("bulk delete ids: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodDelete, "/agent/providers/accounts", `{"target":"qwenwork:cn"}`, "x-api-key", "secret")
	if out = agentDecode(t, rec); out["deleted"] != float64(1) {
		t.Fatalf("bulk delete target: %v", out)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+b, "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("target delete left account: HTTP %d", rec.Code)
	}
	rec = agentCall(t, p, http.MethodDelete, "/agent/providers/accounts", `{"all":true}`, "x-api-key", "secret")
	if out = agentDecode(t, rec); out["deleted"] != float64(1) || out["ok"] != true {
		t.Fatalf("bulk delete all: %v", out)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+c, "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("all delete left account: HTTP %d", rec.Code)
	}
	if len(manager.List()) != 0 {
		t.Fatalf("accounts left after bulk delete: %v", manager.List())
	}
	if rec := agentCall(t, p, http.MethodDelete, "/agent/providers/accounts", `{}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bulk delete without selector: HTTP %d", rec.Code)
	}
}

func TestAgentProviderProxy(t *testing.T) {
	manager, err := providers.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := newProxyReg(t)
	manager.SetProxies(reg)
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	p.cfg.Proxies = reg
	id := importQwenWorkAccount(t, manager, "qwenwork:global", "u1", "QW")
	pool := proxyPool(t, reg, proxies.PoolInput{Name: "池"})
	px := proxyAdd(t, reg, pool, "http://u:secret@127.0.0.1:9 甲")[0]

	// 没有代理池注册表：501。
	pNo, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	if rec := agentCall(t, pNo, http.MethodPost, "/agent/providers/accounts/"+id+"/proxy", `{"proxy_id":"`+px+`"}`, "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("no registry: HTTP %d %s", rec.Code, rec.Body)
	}
	// 平台账号不支持绑池。
	rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/proxy", `{"pool":"池"}`, "x-api-key", "secret")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "cannot bind a proxy pool") {
		t.Fatalf("pool bind: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/proxy", `{"proxy_id":"nope"}`, "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown proxy: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/proxy", `{}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing proxy_id: HTTP %d %s", rec.Code, rec.Body)
	}

	// 按名字绑定，代理地址打码。
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/proxy", `{"proxy_id":"甲"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("bind: HTTP %d %s", rec.Code, rec.Body)
	}
	acc := agentDecode(t, rec)["account"].(map[string]any)
	proxyRef, _ := acc["proxy"].(map[string]any)
	if acc["has_proxy"] != true || proxyRef["proxy_id"] != px || !strings.Contains(fmt.Sprint(proxyRef["url_masked"]), "***") {
		t.Fatalf("bind account: %v", acc)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("proxy password leaked: %s", rec.Body)
	}

	// 解绑。
	rec = agentCall(t, p, http.MethodDelete, "/agent/providers/accounts/"+id+"/proxy", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["account"].(map[string]any)["has_proxy"] != false {
		t.Fatalf("unbind: HTTP %d %s", rec.Code, rec.Body)
	}
	// 通过局部更新绑定、通过 action 解绑。
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"proxy_id":"`+px+`"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["account"].(map[string]any)["has_proxy"] != true {
		t.Fatalf("update proxy: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/action", `{"action":"proxy","proxy_id":""}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["account"].(map[string]any)["has_proxy"] != false {
		t.Fatalf("action unbind: HTTP %d %s", rec.Code, rec.Body)
	}
}

func TestAgentProviderQuotaCheckLiveness(t *testing.T) {
	calls := 0
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/sash/api/v2/me/usage" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("quota request did not use the account credential")
		}
		if fail {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"code":"fixture_unavailable"}`))
			return
		}
		_, _ = w.Write([]byte(`{"displayMode":"qoder","qoderUsage":{"userQuota":{"total":10,"used":10,"remaining":0,"unit":"credits"}}}`))
	}))
	defer srv.Close()
	endpoint, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := providers.Open("", &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "gateway.qoder.com.cn" {
			t.Error("unexpected quota host", r.URL.Host)
		}
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = endpoint.Scheme, endpoint.Host
		return srv.Client().Transport.RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	id, err := manager.Import(context.Background(), providers.AccountInput{
		Target: "qoder:cn", Name: "Qoder", LivenessModel: "qoder:cn:model",
		Credential: providers.Credential{UID: "fixture", AccessToken: "fixture-token", UserType: "teams"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})

	// 额度：force 跳过缓存，不带 force 走一分钟缓存。
	rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id+"/quota?force=1", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("quota: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	snapshot, _ := out["quota"].(map[string]any)["snapshot"].(map[string]any)
	if out["alive"] != true || snapshot["unit"] != "credits" || calls != 1 {
		t.Fatalf("quota body: %v calls=%d", out, calls)
	}
	agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id+"/quota", "", "x-api-key", "secret")
	if calls != 1 {
		t.Fatalf("cached quota should not call upstream again: calls=%d", calls)
	}
	fail = true
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id+"/quota?force=1", "", "x-api-key", "secret")
	out = agentDecode(t, rec)
	if rec.Code != http.StatusOK || out["alive"] != false || !strings.Contains(rec.Body.String(), "fixture_unavailable") || out["quota"].(map[string]any)["snapshot"] == nil {
		t.Fatalf("failed quota should keep snapshot: HTTP %d %s", rec.Code, rec.Body)
	}
	fail = false

	// 单号 check：不带测活，返回额度与账号；带测活但没装测活链路回 501。
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/check", `{}`, "x-api-key", "secret")
	if out = agentDecode(t, rec); rec.Code != http.StatusOK || out["ok"] != true || out["alive"] != true || out["account"] == nil {
		t.Fatalf("check: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/check", `{"liveness":true}`, "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("check liveness without provider liveness: HTTP %d %s", rec.Code, rec.Body)
	}

	var livenessCalls int
	p.SetProviderLiveness(func(ctx context.Context, account, model string) (providers.LivenessResponse, error) {
		livenessCalls++
		if account != id || model != "qoder:cn:model" || ctx.Err() != nil {
			t.Fatalf("liveness args: account=%s model=%s err=%v", account, model, ctx.Err())
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("liveness missing timeout")
		}
		return providers.LivenessResponse{Result: providers.LivenessResult{OK: true, Model: model, Status: 200}, Reply: "hi"}, nil
	})
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/check", `{"liveness":true}`, "x-api-key", "secret")
	out = agentDecode(t, rec)
	if out["alive"] != true || out["reply"] != "hi" || out["liveness"].(map[string]any)["ok"] != true || livenessCalls != 1 {
		t.Fatalf("check with liveness: %v", out)
	}

	// 单号测活：显式模型；默认取账号配置的测活模型；都没有回 400。
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/liveness", `{"model":"qoder:cn:model"}`, "x-api-key", "secret")
	if out = agentDecode(t, rec); rec.Code != http.StatusOK || out["reply"] != "hi" || out["result"].(map[string]any)["ok"] != true {
		t.Fatalf("liveness: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/liveness", `{bad`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad liveness json: HTTP %d", rec.Code)
	}
	p.SetProviderLiveness(func(context.Context, string, string) (providers.LivenessResponse, error) {
		return providers.LivenessResponse{}, errors.New("测活无法保存")
	})
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/liveness", `{"model":"qoder:cn:model"}`, "x-api-key", "secret"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("liveness error: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id, `{"liveness_model":""}`, "x-api-key", "secret"); rec.Code != http.StatusOK {
		t.Fatalf("clear liveness model: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/liveness", `{}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("liveness without model: HTTP %d %s", rec.Code, rec.Body)
	}

	// 批量检查：显式 ids（含不存在的号）、按 all；都不给回 400。
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/check", `{"ids":["`+id+`","missing"]}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("batch check: HTTP %d %s", rec.Code, rec.Body)
	}
	results := agentDecode(t, rec)["results"].([]any)
	if len(results) != 2 || results[0].(map[string]any)["ok"] != true || results[1].(map[string]any)["ok"] != false || results[1].(map[string]any)["error"] != "Platform account not found" {
		t.Fatalf("batch results: %v", results)
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/providers/accounts/check", `{"all":true}`, "x-api-key", "secret")
	if len(agentDecode(t, rec)["results"].([]any)) != 1 {
		t.Fatalf("batch all: %s", rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/check", `{}`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("batch without selector: HTTP %d", rec.Code)
	}

	// 签到：不支持的平台 422，不存在的号 404。
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/checkin", "", "x-api-key", "secret"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "does not support check-in") {
		t.Fatalf("checkin unsupported: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/missing/checkin", "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("checkin missing: HTTP %d", rec.Code)
	}

	// 模型目录：不属于账号的通道回 400，不存在的号回 404。
	if rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/"+id+"/models?target=qwenwork:global", "", "x-api-key", "secret"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not belong") {
		t.Fatalf("models wrong target: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/providers/accounts/missing/models", "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("models missing account: HTTP %d", rec.Code)
	}

	// 小浣熊移动端奖励：非小浣熊 422。
	if rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/"+id+"/raccoon/mobile-reward", "", "x-api-key", "secret"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "SenseTime Raccoon") {
		t.Fatalf("raccoon reward: HTTP %d %s", rec.Code, rec.Body)
	}

	// 平台账号用量账本。
	rec = agentCall(t, p, http.MethodGet, "/agent/providers/usage", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("usage: HTTP %d %s", rec.Code, rec.Body)
	}
}

func TestAgentProvidersImport(t *testing.T) {
	manager, err := providers.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	expires := time.Now().Add(2 * time.Hour).Unix()
	body := fmt.Sprintf(`{"accounts":[
		{"target":"qwenwork:global","name":"QW","credential":{"uid":"u1","access_token":"at","refresh_token":"rt","machine_id":"m1","expires_at":%d}},
		{"uid":"wb-u1","access_token":"at-wb","refresh_token":"rt-wb","domain":"copilot.tencent.com"}
	]}`, expires)
	rec := agentCall(t, p, http.MethodPost, "/agent/providers/accounts/import", body, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("import: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["total"] != float64(2) || out["imported"] != float64(1) || out["skipped"] != float64(1) {
		t.Fatalf("import counts: %v", out)
	}
	errs, _ := out["errors"].([]any)
	if len(errs) != 1 || !strings.Contains(fmt.Sprint(errs[0]), "WorkBuddy accounts must use /agent/accounts/import") {
		t.Fatalf("import errors: %v", errs)
	}
	accounts, _ := out["platform_accounts"].([]any)
	if len(accounts) != 1 || accounts[0].(map[string]any)["target"] != "qwenwork:global" {
		t.Fatalf("platform_accounts: %v", out)
	}
	if list := manager.List(); len(list) != 1 || list[0].Name != "QW" {
		t.Fatalf("provider store: %+v", list)
	}

	pNo, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
	if rec := agentCall(t, pNo, http.MethodPost, "/agent/providers/accounts/import", body, "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("import without providers manager: HTTP %d", rec.Code)
	}
}
