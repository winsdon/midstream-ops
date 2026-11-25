package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/repository"
)

// 设置域 key。
const (
	settingsKeyStrategy   = "strategy"
	settingsKeyNotify     = "notify"
	settingsKeyStatusPush = "status_push"
)

// minRefreshIntervalSeconds 数据刷新频率下限（防打爆上游）。
const minRefreshIntervalSeconds = 60

// DefaultBalanceTemplate 余额预警默认文案。
// 只在后端定义一份，前端通过 GET /settings/strategy 取回展示，避免两处漂移。
const DefaultBalanceTemplate = "【余额预警】{siteName} 站点余额（CNY）已不足 {threshold} 元，当前余额为 {balance} 元。"

// DefaultRateTemplate 倍率变更默认文案。
const DefaultRateTemplate = "【倍率变更】{entityName} 倍率由 {oldRate} 调整为 {newRate}。"

// DefaultCreditTemplate 授信额度预警默认文案。
const DefaultCreditTemplate = "【授信预警】客户 {customerName} 已用额度达 {band}%，当前敞口 ${outstanding} / 授信 ${limit}，剩余可垫付 ${available}。"

// DefaultUserBalanceTemplate 授信客户线上余额预警默认文案。
const DefaultUserBalanceTemplate = "【客户余额预警】{customerName}（#{userId}）线上余额 ${balance}，已低于阈值 ${threshold}。请及时垫付。"

// StrategySettings 自动化与策略配置。
type StrategySettings struct {
	// 数据刷新频率（供应商 sync：余额+成本+分组倍率）
	RefreshEnabled         bool `json:"refresh_enabled"`
	RefreshIntervalSeconds int  `json:"refresh_interval_seconds"`

	// 余额预警：balance × recharge_rate 折 CNY 低于阈值时通知
	BalanceAlertEnabled bool `json:"balance_alert_enabled"`
	// DefaultBalanceThreshold 全局触发金额（CNY）；供应商自身阈值 > 0 时优先用供应商的
	DefaultBalanceThreshold float64 `json:"default_balance_threshold"`
	// BalanceNotifyChannels 接收余额预警的默认渠道（dingtalk|feishu|telegram|email）；
	// 供应商自己选了渠道时以供应商的为准，见 resolveChannels。
	BalanceNotifyChannels []string `json:"balance_notify_channels"`
	// BalanceRemindHours 跌破阈值后仍偏低时的提醒间隔（小时）；0 = 只在跌破时发一次。
	BalanceRemindHours int `json:"balance_remind_hours"`
	// BalanceTemplate 自定义文案，支持 {siteName} {balance} {threshold}；空则用默认模板
	BalanceTemplate string `json:"balance_template"`

	// 倍率变更预警：监控范围内分组倍率任何变动即通知
	RateAlertEnabled   bool     `json:"rate_alert_enabled"`
	RateNotifyChannels []string `json:"rate_notify_channels"`
	RateTemplate       string   `json:"rate_template"`

	// 授信额度预警：客户垫付敞口达授信额度 80% / 100% 时通知（升档才发，不阻断业务）
	CreditAlertEnabled   bool     `json:"credit_alert_enabled"`
	CreditNotifyChannels []string `json:"credit_notify_channels"`
	// CreditTemplate 支持 {customerName} {band} {outstanding} {limit} {available}；空则用默认模板
	CreditTemplate string `json:"credit_template"`

	// 授信客户线上余额提前告警：只读扫描 users.balance，跌破阈值通知运营垫付
	UserBalanceAlertEnabled     bool     `json:"user_balance_alert_enabled"`
	DefaultUserBalanceThreshold float64  `json:"default_user_balance_threshold"`
	UserBalanceNotifyChannels   []string `json:"user_balance_notify_channels"`
	// UserBalanceTemplate 支持 {customerName} {userId} {balance} {threshold}；空则用默认模板
	UserBalanceTemplate string `json:"user_balance_template"`

	// 上游充值对账（只对登记过的充值）：到账核对 + 按间隔比对理论余额，异常每天汇总推送。
	// ReconcileEnabled 总开关；关闭后不再对账、不推送（已有记录照常可查）。
	ReconcileEnabled bool `json:"reconcile_enabled"`
	// ReconcileToleranceCNY 容差（CNY）：差额的本期变化、到账与应到之差在容差内视为正常。
	ReconcileToleranceCNY float64 `json:"reconcile_tolerance_cny"`
	// ReconcileIntervalHours 对账间隔（小时，1～24）。
	ReconcileIntervalHours int `json:"reconcile_interval_hours"`

	// ConsoleURL 监控后台的访问地址（如 https://monitor.example.com），用于通知卡片里
	// 「在监控后台查看」按钮；空 = 不出该按钮。
	ConsoleURL string `json:"console_url"`
}

