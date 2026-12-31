// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/providers/cosy"
	"github.com/yreidev/workbuddy2api-panel/internal/upstream"
)

// verifyQwenWorkIntlSigned 校验国际 COSY 头（版本 1.1.75、无 organization_id、签名覆盖已编码正文）。
func verifyQwenWorkIntlSigned(t *testing.T, r *http.Request, body string) {
	t.Helper()
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer COSY.") {
		t.Fatalf("缺少 COSY 签名: %q", auth)
	}
	parts := strings.Split(auth, ".")
	if len(parts) != 3 {
		t.Fatalf("COSY 签名格式错误: %q", auth)
	}
	payloadB64, sig := parts[1], parts[2]
	payload, err := base64.StdEncoding.DecodeString(payloadB64)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p["version"] != "v1" || p["cosyVersion"] != "1.1.75" || p["info"] == "" || p["requestId"] == "" {
		t.Fatalf("COSY 载荷异常: %v", p)
	}
	sigPath := strings.TrimPrefix(r.URL.Path, "/algo")
	sum := md5.Sum([]byte(payloadB64 + "\n" + r.Header.Get("Cosy-Key") + "\n" + r.Header.Get("Cosy-Date") + "\n" + body + "\n" + sigPath))
	if hex.EncodeToString(sum[:]) != sig {
		t.Fatalf("COSY 签名不匹配 path=%s", sigPath)
	}
	if r.Header.Get("Cosy-Version") != "1.1.75" || r.Header.Get("Cosy-Clienttype") != "6" || r.Header.Get("Cosy-Machinetype") != "5" ||
		r.Header.Get("Cosy-Scene") != "qwork" || r.Header.Get("Cosy-Business-Product") != "qoder_work" || r.Header.Get("Cosy-Organization-Id") != "" ||
		r.Header.Get("Cosy-Clientip") != r.Header.Get("Cosy-Machineid") || r.Header.Get("Cosy-Sigpath") != sigPath {
		t.Fatal("国际 COSY 头未对齐官方客户端")
	}
	if r.Header.Get("X-Internal-Model-Key") != "" {
		t.Fatal("国际请求不应携带 X-Internal-Model-Key")
	}
}

func TestQwenWorkIntlLogin(t *testing.T) {
	oldIP := qwenworkLocalIPv4
	qwenworkLocalIPv4 = func() string { return "192.168.1.50" }
	defer func() { qwenworkLocalIPv4 = oldIP }()
	var pollHeaders http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/poll":
			pollHeaders = r.Header.Clone()
			if r.URL.Query().Get("nonce") == "" || r.URL.Query().Get("verifier") == "" || r.URL.Query().Get("challenge_method") != "S256" {
				t.Error("轮询参数缺失")
			}
			fmt.Fprint(w, `{"code":0,"data":{"token":"intl-access","refresh_token":"intl-refresh","user_id":"u-intl","expires_in":7200}}`)
		case "/api/v1/adapter/user/account-context":
			if r.Header.Get("Authorization") != "Bearer intl-access" || r.Header.Get("X-QwenWork-Version") != "2.1.0" || r.Header.Get("X-QwenWork-Release-Version") != "2.1.0-26120204" {
				t.Error("用户资料请求头不对")
			}
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u-intl","name":"Intl User","email":"i@example.com","is_biz":false}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	manager, err := Open("", backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	login, err := manager.StartLogin("qwenwork:global", "")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Host != "gateway.qwenwork.ai" || parsed.Path != "/device/selectAccounts" {
		t.Fatalf("国际授权地址不对: %s", login.URL)
	}
	q := parsed.Query()
	if q.Get("client_id") != qwenworkIntl.ClientID || q.Get("redirect_uri") != qwenworkIntl.RedirectURI || q.Get("challenge_method") != "S256" || q.Get("nonce") != login.State {
		t.Fatalf("国际授权参数不对: %s", login.URL)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(q.Get("state")); err != nil || string(raw) != `{"v":1,"ip":"192.168.1.50","user_agent":"qoderwork/2.1.0"}` {
		t.Fatalf("国际授权地址 state 参数不对: %q (%v)", q.Get("state"), err)
	}
	completed, err := manager.CompleteLogin(context.Background(), login.State, "")
	if err != nil || completed.Pending || completed.AccountID != stableAccountID("qwenwork:global", "u-intl") {
		t.Fatalf("国际设备登录未保存账号: %+v %v", completed, err)
	}
	if pollHeaders.Get("X-QwenWork-Version") != "2.1.0" || pollHeaders.Get("X-QwenWork-Release-Version") != "2.1.0-26120204" ||
		pollHeaders.Get("X-QwenWork-Build") != "26120204" || pollHeaders.Get("User-Agent") != "qoderwork/2.1.0" {
		t.Fatalf("国际轮询头不对: %v", pollHeaders)
	}
	c := manager.data.Accounts[0].Credential
	if c.AccessToken != "intl-access" || c.RefreshToken != "intl-refresh" || c.UID != "u-intl" || c.Name != "Intl User" {
		t.Fatalf("国际凭证异常: %+v", c)
	}
	if remaining := time.Until(time.Unix(c.ExpiresAt, 0)); remaining < 119*time.Minute || remaining > 121*time.Minute {
		t.Fatalf("expires_in 未按秒读取: %v", remaining)
	}
}

