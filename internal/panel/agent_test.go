// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/auth"
	"github.com/yreidev/workbuddy2api-panel/internal/pool"
	"github.com/yreidev/workbuddy2api-panel/internal/providers"
	"github.com/yreidev/workbuddy2api-panel/internal/proxies"
	"github.com/yreidev/workbuddy2api-panel/internal/scheduler"
	"github.com/yreidev/workbuddy2api-panel/internal/upstream/upstreamtest"
)

func agentCall(t *testing.T, p *Panel, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	p.AgentHandler().ServeHTTP(rec, req)
	return rec
}

func agentDecode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json (HTTP %d): %v body=%s", rec.Code, err, rec.Body)
	}
	return out
}

func TestAgentAuthAndStatus(t *testing.T) {
	p, _ := newPanelFor(t, Config{APIKey: "admin-secret", AgentAPIKey: "agent-secret", Version: "v-test"})
	p.cfg.Pool.Add(&auth.Auth{UID: "u1", Nickname: "One"})
	p.cfg.Pool.Add(&auth.Auth{UID: "u2", Nickname: "Two"})

	rec := agentCall(t, p, http.MethodGet, "/agent/status", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no key: HTTP %d %s", rec.Code, rec.Body)
	}
	if body := agentDecode(t, rec); body["ok"] != false {
		t.Fatalf("no key body: %v", body)
	}
	// 管理员 api_key 不能访问 /agent/*，/agent 密钥也不能访问面板。
	if rec := agentCall(t, p, http.MethodGet, "/agent/status", "", "x-api-key", "admin-secret"); rec.Code != http.StatusForbidden {
		t.Fatalf("admin key on agent: HTTP %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panel/api/overview", nil)
	req.Header.Set("Authorization", "Bearer agent-secret")
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent key on panel: HTTP %d", rec.Code)
	}

	for _, hdr := range [][]string{
		{"x-api-key", "agent-secret"},
		{"Authorization", "Bearer agent-secret"},
	} {
		rec = agentCall(t, p, http.MethodGet, "/agent/status", "", hdr...)
		if rec.Code != http.StatusOK {
			t.Fatalf("%v: HTTP %d %s", hdr, rec.Code, rec.Body)
		}
		body := agentDecode(t, rec)
		if body["ok"] != true || body["version"] != "v-test" {
			t.Fatalf("status body: %v", body)
		}
		accounts, _ := body["accounts"].(map[string]any)
		if accounts["total"] != float64(2) || accounts["healthy"] != float64(2) {
			t.Fatalf("accounts counts: %v", accounts)
		}
		if v, ok := body["proxies"]; !ok || v != nil {
			t.Fatalf("proxies should be nil without registry: %v", body["proxies"])
		}
	}

	// 没配 agent 密钥时 /agent/* 停用。
	p3, _ := newPanelFor(t, Config{APIKey: "admin-secret"})
	if rec := agentCall(t, p3, http.MethodGet, "/agent/status", "", "x-api-key", "admin-secret"); rec.Code != http.StatusForbidden {
		t.Fatalf("no agent key configured: HTTP %d", rec.Code)
	}
}

