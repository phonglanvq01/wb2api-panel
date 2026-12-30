// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"crypto/md5"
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
)

func TestQwenWorkDeviceLogin(t *testing.T) {
	var polls atomic.Int32
	var machineSeen atomic.Value
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/poll":
			if r.URL.Query().Get("nonce") == "" || r.URL.Query().Get("verifier") == "" || r.URL.Query().Get("challenge_method") != "S256" {
				t.Error("设备授权轮询参数缺失")
			}
			if r.Header.Get("User-Agent") != qwenworkUserAgent || r.Header.Get("X-Request-Id") == "" {
				t.Error("轮询请求头未对齐官方客户端")
			}
			if polls.Add(1) == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			expires := time.Now().Add(2 * time.Hour).UnixMilli()
			fmt.Fprintf(w, `{"code":0,"data":{"token":"qw-access","refresh_token":"qw-refresh","user_id":"raw-user","expires_at":%d}}`, expires)
		case "/api/v1/adapter/user/account-context":
			if r.Header.Get("Authorization") != "Bearer qw-access" {
				t.Error("用户资料未使用设备令牌")
			}
			if !strings.Contains(r.URL.RawQuery, "user,plan,quota") {
				t.Error("用户资料 include 参数缺失")
			}
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"raw-user","name":"千问用户","email":"qw@example.com","is_biz":false}}}`)
		default:
			t.Errorf("未知请求 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	path := filepath.Join(t.TempDir(), "providers.json")
	manager, err := Open(path, backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	login, err := manager.StartLogin("qwenwork:cn", "")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "https" || parsed.Host != "gateway.qwenwork.cn" || parsed.Path != "/device/selectAccounts" {
		t.Fatalf("授权地址未对齐官方入口: %s", login.URL)
	}
	q := parsed.Query()
	if q.Get("challenge") == "" || q.Get("challenge_method") != "S256" || q.Get("machine_id") == "" ||
		q.Get("nonce") != login.State || q.Get("client_id") != qwenworkCN.ClientID || q.Get("redirect_uri") != qwenworkCN.RedirectURI {
		t.Fatalf("授权参数不完整: %s", login.URL)
	}
	machineSeen.Store(q.Get("machine_id"))
	pending, err := manager.CompleteLogin(context.Background(), login.State, "")
	if err != nil || !pending.Pending {
		t.Fatalf("404 应表示等待网页授权: %+v %v", pending, err)
	}
	manager.logins[login.State].lastPoll = time.Now().Add(-3 * time.Second)
	completed, err := manager.CompleteLogin(context.Background(), login.State, "")
	if err != nil || completed.Pending || completed.AccountID != stableAccountID("qwenwork:cn", "raw-user") {
		t.Fatalf("千问办公设备登录未保存账号: %+v %v", completed, err)
	}
	if polls.Load() != 2 {
		t.Fatalf("轮询次数异常: %d", polls.Load())
	}
	restarted, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	account := restarted.data.Accounts[0]
	c := account.Credential
	if c.AccessToken != "qw-access" || c.RefreshToken != "qw-refresh" || c.UID != "raw-user" ||
		c.Name != "千问用户" || c.Email != "qw@example.com" || c.MachineID != machineSeen.Load().(string) {
		t.Fatalf("设备凭证没有完整持久化: %+v", c)
	}
	if remaining := time.Until(time.Unix(c.ExpiresAt, 0)); remaining < 119*time.Minute || remaining > 2*time.Hour {
		t.Fatalf("过期时间未按绝对时刻读取: %v", remaining)
	}
	if len(account.Targets) != 1 || account.Targets[0] != "qwenwork:cn" {
		t.Fatalf("目标异常: %v", account.Targets)
	}
}

func TestQwenWorkRefresh(t *testing.T) {
	var seen struct{ refresh, target, client, redirect, loginVersion string }
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/deviceToken/refresh" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		seen.refresh, _ = body["refresh_token"].(string)
		seen.target, _ = body["target"].(string)
		seen.client, _ = body["client_id"].(string)
		seen.redirect, _ = body["redirect_uri"].(string)
		seen.loginVersion = r.Header.Get("Login-Version")
		if r.Header.Get("X-Request-Id") == "" || r.Header.Get("User-Agent") != qwenworkUserAgent {
			t.Error("续期请求头不完整")
		}
		fmt.Fprintf(w, `{"code":0,"data":{"device_token":"new-access","refresh_token":"new-refresh","user_id":"u1","expiresAt":%d}}`, time.Now().Add(24*time.Hour).UnixMilli())
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	cred := Credential{UID: "u1", AccessToken: "old-access", RefreshToken: "rt-1|u1|m1", MachineID: "m1", ExpiresAt: time.Now().Add(-time.Minute).Unix()}
	next, err := adapter.Refresh(context.Background(), "qwenwork:cn", cred)
	if err != nil {
		t.Fatal(err)
	}
	if next.AccessToken != "new-access" || next.RefreshToken != "new-refresh" || next.UID != "u1" {
		t.Fatalf("续期结果异常: %+v", next)
	}
	if seen.refresh != "rt-1" || seen.target != "c" || seen.client != qwenworkCN.ClientID || seen.redirect != qwenworkCN.RedirectURI || seen.loginVersion != "v2" {
		t.Fatalf("续期请求形状不对: %+v", seen)
	}
	if remaining := time.Until(time.Unix(next.ExpiresAt, 0)); remaining < 23*time.Hour {
		t.Fatalf("续期过期时间异常: %v", remaining)
	}
	if _, err := adapter.Refresh(context.Background(), "qwenwork:cn", Credential{UID: "u1-biz-abc", IsBiz: true, RefreshToken: "rt", MachineID: "m1"}); err == nil {
		t.Fatal("企业账号不应走个人设备续期")
	}
}

// verifyQwenWorkSigned 校验 COSY 头与 MD5 签名：路径去掉查询串与 /algo 前缀，签名覆盖已编码正文。
func verifyQwenWorkSigned(t *testing.T, r *http.Request, body string) {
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
	if p["version"] != "v1" || p["cosyVersion"] != "1.1.52" || p["info"] == "" || p["requestId"] == "" {
		t.Fatalf("COSY 载荷异常: %v", p)
	}
	sigPath := strings.TrimPrefix(r.URL.Path, "/algo")
	sum := md5.Sum([]byte(payloadB64 + "\n" + r.Header.Get("Cosy-Key") + "\n" + r.Header.Get("Cosy-Date") + "\n" + body + "\n" + sigPath))
	if hex.EncodeToString(sum[:]) != sig {
		t.Fatalf("COSY 签名不匹配 path=%s", sigPath)
	}
	if r.Header.Get("Cosy-Version") != "1.1.52" || r.Header.Get("Cosy-Clienttype") != "6" || r.Header.Get("Cosy-Machinetype") != "5" ||
		r.Header.Get("Cosy-Scene") != "qwork" || r.Header.Get("Cosy-Business-Product") != "qoder_work" || r.Header.Get("Login-Version") != "v2" ||
		r.Header.Get("User-Agent") != qwenworkUserAgent {
		t.Fatal("COSY 头未对齐千问办公")
	}
	if r.Header.Get("Cosy-Clientip") != r.Header.Get("Cosy-Machineid") || r.Header.Get("Cosy-Sigpath") != sigPath {
		t.Fatal("COSY 机器或签名路径头异常")
	}
	if r.Header.Get("Cosy-Bodylength") != fmt.Sprint(len(body)) {
		t.Fatal("Cosy-Bodylength 不等于请求体长度")
	}
	sumBody := md5.Sum([]byte(body))
	if r.Header.Get("Cosy-Bodyhash") != hex.EncodeToString(sumBody[:]) {
		t.Fatal("Cosy-Bodyhash 不等于请求体 MD5")
	}
}

func TestQwenWorkModelsAndChat(t *testing.T) {
	var chatBody []byte
	envelope := func(inner string) string {
		b, _ := json.Marshal(map[string]any{"code": 200, "body": inner})
		return "data: " + string(b) + "\n\n"
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/algo/api/v2/model/list":
			if r.URL.Query().Get("Encode") != "1" || r.Header.Get("Cosy-Sigpath") != "/api/v2/model/list" {
				t.Error("目录请求形状不对")
			}
			verifyQwenWorkSigned(t, r, "")
			fmt.Fprint(w, `{"code":200,"qwork":[{"key":"k-pro","display_name":"Qwen3.8 Max","enable":true,"max_input_tokens":131072,"is_reasoning":true,"thinking_config":{"enabled":{"efforts":{"low":{},"high":{}}}}},{"key":"k-off","display_name":"Off Model","enable":false},{"key":"k-flash","display_name":"Flash"}]}`)
		case "/algo/api/v2/service/pro/sse/agent_chat_generation":
			raw, _ := io.ReadAll(r.Body)
			chatBody = raw
			if r.URL.Query().Get("FetchKeys") != "llm_model_result" || r.URL.Query().Get("AgentId") != "agent_common" || r.URL.Query().Get("Encode") != "1" {
				t.Error("对话请求查询参数不对")
			}
			verifyQwenWorkSigned(t, r, string(raw))
			if r.Header.Get("X-Model-Key") != "k-pro" || r.Header.Get("X-Internal-Model-Key") != "k-pro" || r.Header.Get("X-Model-Source") != "system" {
				t.Error("模型标识头缺失")
			}
			if r.Header.Get("Accept") != "text/event-stream" {
				t.Error("SSE Accept 缺失")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`))
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"content":"<think>plan</think>hello"}}]}`))
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			fmt.Fprint(w, envelope(`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`))
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}
	models, err := adapter.Models(context.Background(), "qwenwork:cn", cred)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("目录条目数异常: %d", len(models))
	}
	pro := models[0]
	if pro.ID != "Qwen3.8Max" || pro.Name != "Qwen3.8 Max" || !pro.Tools || pro.Context != 131072 {
		t.Fatalf("模型条目异常: %+v", pro)
	}
	if pro.Native["key"] != "k-pro" || pro.Native["reasoning"] != true || pro.Native["permissionKnown"] != true || pro.Native["accountEnabled"] != true {
		t.Fatalf("模型原生信息异常: %v", pro.Native)
	}
	efforts, _ := pro.Native["efforts"].([]any)
	if len(efforts) != 2 || efforts[0] != "high" || efforts[1] != "low" {
		t.Fatalf("思考档位未按目录声明排序: %v", pro.Native["efforts"])
	}
	if pro.SupportsReasoning == nil || !*pro.SupportsReasoning || len(pro.Efforts) != 2 || pro.Efforts[0] != "high" || pro.Efforts[1] != "low" {
		t.Fatalf("qwork 顶层思考元数据异常: %+v", pro)
	}
	if models[1].SupportsReasoning != nil || len(models[1].Efforts) != 0 {
		t.Fatalf("未声明 is_reasoning 且无 thinking_config 时不应臆断思考能力: %+v", models[1])
	}
	if models[1].Native["permissionKnown"] != true || models[1].Native["accountEnabled"] != false {
		t.Fatalf("禁用模型权限标记异常: %v", models[1].Native)
	}
	if models[2].Native["permissionKnown"] != false {
		t.Fatalf("缺失 enable 不应视为已知权限: %v", models[2].Native)
	}

	body := `{"model":"Qwen3.8Max","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"lookup","description":"d","parameters":{"type":"object"}}}],"tool_choice":"auto","max_tokens":100,"temperature":0.5}`
	var frames []map[string]any
	err = adapter.Chat(context.Background(), "qwenwork:cn", cred, pro, []byte(body), "sess-1", func(frame map[string]any) error {
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := cosy.Decode(string(chatBody))
	if err != nil {
		t.Fatalf("对话请求体不是 COSY 编码: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(decoded, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["session_type"] != "qoder_work" || payload["agent_id"] != "agent_common" || payload["chat_task"] != "FREE_INPUT" {
		t.Fatalf("对话信封字段异常: %v", payload)
	}
	business := object(payload["business"])
	if business["product"] != "qoder_work" || business["version"] != "1.1.52" || business["stage"] != "processing" || business["type"] != "agent" {
		t.Fatalf("business 字段异常: %v", business)
	}
	config := object(payload["model_config"])
	if config["key"] != "k-pro" || config["is_reasoning"] != true || config["max_input_tokens"] != float64(131072) || config["source"] != "system" {
		t.Fatalf("model_config 字段异常: %v", config)
	}
	params := object(payload["parameters"])
	if params["max_tokens"] != float64(100) || params["context_length"] != float64(131072) || params["enable_thinking"] != true || params["temperature"] != 0.5 {
		t.Fatalf("parameters 字段异常: %v", params)
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) != 2 || object(messages[0])["role"] != "system" || object(messages[0])["content"] != "sys" || object(messages[1])["content"] != "hi" {
		t.Fatalf("消息规范化异常: %v", messages)
	}
	tools, _ := payload["tools"].([]any)
	if len(tools) != 1 || object(object(tools[0])["function"])["name"] != "lookup" || payload["tool_choice"] != "auto" {
		t.Fatalf("工具或 tool_choice 异常: %v", payload["tools"])
	}
	if payload["request_set_id"] == "" || payload["request_set_id"] != payload["chat_record_id"] || !strings.Contains(text(payload["session_id"]), "-") {
		t.Fatalf("会话或记录编号异常: %v", payload["session_id"])
	}
	var reasoning, content, finish string
	var usage map[string]any
	for _, frame := range frames {
		if u := object(frame["usage"]); u != nil {
			usage = u
		}
		choices, _ := frame["choices"].([]any)
		for _, choiceAny := range choices {
			choice := object(choiceAny)
			delta := object(choice["delta"])
			if s := text(delta["reasoning_content"]); s != "" {
				reasoning += s
			}
			if s := text(delta["content"]); s != "" {
				content += s
			}
			if s := text(choice["finish_reason"]); s != "" {
				finish = s
			}
		}
	}
	if reasoning != "plan" || content != "hello" || finish != "stop" {
		t.Fatalf("思考标签或正文输出异常: reasoning=%q content=%q finish=%q", reasoning, content, finish)
	}
	if usage == nil || usage["prompt_tokens"] != float64(10) || usage["completion_tokens"] != float64(2) {
		t.Fatalf("usage 未透传: %v", usage)
	}
}

func TestQwenWorkChatStreamError(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"code\":10605,\"message\":\"模型排队中\"}\n\n")
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	model := Model{ID: "M", Native: map[string]any{"key": "k", "source": "system", "format": "openai", "max_input_tokens": int64(131072)}}
	var frames int
	err := adapter.Chat(context.Background(), "qwenwork:cn", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`), "", func(map[string]any) error {
			frames++
			return nil
		})
	var upstreamErr *Error
	if !errors.As(err, &upstreamErr) || upstreamErr.Code != "qwenwork_model_busy" || upstreamErr.Status != 503 {
		t.Fatalf("流内业务错未按排队错误返回: %v", err)
	}
	if frames != 0 {
		t.Fatalf("错误前不应输出帧: %d", frames)
	}
}

func TestQwenWorkChatModelForbidden(t *testing.T) {
	adapter := &QwenWork{}
	model := Model{ID: "M", Native: map[string]any{"key": "k", "permissionKnown": true, "accountEnabled": false}}
	err := adapter.Chat(context.Background(), "qwenwork:cn", Credential{UID: "u1", AccessToken: "t", MachineID: "m1"}, model,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`), "", func(map[string]any) error { return nil })
	var e *Error
	if !errors.As(err, &e) || !e.ModelForbidden || e.Code != "account_model_unavailable" {
		t.Fatalf("未拒绝无权限模型: %v", err)
	}
}

func TestQwenWorkQuota(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Error("额度请求缺少 Bearer")
		}
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			if !strings.Contains(r.URL.RawQuery, "user,plan,quota") {
				t.Error("额度 include 参数缺失")
			}
			fmt.Fprintf(w, `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"total":100,"remaining":80,"used":20},"plan":{"name":"Pro","next_refresh_date":%d}}}`, time.Now().Add(5*time.Hour).UnixMilli())
		case "/api/v1/adapter/user/wallets":
			fmt.Fprint(w, `{"code":0,"data":{"daily_credits":{"total_balance":5},"monthly_credits":{"total_balance":75}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:cn", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Unit != "credits" || snap.Balance == nil || *snap.Balance != 80 || snap.Used == nil || *snap.Used != 20 || snap.Total == nil || *snap.Total != 100 {
		t.Fatalf("额度快照异常: %+v", snap)
	}
	if len(snap.Packages) != 2 || snap.Packages[0].Name != "每日积分" || snap.Packages[1].Name != "每月积分" {
		t.Fatalf("钱包分桶异常: %+v", snap.Packages)
	}
	if snap.ExpiresAt.IsZero() {
		t.Fatal("缺少订阅到期时间")
	}
}

func TestQwenWorkFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantCode   string
		wantRetry  bool
	}{
		{"10605 排队", 200, `{"code":10605,"message":"busy"}`, 503, "qwenwork_model_busy", true},
		{"105 登录失效", 200, `{"code":105}`, 401, "qwenwork_auth_expired", false},
		{"参数拒绝", 200, `{"code":100403}`, 400, "qwenwork_request_rejected", false},
		{"内容过滤", 200, `{"type":"content_filter"}`, 400, "content_filter", false},
		{"余额不足 402", 402, `{}`, 402, "qwenwork_balance_insufficient", true},
		{"余额文案", 200, `{"message":"积分余额不足"}`, 402, "qwenwork_balance_insufficient", true},
		{"配额码", 200, `{"code":110}`, 429, "qwenwork_quota_limited", true},
		{"限流", 429, `{}`, 429, "qwenwork_rate_limited", true},
		{"403 禁止", 403, `{}`, 403, "qwenwork_forbidden", true},
		{"默认 5xx", 500, `{}`, 500, "qwenwork_upstream_error", true},
		{"默认 400", 400, `{}`, 400, "qwenwork_upstream_error", false},
	} {
		var body map[string]any
		if err := json.Unmarshal([]byte(tc.body), &body); err != nil {
			t.Fatal(err)
		}
		got := qwenworkFailure(qwenworkCN, tc.status, body)
		if got.Status != tc.wantStatus || got.Code != tc.wantCode || got.Retry != tc.wantRetry {
			t.Fatalf("%s: got %+v", tc.name, got)
		}
	}
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"code":0}`, false}, {`{"code":200}`, false}, {`{"code":"SUCCESS"}`, false},
		{`{"success":false}`, true}, {`{"error":"x"}`, true}, {`{"isQueued":true}`, true},
		{`{"code":10605}`, true}, {`{"data":{"message":"{\"code\":105}"}}`, true},
	} {
		var body any
		if err := json.Unmarshal([]byte(tc.body), &body); err != nil {
			t.Fatal(err)
		}
		if got := qwenworkHasError(body); got != tc.want {
			t.Fatalf("has_error(%s) = %v，期望 %v", tc.body, got, tc.want)
		}
	}
}

