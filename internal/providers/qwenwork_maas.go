// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	goruntime "runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/translator/builtin"

	"github.com/yreidev/workbuddy2api-panel/internal/logfmt"
)

// 千问办公国际版 MaaS 通道：桌面 chat-modes 目录 + /api/desktop-sessions 签发临时会话，
// 再经服务端分配的 https://<单级子域>.qwenwork.ai 发起 OpenAI Chat Completions 流式对话。
// 当前仅接入 openai/chat-completions 格式；anthropic/messages 与 openai/responses 格式暂不暴露。

const (
	qwenworkMaasUserAgent       = "qoderwork/2.1.0"
	qwenworkMaasVersion         = "2.1.0"
	qwenworkMaasRelease         = "2.1.0-26120204"
	qwenworkMaasBuild           = "26120204"
	qwenworkMaasSlackMs         = 10 * 60 * 1000
	qwenworkMaasFallbackTTLMs   = 60 * 60 * 1000
	qwenworkMaasExchangeRetryMs = 30 * 1000
	qwenworkMaasSessionsPath    = "/api/desktop-sessions"
	qwenworkChatModesPath       = "/api/desktop/chat-modes"
	qwenworkMaasChatPath        = "/v1/chat/completions"
	qwenworkMaasMessagesPath    = "/v1/messages"
	qwenworkMaasExchangePath    = "/v1/access-tokens/exchange"
	qwenworkMaasHostSuffix      = ".qwenwork.ai"
)

// qwenworkTranslators 复用网关已内置的协议转换器：OpenAI Chat ↔ Claude Messages。
var qwenworkTranslators = builtin.Registry()

// qwenworkResponseIsHTML 识别风控校验页（官方参考实现按 content-type 与正文前缀判断）。
func qwenworkResponseIsHTML(contentType string, raw []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	head := raw
	if len(head) > 256 {
		head = head[:256]
	}
	prefix := strings.ToLower(strings.TrimSpace(string(head)))
	return strings.HasPrefix(prefix, "<!doctype html") || strings.HasPrefix(prefix, "<html")
}

type qwenworkMaasSession struct {
	Binding      string
	AccessToken  string
	BaseURL      string
	SessionID    string
	ExpiresAtMs  int64
	TtlMs        int64
	RetryAfterMs int64
}

func qwenworkDesktopPlatform() string {
	switch goruntime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return "linux"
	}
}

func qwenworkDesktopArch() string {
	if goruntime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

func qwenworkDesktopHeaders(token string) http.Header {
	h := http.Header{}
	h.Set("User-Agent", qwenworkMaasUserAgent)
	h.Set("Accept", "application/json")
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-QwenWork-Version", qwenworkMaasVersion)
	h.Set("X-QwenWork-Release-Version", qwenworkMaasRelease)
	h.Set("X-QwenWork-Build", qwenworkMaasBuild)
	h.Set("X-QwenWork-Platform", qwenworkDesktopPlatform())
	h.Set("X-QwenWork-Arch", qwenworkDesktopArch())
	h.Set("X-QwenWork-Channel", "stable")
	h.Set("X-QwenWork-App-Mode", "standard")
	return h
}

func qwenworkDesktopDeviceType() string {
	switch goruntime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "macos"
	default:
		return "linux"
	}
}

// qwenworkMaasTurnHeaders 官方推理请求的回合归属头：x-mm-* 与 app-mode。
func qwenworkMaasTurnHeaders(h http.Header) {
	h.Set("x-mm-client-request-source", "qwenwork_desktop")
	h.Set("x-mm-device-type", qwenworkDesktopDeviceType())
	h.Set("x-mm-client-request-id", uuid.NewString())
	h.Set("x-mm-client-trace-id", strings.ReplaceAll(uuid.NewString(), "-", ""))
	h.Set("x-qwenwork-app-mode", "standard")
}

// qwenworkFetchChatModes 读取桌面模型目录（Bearer OAuth 凭据 + 桌面身份头）。
func (q *QwenWork) qwenworkFetchChatModes(ctx context.Context, c Credential) (map[string]any, error) {
	resp, err := request(ctx, q.HTTP, "GET", q.base(qwenworkIntl.Target)+qwenworkChatModesPath, nil, qwenworkDesktopHeaders(c.AccessToken))
	if err != nil {
		return nil, qwenworkRequestError(qwenworkIntl, err)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if qwenworkResponseIsHTML(resp.Header.Get("Content-Type"), raw) {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公桌面模型目录返回了校验页面而非 JSON，请检查客户端标识或网络环境"}
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公桌面模型目录未返回有效 JSON 对象"}
	}
	if err := qwenworkEnvelopeError(qwenworkIntl, root); err != nil {
		return nil, err
	}
	return root, nil
}

func qwenworkValidLabel(label string) bool {
	if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return false
	}
	for i := 0; i < len(label); i++ {
		b := label[i]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' {
			continue
		}
		return false
	}
	return true
}

func qwenworkNormalizeMaasFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "openai", "openai/chat-completions", "chat":
		return "openai/chat-completions"
	case "anthropic", "anthropic/messages", "messages":
		return "anthropic/messages"
	case "openai_responses", "openai/responses", "responses":
		return "openai/responses"
	}
	return ""
}

type qwenworkMaasRoute struct {
	Format    string
	Upstream  string
	Context   int64
	MaxOutput int64
}

func qwenworkResolveMaasRoute(row map[string]any, key string) (qwenworkMaasRoute, bool) {
	if execution := object(row["execution"]); execution != nil {
		if routes := object(execution["routes"]); routes != nil {
			preferred := qwenworkText(row, "harness")
			names := make([]string, 0, len(routes))
			for name := range routes {
				names = append(names, name)
			}
			sort.Strings(names)
			var fallback *qwenworkMaasRoute
			for _, name := range names {
				route := object(routes[name])
				if route == nil || route["enabled"] == false || route["enable"] == false {
					continue
				}
				harness := strings.ToLower(strings.TrimSpace(name))
				if harness == "qoder-cli" || harness == "cc" || harness == "qo" {
					continue
				}
				format := qwenworkNormalizeMaasFormat(qwenworkText(route, "apiProtocol", "api_protocol", "protocol", "format"))
				if format == "" {
					continue
				}
				upstream := qwenworkText(route, "modelId", "model_id", "model")
				if upstream == "" {
					upstream = key
				}
				var ctxWindow, maxOut int64
				if limits := object(route["limits"]); limits != nil {
					if n, ok := qwenworkInt(limits["contextWindow"]); ok && n > 0 {
						ctxWindow = n
					} else if n, ok := qwenworkInt(limits["context_window"]); ok && n > 0 {
						ctxWindow = n
					}
					if n, ok := qwenworkInt(limits["maxOutputTokens"]); ok && n > 0 {
						maxOut = n
					} else if n, ok := qwenworkInt(limits["max_output_tokens"]); ok && n > 0 {
						maxOut = n
					}
				}
				candidate := qwenworkMaasRoute{Format: format, Upstream: upstream, Context: ctxWindow, MaxOutput: maxOut}
				if preferred != "" && strings.EqualFold(preferred, name) {
					return candidate, true
				}
				if fallback == nil {
					c := candidate
					fallback = &c
				}
			}
			if fallback != nil {
				return *fallback, true
			}
			return qwenworkMaasRoute{}, false
		}
	}
	harness := strings.ToLower(strings.TrimSpace(qwenworkText(row, "harness")))
	if harness == "qoder-cli" || harness == "cc" || harness == "qo" {
		return qwenworkMaasRoute{}, false
	}
	if harness == "" && strings.HasPrefix(key, "qwork-") {
		return qwenworkMaasRoute{}, false
	}
	format := qwenworkNormalizeMaasFormat(qwenworkText(row, "protocol", "default_protocol", "format"))
	if format == "" {
		return qwenworkMaasRoute{}, false
	}
	upstream := qwenworkText(row, "model_id", "modelId")
	if upstream == "" {
		upstream = key
	}
	return qwenworkMaasRoute{Format: format, Upstream: upstream}, true
}

