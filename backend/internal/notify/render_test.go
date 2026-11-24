package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

func cardMsg() Message {
	return Message{
		Title: "余额预警",
		Text:  "站点 <A&B> 余额 ¥3.00 低于 ¥10.00",
		Level: LevelWarning,
		Links: []Link{
			{Text: "打开上游站点", URL: "https://up.example.com"},
			{Text: "在监控后台查看", URL: "http://localhost:8080/providers?id=1"},
			{Text: "恶意", URL: "javascript:alert(1)"},
		},
	}
}

func TestRender_PlainMessageKeepsLegacyFormat(t *testing.T) {
	msg := Message{Title: "T", Text: "body"}

	fs := renderFeishu(msg)
	if fs["msg_type"] != "text" {
		t.Fatalf("飞书纯文本应保持 text，得到 %v", fs["msg_type"])
	}
	if got := fs["content"].(map[string]string)["text"]; got != "T\nbody" {
		t.Fatalf("飞书文本 = %q", got)
	}
	tg := renderTelegram(msg)
	if tg["text"] != "T\nbody" || tg["parse_mode"] != nil {
		t.Fatalf("Telegram 纯文本格式变化: %v", tg)
	}
	dt := renderDingTalk(msg)
	if dt["msgtype"] != "markdown" {
		t.Fatalf("钉钉无链接应为 markdown，得到 %v", dt["msgtype"])
	}
}

func TestRenderFeishu_Card(t *testing.T) {
	raw, _ := json.Marshal(renderFeishu(cardMsg()))
	var got struct {
		MsgType string `json:"msg_type"`
		Card    struct {
			Header struct {
				Template string `json:"template"`
				Title    struct {
					Content string `json:"content"`
				} `json:"title"`
			} `json:"header"`
			Elements []struct {
				Tag     string `json:"tag"`
				Actions []struct {
					URL  string `json:"url"`
					Type string `json:"type"`
				} `json:"actions"`
			} `json:"elements"`
		} `json:"card"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.MsgType != "interactive" || got.Card.Header.Template != "orange" || got.Card.Header.Title.Content != "余额预警" {
		t.Fatalf("卡片头不对: %s", raw)
	}
	if len(got.Card.Elements) != 2 || got.Card.Elements[1].Tag != "action" {
		t.Fatalf("应有正文 + 按钮组: %s", raw)
	}
	acts := got.Card.Elements[1].Actions
	if len(acts) != 2 {
		t.Fatalf("javascript: 链接必须被过滤，按钮数 = %d", len(acts))
	}
	if acts[0].URL != "https://up.example.com" || acts[0].Type != "primary" || acts[1].Type != "default" {
		t.Fatalf("按钮顺序/样式不对: %s", raw)
	}
}

func TestRenderTelegram_CardEscapesAndDegradesPrivateLinks(t *testing.T) {
	out := renderTelegram(cardMsg())
	if out["parse_mode"] != "HTML" {
		t.Fatalf("卡片消息应为 HTML: %v", out)
	}
	text := out["text"].(string)
	if !strings.Contains(text, "&lt;A&amp;B&gt;") {
		t.Fatalf("正文未转义: %s", text)
	}
	if !strings.Contains(text, "http://localhost:8080/providers?id=1") {
		t.Fatalf("localhost 链接应降级为正文文字: %s", text)
	}
	if strings.Contains(text, "javascript") {
		t.Fatalf("javascript: 链接不应出现: %s", text)
	}
	raw, _ := json.Marshal(out["reply_markup"])
	if !strings.Contains(string(raw), "https://up.example.com") || strings.Contains(string(raw), "localhost") {
		t.Fatalf("内联按钮应只含公网链接: %s", raw)
	}
}

func TestRenderDingTalk_ActionCard(t *testing.T) {
	out := renderDingTalk(cardMsg())
	if out["msgtype"] != "actionCard" {
		t.Fatalf("有链接应为 actionCard: %v", out)
	}
	btns := out["actionCard"].(map[string]any)["btns"].([]map[string]string)
	if len(btns) != 2 || btns[0]["actionURL"] != "https://up.example.com" {
		t.Fatalf("按钮不对: %v", btns)
	}
}

func TestRenderEmailHTML_Escapes(t *testing.T) {
	h := renderEmailHTML(cardMsg())
	if strings.Contains(h, "<A&B>") || !strings.Contains(h, "&lt;A&amp;B&gt;") {
		t.Fatalf("HTML 未转义: %s", h)
	}
	if strings.Contains(h, "javascript") {
		t.Fatalf("javascript: 链接不应出现")
	}
	if !strings.Contains(h, `href="https://up.example.com"`) {
		t.Fatalf("缺少按钮链接: %s", h)
	}
}

func TestIsPublicURL(t *testing.T) {
	cases := map[string]bool{
		"https://a.example.com/x": true,
		"http://localhost:8080":   false,
		"http://127.0.0.1":        false,
		"http://192.168.1.2":      false,
		"http://10.0.0.1":         false,
		"http://8.8.8.8":          true,
		"http://intranet":         false,
	}
	for in, want := range cases {
		if got := isPublicURL(in); got != want {
			t.Errorf("isPublicURL(%q) = %v, want %v", in, got, want)
		}
	}
}
