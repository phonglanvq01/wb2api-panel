// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package pool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yreidev/workbuddy2api-panel/internal/auth"
)

// TestRemoveBatchPersistsOnce 批量移除只落盘一次且结果与逐个 Remove 一致。
func TestRemoveBatchPersistsOnce(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "state.json")
	p := New(fp)
	for _, uid := range []string{"u1", "u2", "u3"} {
		p.Add(&auth.Auth{UID: uid})
	}
	p.Flush()
	removed := p.RemoveBatch([]string{"u1", "u2", "nope", "u1"})
	if len(removed) != 2 {
		t.Fatalf("RemoveBatch 应移除 2 个: %v", removed)
	}
	if _, ok := p.Status("u1"); ok {
		t.Fatal("u1 应出池")
	}
	if _, ok := p.Status("u3"); !ok {
		t.Fatal("u3 不应被移除")
	}
	raw, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var sf stateFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		t.Fatal(err)
	}
	if _, ok := sf.Accounts["u1"]; ok {
		t.Fatalf("state.json 不应包含已删账号: %s", raw)
	}
	if _, ok := sf.Accounts["u3"]; !ok {
		t.Fatalf("state.json 应保留 u3: %s", raw)
	}
	if got := p.RemoveBatch(nil); got != nil {
		t.Fatalf("空列表应返回 nil: %v", got)
	}
}

// TestInTopTierMatchesFullScan priority 非 0 与全 0 两种池下，InTopTier 结果与旧的整池候选口径一致。
func TestInTopTierMatchesFullScan(t *testing.T) {
	p := New("")
	for _, uid := range []string{"a1", "a2", "b1"} {
		p.Add(&auth.Auth{UID: uid})
	}
	// 全 0 优先级：所有可服务号都在最高层。
	if !p.InTopTier("a1", "", "", nil) || !p.InTopTier("b1", "", "", nil) {
		t.Fatal("全 0 优先级时所有号都应算最高层")
	}
	p.SetPriority("b1", 1)
	if !p.InTopTier("a1", "", "", nil) || p.InTopTier("b1", "", "", nil) {
		t.Fatal("b1 优先级更低，不应在最高层")
	}
	skip := map[string]bool{"a1": true, "a2": true}
	if !p.InTopTier("b1", "", "", skip) {
		t.Fatal("最高层都被 skip 时应轮到 b1")
	}
	p.SetPriority("b1", 0)
	if p.nonZeroPriority != 0 {
		t.Fatalf("恢复 0 后 nonZeroPriority 应归零，got %d", p.nonZeroPriority)
	}
}
