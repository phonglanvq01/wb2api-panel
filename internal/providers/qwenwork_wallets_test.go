// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const qwenworkWalletTestContext = `{"code":0,"data":{"user":{"id":"u1","is_biz":false},"quota":{"total":500,"used":100,"remaining":400}}}`

// 国际个人账号额度只走网关适配层：account-context + account.getUserWallets，不请求 qwenwork.ai 站点 Web 接口。
func TestQwenWorkIntlWalletsFromGateway(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("请求缺少 Bearer: %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			fmt.Fprint(w, qwenworkWalletTestContext)
		case "/api/v1/adapter/user/wallets":
			if r.URL.RawQuery != "" {
				t.Errorf("钱包接口不应携带查询参数: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"code":"ok","data":{
				"active_wallets":{"wallets":[
					{"balance":"12.5","valid_to":"2026-12-30T16:00:00Z","source":"daily_refresh","period_type":"daily_credits"},
					{"balance":-0.0025,"valid_to":"2027-01-01T00:00:00Z","wallet_type":"longterm_credits"}
				],"total":2,"page_size":20,"page_number":1},
				"daily_credits":{"total_balance":12.5,"valid_to":"2026-12-30T16:00:00Z"},
				"monthly_credits":{"total_balance":0},
				"longterm_credits":{"total_balance":-0.0025}
			}}`)
		default:
			t.Errorf("额度查询访问了预期之外的接口: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Packages) != 2 {
		t.Fatalf("钱包批次数量异常: %+v", snap.Packages)
	}
	first, second := snap.Packages[0], snap.Packages[1]
	if first.Name != "daily_refresh" || first.Source != "daily_refresh" || first.PeriodType != "daily_credits" || first.Lifecycle != "active" {
		t.Fatalf("第一个钱包批次元数据异常: %+v", first)
	}
	if first.Total == nil || *first.Total != 12.5 || !first.EndsAt.Equal(time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("第一个钱包批次余额或到期异常: %+v", first)
	}
	if second.Name != "longterm_credits" || second.Total == nil || *second.Total != -0.0025 {
		t.Fatalf("第二个钱包批次异常: %+v", second)
	}
	if snap.Balance == nil || *snap.Balance != 400 || snap.Used == nil || *snap.Used != 100 || snap.Total == nil || *snap.Total != 500 {
		t.Fatalf("账号额度不应被钱包明细改写: %+v", snap)
	}
	if snap.Exceeded == nil || *snap.Exceeded {
		t.Fatalf("exceeded 应按剩余额度判定为 false: %+v", snap.Exceeded)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range paths {
		if strings.HasPrefix(p, "/user/") {
			t.Fatalf("额度查询不应访问 qwenwork.ai 站点接口: %v", paths)
		}
	}
	if len(paths) != 2 || paths[0] != "/api/v1/adapter/user/account-context" || paths[1] != "/api/v1/adapter/user/wallets" {
		t.Fatalf("额度查询请求序列异常: %v", paths)
	}
}

// 批次缺失（active_wallets 为空）时退回 daily／monthly／longterm 分池合计。
func TestQwenWorkIntlWalletsPoolFallback(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			fmt.Fprint(w, qwenworkWalletTestContext)
		case "/api/v1/adapter/user/wallets":
			fmt.Fprint(w, `{"code":"ok","data":{
				"active_wallets":{"wallets":[],"total":0,"page_size":20,"page_number":1},
				"daily_credits":{"total_balance":5},
				"monthly_credits":{"total_balance":75},
				"longterm_credits":{"total_balance":-4.5897}
			}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Packages) != 3 {
		t.Fatalf("分池合计数量异常: %+v", snap.Packages)
	}
	wantNames := []string{"每日积分", "每月积分", "长期积分"}
	wantTotals := []float64{5, 75, -4.5897}
	for i, p := range snap.Packages {
		if p.Name != wantNames[i] || p.Total == nil || *p.Total != wantTotals[i] || p.Lifecycle != "active" {
			t.Fatalf("第 %d 个分池合计异常: %+v", i+1, p)
		}
	}
}

func TestQwenWorkIntlWalletsFailureKeepsQuota(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			fmt.Fprint(w, qwenworkWalletTestContext)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"boom"}`)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Packages) != 0 || snap.Balance == nil || *snap.Balance != 400 {
		t.Fatalf("钱包接口失败不应影响主额度: %+v", snap)
	}
	if _, ok := adapter.qwenworkIntlWallets(context.Background(), "qwenwork:global", qwenworkIntl, Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"}); ok {
		t.Fatal("钱包接口失败时 ok 应为 false")
	}
}

func TestQwenWorkIntlWalletsEnvelopeError(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/adapter/user/account-context":
			fmt.Fprint(w, qwenworkWalletTestContext)
		case "/api/v1/adapter/user/wallets":
			fmt.Fprint(w, `{"code":"error","msg":"x"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	adapter := &QwenWork{HTTP: backend.Client(), Base: backend.URL, Site: backend.URL}
	snap, err := adapter.Quota(context.Background(), "qwenwork:global", Credential{UID: "u1", AccessToken: "tok", MachineID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Packages) != 0 {
		t.Fatalf("钱包业务错误不应产生明细: %+v", snap.Packages)
	}
}