func TestAgentAccountsListGetAndFilter(t *testing.T) {
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
	a1 := taskTestAuth("u1", "One")
	a2 := taskTestAuth("u2", "Two")
	p.cfg.Pool.Add(a1)
	p.cfg.Pool.Add(a2)
	p.cfg.Pool.SetCreditsDetailed("u1", 50, 100, 0, time.Time{}, 0)
	p.cfg.Pool.Disable("u2", "manual")

	rec := agentCall(t, p, http.MethodGet, "/agent/accounts?sort=uid&order=asc", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: HTTP %d %s", rec.Code, rec.Body)
	}
	body := agentDecode(t, rec)
	if body["total"] != float64(2) {
		t.Fatalf("total: %v", body)
	}
	rows, _ := body["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows: %v", rows)
	}
	first := rows[0].(map[string]any)
	if first["uid"] != "u1" || first["credits"] != float64(50) || first["status"] != "healthy" {
		t.Fatalf("first row: %v", first)
	}
	if strings.Contains(rec.Body.String(), "access_token") || strings.Contains(rec.Body.String(), "refresh_token") {
		t.Fatalf("tokens leaked: %s", rec.Body)
	}

	rec = agentCall(t, p, http.MethodGet, "/agent/accounts?filter=disabled", "", "x-api-key", "secret")
	body = agentDecode(t, rec)
	rows, _ = body["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["uid"] != "u2" {
		t.Fatalf("filter disabled: %v", body)
	}
	rec = agentCall(t, p, http.MethodGet, "/agent/accounts?q=one", "", "x-api-key", "secret")
	body = agentDecode(t, rec)
	rows, _ = body["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["uid"] != "u1" {
		t.Fatalf("search: %v", body)
	}

	rec = agentCall(t, p, http.MethodGet, "/agent/accounts/u1", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("get: HTTP %d %s", rec.Code, rec.Body)
	}
	body = agentDecode(t, rec)
	acc, _ := body["account"].(map[string]any)
	if acc["uid"] != "u1" || acc["healthy"] != true {
		t.Fatalf("get account: %v", body)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/accounts/nope", "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing account: HTTP %d", rec.Code)
	}
}

