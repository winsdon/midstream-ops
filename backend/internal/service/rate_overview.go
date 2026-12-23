package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"sub2api-account-monitor/internal/repository"
)

// 分组倍率总览：以本站分组为主，展开看它的货从哪几家供应商的哪个分组进、进价多少、利润多少。
//
// 利润按「每 1 单位官价」算，与统计页同口径（收入恒为 CNY，成本折 CNY）：
//
//	成本倍率 = 上游倍率 × 结算倍率 × 充值倍率（1 上游单位折多少 CNY）
//	利润     = 本站倍率 − 成本倍率
//	利润率   = 利润 ÷ 本站倍率

// ErrLocalPGUnavailable 线上 sub2api 库不可用，读不到本站分组。
var ErrLocalPGUnavailable = errors.New("线上数据库暂不可用")

// SupplierGroupRate 本站分组的一个进货渠道：某供应商的某个上游分组。
type SupplierGroupRate struct {
	ProviderID    int64
	ProviderName  string
	UpstreamGroup string // 空串 = 账号已关联该供应商，但不知道走哪个分组
	// UpstreamRate 实际计费倍率：优先上游 key 的实际倍率（含专属价），否则取分组公开倍率。
	// key 倍率是成本同步时读到的，分组在那之后调过价就以分组现价为准（见 buildRateOverview）。
	UpstreamRate *float64
	// GroupRate / PrevRate / RateSince / Deleted 取自上游分组倍率快照（公开价及其上次调整）。
	GroupRate *float64
	PrevRate  *float64
	RateSince *time.Time
	Deleted   bool // 上游已下架该分组
	// HistoryEntityID 该分组在倍率快照里的实体 id，查调整历史用；空串 = 快照里没有这个分组。
	HistoryEntityID string
	SettlementRate  float64
	RechargeRate    float64
	SelfOperated    bool
	// CostRate / Profit / Margin 倍率未知或自营站（上游实扣不计成本）时为 nil。
	CostRate     *float64
	Profit       *float64
	Margin       *float64
	AccountCount int
}

// LocalGroupRate 一个本站分组及其全部进货渠道。
type LocalGroupRate struct {
	GroupID      int64
	Name         string
	Platform     string
	Status       string
	Rate         float64
	PrevRate     *float64   // 上一次不同的倍率（快照推导）
	RateSince    *time.Time // 当前倍率生效时刻
	AccountCount int
	Suppliers    []SupplierGroupRate
}

// rateOverviewInput buildRateOverview 的全部输入（已从两个库读出）。
type rateOverviewInput struct {
	groups      []repository.PGGroup
	members     map[int64][]int64 // group_id → account_id
	links       []repository.AccountUpstreamGroup
	snapshots   []*repository.RateSnapshot // 本站 + 上游的分组当前倍率
	providers   []*repository.Provider
	settlements map[int64]map[string]float64 // provider_id → 上游分组名 → 结算倍率
}

// supplierKey 一个进货渠道的身份。
type supplierKey struct {
	providerID int64
	group      string
}

// buildRateOverview 纯逻辑：把分组、成员、账号的上游归属与倍率快照拼成总览。分组顺序跟随输入。
func buildRateOverview(in rateOverviewInput) []LocalGroupRate {
	localSnap := make(map[string]*repository.RateSnapshot)
	upstreamSnap := make(map[supplierKey]*repository.RateSnapshot)
	for _, s := range in.snapshots {
		if s.Scope == "local" {
			localSnap[s.EntityID] = s
			continue
		}
		upstreamSnap[supplierKey{s.ProviderID, strings.TrimSpace(s.Name)}] = s
	}
	providers := make(map[int64]*repository.Provider, len(in.providers))
	for _, p := range in.providers {
		providers[p.ID] = p
	}
	linksByAccount := make(map[int64][]repository.AccountUpstreamGroup)
	for _, l := range in.links {
		linksByAccount[l.AccountID] = append(linksByAccount[l.AccountID], l)
	}

	out := make([]LocalGroupRate, 0, len(in.groups))
	for _, g := range in.groups {
		row := LocalGroupRate{
			GroupID: g.ID, Name: g.Name, Platform: g.Platform, Status: g.Status,
			Rate: g.RateMultiplier, AccountCount: len(in.members[g.ID]),
		}
		// 上次倍率只在快照与线上现值一致时才可信：刚改价、轮询还没跟上时宁可不显示
		if s := localSnap[strconv.FormatInt(g.ID, 10)]; s != nil && nearRate(s.Rate, g.RateMultiplier) {
			since := s.FirstSeenAt
			row.PrevRate, row.RateSince = changedPrev(s), &since
		}

		agg := make(map[supplierKey]*SupplierGroupRate)
		keyRates := make(map[supplierKey]keyRate) // 各渠道 key 的实际倍率
		var order []supplierKey
		for _, accID := range in.members[g.ID] {
			for _, l := range linksByAccount[accID] {
				p := providers[l.ProviderID]
				if p == nil {
					continue // 供应商已删除
				}
				k := supplierKey{l.ProviderID, l.GroupName}
				sup := agg[k]
				if sup == nil {
					sup = newSupplier(p, l.GroupName, upstreamSnap[k], in.settlements)
					agg[k] = sup
					order = append(order, k)
				}
				sup.AccountCount++
				// 同一分组下多把 key 的实际倍率不同时取高的：成本宁可高估
				if l.KeyRate != nil && *l.KeyRate > keyRates[k].rate {
					keyRates[k] = keyRate{rate: *l.KeyRate, at: l.KeyRateAt}
				}
			}
		}
		for _, k := range order {
			sup := agg[k]
			// key 的实际倍率优先于分组公开价——除非分组在读到 key 倍率之后又调过价：
			// 成本同步落后（失败 / 暂停）时 key 倍率还是旧价，继续用它会按旧进价算利润
			if kr, ok := keyRates[k]; ok && !repricedAfter(upstreamSnap[k], kr.at) {
				v := kr.rate
				sup.UpstreamRate = &v
			}
			applyProfit(sup, g.RateMultiplier)
			row.Suppliers = append(row.Suppliers, *sup)
		}
		sort.SliceStable(row.Suppliers, func(i, j int) bool {
			a, b := row.Suppliers[i], row.Suppliers[j]
			if a.ProviderName != b.ProviderName {
				return a.ProviderName < b.ProviderName
			}
			return a.UpstreamGroup < b.UpstreamGroup
		})
		out = append(out, row)
	}
	return out
}

