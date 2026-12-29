// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package session

import (
	"testing"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/redisstore"
)

// TestResolveCheckAvailableFastPath 注入 CheckAvailable 后，已绑定会话的快路径只问这一个号，
// 不再为每次请求调用 AvailableForModel/SnapshotAvailable（整池候选列表）。
func TestResolveCheckAvailableFastPath(t *testing.T) {
	availCalls := 0
	checkCalls := 0
	avail := map[string]bool{"a1": true, "a2": true}
	r := New(Config{
		TTL:   time.Minute,
		Store: redisstore.Noop{},
		AvailableForModel: func(model, realm string, _ map[string]bool) []string {
			availCalls++
			out := make([]string, 0, len(avail))
			for uid, ok := range avail {
				if ok {
					out = append(out, uid)
				}
			}
			return out
		},
		CheckAvailable: func(uid, model, realm string, _ map[string]bool) bool {
			checkCalls++
			return avail[uid]
		},
	})
	r.Bind("k", "a1")
	got, ok := r.ResolveForModel("k", "m", "", nil)
	if !ok || got != "a1" {
		t.Fatalf("Resolve = %q/%v，应为 a1/true", got, ok)
	}
	if availCalls != 0 || checkCalls != 1 {
		t.Fatalf("快路径应只调 CheckAvailable 一次: avail=%d check=%d", availCalls, checkCalls)
	}
	// 绑定号不可用 → 回落慢路径（此时会建整池候选）。
	avail["a1"] = false
	got, ok = r.ResolveForModel("k", "m", "", nil)
	if !ok || got != "a2" {
		t.Fatalf("绑定号失效后应重新分配到 a2: got=%q ok=%v", got, ok)
	}
	if availCalls == 0 {
		t.Fatal("慢路径应走 AvailableForModel 重建候选")
	}
}
