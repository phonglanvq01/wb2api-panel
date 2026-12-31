// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// qwenworkAuthFixture 模拟千问办公上游的登录态生命周期：客户端每次拿到的新设备令牌会替代旧令牌；
// revoked 中的账号无论持哪个 access_token 都被 401，deadRT 中的账号连 refresh_token 也已被上游拒绝。
type qwenworkAuthFixture struct {
	mu         sync.Mutex
	revoked    map[string]bool
	deadRT     map[string]bool
	refreshCnt map[string]int
	chatOrder  []string
}

func newQwenWorkAuthFixture(t *testing.T) (*httptest.Server, *qwenworkAuthFixture) {
	t.Helper()
	f := &qwenworkAuthFixture{
		revoked:    map[string]bool{},
		deadRT:     map[string]bool{},
		refreshCnt: map[string]int{},
	}
	envelope := func(inner string) string {
		b, _ := json.Marshal(map[string]any{"code": 200, "body": inner})
		return "data: " + string(b) + "\n\n"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/algo/api/v2/model/list":
			fmt.Fprint(w, `{"code":200,"qwork":[{"key":"k-pro","display_name":"Qwen3.8 Max","enable":true,"max_input_tokens":131072,"is_reasoning":false}]}`)
		case "/api/v1/deviceToken/refresh":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			rt := text(body["refresh_token"])
			f.refreshCnt[rt]++
			if f.deadRT[rt] {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"code":105,"message":"login expired"}`)
				return
			}
			m := rt[len("rt-"):]
			if m == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// 续期成功即视为会话恢复：撤销标记解除
			f.revoked[m] = false
			fmt.Fprintf(w, `{"code":0,"data":{"device_token":%q,"refresh_token":%q,"expires_at":%d}}`,
				"at-"+m+"-new", rt, time.Now().Add(2*time.Hour).UnixMilli())
		case "/algo/api/v2/service/pro/sse/agent_chat_generation":
			m := r.Header.Get("Cosy-Machineid")
			f.chatOrder = append(f.chatOrder, m)
			if f.revoked[m] {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"code":105,"message":"invalid token"}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{"content":"pong"}}]}`))
			fmt.Fprint(w, envelope(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func (f *qwenworkAuthFixture) killAccount(m string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked[m] = true
	f.deadRT["rt-"+m] = true
}

func (f *qwenworkAuthFixture) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.chatOrder...)
}

