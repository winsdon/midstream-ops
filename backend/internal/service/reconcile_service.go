package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"sub2api-account-monitor/internal/notify"
	"sub2api-account-monitor/internal/repository"
)

// 对账编排参数。
const (
	reconcileSyncWindowPoints = 50               // 每次同步后只看最近 50 个有效点（检测只依赖相邻 4 点）
	reconcileTimeout          = 30 * time.Second // AfterSync 链路上的总超时
	reconcileEventFreshness   = 6 * time.Hour    // 只推送 6h 内发生的扣减，首次部署不翻旧账
	reconcileRechargeAlert    = 7 * 24 * time.Hour
)

// RechargeStatusUnknown 充值早于对账数据覆盖起点，无法核对。
const RechargeStatusUnknown = "unknown"

// ReconcileView 一个站点的对账全貌（充值核对 + 余额异动），handler 与告警共用。
type ReconcileView struct {
	Provider  *repository.Provider
	Recharges []repository.UpstreamRecharge
	Matches   map[int64]RechargeMatch
	Events    []repository.BalanceEvent
	Unclaimed map[int64]float64 // 入账事件 ID → 未被任何充值认领的余量
	Tolerance float64           // 上游单位
}

// ReconcileService 上游余额对账：从快照检测余额异动、核对充值到账、推送异常。
type ReconcileService struct {
	providers     *repository.ProviderRepo
	balances      *repository.BalanceRepo
	repo          *repository.RechargeRepo
	settings      *SettingsService
	notifier      *notify.Manager
	location      *time.Location
	retentionDays int
	now           func() time.Time
}

// NewReconcileService 创建 ReconcileService。retentionDays 为快照保留天数（回扫窗口）。
func NewReconcileService(providers *repository.ProviderRepo, balances *repository.BalanceRepo, repo *repository.RechargeRepo,
	settings *SettingsService, notifier *notify.Manager, location *time.Location, retentionDays int) *ReconcileService {
	if retentionDays <= 0 {
		retentionDays = 90
	}
	if location == nil {
		location = time.Local
	}
	return &ReconcileService{providers: providers, balances: balances, repo: repo, settings: settings,
		notifier: notifier, location: location, retentionDays: retentionDays, now: time.Now}
}

// tolerance 站点对账容差（上游单位）。
func (s *ReconcileService) tolerance(p *repository.Provider) float64 {
	return reconcileTolerance(s.settings.Strategy().ReconcileToleranceCNY, p.RechargeRate)
}

// HandleSyncOutcome AfterSync 钩子：检测最近的余额异动并推送新的异常。出错只记日志。
func (s *ReconcileService) HandleSyncOutcome(o SyncOutcome) {
	if o.Provider == nil || o.Snapshot == nil || o.Snapshot.Error != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reconcileTimeout)
	defer cancel()
	snaps, err := s.balances.RecentReconcilable(ctx, o.Provider.ID, reconcileSyncWindowPoints)
	if err != nil {
		log.Printf("[reconcile] %s 读取余额快照失败: %v", o.Provider.Name, err)
		return
	}
	if _, err := s.detect(ctx, o.Provider, snaps, true); err != nil {
		log.Printf("[reconcile] %s 余额异动检测失败: %v", o.Provider.Name, err)
		return
	}
	if err := s.alertRecharges(ctx, o.Provider); err != nil {
		log.Printf("[reconcile] %s 充值到账核对失败: %v", o.Provider.Name, err)
	}
}

// Rescan 用保留期内全部快照重跑检测（只落库不推送），返回新增异动数。
func (s *ReconcileService) Rescan(ctx context.Context, providerID int64) (int, error) {
	p, err := s.providers.GetByID(ctx, providerID)
	if err != nil {
		return 0, err
	}
	snaps, err := s.balances.History(ctx, p.ID, s.retentionDays)
	if err != nil {
		return 0, fmt.Errorf("读取余额快照: %w", err)
	}
	return s.detect(ctx, p, snaps, false)
}

// detect 检测快照序列（升序）中的余额异动并幂等落库；notifyNew 时推送新出现的不明扣减。
func (s *ReconcileService) detect(ctx context.Context, p *repository.Provider, snaps []*repository.BalanceSnapshot, notifyNew bool) (int, error) {
	added := 0
	for _, ev := range detectSteps(pointsFromSnapshots(snaps), s.tolerance(p)) {
		ev.ProviderID = p.ID
		id, inserted, err := s.repo.InsertEvent(ctx, ev)
		if err != nil {
			return added, fmt.Errorf("写入余额异动: %w", err)
		}
		if !inserted {
			continue
		}
		added++
		if notifyNew && ev.Kind == repository.BalanceEventDeduction && s.now().Sub(ev.ToAt) < reconcileEventFreshness {
			ev.ID = id
			s.notifyDeduction(ctx, p, ev)
		}
	}
	return added, nil
}

