// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQwenWorkCoerceEffort(t *testing.T) {
	cases := []struct {
		name      string
		requested string
		declared  []string
		fallback  string
		want      string
	}{
		{"只声明 high：缺省补 high", "", []string{"high"}, "high", "high"},
		{"只声明 high：max 收敛到 high", "max", []string{"high"}, "high", "high"},
		{"只声明 high：xhigh 收敛到 high", "xhigh", []string{"high"}, "high", "high"},
		{"只声明 high：low 收敛到 high", "low", []string{"high"}, "high", "high"},
		{"只声明 high：none 不允许关闭思考", "none", []string{"high"}, "high", "high"},
		{"policy low/high：缺省用 low", "", []string{"low", "high"}, "low", "low"},
		{"policy low/high：max 收敛到 high", "max", []string{"low", "high"}, "low", "high"},
		{"policy low/high：medium 等距取更高的一档", "medium", []string{"low", "high"}, "low", "high"},
		{"policy low/high：none 收敛到默认 low", "none", []string{"low", "high"}, "low", "low"},
		{"只声明 medium：max 收敛到 medium", "max", []string{"medium"}, "medium", "medium"},
		{"只声明 medium：none 收敛到 medium", "none", []string{"medium"}, "medium", "medium"},
		{"未声明档位：缺省 high", "", nil, "high", "high"},
		{"未声明档位：max 取最接近的 xhigh", "max", nil, "high", "xhigh"},
		{"未声明档位：minimal 取 low", "minimal", nil, "high", "low"},
		{"未声明档位：none 允许关闭", "none", nil, "high", "none"},
		{"显式声明 none：none 保留", "none", []string{"none", "low", "high"}, "low", "none"},
		{"回退档位不在允许集合：取最高的一档", "", []string{"low", "xhigh"}, "medium", "xhigh"},
	}
	for _, c := range cases {
		if got := qwenworkCoerceEffort(c.requested, c.declared, c.fallback); got != c.want {
			t.Errorf("%s: Coerce(%q, %v, %q) = %q, want %q", c.name, c.requested, c.declared, c.fallback, got, c.want)
		}
	}
}

func TestQwenWorkRequestedEffort(t *testing.T) {
	cases := []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"reasoning_effort": "max"}, "max"},
		{map[string]any{"reasoning_effort": " HIGH "}, "high"},
		{map[string]any{"reasoning": map[string]any{"effort": "low"}}, "low"},
		{map[string]any{"reasoning": false}, "none"},
		{map[string]any{"thinking": map[string]any{"type": "disabled"}}, "none"},
		{map[string]any{"thinking": map[string]any{"type": "enabled", "effort": "medium"}}, "medium"},
		{map[string]any{"output_config": map[string]any{"effort": "xhigh"}}, "xhigh"},
		{map[string]any{"enable_thinking": false}, "none"},
		{map[string]any{"reasoning_effort": "banana"}, ""},
		{map[string]any{}, ""},
	}
	for i, c := range cases {
		if got := qwenworkRequestedEffort(c.body); got != c.want {
			t.Errorf("case %d: RequestedEffort(%v) = %q, want %q", i, c.body, got, c.want)
		}
	}
}

// kimi-k3.1-pro 形态：目录只声明 high（thinking_config.effort=high）。
func kimiShapeConfig() map[string]any {
	return map[string]any{
		"key": "kimi-k3.1-pro", "channel": "maas", "format": "openai/chat-completions",
		"reasoning": true, "is_reasoning": true, "max_input_tokens": int64(1000000),
		"efforts": []any{"high"}, "default_effort": "high",
	}
}

