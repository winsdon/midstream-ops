package notify

import (
	"html"
	"net"
	"net/url"
	"strings"
)

// 本文件只做「Message → 各渠道请求体」的纯转换，不发请求，便于逐渠道断言结构。
//
// 统一规则：msg.rich() 为假时输出与旧版完全一致的纯文本 / markdown，
// 老调用方（账号熔断、测试消息）的展示不变。

// renderDingTalk 钉钉：有链接时用 ActionCard（按钮横排），否则 markdown。
func renderDingTalk(msg Message) map[string]any {
	text := "### " + msg.Title + "\n\n" + msg.Text
	links := msg.safeLinks()
	if len(links) == 0 {
		return map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": msg.Title,
				"text":  text,
			},
		}
	}
	btns := make([]map[string]string, 0, len(links))
	for _, l := range links {
		btns = append(btns, map[string]string{"title": l.Text, "actionURL": l.URL})
	}
	return map[string]any{
		"msgtype": "actionCard",
		"actionCard": map[string]any{
			"title":          msg.Title,
			"text":           text,
			"btnOrientation": "1",
			"btns":           btns,
		},
	}
}

// feishuTemplate 飞书卡片 header 配色。
func feishuTemplate(level Level) string {
	switch level {
	case LevelDanger:
		return "red"
	case LevelWarning:
		return "orange"
	default:
		return "blue"
	}
}

// renderFeishu 飞书：卡片消息用 interactive，否则纯文本。
//
// 正文用 plain_text 而不是 lark_md：文案里有站点名、客户名等运营录入的内容，
// lark_md 会把其中的 * _ [ ] 当成标记，plain_text 原样显示更可靠。
func renderFeishu(msg Message) map[string]any {
	if !msg.rich() {
		return map[string]any{
			"msg_type": "text",
			"content":  map[string]string{"text": msg.Title + "\n" + msg.Text},
		}
	}
	elements := []any{
		map[string]any{
			"tag":  "div",
			"text": map[string]string{"tag": "plain_text", "content": msg.Text},
		},
	}
	if links := msg.safeLinks(); len(links) > 0 {
		actions := make([]any, 0, len(links))
		for i, l := range links {
			kind := "default"
			if i == 0 {
				kind = "primary"
			}
			actions = append(actions, map[string]any{
				"tag":  "button",
				"text": map[string]string{"tag": "plain_text", "content": l.Text},
				"type": kind,
				"url":  l.URL,
			})
		}
		elements = append(elements, map[string]any{"tag": "action", "actions": actions})
	}
	return map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"config": map[string]any{"wide_screen_mode": true},
			"header": map[string]any{
				"title":    map[string]string{"tag": "plain_text", "content": msg.Title},
				"template": feishuTemplate(msg.Level),
			},
			"elements": elements,
		},
	}
}

// renderTelegram Telegram：卡片消息用 HTML + 内联 URL 按钮，否则纯文本。
// 返回值不含 chat_id，由调用方补上。
//
// Telegram 会拒收指向 localhost / 内网的按钮 URL（整条消息 400），所以这类链接
// 降级成正文里的一行文字 —— 宁可不能点，也不能让告警整条发不出去。
func renderTelegram(msg Message) map[string]any {
	if !msg.rich() {
		return map[string]any{"text": msg.Title + "\n" + msg.Text}
	}
	var b strings.Builder
	b.WriteString("<b>" + html.EscapeString(msg.Title) + "</b>\n")
	b.WriteString(html.EscapeString(msg.Text))

	var rows [][]map[string]string
	for _, l := range msg.safeLinks() {
		if isPublicURL(l.URL) {
			rows = append(rows, []map[string]string{{"text": l.Text, "url": l.URL}})
			continue
		}
		b.WriteString("\n" + html.EscapeString(l.Text) + "：" + html.EscapeString(l.URL))
	}
	out := map[string]any{
		"text":                     b.String(),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if len(rows) > 0 {
		out["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	return out
}

// isPublicURL 粗判 URL 是否可被 Telegram 接受为按钮：主机不是 localhost、
// 不是私网/回环 IP、且是带点的域名。判断宁严勿宽（误判只是降级为文字）。
func isPublicURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified())
	}
	return strings.Contains(host, ".")
}

// emailColor 邮件标题色，与飞书卡片配色同档。
func emailColor(level Level) string {
	switch level {
	case LevelDanger:
		return "#d93026"
	case LevelWarning:
		return "#e37400"
	default:
		return "#1a73e8"
	}
}

// renderEmailText 邮件纯文本部分（不支持 HTML 的客户端看到它）。
func renderEmailText(msg Message) string {
	var b strings.Builder
	b.WriteString(msg.Title + "\n\n" + msg.Text + "\n")
	for _, l := range msg.safeLinks() {
		b.WriteString("\n" + l.Text + "：" + l.URL)
	}
	return b.String()
}

// renderEmailHTML 邮件 HTML 部分。所有插值都经过 html.EscapeString。
func renderEmailHTML(msg Message) string {
	var b strings.Builder
	b.WriteString(`<div style="font-family:-apple-system,'PingFang SC','Microsoft YaHei',sans-serif;max-width:560px;border:1px solid #e5e7eb;border-radius:8px;overflow:hidden">`)
	b.WriteString(`<div style="background:` + emailColor(msg.Level) + `;color:#fff;padding:12px 16px;font-size:16px;font-weight:600">`)
	b.WriteString(html.EscapeString(msg.Title))
	b.WriteString(`</div><div style="padding:16px;font-size:14px;line-height:1.7;color:#111827;white-space:pre-wrap">`)
	b.WriteString(html.EscapeString(msg.Text))
	b.WriteString(`</div>`)
	if links := msg.safeLinks(); len(links) > 0 {
		b.WriteString(`<div style="padding:0 16px 16px">`)
		for _, l := range links {
			b.WriteString(`<a href="` + html.EscapeString(l.URL) + `" style="display:inline-block;margin:0 8px 8px 0;padding:8px 14px;border-radius:6px;background:#1a73e8;color:#fff;text-decoration:none;font-size:14px">`)
			b.WriteString(html.EscapeString(l.Text))
			b.WriteString(`</a>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}
