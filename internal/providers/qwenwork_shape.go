// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

// 千问办公请求形状归一：上游对参数形状很敏感（不支持的思考档位、超上限的输出或上下文都可能被直接拒绝甚至处置账号），
// 所以按模型目录声明的思考档位、最大输出与上下文窗口，把客户端请求收敛成该模型能接受的样子：
//   - 思考档位：缺省补模型默认档位；不支持的档位（如 max）取最接近的允许档位（如只声明 high 的模型 → high）；
//     模型显式声明档位时不允许关闭思考（none 收敛到默认档位）；非思考模型剥离档位字段；
//   - 输出上限：max_tokens / max_completion_tokens 夹到模型声明的最大输出（未声明时 qwenworkMaxOutput）；
//   - 上下文：估算输入超过模型上下文窗口时从最早的轮次裁剪（system 与最后一轮保留，工具调用与结果同进同退）。

import (
	"encoding/json"
	"slices"
	"strings"
)

// qwenworkEffortOrder 思考档位从低到高的顺序；用于把客户端档位收敛到模型声明的档位。
var qwenworkEffortOrder = map[string]int{
	"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

// qwenworkDefaultEfforts 目录没有声明档位列表时的兜底档位（与官方客户端/参考实现一致）。
var qwenworkDefaultEfforts = []string{"low", "medium", "high", "xhigh"}

// qwenworkNormalizeEffort 归一思考档位：大小写与常见别名（off/disabled/none、min、med）。
func qwenworkNormalizeEffort(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "off", "disabled", "false", "no":
		return "none"
	case "min", "minimum":
		return "minimal"
	case "med", "middle":
		return "medium"
	}
	if _, ok := qwenworkEffortOrder[s]; ok {
		return s
	}
	return ""
}