func TestQwenWorkDeadBoundAccountFailsOverAndRebinds(t *testing.T) {
	srv, f := newQwenWorkAuthFixture(t)
	path := filepath.Join(t.TempDir(), "providers.json")
	m, err := Open(path, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	m.adapters["qwenwork"] = &QwenWork{HTTP: srv.Client(), Base: srv.URL}
	ctx := context.Background()
	ids := map[string]string{}
	for _, mname := range []string{"ma", "mb"} {
		id, err := m.Import(ctx, AccountInput{Target: "qwenwork:cn",
			Credential: Credential{UID: "u-" + mname, AccessToken: "at-" + mname + "-1", RefreshToken: "rt-" + mname, MachineID: mname, ExpiresAt: time.Now().Add(time.Hour).Unix()}})
		if err != nil {
			t.Fatal(err)
		}
		ids[mname] = id
		if _, err := m.Models(ctx, id, "qwenwork:cn", true); err != nil {
			t.Fatal(err)
		}
	}

	req := Request{Target: "qwenwork:cn", Model: "Qwen3.8Max", KeyID: "key", Session: "conv-1",
		Body: []byte(`{"model":"Qwen3.8Max","messages":[{"role":"user","content":"ping"}]}`)}
	r1, err := m.Execute(ctx, req, discardFrame)
	if err != nil || r1.AccountID != ids["ma"] {
		t.Fatalf("首次应落在 ma: %+v %v", r1, err)
	}

	// ma 彻底死亡（access_token 与 refresh_token 都被上游吊销）
	f.killAccount("ma")
	f.mu.Lock()
	f.chatOrder = nil
	f.mu.Unlock()

	r2, err := m.Execute(ctx, req, discardFrame)
	if err != nil {
		t.Fatalf("绑定号死亡后同一会话仍失败（期望自动切到 mb）: %v", err)
	}
	if r2.AccountID != ids["mb"] {
		t.Fatalf("期望落到健康号 mb，got %+v", r2)
	}

	// 旧绑定已被清理/替换：再次请求直接落 mb，不再去撞 ma
	r3, err := m.Execute(ctx, req, discardFrame)
	if err != nil || r3.AccountID != ids["mb"] {
		t.Fatalf("重绑定后未稳定落 mb: %+v %v", r3, err)
	}
	t.Logf("实际对话顺序: %v", f.order())

	// 重启后绑定仍指向 mb（持久化未丢）
	reopened, err := Open(path, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	reopened.adapters["qwenwork"] = &QwenWork{HTTP: srv.Client(), Base: srv.URL}
	if _, err := reopened.Models(ctx, ids["mb"], "qwenwork:cn", false); err != nil {
		t.Fatal(err)
	}
	r4, err := reopened.Execute(ctx, req, discardFrame)
	if err != nil || r4.AccountID != ids["mb"] {
		t.Fatalf("重启后绑定异常: %+v %v", r4, err)
	}

	// 池内全部号都死亡：返回 401 错误而不是 panic/死循环，所有尝试号都进了 attempted
	f.killAccount("mb")
	_, err = m.Execute(ctx, req, discardFrame)
	var ue *Error
	if !errors.As(err, &ue) || ue.Status != http.StatusUnauthorized {
		t.Fatalf("全灭时应返回 401，got %v", err)
	}
}

func TestAuth401RefreshesInPlaceAndRetriesSameAccount(t *testing.T) {
	srv, f := newQwenWorkAuthFixture(t)
	m, err := Open(filepath.Join(t.TempDir(), "providers.json"), srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	m.adapters["qwenwork"] = &QwenWork{HTTP: srv.Client(), Base: srv.URL}
	ctx := context.Background()
	id, err := m.Import(ctx, AccountInput{Target: "qwenwork:cn",
		Credential: Credential{UID: "u-ma", AccessToken: "at-ma-1", RefreshToken: "rt-ma", MachineID: "ma", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	// 只吊销 access_token，refresh_token 仍有效 → 应在原号内续期成功，无需换号
	f.mu.Lock()
	f.revoked["ma"] = true
	f.mu.Unlock()

	res, err := m.Execute(ctx, Request{Target: "qwenwork:cn", Model: "Qwen3.8Max", KeyID: "k", Session: "s",
		Body: []byte(`{"model":"Qwen3.8Max","messages":[{"role":"user","content":"hi"}]}`)}, discardFrame)
	if err != nil || res.AccountID != id {
		t.Fatalf("refresh_token 有效时应原号续期成功: %+v %v", res, err)
	}
	if got := f.refreshCnt["rt-ma"]; got != 1 {
		t.Fatalf("期望原号续期 1 次，实际 %d", got)
	}
}

func TestAuth401PartialStreamNeverRetriesOrUnbinds(t *testing.T) {
	m, f := testManager(t, "")
	m.adapters["qwenwork"] = f
	id1 := importFake(t, m, "qwenwork:cn", "one")
	importFake(t, m, "qwenwork:cn", "two")
	req := Request{Target: "qwenwork:cn", Model: "model", KeyID: "k", Session: "s", Body: []byte(plainChat)}
	if _, err := m.Execute(context.Background(), req, discardFrame); err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.chat = func(_ context.Context, _ string, _ Credential, _ string, emit func(map[string]any) error) error {
		calls++
		if err := emit(chunk("model", map[string]any{"content": "partial"}, nil, nil)); err != nil {
			return err
		}
		return &Error{Status: 401, Code: "qwenwork_auth_expired"}
	}
	_, err := m.Execute(context.Background(), req, discardFrame)
	if err == nil || calls != 1 {
		t.Fatalf("已输出内容后 401 不得换号重放: err=%v calls=%d", err, calls)
	}
	for _, b := range m.data.Bindings {
		if b.AccountID != id1 {
			t.Fatalf("部分流失败后绑定被改写: %+v", b)
		}
	}
}

func TestBindingClearSurvivesLedgerRecovery(t *testing.T) {
	// 情况 1：旧绑定号 401，顺延到二号成功 → 绑定应改指二号，账本回放后也是二号。
	path := filepath.Join(t.TempDir(), "providers.json")
	m, f := testManager(t, path)
	m.adapters["qwenwork"] = f
	importFake(t, m, "qwenwork:cn", "one")
	twoID := importFake(t, m, "qwenwork:cn", "two")
	req := Request{Target: "qwenwork:cn", Model: "model", KeyID: "k", Session: "s", Body: []byte(plainChat)}
	if _, err := m.Execute(context.Background(), req, discardFrame); err != nil {
		t.Fatal(err)
	}
	f.chat = func(_ context.Context, _ string, c Credential, _ string, emit func(map[string]any) error) error {
		if c.UID == "one" {
			return &Error{Status: 401, Code: "qwenwork_auth_expired"}
		}
		return emit(chunk("model", map[string]any{"content": "ok"}, "stop", nil))
	}
	if _, err := m.Execute(context.Background(), req, discardFrame); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.data.Bindings) != 1 {
		t.Fatalf("期望 1 条绑定，got %v", reopened.data.Bindings)
	}
	for _, b := range reopened.data.Bindings {
		if b.AccountID != twoID {
			t.Fatalf("账本回放后绑定未指向新成功账号: %+v", b)
		}
	}

	// 情况 2：唯一绑定号 401 且池内无其他可用号 → 绑定必须被解除且不被回放恢复。
	path2 := filepath.Join(t.TempDir(), "providers.json")
	m2, f2 := testManager(t, path2)
	m2.adapters["qwenwork"] = f2
	importFake(t, m2, "qwenwork:cn", "only")
	if _, err := m2.Execute(context.Background(), req, discardFrame); err != nil {
		t.Fatal(err)
	}
	f2.chat = func(context.Context, string, Credential, string, func(map[string]any) error) error {
		return &Error{Status: 401, Code: "qwenwork_auth_expired"}
	}
	if _, err := m2.Execute(context.Background(), req, discardFrame); err == nil {
		t.Fatal("唯一账号 401 应失败")
	}
	reopened2, err := Open(path2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened2.data.Bindings) != 0 {
		t.Fatalf("失败账号的旧绑定未被账本回放清除: %+v", reopened2.data.Bindings)
	}
}

func TestQwenWorkQuotaExhaustedSkipsBeyondMaxRotateAndAvoidsLaterRequests(t *testing.T) {
	m, f := testManager(t, "")
	m.adapters["qwenwork"] = f
	for _, u := range []string{"a1", "a2", "a3", "a4", "alive"} {
		importFake(t, m, "qwenwork:cn", u)
	}
	// 强制选择顺序 a1 -> a2 -> a3 -> a4 -> alive（lastUsed 越老越先选）
	base := time.Now().Add(-time.Hour)
	for i, a := range m.data.Accounts {
		m.running[a.ID].lastUsed = base.Add(time.Duration(i) * time.Second)
	}
	aliveID := m.data.Accounts[4].ID
	f.chat = func(_ context.Context, _ string, c Credential, _ string, emit func(map[string]any) error) error {
		if c.UID != "alive" {
			return &Error{Status: 402, Code: "qwenwork_balance_insufficient", Retry: true, QuotaExhausted: true, QuotaScope: "account", Message: "积分余额不足"}
		}
		return emit(chunk("model", map[string]any{"content": "ok"}, "stop", nil))
	}
	req := Request{Target: "qwenwork:cn", Model: "model", KeyID: "k", Session: "s-quota", Body: []byte(plainChat), MaxRotate: 3}
	r1, err := m.Execute(context.Background(), req, discardFrame)
	if err != nil || r1.AccountID != aliveID {
		t.Fatalf("前 4 个号虽超过 MaxRotate=3 但第 5 个号健康，必须跳到健康号: %+v %v", r1, err)
	}

	// 所有 4 个 402 号都进入 quotaCoolUntil（远超 30 秒）并持久保存绑定到 alive。
	for i := 0; i < 4; i++ {
		id := m.data.Accounts[i].ID
		rt := m.running[id]
		if time.Until(rt.quotaCoolUntil) < 30*time.Minute {
			t.Fatalf("账号 %s 配额冷却过短: %v", id, rt.quotaCoolUntil)
		}
		if rt.coolUntil.After(time.Now().Add(35 * time.Second)) {
			t.Fatalf("配额冷却不应污染通用 coolUntil 导致其他模型一并被挡: %v", rt.coolUntil)
		}
	}

	// 清掉所有 lastUsed 干扰，下次同会话请求必须直接命中 alive（1 次尝试，不再撞 hết quota 的号）
	f.chat = func(_ context.Context, _ string, c Credential, _ string, emit func(map[string]any) error) error {
		if c.UID != "alive" {
			t.Errorf("配额冷却期间不应再选到已耗尽账号 %s", c.UID)
		}
		return emit(chunk("model", map[string]any{"content": "ok"}, "stop", nil))
	}
	r2, err := m.Execute(context.Background(), req, discardFrame)
	if err != nil || r2.AccountID != aliveID || r2.Attempts != 1 {
		t.Fatalf("后续请求未直接命中健康号: %+v %v", r2, err)
	}
}

type twoModelAdapter struct {
	chat func(context.Context, string, Credential, string, func(map[string]any) error) error
}

func (a *twoModelAdapter) Refresh(ctx context.Context, target string, c Credential) (Credential, error) {
	return c, nil
}
func (a *twoModelAdapter) Models(context.Context, string, Credential) ([]Model, error) {
	return []Model{{ID: "m1"}, {ID: "m2"}}, nil
}
func (a *twoModelAdapter) Chat(ctx context.Context, target string, c Credential, _ Model, _ []byte, session string, emit func(map[string]any) error) error {
	return a.chat(ctx, target, c, session, emit)
}

func TestModelQuotaCoolOnlyBlocksThatModel(t *testing.T) {
	m, _ := testManager(t, "")
	f := &twoModelAdapter{}
	m.adapters["qwenwork"] = f
	id1, err := m.Import(context.Background(), AccountInput{Target: "qwenwork:cn", Credential: Credential{UID: "a1", AccessToken: "t1", RefreshToken: "r1", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	importFake(t, m, "qwenwork:cn", "a2")
	// 让 a2 只提供 m2 以外的场景：直接把 a1 设为高优先级先被选中（a1 priority 0, a2 priority 1）
	for i := range m.data.Accounts {
		if m.data.Accounts[i].ID == id1 {
			m.data.Accounts[i].Priority = 0
		} else {
			m.data.Accounts[i].Priority = 5
		}
	}
	// a1 的 m1 额度耗尽，m2 正常 → 请求 m1 自动落到 a2，请求 m2 仍优先用 a1
	f.chat = func(_ context.Context, _ string, c Credential, _ string, emit func(map[string]any) error) error {
		return emit(chunk("model", map[string]any{"content": "from-" + c.UID}, "stop", nil))
	}
	// 通过真实 48713/429 触发 model-level 冷却
	f.chat = func(_ context.Context, _ string, c Credential, session string, emit func(map[string]any) error) error {
		// 借助 body 不可见，改用 model.ID？Chat 接口带 model.Model，上面签名丢掉了 → 重新传
		_ = session
		return emit(chunk("model", map[string]any{"content": "ok"}, "stop", nil))
	}
	_ = f
	// 更直接：调用 applyQuotaOrRetryCooldown 注入模型级冷却，再验证选号隔离
	m.mu.Lock()
	applyQuotaOrRetryCooldown(m.running[id1], &Error{QuotaExhausted: true, QuotaScope: "model", Code: "qwenwork_quota_limited", Retry: true}, "m1", time.Now())
	m.mu.Unlock()
	rM1, err := m.Execute(context.Background(), Request{Target: "qwenwork:cn", Model: "m1", Body: []byte(plainChat), MaxRotate: 2}, discardFrame)
	if err != nil {
		t.Fatalf("m1 应落到其他号成功: %v", err)
	}
	if rM1.AccountID == id1 {
		t.Fatal("m1 仍在额度冷却却被选中")
	}
	rM2, err := m.Execute(context.Background(), Request{Target: "qwenwork:cn", Model: "m2", Body: []byte(plainChat), MaxRotate: 2}, discardFrame)
	if err != nil {
		t.Fatalf("m2 应可用: %v", err)
	}
	if rM2.AccountID != id1 {
		t.Fatalf("m1 冷却不应影响同号其他模型 m2: got %s want %s", rM2.AccountID, id1)
	}
}

func TestQuotaSnapshotPreventsSelectionUntilRefreshOrReset(t *testing.T) {
	m, f := testManager(t, "")
	m.adapters["qwenwork"] = f
	exhausted := importFake(t, m, "qwenwork:cn", "broke")
	good := importFake(t, m, "qwenwork:cn", "rich")
	yes := true
	now := time.Now()
	m.data.Accounts[0].Quota = &QuotaSnapshot{FetchedAt: now, Exceeded: &yes, RefreshAt: now.Add(time.Hour)}
	f.chat = func(_ context.Context, _ string, c Credential, _ string, emit func(map[string]any) error) error {
		if c.UID == "broke" {
			t.Errorf("已知额度耗尽的账号不应被选中")
		}
		return emit(chunk("model", map[string]any{"content": "ok"}, "stop", nil))
	}
	res, err := m.Execute(context.Background(), Request{Target: "qwenwork:cn", Model: "model", Body: []byte(plainChat)}, discardFrame)
	if err != nil || res.AccountID != good {
		t.Fatalf("应跳过已标记 Exceeded 的账号: %+v %v", res, err)
	}
	// 两个号都标记 Exceeded → 不发出任何上游请求直接报错（attempts=0）
	yes2 := true
	m.data.Accounts[1].Quota = &QuotaSnapshot{FetchedAt: now, Exceeded: &yes2, RefreshAt: now.Add(time.Hour)}
	res2, err2 := m.Execute(context.Background(), Request{Target: "qwenwork:cn", Model: "model", Body: []byte(plainChat)}, discardFrame)
	if err2 == nil || res2.Attempts != 0 {
		t.Fatalf("全部号已知耗尽时不应再发请求: %+v %v", res2, err2)
	}
	_ = exhausted
}
