// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func qwenworkCheckinFloatPtr(v float64) *float64 { return &v }

func TestQwenWorkCheckinClaimRequest(t *testing.T) {
	var method, path, rawQuery string
	var headers http.Header
	var contentLength int64
	var body []byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, rawQuery = r.Method, r.URL.Path, r.URL.RawQuery
		headers = r.Header.Clone()
		contentLength = r.ContentLength
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"ok","data":{"should_show":true,"credits":25}}`))
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	status, err := adapter.Checkin(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, "")
	if err != nil {
		t.Fatalf("签到失败: %v", err)
	}
	if method != http.MethodPost || path != "/api/v1/adapter/user/daily-credit-notice/claim" || rawQuery != "" {
		t.Fatalf("签到请求方法或路径与官方客户端不一致: %s %s?%s", method, path, rawQuery)
	}
	if contentLength != 0 || len(body) != 0 {
		t.Fatalf("签到请求不应携带正文: content-length=%d body=%q", contentLength, body)
	}
	if headers.Get("Authorization") != "Bearer tok" ||
		headers.Get("User-Agent") != "qoderwork/2.1.0" ||
		headers.Get("Accept") != "application/json" ||
		headers.Get("X-Request-Id") == "" ||
		headers.Get("X-QwenWork-Version") != "2.1.0" ||
		headers.Get("X-QwenWork-Release-Version") != "2.1.0-26120204" ||
		headers.Get("X-QwenWork-Build") != "26120204" ||
		headers.Get("X-QwenWork-Platform") != qwenworkDesktopPlatform() ||
		headers.Get("X-QwenWork-Arch") != qwenworkDesktopArch() ||
		headers.Get("X-QwenWork-Channel") != "stable" ||
		headers.Get("X-QwenWork-App-Mode") != "standard" {
		t.Fatalf("签到请求头未对齐官方客户端: %+v", headers)
	}
	if status.Status != CheckinClaimed || status.Credits == nil || *status.Credits != 25 || status.Unit != "credits" || status.Message != "签到成功" {
		t.Fatalf("签到结果异常: %+v", status)
	}
}

func TestQwenWorkCheckinResults(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantStatus  string
		wantCredits *float64
		wantUnit    string
		wantMessage string
	}{
		{
			name:        "新领取每日免费积分",
			status:      http.StatusOK,
			body:        `{"code":"ok","data":{"should_show":true,"credits":25}}`,
			wantStatus:  CheckinClaimed,
			wantCredits: qwenworkCheckinFloatPtr(25),
			wantUnit:    "credits",
			wantMessage: "签到成功",
		},
		{
			name:        "今日已领取",
			status:      http.StatusOK,
			body:        `{"code":"ok","data":{"should_show":false,"credits":25}}`,
			wantStatus:  CheckinAlready,
			wantCredits: qwenworkCheckinFloatPtr(25),
			wantUnit:    "credits",
			wantMessage: "今日已签到",
		},
		{
			name:        "空数据按无可领处理",
			status:      http.StatusOK,
			body:        `{"code":"ok","data":{}}`,
			wantStatus:  CheckinAlready,
			wantMessage: "今日没有可领取的每日免费积分",
		},
		{
			name:        "无通知 404 按无可领处理",
			status:      http.StatusNotFound,
			body:        "404 page not found\n",
			wantStatus:  CheckinAlready,
			wantMessage: "今日没有可领取的每日免费积分",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer backend.Close()
			adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
			status, err := adapter.Checkin(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, "")
			if err != nil {
				t.Fatalf("签到返回错误: %v", err)
			}
			if status.Status != tc.wantStatus || status.Unit != tc.wantUnit || status.Message != tc.wantMessage {
				t.Fatalf("签到结果异常: %+v", status)
			}
			if tc.wantCredits == nil {
				if status.Credits != nil {
					t.Fatalf("不应返回积分: %v", *status.Credits)
				}
			} else if status.Credits == nil || *status.Credits != *tc.wantCredits {
				t.Fatalf("积分不对: %v", status.Credits)
			}
		})
	}
}

func TestQwenWorkCheckinErrors(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "401 登录失效", status: http.StatusUnauthorized, body: "unauthorized", wantStatus: 401, wantCode: "qwenwork_auth_expired"},
		{name: "401 业务码 105", status: http.StatusUnauthorized, body: `{"code":105}`, wantStatus: 401, wantCode: "qwenwork_auth_expired"},
		{name: "403 按登录失效处理", status: http.StatusForbidden, body: "forbidden", wantStatus: 401, wantCode: "qwenwork_auth_expired"},
		{name: "500 上游错误", status: http.StatusInternalServerError, body: "boom", wantStatus: 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer backend.Close()
			adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
			_, err := adapter.Checkin(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, "")
			if err == nil {
				t.Fatal("应返回错误")
			}
			var upstreamErr *Error
			if !errors.As(err, &upstreamErr) {
				t.Fatalf("错误类型异常: %T %v", err, err)
			}
			if upstreamErr.Status != tc.wantStatus || (tc.wantCode != "" && upstreamErr.Code != tc.wantCode) {
				t.Fatalf("错误分类异常: status=%d code=%q", upstreamErr.Status, upstreamErr.Code)
			}
		})
	}
}

func TestQwenWorkCheckinRejectsCN(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("国内版不应发起签到请求: %s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL}
	if _, err := adapter.Checkin(context.Background(), "qwenwork:cn", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}, ""); !errors.Is(err, ErrCheckinUnsupported) {
		t.Fatalf("国内版应返回不支持签到: %v", err)
	}
}

func TestSupportsCheckinQwenWorkGlobal(t *testing.T) {
	if !SupportsCheckin([]string{"qwenwork:global"}) {
		t.Fatal("千问办公国际版应支持签到")
	}
	if SupportsCheckin([]string{"qwenwork:cn"}) {
		t.Fatal("千问办公国内版不应被标记为支持签到")
	}
	if got := checkinTarget([]string{"qwenwork:global"}); got != "qwenwork:global" {
		t.Fatalf("签到目标选择错误: %q", got)
	}
	if got := checkinTarget([]string{"traecode:cn", "qwenwork:global"}); got != "traecode:cn" {
		t.Fatalf("Trae Code 优先级被破坏: %q", got)
	}
	if got := checkinTarget([]string{"traework:cn", "qwenwork:global"}); got != "traework:cn" {
		t.Fatalf("TraeWork 优先级被破坏: %q", got)
	}
}
