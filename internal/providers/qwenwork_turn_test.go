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
	"sync"
	"testing"
	"time"
)

func TestQwenWorkTurnIDDeterministic(t *testing.T) {
	a := qwenworkTurnID("u0:abc")
	if a != qwenworkTurnID("u0:abc") {
		t.Fatal("同一对话轮键应派生同一回合编号")
	}
	if b := qwenworkTurnID("u0:def"); b == a {
		t.Fatal("不同对话轮键应派生不同回合编号")
	}
	if got := qwenworkTurnID(""); got == qwenworkTurnID("") {
		t.Fatal("无轮级键应每次随机")
	}
	if len(a) != 36 || a[14] != '4' || a[19] != '8' {
		t.Fatalf("回合编号形状不对: %q", a)
	}
	if strings.ContainsAny(a, "ghijklmnopqrstuvwxyz") {
		t.Fatalf("回合编号应为十六进制 UUID: %q", a)
	}
	if set := qwenworkTurnRequestSetID(a); len(set) != 36 || set == a {
		t.Fatalf("请求集编号异常: %q", set)
	}
	if set := qwenworkTurnRequestSetID(a); set != qwenworkTurnRequestSetID(a) {
		t.Fatal("请求集编号应稳定")
	}
	if trace := qwenworkTurnTraceID(a); len(trace) != 32 || trace != qwenworkTurnTraceID(a) {
		t.Fatalf("链路编号异常: %q", trace)
	}
}

func TestQwenWorkCreditDelta(t *testing.T) {
	adapter := &QwenWork{}
	if delta, ok := adapter.qwenworkCreditDelta("turn-1", 0.0303); !ok || delta != 0.0303 {
		t.Fatalf("首次应计入全部累计值: delta=%v ok=%v", delta, ok)
	}
	if delta, ok := adapter.qwenworkCreditDelta("turn-1", 0.0303); ok || delta != 0 {
		t.Fatalf("累计值未增长不应重复记账: delta=%v ok=%v", delta, ok)
	}
	if delta, ok := adapter.qwenworkCreditDelta("turn-1", 0.05); !ok || delta != 0.0197 {
		t.Fatalf("同轮后续调用只计增量: delta=%v ok=%v", delta, ok)
	}
	if delta, ok := adapter.qwenworkCreditDelta("turn-1", 0.04); ok || delta != 0 {
		t.Fatalf("累计值回落不计费: delta=%v ok=%v", delta, ok)
	}
	if delta, ok := adapter.qwenworkCreditDelta("turn-2", 0.02); !ok || delta != 0.02 {
		t.Fatalf("不同回合独立累计: delta=%v ok=%v", delta, ok)
	}
	if _, ok := adapter.qwenworkCreditDelta("", 0.5); ok {
		t.Fatal("空回合编号不记账")
	}
	if _, ok := adapter.qwenworkCreditDelta("turn-3", -1); ok {
		t.Fatal("负累计值不记账")
	}
}

