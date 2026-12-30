// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

// qwenworkIntlWallets 读取官方网关的 account.getUserWallets（GET /api/v1/adapter/user/wallets）。
// 与官方桌面客户端 2.1.0 对齐：只访问网关适配层，不请求 qwenwork.ai 站点 Web 接口（/user/v2/*）。
// 优先取 active_wallets.wallets 的逐批余额与到期时间；批次缺失时退回 daily／monthly／longterm 分池合计。
func (q *QwenWork) qwenworkIntlWallets(ctx context.Context, target string, ed qwenworkEdition, c Credential) ([]QuotaPackage, bool) {
	resp, err := request(ctx, q.HTTP, "GET", q.base(target)+qwenworkWalletsPath, nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return nil, false
	}
	root, err := decodeResponse(resp)
	if err != nil || qwenworkEnvelopeError(ed, root) != nil {
		return nil, false
	}
	data := qwenworkUnwrapData(root)
	var out []QuotaPackage
	if active := object(data["active_wallets"]); active != nil {
		if items, ok := active["wallets"].([]any); ok {
			for _, raw := range items {
				item := object(raw)
				if item == nil {
					continue
				}
				balance, ok := qwenworkWalletBalance(item)
				if !ok {
					continue
				}
				name := qwenworkText(item, "source", "credit_name", "wallet_type", "type")
				if name == "" {
					name = "积分"
				}
				b := balance
				out = append(out, QuotaPackage{
					Name:       name,
					Unit:       "credits",
					Total:      &b,
					StartsAt:   qwenworkWalletTime(item, "valid_from"),
					EndsAt:     qwenworkWalletTime(item, "valid_to"),
					Lifecycle:  "active",
					PeriodType: qwenworkText(item, "period_type", "periodType"),
					Source:     qwenworkText(item, "source"),
				})
			}
		}
	}
	if len(out) == 0 {
		for _, bucket := range []struct{ key, name, period string }{
			{"daily_credits", "每日积分", "daily_credits"},
			{"monthly_credits", "每月积分", "monthly_credits"},
			{"longterm_credits", "长期积分", "longterm_credits"},
		} {
			entry := object(data[bucket.key])
			if entry == nil {
				continue
			}
			balance, ok := qwenworkFloat(entry["total_balance"])
			if !ok {
				balance, ok = qwenworkFloat(entry["totalBalance"])
			}
			if !ok {
				continue
			}
			b := balance
			out = append(out, QuotaPackage{
				Name:       bucket.name,
				Unit:       "credits",
				Total:      &b,
				EndsAt:     qwenworkWalletTime(entry, "valid_to"),
				Lifecycle:  "active",
				PeriodType: bucket.period,
			})
		}
	}
	return out, true
}

// qwenworkWalletBalance 余额字段可能是字符串且可为负；解析失败时退回数字类型解析。
func qwenworkWalletBalance(item map[string]any) (float64, bool) {
	if f, err := strconv.ParseFloat(strings.TrimSpace(qwenworkText(item, "balance")), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	return qwenworkFloat(item["balance"])
}

// qwenworkWalletTime 解析 RFC3339 有效期字段；缺失或格式不符按零时间处理。
func qwenworkWalletTime(item map[string]any, key string) time.Time {
	t, err := time.Parse(time.RFC3339, qwenworkText(item, key))
	if err != nil {
		return time.Time{}
	}
	return t
}
