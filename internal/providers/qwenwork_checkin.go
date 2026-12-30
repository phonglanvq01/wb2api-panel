// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"errors"
	"net/http"
)

// Checkin 对齐千问办公国际版客户端的每日免费积分领取：无请求体 POST 网关 claim 接口；
// 官方客户端按 should_show 与 credits 判断是否新领取，今日无可领通知时接口直接返回纯文本 404。
func (q *QwenWork) Checkin(ctx context.Context, target string, c Credential, _ string) (CheckinStatus, error) {
	ed := qwenworkEditionFor(target)
	if !ed.Intl {
		return CheckinStatus{}, ErrCheckinUnsupported
	}
	headers := qwenworkGatewayHeaders(ed, c.AccessToken)
	resp, err := request(ctx, q.HTTP, "POST", q.base(target)+qwenworkDailyClaimPath, nil, headers)
	if err != nil {
		var upstreamErr *Error
		if errors.As(err, &upstreamErr) {
			switch upstreamErr.Status {
			case http.StatusNotFound:
				return CheckinStatus{Status: CheckinAlready, Message: "今日没有可领取的每日免费积分"}, nil
			case http.StatusUnauthorized, http.StatusForbidden:
				return CheckinStatus{}, qwenworkAccountError(ed, err)
			}
		}
		return CheckinStatus{}, err
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return CheckinStatus{}, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return CheckinStatus{}, err
	}
	data := qwenworkUnwrapData(root)
	credits, _ := qwenworkInt(data["credits"])
	shouldShow, _ := data["should_show"].(bool)
	if credits > 0 {
		value := float64(credits)
		if shouldShow {
			return CheckinStatus{Status: CheckinClaimed, Credits: &value, Unit: "credits", Message: "签到成功"}, nil
		}
		return CheckinStatus{Status: CheckinAlready, Credits: &value, Unit: "credits", Message: "今日已签到"}, nil
	}
	return CheckinStatus{Status: CheckinAlready, Message: "今日没有可领取的每日免费积分"}, nil
}