// keyRate 成本同步读到的 key 倍率及读到它的时刻。
type keyRate struct {
	rate float64
	at   time.Time
}

// repricedAfter 分组的当前倍率是否在 at 之后才生效。
func repricedAfter(snap *repository.RateSnapshot, at time.Time) bool {
	return snap != nil && snap.FirstSeenAt.After(at)
}

// newSupplier 建一个进货渠道（倍率先取分组公开价，有 key 实际倍率时由调用方覆盖）。
func newSupplier(p *repository.Provider, group string, snap *repository.RateSnapshot, settlements map[int64]map[string]float64) *SupplierGroupRate {
	sup := &SupplierGroupRate{
		ProviderID: p.ID, ProviderName: p.Name, UpstreamGroup: group,
		SettlementRate: 1, RechargeRate: effectiveRate(p.RechargeRate), SelfOperated: p.SelfOperated,
	}
	if v := settlements[p.ID][group]; v > 0 {
		sup.SettlementRate = v
	}
	if snap != nil {
		groupRate, rate, since := snap.Rate, snap.Rate, snap.FirstSeenAt
		sup.GroupRate, sup.UpstreamRate = &groupRate, &rate
		sup.PrevRate, sup.RateSince = changedPrev(snap), &since
		sup.Deleted, sup.HistoryEntityID = snap.Deleted, snap.EntityID
	}
	return sup
}

// applyProfit 按本站倍率算成本倍率、利润与利润率。自营站的上游实扣不是真实支出，不算。
func applyProfit(sup *SupplierGroupRate, localRate float64) {
	if sup.UpstreamRate == nil || sup.SelfOperated {
		return
	}
	cost := *sup.UpstreamRate * sup.SettlementRate * sup.RechargeRate
	profit := localRate - cost
	sup.CostRate, sup.Profit = &cost, &profit
	if localRate > 0 {
		margin := profit / localRate
		sup.Margin = &margin
	}
}

// changedPrev 快照的上一次倍率；与当前相同（消失后原价复活）时不算调整，返回 nil。
func changedPrev(s *repository.RateSnapshot) *float64 {
	if s.PrevRate == nil || nearRate(*s.PrevRate, s.Rate) {
		return nil
	}
	v := *s.PrevRate
	return &v
}

func nearRate(a, b float64) bool {
	d := a - b
	return d < rateEpsilon && d > -rateEpsilon
}

// RateOverviewService 分组倍率总览（只读，数据全部来自本地库与线上只读库，不打上游）。
type RateOverviewService struct {
	pg        *repository.PG
	rates     *repository.RateRepo
	providers *repository.ProviderRepo
	costs     *repository.UpstreamCostRepo
}

// NewRateOverviewService 创建 RateOverviewService。
func NewRateOverviewService(pg *repository.PG, rates *repository.RateRepo, providers *repository.ProviderRepo, costs *repository.UpstreamCostRepo) *RateOverviewService {
	return &RateOverviewService{pg: pg, rates: rates, providers: providers, costs: costs}
}

// Groups 返回全部本站分组的倍率总览。
//
// 六个查询互不依赖，并发取：应用与数据库不在同一台机器，串行的往返时间会直接叠到首屏上。
func (s *RateOverviewService) Groups(ctx context.Context) ([]LocalGroupRate, error) {
	if s.pg == nil || !s.pg.Available() {
		return nil, ErrLocalPGUnavailable
	}
	var in rateOverviewInput
	g, ctx := errgroup.WithContext(ctx)
	fetch := func(what string, fn func() error) {
		g.Go(func() error {
			if err := fn(); err != nil {
				return fmt.Errorf("读取%s: %w", what, err)
			}
			return nil
		})
	}
	fetch("本站分组", func() (err error) { in.groups, err = s.pg.ListGroups(ctx); return })
	fetch("分组成员", func() (err error) { in.members, err = s.pg.GroupAccountIDs(ctx); return })
	fetch("账号上游归属", func() (err error) { in.links, err = s.costs.AccountUpstreamGroups(ctx); return })
	fetch("倍率快照", func() (err error) {
		in.snapshots, err = s.rates.CurrentList(ctx, repository.CurrentFilter{EntityType: "group", IncludeDeleted: true})
		return
	})
	fetch("供应商", func() (err error) { in.providers, err = s.providers.List(ctx); return })
	fetch("结算倍率", func() (err error) { in.settlements, err = s.costs.GroupSettlementRates(ctx, nil); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return buildRateOverview(in), nil
}