// View 汇总站点对账全貌。
func (s *ReconcileService) View(ctx context.Context, providerID int64) (*ReconcileView, error) {
	p, err := s.providers.GetByID(ctx, providerID)
	if err != nil {
		return nil, err
	}
	recharges, err := s.repo.ListRecharges(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("读取充值记录: %w", err)
	}
	events, err := s.repo.ListEvents(ctx, providerID, "")
	if err != nil {
		return nil, fmt.Errorf("读取余额异动: %w", err)
	}
	coverage, err := s.coverageStart(ctx, providerID, events)
	if err != nil {
		return nil, err
	}

	var credits []repository.BalanceEvent
	for _, e := range events {
		if e.Kind == repository.BalanceEventCredit {
			credits = append(credits, e)
		}
	}
	tol := s.tolerance(p)
	matches, unclaimed := allocateRecharges(recharges, credits, tol, s.now())
	for _, r := range recharges {
		m := matches[r.ID]
		// 充值早于数据覆盖起点（监控尚未采集）：缺入账不代表没到账，标为无法核对
		if m.Status != RechargeStatusOK && (coverage == nil || r.OccurredAt.Before(*coverage)) {
			m.Status = RechargeStatusUnknown
			matches[r.ID] = m
		}
	}
	return &ReconcileView{Provider: p, Recharges: recharges, Matches: matches, Events: events,
		Unclaimed: unclaimed, Tolerance: tol}, nil
}

// coverageStart 对账数据覆盖起点：最早的成功快照与最早异动二者取早（快照会按保留期清理，异动不会）。
func (s *ReconcileService) coverageStart(ctx context.Context, providerID int64, events []repository.BalanceEvent) (*time.Time, error) {
	start, err := s.balances.EarliestAutoSnapshotAt(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("读取对账覆盖起点: %w", err)
	}
	for _, e := range events {
		if start == nil || e.FromAt.Before(*start) {
			t := e.FromAt
			start = &t
		}
	}
	return start, nil
}

// alertRecharges 推送首次判定为「到账不足 / 未到账」的近期充值（按 alerted_at 锁存，只推一次）。
func (s *ReconcileService) alertRecharges(ctx context.Context, p *repository.Provider) error {
	view, err := s.View(ctx, p.ID)
	if err != nil {
		return err
	}
	now := s.now()
	for _, r := range view.Recharges {
		m := view.Matches[r.ID]
		if r.AlertedAt != nil || now.Sub(r.OccurredAt) > reconcileRechargeAlert {
			continue
		}
		if m.Status != RechargeStatusShort && m.Status != RechargeStatusMissing {
			continue
		}
		// 先抢锁存再发：抢失败（并发同步已发 / 充值刚被修改）就不发；写库出错本轮不发，下一轮重试
		claimed, err := s.repo.ClaimRechargeAlert(ctx, r.ID, r.UpdatedAt)
		if err != nil {
			return fmt.Errorf("写充值告警锁存: %w", err)
		}
		if claimed {
			s.notifyRecharge(p, r, m)
		}
	}
	return nil
}

// notifyDeduction 推送一条不明扣减。
func (s *ReconcileService) notifyDeduction(ctx context.Context, p *repository.Provider, ev repository.BalanceEvent) {
	if err := s.repo.MarkEventNotified(ctx, ev.ID); err != nil {
		log.Printf("[reconcile] 写异动告警锁存失败（本次不发）%s: %v", p.Name, err)
		return
	}
	rate := effectiveRate(p.RechargeRate)
	spent := ev.ConsumedAfter - ev.ConsumedBefore
	text := fmt.Sprintf("**%s** 在 %s ~ %s 之间：\n余额 %.4f → %.4f，累计消耗只增加 %.4f。\n"+
		"有 **%.4f（≈¥%.2f）** 未出现在上游使用记录中，疑似被额外扣款。",
		p.Name, s.fmtTime(ev.FromAt), s.fmtTime(ev.ToAt), ev.BalanceBefore, ev.BalanceAfter, spent,
		ev.Amount, ev.Amount*rate)
	s.send(p, notify.Message{Title: "上游余额不明扣减", Text: text, Level: notify.LevelDanger,
		Links: providerLinks(p, s.settings.Strategy().ConsoleURL)})
	log.Printf("[reconcile] 不明扣减: %s %.4f (%s ~ %s)", p.Name, ev.Amount, ev.FromAt, ev.ToAt)
}

