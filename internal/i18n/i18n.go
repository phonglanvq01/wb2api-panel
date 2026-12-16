// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// Package i18n 把后端发出的中文文案换成英文。
//
// 面板前端有自己的翻译层（web/src/lib/i18n-server.ts），但 /agent/* 这类纯 JSON
// 接口没有前端兜底，中文会直接漏给调用方。这里用同一份词典（en_gen.go 由
// scripts/gen-i18n-go.mjs 从 TS 文件生成）在服务端做同样的翻译：
//   - 整串精确匹配走 exactEN；
//   - Go fmt 模板（如 "未知上游：%s"）编译成锚定正则，捕获组按 {0}、{1} 填回去；
//   - 填回去的参数再递归翻译一层（上限 3 层，与 TS 侧一致）；
//   - 词典里那些只写了前缀的词条（如 "代理池不存在："）按前缀剥掉再翻后半段，
//     因为这类文案是 Go 用拼接而非 fmt 模板拼出来的；
//   - 不含汉字的串直接返回，不查表。
//
// 只翻译值，不翻译 JSON 的键；只影响展示，不改变任何业务判定。
package i18n

import (
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// template 是词典里的一条 Go fmt 模板与它的英文译文，字段由生成器写入。
type template struct {
	src string
	en  string
}

// compiledTemplate 是一条编译好的模板：src 转成的锚定正则 + 英文译文。
type compiledTemplate struct {
	re *regexp.Regexp
	en string
}

var (
	// verbRE 匹配 Go fmt 动词的前缀形式（可带 [n] 序号、旗标、宽度、精度），与 TS 侧一致。
	verbRE = regexp.MustCompile(`^%(?:\[[0-9]+\])?[+\-# 0]*[0-9]*(?:\.[0-9]+)?([a-zA-Z])`)
	// placeholderRE 匹配英文译文里的占位符 {0}、{1}…。
	placeholderRE = regexp.MustCompile(`\{(\d+)\}`)

	compiledOnce sync.Once
	compiled     []compiledTemplate

	prefixesOnce sync.Once
	prefixKeys   []string

	// opaqueTypes 缓存"含非导出字段的结构体"，这类类型整块跳过（见 deepValue）。
	opaqueTypes sync.Map
)

// maxDepth 递归翻译层数上限，与 TS 侧 translateServerText / translateDeep 一致。
const maxDepth = 3

// hasCJK 判断串里有没有汉字；没汉字的串不可能命中词典，直接跳过。
func hasCJK(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

// compileTemplate 把 Go fmt 模板转成锚定正则，口径照抄 TS 的 compileTemplate：
// %q 只吃带引号的串，%d 吃整数，%g/%f 吃浮点，其余动词（%s、%w、%v、%.120s…）
// 吃任意内容；%% 是字面量 %，其余字符转义后原样匹配。
func compileTemplate(t template) compiledTemplate {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(t.src); {
		r, size := utf8.DecodeRuneInString(t.src[i:])
		if r == '%' {
			if i+1 < len(t.src) && t.src[i+1] == '%' {
				b.WriteString("%")
				i += 2
				continue
			}
			if m := verbRE.FindStringSubmatchIndex(t.src[i:]); m != nil {
				switch t.src[i+m[2] : i+m[3]] {
				case "q":
					b.WriteString(`("(?:[^"\\]|\\.)*")`)
				case "d":
					b.WriteString(`(-?\d+)`)
				case "g", "f":
					b.WriteString(`(-?\d+(?:\.\d+)?)`)
				default:
					b.WriteString(`([\s\S]*?)`)
				}
				i += m[1]
				continue
			}
		}
		b.WriteString(regexp.QuoteMeta(string(r)))
		i += size
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		// 词典是生成出来的，编不过只可能是生成器的 bug；退化成只认原文，别把接口打挂。
		return compiledTemplate{re: regexp.MustCompile(`^` + regexp.QuoteMeta(t.src) + `$`), en: t.en}
	}
	return compiledTemplate{re: re, en: t.en}
}

// templatesOnce 懒编译词典里的模板，与 TS 侧 templates() 的懒编译语义一致。
func templatesOnce() []compiledTemplate {
	compiledOnce.Do(func() {
		compiled = make([]compiledTemplate, 0, len(templates))
		for _, t := range templates {
			compiled = append(compiled, compileTemplate(t))
		}
	})
	return compiled
}

// prefixKeysOnce 收集可以做前缀匹配的词条，按长度从长到短排（取最长前缀）。
//
// 只收以冒号结尾的词条（"代理池不存在："、"查询失败: " 这类）：Go 侧这些文案是
// 用字符串拼接而非 fmt 模板拼出来的，整串精确匹配不到，得剥掉前缀再翻后半段。
func prefixKeysOnce() []string {
	prefixesOnce.Do(func() {
		for k := range exactEN {
			if !hasCJK(k) || !isMessagePrefix(k) {
				continue
			}
			prefixKeys = append(prefixKeys, k)
		}
		sort.Slice(prefixKeys, func(i, j int) bool {
			if len(prefixKeys[i]) != len(prefixKeys[j]) {
				return len(prefixKeys[i]) > len(prefixKeys[j])
			}
			return prefixKeys[i] < prefixKeys[j]
		})
	})
	return prefixKeys
}

// isMessagePrefix 判断词条是不是"冒号结尾的消息前缀"。
func isMessagePrefix(k string) bool {
	return strings.HasSuffix(k, "：") || strings.HasSuffix(k, ":")
}

// fill 把英文译文里的 {N} 换成第 N 个捕获组，并对参数再翻译一层。
func fill(en string, groups []string, depth int) string {
	return placeholderRE.ReplaceAllStringFunc(en, func(tok string) string {
		idx, err := strconv.Atoi(placeholderRE.FindStringSubmatch(tok)[1])
		if err != nil || idx+1 >= len(groups) {
			return ""
		}
		return translate(groups[idx+1], depth+1)
	})
}

// translate 是 Text 的内部实现，带当前递归层数。
func translate(s string, depth int) string {
	if depth > maxDepth || !hasCJK(s) {
		return s
	}
	if en, ok := exactEN[s]; ok {
		return en
	}
	for _, t := range templatesOnce() {
		if m := t.re.FindStringSubmatch(s); m != nil {
			return fill(t.en, m, depth)
		}
	}
	// 词条只写了前缀（Go 侧是字符串拼接而非 fmt 模板）：翻前缀，后半段再翻一次。
	for _, k := range prefixKeysOnce() {
		if len(k) >= len(s) || !strings.HasPrefix(s, k) {
			continue
		}
		return exactEN[k] + translate(s[len(k):], depth+1)
	}
	return s
}

// Text 翻译一条后端文案；词典里没有的串原样返回。
func Text(s string) string {
	return translate(s, 0)
}

// JSON 递归翻译 JSON 载荷里的字符串值（键不动），对应 TS 的 translateDeep。
//
// 支持 map（字符串键）、切片、数组、接口、指针与结构体：结构体按字段值翻译，
// 但含非导出字段的类型整块跳过（time.Time、带锁的结构等，拷贝它们不安全）。
// 数字、布尔等标量原样返回。返回值的类型与入参一致，可直接交给 json.Marshal。
func JSON(v any) any {
	if v == nil {
		return nil
	}
	out := deepValue(reflect.ValueOf(v), 0)
	if !out.IsValid() {
		return nil
	}
	return out.Interface()
}

// unsafeTypes 缓存"不能按值拷贝的结构体"（含锁、原子变量等，见 isCopySafe）。
var unsafeTypes sync.Map

// isCopySafe 判断结构体能否按值复制后逐字段翻译。
//
// 带锁或原子变量的结构（sync.Mutex、atomic.Bool…）复制一份会出问题（go vet 的
// copylocks 也会报），这类类型整块跳过；只带普通未导出字段的数据结构（例如
// proxies.Line）按值复制是安全的，照常逐字段翻译。
func isCopySafe(t reflect.Type) bool {
	if cached, ok := unsafeTypes.Load(t); ok {
		return cached.(bool)
	}
	safe := true
	for i := 0; i < t.NumField(); i++ {
		ft := t.Field(i).Type
		if ft.Kind() == reflect.Pointer {
			continue
		}
		if ft.Kind() == reflect.Struct {
			if pkg := ft.PkgPath(); pkg == "sync" || pkg == "sync/atomic" {
				safe = false
				break
			}
			if !isCopySafe(ft) {
				safe = false
				break
			}
		}
	}
	unsafeTypes.Store(t, safe)
	return safe
}

// deepValue 递归翻译一个反射值；返回值的类型与入参相同。
//
// 层数只在容器（map / 切片 / 数组 / 结构体）上累加，与 TS 的 translateDeep 一致：
// 接口和指针只是包装，不算一层。
func deepValue(rv reflect.Value, depth int) reflect.Value {
	if !rv.IsValid() {
		return rv
	}
	switch rv.Kind() {
	case reflect.String:
		if !hasCJK(rv.String()) {
			return rv
		}
		if en := Text(rv.String()); en != rv.String() {
			return reflect.ValueOf(en)
		}
		return rv
	case reflect.Interface:
		if rv.IsNil() {
			return rv
		}
		inner := deepValue(rv.Elem(), depth)
		out := reflect.New(rv.Type()).Elem()
		out.Set(inner)
		return out
	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		out := reflect.New(rv.Type().Elem())
		out.Elem().Set(deepValue(rv.Elem(), depth))
		return out
	case reflect.Map:
		// 只翻译字符串键的 map；非字符串键（如 map[int]string）原样返回。
		if depth > maxDepth || rv.IsNil() || rv.Type().Key().Kind() != reflect.String {
			return rv
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), deepValue(iter.Value(), depth+1))
		}
		return out
	case reflect.Slice:
		if depth > maxDepth || rv.IsNil() {
			return rv
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(deepValue(rv.Index(i), depth+1))
		}
		return out
	case reflect.Array:
		if depth > maxDepth {
			return rv
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		for i := 0; i < out.Len(); i++ {
			out.Index(i).Set(deepValue(out.Index(i), depth+1))
		}
		return out
	case reflect.Struct:
		if depth > maxDepth || !isCopySafe(rv.Type()) {
			return rv
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		for i := 0; i < out.NumField(); i++ {
			if f := out.Field(i); f.CanSet() {
				f.Set(deepValue(f, depth+1))
			}
		}
		return out
	}
	return rv
}