func TestQwenWorkIntlChatProtocol(t *testing.T) {
	var payload map[string]any
	var headers http.Header
	var encodedBody string
	envelope := func(inner string) string {
		b, _ := json.Marshal(map[string]any{"code": 200, "body": inner})
		return "data: " + string(b) + "\n\n"
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/algo/api/v2/service/pro/sse/agent_chat_generation" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		headers = r.Header.Clone()
		encodedBody = string(raw)
		decoded, err := cosy.Decode(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(decoded, &payload); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"content":"ok"}}]}`))
		fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "Pro", Native: map[string]any{"key": "qwork-advanced", "source": "system", "format": "openai", "max_input_tokens": int64(1000000)}}
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}
	var frames []map[string]any
	err := adapter.Chat(context.Background(), "qwenwork:global", cred, model,
		[]byte(`{"messages":[{"role":"system","content":"sys prompt"},{"role":"user","content":"hi"}],"max_tokens":100,"max_completion_tokens":200}`),
		"sess-uuid", func(frame map[string]any) error {
			frames = append(frames, frame)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	verifyQwenWorkIntlSigned(t, &http.Request{URL: &url.URL{Path: "/algo/api/v2/service/pro/sse/agent_chat_generation"}, Header: headers}, encodedBody)
	// 国际 2.x：request_id/request_set_id/chat_record_id 同为 UUID，session_id 为会话 UUID。
	requestID, _ := payload["request_id"].(string)
	if requestID == "" || payload["request_set_id"] != requestID || payload["chat_record_id"] != requestID || len(requestID) != 36 {
		t.Fatalf("国际请求编号形状不对: request_id=%v set=%v record=%v", payload["request_id"], payload["request_set_id"], payload["chat_record_id"])
	}
	if payload["session_id"] != "sess-uuid" {
		t.Fatalf("session_id 应为会话 UUID: %v", payload["session_id"])
	}
	blocks, ok := payload["system"].([]any)
	if !ok || len(blocks) != 1 || object(blocks[0])["type"] != "text" || object(blocks[0])["text"] != "sys prompt" {
		t.Fatalf("system 文本块数组异常: %v", payload["system"])
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) != 2 || object(messages[0])["role"] != "system" || object(messages[1])["role"] != "user" {
		t.Fatalf("system 消息未前置: %v", messages)
	}
	if blockContent, ok := object(messages[0])["content"].([]any); !ok || len(blockContent) != 1 || object(blockContent[0])["text"] != "sys prompt" {
		t.Fatalf("前置 system 消息内容应为文本块数组: %v", object(messages[0])["content"])
	}
	if business := object(payload["business"]); business["version"] != "1.1.75" || business["product"] != "qoder_work" {
		t.Fatalf("business 版本未对齐: %v", business)
	}
	if params := object(payload["parameters"]); params["max_tokens"] != float64(100) {
		t.Fatalf("国际应优先 max_tokens: %v", params["max_tokens"])
	}
	if headers.Get("X-Model-Key") != "qwork-advanced" || headers.Get("X-Model-Source") != "system" {
		t.Fatalf("模型标识头缺失: %v", headers)
	}
	var content, finish string
	for _, frame := range frames {
		choices, _ := frame["choices"].([]any)
		for _, choiceAny := range choices {
			choice := object(choiceAny)
			content += text(object(choice["delta"])["content"])
			if s := text(choice["finish_reason"]); s != "" {
				finish = s
			}
		}
	}
	if content != "ok" || finish != "stop" {
		t.Fatalf("输出异常: content=%q finish=%q", content, finish)
	}
}

func TestQwenWorkIntlFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantCode   string
		wantRetry  bool
	}{
		{"406 内容策略", 200, `{"code":406}`, 400, "content_filter", false},
		{"80411 上下文超限", 200, `{"code":80411}`, 400, "context_window_exceeded", false},
		{"80412 不支持媒体", 200, `{"code":80412}`, 400, "unsupported_media", false},
		{"90000 不支持媒体", 200, `{"code":90000}`, 400, "unsupported_media", false},
		{"80413 图片超限", 200, `{"code":80413}`, 400, "invalid_request", false},
		{"48716 安全拦截", 200, `{"code":48716}`, 400, "content_filter", false},
		{"47902 运行时限制", 200, `{"code":47902}`, 400, "runtime_limit", false},
		{"48713 模型额度/套餐不可用", 200, `{"code":48713}`, 429, "qwenwork_quota_limited", true},
		{"404 模型不存在", 200, `{"code":404}`, 404, "model_not_found", false},
		{"430 参数非法", 200, `{"code":430}`, 400, "qwenwork_request_rejected", false},
		{"113 限流", 200, `{"code":113}`, 429, "qwenwork_rate_limited", true},
		{"110 积分耗尽", 200, `{"code":110}`, 402, "qwenwork_balance_insufficient", true},
		{"122 周期额度", 200, `{"code":122}`, 402, "qwenwork_balance_insufficient", true},
		{"105 登录失效", 200, `{"code":105}`, 401, "qwenwork_auth_expired", false},
		{"10605 排队", 200, `{"code":10605}`, 503, "qwenwork_model_busy", true},
		{"429 限流", 429, `{}`, 429, "qwenwork_rate_limited", true},
		{"403 权限", 403, `{}`, 403, "qwenwork_forbidden", true},
		{"500 服务错误", 200, `{"code":500}`, 502, "qwenwork_upstream_error", true},
	} {
		var body map[string]any
		if err := json.Unmarshal([]byte(tc.body), &body); err != nil {
			t.Fatal(err)
		}
		got := qwenworkFailure(qwenworkIntl, tc.status, body)
		if got.Status != tc.wantStatus || got.Code != tc.wantCode || got.Retry != tc.wantRetry {
			t.Fatalf("%s: got %+v", tc.name, got)
		}
	}
	var quotaModelErr *Error
	var body map[string]any
	_ = json.Unmarshal([]byte(`{"code":48713}`), &body)
	quotaModelErr = qwenworkFailure(qwenworkIntl, 200, body)
	if !quotaModelErr.QuotaExhausted || quotaModelErr.QuotaScope != "model" || quotaModelErr.ModelForbidden {
		t.Fatalf("48713 应按单模型额度不足处理（不做持久模型屏蔽）: %+v", quotaModelErr)
	}
}

func TestQwenWorkIntlQuota(t *testing.T) {
	var walletsHit bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			if !strings.Contains(r.URL.RawQuery, "user,plan,quota") || !strings.Contains(r.URL.RawQuery, "data_sharing") {
				t.Error("国际额度 include 参数缺失")
			}
			fmt.Fprintf(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"user_quota":{"total":500,"used":100,"remaining":400},"exceeded":true,"expires_at":%d},"plan":{"name":"Pro","next_due_date":%d}}}`,
				time.Now().Add(3*time.Hour).UnixMilli(), time.Now().Add(30*24*time.Hour).UnixMilli())
		case "/api/v1/adapter/user/wallets":
			// 官方 account.getUserWallets：国际个人额度查询会读网关钱包接口。
			walletsHit = true
			fmt.Fprint(w, `{"code":"ok","data":{"active_wallets":{"wallets":[]},"daily_credits":{"total_balance":0},"monthly_credits":{"total_balance":0},"longterm_credits":{"total_balance":0}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Balance == nil || *snap.Balance != 400 || snap.Used == nil || *snap.Used != 100 || snap.Total == nil || *snap.Total != 500 {
		t.Fatalf("国际额度快照异常: %+v", snap)
	}
	if snap.Exceeded == nil || !*snap.Exceeded {
		t.Fatalf("exceeded 未透传: %+v", snap.Exceeded)
	}
	if snap.ExpiresAt.IsZero() {
		t.Fatal("缺少套餐到期时间")
	}
	if !walletsHit {
		t.Fatal("国际个人额度应读取网关钱包接口（account.getUserWallets）")
	}
	// 403 on account-context => relogin（官方 openApiJsonRequest 把 401/403 都视为 UNAUTHORIZED）
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"errorCode":"UNAUTHORIZED"}`)
	}))
	defer denied.Close()
	adapter2 := &QwenWork{HTTP: denied.Client(), Base: denied.URL, Site: denied.URL}
	_, err = adapter2.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	var upstreamErr *Error
	if !errors.As(err, &upstreamErr) || upstreamErr.Code != "qwenwork_auth_expired" || upstreamErr.Status != 401 {
		t.Fatalf("403 应映射为登录失效: %v", err)
	}
}

