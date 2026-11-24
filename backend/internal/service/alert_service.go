package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/repository"
)

// balanceAlertStore 余额告警锁存的持久化（由 repository.ProviderRepo 实现）。
// 在使用处定义小接口：AlertService 只需要这一个方法，测试可以直接替换。
type balanceAlertStore interface {
	SwapBalanceAlertAt(ctx context.Context, id int64, prev, next *time.Time) (bool, error)
}

// balanceAlertStoreTimeout 写锁存的超时。AfterSync 在采集链路上同步调用，不能被库卡住。
const balanceAlertStoreTimeout = 5 * time.Second

// AlertService 预警编排：余额预警（锁存 + 定期提醒）、倍率变更、授信与客户余额预警。
// 依赖 SettingsService（开关/阈值/模板/渠道）、notify.Manager（发送）与锁存存储，
// 由装配层挂到 ProviderSyncService.AfterSync 与 RateService.OnRateChanged。
type AlertService struct {
	settings *SettingsService
	notifier *notify.Manager
	store    balanceAlertStore
	now      func() time.Time
}

// NewAlertService 创建 AlertService。
func NewAlertService(settings *SettingsService, notifier *notify.Manager, store balanceAlertStore) *AlertService {
	return &AlertService{settings: settings, notifier: notifier, store: store, now: time.Now}
}

// resolveChannels 对象级渠道优先，未选时跟随全局。返回值可能为空（= 不发）。
func resolveChannels(override, global []string) []string {
	if len(override) > 0 {
		return override
	}
	return global
}

// balanceAction 一次同步后余额告警该做的事。
type balanceAction int

const (
	balanceNoop   balanceAction = iota
	balanceReset                // 回到阈值以上：清锁存，不发
	balanceAlert                // 首次跌破：发「余额预警」
	balanceRemind               // 仍偏低且距上次已满提醒间隔：发「余额持续偏低」
)

// decideBalanceAction 余额告警状态机（纯函数）。
//
// 【为什么是锁存而不是冷却】旧实现是内存里的 1 小时冷却：余额一直偏低就每小时发一次，
// 重启后冷却清空立刻再发，阈值附近抖一下又清一次冷却。锁存把「跌破」当成一个事件：
// 跌破发一次，之后只按提醒间隔（默认 24 小时，0 = 不提醒）催；回升才复位。
func decideBalanceAction(alertAt *time.Time, below bool, remind time.Duration, now time.Time) balanceAction {
	switch {
	case !below && alertAt != nil:
		return balanceReset
	case !below:
		return balanceNoop
	case alertAt == nil:
		return balanceAlert
	case remind > 0 && now.Sub(*alertAt) >= remind:
		return balanceRemind
	default:
		return balanceNoop
	}
}

// HandleSyncOutcome AfterSync 钩子：检查余额预警。
func (a *AlertService) HandleSyncOutcome(o SyncOutcome) {
	st := a.settings.Strategy()
	if !st.BalanceAlertEnabled {
		return
	}
	p := o.Provider
	if p == nil || o.Snapshot == nil || o.Snapshot.Balance == nil {
		return
	}
	if p.IgnoreBalanceAlert {
		return // 站点级静音：长期低余额/待弃用站点不再反复触发
	}
	// 阈值优先级：供应商自身阈值 > 0 时用它，否则用全局默认
	threshold := p.LowBalanceThreshold
	if threshold <= 0 {
		threshold = st.DefaultBalanceThreshold
	}
	if threshold <= 0 {
		return // 两处都没配阈值 = 不预警
	}

	rate := p.RechargeRate
	if rate <= 0 {
		rate = 1
	}
	cny := *o.Snapshot.Balance * rate
	now := a.now()
	action := decideBalanceAction(p.BalanceAlertAt, cny < threshold,
		time.Duration(st.BalanceRemindHours)*time.Hour, now)
	if action == balanceNoop {
		return
	}
	channels := resolveChannels(p.NotifyChannels, st.BalanceNotifyChannels)
	if action != balanceReset && len(channels) == 0 {
		return // 没有可发的渠道：不动锁存，配好渠道后下一轮就能正常告警
	}

	var next *time.Time
	if action != balanceReset {
		next = &now
	}
	// 先写锁存再发：写失败就不发，宁可这一轮漏发（下一轮会重试），也不要
	// 「发了但没记住」导致每轮重复发。
	ctx, cancel := context.WithTimeout(context.Background(), balanceAlertStoreTimeout)
	defer cancel()
	swapped, err := a.store.SwapBalanceAlertAt(ctx, p.ID, p.BalanceAlertAt, next)
	if err != nil {
		log.Printf("[alert] 写余额告警状态失败（本轮不发）%s: %v", p.Name, err)
		return
	}
	if !swapped || action == balanceReset {
		return // 被并发的另一轮同步抢先处理了，或只是复位
	}

	title := "余额预警"
	if action == balanceRemind {
		title = "余额持续偏低"
	}
	msg := notify.Message{
		Title: title,
		Text:  renderBalanceTemplate(st.BalanceTemplate, p.Name, cny, threshold),
		Level: notify.LevelWarning,
		Links: providerLinks(p, st.ConsoleURL),
	}
	go a.send(channels, msg)
	log.Printf("[alert] %s: %s ¥%.2f < ¥%.2f → %v", title, p.Name, cny, threshold, channels)
}

