package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/repository"
)

// fakeAlertStore 记录锁存写入，按 CAS 语义模拟库。
type fakeAlertStore struct {
	mu     sync.Mutex
	state  map[int64]*time.Time
	writes []*time.Time
	err    error
}

func (f *fakeAlertStore) SwapBalanceAlertAt(_ context.Context, id int64, prev, next *time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	cur := f.state[id]
	if (cur == nil) != (prev == nil) || (cur != nil && !cur.Equal(*prev)) {
		return false, nil
	}
	f.state[id] = next
	f.writes = append(f.writes, next)
	return true, nil
}

// newTestAlertService 构造无外部依赖的 AlertService：渠道配置为空，send 是安全的空操作。
// 判据看锁存写入：写锁存是「决定发送」的确定性副作用，且发生在异步 send 之前。
func newTestAlertService(st StrategySettings, store *fakeAlertStore, now time.Time) *AlertService {
	a := NewAlertService(&SettingsService{strategy: st}, notify.NewManager(notify.ChannelConfig{}), store)
	a.now = func() time.Time { return now }
	return a
}

func newFakeStore() *fakeAlertStore { return &fakeAlertStore{state: map[int64]*time.Time{}} }

func TestHandleSyncOutcomeBalanceAlert(t *testing.T) {
	strategy := StrategySettings{
		BalanceAlertEnabled:     true,
		BalanceNotifyChannels:   []string{"dingtalk"},
		DefaultBalanceThreshold: 100,
		BalanceRemindHours:      24,
	}
	balance := func(v float64) *float64 { return &v }

	cases := []struct {
		name      string
		provider  *repository.Provider
		balance   *float64
		wantAlert bool
	}{
		{"跌破阈值触发告警", &repository.Provider{ID: 1, Name: "walk", RechargeRate: 1}, balance(50), true},
		{"站点静音后不触发", &repository.Provider{ID: 2, Name: "pet", RechargeRate: 1, IgnoreBalanceAlert: true}, balance(50), false},
		{"静音优先于站点自定义阈值", &repository.Provider{ID: 3, Name: "mi", RechargeRate: 1, LowBalanceThreshold: 999, IgnoreBalanceAlert: true}, balance(50), false},
		{"余额充足不触发", &repository.Provider{ID: 4, Name: "ok", RechargeRate: 1}, balance(200), false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := newFakeStore()
			a := newTestAlertService(strategy, store, time.Now())
			a.HandleSyncOutcome(SyncOutcome{
				Provider: c.provider,
				Snapshot: &repository.BalanceSnapshot{ProviderID: c.provider.ID, Balance: c.balance},
			})
			alerted := store.state[c.provider.ID] != nil
			if alerted != c.wantAlert {
				t.Errorf("告警触发 = %v, 期望 %v", alerted, c.wantAlert)
			}
		})
	}
}