func TestQwenWorkIntlRefresh(t *testing.T) {
	var bodies []map[string]any
	var headersSeen []http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/deviceToken/refresh" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		headersSeen = append(headersSeen, r.Header.Clone())
		fmt.Fprint(w, `{"code":0,"data":{"device_token":"a2","refresh_token":"r2","user_id":"u1","expires_in":3600}}`)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	personal, err := adapter.Refresh(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "a1", RefreshToken: "rt|u1|m1", MachineID: "m1", ExpiresAt: time.Now().Add(-time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if bodies[0]["target"] != "c" || bodies[0]["client_id"] != qwenworkIntl.ClientID || bodies[0]["redirect_uri"] != qwenworkIntl.RedirectURI || bodies[0]["refresh_token"] != "rt" {
		t.Fatalf("个人续期请求不对: %v", bodies[0])
	}
	if headersSeen[0].Get("X-QwenWork-Version") != "2.1.0" || headersSeen[0].Get("User-Agent") != "qoderwork/2.1.0" || headersSeen[0].Get("Login-Version") != "" {
		t.Fatalf("国际续期请求头不对: %v", headersSeen[0])
	}
	if remaining := time.Until(time.Unix(personal.ExpiresAt, 0)); remaining < 59*time.Minute || remaining > 61*time.Minute {
		t.Fatalf("expires_in 未按秒读取: %v", remaining)
	}
	if personal.AccessToken != "a2" || personal.RefreshToken != "r2" {
		t.Fatalf("续期结果异常: %+v", personal)
	}
	bizUID := qwenworkAccountUID(qwenworkIntl, "u1", "org-1", "team-1", "")
	if _, err := adapter.Refresh(context.Background(), "qwenwork:global", Credential{UID: bizUID, IsBiz: true, Organization: "org-1", Team: "team-1", AccessToken: "a1", RefreshToken: "rt", MachineID: "m1", ExpiresAt: time.Now().Add(-time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	if bodies[1]["target"] != "biz" || bodies[1]["team_id"] != "team-1" {
		t.Fatalf("企业续期请求不对: %v", bodies[1])
	}
}

func TestQwenWorkMaasCatalogAndMerge(t *testing.T) {
	payload := map[string]any{
		"schema_version": 2,
		"catalog": []any{
			map[string]any{"key": "qwen3.8-flash", "enable": true, "format": "openai/chat-completions", "is_reasoning": true, "is_vl": true, "max_input_tokens": 1000000, "harness": "oc", "price_factor": 0.1,
				"i18n":            map[string]any{"display_name": map[string]any{"en": "Standard", "zh": "标准"}},
				"context_config":  map[string]any{"1M": map[string]any{"token_count": 1000000, "is_default": true}},
				"thinking_config": map[string]any{"enabled": map[string]any{"efforts": map[string]any{"low": map[string]any{}, "high": map[string]any{}}}}},
			map[string]any{"key": "qwen3.8-flash", "enable": true, "format": "openai/chat-completions", "i18n": map[string]any{"display_name": map[string]any{"en": "Qwen3.8-Flash"}}},
			map[string]any{"key": "qwen4-max", "enable": true, "format": "anthropic/messages", "is_reasoning": true, "is_vl": true, "price_factor": 1.4,
				"i18n":            map[string]any{"display_name": map[string]any{"en": "Qwen4-Max"}, "description": map[string]any{"en": "Most capable", "zh": "最强"}},
				"thinking_config": map[string]any{"effort": "high"}, "model_params": map[string]any{"reasoning_effort": "high"},
				"badges": []any{map[string]any{"kind": "promotion", "labels": map[string]any{"en": "Now Live", "zh": "首发上线"}}}},
			map[string]any{"key": "minimax-m4", "enable": true, "format": "openai/chat-completions", "is_reasoning": true, "price_factor": 0.72,
				"thinking_policy": map[string]any{"default_level": "auto", "levels": map[string]any{
					"auto": map[string]any{"effort": "low"}, "high": map[string]any{"effort": "high"}, "low": map[string]any{"effort": "low"}}}},
			map[string]any{"key": "resp-model", "enable": true, "format": "openai/responses", "display_name": "Resp"},
			map[string]any{"key": "off-model", "enable": false, "format": "openai/chat-completions", "display_name": "Off"},
		},
	}
	models, err := qwenworkParseChatModes(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("MaaS 目录条目数异常: %d (%+v)", len(models), models)
	}
	first := models[0]
	if first.ID != "qwen3.8-flash" || first.Name != "Qwen3.8-Flash" || first.Context != 1000000 {
		t.Fatalf("MaaS 模型条目异常: %+v", first)
	}
	if first.Native["channel"] != "maas" || first.Native["format"] != "openai/chat-completions" || first.Native["key"] != "qwen3.8-flash" {
		t.Fatalf("MaaS 原生信息异常: %v", first.Native)
	}
	efforts, _ := first.Native["efforts"].([]any)
	if len(efforts) != 2 || efforts[0] != "high" || efforts[1] != "low" {
		t.Fatalf("MaaS 思考档位异常: %v", first.Native["efforts"])
	}
	if first.SupportsReasoning == nil || !*first.SupportsReasoning || len(first.Efforts) != 2 || first.Efforts[0] != "high" ||
		first.Credits != "x0.1" || !first.SupportsImages || first.MaxOutput != 0 {
		t.Fatalf("MaaS 顶层模型元数据异常: %+v", first)
	}
	if models[1].ID != "qwen4-max" || models[1].Native["format"] != "anthropic/messages" {
		t.Fatalf("anthropic 格式模型应保留: %+v", models[1])
	}
	if qwen4 := models[1]; qwen4.SupportsReasoning == nil || !*qwen4.SupportsReasoning || qwen4.DefaultEffort != "high" ||
		len(qwen4.Efforts) != 1 || qwen4.Efforts[0] != "high" || qwen4.Credits != "x1.4" ||
		qwen4.Description != "最强" || qwen4.DescriptionEn != "Most capable" ||
		qwen4.PromoLabel != "首发上线" || qwen4.PromoLabelEn != "Now Live" || !qwen4.SupportsImages {
		t.Fatalf("MaaS 推理档位/说明/营销标签异常: %+v", qwen4)
	}
	if m4 := models[2]; m4.ID != "minimax-m4" || m4.DefaultEffort != "low" || len(m4.Efforts) != 2 ||
		m4.Efforts[0] != "low" || m4.Efforts[1] != "high" || m4.Credits != "x0.72" {
		t.Fatalf("thinking_policy 档位映射异常: %+v", m4)
	}
	// 合并去重：qwork 的 id/upstreamKey 优先。
	qwork := []Model{{ID: "qwen3.8-flash", Name: "Qwork", Native: map[string]any{"key": "qwork-flash"}}}
	merged := qwenworkMergeModels(qwork, models)
	if len(merged) != 3 || merged[0].Name != "Qwork" || merged[1].ID != "qwen4-max" {
		t.Fatalf("合并去重异常: %+v", merged)
	}
}

func TestQwenWorkMaasChat(t *testing.T) {
	var chatHeaders http.Header
	var chatBody map[string]any
	envelope := func(inner string) string { return "data: " + inner + "\n\n" }
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			if r.Header.Get("X-QwenWork-Version") != "2.1.0" || r.Header.Get("X-QwenWork-Release-Version") != "2.1.0-26120204" || r.Header.Get("User-Agent") != "qoderwork/2.1.0" {
				t.Errorf("MaaS 签发头未对齐: %v", r.Header)
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, ok := body["session_id"]; ok {
				t.Errorf("非 UUID 会话键不应携带 session_id: %v", body)
			}
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":"conv-1","expires_at_ms":%d,"ttl_ms":7200000}}`, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			chatHeaders = r.Header.Clone()
			_ = json.NewDecoder(r.Body).Decode(&chatBody)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, envelope(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"glm-5.3","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`))
			fmt.Fprint(w, envelope(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"glm-5.3","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	var frames []map[string]any
	err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(frame map[string]any) error {
			frames = append(frames, frame)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if chatHeaders.Get("Authorization") != "Bearer maas-tok" || chatHeaders.Get("X-Session-Id") != "conv-1" ||
		chatHeaders.Get("x-mm-client-request-source") != "qwenwork_desktop" || chatHeaders.Get("x-mm-device-type") == "" ||
		len(chatHeaders.Get("x-mm-client-trace-id")) != 32 || chatHeaders.Get("x-qwenwork-app-mode") != "standard" {
		t.Fatalf("MaaS 推理头未对齐: %v", chatHeaders)
	}
	if chatBody["model"] != "glm-5.3" || chatBody["stream"] != true {
		t.Fatalf("MaaS 请求体异常: %v", chatBody)
	}
	var content, finish string
	for _, frame := range frames {
		choices, _ := frame["choices"].([]any)
		for _, choiceAny := range choices {
			choice := object(choiceAny)
			content += text(object(choice["delta"])["content"])
			if s := text(choice["finish_reason"]); s != "" {
				finish = s
			}
		}
	}
	if content != "hi" || finish != "stop" {
		t.Fatalf("MaaS 输出异常: content=%q finish=%q", content, finish)
	}
}

func TestQwenWorkMaasChatKeepsImageParts(t *testing.T) {
	var chatBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":"conv-img","expires_at_ms":%d,"ttl_ms":7200000}}`, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			_ = json.NewDecoder(r.Body).Decode(&chatBody)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"kimi-k3.1-pro\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":null}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"kimi-k3.1-pro\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "kimi-k3.1-pro", Native: map[string]any{"key": "kimi-k3.1-pro", "channel": "maas", "format": "openai/chat-completions", "is_vl": true, "supportsImages": true}}
	body := `{"model":"kimi-k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"看看这张图"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`
	if err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model, []byte(body), "conv-img", func(map[string]any) error { return nil }); err != nil {
		t.Fatal(err)
	}
	messages, _ := chatBody["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("MaaS 消息数异常: %v", chatBody["messages"])
	}
	parts, _ := object(messages[0])["content"].([]any)
	if len(parts) != 2 || text(object(parts[0])["text"]) != "看看这张图" ||
		text(object(parts[1])["type"]) != "image_url" || text(object(object(parts[1])["image_url"])["url"]) != "https://example.com/a.png" {
		t.Fatalf("MaaS 未原样保留图片段: %v", parts)
	}
}

func TestQwenWorkMaasAnthropicFormat(t *testing.T) {
	var msgHeaders http.Header
	var msgBody map[string]any
	claudeEvent := func(event string, data string) string { return "event: " + event + "\ndata: " + data + "\n\n" }
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":"conv-2","expires_at_ms":%d,"ttl_ms":7200000}}`, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/messages":
			msgHeaders = r.Header.Clone()
			_ = json.NewDecoder(r.Body).Decode(&msgBody)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, claudeEvent("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"qwen4-max","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":1}}}`))
			fmt.Fprint(w, claudeEvent("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`))
			fmt.Fprint(w, claudeEvent("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`))
			fmt.Fprint(w, claudeEvent("content_block_stop", `{"type":"content_block_stop","index":0}`))
			fmt.Fprint(w, claudeEvent("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`))
			fmt.Fprint(w, claudeEvent("message_stop", `{"type":"message_stop"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "qwen4-max", Native: map[string]any{"key": "qwen4-max", "channel": "maas", "format": "anthropic/messages"}}
	var frames []map[string]any
	err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"qwen4-max","messages":[{"role":"user","content":"hi"}],"max_tokens":64}`), "conv-2", func(frame map[string]any) error {
			frames = append(frames, frame)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if msgHeaders.Get("anthropic-version") != "2023-06-01" || msgHeaders.Get("X-Session-Id") != "conv-2" || msgHeaders.Get("x-mm-client-request-source") != "qwenwork_desktop" {
		t.Fatalf("anthropic 格式请求头异常: %v", msgHeaders)
	}
	if msgBody["model"] != "qwen4-max" || msgBody["stream"] != true {
		t.Fatalf("anthropic 格式请求体异常: %v", msgBody)
	}
	var content, finish string
	for _, frame := range frames {
		choices, _ := frame["choices"].([]any)
		for _, choiceAny := range choices {
			choice := object(choiceAny)
			content += text(object(choice["delta"])["content"])
			if s := text(choice["finish_reason"]); s != "" {
				finish = s
			}
		}
	}
	if content != "hello" || finish == "" {
		t.Fatalf("anthropic 流转换异常: content=%q finish=%q frames=%v", content, finish, frames)
	}
}

func TestQwenWorkIntlEnterpriseQuota(t *testing.T) {
	var usageHeaders http.Header
	var resetHit, contextHit bool
	expires := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	resetAt := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/quota/usage":
			usageHeaders = r.Header.Clone()
			if r.URL.RawQuery != "" {
				t.Errorf("企业额度接口不应附带查询串: %q", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `{"user_id":"u1","user_type":"enterprise","total_usage_percentage":25,"expires_at":%d,"is_quota_exceeded":false,"user_quota":{"total":1000,"used":250,"remaining":750},"daily_quota":{"total":50,"used":5,"remaining":45,"unit":"credits"},"add_on_quota":{"total":200,"used":20,"remaining":180},"org_resource_package":{"used":100,"cap":500,"unit":"credits"}}`, expires.UnixMilli())
		case "/api/v1/adapter/biz/settings/enterprise/quota":
			resetHit = true
			fmt.Fprint(w, `{"next_used_reset_at":"2027-01-01T00:00:00Z"}`)
		case "/api/v1/adapter/user/account-context":
			contextHit = true
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	uid := qwenworkAccountUID(qwenworkIntl, "u1", "org-1", "team-1", "")
	cred := Credential{UID: uid, IsBiz: true, Organization: "org-1", Team: "team-1", AccessToken: "tok", MachineID: "m1"}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", cred)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Balance == nil || *snap.Balance != 750 || snap.Total == nil || *snap.Total != 1000 || snap.Used == nil || *snap.Used != 250 {
		t.Fatalf("企业额度快照异常: %+v", snap)
	}
	if snap.Exceeded == nil || *snap.Exceeded || snap.ExpiresAt.IsZero() || !snap.RefreshAt.Equal(resetAt) {
		t.Fatalf("企业额度状态异常: exceeded=%v expires=%v refresh=%v", snap.Exceeded, snap.ExpiresAt, snap.RefreshAt)
	}
	if !resetHit || contextHit {
		t.Fatalf("企业额度请求路径异常: reset=%v context=%v", resetHit, contextHit)
	}
	if usageHeaders.Get("Authorization") != "Bearer tok" || usageHeaders.Get("X-QwenWork-Version") != "2.1.0" {
		t.Fatalf("企业额度请求头异常: %v", usageHeaders)
	}
	byName := map[string]QuotaPackage{}
	for _, p := range snap.Packages {
		byName[p.Name] = p
	}
	if len(snap.Packages) != 3 {
		t.Fatalf("企业额度分项数量异常: %+v", snap.Packages)
	}
	if p := byName["每日积分"]; p.Total == nil || *p.Total != 50 || p.Used == nil || *p.Used != 5 {
		t.Fatalf("每日额度分项异常: %+v", p)
	}
	if p := byName["加购积分"]; p.Total == nil || *p.Total != 200 || p.Used == nil || *p.Used != 20 {
		t.Fatalf("加购额度分项异常: %+v", p)
	}
	if p := byName["组织共享额度"]; p.Total == nil || *p.Total != 500 || p.Used == nil || *p.Used != 100 {
		t.Fatalf("组织共享额度分项异常: %+v", p)
	}
}

func TestQwenWorkIntlEnterpriseQuotaErrors(t *testing.T) {
	uid := qwenworkAccountUID(qwenworkIntl, "u1", "org-1", "team-1", "")
	cred := Credential{UID: uid, IsBiz: true, Organization: "org-1", Team: "team-1", AccessToken: "tok", MachineID: "m1"}
	// 重置接口 500 不影响主额度。
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/quota/usage":
			fmt.Fprint(w, `{"user_id":"u1","user_quota":{"total":10,"used":1,"remaining":9}}`)
		case "/api/v1/adapter/biz/settings/enterprise/quota":
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"boom"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", cred)
	if err != nil || snap.Balance == nil || *snap.Balance != 9 || !snap.RefreshAt.IsZero() {
		t.Fatalf("重置接口非致命失败处理异常: %+v %v", snap, err)
	}
	// 重置接口 401 视为登录失效。
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/quota/usage" {
			fmt.Fprint(w, `{"user_id":"u1","user_quota":{"total":10,"used":1,"remaining":9}}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"code":"authentication_required"}`)
	}))
	defer unauthorized.Close()
	adapter2 := &QwenWork{HTTP: unauthorized.Client(), Base: unauthorized.URL, Site: unauthorized.URL}
	_, err = adapter2.Quota(context.Background(), "qwenwork:global", cred)
	var upstreamErr *Error
	if !errors.As(err, &upstreamErr) || upstreamErr.Status != 401 || upstreamErr.Code != "qwenwork_auth_expired" {
		t.Fatalf("重置接口 401 应映射为登录失效: %v", err)
	}
	// 重置接口 403 同官方 UNAUTHORIZED 处理，视为登录失效。
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/quota/usage" {
			fmt.Fprint(w, `{"user_id":"u1","user_quota":{"total":10,"used":1,"remaining":9}}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"code":"forbidden"}`)
	}))
	defer forbidden.Close()
	adapterForbidden := &QwenWork{HTTP: forbidden.Client(), Base: forbidden.URL, Site: forbidden.URL}
	_, err = adapterForbidden.Quota(context.Background(), "qwenwork:global", cred)
	if !errors.As(err, &upstreamErr) || upstreamErr.Status != 401 || upstreamErr.Code != "qwenwork_auth_expired" {
		t.Fatalf("重置接口 403 应映射为登录失效: %v", err)
	}
	// 缺少 user_quota 视为格式错误，不报告为零余额。
	malformed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"user_id":"u1","is_quota_exceeded":true}`)
	}))
	defer malformed.Close()
	adapter3 := &QwenWork{HTTP: malformed.Client(), Base: malformed.URL, Site: malformed.URL}
	if _, err := adapter3.Quota(context.Background(), "qwenwork:global", cred); err == nil {
		t.Fatal("缺少 user_quota 应报错")
	}
	// 用户身份不一致。
	mismatch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"user_id":"other","user_quota":{"total":10,"used":1,"remaining":9}}`)
	}))
	defer mismatch.Close()
	adapter4 := &QwenWork{HTTP: mismatch.Client(), Base: mismatch.URL, Site: mismatch.URL}
	_, err = adapter4.Quota(context.Background(), "qwenwork:global", cred)
	var conflict *Error
	if !errors.As(err, &conflict) || conflict.Status != 409 {
		t.Fatalf("身份不一致应返回 409: %v", err)
	}
}

func TestQwenWorkPollRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if d := qwenworkPollRetryDelay("", 0, now); d != time.Second {
		t.Fatalf("首次退避应为 1 秒: %v", d)
	}
	if d := qwenworkPollRetryDelay("", 2, now); d != 4*time.Second {
		t.Fatalf("第三次退避应为 4 秒: %v", d)
	}
	if d := qwenworkPollRetryDelay("5", 0, now); d != 5*time.Second {
		t.Fatalf("retry-after 秒数应优先: %v", d)
	}
	if d := qwenworkPollRetryDelay("2", 2, now); d != 4*time.Second {
		t.Fatalf("retry-after 短于退避时应取退避: %v", d)
	}
	if d := qwenworkPollRetryDelay(now.Add(7*time.Second).Format(http.TimeFormat), 0, now); d != 7*time.Second {
		t.Fatalf("retry-after HTTP 日期应优先: %v", d)
	}
}

func TestQwenWorkIntlPollTransientRetry(t *testing.T) {
	oldWait := qwenworkPollWait
	var delays []time.Duration
	qwenworkPollWait = func(ctx context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	defer func() { qwenworkPollWait = oldWait }()
	var polls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/poll":
			n := polls.Add(1)
			if n <= 2 {
				if n == 2 {
					w.Header().Set("Retry-After", "5")
				}
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"error":"bad gateway"}`)
				return
			}
			q := r.URL.Query()
			sum := sha256.Sum256([]byte(q.Get("verifier")))
			challenge := base64.RawURLEncoding.EncodeToString(sum[:])
			fmt.Fprintf(w, `{"token":"root-token","refresh_token":"root-refresh","user_id":"u-intl","expires_in":7200,"nonce":%q,"code_challenge":%q,"code_challenge_method":"S256"}`, q.Get("nonce"), challenge)
		case "/api/v1/adapter/user/account-context":
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u-intl","name":"Intl User","email":"i@example.com","is_biz":false}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	manager, err := Open("", backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	login, err := manager.StartLogin("qwenwork:global", "")
	if err != nil {
		t.Fatal(err)
	}
	completed, err := manager.CompleteLogin(context.Background(), login.State, "")
	if err != nil || completed.Pending || completed.AccountID == "" {
		t.Fatalf("瞬态重试后登录应成功: %+v %v", completed, err)
	}
	if polls.Load() != 3 {
		t.Fatalf("轮询次数异常: %d", polls.Load())
	}
	if len(delays) != 2 || delays[0] != time.Second || delays[1] != 5*time.Second {
		t.Fatalf("退避间隔异常: %v", delays)
	}
	c := manager.data.Accounts[0].Credential
	if c.AccessToken != "root-token" || c.RefreshToken != "root-refresh" || c.UID != "u-intl" || c.Name != "Intl User" {
		t.Fatalf("根级轮询结果未保存: %+v", c)
	}
}

func TestQwenWorkIntlPollNoRetryWhenFailed(t *testing.T) {
	oldWait := qwenworkPollWait
	var waits atomic.Int32
	qwenworkPollWait = func(ctx context.Context, delay time.Duration) error {
		waits.Add(1)
		return nil
	}
	defer func() { qwenworkPollWait = oldWait }()
	for _, tc := range []struct {
		name   string
		header map[string]string
	}{
		{"flow failed", map[string]string{"x-device-flow-state": "failed"}},
		{"failure reason", map[string]string{"x-device-flow-failure-reason": "quota"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				polls.Add(1)
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"error":"failed"}`)
			}))
			defer backend.Close()
			manager, err := Open("", backend.Client())
			if err != nil {
				t.Fatal(err)
			}
			manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
			login, err := manager.StartLogin("qwenwork:global", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := manager.CompleteLogin(context.Background(), login.State, ""); err == nil {
				t.Fatal("失败态不应重试并应报错")
			}
			if polls.Load() != 1 || waits.Load() != 0 {
				t.Fatalf("失败态不应重试: polls=%d waits=%d", polls.Load(), waits.Load())
			}
		})
	}
}

