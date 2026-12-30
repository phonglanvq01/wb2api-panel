// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package reqlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecorderMetricsAndRecent(t *testing.T) {
	r := New(Config{})
	r.Begin()
	r.Record(Event{RequestID: "ok", Status: 200, OK: true, Outcome: OutcomeSuccess, DurationMs: 10})
	r.Begin()
	r.Record(Event{RequestID: "bad", Status: 429, OK: false, Outcome: OutcomeHTTPError, DurationMs: 30})

	s := r.Snapshot()
	if s.Completed != 2 || s.InFlight != 0 || s.Succeeded != 1 || s.Failed != 1 {
		t.Fatalf("counts = %+v", s)
	}
	if s.SuccessRate != 50 || s.HTTPSuccessRate != 50 || s.AvgDurationMs != 20 {
		t.Fatalf("rates = success:%v http:%v avg:%v", s.SuccessRate, s.HTTPSuccessRate, s.AvgDurationMs)
	}
	if len(s.Recent) != 2 || s.Recent[0].RequestID != "bad" || s.Recent[1].RequestID != "ok" {
		t.Fatalf("recent = %+v, want newest first", s.Recent)
	}
}

func TestArchiveRotationReadAndFilter(t *testing.T) {
	dir := t.TempDir()
	r := New(Config{Enabled: true, Dir: dir, FileMaxBytes: 120, MaxBytes: 1 << 20, RetentionDays: 7})
	base := time.Now().Add(-time.Minute)
	for i := 0; i < 12; i++ {
		r.Record(Event{
			Time:       base.Add(time.Duration(i) * time.Second),
			RequestID:  "multi-" + string(rune('a'+i)),
			Model:      "glm-5.3",
			Account:    "账号(uid8)",
			Status:     200,
			OK:         true,
			Outcome:    OutcomeSuccess,
			DurationMs: int64(i + 1),
		})
	}
	r.Record(Event{
		Time:       base.Add(20 * time.Second),
		RequestID:  "other",
		Model:      "other-model",
		Status:     500,
		Outcome:    OutcomeHTTPError,
		DurationMs: 99,
	})
	r.Close()

	stats := r.Snapshot().Archive
	if !stats.Enabled || stats.Files < 2 || stats.Bytes == 0 || stats.DroppedWrites != 0 {
		t.Fatalf("archive stats = %+v", stats)
	}
	rows, err := r.ReadArchive(5, Filter{Model: "glm"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || rows[0].RequestID != "multi-l" || rows[4].RequestID != "multi-h" {
		t.Fatalf("filtered rows = %+v", rows)
	}
}

// ReadArchive 的契约是「按事件时间倒序返回最近记录」，与归档文件的 mtime 无关。
// 快速轮转（FileMaxBytes 很小）时同一秒内会写出多个文件，Linux 下这些文件的 mtime
// 可能完全相同；把归档目录整体拷贝 / 恢复备份也会打乱 mtime。此用例把所有归档文件的
// mtime 改成与事件时间相反的顺序，钉住「只能按事件时间排序」。
func TestReadArchiveOrdersByEventTimeNotFileMtime(t *testing.T) {
	dir := t.TempDir()
	r := New(Config{Enabled: true, Dir: dir, FileMaxBytes: 1, MaxBytes: 1 << 20, RetentionDays: 7})
	base := time.Now().Add(-time.Hour)
	const n = 5
	for i := 0; i < n; i++ {
		r.Record(Event{
			Time:      base.Add(time.Duration(i) * time.Second),
			RequestID: "ev-" + string(rune('a'+i)),
			Model:     "glm-5.3",
			Status:    200,
			OK:        true,
			Outcome:   OutcomeSuccess,
		})
	}
	r.Close()

	// FileMaxBytes=1 让每个事件独占一个归档文件：基准文件 requests-<day>.jsonl 装的是
	// 最早的事件，字典序却排在 requests-<day>.N.jsonl 之后。按 os.ReadDir 顺序递增地
	// 设置 mtime，最早事件所在文件就拿到最大 mtime、被放在最后读取。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != n {
		t.Fatalf("归档文件数 = %d, want %d", len(entries), n)
	}
	stamp := time.Unix(1700000000, 0)
	for i, e := range entries {
		ts := stamp.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(filepath.Join(dir, e.Name()), ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := r.ReadArchive(n, Filter{Model: "glm"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(rows))
	for _, e := range rows {
		got = append(got, e.RequestID)
	}
	if len(rows) != n {
		t.Fatalf("rows = %d, want %d", len(rows), n)
	}
	for i := range rows {
		want := "ev-" + string(rune('a'+n-1-i))
		if rows[i].RequestID != want {
			t.Fatalf("rows[%d] = %s, want %s（须按事件时间倒序，与文件 mtime 无关）\n got %v", i, rows[i].RequestID, want, got)
		}
	}
}

// 来源字段随事件落盘并可被 client_ip / user_agent 过滤（包含匹配、大小写不敏感）。
func TestArchiveFilterByClientInfo(t *testing.T) {
	dir := t.TempDir()
	r := New(Config{Enabled: true, Dir: dir, MaxBytes: 1 << 20, RetentionDays: 7})
	base := time.Now().Add(-time.Minute)
	rows := []Event{
		{RequestID: "a", Model: "glm-5.3", Status: 200, OK: true, Outcome: OutcomeSuccess,
			ClientIP: "203.0.113.7", UserAgent: "python-requests/2.31.0"},
		{RequestID: "b", Model: "glm-5.3", Status: 200, OK: true, Outcome: OutcomeSuccess,
			ClientIP: "198.51.100.4", UserAgent: "Mozilla/5.0 Chrome/120.0.0.0"},
		{RequestID: "c", Model: "glm-5.3", Status: 200, OK: true, Outcome: OutcomeSuccess},
	}
	for i, e := range rows {
		e.Time = base.Add(time.Duration(i) * time.Second)
		r.Record(e)
	}
	r.Close()

	got, err := r.ReadArchive(10, Filter{ClientIP: "203.0.113."})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RequestID != "a" {
		t.Fatalf("client ip filter = %+v", got)
	}
	if got[0].UserAgent != "python-requests/2.31.0" {
		t.Fatalf("user agent not persisted: %+v", got[0])
	}

	// UA 片段过滤大小写不敏感（面板搜索框直接传用户输入）。
	got, err = r.ReadArchive(10, Filter{UserAgent: "chrome/120"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RequestID != "b" {
		t.Fatalf("ua filter = %+v", got)
	}

	// 来源为空的旧事件不该被非空来源条件误命中。
	got, err = r.ReadArchive(10, Filter{ClientIP: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("unmatched ip filter = %+v", got)
	}
}

// 时间区间过滤（「今天」/「自定义」）：闭区间，任一侧为零值即该侧不设界。
func TestArchiveFilterByTimeRange(t *testing.T) {
	dir := t.TempDir()
	r := New(Config{Enabled: true, Dir: dir, MaxBytes: 1 << 20, RetentionDays: 30})
	base := time.Now().Add(-72 * time.Hour).Truncate(time.Minute)
	ids := []string{"d3", "d2", "d1", "now"}
	for i, id := range ids {
		r.Record(Event{
			Time: base.Add(time.Duration(i) * 24 * time.Hour), RequestID: id,
			Status: 200, OK: true, Outcome: OutcomeSuccess,
		})
	}
	r.Close()

	rows, err := r.ReadArchive(10, Filter{From: base.Add(24 * time.Hour), To: base.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(rows))
	for _, e := range rows {
		got = append(got, e.RequestID)
	}
	// 倒序返回，闭区间命中 d2、d1。
	if len(got) != 2 || got[0] != "d1" || got[1] != "d2" {
		t.Fatalf("时间区间过滤 = %v, want [d1 d2]", got)
	}

	onlyFrom, err := r.ReadArchive(10, Filter{From: base.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(onlyFrom) != 2 || onlyFrom[0].RequestID != "now" {
		t.Fatalf("仅 From 过滤 = %+v, want 2 条（d1、now）", onlyFrom)
	}

	onlyTo, err := r.ReadArchive(10, Filter{To: base})
	if err != nil {
		t.Fatal(err)
	}
	if len(onlyTo) != 1 || onlyTo[0].RequestID != "d3" {
		t.Fatalf("仅 To 过滤 = %+v, want 仅 d3", onlyTo)
	}

	// 时间区间与其它条件是与关系。
	combined, err := r.ReadArchive(10, Filter{
		From: base.Add(24 * time.Hour), To: base.Add(48 * time.Hour), Outcome: OutcomeHTTPError,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(combined) != 0 {
		t.Fatalf("区间+结果组合应为空（这几条都是成功）: %+v", combined)
	}
}

// TestFilterAPIKey 按密钥名筛（包含匹配，不区分大小写）。
func TestFilterAPIKey(t *testing.T) {
	e := Event{APIKey: "Zhang 三"}
	if !(Filter{APIKey: "zhang"}).match(e) || (Filter{APIKey: "李四"}).match(e) || !(Filter{}).match(e) {
		t.Fatal("密钥名筛选不对")
	}
}

func TestAmendCreditMergesRecentAndArchive(t *testing.T) {
	dir := t.TempDir()
	r := New(Config{Enabled: true, Dir: dir, RetentionDays: 7})
	base := time.Now().Add(-time.Minute)
	r.Record(Event{Time: base, RequestID: "r1", Model: "qwenwork:global:kimi-k3.1-pro", Account: "账号(uid8)", Status: 200, OK: true, Outcome: OutcomeSuccess})
	r.Record(Event{Time: base.Add(time.Second), RequestID: "r2", Model: "qwenwork:global:kimi-k3.1-pro", Account: "账号(uid8)", Status: 200, OK: true, Outcome: OutcomeSuccess, Credit: 0.1, HasCredit: true, CreditUnit: "credits"})
	r.Record(Event{Time: base.Add(2 * time.Second), RequestID: "r3", Model: "other", Status: 200, OK: true, Outcome: OutcomeSuccess})
	r.AmendCredit("r1", 0.25, "credits")
	r.AmendCredit("r2", 9.0, "credits")       // 已有已知积分不覆盖
	r.AmendCredit("r3", 0.5, "credits")       // 无积分单位的普通请求也允许补记
	r.AmendCredit("missing", 0.75, "credits") // 尚未写入：先暂存，Record 时直接合并
	r.Record(Event{Time: base.Add(3 * time.Second), RequestID: "missing", Model: "late", Status: 200, OK: true, Outcome: OutcomeSuccess})

	byID := map[string]Event{}
	for _, e := range r.Snapshot().Recent {
		byID[e.RequestID] = e
	}
	if e := byID["r1"]; !e.HasCredit || e.Credit != 0.25 || e.CreditUnit != "credits" {
		t.Fatalf("r1 recent = %+v", e)
	}
	if e := byID["r2"]; e.Credit != 0.1 {
		t.Fatalf("r2 不应被覆盖: %+v", e)
	}
	if e := byID["missing"]; !e.HasCredit || e.Credit != 0.75 {
		t.Fatalf("missing 暂存补记未合并: %+v", e)
	}
	r.Close()

	rows, err := r.ReadArchive(10, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("归档应合并修正记录，只留 4 条原记录: %d %+v", len(rows), rows)
	}
	byID = map[string]Event{}
	for _, e := range rows {
		byID[e.RequestID] = e
	}
	if e := byID["r1"]; !e.HasCredit || e.Credit != 0.25 || e.CreditUnit != "credits" {
		t.Fatalf("归档 r1 = %+v", e)
	}
	if e := byID["r2"]; e.Credit != 0.1 {
		t.Fatalf("归档 r2 = %+v", e)
	}
	if e := byID["r3"]; !e.HasCredit || e.Credit != 0.5 {
		t.Fatalf("归档 r3 = %+v", e)
	}

	rows, err = r.ReadArchive(10, Filter{Model: "kimi"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("按模型筛选 = %d %v", len(rows), err)
	}
	for _, e := range rows {
		if e.RequestID == "r1" && (!e.HasCredit || e.Credit != 0.25) {
			t.Fatalf("筛选后 r1 丢补记: %+v", e)
		}
	}

	rows, err = r.ReadArchive(2, Filter{})
	if err != nil || len(rows) != 2 || rows[0].RequestID != "missing" || rows[1].RequestID != "r3" {
		t.Fatalf("limit=2 应返回最新两条原记录: %+v %v", rows, err)
	}
}

func TestActiveRequestsLifecycle(t *testing.T) {
	r := New(Config{})
	r.BeginRequest(ActiveRequest{RequestID: "a", Path: "/v1/chat/completions"})
	r.BeginRequest(ActiveRequest{RequestID: "b", Path: "/v1/messages"})
	r.UpdateRequest("a", func(a *ActiveRequest) { a.Model = "m1"; a.Account = "acct"; a.APIKey = "k" })
	active := r.ActiveRequests()
	if len(active) != 2 {
		t.Fatalf("active=%d, want 2", len(active))
	}
	for _, a := range active {
		if a.RequestID == "a" && (a.Model != "m1" || a.Account != "acct" || a.APIKey != "k") {
			t.Fatalf("UpdateRequest 未生效: %+v", a)
		}
	}
	r.Record(Event{RequestID: "a", Status: 200, OK: true, DurationMs: 5})
	if got := r.ActiveRequests(); len(got) != 1 || got[0].RequestID != "b" {
		t.Fatalf("Record 后应只留 b: %+v", got)
	}
	// 空 ID 不登记
	r.BeginRequest(ActiveRequest{})
	if got := r.ActiveRequests(); len(got) != 1 {
		t.Fatalf("空 ID 不应登记: %+v", got)
	}
}