// qwenworkDeclaredEfforts 读取模型配置声明的思考档位（config["efforts"]）；空 = 目录未声明。
func qwenworkDeclaredEfforts(config map[string]any) []string {
	list, ok := config["efforts"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			continue
		}
		if e := qwenworkNormalizeEffort(s); e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// qwenworkDefaultEffort 模型默认思考档位：目录声明优先（thinking_policy.default_level → thinking_config.effort →
// model_params.reasoning_effort），没有时用 high（与官方客户端/参考实现一致）。
func qwenworkDefaultEffort(config map[string]any) string {
	if s, ok := config["default_effort"].(string); ok {
		if e := qwenworkNormalizeEffort(s); e != "" {
			return e
		}
	}
	return "high"
}

// qwenworkRequestedEffort 从客户端请求体提取思考档位：reasoning_effort / reasoning / thinking / output_config /
// enable_thinking。返回归一后的档位（"none" = 明确关闭思考），没传返回空串。
func qwenworkRequestedEffort(body map[string]any) string {
	if v, ok := body["reasoning_effort"]; ok && v != nil {
		if s, ok := v.(string); ok {
			if e := qwenworkNormalizeEffort(s); e != "" {
				return e
			}
		}
	}
	if v, ok := body["reasoning"]; ok && v != nil {
		switch r := v.(type) {
		case string:
			if e := qwenworkNormalizeEffort(r); e != "" {
				return e
			}
		case bool:
			if !r {
				return "none"
			}
		case map[string]any:
			if s, ok := r["effort"].(string); ok {
				if e := qwenworkNormalizeEffort(s); e != "" {
					return e
				}
			}
		}
	}
	if v, ok := body["thinking"]; ok && v != nil {
		switch t := v.(type) {
		case string:
			if e := qwenworkNormalizeEffort(t); e != "" {
				return e
			}
		case bool:
			if !t {
				return "none"
			}
		case map[string]any:
			if typ, _ := t["type"].(string); strings.EqualFold(strings.TrimSpace(typ), "disabled") {
				return "none"
			}
			if s, ok := t["effort"].(string); ok {
				if e := qwenworkNormalizeEffort(s); e != "" {
					return e
				}
			}
		}
	}
	if oc, ok := body["output_config"].(map[string]any); ok {
		if s, ok := oc["effort"].(string); ok {
			if e := qwenworkNormalizeEffort(s); e != "" {
				return e
			}
		}
	}
	if v, ok := body["enable_thinking"]; ok {
		if b, ok := v.(bool); ok && !b {
			return "none"
		}
	}
	return ""
}

// qwenworkAllowedEfforts 模型允许的思考档位集合：目录声明优先，未声明时用兜底档位。
func qwenworkAllowedEfforts(declared []string) []string {
	if len(declared) > 0 {
		return declared
	}
	return qwenworkDefaultEfforts
}

// qwenworkFallbackEffort 兜底档位：默认档位在允许集合内就用它，否则取 high，再否则取最高的一档。
func qwenworkFallbackEffort(allowed []string, fallback string) string {
	if fallback = qwenworkNormalizeEffort(fallback); fallback != "" && slices.Contains(allowed, fallback) {
		return fallback
	}
	if slices.Contains(allowed, "high") {
		return "high"
	}
	best := allowed[0]
	for _, e := range allowed {
		if qwenworkEffortOrder[e] > qwenworkEffortOrder[best] {
			best = e
		}
	}
	return best
}

// qwenworkCoerceEffort 把请求的思考档位收敛到模型允许的集合：
//   - 请求为空 → 模型默认档位；
//   - 请求 none（关闭思考）→ 只有目录未声明档位或显式声明 none 时保留，否则收敛到默认档位（上游会拒绝关闭思考）；
//   - 请求不在允许集合 → 取最接近的允许档位（距离相同取更高的一档），例如只声明 high 的模型 max → high。
func qwenworkCoerceEffort(requested string, declared []string, fallback string) string {
	allowed := qwenworkAllowedEfforts(declared)
	fallback = qwenworkFallbackEffort(allowed, fallback)
	if requested == "" {
		return fallback
	}
	if requested == "none" {
		if len(declared) == 0 || slices.Contains(declared, "none") {
			return "none"
		}
		return fallback
	}
	if slices.Contains(allowed, requested) {
		return requested
	}
	best := ""
	bestDist := 0
	for _, e := range allowed {
		d := qwenworkEffortOrder[e] - qwenworkEffortOrder[requested]
		if d < 0 {
			d = -d
		}
		if best == "" || d < bestDist || (d == bestDist && qwenworkEffortOrder[e] > qwenworkEffortOrder[best]) {
			best, bestDist = e, d
		}
	}
	if best == "" {
		return fallback
	}
	return best
}

// qwenworkModelMaxOutput 模型目录声明的最大输出 token（没声明返回 0）。
func qwenworkModelMaxOutput(config map[string]any) int64 {
	for _, key := range []string{"maxOutputTokens", "max_output_tokens"} {
		if n, ok := qwenworkInt(config[key]); ok && n > 0 {
			return n
		}
	}
	return 0
}

// qwenworkModelContext 模型目录声明的上下文窗口：max_input_tokens 与最大上下文档位取大者，都没声明时 qwenworkRemoteContext。
func qwenworkModelContext(config map[string]any) int64 {
	best := int64(0)
	if n, ok := qwenworkInt(config["max_input_tokens"]); ok && n > best {
		best = n
	}
	if tiers, ok := config["tiers"].([]any); ok {
		for _, item := range tiers {
			if n, ok := qwenworkInt(object(item)["tokens"]); ok && n > best {
				best = n
			}
		}
	}
	if best > 0 {
		return best
	}
	return qwenworkRemoteContext
}

// qwenworkOutputCap 模型能接受的输出上限：声明了最大输出就用它，否则用网关的 qwenworkMaxOutput。
func qwenworkOutputCap(config map[string]any) int64 {
	if n := qwenworkModelMaxOutput(config); n > 0 {
		return n
	}
	return qwenworkMaxOutput
}

// qwenworkMaasShape 归一 MaaS（/v1/chat/completions 或 /v1/messages 前）请求体，返回收敛后的思考档位与是否思考模型。
// 只处理 OpenAI 形态的请求体（各入口进来前已由网关翻译成 OpenAI 格式）。
func qwenworkMaasShape(body map[string]any, config map[string]any) (string, bool, error) {
	reasoning := truthy(config["reasoning"])
	effort := ""
	if reasoning {
		effort = qwenworkCoerceEffort(qwenworkRequestedEffort(body), qwenworkDeclaredEfforts(config), qwenworkDefaultEffort(config))
	}
	for _, field := range []string{"reasoning", "thinking", "output_config", "enable_thinking"} {
		delete(body, field)
	}
	if reasoning {
		body["reasoning_effort"] = effort
	} else {
		delete(body, "reasoning_effort")
	}
	cap := qwenworkOutputCap(config)
	for _, field := range []string{"max_tokens", "max_completion_tokens"} {
		v, ok := body[field]
		if !ok || v == nil {
			continue
		}
		n, valid := qwenworkInt(v)
		if !valid || n <= 0 {
			delete(body, field)
			continue
		}
		if n > cap {
			body[field] = cap
		}
	}
	if limit := qwenworkModelContext(config); limit > 0 {
		if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
			tools, _ := body["tools"].([]any)
			reserve := int64(0)
			for _, field := range []string{"max_tokens", "max_completion_tokens"} {
				if n, ok := qwenworkInt(body[field]); ok && n > 0 {
					reserve = n
					break
				}
			}
			trimmed, dropped, err := qwenworkTrimForContext(msgs, tools, limit, reserve)
			if err != nil {
				return "", false, err
			}
			if dropped > 0 {
				body["messages"] = trimmed
			}
		}
	}
	return effort, reasoning, nil
}