// normalize 填充默认值并夹紧下限。
func (s *StrategySettings) normalize() {
	if s.RefreshIntervalSeconds < minRefreshIntervalSeconds {
		s.RefreshIntervalSeconds = minRefreshIntervalSeconds
	}
	if s.DefaultBalanceThreshold < 0 {
		s.DefaultBalanceThreshold = 0
	}
	if s.BalanceNotifyChannels == nil {
		s.BalanceNotifyChannels = []string{}
	}
	if s.RateNotifyChannels == nil {
		s.RateNotifyChannels = []string{}
	}
	if s.CreditNotifyChannels == nil {
		s.CreditNotifyChannels = []string{}
	}
	if s.DefaultUserBalanceThreshold < 0 {
		s.DefaultUserBalanceThreshold = 0
	}
	if s.UserBalanceNotifyChannels == nil {
		s.UserBalanceNotifyChannels = []string{}
	}
	if s.BalanceRemindHours < 0 {
		s.BalanceRemindHours = 0
	}
	switch {
	case s.ReconcileToleranceCNY <= 0:
		s.ReconcileToleranceCNY = defaultReconcileToleranceCNY // 未设置（旧配置无此字段）
	case s.ReconcileToleranceCNY < minReconcileToleranceCNY:
		s.ReconcileToleranceCNY = minReconcileToleranceCNY
	}
	switch {
	case s.ReconcileIntervalHours <= 0:
		s.ReconcileIntervalHours = defaultReconcileIntervalHours // 未设置（旧配置无此字段）
	case s.ReconcileIntervalHours > maxReconcileIntervalHours:
		s.ReconcileIntervalHours = maxReconcileIntervalHours
	}
	s.ConsoleURL = normalizeConsoleURL(s.ConsoleURL)
}

// normalizeConsoleURL 去空白与末尾斜杠；不是 http(s) 绝对地址时置空（按钮不出现，
// 好过发出一个点不开的链接）。
func normalizeConsoleURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}

// 对账默认：容差 ¥5、间隔 3 小时。容差依据线上高消耗站点（每 10 分钟 150～250）的实测：
// 读余额与读消耗相隔数秒带来的残余误差约 2，¥1 会频繁误报。
const (
	defaultReconcileToleranceCNY  = 5.0
	minReconcileToleranceCNY      = 0.01
	defaultReconcileIntervalHours = 3
	maxReconcileIntervalHours     = 24
)

// defaultBalanceRemindHours 余额持续偏低的默认提醒间隔：一天一次。
const defaultBalanceRemindHours = 24

// defaultStrategy 缺省策略。
// 刷新默认开启（间隔 10 分钟）：与旧版 cron 自动采集行为保持连续，升级不静默停采；
// 预警默认关闭（需先配置通知渠道）。
func defaultStrategy() StrategySettings {
	return StrategySettings{
		RefreshEnabled:              true,
		RefreshIntervalSeconds:      600,
		DefaultBalanceThreshold:     10,
		BalanceNotifyChannels:       []string{},
		BalanceRemindHours:          defaultBalanceRemindHours,
		RateNotifyChannels:          []string{},
		CreditNotifyChannels:        []string{},
		DefaultUserBalanceThreshold: 10,
		UserBalanceNotifyChannels:   []string{},
		ReconcileEnabled:            true,
		ReconcileToleranceCNY:       defaultReconcileToleranceCNY,
		ReconcileIntervalHours:      defaultReconcileIntervalHours,
	}
}

// SettingsService 系统设置的读写与热更新分发。
type SettingsService struct {
	repo *repository.SettingsRepo

	mu       sync.RWMutex
	strategy StrategySettings
	channels notify.ChannelConfig
	// statusPush 渠道状态图定时推送（第三个设置域）。
	statusPush StatusPushSettings

	// OnStrategyChanged 策略变化回调（调度器重建定时器）；装配层注入。
	OnStrategyChanged func(StrategySettings)
	// OnNotifyChanged 通知配置变化回调（Manager 重建渠道）；装配层注入。
	OnNotifyChanged func(notify.ChannelConfig)
	// OnStatusPushChanged 渠道推送配置变化回调（StatusPushService 重注册定时任务）。
	OnStatusPushChanged func(StatusPushSettings)
}

