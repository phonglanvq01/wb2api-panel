// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/google/uuid"
	"github.com/yreidev/workbuddy2api-panel/internal/usage"
)

// qwenworkTurnID 按对话轮键派生确定性的回合编号（x-mm-client-request-id）。
// 官方客户端一次用户提问只生成一个 turnId，工具循环内的多次模型调用共用它，
// 上游按 x-mm-client-request-id 把整轮归并成一条计费记录；网关在能派生轮级键时同样派生，
// 没有轮级键则回退每次新的随机编号（保持旧行为）。
func qwenworkTurnID(turnKey string) string {
	if turnKey == "" {
		return uuid.NewString()
	}
	sum := sha256.Sum256([]byte("wb2api-qwenwork-turn:" + turnKey))
	return qwenworkUUIDShape(hex.EncodeToString(sum[:16]))
}

// qwenworkTurnRequestSetID 轮级请求集编号（x-mm-request-set），与回合编号同源、轮内共享。
func qwenworkTurnRequestSetID(turnID string) string {
	sum := sha256.Sum256([]byte("wb2api-qwenwork-request-set:" + turnID))
	return qwenworkUUIDShape(hex.EncodeToString(sum[:16]))
}

// qwenworkTurnTraceID 轮级链路编号（x-mm-client-trace-id），32 位十六进制、轮内共享。
func qwenworkTurnTraceID(turnID string) string {
	sum := sha256.Sum256([]byte("wb2api-qwenwork-trace:" + turnID))
	return hex.EncodeToString(sum[:16])
}

// qwenworkUUIDShape 把 32 位十六进制格式化成 v4 形状（版本位 4、变体位 8），与客户端 randomUUID 同形。
func qwenworkUUIDShape(h string) string {
	return h[0:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:32]
}

// qwenworkTurnCreditEntry 某回合已计入到请求记录的累计积分。
type qwenworkTurnCreditEntry struct {
	Total float64
	At    time.Time
}

// qwenworkCreditDelta 把按轮账单的累计积分换算成本次增量：同一回合内多次模型调用共用
// 一个回合编号，账单金额是整轮累计值，若每次都按累计值记账会重复扣费。
// 首次把累计值全部计入；之后只计入新增部分；累计值未增长时返回 ok=false。
func (q *QwenWork) qwenworkCreditDelta(turnID string, total float64) (float64, bool) {
	if turnID == "" || total <= 0 {
		return 0, false
	}
	total = usage.NormalizeCredit(total)
	q.turnCreditMu.Lock()
	defer q.turnCreditMu.Unlock()
	if q.turnCredits == nil {
		q.turnCredits = map[string]qwenworkTurnCreditEntry{}
	}
	now := time.Now()
	prev := 0.0
	if entry, ok := q.turnCredits[turnID]; ok {
		prev = entry.Total
	}
	if total <= prev {
		return 0, false
	}
	delta := usage.NormalizeCredit(total - prev)
	q.turnCredits[turnID] = qwenworkTurnCreditEntry{Total: total, At: now}
	// 回合记账只在内存短期保留：超过 1 小时旧条目清理，避免长期运行无界增长。
	if len(q.turnCredits) > 512 {
		for id, entry := range q.turnCredits {
			if now.Sub(entry.At) > time.Hour {
				delete(q.turnCredits, id)
			}
		}
	}
	return delta, delta > 0
}