func TestQwenWorkThinkingParser(t *testing.T) {
	var p qwenworkThinkingParser
	var pieces []qwenworkPiece
	pieces = append(pieces, p.push("<thi")...)
	pieces = append(pieces, p.push("nk>abc</think>hi")...)
	pieces = append(pieces, p.finish()...)
	var reasoning, content string
	for _, piece := range pieces {
		if piece.reasoning {
			reasoning += piece.text
		} else {
			content += piece.text
		}
	}
	if reasoning != "abc" || content != "hi" {
		t.Fatalf("思考标签拆解异常: reasoning=%q content=%q", reasoning, content)
	}
}

func TestQwenWorkContextTierUpgrade(t *testing.T) {
	config := map[string]any{"max_input_tokens": int64(131072), "tiers": []any{
		map[string]any{"tokens": int64(131072), "name": "base", "isDefault": true},
		map[string]any{"tokens": int64(1048576), "name": "long", "isDefault": false},
	}}
	payload := map[string]any{
		"parameters":   map[string]any{"context_length": int64(131072)},
		"model_config": map[string]any{"max_input_tokens": int64(131072)},
		"chat_context": map[string]any{"extra": map[string]any{}},
	}
	messages := []any{map[string]any{"role": "user", "content": strings.Repeat("x", 600000)}}
	qwenworkApplyContext(payload, config, messages, []any{})
	if got := object(payload["parameters"])["context_length"]; got != int64(1048576) {
		t.Fatalf("上下文档位未升级: %v", got)
	}
	if got := object(payload["model_config"])["max_input_tokens"]; got != int64(1048576) {
		t.Fatalf("model_config 上下文未同步: %v", got)
	}
	extra := object(object(payload["chat_context"])["extra"])
	override, _ := extra["ideModelConfigOverride"].(map[string]any)
	if override == nil || override["max_input_tokens"] != int64(1048576) {
		t.Fatalf("上下文覆盖字段缺失: %v", extra)
	}
}

