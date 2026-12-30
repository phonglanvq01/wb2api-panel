// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// Package reqlog 记录脱敏的请求级指标与可选 JSONL 归档。
//
// 内存指标有界保存最近 100 条并维护进程级计数；磁盘归档（requests-<日期>.jsonl，见 logarchive）
// 只写请求元数据，不写提示词、响应正文、Authorization 或其它凭证。可选的调用来源（客户端 IP /
// User-Agent，见 Event.ClientIP/UserAgent）由 server 按配置开关决定是否填充。
// 归档队列满时丢弃并计数，不允许日志写盘阻塞模型请求。
package reqlog

import (
	"crypto/rand"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yreidev/workbuddy2api-panel/internal/logarchive"
	"github.com/yreidev/workbuddy2api-panel/internal/usage"
)

const (
	recentLimit    = 100
	defaultReadMax = 1000
	archivePrefix  = "requests"
)

// 测试可替换：随机数失败回退。
var randRead = rand.Read

// NewRequestID 生成不含用户信息的本地请求 ID。
func NewRequestID() string {
	var b [8]byte
	if _, err := randRead(b[:]); err == nil {
		return fmt.Sprintf("req-%x", b[:])
	}
	return fmt.Sprintf("req-%d", time.Now().UnixNano())
}

const (
	OutcomeSuccess       = "success"
	OutcomeHTTPError     = "http_error"
	OutcomeStreamError   = "stream_error"
	OutcomeLedgerPending = "ledger_pending"
	OutcomeInterrupted   = "interrupted"
)

// Config 归档参数。Enabled=false 时仍保留内存指标。RetentionDays=0 = 永久保留（仍受 MaxBytes 限制），
// MaxBytes<=0 回落 100 MiB。
type Config struct {
	Dir           string
	Enabled       bool
	RetentionDays int
	MaxBytes      int64
	FileMaxBytes  int64
	QueueSize     int
}

