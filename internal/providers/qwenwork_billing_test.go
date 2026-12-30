// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	qwenworkTestSessionID = "11111111-2222-3333-4444-555555555555"
	qwenworkTestTurnID    = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

func qwenworkNoPollWait(t *testing.T) {
	t.Helper()
	oldWait := qwenworkPollWait
	qwenworkPollWait = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { qwenworkPollWait = oldWait })
}

func TestQwenWorkMaasTurnCredit(t *testing.T) {
	var chatTurnID, billingPath string
	var billingHeaders http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`,
				qwenworkTestSessionID, time.Now().Add(2*time.Hour).UnixMilli())
		case r.Method == "POST" && r.URL.Path == "/v1/chat/completions":
			chatTurnID = r.Header.Get("x-mm-client-request-id")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/user/billings/sessions/"):
			billingPath = r.URL.Path
			billingHeaders = r.Header.Clone()
			fmt.Fprintf(w, `{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"-1.25"}}`, qwenworkTestSessionID, chatTurnID)
		default:
			t.Errorf("意外请求: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	slot := &lateCreditSlot{}
	ctx := context.WithValue(context.Background(), lateCreditKey{}, slot)
	var frames []map[string]any
	err := adapter.Chat(ctx, "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(frame map[string]any) error {
			frames = append(frames, frame)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if chatTurnID == "" {
		t.Fatal("对话请求缺少 x-mm-client-request-id")
	}
	wantPath := "/user/billings/sessions/" + qwenworkTestSessionID + "/turns/" + chatTurnID + "/details"
	if billingPath != wantPath {
		t.Fatalf("按轮账单请求路径=%q, want %q", billingPath, wantPath)
	}
	if billingHeaders.Get("Authorization") != "Bearer tok" || billingHeaders.Get("x-client-source") != "desktop" || billingHeaders.Get("x-mule-language") != "en-US" {
		t.Fatalf("按轮账单请求头异常: %v", billingHeaders)
	}
	credits := -1.0
	for _, frame := range frames {
		if u := object(frame["usage"]); u != nil {
			if v, ok := u["credits"].(float64); ok {
				credits = v
			}
		}
	}
	if credits != 1.25 {
		t.Fatalf("未输出扣费 usage 帧: credits=%v frames=%v", credits, frames)
	}
	if slot.poll != nil {
		t.Fatal("同步已结算不应登记后台轮询")
	}
}

func TestQwenWorkMaasTurnCreditPendingBackfill(t *testing.T) {
	qwenworkNoPollWait(t)
	var billingRequests atomic.Int32
	var chatTurnID string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`,
				qwenworkTestSessionID, time.Now().Add(2*time.Hour).UnixMilli())
		case r.Method == "POST" && r.URL.Path == "/v1/chat/completions":
			chatTurnID = r.Header.Get("x-mm-client-request-id")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/user/billings/sessions/"):
			if billingRequests.Add(1) == 1 {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"code":"not-found","msg":"billing turn not found"}`)
				return
			}
			fmt.Fprintf(w, `{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"-0.5"}}`, qwenworkTestSessionID, chatTurnID)
		default:
			t.Errorf("意外请求: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	slot := &lateCreditSlot{}
	ctx := context.WithValue(context.Background(), lateCreditKey{}, slot)
	var frames []map[string]any
	err := adapter.Chat(ctx, "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(frame map[string]any) error {
			frames = append(frames, frame)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range frames {
		if u := object(frame["usage"]); u != nil && u["credits"] != nil {
			t.Fatalf("未结算时不应同步输出扣费帧: %v", frame)
		}
	}
	if slot.poll == nil {
		t.Fatal("未结算应登记后台轮询")
	}
	credit, ok := slot.poll(context.Background())
	if !ok || credit != 0.5 || billingRequests.Load() != 2 {
		t.Fatalf("后台轮询结算扣费=%v ok=%v requests=%d", credit, ok, billingRequests.Load())
	}
}

func TestQwenWorkTurnCreditOnceStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   qwenworkTurnCreditState
		credit float64
	}{
		{"未结算404", http.StatusNotFound, `{"code":"not-found","msg":"billing turn not found"}`, qwenworkTurnCreditPending, 0},
		{"零金额待结算", http.StatusOK, fmt.Sprintf(`{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"0"}}`, qwenworkTestSessionID, qwenworkTestTurnID), qwenworkTurnCreditPending, 0},
		{"已结算字符串金额", http.StatusOK, fmt.Sprintf(`{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"-0.5"}}`, qwenworkTestSessionID, qwenworkTestTurnID), qwenworkTurnCreditSettled, 0.5},
		{"已结算数字金额", http.StatusOK, fmt.Sprintf(`{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":-0.75}}`, qwenworkTestSessionID, qwenworkTestTurnID), qwenworkTurnCreditSettled, 0.75},
		{"回合编号不一致", http.StatusOK, fmt.Sprintf(`{"code":"ok","data":{"session_id":%q,"turn_id":"other-turn","transaction_amount":"-0.5"}}`, qwenworkTestSessionID), qwenworkTurnCreditUnavailable, 0},
		{"金额格式错误", http.StatusOK, fmt.Sprintf(`{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"abc"}}`, qwenworkTestSessionID, qwenworkTestTurnID), qwenworkTurnCreditUnavailable, 0},
		{"业务码错误", http.StatusOK, `{"code":"error","msg":"x"}`, qwenworkTurnCreditUnavailable, 0},
		{"鉴权失败", http.StatusUnauthorized, `{"code":"unauthorized"}`, qwenworkTurnCreditUnavailable, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer backend.Close()
			adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
			credit, state := adapter.qwenworkTurnCreditOnce(context.Background(), Credential{UID: "u1", AccessToken: "tok"}, qwenworkTestSessionID, qwenworkTestTurnID)
			if state != tc.want || credit != tc.credit || requests.Load() != 1 {
				t.Fatalf("扣费=%v state=%v requests=%d, want %v/%v/1", credit, state, requests.Load(), tc.credit, tc.want)
			}
		})
	}
	adapter := &QwenWork{HTTP: http.DefaultClient, Site: "http://127.0.0.1:1"}
	if credit, state := adapter.qwenworkTurnCreditOnce(context.Background(), Credential{AccessToken: "tok"}, "", qwenworkTestTurnID); state != qwenworkTurnCreditUnavailable || credit != 0 {
		t.Fatalf("缺少会话编号不应请求上游: 扣费=%v state=%v", credit, state)
	}
}