// notifyRecharge 推送一笔到账异常的充值。
func (s *ReconcileService) notifyRecharge(p *repository.Provider, r repository.UpstreamRecharge, m RechargeMatch) {
	rate := effectiveRate(p.RechargeRate)
	title := "上游充值到账不足"
	detail := fmt.Sprintf("实际到账 %.4f，差 **%.4f（≈¥%.2f）**。", m.Credited, m.Shortfall, m.Shortfall*rate)
	if m.Status == RechargeStatusMissing {
		title = "上游充值未到账"
		detail = fmt.Sprintf("已超过 %d 小时仍未检测到入账。", int(rechargeArriveWindow.Hours()))
	}
	text := fmt.Sprintf("**%s** %s 充值 ¥%.2f，应到账 %.4f。\n%s",
		p.Name, s.fmtTime(r.OccurredAt), r.PaidCNY, r.CreditedExpected, detail)
	s.send(p, notify.Message{Title: title, Text: text, Level: notify.LevelDanger,
		Links: providerLinks(p, s.settings.Strategy().ConsoleURL)})
	log.Printf("[reconcile] %s: %s 充值 #%d 应到 %.4f 实到 %.4f", title, p.Name, r.ID, r.CreditedExpected, m.Credited)
}

// send 异步定向发送：站点渠道优先，否则跟随全局余额告警渠道。
func (s *ReconcileService) send(p *repository.Provider, msg notify.Message) {
	channels := resolveChannels(p.NotifyChannels, s.settings.Strategy().BalanceNotifyChannels)
	if len(channels) == 0 || s.notifier == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.notifier.SendTo(ctx, channels, msg)
	}()
}

func (s *ReconcileService) fmtTime(t time.Time) string {
	return t.In(s.location).Format("01-02 15:04")
}

// effectiveRate 充值倍率兜底（≤0 视为 1）。
func effectiveRate(rate float64) float64 {
	if rate <= 0 {
		return 1
	}
	return rate
}

// ---- 充值登记与异动确认（handler 入口；入参格式已在边界校验） ----

// CreateRecharge 登记一笔充值。
func (s *ReconcileService) CreateRecharge(ctx context.Context, providerID int64, p repository.RechargeParams) (*repository.UpstreamRecharge, error) {
	if _, err := s.providers.GetByID(ctx, providerID); err != nil {
		return nil, err
	}
	return s.repo.CreateRecharge(ctx, providerID, p)
}

// UpdateRecharge 修改一笔充值（校验归属，防止跨站点改账）。
func (s *ReconcileService) UpdateRecharge(ctx context.Context, providerID, id int64, p repository.RechargeParams) (*repository.UpstreamRecharge, error) {
	if err := s.ownRecharge(ctx, providerID, id); err != nil {
		return nil, err
	}
	return s.repo.UpdateRecharge(ctx, id, p)
}

// DeleteRecharge 删除一笔充值。
func (s *ReconcileService) DeleteRecharge(ctx context.Context, providerID, id int64) error {
	if err := s.ownRecharge(ctx, providerID, id); err != nil {
		return err
	}
	return s.repo.DeleteRecharge(ctx, id)
}

// AckEvent 确认一条余额异动。
func (s *ReconcileService) AckEvent(ctx context.Context, providerID, id int64, note string) error {
	ev, err := s.repo.GetEvent(ctx, id)
	if err != nil {
		return err
	}
	if ev.ProviderID != providerID {
		return repository.ErrNotFound
	}
	return s.repo.AckEvent(ctx, id, note)
}

// OpenAnomalyCounts 各站点未确认异常数（列表角标）。
func (s *ReconcileService) OpenAnomalyCounts(ctx context.Context) (map[int64]int, error) {
	return s.repo.OpenAnomalyCounts(ctx)
}

func (s *ReconcileService) ownRecharge(ctx context.Context, providerID, id int64) error {
	r, err := s.repo.GetRecharge(ctx, id)
	if err != nil {
		return err
	}
	if r.ProviderID != providerID {
		return repository.ErrNotFound
	}
	return nil
}