// qwenworkMaasAnthropicShape 把翻译成 Claude Messages 的请求体修成 MaaS anthropic 端点接受的样子：
// 思考档位用 adaptive + output_config.effort（关闭用 disabled），max_tokens 夹到模型输出上限。
func qwenworkMaasAnthropicShape(payload []byte, effort string, reasoning bool, config map[string]any) []byte {
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil || body == nil {
		return payload
	}
	if reasoning {
		if effort == "none" {
			body["thinking"] = map[string]any{"type": "disabled"}
			delete(body, "output_config")
		} else {
			body["thinking"] = map[string]any{"type": "adaptive"}
			body["output_config"] = map[string]any{"effort": effort}
		}
	} else {
		delete(body, "thinking")
		delete(body, "output_config")
	}
	cap := qwenworkOutputCap(config)
	if n, ok := qwenworkInt(body["max_tokens"]); ok && n > cap {
		body["max_tokens"] = cap
	}
	out, err := json.Marshal(body)
	if err != nil {
		return payload
	}
	return out
}

// qwenworkTrimForContext 输入超出模型上下文窗口时从最早的轮次裁剪；裁完仍超（单条消息本身过长）返回 400。
func qwenworkTrimForContext(messages, tools []any, limit, reserve int64) ([]any, int, error) {
	budget := limit - reserve - limit/20
	if budget < limit/2 {
		budget = limit / 2
	}
	trimmed, dropped := qwenworkTrimMessages(messages, tools, budget)
	if int64(qwenworkEstimateInput(trimmed, tools)) > budget {
		return trimmed, dropped, &Error{Status: 400, Code: "context_length_exceeded",
			Message: "千问办公 输入超过模型上下文窗口，请缩短对话或附件后重试"}
	}
	return trimmed, dropped, nil
}

// qwenworkTrimMessages 从最早的轮次开始丢弃消息，直到估算输入不超过 budget。
// system/developer 消息与最后一轮永远保留；assistant 的工具调用与紧随其后的工具结果同进同退。
// 返回裁剪后的消息列表与丢弃的消息条数。
func qwenworkTrimMessages(messages []any, tools []any, budget int64) ([]any, int) {
	if budget <= 0 || len(messages) == 0 || int64(qwenworkEstimateInput(messages, tools)) <= budget {
		return messages, 0
	}
	type group struct {
		items  []any
		pinned bool
	}
	groups := make([]group, 0, len(messages))
	for i := 0; i < len(messages); i++ {
		row := object(messages[i])
		role := text(row["role"])
		if role == "system" || role == "developer" {
			groups = append(groups, group{items: []any{messages[i]}, pinned: true})
			continue
		}
		if role == "assistant" {
			if calls, ok := row["tool_calls"].([]any); ok && len(calls) > 0 {
				g := group{items: []any{messages[i]}}
				for i+1 < len(messages) && text(object(messages[i+1])["role"]) == "tool" {
					i++
					g.items = append(g.items, messages[i])
				}
				groups = append(groups, g)
				continue
			}
		}
		groups = append(groups, group{items: []any{messages[i]}})
	}
	flat := func(gs []group) []any {
		out := make([]any, 0, len(messages))
		for _, g := range gs {
			out = append(out, g.items...)
		}
		return out
	}
	dropped := 0
	for {
		first, droppable := -1, 0
		for i, g := range groups {
			if g.pinned {
				continue
			}
			if first < 0 {
				first = i
			}
			droppable++
		}
		if first < 0 || droppable <= 1 {
			break
		}
		dropped += len(groups[first].items)
		groups = append(groups[:first], groups[first+1:]...)
		if int64(qwenworkEstimateInput(flat(groups), tools)) <= budget {
			break
		}
	}
	return flat(groups), dropped
}

// qwenworkEstimateInput 估算输入 token：图片（image_url / data URL）按固定值计，不按 base64 长度放大。
func qwenworkEstimateInput(messages, tools []any) int64 {
	stripped, _ := qwenworkStripImageData(messages).([]any)
	return qwenworkEstimate(stripped, tools)
}

// qwenworkStripImageData 复制一份把图片载荷替换成短占位符的消息，供 token 估算使用。
func qwenworkStripImageData(v any) any {
	switch t := v.(type) {
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = qwenworkStripImageData(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if k == "image_url" {
				switch img := val.(type) {
				case string:
					if strings.HasPrefix(img, "data:") || len(img) > 256 {
						out[k] = "data:image"
						continue
					}
				case map[string]any:
					cp := make(map[string]any, len(img))
					for ik, iv := range img {
						cp[ik] = iv
					}
					if u, ok := cp["url"].(string); ok && (strings.HasPrefix(u, "data:") || len(u) > 256) {
						cp["url"] = "data:image"
					}
					out[k] = cp
					continue
				}
			}
			out[k] = qwenworkStripImageData(val)
		}
		return out
	}
	return v
}