// providerLinks 上游告警卡片按钮：上游站点 + 监控后台（配置了地址时）。
func providerLinks(p *repository.Provider, consoleURL string) []notify.Link {
	var links []notify.Link
	if p.BaseURL != "" {
		links = append(links, notify.Link{Text: "打开上游站点", URL: p.BaseURL})
	}
	if consoleURL != "" {
		links = append(links, notify.Link{Text: "在监控后台查看", URL: fmt.Sprintf("%s/providers?id=%d", consoleURL, p.ID)})
	}
	return links
}

// customerLinks 授信 / 客户余额告警卡片按钮。
func customerLinks(customerID int64, consoleURL string) []notify.Link {
	if consoleURL == "" || customerID <= 0 {
		return nil
	}
	return []notify.Link{{Text: "在监控后台查看", URL: fmt.Sprintf("%s/credit?id=%d", consoleURL, customerID)}}
}

// renderBalanceTemplate 渲染余额预警文案（空模板用默认）。
// 支持变量：{siteName} {balance} {threshold}，金额统一两位小数。
func renderBalanceTemplate(tpl, siteName string, balance, threshold float64) string {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultBalanceTemplate
	}
	return strings.NewReplacer(
		"{siteName}", siteName,
		"{balance}", fmt.Sprintf("%.2f", balance),
		"{threshold}", fmt.Sprintf("%.2f", threshold),
	).Replace(tpl)
}

// renderRateTemplate 渲染倍率变更文案（空模板用默认）。
// 支持变量：{entityName} {oldRate} {newRate} {direction}。
func renderRateTemplate(tpl, entityName string, oldRate, newRate float64) string {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultRateTemplate
	}
	direction := "上调"
	if newRate < oldRate {
		direction = "下调"
	}
	return strings.NewReplacer(
		"{entityName}", entityName,
		"{oldRate}", fmt.Sprintf("%.4f", oldRate),
		"{newRate}", fmt.Sprintf("%.4f", newRate),
		"{direction}", direction,
	).Replace(tpl)
}

// RateChangeEvent 一次倍率变化（RateService 检出变化时发出）。
type RateChangeEvent struct {
	EntityType string // group | account
	EntityID   string // 原始实体 id（upstream scope 为分组名）
	EntityName string // 展示名（通知里可能带供应商前缀）
	OldRate    float64
	NewRate    float64
}

// HandleRateChanges 倍率变更钩子：合并同轮变化为一条通知。
func (a *AlertService) HandleRateChanges(events []RateChangeEvent) {
	st := a.settings.Strategy()
	if len(events) == 0 || !st.RateAlertEnabled || len(st.RateNotifyChannels) == 0 {
		return
	}
	var b strings.Builder
	for _, e := range events {
		b.WriteString("- ")
		b.WriteString(renderRateTemplate(st.RateTemplate, e.EntityName, e.OldRate, e.NewRate))
		b.WriteString("\n")
	}
	msg := notify.Message{
		Title: fmt.Sprintf("倍率变更（%d 项）", len(events)),
		Text:  b.String(),
	}
	go a.send(st.RateNotifyChannels, msg)
	log.Printf("[alert] 倍率变更预警: %d 项", len(events))
}

