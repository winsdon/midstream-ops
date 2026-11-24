// Package notify 提供通知渠道（钉钉 / 飞书 / Telegram / 邮件）。
//
// 设计：Notifier 小接口 + Manager 扇出。采集/预警侧只依赖 Manager，
// 渠道配置变化时整体重建 notifiers，避免逐渠道热更新的状态管理。
package notify

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Level 通知级别，决定卡片标题配色（飞书 header 模板、邮件标题色）。
type Level string

const (
	LevelInfo    Level = "info"
	LevelWarning Level = "warning"
	LevelDanger  Level = "danger"
)

// Link 通知里的可点击按钮。
type Link struct {
	Text string
	URL  string
}

// Message 一条通知。
//
// Level 与 Links 都为空时各渠道按旧的纯文本格式发送（账号熔断、测试消息等
// 老调用方不受影响）；任一非空即按「卡片」渲染：飞书交互卡片、Telegram
// HTML + 内联按钮、钉钉 ActionCard。邮件总是 HTML + 纯文本双份。
type Message struct {
	Title string
	Text  string
	Level Level
	Links []Link
}

// rich 是否按卡片渲染。
func (m Message) rich() bool {
	return m.Level != "" || len(m.Links) > 0
}

// safeLinks 只保留 http(s) 且文字非空的链接。
// 链接地址可能来自运营填写的站点 BaseURL，挡掉 javascript: 之类的协议，
// 避免邮件 HTML 与卡片按钮成为注入入口。
func (m Message) safeLinks() []Link {
	out := make([]Link, 0, len(m.Links))
	for _, l := range m.Links {
		if strings.TrimSpace(l.Text) == "" || !isHTTPURL(l.URL) {
			continue
		}
		out = append(out, Link{Text: strings.TrimSpace(l.Text), URL: strings.TrimSpace(l.URL)})
	}
	return out
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// ChannelNames 全部渠道名（Notifier.Name() 的取值）。对象级渠道选择据此校验。
var ChannelNames = []string{"feishu", "dingtalk", "telegram", "email"}

// ValidateChannels 校验渠道名，返回第一个不认识的名字的错误。
func ValidateChannels(list []string) error {
	for _, c := range list {
		ok := false
		for _, n := range ChannelNames {
			if c == n {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("未知通知渠道 %q（可选 %s）", c, strings.Join(ChannelNames, "|"))
		}
	}
	return nil
}

// Notifier 单个通知渠道。
type Notifier interface {
	Name() string
	Send(ctx context.Context, msg Message) error
}

// ChannelConfig 渠道配置（settings 中 notify 域的 JSON 结构）。
type ChannelConfig struct {
	DingTalk DingTalkConfig `json:"dingtalk"`
	Feishu   FeishuConfig   `json:"feishu"`
	Telegram TelegramConfig `json:"telegram"`
	Email    EmailConfig    `json:"email"`
}

// httpClient 渠道共享的 HTTP 客户端。
var httpClient = &http.Client{Timeout: 10 * time.Second}

// Build 根据配置构造启用的渠道列表。
func Build(cfg ChannelConfig) []Notifier {
	var out []Notifier
	if cfg.DingTalk.Enabled && cfg.DingTalk.Webhook != "" {
		out = append(out, &DingTalk{cfg: cfg.DingTalk})
	}
	if cfg.Feishu.Enabled && cfg.Feishu.Webhook != "" {
		out = append(out, &Feishu{cfg: cfg.Feishu})
	}
	if cfg.Telegram.Enabled && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "" {
		out = append(out, &Telegram{cfg: cfg.Telegram})
	}
	if cfg.Email.Enabled && cfg.Email.ready() {
		out = append(out, &Email{cfg: cfg.Email})
	}
	return out
}

// BuildOne 构造单个渠道（测试发送用，允许未启用的配置）。
func BuildOne(channel string, cfg ChannelConfig) Notifier {
	switch channel {
	case "dingtalk":
		if cfg.DingTalk.Webhook != "" {
			return &DingTalk{cfg: cfg.DingTalk}
		}
	case "feishu":
		if cfg.Feishu.Webhook != "" {
			return &Feishu{cfg: cfg.Feishu}
		}
	case "telegram":
		if cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "" {
			return &Telegram{cfg: cfg.Telegram}
		}
	case "email":
		if cfg.Email.ready() {
			return &Email{cfg: cfg.Email}
		}
	}
	return nil
}

// Manager 通知渠道管理器：持有当前启用的渠道，配置变化时整体替换。
type Manager struct {
	mu        sync.RWMutex
	notifiers []Notifier
}

// NewManager 创建 Manager。
func NewManager(cfg ChannelConfig) *Manager {
	return &Manager{notifiers: Build(cfg)}
}

// Reload 用新配置重建渠道列表。
func (m *Manager) Reload(cfg ChannelConfig) {
	m.mu.Lock()
	m.notifiers = Build(cfg)
	m.mu.Unlock()
}

// Broadcast 向所有启用渠道发送；单渠道失败仅记日志，不中断其余渠道。
func (m *Manager) Broadcast(ctx context.Context, msg Message) {
	m.mu.RLock()
	list := m.notifiers
	m.mu.RUnlock()
	for _, n := range list {
		if err := n.Send(ctx, msg); err != nil {
			log.Printf("[notify] %s 发送失败: %v", n.Name(), err)
		}
	}
}

// SendTo 只向指定渠道发送（渠道名 = Notifier.Name()）。
// names 为空时不发送任何消息 —— 预警配置里没选渠道即视为不通知。
func (m *Manager) SendTo(ctx context.Context, names []string, msg Message) {
	if len(names) == 0 {
		return
	}
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[n] = struct{}{}
	}

	m.mu.RLock()
	list := m.notifiers
	m.mu.RUnlock()
	for _, n := range list {
		if _, ok := want[n.Name()]; !ok {
			continue
		}
		delete(want, n.Name())
		if err := n.Send(ctx, msg); err != nil {
			log.Printf("[notify] %s 发送失败: %v", n.Name(), err)
		}
	}
	// 点名了却未启用的渠道要留痕：上游默认走飞书，飞书没配时通知会「静默消失」，
	// 没有这行日志只能靠猜。
	for name := range want {
		log.Printf("[notify] 渠道 %s 未启用或未配置完整，已跳过「%s」", name, msg.Title)
	}
}

// EnabledNames 返回当前已启用的渠道名（供前端展示可选项）。
func (m *Manager) EnabledNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.notifiers))
	for _, n := range m.notifiers {
		out = append(out, n.Name())
	}
	return out
}
