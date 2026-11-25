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

// reconcileDigestSpec 对账日报时刻：站点时区每天 09:00，汇总此前尚未推送的异常。
const reconcileDigestSpec = "0 9 * * *"

// digestItems 一个站点本次要汇总的异常（已抢到锁存）。
type digestItems struct {
	deductions []repository.RechargeCheck
	recharges  []digestRecharge
}

type digestRecharge struct {
	r         repository.UpstreamRecharge
	status    string
	shortfall float64
}

func (d digestItems) empty() bool { return len(d.deductions) == 0 && len(d.recharges) == 0 }

// DailyDigest 对每个登记过充值的站点补跑一轮对账，再把今天 0 点前尚未推送的
// 不明扣减与到账异常汇总成一条推送。返回推送过的站点 ID。对账关闭时不做任何事。
func (s *ReconcileService) DailyDigest(ctx context.Context) ([]int64, error) {
	if !s.settings.Strategy().ReconcileEnabled {
		return nil, nil
	}
	ids, err := s.repo.ProvidersWithRecharges(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取登记充值的站点: %w", err)
	}
	now := s.now().In(s.location)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.location)

	var sent []int64
	for _, id := range ids {
		p, err := s.providers.GetByID(ctx, id)
		if err != nil {
			log.Printf("[reconcile] 日报读取站点 #%d 失败: %v", id, err)
			continue
		}
		if err := s.reconcile(ctx, p); err != nil {
			log.Printf("[reconcile] 日报前补算 %s 失败（继续汇总已有记录）: %v", p.Name, err)
		}
		if s.notifier == nil || len(s.channels(p)) == 0 {
			continue // 没有可发的渠道：不动锁存，配好渠道后下次日报照常汇总
		}
		items, err := s.claimDigest(ctx, p, todayStart)
		if err != nil {
			// 中途出错也要把已抢到锁存的条目发出去，否则它们已标记为推送过、再也不会进日报
			log.Printf("[reconcile] 日报汇总 %s 中断（已抢到的照常推送）: %v", p.Name, err)
		}
		if items.empty() {
			continue
		}
		s.send(p, notify.Message{
			Title: "上游充值对账日报",
			Text:  s.renderDigest(p, todayStart.AddDate(0, 0, -1), items),
			Level: notify.LevelDanger,
			Links: providerLinks(p, s.settings.Strategy().ConsoleURL),
		})
		log.Printf("[reconcile] 日报: %s 不明扣减 %d 次、到账异常 %d 笔", p.Name, len(items.deductions), len(items.recharges))
		sent = append(sent, id)
	}
	return sent, nil
}

// claimDigest 抢占本次要汇总的异常（比较并交换锁存，并发两轮日报不会重复计入）。
func (s *ReconcileService) claimDigest(ctx context.Context, p *repository.Provider, before time.Time) (digestItems, error) {
	var items digestItems
	deds, err := s.repo.UnnotifiedDeductions(ctx, p.ID, before)
	if err != nil {
		return items, err
	}
	for _, d := range deds {
		ok, err := s.repo.ClaimCheckNotified(ctx, d.ID)
		if err != nil {
			return items, err
		}
		if ok {
			items.deductions = append(items.deductions, d)
		}
	}

	view, err := s.View(ctx, p.ID)
	if err != nil {
		return items, err
	}
	for _, rv := range view.Recharges {
		if rv.Recharge.AlertedAt != nil || (rv.Status != RechargeStatusShort && rv.Status != RechargeStatusMissing) {
			continue
		}
		ok, err := s.repo.ClaimRechargeAlert(ctx, rv.Recharge.ID, rv.Recharge.UpdatedAt)
		if err != nil {
			return items, err
		}
		if ok {
			items.recharges = append(items.recharges, digestRecharge{r: rv.Recharge, status: rv.Status, shortfall: rv.Shortfall})
		}
	}
	return items, nil
}

// renderDigest 日报正文（Markdown，与其他告警同风格）。
func (s *ReconcileService) renderDigest(p *repository.Provider, day time.Time, items digestItems) string {
	rate := effectiveRate(p.RechargeRate)
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**（截至 %s 24:00）\n", p.Name, day.Format("01-02"))
	if n := len(items.deductions); n > 0 {
		total, worst := 0.0, items.deductions[0]
		for _, d := range items.deductions {
			total += -d.PeriodChange
			if d.PeriodChange < worst.PeriodChange {
				worst = d
			}
		}
		fmt.Fprintf(&b, "不明扣减 %d 次，合计 **%.4f（≈¥%.2f）**；最大一次 %.4f（%s 对账点，理论余额 %.4f，实际 %.4f）\n",
			n, total, total*rate, -worst.PeriodChange, s.fmtTime(worst.CheckpointAt), worst.Theoretical, worst.Actual)
	}
	for _, it := range items.recharges {
		r := it.r
		if it.status == RechargeStatusMissing {
			fmt.Fprintf(&b, "充值未到账：%s 付款 ¥%.2f，应到 %.4f，%d 小时内未检测到入账\n",
				s.fmtTime(r.OccurredAt), r.PaidCNY, r.CreditedExpected, int(rechargeArriveWindow.Hours()))
			continue
		}
		fmt.Fprintf(&b, "充值到账不足：%s 付款 ¥%.2f，应到 %.4f，实到 %.4f，差 **%.4f（≈¥%.2f）**\n",
			s.fmtTime(r.OccurredAt), r.PaidCNY, r.CreditedExpected, r.Arrival.CreditedActual, it.shortfall, it.shortfall*rate)
	}
	return strings.TrimRight(b.String(), "\n")
}

// send 异步定向发送：站点渠道优先，否则跟随全局余额预警渠道。
func (s *ReconcileService) send(p *repository.Provider, msg notify.Message) {
	channels := s.channels(p)
	if len(channels) == 0 || s.notifier == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.notifier.SendTo(ctx, channels, msg)
	}()
}

func (s *ReconcileService) channels(p *repository.Provider) []string {
	return resolveChannels(p.NotifyChannels, s.settings.Strategy().BalanceNotifyChannels)
}

func (s *ReconcileService) fmtTime(t time.Time) string {
	return t.In(s.location).Format("01-02 15:04")
}