func TestQwenWorkMaasShapeOpenAI(t *testing.T) {
	t.Run("max 收敛到 high，缺省补 high，max_tokens 夹到上限", func(t *testing.T) {
		body := map[string]any{
			"model": "kimi-k3.1-pro", "stream": true, "reasoning_effort": "max", "max_tokens": 200000,
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		}
		effort, reasoning, err := qwenworkMaasShape(body, kimiShapeConfig())
		if err != nil || !reasoning || effort != "high" {
			t.Fatalf("effort=%q reasoning=%v err=%v", effort, reasoning, err)
		}
		if body["reasoning_effort"] != "high" {
			t.Fatalf("reasoning_effort 应收敛为 high: %v", body["reasoning_effort"])
		}
		if body["max_tokens"] != int64(qwenworkMaxOutput) {
			t.Fatalf("max_tokens 应夹到 %d: %v", qwenworkMaxOutput, body["max_tokens"])
		}
	})
	t.Run("没传思考档位补模型默认 high", func(t *testing.T) {
		body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}
		effort, _, err := qwenworkMaasShape(body, kimiShapeConfig())
		if err != nil || effort != "high" || body["reasoning_effort"] != "high" {
			t.Fatalf("缺省档位应为 high: effort=%q body=%v err=%v", effort, body, err)
		}
	})
	t.Run("冲突字段被剥离，非正 max_tokens 删除", func(t *testing.T) {
		body := map[string]any{
			"reasoning_effort": "low", "reasoning": map[string]any{"effort": "low"}, "thinking": map[string]any{"type": "enabled"},
			"output_config": map[string]any{"effort": "low"}, "enable_thinking": true, "max_tokens": 0,
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		}
		effort, _, err := qwenworkMaasShape(body, kimiShapeConfig())
		if err != nil || effort != "high" {
			t.Fatalf("effort=%q err=%v", effort, err)
		}
		for _, field := range []string{"reasoning", "thinking", "output_config", "enable_thinking", "max_tokens"} {
			if _, exists := body[field]; exists {
				t.Fatalf("字段 %s 应被剥离: %v", field, body)
			}
		}
		if body["reasoning_effort"] != "high" {
			t.Fatalf("reasoning_effort=%v", body["reasoning_effort"])
		}
	})
	t.Run("非思考模型剥离档位字段", func(t *testing.T) {
		cfg := map[string]any{"reasoning": false, "max_input_tokens": int64(1000000)}
		body := map[string]any{"reasoning_effort": "high", "max_tokens": 10, "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
		effort, reasoning, err := qwenworkMaasShape(body, cfg)
		if err != nil || reasoning || effort != "" {
			t.Fatalf("effort=%q reasoning=%v err=%v", effort, reasoning, err)
		}
		if _, exists := body["reasoning_effort"]; exists {
			t.Fatalf("非思考模型不应带 reasoning_effort: %v", body)
		}
		if body["max_tokens"] != 10 {
			t.Fatalf("未超上限的 max_tokens 不应改动: %v", body["max_tokens"])
		}
	})
	t.Run("目录声明最大输出时夹到声明值", func(t *testing.T) {
		cfg := kimiShapeConfig()
		cfg["maxOutputTokens"] = int64(8192)
		body := map[string]any{"max_completion_tokens": 200000, "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
		if _, _, err := qwenworkMaasShape(body, cfg); err != nil {
			t.Fatal(err)
		}
		if body["max_completion_tokens"] != int64(8192) {
			t.Fatalf("max_completion_tokens=%v", body["max_completion_tokens"])
		}
	})
	t.Run("输入超上下文窗口时从最早的轮次裁剪，保留 system 与最后一轮", func(t *testing.T) {
		cfg := kimiShapeConfig()
		cfg["max_input_tokens"] = int64(2000)
		long := strings.Repeat("a", 4000) // 约 1000 token
		msgs := []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": long},
			map[string]any{"role": "assistant", "content": "ok"},
			map[string]any{"role": "user", "content": long},
			map[string]any{"role": "assistant", "content": "ok2"},
			map[string]any{"role": "user", "content": "last question"},
		}
		body := map[string]any{"messages": msgs}
		if _, _, err := qwenworkMaasShape(body, cfg); err != nil {
			t.Fatal(err)
		}
		got, _ := body["messages"].([]any)
		if len(got) >= len(msgs) || len(got) < 2 {
			t.Fatalf("应裁剪掉最早的轮次: %d", len(got))
		}
		if object(got[0])["role"] != "system" || text(object(got[len(got)-1])["content"]) != "last question" {
			t.Fatalf("system 与最后一轮应保留: %v", got)
		}
	})
	t.Run("单条消息本身超长返回 400", func(t *testing.T) {
		cfg := kimiShapeConfig()
		cfg["max_input_tokens"] = int64(100)
		body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("a", 4000)}}}
		_, _, err := qwenworkMaasShape(body, cfg)
		var upstreamErr *Error
		if !errors.As(err, &upstreamErr) || upstreamErr.Status != 400 || upstreamErr.Code != "context_length_exceeded" {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestQwenWorkTrimMessagesKeepsToolPairs(t *testing.T) {
	long := strings.Repeat("a", 4000)
	msgs := []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "user", "content": long},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "f", "arguments": "{}"}}}},
		map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "result"},
		map[string]any{"role": "assistant", "content": "done"},
		map[string]any{"role": "user", "content": "last"},
	}
	trimmed, dropped := qwenworkTrimMessages(msgs, nil, 600)
	if dropped == 0 || len(trimmed) >= len(msgs) {
		t.Fatalf("应裁剪掉最早轮次: dropped=%d len=%d", dropped, len(trimmed))
	}
	// 工具调用与工具结果必须同进同退。
	calls, results := 0, 0
	for _, m := range trimmed {
		row := object(m)
		if _, ok := row["tool_calls"]; ok {
			calls++
		}
		if text(row["role"]) == "tool" {
			results++
		}
	}
	if calls != results {
		t.Fatalf("工具调用与结果不成对: calls=%d results=%d %v", calls, results, trimmed)
	}
}