// renderCreditTemplate 渲染授信预警文案（空模板用默认）。
// 支持变量：{customerName} {band} {outstanding} {limit} {available}，金额统一两位小数。
func renderCreditTemplate(tpl, customerName string, band int, outstanding, limit, available float64) string {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultCreditTemplate
	}
	return strings.NewReplacer(
		"{customerName}", customerName,
		"{band}", fmt.Sprintf("%d", band),
		"{outstanding}", fmt.Sprintf("%.2f", outstanding),
		"{limit}", fmt.Sprintf("%.2f", limit),
		"{available}", fmt.Sprintf("%.2f", available),
	).Replace(tpl)
}

// HandleCreditAlert 授信额度升档钩子。
//
// 【无状态】边沿判定与闩锁都在 CreditService 里完成（闩锁落 customers.alert_level），
// 这里只负责渲染与投递——不要在此加内存 map，那会与库里的闩锁形成两个真相源。
func (a *AlertService) HandleCreditAlert(ev CreditAlertEvent) {
	st := a.settings.Strategy()
	channels := resolveChannels(ev.NotifyChannels, st.CreditNotifyChannels)
	if !st.CreditAlertEnabled || len(channels) == 0 {
		return
	}
	text := renderCreditTemplate(st.CreditTemplate, ev.CustomerName, ev.Band,
		ev.Outstanding, ev.CreditLimit, ev.Available)
	title, level := "授信额度预警", notify.LevelWarning
	if ev.Band >= creditBandOverflow {
		title, level = "授信额度超限", notify.LevelDanger
	}
	go a.send(channels, notify.Message{
		Title: title, Text: text, Level: level,
		Links: customerLinks(ev.CustomerID, st.ConsoleURL),
	})
	// 日志只打客户名与金额，不打 KYC 身份信息
	log.Printf("[alert] 授信预警: %s 达 %d%% (敞口 %.2f / 额度 %.2f)",
		ev.CustomerName, ev.Band, ev.Outstanding, ev.CreditLimit)
}

// renderUserBalanceTemplate 渲染客户线上余额预警文案。
func renderUserBalanceTemplate(tpl, customerName, userID string, balance, threshold float64) string {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultUserBalanceTemplate
	}
	return strings.NewReplacer(
		"{customerName}", customerName,
		"{userId}", userID,
		"{balance}", fmt.Sprintf("%.2f", balance),
		"{threshold}", fmt.Sprintf("%.2f", threshold),
	).Replace(tpl)
}

// HandleUserBalanceAlert 客户线上余额跌破 / 补催钩子。边沿与冷却在 CreditService。
func (a *AlertService) HandleUserBalanceAlert(ev UserBalanceAlertEvent) {
	st := a.settings.Strategy()
	channels := resolveChannels(ev.NotifyChannels, st.UserBalanceNotifyChannels)
	if !st.UserBalanceAlertEnabled || len(channels) == 0 {
		return
	}
	text := renderUserBalanceTemplate(st.UserBalanceTemplate, ev.CustomerName, ev.UserID, ev.Balance, ev.Threshold)
	title := "客户余额预警"
	if ev.Reminder {
		title = "客户余额持续偏低"
	}
	go a.send(channels, notify.Message{
		Title: title, Text: text, Level: notify.LevelWarning,
		Links: customerLinks(ev.CustomerID, st.ConsoleURL),
	})
	log.Printf("[alert] 客户余额预警: %s (#%s) $%.2f < $%.2f reminder=%v",
		ev.CustomerName, ev.UserID, ev.Balance, ev.Threshold, ev.Reminder)
}

// send 异步定向发送（独立超时，不阻塞采集链路）。
func (a *AlertService) send(channels []string, msg notify.Message) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a.notifier.SendTo(ctx, channels, msg)
}
