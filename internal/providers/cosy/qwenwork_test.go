// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package cosy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQwenWorkInfoJSONIntl(t *testing.T) {
	raw, err := qwenWorkInfoJSON(QwenWorkIdentity{
		UID: "u1", Name: "Name", Email: "e@example.com", SecurityOauthToken: "tok",
		Intl: true, OrganizationTags: []string{"Alibaba"}, DataPolicyAgreed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["uid"] != "u1" || got["security_oauth_token"] != "tok" || got["organization_id"] != "" {
		t.Fatalf("国际载荷基础字段异常: %s", raw)
	}
	if got["data_policy_agreed"] != true {
		t.Fatalf("国际载荷缺 data_policy_agreed: %s", raw)
	}
	tags, ok := got["organization_tags"].([]any)
	if !ok || len(tags) != 1 || tags[0] != "Alibaba" {
		t.Fatalf("国际载荷 organization_tags 异常: %s", raw)
	}
	// 官方签名器输入字段顺序：uid、security_oauth_token、organization_id、organization_tags、data_policy_agreed。
	text := string(raw)
	last := -1
	for _, key := range []string{`"uid"`, `"security_oauth_token"`, `"organization_id"`, `"organization_tags"`, `"data_policy_agreed"`} {
		idx := strings.Index(text, key)
		if idx <= last {
			t.Fatalf("国际载荷字段顺序不符合官方签名器输入: %s", raw)
		}
		last = idx
	}
	// 空标签也要序列化为 [] 而非 null。
	raw, err = qwenWorkInfoJSON(QwenWorkIdentity{UID: "u1", SecurityOauthToken: "tok", Intl: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"organization_tags":[]`) || !strings.Contains(string(raw), `"data_policy_agreed":false`) {
		t.Fatalf("国际载荷空标签/未同意序列化异常: %s", raw)
	}
}

func TestQwenWorkInfoJSONCNUnchanged(t *testing.T) {
	raw, err := qwenWorkInfoJSON(QwenWorkIdentity{UID: "u1", Name: "Name", Email: "e@example.com", SecurityOauthToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"organization_tags", "data_policy_agreed", "organization_id"} {
		if _, ok := got[key]; ok {
			t.Fatalf("国内个人载荷不应新增 %s: %s", key, raw)
		}
	}
	if got["uid"] != "u1" || got["security_oauth_token"] != "tok" || got["name"] != "Name" {
		t.Fatalf("国内个人载荷异常: %s", raw)
	}
}

func TestQwenWorkHeadersMachineAndPolicy(t *testing.T) {
	identity := QwenWorkIdentity{UID: "u1", SecurityOauthToken: "tok", Intl: true, DataPolicyAgreed: false}
	sess := NewQwenWorkSession(identity, "m1", "x86_64_linux", "1.1.75")
	sess.MachineToken = "mt-1"
	sess.MachineType = "9"
	sess.MachineCode = "mc-1"
	sess.MachineHostname = "host-1"
	h := QwenWorkHeaders(sess, "/algo/api/v2/model/list", "")
	if h.Get("Cosy-Data-Policy") != "disagree" {
		t.Fatalf("未同意数据共享应发送 disagree: %q", h.Get("Cosy-Data-Policy"))
	}
	if h.Get("Cosy-MachineCode") != "mc-1" || h.Get("Cosy-MachineHostname") != "host-1" ||
		h.Get("Cosy-Machinetoken") != "mt-1" || h.Get("Cosy-Machinetype") != "9" {
		t.Fatalf("机器身份头异常: %v", h)
	}
	// 缺省仍保持国内旧行为：MachineToken=MachineID、MachineType=5、同意数据共享、不发机器码/主机名。
	legacy := NewQwenWorkSession(QwenWorkIdentity{UID: "u1", SecurityOauthToken: "tok", DataPolicyAgreed: true}, "m1", "x86_64_linux", "1.1.52")
	lh := QwenWorkHeaders(legacy, "/algo/api/v2/model/list", "")
	if lh.Get("Cosy-Data-Policy") != "agree" || lh.Get("Cosy-Machinetoken") != "m1" || lh.Get("Cosy-Machinetype") != "5" {
		t.Fatalf("旧版 COSY 头异常: %v", lh)
	}
	if lh.Get("Cosy-MachineCode") != "" || lh.Get("Cosy-MachineHostname") != "" {
		t.Fatalf("缺省不应发送机器码/主机名: %v", lh)
	}
}