func TestQwenWorkMaasChatShape(t *testing.T) {
	var chatBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":"conv-1","expires_at_ms":%d,"ttl_ms":7200000}}`, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			_ = json.NewDecoder(r.Body).Decode(&chatBody)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"kimi-k3.1-pro","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`+"\n\n")
			fmt.Fprint(w, "data: "+`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"kimi-k3.1-pro","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	model := Model{ID: "kimi-k3.1-pro", Native: kimiShapeConfig()}
	err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"kimi-k3.1-pro","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"max","max_tokens":200000}`), "conv-1", func(map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if chatBody["reasoning_effort"] != "high" {
		t.Fatalf("上游收到的 reasoning_effort 应为 high: %v", chatBody["reasoning_effort"])
	}
	if chatBody["max_tokens"] != float64(qwenworkMaxOutput) {
		t.Fatalf("上游收到的 max_tokens 应夹到 %d: %v", qwenworkMaxOutput, chatBody["max_tokens"])
	}
}

func TestQwenWorkMaasChatAnthropicShape(t *testing.T) {
	var msgBody map[string]any
	claudeEvent := func(event string, data string) string { return "event: " + event + "\ndata: " + data + "\n\n" }
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":"conv-2","expires_at_ms":%d,"ttl_ms":7200000}}`, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/messages":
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
	cfg := map[string]any{
		"key": "qwen4-max", "channel": "maas", "format": "anthropic/messages",
		"reasoning": true, "is_reasoning": true, "max_input_tokens": int64(1000000),
		"efforts": []any{"high"}, "default_effort": "high",
	}
	model := Model{ID: "qwen4-max", Native: cfg}
	err := adapter.Chat(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, model,
		[]byte(`{"model":"qwen4-max","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"max","max_tokens":64}`), "conv-2", func(map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	thinking := object(msgBody["thinking"])
	if thinking["type"] != "adaptive" {
		t.Fatalf("anthropic 思考形状应为 adaptive: %v", msgBody["thinking"])
	}
	if object(msgBody["output_config"])["effort"] != "high" {
		t.Fatalf("output_config.effort 应为 high: %v", msgBody["output_config"])
	}
	if msgBody["max_tokens"] != float64(64) {
		t.Fatalf("max_tokens 不应被改写: %v", msgBody["max_tokens"])
	}
}

func TestQwenWorkBuildPayloadShape(t *testing.T) {
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}
	// 只声明 high 的 qwork 模型：没传档位也补 high；max 收敛到 high。
	model := Model{ID: "M", Native: map[string]any{
		"key": "k", "source": "system", "format": "openai", "max_input_tokens": int64(131072),
		"reasoning": true, "is_reasoning": true, "efforts": []any{"high"}, "default_effort": "high",
	}}
	for _, body := range []string{
		`{"messages":[{"role":"user","content":"hi"}]}`,
		`{"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"max"}`,
	} {
		decoded, err := qwenworkDecodeBody([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		payload, think, err := qwenworkBuildPayload(qwenworkEditionFor("qwenwork:global"), decoded, model, cred, "", "")
		if err != nil {
			t.Fatal(err)
		}
		params := object(payload["parameters"])
		if !think || params["enable_thinking"] != true || params["reasoning_effort"] != "high" {
			t.Fatalf("body=%s: parameters=%v think=%v", body, params, think)
		}
	}
	// 非思考模型：不下发思考字段。
	plain := Model{ID: "P", Native: map[string]any{"key": "k", "source": "system", "format": "openai", "max_input_tokens": int64(131072)}}
	decoded, _ := qwenworkDecodeBody([]byte(`{"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`))
	payload, think, err := qwenworkBuildPayload(qwenworkEditionFor("qwenwork:global"), decoded, plain, cred, "", "")
	if err != nil {
		t.Fatal(err)
	}
	params := object(payload["parameters"])
	if think || params["enable_thinking"] != nil || params["reasoning_effort"] != nil {
		t.Fatalf("非思考模型不应下发思考字段: %v think=%v", params, think)
	}
}

func TestQwenWorkBuildPayloadKeepsImages(t *testing.T) {
	cred := Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}
	model := Model{ID: "M", Native: map[string]any{"key": "k", "source": "system", "format": "openai", "max_input_tokens": int64(131072)}}
	decoded, err := qwenworkDecodeBody([]byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"看看"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	payload, _, err := qwenworkBuildPayload(qwenworkEditionFor("qwenwork:cn"), decoded, model, cred, "", "")
	if err != nil {
		t.Fatal(err)
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("消息数异常: %v", payload["messages"])
	}
	parts, _ := object(messages[0])["content"].([]any)
	if len(parts) != 2 || text(object(parts[0])["type"]) != "text" || text(object(parts[1])["type"]) != "image_url" {
		t.Fatalf("COSY 载荷未保留图片段: %v", parts)
	}
	bad, err := qwenworkDecodeBody([]byte(`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"ftp://example.com/a.png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := qwenworkBuildPayload(qwenworkEditionFor("qwenwork:cn"), bad, model, cred, "", ""); err == nil {
		t.Fatal("非法图片地址应被拒绝")
	}
	// COSY 通道的工具结果只接受文本：带图片的工具结果必须 400，不能静默丢掉图片后发送。
	toolImage, err := qwenworkDecodeBody([]byte(`{"messages":[{"role":"user","content":"run"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"shot","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":[{"type":"text","text":"done"},{"type":"image_url","image_url":{"url":"https://example.com/tool.png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := qwenworkBuildPayload(qwenworkEditionFor("qwenwork:cn"), toolImage, model, cred, "", ""); err == nil || !strings.Contains(err.Error(), "工具结果仅支持文本内容") {
		t.Fatalf("COSY 工具结果图片应被拒绝: %v", err)
	}
}