// NewSettingsService 创建并从库加载当前设置。
func NewSettingsService(repo *repository.SettingsRepo) (*SettingsService, error) {
	s := &SettingsService{repo: repo, strategy: defaultStrategy(), statusPush: defaultStatusPush()}
	if err := s.load(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

// load 从 monitor 库加载三域设置（缺失时用默认值）。
func (s *SettingsService) load(ctx context.Context) error {
	raw, err := s.repo.Get(ctx, settingsKeyStrategy)
	if err != nil {
		return fmt.Errorf("读取策略设置失败: %w", err)
	}
	if raw != "" {
		// 以默认值为底再反序列化：老版本存的 JSON 没有新字段（如 balance_remind_hours），
		// 直接解到零值会把「默认 24 小时」变成「0 = 不提醒」。
		st := defaultStrategy()
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return fmt.Errorf("解析策略设置失败: %w", err)
		}
		st.normalize()
		s.strategy = st
	}

	raw, err = s.repo.Get(ctx, settingsKeyNotify)
	if err != nil {
		return fmt.Errorf("读取通知设置失败: %w", err)
	}
	if raw != "" {
		var ch notify.ChannelConfig
		if err := json.Unmarshal([]byte(raw), &ch); err != nil {
			return fmt.Errorf("解析通知设置失败: %w", err)
		}
		s.channels = ch
	}

	raw, err = s.repo.Get(ctx, settingsKeyStatusPush)
	if err != nil {
		return fmt.Errorf("读取渠道推送设置失败: %w", err)
	}
	if raw != "" {
		var sp StatusPushSettings
		if err := json.Unmarshal([]byte(raw), &sp); err != nil {
			return fmt.Errorf("解析渠道推送设置失败: %w", err)
		}
		sp.normalize()
		s.statusPush = sp
	}
	return nil
}

// Strategy 返回当前策略设置。
func (s *SettingsService) Strategy() StrategySettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.strategy
}

// Channels 返回当前通知渠道配置。
func (s *SettingsService) Channels() notify.ChannelConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.channels
}

// StatusPush 返回当前渠道状态推送配置。
func (s *SettingsService) StatusPush() StatusPushSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statusPush
}

// SaveStrategy 保存策略并触发热更新回调。
func (s *SettingsService) SaveStrategy(ctx context.Context, st StrategySettings) (StrategySettings, error) {
	st.normalize()
	raw, err := json.Marshal(st)
	if err != nil {
		return st, err
	}
	if err := s.repo.Set(ctx, settingsKeyStrategy, string(raw)); err != nil {
		return st, fmt.Errorf("保存策略设置失败: %w", err)
	}
	s.mu.Lock()
	s.strategy = st
	cb := s.OnStrategyChanged
	s.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return st, nil
}

// SaveChannels 保存通知渠道并触发热更新回调。
func (s *SettingsService) SaveChannels(ctx context.Context, ch notify.ChannelConfig) error {
	raw, err := json.Marshal(ch)
	if err != nil {
		return err
	}
	if err := s.repo.Set(ctx, settingsKeyNotify, string(raw)); err != nil {
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	s.mu.Lock()
	s.channels = ch
	cb := s.OnNotifyChanged
	s.mu.Unlock()
	if cb != nil {
		cb(ch)
	}
	return nil
}

// SaveStatusPush 保存渠道推送配置并触发热更新回调（重注册定时任务）。
func (s *SettingsService) SaveStatusPush(ctx context.Context, sp StatusPushSettings) (StatusPushSettings, error) {
	sp.normalize()
	raw, err := json.Marshal(sp)
	if err != nil {
		return sp, err
	}
	if err := s.repo.Set(ctx, settingsKeyStatusPush, string(raw)); err != nil {
		return sp, fmt.Errorf("保存渠道推送设置失败: %w", err)
	}
	s.mu.Lock()
	s.statusPush = sp
	cb := s.OnStatusPushChanged
	s.mu.Unlock()
	if cb != nil {
		cb(sp)
	}
	return sp, nil
}