func TestQwenWorkIntlPollBindingMismatch(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/deviceToken/poll" {
			fmt.Fprint(w, `{"token":"t","refresh_token":"r","user_id":"u1","expires_in":60,"nonce":"wrong","code_challenge":"x","code_challenge_method":"S256"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer backend.Close()
	manager, err := Open("", backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	login, err := manager.StartLogin("qwenwork:global", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.CompleteLogin(context.Background(), login.State, "")
	var upstreamErr *Error
	if !errors.As(err, &upstreamErr) || upstreamErr.Status != 409 {
		t.Fatalf("根级绑定字段不一致应返回 409: %v", err)
	}
}

func TestQwenWorkIntlStateQuery(t *testing.T) {
	oldIP := qwenworkLocalIPv4
	qwenworkLocalIPv4 = func() string { return "10.0.0.8" }
	defer func() { qwenworkLocalIPv4 = oldIP }()
	var intlState, cnState, refreshState string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			if r.URL.Query().Get("include") == "user,plan,quota" {
				cnState = r.URL.Query().Get("state")
				fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"total":100,"used":10,"remaining":90}}}`)
				return
			}
			intlState = r.URL.Query().Get("state")
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"total":100,"used":10,"remaining":90}}}`)
		case "/api/v1/deviceToken/refresh":
			refreshState = r.URL.Query().Get("state")
			fmt.Fprint(w, `{"code":0,"data":{"device_token":"a2","refresh_token":"r2","user_id":"u1","expires_in":3600}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1", RefreshToken: "rt"}
	if _, err := adapter.user(context.Background(), "qwenwork:global", cred); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Quota(context.Background(), "qwenwork:global", cred); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Refresh(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "a1", RefreshToken: "rt", MachineID: "m1", ExpiresAt: time.Now().Add(-time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	want := `{"v":1,"ip":"10.0.0.8","user_agent":"qoderwork/2.1.0"}`
	decode := func(name, value string) {
		t.Helper()
		if value == "" {
			t.Fatalf("%s 缺少 state 查询参数", name)
		}
		raw, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil {
			t.Fatalf("%s state 不是 base64url: %v", name, err)
		}
		if string(raw) != want {
			t.Fatalf("%s state 载荷异常: %s", name, raw)
		}
	}
	decode("account-context", intlState)
	decode("refresh", refreshState)
	if _, err := adapter.Quota(context.Background(), "qwenwork:cn", cred); err != nil {
		t.Fatal(err)
	}
	if cnState != "" {
		t.Fatalf("国内不应发送 state: %q", cnState)
	}
}

func TestQwenWorkIntlSessionPolicyAndMachine(t *testing.T) {
	var chatHeaders http.Header
	var contextHits atomic.Int32
	envelope := func(inner string) string {
		b, _ := json.Marshal(map[string]any{"code": 200, "body": inner})
		return "data: " + string(b) + "\n\n"
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/algo/api/v2/service/pro/sse/agent_chat_generation":
			chatHeaders = r.Header.Clone()
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"content":"ok"}}]}`))
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			fmt.Fprint(w, "data: [DONE]\n\n")
		case "/api/v1/adapter/user/account-context":
			contextHits.Add(1)
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"data_sharing":{"mode":"private"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "Pro", Native: map[string]any{"key": "qwork-advanced", "source": "system", "format": "openai", "max_input_tokens": int64(1000000)}}
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1", MachineCode: "mc-9", MachineHostname: "workstation-01", MachineToken: "mt-9", MachineType: "9"}
	run := func() {
		t.Helper()
		if err := adapter.Chat(context.Background(), "qwenwork:global", cred, model,
			[]byte(`{"messages":[{"role":"user","content":"hi"}]}`), "sess-1", func(map[string]any) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if chatHeaders.Get("Cosy-Data-Policy") != "disagree" || chatHeaders.Get("Cosy-MachineCode") != "mc-9" ||
		chatHeaders.Get("Cosy-MachineHostname") != "workstation-01" || chatHeaders.Get("Cosy-Machinetoken") != "mt-9" ||
		chatHeaders.Get("Cosy-Machinetype") != "9" {
		t.Fatalf("国际 COSY 机器与数据策略头异常: %v", chatHeaders)
	}
	if contextHits.Load() != 1 {
		t.Fatalf("首次请求应读取一次 account-context: %d", contextHits.Load())
	}
	run()
	if contextHits.Load() != 1 {
		t.Fatalf("策略应命中缓存，不应重复读取 account-context: %d", contextHits.Load())
	}
}

func TestQwenWorkIntlUserDataPolicy(t *testing.T) {
	var stateQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/adapter/user/account-context" {
			http.NotFound(w, r)
			return
		}
		stateQuery = r.URL.Query().Get("state")
		fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u1","name":"N","email":"e@example.com","is_biz":false,"organization_tags":["Alibaba","Beta"]},"data_sharing":{"mode":"shared"}}}`)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	c, err := adapter.user(context.Background(), "qwenwork:global", Credential{AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if c.DataPolicy != "shared" {
		t.Fatalf("data_sharing.mode 未保存: %+v", c)
	}
	if stateQuery == "" {
		t.Fatal("account-context 缺少 state 查询参数")
	}
	sess := adapter.qwenworkSession(context.Background(), qwenworkIntl, c)
	if sess.DataPolicy != "agree" || strings.Join(sess.Identity.OrganizationTags, ",") != "Alibaba,Beta" {
		t.Fatalf("会话数据策略/组织标签异常: policy=%q tags=%v", sess.DataPolicy, sess.Identity.OrganizationTags)
	}
}

func TestQwenWorkIntlEnterpriseDataSharing(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/adapter/biz/settings/enterprise" || r.URL.Query().Get("include") != "data-sharing-mode" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":{"data-sharing-mode":{"mode":"private"}}}`)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	if mode := adapter.qwenworkEnterpriseDataSharing(context.Background(), qwenworkIntl, Credential{AccessToken: "tok"}); mode != "private" {
		t.Fatalf("企业数据共享模式解析异常: %q", mode)
	}
}

func TestQwenWorkMachineHostname(t *testing.T) {
	if got := qwenworkMachineHostname(Credential{MachineHostname: "  My-Host  "}); got != "My-Host" {
		t.Fatalf("已保存主机名规范化异常: %q", got)
	}
	if got := qwenworkMachineHostname(Credential{}); got == "" {
		t.Fatal("缺少主机名时应取本机 hostname")
	} else if !qwenworkPrintable(got) || len(got) > 96 {
		t.Fatalf("本机 hostname 未规范化: %q", got)
	}
	if got := qwenworkMachineHostname(Credential{MachineHostname: "主机名"}); got == "" || !qwenworkPrintable(got) || len(got) > 96 {
		t.Fatalf("非 ASCII 主机名未规范化: %q", got)
	}
}

func TestQwenWorkStateQueryOmitsEmpty(t *testing.T) {
	oldIP := qwenworkLocalIPv4
	qwenworkLocalIPv4 = func() string { return "" }
	defer func() { qwenworkLocalIPv4 = oldIP }()
	got := qwenworkStateQuery(qwenworkIntl, "")
	want := "state=" + base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"user_agent":"qoderwork/2.1.0"}`))
	if got != want {
		t.Fatalf("无本机 IPv4 时 state 载荷异常: %q", got)
	}
	if qwenworkStateQuery(qwenworkCN, "1.2.3.4") != "" {
		t.Fatal("国内不应生成 state")
	}
}

