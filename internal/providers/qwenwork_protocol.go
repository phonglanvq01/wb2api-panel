// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yreidev/workbuddy2api-panel/internal/providers/cosy"
)

// 千问办公请求/响应协议：消息与工具规范化、思考档位、会话与记录编号、多档上下文、
// SSE 双层信封解码与 Chat 增量输出（移植自官方客户端行为，逐条对齐）。

func truthy(v any) bool {
	switch n := v.(type) {
	case nil:
		return false
	case bool:
		return n
	case json.Number:
		f, err := n.Float64()
		return err == nil && f != 0
	case float64:
		return n != 0
	case string:
		return n != ""
	default:
		return true
	}
}

func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprintf("%v", v)
	}
	return strings.TrimRight(buf.String(), "\n")
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func base64URLDecode(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

func qwenworkDecodeBody(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil || body == nil {
		return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公请求体必须是 JSON 对象"}
	}
	return body, nil
}

// qwenworkTextContent 提取消息正文：字符串原样，段数组拼接字符串/ text / content 字段。
func qwenworkTextContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, part := range v {
			switch p := part.(type) {
			case string:
				b.WriteString(p)
			case map[string]any:
				if s, ok := p["text"].(string); ok {
					b.WriteString(s)
				} else if s, ok := p["content"].(string); ok {
					b.WriteString(s)
				}
			}
		}
		return b.String()
	}
	return ""
}

// qwenworkImageURL 取 OpenAI 形态 image_url 段的地址：image_url 可以是字符串或 {url: ...} 对象。
func qwenworkImageURL(part map[string]any) string {
	if s, ok := part["image_url"].(string); ok {
		return s
	}
	if nested := object(part["image_url"]); nested != nil {
		if s, ok := nested["url"].(string); ok {
			return s
		}
	}
	return ""
}