func TestQwenWorkMaasTurnIDSharedAcrossCalls(t *testing.T) {
	backend, turnIDs, requestSets, traceIDs := newQwenWorkMaasTurnServer(t)
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	ctx := context.WithValue(context.Background(), turnKeyCtxKey{}, "d-abc\x00u1:hello")
	for i := 0; i < 2; i++ {
		if err := adapter.Chat(ctx, "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
			[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(map[string]any) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if len(*turnIDs) != 2 || (*turnIDs)[0] == "" || (*turnIDs)[0] != (*turnIDs)[1] {
		t.Fatalf("同轮两次调用应共用回合编号: %v", *turnIDs)
	}
	if len(*requestSets) != 2 || (*requestSets)[0] == "" || (*requestSets)[0] != (*requestSets)[1] || (*requestSets)[0] == (*turnIDs)[0] {
		t.Fatalf("同轮请求集编号应稳定且不同于回合编号: %v", *requestSets)
	}
	if len(*traceIDs) != 2 || len((*traceIDs)[0]) != 32 || (*traceIDs)[0] != (*traceIDs)[1] {
		t.Fatalf("同轮链路编号应稳定: %v", *traceIDs)
	}
	// 不同轮次换编号。
	if err := adapter.Chat(context.WithValue(context.Background(), turnKeyCtxKey{}, "d-abc\x00u2:next"), "qwenwork:global",
		Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(map[string]any) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if (*turnIDs)[2] == (*turnIDs)[0] {
		t.Fatalf("新用户提问应换回合编号: %v", *turnIDs)
	}
}

func TestQwenWorkMaasNoTurnKeyRandomPerCall(t *testing.T) {
	backend, turnIDs, requestSets, _ := newQwenWorkMaasTurnServer(t)
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	for i := 0; i < 2; i++ {
		if err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
			[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(map[string]any) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if (*turnIDs)[0] == (*turnIDs)[1] {
		t.Fatal("无轮级键时应每次随机回合编号（旧行为）")
	}
	if (*requestSets)[0] != "" || (*requestSets)[1] != "" {
		t.Fatalf("无轮级键不应发送 x-mm-request-set: %v", *requestSets)
	}
}

func TestQwenWorkTurnCreditDeltaAcrossSameTurn(t *testing.T) {
	qwenworkNoPollWait(t)
	// 同一回合的两次调用各拿到累计值：先 0.03 再 0.05，累计只应记账 0.05（0.03 + 0.02）。
	backend := newQwenWorkSharedTurnServer(t, []float64{0.03, 0.05})
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "glm-5.3", Native: map[string]any{"key": "glm-5.3", "channel": "maas", "format": "openai/chat-completions"}}
	ctx := context.WithValue(context.Background(), turnKeyCtxKey{}, "u1:same-turn")
	total := 0.0
	for i := 0; i < 2; i++ {
		if err := adapter.Chat(ctx, "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
			[]byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`), "conv-1", func(frame map[string]any) error {
				if u := object(frame["usage"]); u != nil {
					if v, ok := u["credits"].(float64); ok {
						total += v
					}
				}
				return nil
			}); err != nil {
			t.Fatal(err)
		}
	}
	if total < 0.0499 || total > 0.0501 {
		t.Fatalf("同轮多次调用累计积分应为 0.05（不重复累计）, got %v", total)
	}
}

func TestQwenWorkCosyPayloadSharedTurnIDs(t *testing.T) {
	adapter := &QwenWork{}
	model := Model{ID: "Pro", Native: map[string]any{"key": "qwork-advanced", "source": "system", "format": "openai", "max_input_tokens": int64(1000000)}}
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	first, _, err := adapter.qwenworkTestPayload("qwenwork:global", body, model, cred, "sess-uuid", "u1:same")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := adapter.qwenworkTestPayload("qwenwork:global", body, model, cred, "sess-uuid", "u1:same")
	if err != nil {
		t.Fatal(err)
	}
	if first["request_id"] == second["request_id"] {
		t.Fatal("同一轮不同调用 request_id 应每次新生成")
	}
	if first["request_set_id"] == first["request_id"] || first["request_set_id"] != second["request_set_id"] || first["chat_record_id"] != first["request_set_id"] {
		t.Fatalf("同一轮 request_set_id 应共享且不等于 request_id: %v / %v", first["request_set_id"], second["request_set_id"])
	}
	if first["request_set_id"] == "" || first["request_set_id"] == first["request_id"] {
		t.Fatalf("request_set_id 异常: %v", first["request_set_id"])
	}
	business, _ := first["business"].(map[string]any)
	if business["id"] != first["request_set_id"] {
		t.Fatalf("business.id 应与轮级请求集同源: %v", business["id"])
	}
	// 无轮级键：保持旧形态 request_set_id == request_id。
	plain, _, err := adapter.qwenworkTestPayload("qwenwork:global", body, model, cred, "sess-uuid", "")
	if err != nil {
		t.Fatal(err)
	}
	if plain["request_set_id"] != plain["request_id"] {
		t.Fatalf("无轮级键应保持 request_set_id == request_id: %v", plain["request_set_id"])
	}
}

// qwenworkTestPayload 测试用：构造国际 qwenwork 信封（复用生产构建函数）。
func (q *QwenWork) qwenworkTestPayload(target string, body map[string]any, model Model, c Credential, session, turnKey string) (map[string]any, bool, error) {
	return qwenworkBuildPayload(qwenworkEditionFor(target), body, model, c, session, turnKey)
}

// newQwenWorkMaasTurnServer 假上游：签发会话 + MaaS SSE 对话，记录每次对话的回合归属头。
func newQwenWorkMaasTurnServer(t *testing.T) (*httptest.Server, *[]string, *[]string, *[]string) {
	t.Helper()
	var turnIDs, requestSets, traceIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`,
				qwenworkTestSessionID, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			turnIDs = append(turnIDs, r.Header.Get("x-mm-client-request-id"))
			requestSets = append(requestSets, r.Header.Get("x-mm-request-set"))
			traceIDs = append(traceIDs, r.Header.Get("x-mm-client-trace-id"))
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &turnIDs, &requestSets, &traceIDs
}

// newQwenWorkSharedTurnServer 假上游：每次对话返回给定的按轮累计积分（顺序出队）。
func newQwenWorkSharedTurnServer(t *testing.T, totals []float64) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	index := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`,
				qwenworkTestSessionID, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		case "/user/billings/sessions/" + qwenworkTestSessionID + "/turns/" + qwenworkTurnID("u1:same-turn") + "/details":
			mu.Lock()
			total := totals[len(totals)-1]
			if index < len(totals) {
				total = totals[index]
			}
			index++
			mu.Unlock()
			fmt.Fprintf(w, `{"code":"ok","data":{"session_id":%q,"turn_id":%q,"transaction_amount":"-%g"}}`, qwenworkTestSessionID, qwenworkTurnID("u1:same-turn"), total)
		default:
			http.NotFound(w, r)
		}
	}))
}