func TestQwenWorkStateIPEgress(t *testing.T) {
	oldIP := qwenworkLocalIPv4
	qwenworkLocalIPv4 = func() string { return "10.0.0.8" }
	defer func() { qwenworkLocalIPv4 = oldIP }()
	exits := map[string]string{"proxy-a": "203.0.113.7", "": "198.51.100.9"}
	exit := func(_ context.Context, proxyID string) string { return exits[proxyID] }
	// 绑代理：取代理出口 IP，不报本机局域网 IP。
	if got := qwenworkStateIPFor(context.Background(), "proxy-a", exit); got != "203.0.113.7" {
		t.Fatalf("绑代理应使用代理出口 IP: %q", got)
	}
	// 代理出口探测失败：留空，不误报本机 IP。
	if got := qwenworkStateIPFor(context.Background(), "proxy-unknown", exit); got != "" {
		t.Fatalf("未知代理出口应留空: %q", got)
	}
	// 默认线路：取默认出口 IP；未探测到回退本机 IPv4。
	if got := qwenworkStateIPFor(context.Background(), "", exit); got != "198.51.100.9" {
		t.Fatalf("默认线路应使用默认出口 IP: %q", got)
	}
	if got := qwenworkStateIPFor(context.Background(), "", nil); got != "10.0.0.8" {
		t.Fatalf("无出口探测时应回退本机 IPv4: %q", got)
	}
	// 请求上下文带账号线路时按线路取 IP。
	q := &QwenWork{ProxyExit: exit}
	ctx := context.WithValue(context.Background(), providerRouteKey{}, "proxy-a")
	if got := q.qwenworkStateIP(ctx); got != "203.0.113.7" {
		t.Fatalf("按线路取 state.ip 异常: %q", got)
	}
	if got := q.qwenworkStateIP(context.Background()); got != "198.51.100.9" {
		t.Fatalf("无线路时应取默认出口 IP: %q", got)
	}
}

