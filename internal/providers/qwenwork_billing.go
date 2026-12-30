// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// qwenworkTurnCreditState 单次按轮账单查询的结果：已结算、上游尚未结算（可稍后重试）或无法确认。
type qwenworkTurnCreditState int

const (
	qwenworkTurnCreditPending qwenworkTurnCreditState = iota
	qwenworkTurnCreditSettled
	qwenworkTurnCreditUnavailable
)

// qwenworkTurnCreditOnce 查询一次国际站点单轮对话的按轮账单。MaaS 对话流只带 token 用量、不含积分金额，
// 需在对话结束后按会话编号与回合编号回查（Web-parity 接口）；上游未结算时返回 404 或金额为 0。
// 已结算返回正数积分；未结算返回 pending；鉴权/格式不符等返回 unavailable。
func (q *QwenWork) qwenworkTurnCreditOnce(ctx context.Context, c Credential, sessionID, turnID string) (float64, qwenworkTurnCreditState) {
	if sessionID == "" || turnID == "" {
		return 0, qwenworkTurnCreditUnavailable
	}
	endpoint := q.site() + qwenworkSiteBillingPath + "/" + url.PathEscape(sessionID) + "/turns/" + url.PathEscape(turnID) + "/details"
	resp, err := request(ctx, q.HTTP, "GET", endpoint, nil, qwenworkSiteHeaders(c.AccessToken))
	if err != nil {
		var upstreamErr *Error
		if errors.As(err, &upstreamErr) && upstreamErr.Status == http.StatusNotFound {
			return 0, qwenworkTurnCreditPending
		}
		return 0, qwenworkTurnCreditUnavailable
	}
	root, err := decodeResponse(resp)
	if err != nil || root == nil {
		return 0, qwenworkTurnCreditUnavailable
	}
	if text(root["code"]) != "ok" {
		return 0, qwenworkTurnCreditUnavailable
	}
	data := qwenworkUnwrapData(root)
	if text(data["session_id"]) != sessionID || text(data["turn_id"]) != turnID {
		return 0, qwenworkTurnCreditUnavailable
	}
	amount, ok := qwenworkBillingAmount(data["transaction_amount"])
	if !ok {
		return 0, qwenworkTurnCreditUnavailable
	}
	if amount < 0 {
		return -amount, qwenworkTurnCreditSettled
	}
	return 0, qwenworkTurnCreditPending
}

// qwenworkTurnCreditPoll 上游按轮账单延迟入账（实测流结束后约 2 秒才结算）：按退避轮询到结算、
// 确认无法查询或 ctx 结束。供响应结束后在后台补记积分。
func (q *QwenWork) qwenworkTurnCreditPoll(ctx context.Context, c Credential, sessionID, turnID string) (float64, bool) {
	delay := qwenworkBillingRetryWait
	for {
		if waitErr := qwenworkPollWait(ctx, delay); waitErr != nil {
			return 0, false
		}
		credit, state := q.qwenworkTurnCreditOnce(ctx, c, sessionID, turnID)
		switch state {
		case qwenworkTurnCreditSettled:
			return credit, true
		case qwenworkTurnCreditUnavailable:
			return 0, false
		}
		if delay *= 2; delay > 2*time.Second {
			delay = 2 * time.Second
		}
	}
}

// qwenworkBillingAmount 解析按轮账单的 transaction_amount：上游以字符串返回负数（如 "-0.123"），
// 兼容 JSON 数字写法；无法解析或非有限数时视为未结算。
func qwenworkBillingAmount(v any) (float64, bool) {
	switch n := v.(type) {
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}