func TestAgentProxiesLifecycle(t *testing.T) {
	reg, _ := newProxyReg(t)
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Proxies: reg})
	poolID := proxyPool(t, reg, proxies.PoolInput{Name: "cn"})
	proxyAcct(t, p, "u1", "cn")

	rec := agentCall(t, p, http.MethodGet, "/agent/proxies", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("list proxies: HTTP %d %s", rec.Code, rec.Body)
	}
	body := agentDecode(t, rec)
	if body["ok"] != true || len(body["pools"].([]any)) != 1 {
		t.Fatalf("proxies list: %v", body)
	}

	rec = agentCall(t, p, http.MethodPost, "/agent/proxies",
		`{"url":"http://user:pass@1.2.3.4:8080","name":"p1","pool":"`+poolID+`"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("add proxy: HTTP %d %s", rec.Code, rec.Body)
	}
	body = agentDecode(t, rec)
	proxyID, _ := body["id"].(string)
	if proxyID == "" || body["existing"] != false {
		t.Fatalf("add proxy body: %v", body)
	}
	if strings.Contains(rec.Body.String(), ":pass@") {
		t.Fatalf("proxy password leaked: %s", rec.Body)
	}
	if body["url"] != "http://user:***@1.2.3.4:8080" {
		t.Fatalf("masked url: %v", body["url"])
	}

	// 绑到指定代理。
	rec = agentCall(t, p, http.MethodPost, "/agent/accounts/u1/proxy", `{"proxy_id":"`+proxyID+`"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("bind proxy: HTTP %d %s", rec.Code, rec.Body)
	}
	if got := reg.Binding("u1"); got.ID != proxyID || !got.Manual {
		t.Fatalf("binding: %+v", got)
	}
	body = agentDecode(t, rec)
	acc := body["account"].(map[string]any)
	if acc["has_proxy"] != true || acc["proxy"].(map[string]any)["url_masked"] != "http://user:***@1.2.3.4:8080" {
		t.Fatalf("bound account: %v", acc)
	}

	// 解绑再按池分配。
	rec = agentCall(t, p, http.MethodDelete, "/agent/accounts/u1/proxy", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || !reg.Binding("u1").Empty() {
		t.Fatalf("unbind: HTTP %d %s binding=%+v", rec.Code, rec.Body, reg.Binding("u1"))
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/proxies/assign", `{"pool":"cn"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("assign: HTTP %d %s", rec.Code, rec.Body)
	}
	body = agentDecode(t, rec)
	if body["assigned"] != float64(1) || body["skipped"] != float64(0) {
		t.Fatalf("assign body: %v", body)
	}
	if got := reg.Binding("u1"); got.ID != proxyID {
		t.Fatalf("assign binding: %+v", got)
	}

	// 固定到代理、测试、均分、删除。
	rec = agentCall(t, p, http.MethodPost, "/agent/proxies/"+proxyID+"/accounts", `{"uids":["u1"]}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy accounts: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/proxies/"+proxyID+"/test", `{}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy test: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodPost, "/agent/proxies/rebalance", `{"pool":"cn"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("rebalance: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodDelete, "/agent/proxies/"+proxyID, "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["deleted"] != float64(1) {
		t.Fatalf("delete proxy: HTTP %d %s", rec.Code, rec.Body)
	}

	// 新建池与池列表。
	rec = agentCall(t, p, http.MethodPost, "/agent/pools", `{"name":"cn2"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["id"] == "" {
		t.Fatalf("create pool: HTTP %d %s", rec.Code, rec.Body)
	}
	rec = agentCall(t, p, http.MethodGet, "/agent/pools", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK || len(agentDecode(t, rec)["pools"].([]any)) != 2 {
		t.Fatalf("pools list: HTTP %d %s", rec.Code, rec.Body)
	}

	// 没装代理池时返回 501。
	pNoProxy, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
	if rec := agentCall(t, pNoProxy, http.MethodGet, "/agent/proxies", "", "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("no registry: HTTP %d", rec.Code)
	}
}

func TestAgentAccountsImport(t *testing.T) {
	p, up := newPanelFor(t, Config{AgentAPIKey: "secret"})
	up.on(http.MethodPost, autoBillingHost, "/v2/billing/meter/daily-checkin", "", autoOK(autoEnvelope("{}")))
	up.on(http.MethodPost, autoBillingHost, upstreamtest.FreePath, "", autoOK(loginResourceBody(10, 10)))
	body := `{"accounts":[{"uid":"u9","nickname":"Nine","access_token":"at","refresh_token":"rt","expires_at":1900000000,"domain":"copilot.tencent.com"}]}`
	rec := agentCall(t, p, http.MethodPost, "/agent/accounts/import", body, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("import: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["imported"] != float64(1) || out["skipped"] != float64(0) {
		t.Fatalf("import body: %v", out)
	}
	if _, ok := p.cfg.Pool.Status("u9"); !ok {
		t.Fatal("imported account not in pool")
	}
	if rec := agentCall(t, p, http.MethodPost, "/agent/accounts/import", `{bad`, "x-api-key", "secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad import: HTTP %d", rec.Code)
	}
}

func TestAgentAccountsImportPlatformAccounts(t *testing.T) {
	oldDelay, oldJitter := importAccountDelay, importAccountJitter
	importAccountDelay, importAccountJitter = 0, 0
	defer func() { importAccountDelay, importAccountJitter = oldDelay, oldJitter }()

	manager, err := providers.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, up := newPanelFor(t, Config{AgentAPIKey: "secret", Providers: manager})
	up.on(http.MethodPost, autoBillingHost, "/v2/billing/meter/daily-checkin", "", autoOK(autoEnvelope("{}")))
	up.on(http.MethodPost, autoBillingHost, upstreamtest.FreePath, "", autoOK(loginResourceBody(10, 10)))
	expires := time.Now().Add(2 * time.Hour).Unix()
	body := fmt.Sprintf(`{"accounts":[
		{"target":"qwenwork:global","name":"QW 国际","credential":{"uid":"qw-u1","access_token":"at","refresh_token":"rt","machine_id":"m1","expires_at":%d}},
		{"target":"qwenwork:cn","name":"QW 国内","credential":{"uid":"qw-u2","access_token":"at2","refresh_token":"rt2","machine_id":"m2","expires_at":%d}},
		{"target":"qwenwork:global","credential":{}},
		{"target":"workbuddy:cn","uid":"wb-bad","access_token":"at","refresh_token":"rt"},
		{"uid":"wb-u1","nickname":"WB","access_token":"at-wb","refresh_token":"rt-wb","domain":"copilot.tencent.com"},
		{"target":"qwenwork:global","proxy_id":"px1","credential":{"uid":"qw-u3","access_token":"at3","refresh_token":"rt3","machine_id":"m3","expires_at":%d}}
	]}`, expires, expires, expires)
	rec := agentCall(t, p, http.MethodPost, "/agent/accounts/import", body, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("import: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["total"] != float64(6) || out["imported"] != float64(3) || out["skipped"] != float64(3) {
		t.Fatalf("import counts: %v", out)
	}
	accounts, _ := out["platform_accounts"].([]any)
	if len(accounts) != 2 {
		t.Fatalf("platform_accounts: %v", out)
	}
	first := accounts[0].(map[string]any)
	if first["target"] != "qwenwork:global" || !strings.HasPrefix(fmt.Sprint(first["account_id"]), "pa_") || first["where"] != "array 1[1]" {
		t.Fatalf("platform account: %v", first)
	}
	if second := accounts[1].(map[string]any); second["target"] != "qwenwork:cn" {
		t.Fatalf("second platform account: %v", second)
	}
	if list := manager.List(); len(list) != 2 || list[0].Targets[0] != "qwenwork:global" || list[0].Name != "QW 国际" {
		t.Fatalf("provider store: %+v", list)
	}
	if _, ok := p.cfg.Pool.Status("wb-u1"); !ok {
		t.Fatal("workbuddy account not imported")
	}
	errs, _ := out["errors"].([]any)
	if len(errs) != 3 ||
		!strings.Contains(fmt.Sprint(errs[0]), "array 1[3]: Credentials require access_token") ||
		!strings.Contains(fmt.Sprint(errs[1]), "array 1[4]: WorkBuddy accounts must use the gateway export") ||
		!strings.Contains(fmt.Sprint(errs[2]), "array 1[6]: Proxy management is not enabled") {
		t.Fatalf("errors: %v", errs)
	}
	// 同一身份重新导入是更新，返回同一个 account_id。
	again := fmt.Sprintf(`{"target":"qwenwork:global","name":"QW 国际 2","credential":{"uid":"qw-u1","access_token":"at4","refresh_token":"rt4","machine_id":"m1","expires_at":%d}}`, expires)
	rec = agentCall(t, p, http.MethodPost, "/agent/accounts/import", again, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("reimport: HTTP %d %s", rec.Code, rec.Body)
	}
	out = agentDecode(t, rec)
	againAccounts, _ := out["platform_accounts"].([]any)
	if out["imported"] != float64(1) || len(againAccounts) != 1 || againAccounts[0].(map[string]any)["account_id"] != first["account_id"] {
		t.Fatalf("reimport: %v", out)
	}
	if list := manager.List(); len(list) != 2 || list[0].Name != "QW 国际 2" {
		t.Fatalf("provider store after reimport: %+v", list)
	}
}

func TestAgentAccountsImportPlatformWithoutManager(t *testing.T) {
	p, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
	rec := agentCall(t, p, http.MethodPost, "/agent/accounts/import", `{"target":"qwenwork:global","credential":{"uid":"u1","access_token":"at","refresh_token":"rt"}}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("import: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["imported"] != float64(0) || out["skipped"] != float64(1) {
		t.Fatalf("import counts: %v", out)
	}
	errs, _ := out["errors"].([]any)
	if len(errs) != 1 || !strings.Contains(fmt.Sprint(errs[0]), "Object: Platform account management is not enabled") {
		t.Fatalf("errors: %v", errs)
	}
}

func TestAgentCheckQuotaAndLiveness(t *testing.T) {
	p, up := newPanelFor(t, Config{AgentAPIKey: "secret", Pool: pool.New("")})
	p.cfg.Pool.Add(taskTestAuth("u1", "One"))
	up.on(http.MethodPost, autoBillingHost, upstreamtest.FreePath, "", autoOK(loginResourceBody(55, 100)))

	rec := agentCall(t, p, http.MethodPost, "/agent/accounts/u1/check", ``, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("check: HTTP %d %s", rec.Code, rec.Body)
	}
	out := agentDecode(t, rec)
	if out["alive"] != true || out["quota"].(map[string]any)["credits"] != float64(55) {
		t.Fatalf("check body: %v", out)
	}
	if st := mustStatus(t, p, "u1"); st.Credits != 55 {
		t.Fatalf("credits not written back: %+v", st)
	}

	rec = agentCall(t, p, http.MethodGet, "/agent/accounts/u1/quota", "", "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("quota: HTTP %d %s", rec.Code, rec.Body)
	}
	if out := agentDecode(t, rec); out["alive"] != true {
		t.Fatalf("quota body: %v", out)
	}

	// 批量检查：未知号逐项报错，不拖垮其余结果。
	rec = agentCall(t, p, http.MethodPost, "/agent/accounts/check", `{"uids":["u1","nope"]}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("batch check: HTTP %d %s", rec.Code, rec.Body)
	}
	results := agentDecode(t, rec)["results"].([]any)
	if len(results) != 2 || results[0].(map[string]any)["ok"] != true || results[1].(map[string]any)["ok"] != false {
		t.Fatalf("batch results: %v", results)
	}

	// 测活：没有调度器 501；有调度器时返回结果与回复。
	if rec := agentCall(t, p, http.MethodPost, "/agent/accounts/u1/liveness", ``, "x-api-key", "secret"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("liveness without scheduler: HTTP %d", rec.Code)
	}
	p.cfg.Scheduler = scheduler.New(scheduler.Config{Pool: p.cfg.Pool})
	p.cfg.Scheduler.SetLiveness(func(_ context.Context, uid, model string, _ bool) (pool.LivenessResult, string, error) {
		return pool.LivenessResult{At: time.Now(), OK: true, Model: "m-cheap", Status: 200}, "hi", nil
	})
	rec = agentCall(t, p, http.MethodPost, "/agent/accounts/u1/liveness", `{"model":"m-cheap"}`, "x-api-key", "secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("liveness: HTTP %d %s", rec.Code, rec.Body)
	}
	out = agentDecode(t, rec)
	if out["reply"] != "hi" || out["result"].(map[string]any)["ok"] != true {
		t.Fatalf("liveness body: %v", out)
	}

	// 上游余额失败时 /check 返回 alive=false，/quota 返回 502。
	up.on(http.MethodPost, autoBillingHost, upstreamtest.FreePath, "", autoFail(400, `{"code":400,"msg":"res boom"}`))
	rec = agentCall(t, p, http.MethodPost, "/agent/accounts/u1/check", ``, "x-api-key", "secret")
	if rec.Code != http.StatusOK || agentDecode(t, rec)["alive"] != false {
		t.Fatalf("check failure: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec := agentCall(t, p, http.MethodGet, "/agent/accounts/u1/quota", "", "x-api-key", "secret"); rec.Code != http.StatusBadGateway {
		t.Fatalf("quota failure: HTTP %d", rec.Code)
	}
}

// TestAgentDeleteAccountAndPool DELETE /agent/accounts/{uid}、DELETE /agent/accounts 与 DELETE /agent/pools/{id}。
func TestAgentDeleteAccountAndPool(t *testing.T) {
	t.Run("单号删除：出池、删文件、解代理绑定", func(t *testing.T) {
		reg, _ := newProxyReg(t)
		p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Proxies: reg})
		proxyPool(t, reg, proxies.PoolInput{Name: "cn"})
		a1 := proxyAcct(t, p, "u1", "cn")
		proxyAcct(t, p, "u2", "cn")
		path := filepath.Join(p.cfg.AuthDir, "workbuddy-u1.json")
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("fixture auth file missing: %v", err)
		}
		_ = a1

		rec := agentCall(t, p, http.MethodDelete, "/agent/accounts/u1", "", "x-api-key", "secret")
		if rec.Code != http.StatusOK {
			t.Fatalf("delete account: HTTP %d %s", rec.Code, rec.Body)
		}
		out := agentDecode(t, rec)
		if out["ok"] != true || out["deleted"] != float64(1) || out["uid"] != "u1" {
			t.Fatalf("delete body: %v", out)
		}
		if _, ok := p.cfg.Pool.Status("u1"); ok {
			t.Fatal("deleted account still in pool")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("auth file not removed: %v", err)
		}
		if !reg.Binding("u1").Empty() {
			t.Fatalf("binding not cleared: %+v", reg.Binding("u1"))
		}
		if rec := agentCall(t, p, http.MethodDelete, "/agent/accounts/u1", "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
			t.Fatalf("delete missing: HTTP %d", rec.Code)
		}
	})

	t.Run("批量删除：uids 与 filter 并集，逐号报错", func(t *testing.T) {
		p, _ := newPanelFor(t, Config{AgentAPIKey: "secret"})
		for _, uid := range []string{"u1", "u2", "u3"} {
			p.cfg.Pool.Add(taskTestAuth(uid, uid))
		}
		p.cfg.Pool.Disable("u2", "manual")

		rec := agentCall(t, p, http.MethodDelete, "/agent/accounts", `{"uids":["u1","nope"],"filter":"disabled"}`, "x-api-key", "secret")
		if rec.Code != http.StatusOK {
			t.Fatalf("batch delete: HTTP %d %s", rec.Code, rec.Body)
		}
		out := agentDecode(t, rec)
		if out["deleted"] != float64(2) {
			t.Fatalf("deleted count: %v", out)
		}
		failed, _ := out["failed"].([]any)
		if len(failed) != 1 || failed[0].(map[string]any)["uid"] != "nope" {
			t.Fatalf("failed list: %v", out["failed"])
		}
		if _, ok := p.cfg.Pool.Status("u1"); ok {
			t.Fatal("u1 still in pool")
		}
		if _, ok := p.cfg.Pool.Status("u2"); ok {
			t.Fatal("filter-matched u2 still in pool")
		}
		if _, ok := p.cfg.Pool.Status("u3"); !ok {
			t.Fatal("u3 should remain")
		}

		rec = agentCall(t, p, http.MethodDelete, "/agent/accounts", `{}`, "x-api-key", "secret")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("empty body: HTTP %d", rec.Code)
		}
		rec = agentCall(t, p, http.MethodDelete, "/agent/accounts", `{"all":true}`, "x-api-key", "secret")
		if rec.Code != http.StatusOK || agentDecode(t, rec)["deleted"] != float64(1) {
			t.Fatalf("delete all: HTTP %d %s", rec.Code, rec.Body)
		}
		if len(p.cfg.Pool.List()) != 0 {
			t.Fatalf("pool not empty: %+v", p.cfg.Pool.List())
		}
	})

	t.Run("删池：有代理时 400，空池删掉", func(t *testing.T) {
		reg, _ := newProxyReg(t)
		p, _ := newPanelFor(t, Config{AgentAPIKey: "secret", Proxies: reg})
		poolID := proxyPool(t, reg, proxies.PoolInput{Name: "cn"})
		proxyAdd(t, reg, poolID, "http://1.2.3.4:8080")

		rec := agentCall(t, p, http.MethodDelete, "/agent/pools/cn", "", "x-api-key", "secret")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("delete non-empty pool: HTTP %d %s", rec.Code, rec.Body)
		}
		emptyID := proxyPool(t, reg, proxies.PoolInput{Name: "empty"})
		rec = agentCall(t, p, http.MethodDelete, "/agent/pools/empty", "", "x-api-key", "secret")
		if rec.Code != http.StatusOK || agentDecode(t, rec)["deleted"] != float64(1) {
			t.Fatalf("delete empty pool: HTTP %d %s", rec.Code, rec.Body)
		}
		if reg.PoolByName(emptyID) != "" || reg.PoolByName("empty") != "" {
			t.Fatal("pool still exists")
		}
		if rec := agentCall(t, p, http.MethodDelete, "/agent/pools/nope", "", "x-api-key", "secret"); rec.Code != http.StatusNotFound {
			t.Fatalf("delete missing pool: HTTP %d", rec.Code)
		}
	})
}
