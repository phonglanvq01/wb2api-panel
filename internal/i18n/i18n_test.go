// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package i18n

import (
	"reflect"
	"testing"
)

func TestTextExact(t *testing.T) {
	if got := Text("余额不足"); got != "Insufficient balance" {
		t.Fatalf("精确匹配失败：got %q", got)
	}
	if got := Text("代理池不存在："); got != "Proxy pool not found: " {
		t.Fatalf("前缀词条匹配失败：got %q", got)
	}
}

func TestTextTemplate(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"未知上游：runway", "Unknown upstream: runway"},
		{`models.blocked[2]: "x y" 最长 10 个字符`, `models.blocked[2]: "x y" can be at most 10 characters`},
		{"查询失败：余额不足", "Query failed: Insufficient balance"},
		// 词典里只有前缀词条（Go 用字符串拼接拼出来的文案）也要能翻。
		{"代理池不存在：nope", "Proxy pool not found: nope"},
		{"换了号（上一轮在 b(2)），部分模型按号缓存", "Switched account (previous round on b(2)); some models are cached per account"},
		{"换了模型（上一轮是 gpt-5）", "Switched model (previous was gpt-5)"},
	}
	for _, c := range cases {
		if got := Text(c.in); got != c.want {
			t.Errorf("Text(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
	// 捕获组里的中文会被再翻译一层。
	if got := Text("未知上游：余额不足"); got != "Unknown upstream: Insufficient balance" {
		t.Errorf("递归翻译占位符失败：got %q", got)
	}
}

func TestTextNoCJKFastPath(t *testing.T) {
	for _, s := range []string{"", "invalid json: unexpected EOF", "12345", "Unknown upstream: x"} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q，期望原样返回", s, got)
		}
	}
}

func TestTextUnknownPassthrough(t *testing.T) {
	in := "这是一条词典里没有的中文"
	if got := Text(in); got != in {
		t.Errorf("未知串应原样返回，got %q", got)
	}
}

func TestJSONDeep(t *testing.T) {
	in := map[string]any{
		"ok":    false,
		"error": "代理池不存在：nope",
		"nested": map[string]any{
			"note":  "余额不足",
			"count": 3,
			"list":  []any{"未知", "plain ascii", map[string]any{"reason": "没有可用账号：请先在面板添加账号再查询"}},
		},
		"list": []string{"失败", "ok"},
	}
	got := JSON(in).(map[string]any)

	if got["ok"] != false {
		t.Errorf("布尔值被改动：%v", got["ok"])
	}
	if got["error"] != "Proxy pool not found: nope" {
		t.Errorf("顶层字符串未翻译：%q", got["error"])
	}
	nested := got["nested"].(map[string]any)
	if nested["note"] != "Insufficient balance" {
		t.Errorf("嵌套 map 未翻译：%q", nested["note"])
	}
	if _, ok := nested["note"].(string); !ok {
		t.Errorf("值类型变了：%T", nested["note"])
	}
	if nested["count"] != 3 {
		t.Errorf("数字被改动：%v", nested["count"])
	}
	list := nested["list"].([]any)
	if list[0] != "Unknown" {
		t.Errorf("嵌套切片未翻译：%v", list[0])
	}
	if list[1] != "plain ascii" {
		t.Errorf("纯 ASCII 不应被改动：%v", list[1])
	}
	if inner := list[2].(map[string]any); inner["reason"] != "No available accounts: please add accounts in the panel before querying" {
		t.Errorf("切片内的 map 未翻译：%v", inner["reason"])
	}
	// 键不能被翻译。
	if _, ok := got["error"]; !ok {
		t.Errorf("键被改动了：%v", got)
	}
	// 切片元素类型要保持一致（[]string 仍是 []string）。
	strs := got["list"].([]string)
	if !reflect.DeepEqual(strs, []string{"Failed", "ok"}) {
		t.Errorf("[]string 翻译结果不对：%v", strs)
	}
	// 原入参不能被就地改动（只改返回副本）。
	if in["error"] != "代理池不存在：nope" {
		t.Errorf("入参被就地修改了")
	}
}

type testRow struct {
	UID  string `json:"uid"`
	Note string `json:"note"`
	Skip int    `json:"skip"`
}

// plainRow 模仿 proxies.Line：带一个普通未导出字段，按值拷贝是安全的，照常翻译。
type plainRow struct {
	UID  string `json:"uid"`
	Note string `json:"note"`
	full string
}

func TestJSONStructAndOpaque(t *testing.T) {
	row := testRow{UID: "u1", Note: "余额不足", Skip: 2}
	got := JSON(row).(testRow)
	if got.Note != "Insufficient balance" || got.UID != "u1" || got.Skip != 2 {
		t.Errorf("结构体翻译不对：%+v", got)
	}
	// 只有普通未导出字段的数据结构（proxies.Line 这种）也照常翻。
	p := plainRow{UID: "u2", Note: "余额不足", full: "keep"}
	if got := JSON(p).(plainRow); got.Note != "Insufficient balance" || got.full != "keep" || got.UID != "u2" {
		t.Errorf("普通结构体翻译不对：%+v", got)
	}
	// nil 与标量原样返回。
	if JSON(nil) != nil {
		t.Errorf("nil 应返回 nil")
	}
	if JSON(42) != 42 {
		t.Errorf("标量应原样返回")
	}
}