func qwenworkModeDisplayName(row map[string]any, key string) string {
	if direct := qwenworkText(row, "display_name", "displayName", "name"); direct != "" {
		return direct
	}
	i18n := object(row["i18n"])
	names := object(i18n["display_name"])
	if names == nil {
		names = object(i18n["displayName"])
	}
	if names != nil {
		for _, lang := range []string{"en", "zh-CN", "zh", "zh-HK", "zh-TW", "ja", "pt-BR"} {
			if s, ok := names[lang].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		langs := make([]string, 0, len(names))
		for lang := range names {
			langs = append(langs, lang)
		}
		sort.Strings(langs)
		for _, lang := range langs {
			if s, ok := names[lang].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return key
}

func qwenworkGenericTierLabel(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "standard", "pro", "flagship", "auto", "标准", "高级", "旗舰":
		return true
	}
	return false
}

// qwenworkModeDescription 取 chat-modes 的模型说明（i18n 优先，缺省回落直填字段）。
func qwenworkModeDescription(row map[string]any) (string, string) {
	zh := qwenworkText(row, "description")
	en := qwenworkText(row, "description_en", "descriptionEn")
	i18n := object(row["i18n"])
	desc := object(i18n["description"])
	if desc == nil {
		desc = object(i18n["descriptionEn"])
	}
	if desc != nil {
		if v := qwenworkText(desc, "zh", "zh-CN"); v != "" && zh == "" {
			zh = v
		}
		if v := qwenworkText(desc, "en"); v != "" && en == "" {
			en = v
		}
	}
	if zh == "" {
		zh = en
	}
	return zh, en
}

// qwenworkModePromo 取 chat-modes 的营销标签（badges / promotion.badge 的 zh 与 en）。
func qwenworkModePromo(row map[string]any) (string, string) {
	labels := func(v any) (string, string) {
		obj := object(v)
		if obj == nil {
			return "", ""
		}
		return qwenworkText(obj, "zh", "zh-CN"), qwenworkText(obj, "en")
	}
	if badges, ok := row["badges"].([]any); ok {
		for _, b := range badges {
			badge := object(b)
			if badge == nil {
				continue
			}
			zh, en := labels(badge["labels"])
			if zh != "" || en != "" {
				return zh, en
			}
		}
	}
	if promo := object(row["promotion"]); promo != nil {
		if zh, en := labels(promo["badge"]); zh != "" || en != "" {
			return zh, en
		}
	}
	return "", ""
}

// qwenworkMaasEfforts 汇总 thinking_policy/thinking_config 声明的思考档位，按出现顺序去重（不区分大小写）。
func qwenworkMaasEfforts(row map[string]any) []any {
	var efforts []string
	push := func(raw string) {
		value := strings.TrimSpace(raw)
		if value == "" || len(value) > 64 || !qwenworkPrintable(value) {
			return
		}
		for _, existing := range efforts {
			if strings.EqualFold(existing, value) {
				return
			}
		}
		efforts = append(efforts, value)
	}
	if policy := object(row["thinking_policy"]); policy != nil {
		if levels := object(policy["levels"]); levels != nil {
			keys := make([]string, 0, len(levels))
			for k := range levels {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if spec := object(levels[k]); spec != nil {
					if e, ok := spec["effort"].(string); ok {
						push(e)
					}
				}
			}
		}
	}
	if tc := object(row["thinking_config"]); tc != nil {
		if enabled := object(tc["enabled"]); enabled != nil {
			if list := object(enabled["efforts"]); list != nil {
				keys := make([]string, 0, len(list))
				for k := range list {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					push(k)
				}
			}
		}
		for _, field := range []string{"efforts", "supported_efforts", "levels"} {
			if items, ok := tc[field].([]any); ok {
				for _, item := range items {
					if s, ok := item.(string); ok {
						push(s)
					}
				}
			}
		}
	}
	for _, field := range []string{"reasoning_efforts", "reasoningEfforts"} {
		if items, ok := row[field].([]any); ok {
			for _, item := range items {
				if s, ok := item.(string); ok {
					push(s)
				}
			}
		}
	}
	if len(efforts) == 0 {
		if tc := object(row["thinking_config"]); tc != nil {
			if e, ok := tc["effort"].(string); ok {
				push(e)
			}
		}
		if mp := object(row["model_params"]); mp != nil {
			if e, ok := mp["reasoning_effort"].(string); ok {
				push(e)
			}
		}
	}
	out := make([]any, 0, len(efforts))
	for _, e := range efforts {
		out = append(out, e)
	}
	return out
}

// qwenworkParseChatModes 解析桌面 chat-modes 的 catalog；仅保留 openai/chat-completions 格式。
func qwenworkParseChatModes(root map[string]any) ([]Model, error) {
	payload := qwenworkUnwrapData(root)
	rows, ok := payload["catalog"].([]any)
	if !ok {
		if scenes := object(payload["scenes"]); scenes != nil {
			rows, ok = scenes["qwork"].([]any)
		}
	}
	if !ok || len(rows) > 2048 {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公桌面模型目录缺少有效 catalog 列表"}
	}
	var models []Model
	var keys []string
	for _, rowAny := range rows {
		row := object(rowAny)
		if row == nil {
			continue
		}
		if row["enable"] == false || row["enabled"] == false {
			continue
		}
		key := qwenworkText(row, "key")
		if key == "" || len(key) > 256 || !qwenworkPrintable(key) || !qwenworkValidName(key) {
			continue
		}
		route, ok := qwenworkResolveMaasRoute(row, key)
		if !ok {
			continue
		}
		if route.Format != "openai/chat-completions" && route.Format != "anthropic/messages" {
			// openai/responses 格式缺少 OpenAI→Responses 请求转换，暂不接入。
			continue
		}
		if route.Upstream == "" || len(route.Upstream) > 256 || !qwenworkPrintable(route.Upstream) {
			continue
		}
		display := qwenworkModeDisplayName(row, key)
		if !qwenworkValidName(display) {
			continue
		}
		keyLower := strings.ToLower(key)
		if idx := slices.Index(keys, keyLower); idx >= 0 {
			if qwenworkGenericTierLabel(models[idx].Name) && !qwenworkGenericTierLabel(display) {
				models[idx].Name = display
			}
			continue
		}
		reasoning := truthy(row["is_reasoning"]) || truthy(row["isReasoning"]) || truthy(row["thinking_config"]) || truthy(row["thinking_policy"])
		vision := truthy(row["is_vl"]) || truthy(row["isVl"]) || truthy(row["vision"])
		declared := int64(0)
		hasDeclared := false
		if route.Context > 0 {
			declared, hasDeclared = route.Context, true
		} else if n, ok := qwenworkInt(row["max_input_tokens"]); ok && n > 0 {
			declared, hasDeclared = n, true
		} else if n, ok := qwenworkInt(row["default_context_window"]); ok && n > 0 {
			declared, hasDeclared = n, true
		}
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
		efforts := qwenworkMaasEfforts(row)
		native := map[string]any{
			"key": route.Upstream, "channel": "maas", "format": route.Format, "source": "chat_modes",
			"reasoning": reasoning, "is_reasoning": reasoning, "is_vl": vision, "supportsImages": vision,
			"max_input_tokens": current, "permissionKnown": row["enable"] != nil, "accountEnabled": true,
			"supportsReasoningEffort": len(efforts) > 0, "efforts": efforts, "isDefault": false,
			"default_effort": qwenworkRowDefaultEffort(row),
		}
		maxOut := route.MaxOutput
		if maxOut <= 0 {
			if n, ok := qwenworkInt(row["max_output_tokens"]); ok && n > 0 {
				maxOut = n
			} else if n, ok := qwenworkInt(row["maxOutputTokens"]); ok && n > 0 {
				maxOut = n
			}
		}
		if maxOut > 0 {
			native["maxOutputTokens"] = maxOut
		}
		if len(tiers) > 0 {
			native["tiers"] = tiers
		}
		descZh, descEn := qwenworkModeDescription(row)
		promoZh, promoEn := qwenworkModePromo(row)
		models = append(models, Model{
			ID: key, Name: display, Tools: true, Context: window,
			MaxOutput:         maxOut,
			SupportsReasoning: qwenworkReasoningFlag(row),
			Efforts:           qwenworkStringEfforts(efforts),
			DefaultEffort:     qwenworkRowDefaultEffort(row),
			Credits:           qwenworkPriceFactor(row),
			SupportsImages:    vision,
			Description:       descZh,
			DescriptionEn:     descEn,
			PromoLabel:        promoZh,
			PromoLabelEn:      promoEn,
			Native:            native,
		})
		keys = append(keys, keyLower)
	}
	return models, nil
}

// qwenworkMergeModels 合并 qwork 逻辑档与桌面 chat-modes 的真实 MaaS 模型，按 id/upstreamKey 去重。
func qwenworkMergeModels(qwork, maas []Model) []Model {
	merged := append([]Model{}, qwork...)
	seenIDs := map[string]bool{}
	seenKeys := map[string]bool{}
	for _, m := range merged {
		seenIDs[strings.ToLower(m.ID)] = true
		if k := text(object(m.Native)["key"]); k != "" {
			seenKeys[strings.ToLower(k)] = true
		}
	}
	for _, m := range maas {
		id := strings.ToLower(m.ID)
		key := strings.ToLower(text(object(m.Native)["key"]))
		if id == "" || seenIDs[id] || (key != "" && seenKeys[key]) {
			continue
		}
		seenIDs[id] = true
		if key != "" {
			seenKeys[key] = true
		}
		merged = append(merged, m)
	}
	return merged
}

// qwenworkNormalizeMaasBase 严格校验服务端签发的 base_url：仅允许 https://<单级子域>.qwenwork.ai（可带 /v1）。
func qwenworkNormalizeMaasBase(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	rest, ok := strings.CutPrefix(trimmed, "https://")
	if !ok {
		return "", &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发的服务地址不是有效 HTTPS 来源"}
	}
	if strings.ContainsAny(rest, "@?#\\:") || strings.ContainsFunc(rest, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发的服务地址包含非法字符或端口"}
	}
	host, path := rest, ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	if path != "" && path != "/v1" {
		return "", &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发的服务路径不在允许范围内"}
	}
	hostLower := strings.ToLower(host)
	sub, ok := strings.CutSuffix(hostLower, qwenworkMaasHostSuffix)
	if !ok {
		// 官方客户端同时存在 api9.qwenwork.cn 这类国内 MaaS 默认域。
		if cut, cn := strings.CutSuffix(hostLower, ".qwenwork.cn"); cn {
			sub, ok = cut, true
		}
	}
	if !ok || strings.Contains(sub, ".") || !qwenworkValidLabel(sub) {
		return "", &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发的服务域名不是合法单级子域"}
	}
	return "https://" + hostLower, nil
}

func qwenworkMaasFresh(s *qwenworkMaasSession, now int64) bool {
	if s.ExpiresAtMs == 0 {
		// 上游未给到期时间：官方客户端视为不轮换。
		return true
	}
	lead := int64(qwenworkMaasSlackMs)
	if s.TtlMs > 0 {
		lead = s.TtlMs / 2
	}
	return s.ExpiresAtMs-now > lead
}

// qwenworkMaasSession 获取 MaaS 临时会话：命中内存缓存则复用，否则经 /api/desktop-sessions 重新签发。
func (q *QwenWork) qwenworkMaasSession(ctx context.Context, c Credential, force bool, conversation string) (*qwenworkMaasSession, error) {
	binding := qwenworkBinding(qwenworkIntl, c)
	cacheKey := binding + "|" + conversation
	now := time.Now().UnixMilli()
	q.maasMu.Lock()
	cached := q.maas[cacheKey]
	q.maasMu.Unlock()
	if cached != nil && !force && qwenworkMaasFresh(cached, now) {
		out := *cached
		return &out, nil
	}
	if cached != nil && !force && cached.ExpiresAtMs > now {
		if now < cached.RetryAfterMs {
			out := *cached
			return &out, nil
		}
		// 未过期但临近失效：先尝试同一会话续签（/v1/access-tokens/exchange）；
		// 续签失败保留旧凭据并退避 30 秒，只有过期或 401 才重新签发。
		if exchanged, ok := q.qwenworkMaasExchange(ctx, cached); ok {
			q.maasMu.Lock()
			q.maas[cacheKey] = exchanged
			q.maasMu.Unlock()
			out := *exchanged
			return &out, nil
		}
		cached.RetryAfterMs = now + qwenworkMaasExchangeRetryMs
		out := *cached
		return &out, nil
	}
	requested := ""
	if cached != nil && force {
		// 强制重签时沿用原会话编号（官方参考实现保留同一会话）。
		if id := strings.TrimSpace(cached.SessionID); id != "" && len(id) <= 200 {
			requested = id
		}
	}
	if requested == "" {
		requested = strings.TrimSpace(conversation)
		if len(requested) > 200 {
			requested = ""
		}
	}
	if requested != "" {
		// 官方签发接口要求 session_id 必须是 UUID；非 UUID 的网关会话键不发送，由上游分配会话编号。
		if parsed, err := uuid.Parse(requested); err == nil {
			requested = parsed.String()
		} else {
			requested = ""
		}
	}
	headers := qwenworkDesktopHeaders(c.AccessToken)
	headers.Set("Content-Type", "application/json")
	mintBody := map[string]any{}
	if requested != "" {
		mintBody["session_id"] = requested
	}
	body, err := json.Marshal(mintBody)
	if err != nil {
		return nil, err
	}
	resp, err := request(ctx, q.HTTP, "POST", q.base(qwenworkIntl.Target)+qwenworkMaasSessionsPath, body, headers)
	if err != nil {
		return nil, qwenworkRequestError(qwenworkIntl, err)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if qwenworkResponseIsHTML(resp.Header.Get("Content-Type"), raw) {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发返回了校验页面而非 JSON，请检查客户端标识或网络环境"}
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发未返回有效 JSON 对象"}
	}
	if err := qwenworkEnvelopeError(qwenworkIntl, root); err != nil {
		return nil, err
	}
	data := qwenworkUnwrapData(root)
	access := strings.TrimSpace(text(data["access_token"]))
	if access == "" || len(access) > qwenworkMaxToken {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发响应缺少访问凭据"}
	}
	baseURL, err := qwenworkNormalizeMaasBase(text(data["base_url"]))
	if err != nil {
		return nil, err
	}
	if q.Base != "" {
		// 测试或自定义线路：Base 覆盖签发的推理地址。
		baseURL = q.Base
	}
	returnedID := strings.TrimSpace(text(data["session_id"]))
	if returnedID == "" {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发响应缺少会话编号"}
	}
	if requested != "" && !strings.EqualFold(returnedID, requested) {
		return nil, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 签发返回的会话编号与请求不一致"}
	}
	ttl, _ := qwenworkInt(data["ttl_ms"])
	if ttl <= 0 {
		ttl = 0
	}
	// 上游未给 expires_at_ms 时按官方客户端视为不轮换（ExpiresAtMs=0）。
	expires, _ := qwenworkInt(data["expires_at_ms"])
	if expires <= 0 {
		expires = qwenworkTimestamp(data["expires_at"])
	}
	if expires <= 0 {
		expires = 0
	}
	session := &qwenworkMaasSession{
		Binding: binding, AccessToken: access, BaseURL: baseURL, SessionID: returnedID,
		ExpiresAtMs: expires, TtlMs: ttl,
	}
	q.maasMu.Lock()
	if q.maas == nil {
		q.maas = map[string]*qwenworkMaasSession{}
	}
	q.maas[cacheKey] = session
	q.maasMu.Unlock()
	out := *session
	return &out, nil
}

// qwenworkMaasExchange 在会话未过期前续签同一 MaaS 会话；失败返回 false 由调用方重新签发。
func (q *QwenWork) qwenworkMaasExchange(ctx context.Context, current *qwenworkMaasSession) (*qwenworkMaasSession, bool) {
	if current == nil || current.TtlMs <= 0 {
		return nil, false
	}
	headers := http.Header{}
	headers.Set("User-Agent", qwenworkMaasUserAgent)
	headers.Set("Accept", "application/json")
	headers.Set("Content-Type", "application/json")
	headers.Set("Authorization", "Bearer "+current.AccessToken)
	body, err := json.Marshal(map[string]any{"ttl_ms": current.TtlMs})
	if err != nil {
		return nil, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := request(reqCtx, q.HTTP, "POST", current.BaseURL+qwenworkMaasExchangePath, body, headers)
	if err != nil {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if err != nil || qwenworkResponseIsHTML(resp.Header.Get("Content-Type"), raw) {
		return nil, false
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, false
	}
	data := qwenworkUnwrapData(value)
	access := strings.TrimSpace(text(data["access_token"]))
	if access == "" || len(access) > qwenworkMaxToken {
		return nil, false
	}
	expires := qwenworkTimestamp(data["expires_at"])
	if expires <= 0 {
		expires, _ = qwenworkInt(data["expires_at_ms"])
	}
	if expires <= 0 {
		return nil, false
	}
	next := *current
	next.AccessToken = access
	next.ExpiresAtMs = expires
	return &next, true
}

// qwenworkRefreshCredential 在 401 时借用执行上下文里的刷新回调，强制续期设备凭据（忽略本地未到期缓存）。
func qwenworkRefreshCredential(ctx context.Context, c Credential) (Credential, bool) {
	refresh, ok := ctx.Value(credentialRefreshKey{}).(credentialRefreshFunc)
	if ok {
		fresh, err := refresh(ctx, true, c.AccessToken)
		if err == nil && fresh.AccessToken != "" {
			return fresh, true
		}
		return c, false
	}
	legacy, ok := ctx.Value(credentialRefreshKey{}).(func(context.Context) (Credential, error))
	if !ok || legacy == nil {
		return c, false
	}
	fresh, err := legacy(ctx)
	if err != nil || fresh.AccessToken == "" {
		return c, false
	}
	return fresh, true
}

// qwenworkMaasChat 把 OpenAI 兼容请求转发到 MaaS 对应协议端点并转成 OpenAI 流式分片。
// anthropic/messages 格式的模型走 /v1/messages（复用内置 OpenAI↔Claude 转换器）；其余走 /v1/chat/completions。
func (q *QwenWork) qwenworkMaasChat(ctx context.Context, c Credential, model Model, raw []byte, conversation string, emit func(map[string]any) error) error {
	config := object(model.Native)
	format := text(config["format"])
	if format == "" {
		format = "openai/chat-completions"
	}
	anthropic := format == "anthropic/messages" || format == "anthropic" || format == "messages"
	if !anthropic && format != "openai/chat-completions" && format != "openai" && format != "chat" {
		return &Error{Status: 400, Code: "model_not_supported", Message: "千问办公国际 MaaS 该模型格式暂未支持：" + format}
	}
	upstream := text(config["key"])
	if upstream == "" {
		upstream = model.ID
	}
	body, err := qwenworkDecodeBody(raw)
	if err != nil {
		return err
	}
	body["model"] = upstream
	body["stream"] = true
	effort, reasoning, shapeErr := qwenworkMaasShape(body, config)
	if shapeErr != nil {
		return shapeErr
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if anthropic {
		payload = qwenworkTranslators.TranslateRequest(sdktranslator.FormatOpenAI, sdktranslator.FormatClaude, upstream, payload, true)
		if len(payload) == 0 {
			return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 请求转换失败"}
		}
		payload = qwenworkMaasAnthropicShape(payload, effort, reasoning, config)
	}
	turnKey := turnKeyFromContext(ctx)
	retried, refreshed := false, false
	for {
		session, err := q.qwenworkMaasSession(ctx, c, false, conversation)
		if err != nil {
			var upstreamErr *Error
			if errors.As(err, &upstreamErr) && (upstreamErr.Status == 401 || upstreamErr.Code == "qwenwork_auth_expired") && !refreshed {
				refreshed = true
				if fresh, ok := qwenworkRefreshCredential(ctx, c); ok {
					c = fresh
					if _, mintErr := q.qwenworkMaasSession(ctx, c, true, conversation); mintErr == nil {
						continue
					}
				}
			}
			return err
		}
		headers := http.Header{}
		headers.Set("User-Agent", qwenworkMaasUserAgent)
		headers.Set("Authorization", "Bearer "+session.AccessToken)
		headers.Set("Content-Type", "application/json")
		headers.Set("Accept", "text/event-stream")
		headers.Set("Accept-Encoding", "identity")
		headers.Set("Cache-Control", "no-cache")
		headers.Set("X-Session-Id", session.SessionID)
		qwenworkMaasTurnHeaders(headers)
		turnID := qwenworkTurnID(turnKey)
		headers.Set("x-mm-client-request-id", turnID)
		if turnKey != "" {
			// 同一对话轮内的模型调用共用回合编号与请求集（对齐官方客户端一次提问一个 turnId），
			// 上游按回合归并计费；无轮级键时保持旧行为（每次随机编号）。
			headers.Set("x-mm-request-set", qwenworkTurnRequestSetID(turnID))
			headers.Set("x-mm-client-trace-id", qwenworkTurnTraceID(turnID))
		}
		path := qwenworkMaasChatPath
		if anthropic {
			path = qwenworkMaasMessagesPath
			headers.Set("anthropic-version", "2023-06-01")
		}
		resp, err := request(ctx, q.HTTP, "POST", session.BaseURL+path, payload, headers)
		if err != nil {
			var upstreamErr *Error
			if errors.As(err, &upstreamErr) {
				log.Printf("qwenwork maas chat request failed: status=%d body=%s", upstreamErr.Status, logfmt.Truncate(compactJSON(upstreamErr.Body), 300))
			}
			if errors.As(err, &upstreamErr) && (upstreamErr.Status == 401 || upstreamErr.Code == "qwenwork_auth_expired") && !retried {
				retried = true
				if !refreshed {
					if fresh, ok := qwenworkRefreshCredential(ctx, c); ok {
						c = fresh
						refreshed = true
					}
				}
				if _, mintErr := q.qwenworkMaasSession(ctx, c, true, conversation); mintErr != nil {
					return mintErr
				}
				continue
			}
			return qwenworkRequestError(qwenworkIntl, err)
		}
		emitted, err := qwenworkMaasConsume(ctx, resp, anthropic, upstream, emit)
		if err == nil {
			// MaaS 流只带 token 用量，成功后再按回合编号回查单轮扣费，以内部 usage 帧交给 requestMeter；
			// 上游按轮账单延迟入账时登记后台轮询，响应结束后由执行层补记积分。
			credit, state := q.qwenworkTurnCreditOnce(ctx, c, session.SessionID, turnID)
			switch state {
			case qwenworkTurnCreditSettled:
				// 按轮账单是整轮累计值：同轮多次调用只计入新增部分（按账号会话+回合隔离，换号不串账）。
				if delta, ok := q.qwenworkCreditDelta(session.SessionID+"\x00"+turnID, credit); ok {
					if emitErr := emit(map[string]any{"usage": map[string]any{"credits": delta}}); emitErr != nil {
						return emitErr
					}
				}
			case qwenworkTurnCreditPending:
				if slot := lateCreditFromContext(ctx); slot != nil {
					sessionID := session.SessionID
					slot.poll = func(pollCtx context.Context) (float64, bool) {
						total, ok := q.qwenworkTurnCreditPoll(pollCtx, c, sessionID, turnID)
						if !ok {
							return 0, false
						}
						return q.qwenworkCreditDelta(sessionID+"\x00"+turnID, total)
					}
				}
			}
		}
		if err != nil && !emitted && !retried {
			var upstreamErr *Error
			if errors.As(err, &upstreamErr) && (upstreamErr.Status == 401 || upstreamErr.Code == "qwenwork_auth_expired") {
				retried = true
				if !refreshed {
					if fresh, ok := qwenworkRefreshCredential(ctx, c); ok {
						c = fresh
						refreshed = true
					}
				}
				if _, mintErr := q.qwenworkMaasSession(ctx, c, true, conversation); mintErr != nil {
					return mintErr
				}
				continue
			}
		}
		return err
	}
}

// qwenworkMaasConsume 透传 OpenAI Chat Completions 流；anthropic/messages 格式先经转换器翻回 OpenAI 分片。
// 返回是否已向下游输出过内容：已输出后不得重试或重放。
func qwenworkMaasConsume(ctx context.Context, resp *http.Response, anthropic bool, modelName string, emit func(map[string]any) error) (bool, error) {
	defer resp.Body.Close()
	status := resp.StatusCode
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if status < 200 || status >= 300 || strings.Contains(contentType, "json") || strings.Contains(contentType, "html") {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if qwenworkResponseIsHTML(contentType, raw) {
			return false, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 对话返回了校验页面而非模型流，请检查客户端标识或网络环境"}
		}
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
		err := qwenworkFailure(qwenworkIntl, status, body)
		if err.RetryAfter <= 0 {
			err.RetryAfter = parseRetryAfterHeader(resp.Header.Get("retry-after"))
		}
		log.Printf("qwenwork maas chat failed: status=%d body=%s", status, logfmt.Truncate(string(raw), 300))
		return false, err
	}
	emitted := false
	seen := map[int64]bool{}
	finished := map[int64]bool{}
	allFinished := func() bool {
		if len(seen) == 0 {
			return false
		}
		for idx := range seen {
			if !finished[idx] {
				return false
			}
		}
		return true
	}
	anthropicStarted, anthropicStop := false, false
	var param any
	var claudeReq, origReq []byte
	err := scanSSE(ctx, resp.Body, func(event string, root map[string]any) error {
		if event == "done" {
			return nil
		}
		if root == nil {
			return nil
		}
		if root["error"] != nil || text(root["type"]) == "error" {
			st := 502
			if e := object(root["error"]); e != nil {
				if n, ok := qwenworkInt(e["status"]); ok && n >= 400 && n < 600 {
					st = int(n)
				}
			}
			if n, ok := qwenworkInt(root["status"]); ok && n >= 400 && n < 600 {
				st = int(n)
			}
			return qwenworkFailure(qwenworkIntl, st, root)
		}
		if anthropic {
			kind := text(root["type"])
			switch kind {
			case "message_start":
				anthropicStarted = true
			case "message_delta":
				if text(object(root["delta"])["stop_reason"]) != "" {
					anthropicStop = true
				}
			case "message_stop":
				if !anthropicStarted || !anthropicStop {
					return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS Messages 流缺少完整开始或结束事件"}
				}
			}
			rawEvent, _ := json.Marshal(root)
			line := append([]byte("data: "), rawEvent...)
			for _, out := range qwenworkTranslators.TranslateStream(ctx, sdktranslator.FormatClaude, sdktranslator.FormatOpenAI, modelName, origReq, claudeReq, line, &param) {
				out = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(out), []byte("data:")))
				if len(out) == 0 || string(out) == "[DONE]" {
					continue
				}
				var frame map[string]any
				if json.Unmarshal(out, &frame) != nil {
					continue
				}
				if choices, ok := frame["choices"].([]any); ok {
					for i, choiceAny := range choices {
						choice := object(choiceAny)
						if choice == nil {
							continue
						}
						index := int64(i)
						if n, ok := qwenworkInt(choice["index"]); ok {
							index = n
						}
						seen[index] = true
						if reason := text(choice["finish_reason"]); reason != "" {
							finished[index] = true
						}
					}
				}
				if err := emit(frame); err != nil {
					return err
				}
				emitted = true
			}
			if kind == "message_stop" {
				return errSSEDone
			}
			return nil
		}
		choices, hasChoices := root["choices"].([]any)
		if !hasChoices {
			if object(root["usage"]) == nil {
				return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 响应缺少 choices"}
			}
		} else {
			for i, choiceAny := range choices {
				choice := object(choiceAny)
				if choice == nil {
					continue
				}
				index := int64(i)
				if n, ok := qwenworkInt(choice["index"]); ok {
					index = n
				}
				seen[index] = true
				if reason := text(choice["finish_reason"]); reason != "" {
					if reason == "content_filter" {
						return &Error{Status: 400, Code: "content_filter", Message: "千问办公拒绝了当前内容或请求参数"}
					}
					finished[index] = true
				}
			}
		}
		if err := emit(root); err != nil {
			return err
		}
		emitted = true
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "缺少完成事件") {
			if anthropic {
				if anthropicStarted && anthropicStop && emitted {
					return emitted, nil
				}
			} else if allFinished() {
				return emitted, nil
			}
		}
		return emitted, err
	}
	if anthropic {
		if !anthropicStarted || !anthropicStop {
			return emitted, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS Messages 流缺少完整开始或结束事件"}
		}
		return emitted, nil
	}
	if !allFinished() {
		return emitted, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 MaaS 响应结束但缺少完整结束原因，未伪造成功"}
	}
	return emitted, nil
}