func TestQwenWorkIdentityUMID(t *testing.T) {
	m, _, calls := testQoderMachine(t)
	// 国际环境 4，国内环境 0；写入机器身份与规范化主机名。
	global, err := m.qwenworkIdentity(context.Background(), "qwenwork:global", "", Credential{UID: "u1", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if global.MachineToken != "fixture-token-4-1" || global.MachineType != "fixture-type" || global.MachineCode != "fixture-code" ||
		!global.MachineLocal || global.MachineHostname == "" || global.MachineOS == "" {
		t.Fatalf("国际 UMID 机器身份异常: %+v", global)
	}
	cn, err := m.qwenworkIdentity(context.Background(), "qwenwork:cn", "", Credential{UID: "u1", MachineID: "m1"})
	if err != nil || cn.MachineToken != "fixture-token-0-2" {
		t.Fatalf("国内 UMID 环境映射异常: %+v %v", cn, err)
	}
	// 导入的官方身份继续透传，不再调用组件。
	imported := Credential{UID: "u1", MachineID: "m1", MachineToken: "official-token", MachineType: "official-type", MachineCode: "official-code"}
	before := calls.Load()
	got, err := m.qwenworkIdentity(context.Background(), "qwenwork:global", "", imported)
	if err != nil || got != imported || calls.Load() != before {
		t.Fatalf("导入身份不应被覆盖: %+v %v calls=%d", got, err, calls.Load()-before)
	}
	// 组件非路由失败时保留原凭证，不阻断千问办公请求。
	m2, u2, _ := testQoderMachine(t)
	u2.run = func(context.Context, string, int, string) (qoderMachineInfo, error) {
		return qoderMachineInfo{}, errors.New("boom")
	}
	kept, err := m2.qwenworkIdentity(context.Background(), "qwenwork:global", "", Credential{UID: "u1", MachineID: "m1"})
	if err != nil || kept.MachineToken != "" || kept.MachineLocal {
		t.Fatalf("UMID 组件失败不应阻断请求: %+v %v", kept, err)
	}
	// 路由失败需要向上返回，避免绕过绑定代理。
	m3, u3, _ := testQoderMachine(t)
	u3.run = func(context.Context, string, int, string) (qoderMachineInfo, error) {
		return qoderMachineInfo{}, &upstream.RouteError{Proxy: "p1", Err: errors.New("dial failed")}
	}
	if _, err := m3.qwenworkIdentity(context.Background(), "qwenwork:global", "", Credential{UID: "u1", MachineID: "m1"}); !upstream.IsRouteError(err) {
		t.Fatalf("路由失败应返回: %v", err)
	}
}

func TestQwenWorkStateProxyIP(t *testing.T) {
	var state string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/adapter/user/account-context" {
			http.NotFound(w, r)
			return
		}
		state = r.URL.Query().Get("state")
		fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"total":10,"used":1,"remaining":9}}}`)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL, ProxyExit: func(_ context.Context, id string) string {
		if id == "proxy-x" {
			return "203.0.113.7"
		}
		return ""
	}}
	ctx := context.WithValue(context.Background(), providerRouteKey{}, "proxy-x")
	if _, err := adapter.Quota(ctx, "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["ip"] != "203.0.113.7" {
		t.Fatalf("state.ip 应为代理出口 IP: %s", raw)
	}
}

func TestQwenWorkMaasSessionIDUUID(t *testing.T) {
	for _, tc := range []struct {
		name         string
		conversation string
		wantID       string
	}{
		{"标准 UUID 透传", "11111111-2222-3333-4444-555555555555", "11111111-2222-3333-4444-555555555555"},
		{"无连字符 UUID 规范化", "11111111222233334444555555555555", "11111111-2222-3333-4444-555555555555"},
		{"非 UUID 不发送", "sess-not-uuid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/desktop-sessions" {
					http.NotFound(w, r)
					return
				}
				_ = json.NewDecoder(r.Body).Decode(&got)
				sid := "server-assigned"
				if v, ok := got["session_id"].(string); ok {
					sid = v
				}
				fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`, sid, time.Now().Add(2*time.Hour).UnixMilli())
			}))
			defer backend.Close()
			adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
			if _, err := adapter.qwenworkMaasSession(context.Background(), Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, true, tc.conversation); err != nil {
				t.Fatal(err)
			}
			sid, _ := got["session_id"].(string)
			if sid != tc.wantID {
				t.Fatalf("session_id=%q, want %q (body=%v)", sid, tc.wantID, got)
			}
		})
	}
}

