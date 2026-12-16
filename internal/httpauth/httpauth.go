// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// Package httpauth 网关与面板共用的 Bearer 鉴权原语。
//
// 单独成包的原因：server（/v1/*、/status）与 panel（/panel/api/*）两处鉴权
// 必须完全同口径——此前各自复制了一份"字符串直接比较"的实现，既容易漂移，
// 又都带计时侧信道。统一到这里后，口径只有一份，且天然常量时间比较。
package httpauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

// bearerPrefix 认证方案前缀（大小写敏感，与 HTTP 规范及既有实现一致）。
const bearerPrefix = "Bearer "

// VerifyBearer 校验请求头是否携带正确的 Bearer 密钥。
//
// key 为空表示"未启用鉴权"，恒返回 true（调用方据此放行）。
// 比较用 SHA-256 摘要 + subtle.ConstantTimeCompare：
//   - 常量时间，不因前缀匹配长度而泄露信息；
//   - 先摘要再比较，长度差异被吸收进摘要（不会因长度不同提前返回）；
//   - 摘要本身不可逆，即便有侧信道也拿不到密钥原文。
func VerifyBearer(r *http.Request, key string) bool {
	if key == "" {
		return true
	}
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, bearerPrefix) {
		// 缺头/方案不对：仍走一次摘要比较，保持耗时形状一致。
		subtle.ConstantTimeCompare(digest(""), digest(key))
		return false
	}
	tok := authz[len(bearerPrefix):]
	return subtle.ConstantTimeCompare(digest(tok), digest(key)) == 1
}

// Token 取出请求带的密钥：Authorization: Bearer <密钥>；xAPIKey 为 true 时，没带 Authorization 头
// 再认 x-api-key（Anthropic SDK 的默认头，Claude Code 设 ANTHROPIC_API_KEY 时只发它）。带了
// Authorization 却不是 Bearer 时当作没带密钥，不再看 x-api-key。
func Token(r *http.Request, xAPIKey bool) string {
	authz := r.Header.Get("Authorization")
	if authz == "" {
		if xAPIKey {
			return r.Header.Get("X-Api-Key")
		}
		return ""
	}
	if !strings.HasPrefix(authz, bearerPrefix) {
		return ""
	}
	return authz[len(bearerPrefix):]
}

// Equal 常量时间比较两个密钥，口径同 VerifyBearer（先摘要再比较）。
func Equal(a, b string) bool {
	return subtle.ConstantTimeCompare(digest(a), digest(b)) == 1
}

// digest 返回 s 的 SHA-256（定长 32 字节，供常量时间比较）。
func digest(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// HashKey 返回密钥的 SHA-256 十六进制摘要（小写），供 config.json 的 api_key_hash 使用。
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// NormalizeHash 校验并归一化 api_key_hash：接受 64 位十六进制，可带 sha256: 前缀，返回不带前缀的小写值。
func NormalizeHash(hash string) (string, bool) {
	h := strings.TrimSpace(strings.ToLower(hash))
	h = strings.TrimPrefix(h, "sha256:")
	if len(h) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(h); err != nil {
		return "", false
	}
	return h, true
}

// EqualHash 常量时间比较明文密钥与 api_key_hash。
func EqualHash(key, hash string) bool {
	h, ok := NormalizeHash(hash)
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(HashKey(key)), []byte(h)) == 1
}

// VerifyTokenAny 校验明文 token：key 或 hash 任一匹配即通过；两者都为空表示未启用鉴权。
func VerifyTokenAny(tok, key, hash string) bool {
	if key == "" && hash == "" {
		return true
	}
	ok := false
	if key != "" {
		ok = subtle.ConstantTimeCompare(digest(tok), digest(key)) == 1
	}
	if !ok && hash != "" {
		if h, valid := NormalizeHash(hash); valid {
			ok = subtle.ConstantTimeCompare([]byte(HashKey(tok)), []byte(h)) == 1
		}
	}
	return ok
}

// VerifyBearerAny 校验 Bearer 头：key 或 hash 任一匹配即通过；两者都为空表示未启用鉴权。
func VerifyBearerAny(r *http.Request, key, hash string) bool {
	if key == "" && hash == "" {
		return true
	}
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, bearerPrefix) {
		VerifyTokenAny("", key, hash)
		return false
	}
	return VerifyTokenAny(authz[len(bearerPrefix):], key, hash)
}