func TestQwenWorkManagerExecute(t *testing.T) {
	envelope := func(inner string) string {
		b, _ := json.Marshal(map[string]any{"code": 200, "body": inner})
		return "data: " + string(b) + "\n\n"
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/algo/api/v2/model/list":
			verifyQwenWorkSigned(t, r, "")
			fmt.Fprint(w, `{"code":200,"qwork":[{"key":"k-pro","display_name":"Qwen3.8 Max","enable":true,"max_input_tokens":131072,"is_reasoning":false}]}`)
		case "/algo/api/v2/service/pro/sse/agent_chat_generation":
			raw, _ := io.ReadAll(r.Body)
			verifyQwenWorkSigned(t, r, string(raw))
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"content":"pong"}}]}`))
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	path := filepath.Join(t.TempDir(), "providers.json")
	manager, err := Open(path, backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	id, err := manager.Import(context.Background(), AccountInput{Target: "qwenwork:cn", Credential: Credential{UID: "u1", AccessToken: "tok", MachineID: "m1", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	if id != stableAccountID("qwenwork:cn", "u1") {
		t.Fatalf("账号标识异常: %s", id)
	}
	models, err := manager.Models(context.Background(), id, "qwenwork:cn", true)
	if err != nil || len(models) != 1 || models[0].ID != "Qwen3.8Max" {
		t.Fatalf("目录读取异常: %v %v", models, err)
	}
	var frames []map[string]any
	result, err := manager.Execute(context.Background(), Request{Target: "qwenwork:cn", Model: "Qwen3.8Max", Body: []byte(`{"model":"Qwen3.8Max","messages":[{"role":"user","content":"ping"}]}`)}, func(frame map[string]any) error {
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.AccountID != id || result.Attempts != 1 || !result.Started {
		t.Fatalf("执行结果异常: %+v", result)
	}
	var content string
	for _, frame := range frames {
		choices, _ := frame["choices"].([]any)
		for _, choiceAny := range choices {
			delta := object(object(choiceAny)["delta"])
			content += text(delta["content"])
		}
	}
	if content != "pong" {
		t.Fatalf("输出内容异常: %q", content)
	}
}

func TestNormalizeQwenWorkCredential(t *testing.T) {
	c := normalizeQwenWorkCredential(qwenworkCN, Credential{RefreshToken: "rt|u1|m1", AccessToken: "acc|junk", ExpiresAt: 1797251315000})
	if c.RefreshToken != "rt" || c.UID != "u1" || c.MachineID != "m1" || c.AccessToken != "acc" || c.ExpiresAt != 1797251315 {
		t.Fatalf("凭证归一化异常: %+v", c)
	}
	biz := normalizeQwenWorkCredential(qwenworkCN, Credential{UID: "u1", IsBiz: true, Organization: "org", Team: "team"})
	if biz.UID != qwenworkAccountUID(qwenworkCN, "u1", "org", "team", "") || !strings.Contains(biz.UID, "-biz-") {
		t.Fatalf("企业身份未派生额度池后缀: %+v", biz)
	}
}

// 千问办公总开关（qwenwork.enabled=false）：Execute / Quota / Models / Checkin / 登录全部直接拒绝，不出站。
func TestQwenWorkTargetDisabled(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("关闭千问办公后不应有任何上游请求: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer backend.Close()
	path := filepath.Join(t.TempDir(), "providers.json")
	manager, err := Open(path, backend.Client())
	if err != nil {
		t.Fatal(err)
	}
	manager.adapters["qwenwork"] = &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	id, err := manager.Import(context.Background(), AccountInput{Target: "qwenwork:global", Credential: Credential{UID: "u1", AccessToken: "tok", MachineID: "m1", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	manager.SetTargetDisabled(func(target string) bool { return strings.HasPrefix(target, "qwenwork:") })
	if _, err := manager.Execute(context.Background(), Request{Target: "qwenwork:global", Model: "m", Body: []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)}, func(map[string]any) error { return nil }); !errors.Is(err, ErrQwenWorkDisabled) {
		t.Fatalf("Execute 应被总开关拒绝: %v", err)
	}
	if _, err := manager.Quota(context.Background(), id, true); !errors.Is(err, ErrQwenWorkDisabled) {
		t.Fatalf("Quota 应被总开关拒绝: %v", err)
	}
	if _, err := manager.Models(context.Background(), id, "qwenwork:global", true); !errors.Is(err, ErrQwenWorkDisabled) {
		t.Fatalf("Models 应被总开关拒绝: %v", err)
	}
	if _, err := manager.Checkin(context.Background(), id); !errors.Is(err, ErrQwenWorkDisabled) {
		t.Fatalf("Checkin 应被总开关拒绝: %v", err)
	}
	if _, err := manager.StartLoginWithMode("qwenwork:global", "", "", ""); !errors.Is(err, ErrQwenWorkDisabled) {
		t.Fatalf("登录应被总开关拒绝: %v", err)
	}
	manager.RunCheckin(context.Background(), true)
}