func TestQwenWorkTurnCreditPollBackoff(t *testing.T) {
	var delays []time.Duration
	oldWait := qwenworkPollWait
	qwenworkPollWait = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	t.Cleanup(func() { qwenworkPollWait = oldWait })
	var requests atomic.Int32
	wantPath := "/user/billings/sessions/" + qwenworkTestSessionID + "/turns/" + qwenworkTestTurnID + "/details"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wantPath {
			t.Errorf("按轮账单路径=%q, want %q", r.URL.Path, wantPath)
		}
		if requests.Add(1) <= 2 {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not-found","msg":"billing turn not found"}`)
			return
		}
		fmt.Fprintf(w, `{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"-0.5"}}`, qwenworkTestSessionID, qwenworkTestTurnID)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	credit, ok := adapter.qwenworkTurnCreditPoll(context.Background(), Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, qwenworkTestSessionID, qwenworkTestTurnID)
	if !ok || credit != 0.5 || requests.Load() != 3 {
		t.Fatalf("延迟结算扣费=%v ok=%v requests=%d", credit, ok, requests.Load())
	}
	if len(delays) != 3 || delays[0] != 300*time.Millisecond || delays[1] != 600*time.Millisecond || delays[2] != 1200*time.Millisecond {
		t.Fatalf("轮询退避间隔异常: %v", delays)
	}
}

func TestQwenWorkTurnCreditPollStop(t *testing.T) {
	// 上游一直 404：等待函数报 ctx 结束时停止轮询。
	var waits int
	oldWait := qwenworkPollWait
	qwenworkPollWait = func(_ context.Context, delay time.Duration) error {
		waits++
		if waits > 3 {
			return context.DeadlineExceeded
		}
		return nil
	}
	t.Cleanup(func() { qwenworkPollWait = oldWait })
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"code":"not-found","msg":"billing turn not found"}`)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	if credit, ok := adapter.qwenworkTurnCreditPoll(context.Background(), Credential{AccessToken: "tok"}, qwenworkTestSessionID, qwenworkTestTurnID); ok || credit != 0 {
		t.Fatalf("超时停止应返回未结算: 扣费=%v ok=%v", credit, ok)
	}
	// 确认无法查询（回合编号不一致）时不再重试。
	waits = 0
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":"ok","data":{"session_id":%q,"turn_id":"other","transaction_amount":"-0.5"}}`, qwenworkTestSessionID)
	}))
	defer bad.Close()
	adapter = &QwenWork{HTTP: bad.Client(), Base: bad.URL, Site: bad.URL}
	if credit, ok := adapter.qwenworkTurnCreditPoll(context.Background(), Credential{AccessToken: "tok"}, qwenworkTestSessionID, qwenworkTestTurnID); ok || credit != 0 || waits != 1 {
		t.Fatalf("无法确认应只查询一次: 扣费=%v ok=%v waits=%d", credit, ok, waits)
	}
}

func TestExecuteLateCreditSlot(t *testing.T) {
	m, f := testManager(t, "")
	m.adapters["qwenwork"] = f
	importFake(t, m, "qwenwork:global", "fixture")
	f.chat = func(ctx context.Context, _ string, _ Credential, _ string, emit func(map[string]any) error) error {
		if slot := lateCreditFromContext(ctx); slot != nil {
			slot.poll = func(context.Context) (float64, bool) { return 0.75, true }
		}
		return emit(chunk("model", map[string]any{}, "stop", map[string]any{"prompt_tokens": 2.0, "completion_tokens": 3.0}))
	}
	result, err := m.Execute(context.Background(), Request{Target: "qwenwork:global", Model: "model", KeyID: "key", Body: []byte(plainChat)}, discardFrame)
	if err != nil {
		t.Fatal(err)
	}
	if result.ChargeKnown || result.LateCredit == nil {
		t.Fatalf("未结算应带回后台补记查询: %+v", result)
	}
	if credit, ok := result.LateCredit(context.Background()); !ok || credit != 0.75 {
		t.Fatalf("后台查询积分=%v ok=%v", credit, ok)
	}
	// 适配器不登记（如其他平台或同步已结算）时不带补记查询。
	f.chat = func(_ context.Context, _ string, _ Credential, _ string, emit func(map[string]any) error) error {
		return emit(chunk("model", map[string]any{}, "stop", map[string]any{"prompt_tokens": 2.0, "completion_tokens": 3.0}))
	}
	result, err = m.Execute(context.Background(), Request{Target: "qwenwork:global", Model: "model", KeyID: "key", Body: []byte(plainChat)}, discardFrame)
	if err != nil || result.LateCredit != nil {
		t.Fatalf("无补记时不应带查询: %+v %v", result, err)
	}
}
