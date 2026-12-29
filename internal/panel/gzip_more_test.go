// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"testing"

	"github.com/yreidev/workbuddy2api-panel/internal/pool"
)

// TestPanelAPIGzip 面板 API 按 Accept-Encoding 压缩大响应；小响应不压；不带请求头时行为不变。
func TestPanelAPIGzip(t *testing.T) {
	p, _ := newPanelFor(t, Config{Pool: pool.New("")})
	for i := 0; i < 50; i++ {
		p.cfg.Pool.Add(taskTestAuth("u"+string(rune('a'+i%26))+string(rune('0'+i/26)), "号"))
	}
	// 大响应 + Accept-Encoding: gzip → Content-Encoding: gzip 且能解出 JSON。
	rec := get(p, http.MethodGet, "/panel/api/overview", "Accept-Encoding", "gzip")
	autoWantCode(t, rec, http.StatusOK)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("大响应应 gzip，Content-Encoding=%q", got)
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip 解压失败: %v", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || raw[0] != '{' {
		t.Fatalf("解压后不是 JSON: %q", raw[:min(len(raw), 40)])
	}

	// 小响应不压（< 1 KB）。
	rec = get(p, http.MethodGet, "/panel/api/accounts/nope/tasks", "Accept-Encoding", "gzip")
	if rec.Header().Get("Content-Encoding") == "gzip" {
		t.Fatal("小响应不应 gzip")
	}

	// 不带 Accept-Encoding：不压（旧行为）。
	rec = get(p, http.MethodGet, "/panel/api/overview")
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("未请求 gzip 不应压: %q", rec.Header().Get("Content-Encoding"))
	}
	autoWantCode(t, rec, http.StatusOK)
}