type catalogAdapter struct {
	*fakeAdapter
	models []Model
}

func (a *catalogAdapter) Models(context.Context, string, Credential) ([]Model, error) {
	return a.models, nil
}

func TestCatalogDetailsCarriesModelMetadata(t *testing.T) {
	m, _ := testManager(t, filepath.Join(t.TempDir(), "providers.json"))
	yes := true
	m.adapters["qwenwork"] = &catalogAdapter{fakeAdapter: &fakeAdapter{}, models: []Model{{
		ID: "deepseek-flash", Name: "DeepSeek-V4.1-Flash", Tools: true, Context: 1000000,
		SupportsReasoning: &yes, Efforts: []string{"high"}, DefaultEffort: "high",
		Credits: "x0.2", SupportsImages: true, Description: "说明", DescriptionEn: "Desc",
		PromoLabel: "首发上线", PromoLabelEn: "Now Live",
	}}}
	if _, err := m.Import(context.Background(), AccountInput{Target: "qwenwork:global", Credential: Credential{UID: "u1", AccessToken: "tok", MachineID: "m1", ExpiresAt: time.Now().Add(time.Hour).Unix()}}); err != nil {
		t.Fatal(err)
	}
	out, _ := m.CatalogDetails(context.Background(), nil, true)
	if len(out) != 1 {
		t.Fatalf("目录条目异常: %v", out)
	}
	e := out[0]
	if e["id"] != "qwenwork:global:deepseek-flash" || e["credits"] != "x0.2" || e["supports_images"] != true ||
		e["description"] != "说明" || e["description_en"] != "Desc" || e["promo_label"] != "首发上线" || e["promo_label_en"] != "Now Live" ||
		e["supports_reasoning"] != true || e["reasoning_default_effort"] != "high" {
		t.Fatalf("目录元数据缺失: %v", e)
	}
	if efforts, _ := e["reasoning_supported_efforts"].([]string); len(efforts) != 1 || efforts[0] != "high" {
		t.Fatalf("思考档位异常: %v", e["reasoning_supported_efforts"])
	}
	if mods, _ := e["modalities"].(map[string][]string); len(mods["input"]) != 2 || mods["input"][1] != "image" {
		t.Fatalf("视觉模态异常: %v", e["modalities"])
	}
}