// qwenworkValidImageURL 判断图片地址是否为支持的 data URL 或 HTTP(S) 地址。
func qwenworkValidImageURL(url string) bool {
	return url != "" && !qwenworkIsControl(url) &&
		(strings.HasPrefix(url, "data:image/") || strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://"))
}

func qwenworkReasoningText(row map[string]any) string {
	for _, key := range []string{"reasoning_content", "reasoning"} {
		if s, ok := row[key].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	if details, ok := row["reasoning_details"].([]any); ok {
		var b strings.Builder
		for _, item := range details {
			m := object(item)
			if s, ok := m["text"].(string); ok {
				b.WriteString(s)
			} else if s, ok := m["summary"].(string); ok {
				b.WriteString(s)
			}
		}
		return b.String()
	}
	return ""
}

// qwenworkNormalizeMessages 移植官方规范化：失败/中止的助手轮次连同对应工具结果一起移除，
// system/developer 合并前置，图片保留 image_url，工具调用参数保持字符串语义。
func qwenworkNormalizeMessages(ed qwenworkEdition, body map[string]any) ([]any, error) {
	raw, ok := body["messages"].([]any)
	if !ok || len(raw) == 0 {
		return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 请求缺少有效消息数组"}
	}
	messages := []any{}
	systems := []any{}
	var dropped []string
	for _, rowAny := range raw {
		row := object(rowAny)
		if row == nil {
			return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 消息角色无效"}
		}
		role, ok := row["role"].(string)
		if !ok {
			return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 消息角色无效"}
		}
		if role == "assistant" && (truthy(row["__failed"]) || truthy(row["__aborted"])) {
			if calls, ok := row["tool_calls"].([]any); ok {
				for _, callAny := range calls {
					if id, ok := object(callAny)["id"].(string); ok {
						dropped = append(dropped, id)
					}
				}
			}
			continue
		}
		if role == "tool" {
			if id, ok := row["tool_call_id"].(string); ok && slices.Contains(dropped, id) {
				continue
			}
		}
		switch role {
		case "system", "developer":
			if content := qwenworkTextContent(row["content"]); content != "" {
				systems = append(systems, map[string]any{"role": "system", "content": content})
			}
		case "user":
			var images []any
			if parts, ok := row["content"].([]any); ok {
				for _, partAny := range parts {
					part := object(partAny)
					if part != nil && part["type"] == "image_url" {
						images = append(images, part)
					}
				}
			}
			if len(images) == 0 {
				messages = append(messages, map[string]any{"role": "user", "content": qwenworkTextContent(row["content"])})
				continue
			}
			parts := []any{}
			if content := qwenworkTextContent(row["content"]); content != "" {
				parts = append(parts, map[string]any{"type": "text", "text": content})
			}
			for _, imageAny := range images {
				image := object(imageAny)
				if !qwenworkValidImageURL(qwenworkImageURL(image)) {
					return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 只接受图片 data URL 或 HTTP 图片地址"}
				}
				parts = append(parts, map[string]any{"type": "image_url", "image_url": image["image_url"]})
			}
			messages = append(messages, map[string]any{"role": "user", "content": parts})
		case "assistant":
			content := qwenworkTextContent(row["content"])
			calls := []any{}
			if rawCalls, ok := row["tool_calls"].([]any); ok {
				for _, callAny := range rawCalls {
					call := object(callAny)
					if call == nil {
						return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 工具调用缺少标识"}
					}
					id, _ := call["id"].(string)
					if id == "" {
						return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 工具调用缺少标识"}
					}
					fn := object(call["function"])
					name, _ := fn["name"].(string)
					if name == "" {
						return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 工具调用缺少名称"}
					}
					arguments := "{}"
					if value, exists := fn["arguments"]; exists {
						if s, ok := value.(string); ok {
							arguments = s
						} else {
							arguments = compactJSON(value)
						}
					}
					calls = append(calls, map[string]any{"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": arguments}})
				}
			}
			if content == "" && len(calls) > 0 {
				content = " "
			}
			message := map[string]any{"role": "assistant", "content": content}
			if ed.Intl {
				for _, key := range []string{"reasoning_content", "reasoning", "thinking"} {
					if value, exists := row[key]; exists && value != nil {
						switch value.(type) {
						case string, []any:
						default:
							return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公思考历史必须为文本或内容块"}
						}
						message[key] = value
					}
				}
			} else if reasoning := qwenworkReasoningText(row); reasoning != "" {
				message["reasoning_content"] = reasoning
			}
			if len(calls) > 0 {
				message["tool_calls"] = calls
			}
			messages = append(messages, message)
		case "tool":
			id, _ := row["tool_call_id"].(string)
			if ed.Intl {
				if id == "" {
					return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公工具结果缺少对应调用标识"}
				}
			} else if id == "" || len(id) > 512 || qwenworkIsControl(id) {
				return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公工具结果缺少有效调用标识"}
			}
			if parts, ok := row["content"].([]any); ok {
				for _, partAny := range parts {
					part := object(partAny)
					if part != nil && text(part["type"]) != "text" {
						return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 工具结果仅支持文本内容，不支持图片或其他多模态内容"}
					}
				}
			}
			messages = append(messages, map[string]any{"role": "tool", "tool_call_id": id, "content": qwenworkTextContent(row["content"])})
		default:
			return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 不支持当前消息角色，未静默丢弃消息"}
		}
	}
	return append(systems, messages...), nil
}

// qwenworkTools 只接受函数工具定义；tool_choice=none 时不下发工具。
func qwenworkTools(ed qwenworkEdition, body map[string]any) ([]any, error) {
	if !ed.Intl {
		if tc, ok := body["tool_choice"].(string); ok && tc == "none" {
			return []any{}, nil
		}
	}
	value, exists := body["tools"]
	if !exists || value == nil {
		return []any{}, nil
	}
	tools, ok := value.([]any)
	if !ok {
		return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 tools 必须是数组"}
	}
	output := []any{}
	for _, toolAny := range tools {
		if ed.Intl {
			if kind, exists := object(toolAny)["type"]; exists && kind != "function" {
				return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公仅接受函数工具，不会静默删除其它工具"}
			}
		}
		fn := object(object(toolAny)["function"])
		name, _ := fn["name"].(string)
		if fn == nil || name == "" {
			return nil, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 只支持有效的函数工具定义"}
		}
		mapped := map[string]any{"name": name}
		for _, key := range []string{"description", "parameters", "strict"} {
			if v, ok := fn[key]; ok {
				mapped[key] = v
			}
		}
		output = append(output, map[string]any{"type": "function", "function": mapped})
	}
	return output, nil
}

type qwenworkThinking struct {
	enabled *bool
	effort  string
}

// qwenworkResolveThinking 按模型目录声明的思考档位解析思考开关与档位：请求没传档位时补模型默认档位，
// 不支持的档位（如 max）收敛到最接近的允许档位（如只声明 high 的模型 → high），模型声明了档位时不允许关闭思考。
func qwenworkResolveThinking(body map[string]any, config map[string]any) qwenworkThinking {
	if !truthy(config["reasoning"]) {
		return qwenworkThinking{}
	}
	declared := qwenworkDeclaredEfforts(config)
	requested := qwenworkRequestedEffort(body)
	if requested == "none" && (len(declared) == 0 || slices.Contains(declared, "none")) {
		return qwenworkThinking{}
	}
	enabled := true
	return qwenworkThinking{enabled: &enabled, effort: qwenworkCoerceEffort(requested, declared, qwenworkDefaultEffort(config))}
}

func qwenworkSessionID(ed qwenworkEdition, c Credential, key, seed string) string {
	h := sha256.New()
	h.Write([]byte("qoder-session"))
	h.Write([]byte{0})
	h.Write([]byte(ed.Provider))
	h.Write([]byte{0})
	if ed.Intl {
		h.Write([]byte(qwenworkRawUser(c.UID)))
		h.Write([]byte{0})
		h.Write([]byte(key))
		base := hex.EncodeToString(h.Sum(nil))
		suffix := uuid.NewString()
		if seed != "" {
			suffix = seed
		}
		return base[:16] + "-" + suffix
	}
	h.Write([]byte(qwenworkBinding(ed, c)))
	h.Write([]byte{0})
	h.Write([]byte(key))
	base := hex.EncodeToString(h.Sum(nil))
	suffix := uuid.NewString()
	if seed != "" {
		suffix = sha256Hex(seed)
	}
	return base[:16] + "-" + suffix
}

func qwenworkRecordID(ed qwenworkEdition, key string, messages, tools []any, limit int64) string {
	h := sha256.New()
	h.Write([]byte("qoder-record"))
	h.Write([]byte{0})
	h.Write([]byte(key))
	if ed.Intl {
		for _, message := range messages {
			row := object(message)
			if row == nil {
				continue
			}
			if role, ok := row["role"].(string); ok {
				h.Write([]byte{0})
				h.Write([]byte(role))
			}
			if content, exists := row["content"]; exists && content != nil {
				h.Write([]byte{0})
				if s, ok := content.(string); ok {
					h.Write([]byte(s))
				} else {
					h.Write([]byte(compactJSON(content)))
				}
			}
			for _, field := range []string{"tool_calls", "tool_call_id", "reasoning_content", "reasoning", "thinking"} {
				if value, exists := row[field]; exists && value != nil {
					h.Write([]byte{0})
					h.Write([]byte(field))
					h.Write([]byte{0})
					h.Write([]byte(compactJSON(value)))
				}
			}
		}
	} else {
		for _, message := range messages {
			h.Write([]byte{0})
			h.Write([]byte(compactJSON(message)))
		}
	}
	if len(tools) > 0 {
		h.Write([]byte{0})
		h.Write([]byte(compactJSON(tools)))
	}
	h.Write([]byte{0})
	_, _ = fmt.Fprintf(h, "mt=%d", limit)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// qwenworkBuildPayload 构造 qoder_work/processing 信封；国内与国际的字段校验与编号规则按各自客户端实现。
func qwenworkBuildPayload(ed qwenworkEdition, body map[string]any, model Model, c Credential, session, turnKey string) (map[string]any, bool, error) {
	intl := ed.Intl
	config := object(model.Native)
	key := text(config["key"])
	if key == "" {
		return nil, false, &Error{Status: 400, Code: "model_not_found", Message: "千问办公模型缺少上游标识"}
	}
	messages, err := qwenworkNormalizeMessages(ed, body)
	if err != nil {
		return nil, false, err
	}
	tools, err := qwenworkTools(ed, body)
	if err != nil {
		return nil, false, err
	}
	thinking := qwenworkResolveThinking(body, config)
	if !intl {
		for _, field := range []string{"max_tokens", "max_completion_tokens"} {
			if v, ok := body[field]; ok && v != nil {
				if n, ok := qwenworkInt(v); !ok || n <= 0 {
					return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 " + field + " 必须为正整数"}
				}
			}
		}
		if v, ok := body["n"]; ok && v != nil {
			if n, ok := qwenworkInt(v); !ok || n != 1 {
				return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公每次请求只返回一条回答"}
			}
		}
		if v, ok := body["parallel_tool_calls"]; ok && v != nil {
			if _, ok := v.(bool); !ok {
				return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 parallel_tool_calls 必须为布尔值"}
			}
		}
	}
	limit := int64(qwenworkMaxOutput)
	if intl {
		if n, ok := qwenworkInt(body["max_tokens"]); ok && n > 0 {
			limit = n
		} else if n, ok := qwenworkInt(body["max_completion_tokens"]); ok && n > 0 {
			limit = n
		}
	} else {
		if n, ok := qwenworkInt(body["max_completion_tokens"]); ok && n > 0 {
			limit = n
		} else if n, ok := qwenworkInt(body["max_tokens"]); ok && n > 0 {
			limit = n
		}
	}
	if limit > qwenworkOutputCap(config) {
		limit = qwenworkOutputCap(config)
	}
	if trimmed, dropped, trimErr := qwenworkTrimForContext(messages, tools, qwenworkModelContext(config), limit); trimErr != nil {
		return nil, false, trimErr
	} else if dropped > 0 {
		messages = trimmed
	}
	requestID := uuid.NewString()
	record := requestID
	turnID := qwenworkTurnID(turnKey)
	beginAt := time.Now().UnixMilli()
	sid := ""
	var systemValue any = ""
	if intl {
		// 国际 2.x 官方客户端：request_id/request_set_id/chat_record_id 同为 UUID，session_id 为会话 UUID；
		// 系统提示词以文本块数组下发，并在消息最前插入一条 system 消息。
		// 同一对话轮内多次调用共享 request_set_id/chat_record_id（对齐客户端一次提问一个任务），
		// 只有 request_id 每次新生成；无轮级键时保持 request_set_id == request_id 的逐次形态。
		sid = session
		if sid == "" {
			sid = uuid.NewString()
		}
		if turnKey != "" {
			record = qwenworkTurnRequestSetID(turnID)
		}
		var systemTexts []string
		rest := make([]any, 0, len(messages))
		for _, m := range messages {
			row := object(m)
			if row != nil && text(row["role"]) == "system" {
				if text := text(row["content"]); text != "" {
					systemTexts = append(systemTexts, text)
				}
				continue
			}
			rest = append(rest, m)
		}
		blocks := make([]any, 0, len(systemTexts))
		for _, text := range systemTexts {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		messages = append([]any{map[string]any{"role": "system", "content": blocks}}, rest...)
		systemValue = blocks
	} else {
		record = qwenworkRecordID(ed, key, messages, tools, limit)
		seed := session
		if seed == "" {
			for _, field := range []string{"prompt_cache_key", "session_id", "user"} {
				if v := text(body[field]); v != "" {
					seed = v
					break
				}
			}
		}
		sid = qwenworkSessionID(ed, c, key, seed)
	}
	last := ""
	for i := len(messages) - 1; i >= 0; i-- {
		row := object(messages[i])
		if text(row["role"]) == "user" {
			last = qwenworkTextContent(row["content"])
			break
		}
	}
	declared := int64(qwenworkRemoteContext)
	if n, ok := qwenworkInt(config["max_input_tokens"]); ok && n > 0 {
		declared = n
	}
	parameters := map[string]any{"max_tokens": limit, "context_length": declared}
	for _, field := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty"} {
		if v, ok := body[field]; ok && v != nil {
			f, ok := qwenworkFloat(v)
			if !ok {
				msg := "千问办公 " + field + " 必须为有效数值"
				if intl {
					msg = "千问办公 " + field + " 必须是有限数值"
				}
				return nil, false, &Error{Status: 400, Code: "invalid_request", Message: msg}
			}
			if !intl {
				switch field {
				case "temperature":
					if f < 0 || f > 2 {
						return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 temperature 超出支持范围"}
					}
				case "top_p":
					if f < 0 || f > 1 {
						return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 top_p 超出支持范围"}
					}
				default:
					if f < -2 || f > 2 {
						return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 " + field + " 超出支持范围"}
					}
				}
			}
			parameters[field] = v
		}
	}
	if intl {
		if v, ok := body["stop"]; ok && v != nil {
			valid := false
			switch stop := v.(type) {
			case string:
				valid = true
			case []any:
				valid = true
				for _, item := range stop {
					if _, ok := item.(string); !ok {
						valid = false
						break
					}
				}
			}
			if !valid {
				return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 stop 必须是文本或文本数组"}
			}
			parameters["stop"] = v
		}
	} else {
		for _, field := range []string{"stop", "seed", "response_format"} {
			if v, ok := body[field]; ok && v != nil {
				parameters[field] = v
			}
		}
	}
	if thinking.enabled != nil {
		parameters["enable_thinking"] = *thinking.enabled
		if *thinking.enabled && thinking.effort != "" {
			parameters["reasoning_effort"] = thinking.effort
		}
	}
	source := text(config["source"])
	if source == "" {
		source = "system"
	}
	format := text(config["format"])
	if format == "" {
		format = "openai"
	}
	isReasoning := truthy(config["is_reasoning"])
	shaped := map[string]any{"key": key, "display_name": key, "model": "", "format": format,
		"is_vl": truthy(config["is_vl"]), "is_reasoning": isReasoning, "api_key": "", "url": "",
		"source": source, "max_input_tokens": declared}
	cosyVersion := ed.CosyVersion
	if cosyVersion == "" {
		cosyVersion = cosy.QwenWorkVersion
	}
	payload := map[string]any{
		"request_id": requestID, "request_set_id": record, "chat_record_id": record,
		"session_id": sid, "stream": true, "chat_task": "FREE_INPUT", "is_reply": true,
		"is_retry": false, "source": 1, "version": "3", "session_type": "qoder_work", "agent_id": "agent_common",
		"task_id": "common", "code_language": "", "chat_prompt": "", "image_urls": nil, "aliyun_user_type": "", "system": systemValue,
		"messages": messages, "tools": tools, "parameters": parameters, "model_config": shaped,
		"chat_context": map[string]any{
			"chatPrompt": "", "imageUrls": nil,
			"extra": map[string]any{
				"context":         []any{},
				"modelConfig":     map[string]any{"key": key, "is_reasoning": isReasoning},
				"originalContent": last,
			},
			"features": []any{}, "text": last,
		},
		"business": map[string]any{"product": "qoder_work", "version": cosyVersion, "type": "agent",
			"stage": "processing", "id": qwenworkTurnRequestSetID(turnID), "name": firstRunes(last, 30), "begin_at": beginAt},
	}
	if intl {
		if v, ok := body["tool_choice"]; ok && v != nil {
			if len(tools) == 0 {
				if s, ok := v.(string); !ok || s != "none" {
					return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公指定工具前必须提供工具定义"}
				}
			} else {
				payload["tool_choice"] = v
			}
		}
		if v, ok := body["parallel_tool_calls"]; ok && v != nil {
			if _, ok := v.(bool); !ok {
				return nil, false, &Error{Status: 400, Code: "invalid_request", Message: "千问办公 parallel_tool_calls 必须是布尔值"}
			}
			payload["parallel_tool_calls"] = v
		}
	} else if len(tools) > 0 {
		if v, ok := body["tool_choice"]; ok && v != nil {
			payload["tool_choice"] = v
		}
		if v, ok := body["parallel_tool_calls"]; ok && v != nil {
			payload["parallel_tool_calls"] = v
		}
	}
	qwenworkApplyContext(payload, config, messages, tools)
	think := thinking.enabled != nil || thinking.effort != ""
	if !intl {
		think = think || truthy(config["reasoning"])
	}
	return payload, think, nil
}

// qwenworkTiers 解析 context_config 的多档上下文（对象按名称或数组），按 token 升序去重。
func qwenworkTiers(row map[string]any) []any {
	type tier struct {
		tokens    int64
		name      string
		isDefault bool
	}
	var out []tier
	push := func(key string, value any) {
		v := object(value)
		if v == nil {
			return
		}
		tokens, ok := qwenworkInt(v["token_count"])
		if !ok {
			tokens, ok = qwenworkInt(v["tokenCount"])
		}
		if !ok || tokens <= 0 {
			return
		}
		name := qwenworkText(v, "name", "label", "key", "id")
		if name == "" {
			name = key
		}
		out = append(out, tier{tokens: tokens, name: name, isDefault: truthy(v["is_default"]) || truthy(v["isDefault"])})
	}
	switch cfg := row["context_config"].(type) {
	case map[string]any:
		keys := make([]string, 0, len(cfg))
		for k := range cfg {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			push(k, cfg[k])
		}
	case []any:
		for _, item := range cfg {
			push("", item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].tokens < out[j].tokens })
	dedup := out[:0]
	for _, t := range out {
		if len(dedup) == 0 || dedup[len(dedup)-1].tokens != t.tokens {
			dedup = append(dedup, t)
		}
	}
	res := make([]any, 0, len(dedup))
	for _, t := range dedup {
		res = append(res, map[string]any{"tokens": t.tokens, "name": t.name, "isDefault": t.isDefault})
	}
	return res
}

// qwenworkEstimate 估算输入 token：CJK 字符计 1，其余按 4 字符 1 个。
func qwenworkEstimate(messages, tools []any) int64 {
	raw := compactJSON(map[string]any{"messages": messages, "tools": tools})
	total, cjk := 0, 0
	for _, r := range raw {
		total++
		if (r >= 0x1100 && r <= 0x11ff) || (r >= 0x2e80 && r <= 0x9fff) || (r >= 0xac00 && r <= 0xd7af) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xff00 && r <= 0xffef) {
			cjk++
		}
	}
	return int64(cjk + (total-cjk+3)/4)
}

// qwenworkApplyContext 需要时只升到目录声明的最小可用档位，并同步三处上下文字段。
func qwenworkApplyContext(payload map[string]any, config map[string]any, messages, tools []any) {
	tiersAny, ok := config["tiers"].([]any)
	if !ok || len(tiersAny) == 0 {
		return
	}
	var tiers []map[string]any
	for _, item := range tiersAny {
		if m := object(item); m != nil {
			tiers = append(tiers, m)
		}
	}
	if len(tiers) == 0 {
		return
	}
	var def map[string]any
	for _, t := range tiers {
		if b, _ := t["isDefault"].(bool); b {
			def = t
			break
		}
	}
	if def == nil {
		def = tiers[0]
	}
	current := int64(0)
	if n, ok := qwenworkInt(config["max_input_tokens"]); ok && n > 0 {
		current = n
	} else if n, ok := qwenworkInt(def["tokens"]); ok {
		current = n
	}
	need := int64(math.Ceil(float64(qwenworkEstimateInput(messages, tools)) * 1.15))
	if need <= current {
		return
	}
	var target map[string]any
	for _, t := range tiers {
		if n, ok := qwenworkInt(t["tokens"]); ok && n >= need && n > current {
			target = t
			break
		}
	}
	if target == nil {
		for _, t := range tiers {
			if target == nil {
				target = t
				continue
			}
			a, _ := qwenworkInt(t["tokens"])
			b, _ := qwenworkInt(target["tokens"])
			if a > b {
				target = t
			}
		}
	}
	if target == nil {
		return
	}
	tokens, _ := qwenworkInt(target["tokens"])
	if tokens <= current {
		return
	}
	object(payload["parameters"])["context_length"] = tokens
	object(payload["model_config"])["max_input_tokens"] = tokens
	object(object(payload["chat_context"])["extra"])["ideModelConfigOverride"] = map[string]any{"max_input_tokens": tokens}
}

func qwenworkValidName(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 512 && !qwenworkIsControl(s)
}

func qwenworkEnable(v any) bool {
	switch e := v.(type) {
	case bool:
		return e
	case string:
		return e == "true" || e == "1"
	default:
		if n, ok := qwenworkInt(v); ok {
			return n != 0
		}
	}
	return false
}

func qwenworkEfforts(row map[string]any) []any {
	thinking := object(row["thinking_config"])
	if thinking == nil {
		return nil
	}
	enabled := object(thinking["enabled"])
	if enabled == nil {
		return nil
	}
	efforts := object(enabled["efforts"])
	if efforts == nil {
		return nil
	}
	keys := make([]string, 0, len(efforts))
	for k := range efforts {
		if k != "" && len(k) <= 64 && qwenworkPrintable(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, k)
	}
	return out
}

func qwenworkBoolPtr(v bool) *bool { return &v }

// qwenworkStringEfforts 把 []any 形态的档位转成 []string。
func qwenworkStringEfforts(items []any) []string {
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// qwenworkRowMaxOutput 读取目录声明的最大输出 token（没有则 0）。
func qwenworkRowMaxOutput(row map[string]any) int64 {
	for _, key := range []string{"max_output_tokens", "maxOutputTokens"} {
		if n, ok := qwenworkInt(row[key]); ok && n > 0 {
			return n
		}
	}
	return 0
}

// qwenworkRowDefaultEffort 读取目录声明的默认思考档位：thinking_policy.default_level 对应 effort 优先，
// 其次 thinking_config.effort / default_effort，再次 model_params.reasoning_effort。
func qwenworkRowDefaultEffort(row map[string]any) string {
	if policy := object(row["thinking_policy"]); policy != nil {
		if levels := object(policy["levels"]); levels != nil {
			if level := qwenworkText(policy, "default_level", "defaultLevel"); level != "" {
				if spec := object(levels[level]); spec != nil {
					if effort := qwenworkText(spec, "effort"); effort != "" {
						return effort
					}
				}
			}
		}
	}
	if tc := object(row["thinking_config"]); tc != nil {
		if effort := qwenworkText(tc, "effort", "default_effort", "defaultEffort"); effort != "" {
			return effort
		}
		if enabled := object(tc["enabled"]); enabled != nil {
			if effort := qwenworkText(enabled, "default_effort", "defaultEffort", "default"); effort != "" {
				return effort
			}
		}
	}
	if mp := object(row["model_params"]); mp != nil {
		if effort := qwenworkText(mp, "reasoning_effort", "reasoningEffort"); effort != "" {
			return effort
		}
	}
	return ""
}

// qwenworkPriceFactor 把目录里的 price_factor（积分倍率）格式化为面板用的 "x0.1" 形态；0 或缺失返回空。
func qwenworkPriceFactor(row map[string]any) string {
	for _, key := range []string{"price_factor", "priceFactor"} {
		if f, ok := qwenworkFloat(row[key]); ok && f > 0 {
			return "x" + strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	return ""
}

// qwenworkReasoningFlag 读取目录的思考能力声明：显式 is_reasoning 优先，其次 thinking_config/thinking_policy。
func qwenworkReasoningFlag(row map[string]any) *bool {
	for _, key := range []string{"is_reasoning", "isReasoning"} {
		if b, ok := row[key].(bool); ok {
			return qwenworkBoolPtr(b)
		}
	}
	if object(row["thinking_config"]) != nil || object(row["thinking_policy"]) != nil {
		return qwenworkBoolPtr(true)
	}
	return nil
}

// qwenworkParseCatalog 解析 qwork 目录；无效条目跳过，全部无效时保留旧清单并报错。
func qwenworkParseCatalog(root map[string]any) ([]Model, error) {
	payload := root
	if _, ok := root["qwork"].([]any); !ok {
		if data := object(root["data"]); data != nil {
			payload = data
		}
	}
	rows, ok := payload["qwork"].([]any)
	if !ok || len(rows) > qwenworkModelListLimit {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公未返回有效 qwork 目录，已保留现有清单"}
	}
	var models []Model
	var seen []string
	var seenKeys []string
	for _, rowAny := range rows {
		row := object(rowAny)
		if row == nil {
			continue
		}
		key := qwenworkText(row, "key")
		display := qwenworkText(row, "display_name")
		id := strings.Join(strings.Fields(display), "")
		if !qwenworkValidName(display) || !qwenworkValidName(id) || key == "" || len(key) > 256 || !qwenworkPrintable(key) {
			continue
		}
		lower := strings.ToLower(id)
		if slices.Contains(seen, lower) || slices.Contains(seenKeys, key) {
			continue
		}
		seen = append(seen, lower)
		seenKeys = append(seenKeys, key)
		reasoning := truthy(row["is_reasoning"]) || truthy(row["thinking_config"])
		declared, hasDeclared := qwenworkInt(row["max_input_tokens"])
		hasDeclared = hasDeclared && declared > 0
		tiers := qwenworkTiers(row)
		var tierMax int64
		hasTier := false
		for _, tier := range tiers {
			if n, ok := qwenworkInt(object(tier)["tokens"]); ok {
				if !hasTier || n > tierMax {
					tierMax, hasTier = n, true
				}
			}
		}
		window := int64(qwenworkRemoteContext)
		if hasTier {
			window = tierMax
		} else if hasDeclared {
			window = declared
		}
		current := window
		if hasDeclared {
			current = declared
		} else {
			var chosen map[string]any
			for _, tier := range tiers {
				if b, _ := object(tier)["isDefault"].(bool); b {
					chosen = object(tier)
					break
				}
			}
			if chosen == nil && len(tiers) > 0 {
				chosen = object(tiers[0])
			}
			if chosen != nil {
				if n, ok := qwenworkInt(chosen["tokens"]); ok {
					current = n
				}
			}
		}
		source := "system"
		if s, ok := row["source"].(string); ok && s != "" && len(s) <= 128 && qwenworkPrintable(s) {
			source = s
		}
		format := "openai"
		if s, ok := row["format"].(string); ok && s != "" && len(s) <= 64 && qwenworkPrintable(s) {
			format = s
		}
		native := map[string]any{
			"key": key, "reasoning": reasoning, "is_reasoning": reasoning, "is_vl": truthy(row["is_vl"]),
			"source": source, "format": format, "max_input_tokens": current,
			"permissionKnown": row["enable"] != nil, "accountEnabled": qwenworkEnable(row["enable"]),
			"isDefault": false, "supportsImages": truthy(row["is_vl"]),
		}
		if len(tiers) > 0 {
			native["tiers"] = tiers
		}
		efforts := qwenworkEfforts(row)
		native["efforts"] = efforts
		native["default_effort"] = qwenworkRowDefaultEffort(row)
		if len(efforts) > 0 {
			native["supportsReasoningEffort"] = true
		}
		vision := truthy(row["is_vl"]) || truthy(row["isVl"]) || truthy(row["vision"])
		models = append(models, Model{
			ID: id, Name: display, Tools: true, Context: window,
			MaxOutput:         qwenworkRowMaxOutput(row),
			SupportsReasoning: qwenworkReasoningFlag(row),
			Efforts:           qwenworkStringEfforts(efforts),
			DefaultEffort:     qwenworkRowDefaultEffort(row),
			Credits:           qwenworkPriceFactor(row),
			SupportsImages:    vision,
			Description:       qwenworkText(row, "description"),
			DescriptionEn:     qwenworkText(row, "description_en", "descriptionEn"),
			Native:            native,
		})
	}
	if len(models) == 0 && len(rows) > 0 {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公模型目录条目均无效，已保留现有清单"}
	}
	return models, nil
}

// ---------------------------------------------------------------- SSE 输出

const (
	qwenworkEventSkip = iota
	qwenworkEventChunk
	qwenworkEventDone
)

// qwenworkParseEnvelope 解析双层 SSE 信封：{code,body} 或直接 OpenAI chunk。
func qwenworkParseEnvelope(ed qwenworkEdition, root map[string]any) (map[string]any, int, error) {
	if root == nil {
		return nil, qwenworkEventSkip, nil
	}
	intl := ed.Intl
	if qwenworkHasError(root) {
		status := 502
		if n, ok := qwenworkInt(root["statusCodeValue"]); ok && n > 0 && n <= 65535 && (intl || (n >= 400 && n < 600)) {
			status = int(n)
		}
		return nil, 0, qwenworkFailure(ed, status, root)
	}
	var inner any
	if raw, exists := root["body"]; exists {
		switch b := raw.(type) {
		case string:
			trimmed := strings.TrimSpace(b)
			if trimmed == "[DONE]" {
				return nil, qwenworkEventDone, nil
			}
			skipValues := trimmed == "" || trimmed == "{}" || trimmed == "null"
			if !intl {
				skipValues = skipValues || trimmed == "[]"
			}
			if skipValues {
				return nil, qwenworkEventSkip, nil
			}
			if err := json.Unmarshal([]byte(b), &inner); err != nil {
				return nil, 0, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 SSE 内层响应不是有效 JSON"}
			}
		case nil:
			return nil, qwenworkEventSkip, nil
		default:
			inner = b
		}
	} else if hasRootKey(root, "choices") || hasRootKey(root, "usage") {
		inner = root
	} else if intl {
		// 国际参考实现：无 body 的 ping/heartbeat 心跳帧跳过，其余缺少 body 视为错误。
		if kind := text(root["type"]); kind == "ping" || kind == "heartbeat" {
			return nil, qwenworkEventSkip, nil
		}
		return nil, 0, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 SSE 信封缺少 body"}
	} else if queued, ok := root["isQueued"].(bool); ok && !queued {
		return nil, qwenworkEventSkip, nil
	} else {
		return nil, 0, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 SSE 信封缺少 body"}
	}
	switch v := inner.(type) {
	case nil:
		return nil, qwenworkEventSkip, nil
	case map[string]any:
		if len(v) == 0 {
			return nil, qwenworkEventSkip, nil
		}
		if qwenworkHasError(v) {
			return nil, 0, qwenworkFailure(ed, 502, v)
		}
		return v, qwenworkEventChunk, nil
	case []any:
		if len(v) == 0 && !intl {
			return nil, qwenworkEventSkip, nil
		}
		return nil, 0, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 SSE 内层响应必须是对象"}
	default:
		return nil, 0, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 SSE 内层响应必须是对象"}
	}
}

func hasRootKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

type qwenworkToolState struct {
	hasID   bool
	hasName bool
}

type qwenworkChoice struct {
	parser   *qwenworkThinkingParser
	finish   string
	tools    map[int64]*qwenworkToolState
	roleSent bool
}

type qwenworkOutput struct {
	id         string
	model      string
	created    int64
	thinking   bool
	choices    map[int64]*qwenworkChoice
	order      []int64
	usage      map[string]any
	started    bool
	productive bool
	pending    []map[string]any
	bytes      int
}

func qwenworkNewOutput(model string, thinking bool) *qwenworkOutput {
	return &qwenworkOutput{
		id:       "chatcmpl-" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		model:    model,
		created:  time.Now().Unix(),
		thinking: thinking,
		choices:  map[int64]*qwenworkChoice{},
	}
}

func (o *qwenworkOutput) choice(index int64) *qwenworkChoice {
	if c, ok := o.choices[index]; ok {
		return c
	}
	c := &qwenworkChoice{tools: map[int64]*qwenworkToolState{}}
	if o.thinking {
		c.parser = &qwenworkThinkingParser{}
	}
	o.choices[index] = c
	o.order = append(o.order, index)
	sort.Slice(o.order, func(i, j int) bool { return o.order[i] < o.order[j] })
	return c
}

func (o *qwenworkOutput) frame(index int64, delta map[string]any, finish *string) map[string]any {
	var finishValue any
	if finish != nil {
		finishValue = *finish
	}
	return map[string]any{
		"id": o.id, "object": "chat.completion.chunk", "created": o.created, "model": o.model,
		"choices": []any{map[string]any{"index": index, "delta": delta, "finish_reason": finishValue}},
	}
}

func (o *qwenworkOutput) emit(index int64, delta map[string]any, emit func(map[string]any) error) error {
	frame := o.frame(index, delta, nil)
	if o.started {
		return emit(frame)
	}
	o.bytes += len(compactJSON(frame))
	if o.bytes > 1<<20 || len(o.pending) >= 128 {
		return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 仅返回过多控制数据，没有有效内容"}
	}
	o.pending = append(o.pending, frame)
	return nil
}

func (o *qwenworkOutput) flush(emit func(map[string]any) error) error {
	o.started = true
	for _, frame := range o.pending {
		if err := emit(frame); err != nil {
			return err
		}
	}
	o.pending = nil
	o.bytes = 0
	return nil
}

func (o *qwenworkOutput) consume(ed qwenworkEdition, chunk map[string]any, emit func(map[string]any) error) error {
	if usage := object(chunk["usage"]); usage != nil {
		if ed.Intl {
			if o.usage == nil {
				o.usage = map[string]any{}
			}
			qwenworkMergeUsage(o.usage, usage, 0)
		} else {
			o.usage = usage
		}
	}
	rawChoices, ok := chunk["choices"].([]any)
	if !ok {
		if object(chunk["usage"]) != nil {
			return nil
		}
		return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 响应缺少 choices 或 usage"}
	}
	type pendingDelta struct {
		index int64
		delta map[string]any
	}
	var out []pendingDelta
	for fallback, choiceAny := range rawChoices {
		choice := object(choiceAny)
		if choice == nil {
			continue
		}
		index := int64(fallback)
		if n, ok := qwenworkInt(choice["index"]); ok {
			index = n
		}
		if index >= 8 {
			return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 返回过多候选回答"}
		}
		state := o.choice(index)
		if !state.roleSent {
			out = append(out, pendingDelta{index, map[string]any{"role": "assistant", "content": ""}})
			state.roleSent = true
		}
		delta := object(choice["delta"])
		if state.finish != "" && delta != nil {
			for k, v := range delta {
				if k != "role" && truthy(v) {
					return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 在结束后继续返回内容，未伪造成功"}
				}
			}
		}
		if finish := text(choice["finish_reason"]); finish != "" {
			if finish == "content_filter" {
				return &Error{Status: 400, Code: "content_filter", Message: "千问办公拒绝了当前内容或请求参数"}
			}
			if ed.Intl && finish != "stop" && finish != "length" && finish != "tool_calls" {
				return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 返回未知或冲突的结束原因，未伪造成功"}
			}
			if state.finish != "" && state.finish != finish {
				return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 返回未知或冲突的结束原因，未伪造成功"}
			}
			state.finish = finish
		}
		if delta != nil {
			if reasoning, ok := delta["reasoning_content"].(string); ok && reasoning != "" {
				if ed.Intl {
					// 国际参考实现：收到独立 reasoning_content 时先冲掉思考标签解析器并停用。
					if state.parser != nil {
						for _, piece := range state.parser.finish() {
							key := "content"
							if piece.reasoning {
								key = "reasoning_content"
							}
							out = append(out, pendingDelta{index, map[string]any{key: piece.text}})
							o.productive = true
						}
					}
					state.parser = nil
				}
				if stripped := qwenworkStripThinking(reasoning); stripped != "" {
					out = append(out, pendingDelta{index, map[string]any{"reasoning_content": stripped}})
					o.productive = true
				}
			}
			if content, ok := delta["content"].(string); ok && content != "" {
				if state.parser != nil {
					for _, piece := range state.parser.push(content) {
						key := "content"
						if piece.reasoning {
							key = "reasoning_content"
						}
						out = append(out, pendingDelta{index, map[string]any{key: piece.text}})
						o.productive = true
					}
				} else {
					out = append(out, pendingDelta{index, map[string]any{"content": content}})
					o.productive = true
				}
			}
			if calls, ok := delta["tool_calls"].([]any); ok {
				for _, callAny := range calls {
					call := object(callAny)
					if call == nil {
						continue
					}
					toolIndex := int64(0)
					if n, ok := qwenworkInt(call["index"]); ok {
						toolIndex = n
					}
					if toolIndex >= 128 {
						return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 返回过多工具调用"}
					}
					tool := state.tools[toolIndex]
					if tool == nil {
						tool = &qwenworkToolState{}
						state.tools[toolIndex] = tool
					}
					if id, ok := call["id"].(string); ok && id != "" {
						tool.hasID = true
					}
					fn := object(call["function"])
					if fn != nil {
						if name, ok := fn["name"].(string); ok && name != "" {
							tool.hasName = true
						}
					}
					mapped := map[string]any{"index": toolIndex, "type": "function", "function": map[string]any{}}
					if id, ok := call["id"].(string); ok {
						mapped["id"] = id
					}
					if fn != nil {
						for _, key := range []string{"name", "arguments"} {
							if value, exists := fn[key]; exists {
								if _, ok := value.(string); !ok {
									return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 工具调用增量格式无效"}
								}
								object(mapped["function"])[key] = value
							}
						}
					}
					out = append(out, pendingDelta{index, map[string]any{"tool_calls": []any{mapped}}})
					o.productive = true
				}
			}
		}
	}
	for _, item := range out {
		if err := o.emit(item.index, item.delta, emit); err != nil {
			return err
		}
	}
	if o.productive && !o.started {
		if err := o.flush(emit); err != nil {
			return err
		}
	}
	return nil
}

func (o *qwenworkOutput) finish(emit func(map[string]any) error) error {
	if len(o.choices) == 0 {
		return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 流缺少完整结束原因或工具标识，未伪造完成"}
	}
	for _, index := range o.order {
		state := o.choices[index]
		if state.finish == "" {
			return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 流缺少完整结束原因或工具标识，未伪造完成"}
		}
		for _, tool := range state.tools {
			if !tool.hasID || !tool.hasName {
				return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 流缺少完整结束原因或工具标识，未伪造完成"}
			}
		}
	}
	type pendingDelta struct {
		index int64
		delta map[string]any
	}
	var out []pendingDelta
	for _, index := range o.order {
		state := o.choices[index]
		if state.parser == nil {
			continue
		}
		for _, piece := range state.parser.finish() {
			key := "content"
			if piece.reasoning {
				key = "reasoning_content"
			}
			out = append(out, pendingDelta{index, map[string]any{key: piece.text}})
			o.productive = true
		}
	}
	if !o.productive {
		return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 返回空回答，未把它伪装成成功"}
	}
	for _, item := range out {
		if err := o.emit(item.index, item.delta, emit); err != nil {
			return err
		}
	}
	if err := o.flush(emit); err != nil {
		return err
	}
	for _, index := range o.order {
		state := o.choices[index]
		finish := state.finish
		if len(state.tools) > 0 {
			finish = "tool_calls"
		}
		frame := o.frame(index, map[string]any{}, &finish)
		if err := emit(frame); err != nil {
			return err
		}
	}
	if o.usage != nil {
		if err := emit(map[string]any{"id": o.id, "object": "chat.completion.chunk", "created": o.created,
			"model": o.model, "choices": []any{}, "usage": o.usage}); err != nil {
			return err
		}
	}
	return nil
}

// qwenworkConsume 读取 SSE 流：首个有效内容前不开始输出，流内业务错正式返回，空回答不伪装成功。
// 国际部分流以 finish_reason 与统计帧结束、不再发 [DONE]，读到流尾时仍严格核对真实结束原因。
func qwenworkConsume(ed qwenworkEdition, ctx context.Context, resp *http.Response, model string, thinking bool, emit func(map[string]any) error) error {
	defer resp.Body.Close()
	status := resp.StatusCode
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if status < 200 || status >= 300 || strings.Contains(contentType, "json") || strings.Contains(contentType, "html") {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var value any
		if json.Unmarshal(raw, &value) != nil {
			value = string(raw)
		}
		body := map[string]any{}
		switch v := value.(type) {
		case map[string]any:
			body = v
		case string:
			body["message"] = v
		}
		qerr := qwenworkFailure(ed, status, body)
		if qerr.RetryAfter <= 0 {
			qerr.RetryAfter = parseRetryAfterHeader(resp.Header.Get("retry-after"))
		}
		return qerr
	}
	out := qwenworkNewOutput(model, thinking)
	done := false
	err := scanSSE(ctx, resp.Body, func(event string, root map[string]any) error {
		if event == "done" {
			if done {
				return nil
			}
			done = true
			return out.finish(emit)
		}
		chunk, state, err := qwenworkParseEnvelope(ed, root)
		if err != nil {
			return err
		}
		switch state {
		case qwenworkEventSkip:
			return nil
		case qwenworkEventDone:
			done = true
			if err := out.finish(emit); err != nil {
				return err
			}
			return errSSEDone
		}
		return out.consume(ed, chunk, emit)
	})
	if err != nil {
		if ed.Intl && strings.Contains(err.Error(), "缺少完成事件") {
			return out.finish(emit)
		}
		return err
	}
	if !done {
		if ed.Intl {
			return out.finish(emit)
		}
		return &Error{Status: 502, Code: "runtime_stream_interrupted", Message: "千问办公上游流提前中断，未收到完成标记"}
	}
	return nil
}

// ---------------------------------------------------------------- 思考标签拆解

var qwenworkThinkTags = [][2]string{
	{"<thinking>", "</thinking>"},
	{"<think>", "</think>"},
	{"<reasoning>", "</reasoning>"},
	{"<thought>", "</thought>"},
}

type qwenworkPiece struct {
	text      string
	reasoning bool
}

type qwenworkThinkingParser struct {
	pending  string
	closeTag string
	finished bool
}

func (p *qwenworkThinkingParser) push(text string) []qwenworkPiece {
	p.pending += text
	return p.drain(false)
}

func (p *qwenworkThinkingParser) finish() []qwenworkPiece {
	if p.finished {
		return nil
	}
	p.finished = true
	return p.drain(true)
}

func (p *qwenworkThinkingParser) drain(finalChunk bool) []qwenworkPiece {
	var out []qwenworkPiece
	for p.pending != "" {
		if p.closeTag != "" {
			if at := strings.Index(p.pending, p.closeTag); at >= 0 {
				if at > 0 {
					out = append(out, qwenworkPiece{text: p.pending[:at], reasoning: true})
				}
				p.pending = qwenworkTrimNewline(p.pending[at+len(p.closeTag):])
				p.closeTag = ""
				continue
			}
		} else {
			bestAt, bestTag, bestClose := -1, "", ""
			for _, pair := range qwenworkThinkTags {
				for _, cand := range []struct {
					tag   string
					close string
				}{{pair[0], pair[1]}, {pair[1], ""}} {
					if at := strings.Index(p.pending, cand.tag); at >= 0 && (bestAt < 0 || at < bestAt) {
						bestAt, bestTag, bestClose = at, cand.tag, cand.close
					}
				}
			}
			if bestAt >= 0 {
				if bestAt > 0 {
					out = append(out, qwenworkPiece{text: p.pending[:bestAt]})
				}
				rest := p.pending[bestAt+len(bestTag):]
				if bestClose == "" {
					p.pending = qwenworkTrimNewline(rest)
				} else {
					p.pending = rest
				}
				p.closeTag = bestClose
				continue
			}
		}
		keep := 0
		if !finalChunk {
			keep = qwenworkTrailing(p.pending)
		}
		safe := len(p.pending) - keep
		if safe > 0 {
			out = append(out, qwenworkPiece{text: p.pending[:safe], reasoning: p.closeTag != ""})
			p.pending = p.pending[safe:]
		}
		break
	}
	return out
}

// qwenworkTrailing 返回可能是思考标签前缀的最长结尾长度，跨片时先扣住。
func qwenworkTrailing(text string) int {
	best := 0
	for _, pair := range qwenworkThinkTags {
		for _, tag := range pair {
			limit := len(tag)
			if len(text)+1 < limit {
				limit = len(text) + 1
			}
			for length := limit - 1; length >= 1; length-- {
				if strings.HasSuffix(text, tag[:length]) {
					if length > best {
						best = length
					}
					break
				}
			}
		}
	}
	return best
}

func qwenworkTrimNewline(text string) string {
	if strings.HasPrefix(text, "\n\n") {
		return text[2:]
	}
	if strings.HasPrefix(text, "\r\n") {
		return text[2:]
	}
	if strings.HasPrefix(text, "\n") {
		return text[1:]
	}
	return text
}

func qwenworkStripThinking(text string) string {
	out := text
	for _, pair := range qwenworkThinkTags {
		out = strings.ReplaceAll(out, pair[0], "")
		out = strings.ReplaceAll(out, pair[1], "")
	}
	return out
}

// qwenworkMergeUsage 国际参考实现：流内 usage 分片按对象递归合并，空值不覆盖。
func qwenworkMergeUsage(target, source map[string]any, depth int) {
	if depth > 8 || target == nil || source == nil {
		return
	}
	for key, value := range source {
		if obj, ok := value.(map[string]any); ok {
			existing, ok := target[key].(map[string]any)
			if !ok {
				existing = map[string]any{}
				target[key] = existing
			}
			qwenworkMergeUsage(existing, obj, depth+1)
			continue
		}
		if value != nil {
			target[key] = value
		}
	}
}