// Event 是一条脱敏请求记录。Account 只保存“昵称(uid8)”标签，不保存完整 UID。
//
// ClientIP / UserAgent 是**调用来源**：面板「运行日志」用它回答"这条请求是谁打进来的"。
// 二者由 server 侧按 logging.request_client_info 开关决定是否填充（关掉即保持空串，
// 归档里不会出现来源字段）——来源信息比 token 计数敏感，运营可自行决定是否落盘。
// 仍然不写提示词、响应正文、Authorization 或其它凭证。
type Event struct {
	Target string `json:"target,omitempty"`
	// AccountID 仅用于新增平台的派生账号 ID；WorkBuddy 不写完整上游 UID。
	AccountID   string    `json:"account_id,omitempty"`
	TokensKnown bool      `json:"tokens_known"`
	Time        time.Time `json:"time"`
	RequestID   string    `json:"request_id"`
	Path        string    `json:"path"`
	Account     string    `json:"account,omitempty"`
	// Proxy 最后选的号走的代理（代理名，没绑代理为空）。
	Proxy            string  `json:"proxy,omitempty"`
	Model            string  `json:"model,omitempty"`
	Status           int     `json:"status"`
	OK               bool    `json:"ok"`
	Outcome          string  `json:"outcome"`
	DurationMs       int64   `json:"duration_ms"`
	TTFBMs           int64   `json:"ttfb_ms,omitempty"`
	Attempts         int     `json:"attempts,omitempty"`
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	TotalTokens      int64   `json:"total_tokens,omitempty"`
	Credit           float64 `json:"credit,omitempty"`
	HasCredit        bool    `json:"credit_known"`
	CreditUnit       string  `json:"credit_unit,omitempty"`
	// CreditAmend 标记稍后补记积分的修正记录（如千问办公按轮账单延迟结算）；
	// 读取归档时按 RequestID 合并回原记录，不单独展示。
	CreditAmend bool `json:"credit_amend,omitempty"`
	// CacheHitTokens / CacheMissTokens 上游前缀缓存命中/未命中 token（issue #92）。
	// 上游未回该维度时两者皆零值省略；hit=0 + miss>0 即整段未命中。
	CacheHitTokens  int64  `json:"cache_hit_tokens,omitempty"`
	CacheMissTokens int64  `json:"cache_miss_tokens,omitempty"`
	ClientIP        string `json:"client_ip,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	// APIKey 请求带的密钥：客户端密钥记名字，管理员密钥记「管理员」，没开鉴权为空。不记原文。
	APIKey string `json:"api_key,omitempty"`
	// Error 失败原因：回给客户端的错误消息（流中途出错时是上游的错误帧），最多 200 字；成功的请求为空。
	Error string `json:"error,omitempty"`
}

// Filter 用于从归档中筛选最近记录。字符串字段一律「包含」匹配（大小写不敏感），
// 便于面板用一段 IP 前缀或 UA 片段捞请求；From/To 是闭区间（零值 = 该侧不设界），
// 供「今天 / 近 7 天 / 自定义区间」这类时间查询使用。
type Filter struct {
	Outcome   string
	Account   string
	Model     string
	ClientIP  string
	UserAgent string
	APIKey    string
	From      time.Time
	To        time.Time
}

// ArchiveStats 归档存储状态。
type ArchiveStats = logarchive.Stats

// Snapshot 一次面板读取的完整指标快照。
type Snapshot struct {
	StartedAt       time.Time    `json:"started_at"`
	Completed       int64        `json:"completed"`
	InFlight        int64        `json:"in_flight"`
	Succeeded       int64        `json:"succeeded"`
	Failed          int64        `json:"failed"`
	SuccessRate     float64      `json:"success_rate"`
	HTTPSuccessRate float64      `json:"http_success_rate"`
	AvgDurationMs   float64      `json:"avg_duration_ms"`
	Recent          []Event      `json:"recent"`
	Archive         ArchiveStats `json:"archive"`
}

// Recorder 并发安全的有界请求指标与归档记录器。
type Recorder struct {
	mu          sync.Mutex
	started     time.Time
	inFlight    int64
	completed   int64
	succeeded   int64
	httpSuccess int64
	durationSum int64
	recent      []Event
	archive     *logarchive.Store
	// amend 暂存早于 Record 到达的积分补记（请求还没写入时先记下，写入时直接合并）。
	amend map[string]pendingCredit
	// active 在途请求的实时视图（请求 ID → 当前状态），供「实时路由」页展示。
	// Begin 时创建、Record 时删除；与 inFlight 计数同步维护。
	active map[string]*ActiveRequest
}

// ActiveRequest 一条在途请求的实时轮廓：客户端入口、模型、当前落点账号与已用时间。
// 只在内存中，供面板「实时路由」页轮询；请求结束即删除。
type ActiveRequest struct {
	RequestID string    `json:"request_id"`
	Path      string    `json:"path"`
	Model     string    `json:"model,omitempty"`
	Target    string    `json:"target,omitempty"`
	Account   string    `json:"account,omitempty"`
	AccountID string    `json:"account_id,omitempty"`
	Proxy     string    `json:"proxy,omitempty"`
	APIKey    string    `json:"api_key,omitempty"`
	ClientIP  string    `json:"client_ip,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Stream    bool      `json:"stream,omitempty"`
	StartedAt time.Time `json:"started_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type pendingCredit struct {
	credit float64
	unit   string
}

// New 创建记录器；Dir 为空或 Enabled=false 时只启用内存指标。
func New(cfg Config) *Recorder {
	r := &Recorder{started: time.Now(), recent: make([]Event, 0, recentLimit)}
	r.archive = logarchive.New(logarchive.Config{
		Dir: cfg.Dir, Prefix: archivePrefix, Enabled: cfg.Enabled,
		RetentionDays: cfg.RetentionDays, MaxBytes: cfg.MaxBytes,
		FileMaxBytes: cfg.FileMaxBytes, QueueSize: cfg.QueueSize,
	})
	return r
}

// Begin 标记一个请求进入处理。
func (r *Recorder) Begin() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.inFlight++
	r.mu.Unlock()
}

// BeginRequest 登记一条在途请求的实时轮廓（requestID 为空时只计数）。
func (r *Recorder) BeginRequest(req ActiveRequest) {
	if r == nil {
		return
	}
	now := time.Now()
	if req.StartedAt.IsZero() {
		req.StartedAt = now
	}
	req.UpdatedAt = now
	r.mu.Lock()
	if r.active == nil {
		r.active = map[string]*ActiveRequest{}
	}
	if req.RequestID != "" {
		cp := req
		r.active[req.RequestID] = &cp
	}
	r.mu.Unlock()
}

// UpdateRequest 更新在途请求的落点信息（模型、账号、代理、密钥等）。
func (r *Recorder) UpdateRequest(requestID string, update func(*ActiveRequest)) {
	if r == nil || requestID == "" || update == nil {
		return
	}
	r.mu.Lock()
	if req := r.active[requestID]; req != nil {
		update(req)
		req.UpdatedAt = time.Now()
	}
	r.mu.Unlock()
}

// ActiveRequests 返回当前在途请求（按开始时间升序）。请求结束时由 Record 移除。
func (r *Recorder) ActiveRequests() []ActiveRequest {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ActiveRequest, 0, len(r.active))
	for _, req := range r.active {
		out = append(out, *req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// Record 记录一个请求完成事件并写入归档队列。
func (r *Recorder) Record(e Event) {
	if r == nil {
		return
	}
	e.Credit = usage.NormalizeCredit(e.Credit)
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if e.Outcome == "" {
		if e.Status == 200 && e.OK {
			e.Outcome = OutcomeSuccess
		} else {
			e.Outcome = OutcomeHTTPError
		}
	}
	r.mu.Lock()
	if e.RequestID != "" {
		delete(r.active, e.RequestID)
	}
	if p, ok := r.amend[e.RequestID]; ok && e.RequestID != "" {
		delete(r.amend, e.RequestID)
		if !e.HasCredit {
			e.Credit, e.HasCredit = p.credit, true
			if p.unit != "" {
				e.CreditUnit = p.unit
			}
		}
	}
	if r.inFlight > 0 {
		r.inFlight--
	}
	r.completed++
	if e.OK {
		r.succeeded++
	}
	if e.Status >= 200 && e.Status < 300 {
		r.httpSuccess++
	}
	r.durationSum += e.DurationMs
	r.recent = append([]Event{e}, r.recent...)
	if len(r.recent) > recentLimit {
		r.recent = r.recent[:recentLimit]
	}
	r.mu.Unlock()
	r.archive.Append(e.Time, e)
}

// AmendCredit 为已完成但当时未确认积分的请求补记稍后结算的积分（如千问办公按轮账单延迟入账）。
// 内存里原地更新最近记录；归档追加一条修正记录，读取时按请求 ID 合并。原记录还没写入时先暂存，
// 等 Record 落该请求时直接合并。
func (r *Recorder) AmendCredit(requestID string, credit float64, unit string) {
	if r == nil || requestID == "" {
		return
	}
	credit = usage.NormalizeCredit(credit)
	var amend *Event
	r.mu.Lock()
	found := false
	for i := range r.recent {
		if r.recent[i].RequestID != requestID {
			continue
		}
		found = true
		e := &r.recent[i]
		if e.HasCredit {
			break
		}
		e.Credit, e.HasCredit = credit, true
		if unit != "" {
			e.CreditUnit = unit
		}
		cp := *e
		amend = &cp
		break
	}
	if !found {
		if r.amend == nil {
			r.amend = map[string]pendingCredit{}
		}
		r.amend[requestID] = pendingCredit{credit: credit, unit: unit}
	}
	r.mu.Unlock()
	if amend != nil {
		amend.CreditAmend = true
		r.archive.Append(amend.Time, amend)
	}
}

// Snapshot 返回进程内指标和归档状态。
func (r *Recorder) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{}
	}
	r.mu.Lock()
	s := Snapshot{
		StartedAt: r.started,
		Completed: r.completed,
		InFlight:  r.inFlight,
		Succeeded: r.succeeded,
		Recent:    append([]Event(nil), r.recent...),
	}
	if r.completed > 0 {
		s.Failed = r.completed - r.succeeded
		s.SuccessRate = round1(float64(r.succeeded) / float64(r.completed) * 100)
		s.HTTPSuccessRate = round1(float64(r.httpSuccess) / float64(r.completed) * 100)
		s.AvgDurationMs = float64(r.durationSum) / float64(r.completed)
	}
	r.mu.Unlock()
	s.Archive = r.archive.Stats()
	return s
}

// ReadArchive 返回最近的归档事件（按时间倒序）。limit<=0 时回落 200，最大 1000。
// 归档关着时返回空（面板改用内存里的最近 100 条），即使磁盘上还留着关之前的文件。
func (r *Recorder) ReadArchive(limit int, filter Filter) ([]Event, error) {
	if r == nil || !r.archive.Enabled() {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > defaultReadMax {
		limit = defaultReadMax
	}
	// 多读一倍条数：积分修正记录与原记录成对出现，合并后仍能凑满 limit 条。
	rows, _, err := logarchive.Read(r.archive, logarchive.Query[Event]{
		Limit: limit * 2, From: filter.From, To: filter.To,
		Time: func(e Event) time.Time { return e.Time },
		Keep: filter.match,
	})
	if err != nil {
		return nil, err
	}
	amends := map[string]Event{}
	for _, e := range rows {
		if !e.CreditAmend || e.RequestID == "" {
			continue
		}
		if cur, ok := amends[e.RequestID]; !ok || e.HasCredit && !cur.HasCredit {
			amends[e.RequestID] = e
		}
	}
	merged := make([]Event, 0, len(rows))
	for _, e := range rows {
		if e.CreditAmend {
			continue
		}
		if !e.HasCredit {
			if a, ok := amends[e.RequestID]; ok && a.HasCredit {
				e.Credit, e.HasCredit = a.Credit, true
				if a.CreditUnit != "" {
					e.CreditUnit = a.CreditUnit
				}
			}
		}
		merged = append(merged, e)
	}
	if len(merged) > limit {
		merged = merged[:limit]
	}
	for i := range merged {
		merged[i].Credit = usage.NormalizeCredit(merged[i].Credit)
	}
	return merged, nil
}

// ArchiveStats 归档的存储状态（不带内存指标，面板「日志留存」用）。
func (r *Recorder) ArchiveStats() ArchiveStats {
	if r == nil {
		return ArchiveStats{}
	}
	return r.archive.Stats()
}

// SetArchive 运行中改归档的开关、保留天数（0 = 永久）和容量上限，面板保存配置即生效。
func (r *Recorder) SetArchive(enabled bool, days int, maxBytes int64) {
	if r == nil {
		return
	}
	r.archive.Reconfigure(enabled, days, maxBytes)
}

// ClearArchive 删掉全部请求归档文件（内存里的指标和最近 100 条不动）。
func (r *Recorder) ClearArchive() error {
	if r == nil {
		return nil
	}
	return r.archive.Clear()
}

// Close 刷盘并停止后台归档。
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.archive.Close()
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func (f Filter) match(e Event) bool {
	if f.Outcome != "" && e.Outcome != f.Outcome {
		return false
	}
	if !containsFold(e.Account, f.Account) {
		return false
	}
	if !containsFold(e.Model, f.Model) {
		return false
	}
	if !containsFold(e.ClientIP, f.ClientIP) {
		return false
	}
	if !containsFold(e.UserAgent, f.UserAgent) {
		return false
	}
	if !containsFold(e.APIKey, f.APIKey) {
		return false
	}
	if !f.From.IsZero() && e.Time.Before(f.From) {
		return false
	}
	if !f.To.IsZero() && e.Time.After(f.To) {
		return false
	}
	return true
}

// containsFold 大小写不敏感的子串匹配；needle 为空视为命中（不筛该字段）。
func containsFold(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}
