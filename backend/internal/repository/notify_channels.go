package repository

import (
	"encoding/json"
	"strings"
)

// 对象级通知渠道（providers.notify_channels / customers.notify_channels）在库里存
// JSON 数组文本。不用 TEXT[]：store 层是 database/sql + rebind 薄壳，数组列需要
// 驱动专用的扫描类型，而 JSON 文本两边都零依赖。

// EncodeChannels 规范化（去空白、去重、保序）后编码为 JSON 数组；nil 编码为 "[]"。
func EncodeChannels(list []string) string {
	raw, _ := json.Marshal(CleanChannels(list))
	return string(raw)
}

// DecodeChannels 解码 JSON 数组；空串或脏数据返回空切片（= 跟随全局），不报错——
// 一条坏数据不该让整张供应商列表读不出来。
func DecodeChannels(raw string) []string {
	var list []string
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &list) != nil {
		return []string{}
	}
	return CleanChannels(list)
}

// CleanChannels 去空白、去重、保序；永不返回 nil。
func CleanChannels(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, c := range list {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
