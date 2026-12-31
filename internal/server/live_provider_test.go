// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/apikeys"
	"github.com/yreidev/workbuddy2api-panel/internal/livecfg"
	"github.com/yreidev/workbuddy2api-panel/internal/providers"
	"github.com/yreidev/workbuddy2api-panel/internal/reqlog"
)

// 实时路由：平台账号（千问办公）在途请求要带模型与账号，不能显示成「未知账号」；
// 密钥不允许该上游的早期 403 也要把模型名记进请求记录，不能显示成「未知模型」。
func TestProviderLiveActiveRequestAndDeniedModel(t *testing.T) {
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/algo/api/v2/model/list":
			fmt.Fprint(w, `{"code":200,"qwork":[]}`)
		case "/api/desktop/chat-modes":
			fmt.Fprint(w, `{"code":0,"data":{"schema_version":2,"catalog":[{"key":"kimi-k3.1-pro","enable":true,"format":"openai/chat-completions","is_vl":true,"display_name":"Kimi-K3.1-Pro"}]}}`)
		case "/api/desktop-sessions":
			var mint struct {
				SessionID string `json:"session_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&mint)
			if mint.SessionID == "" {
				mint.SessionID = "conv-1"
			}
			fmt.Fprintf(w, `{"code":0,"data":{"access_token":"maas-tok","base_url":"https://api1.qwenwork.ai","session_id":%q,"expires_at_ms":%d,"ttl_ms":7200000}}`, mint.SessionID, time.Now().Add(2*time.Hour).UnixMilli())
		case "/v1/chat/completions":
			<-release
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, chunk(`{"role":"assistant","content":"hello"}`, "")+chunk(`{}`, "stop")+usageTail)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	base, _ := url.Parse(backend.URL)
	manager, err := providers.Open("", &http.Client{Transport: providerTransport{base: base}})
	if err != nil {
		t.Fatal(err)
	}
	accountID, err := manager.Import(context.Background(), providers.AccountInput{Target: "qwenwork:global", Name: "千问号", Credential: providers.Credential{UID: "fixture", AccessToken: "fixture-token", MachineID: "m1", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	rl := reqlog.New(reqlog.Config{})
	h, keys, _ := keyRig(t, "sk-admin")
	h.cfg.Providers = manager
	h.cfg.RequestLog = rl
	h.cfg.Live = livecfg.New(livecfg.Snapshot{APIKey: "sk-admin", QwenWorkEnabled: true})
	key := createKey(t, keys, apikeys.Input{Name: "qw", Enabled: true, AllowedTargets: []string{"qwenwork:global"}, DefaultTarget: "qwenwork:global"})

	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"qwenwork:global:kimi-k3.1-pro","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+key.Secret)
		req.Header.Set("User-Agent", "kimi-code-desktop/1.8.1")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	deadline := time.Now().Add(3 * time.Second)
	var active []reqlog.ActiveRequest
	for time.Now().Before(deadline) {
		active = rl.ActiveRequests()
		if len(active) == 1 && active[0].AccountID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(active) != 1 {
		t.Fatalf("应有 1 条在途请求: %+v", active)
	}
	a := active[0]
	if a.Model != "qwenwork:global:kimi-k3.1-pro" || a.Target != "qwenwork:global" {
		t.Fatalf("在途请求缺模型: %+v", a)
	}
	if a.AccountID != accountID || a.Account != "千问号("+accountID[:8]+")" {
		t.Fatalf("在途请求未同步平台账号: %+v，账号 %s", a, accountID)
	}
	close(release)
	<-done
	if got := rl.ActiveRequests(); len(got) != 0 {
		t.Fatalf("请求结束后在途应清空: %+v", got)
	}

	// 密钥不允许千问办公：403 早期失败仍要记下模型名，流量图不出现「未知模型」。
	wbKey := createKey(t, keys, apikeys.Input{Name: "wb", Enabled: true})
	rec := post(h, "/v1/chat/completions", `{"model":"qwenwork:global:kimi-k3.1-pro","stream":false,"messages":[{"role":"user","content":"hi"}]}`, "Authorization", "Bearer "+wbKey.Secret)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("应 403: %d %s", rec.Code, rec.Body)
	}
	event := rl.Snapshot().Recent[0]
	if event.Model != "qwenwork:global:kimi-k3.1-pro" || event.Target != "qwenwork:global" {
		t.Fatalf("403 请求记录缺模型: %+v", event)
	}
	if event.Account != "-" || event.AccountID != "" {
		t.Fatalf("403 请求记录不应带账号: %+v", event)
	}
}