func TestDecideBalanceAction(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	day := 24 * time.Hour
	cases := []struct {
		name    string
		alertAt *time.Time
		below   bool
		remind  time.Duration
		want    balanceAction
	}{
		{"首次跌破发预警", nil, true, day, balanceAlert},
		{"未满提醒间隔不发", ago(23 * time.Hour), true, day, balanceNoop},
		{"满提醒间隔发持续偏低", ago(day), true, day, balanceRemind},
		{"提醒间隔为 0 只发一次", ago(30 * day), true, 0, balanceNoop},
		{"回升复位", ago(time.Hour), false, day, balanceReset},
		{"一直正常无动作", nil, false, day, balanceNoop},
	}
	for _, c := range cases {
		if got := decideBalanceAction(c.alertAt, c.below, c.remind, now); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// TestBalanceAlertLatchAcrossSyncs 模拟多轮同步：跌破只发一次、24h 后提醒、回升复位、再跌破再发。
// 每轮都像 SyncOne 一样从「库」里重新读出锁存，验证重启（内存清空）也不会重发。
func TestBalanceAlertLatchAcrossSyncs(t *testing.T) {
	st := StrategySettings{BalanceAlertEnabled: true, BalanceNotifyChannels: []string{"feishu"},
		DefaultBalanceThreshold: 10, BalanceRemindHours: 24}
	store := newFakeStore()
	start := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)

	sync := func(at time.Time, bal float64) {
		a := newTestAlertService(st, store, at) // 每轮新建 = 模拟进程重启
		p := &repository.Provider{ID: 7, Name: "up", RechargeRate: 1, BalanceAlertAt: store.state[7]}
		a.HandleSyncOutcome(SyncOutcome{Provider: p, Snapshot: &repository.BalanceSnapshot{Balance: &bal}})
	}
	sync(start, 5)                     // 跌破 → 写
	sync(start.Add(10*time.Minute), 5) // 偏低未满 24h → 不写
	sync(start.Add(time.Hour), 4)      // 同上
	if len(store.writes) != 1 {
		t.Fatalf("24h 内应只告警一次，写入 %d 次", len(store.writes))
	}
	sync(start.Add(25*time.Hour), 4) // 满 24h → 提醒
	if len(store.writes) != 2 {
		t.Fatalf("满 24h 应提醒一次，写入 %d 次", len(store.writes))
	}
	sync(start.Add(26*time.Hour), 50) // 回升 → 复位
	if store.state[7] != nil {
		t.Fatal("回升后应复位锁存")
	}
	sync(start.Add(27*time.Hour), 3) // 再跌破 → 立即再发
	if len(store.writes) != 4 || store.state[7] == nil {
		t.Fatalf("复位后再跌破应立即告警，写入 %d 次", len(store.writes))
	}
}

func TestBalanceAlertStoreErrorSkipsSend(t *testing.T) {
	st := StrategySettings{BalanceAlertEnabled: true, BalanceNotifyChannels: []string{"feishu"}, DefaultBalanceThreshold: 10}
	store := newFakeStore()
	store.err = errors.New("db down")
	a := newTestAlertService(st, store, time.Now())
	bal := 1.0
	a.HandleSyncOutcome(SyncOutcome{Provider: &repository.Provider{ID: 1, RechargeRate: 1}, Snapshot: &repository.BalanceSnapshot{Balance: &bal}})
	if len(store.writes) != 0 {
		t.Fatal("写库失败不应记录锁存")
	}
}

func TestBalanceAlertNoChannelsKeepsLatch(t *testing.T) {
	st := StrategySettings{BalanceAlertEnabled: true, DefaultBalanceThreshold: 10}
	store := newFakeStore()
	a := newTestAlertService(st, store, time.Now())
	bal := 1.0
	// 供应商没选渠道、全局也没选：不应写锁存，否则配好渠道后这次跌破永远不会再发
	a.HandleSyncOutcome(SyncOutcome{Provider: &repository.Provider{ID: 1, RechargeRate: 1}, Snapshot: &repository.BalanceSnapshot{Balance: &bal}})
	if len(store.writes) != 0 {
		t.Fatal("无渠道时不应写锁存")
	}
	// 供应商自己选了渠道：即便全局为空也要发
	a.HandleSyncOutcome(SyncOutcome{Provider: &repository.Provider{ID: 2, RechargeRate: 1, NotifyChannels: []string{"email"}}, Snapshot: &repository.BalanceSnapshot{Balance: &bal}})
	if store.state[2] == nil {
		t.Fatal("供应商自选渠道应生效")
	}
}

func TestResolveChannels(t *testing.T) {
	if got := resolveChannels([]string{"email"}, []string{"feishu"}); !reflect.DeepEqual(got, []string{"email"}) {
		t.Fatalf("对象级应优先，得到 %v", got)
	}
	if got := resolveChannels(nil, []string{"feishu"}); !reflect.DeepEqual(got, []string{"feishu"}) {
		t.Fatalf("未选时跟随全局，得到 %v", got)
	}
	if got := resolveChannels([]string{}, nil); len(got) != 0 {
		t.Fatalf("两边都空应为空，得到 %v", got)
	}
}

func TestProviderLinks(t *testing.T) {
	p := &repository.Provider{ID: 9, BaseURL: "https://up.example.com"}
	links := providerLinks(p, "https://mon.example.com")
	if len(links) != 2 || links[1].URL != "https://mon.example.com/providers?id=9" {
		t.Fatalf("链接不对: %+v", links)
	}
	if got := providerLinks(&repository.Provider{ID: 1}, ""); len(got) != 0 {
		t.Fatalf("无站点地址也无后台地址时不应有按钮: %+v", got)
	}
}

func TestNormalizeConsoleURL(t *testing.T) {
	cases := map[string]string{
		" https://mon.example.com/ ": "https://mon.example.com",
		"mon.example.com":            "",
		"javascript:alert(1)":        "",
		"":                           "",
	}
	for in, want := range cases {
		if got := normalizeConsoleURL(in); got != want {
			t.Errorf("normalizeConsoleURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderBalanceTemplate(t *testing.T) {
	cases := []struct {
		name      string
		tpl       string
		siteName  string
		balance   float64
		threshold float64
		wantParts []string
	}{
		{
			name:      "空模板用默认",
			tpl:       "",
			siteName:  "walk",
			balance:   8.5,
			threshold: 10,
			wantParts: []string{"walk", "8.50", "10.00"},
		},
		{
			name:      "仅空白也视为空模板",
			tpl:       "   ",
			siteName:  "pet",
			balance:   1.2,
			threshold: 5,
			wantParts: []string{"pet", "1.20", "5.00"},
		},
		{
			name:      "自定义模板三变量全替换",
			tpl:       "{siteName} 余额 {balance} 低于 {threshold}",
			siteName:  "哈基米",
			balance:   3.456,
			threshold: 20,
			wantParts: []string{"哈基米 余额 3.46 低于 20.00"},
		},
		{
			name:      "变量可重复出现",
			tpl:       "{siteName}/{siteName} {balance}",
			siteName:  "x",
			balance:   1,
			threshold: 2,
			wantParts: []string{"x/x 1.00"},
		},
		{
			name:      "无变量模板原样返回",
			tpl:       "余额不足，请充值",
			siteName:  "y",
			balance:   1,
			threshold: 2,
			wantParts: []string{"余额不足，请充值"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := renderBalanceTemplate(c.tpl, c.siteName, c.balance, c.threshold)
			for _, part := range c.wantParts {
				if !strings.Contains(got, part) {
					t.Errorf("渲染结果缺少 %q\n实际: %s", part, got)
				}
			}
			// 未替换的占位符残留说明变量名写错
			for _, ph := range []string{"{siteName}", "{balance}", "{threshold}"} {
				if strings.Contains(got, ph) {
					t.Errorf("占位符 %s 未被替换: %s", ph, got)
				}
			}
		})
	}
}

func TestRenderRateTemplate(t *testing.T) {
	t.Run("上调方向", func(t *testing.T) {
		got := renderRateTemplate("{entityName} {direction} {oldRate}→{newRate}", "vip", 1.0, 1.5)
		if !strings.Contains(got, "上调") {
			t.Errorf("倍率变大应为「上调」，实际: %s", got)
		}
		if !strings.Contains(got, "1.0000") || !strings.Contains(got, "1.5000") {
			t.Errorf("倍率应保留 4 位小数，实际: %s", got)
		}
	})

	t.Run("下调方向", func(t *testing.T) {
		got := renderRateTemplate("{direction}", "vip", 2.0, 0.5)
		if !strings.Contains(got, "下调") {
			t.Errorf("倍率变小应为「下调」，实际: %s", got)
		}
	})

	t.Run("空模板用默认且无残留占位符", func(t *testing.T) {
		got := renderRateTemplate("", "分组A", 1, 2)
		if !strings.Contains(got, "分组A") {
			t.Errorf("默认模板应含实体名，实际: %s", got)
		}
		for _, ph := range []string{"{entityName}", "{oldRate}", "{newRate}", "{direction}"} {
			if strings.Contains(got, ph) {
				t.Errorf("占位符 %s 未被替换: %s", ph, got)
			}
		}
	})
}

func TestRenderUserBalanceTemplate(t *testing.T) {
	got := renderUserBalanceTemplate("", "阿米娅", "42", 3.2, 10)
	for _, part := range []string{"阿米娅", "42", "3.20", "10.00"} {
		if !strings.Contains(got, part) {
			t.Errorf("默认模板缺少 %q\n实际: %s", part, got)
		}
	}
	for _, ph := range []string{"{customerName}", "{userId}", "{balance}", "{threshold}"} {
		if strings.Contains(got, ph) {
			t.Errorf("占位符 %s 未被替换: %s", ph, got)
		}
	}

	custom := renderUserBalanceTemplate("{customerName}/{userId} {balance}<{threshold}", "n", "1", 2, 3)
	if custom != "n/1 2.00<3.00" {
		t.Errorf("自定义模板渲染错误: %s", custom)
	}
}
