package handler

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"sub2api-account-monitor/internal/pkg/response"
	"sub2api-account-monitor/internal/repository"
	"sub2api-account-monitor/internal/service"

	"github.com/gin-gonic/gin"
)

type settlementRateReader interface {
	GroupSettlementRates(ctx context.Context, providerID *int64) (map[int64]map[string]float64, error)
}

// RateHandler 倍率快照处理器（历史 + 当前列表 + 本站分组总览）。
type RateHandler struct {
	rateSvc     *service.RateService
	overview    *service.RateOverviewService
	settlements settlementRateReader
}

// NewRateHandler 创建 RateHandler。
func NewRateHandler(rateSvc *service.RateService) *RateHandler {
	return &RateHandler{rateSvc: rateSvc}
}

// SetSettlementReader 注入上游分组结算倍率读取器（未注入时默认均为 1）。
func (h *RateHandler) SetSettlementReader(r settlementRateReader) { h.settlements = r }

// SetOverviewService 注入分组倍率总览服务（未注入时 /rates/groups 返回 503）。
func (h *RateHandler) SetOverviewService(s *service.RateOverviewService) { h.overview = s }

const rateTimeLayout = "2006-01-02 15:04:05"

// supplierRateDTO 本站分组的一个进货渠道（倍率未知 / 自营站时成本与利润为 null）。
type supplierRateDTO struct {
	ProviderID    int64    `json:"provider_id"`
	ProviderName  string   `json:"provider_name"`
	UpstreamGroup string   `json:"upstream_group"`
	UpstreamRate  *float64 `json:"upstream_rate"` // 实际计费倍率（key 专属价优先）
	GroupRate     *float64 `json:"group_rate"`    // 分组公开倍率
	PrevRate      *float64 `json:"prev_rate"`
	RateSince     *string  `json:"rate_since"`
	Deleted       bool     `json:"deleted"`
	// HistoryEntityID 查调整历史用的快照实体 id；空串 = 快照里没有这个分组
	HistoryEntityID string   `json:"history_entity_id"`
	SettlementRate  float64  `json:"settlement_rate"`
	RechargeRate    float64  `json:"recharge_rate"`
	SelfOperated    bool     `json:"self_operated"`
	CostRate        *float64 `json:"cost_rate"` // 上游倍率 × 结算倍率 × 充值倍率
	Profit          *float64 `json:"profit"`    // 本站倍率 − 成本倍率
	Margin          *float64 `json:"margin"`    // 利润 ÷ 本站倍率
	AccountCount    int      `json:"account_count"`
}

// localGroupRateDTO 一个本站分组及其进货渠道。
type localGroupRateDTO struct {
	GroupID      int64             `json:"group_id"`
	Name         string            `json:"name"`
	Platform     string            `json:"platform"`
	Status       string            `json:"status"`
	Rate         float64           `json:"rate"`
	PrevRate     *float64          `json:"prev_rate"`
	RateSince    *string           `json:"rate_since"`
	AccountCount int               `json:"account_count"`
	Suppliers    []supplierRateDTO `json:"suppliers"`
}

func fmtRateTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(rateTimeLayout)
	return &s
}

// Groups GET /rates/groups
// 分组倍率页主列表：本站分组当前倍率，附各供应商对应的上游分组倍率、成本倍率与利润。
func (h *RateHandler) Groups(c *gin.Context) {
	if h.overview == nil {
		response.ServiceUnavailable(c, "分组倍率总览未启用")
		return
	}
	groups, err := h.overview.Groups(c.Request.Context())
	if errors.Is(err, service.ErrLocalPGUnavailable) {
		response.ServiceUnavailable(c, err.Error())
		return
	}
	if err != nil {
		response.InternalError(c, "查询失败: "+err.Error())
		return
	}
	out := make([]localGroupRateDTO, 0, len(groups))
	for _, g := range groups {
		d := localGroupRateDTO{
			GroupID: g.GroupID, Name: g.Name, Platform: g.Platform, Status: g.Status,
			Rate: g.Rate, PrevRate: g.PrevRate, RateSince: fmtRateTime(g.RateSince),
			AccountCount: g.AccountCount, Suppliers: make([]supplierRateDTO, 0, len(g.Suppliers)),
		}
		for _, s := range g.Suppliers {
			d.Suppliers = append(d.Suppliers, supplierRateDTO{
				ProviderID: s.ProviderID, ProviderName: s.ProviderName, UpstreamGroup: s.UpstreamGroup,
				UpstreamRate: s.UpstreamRate, GroupRate: s.GroupRate, PrevRate: s.PrevRate,
				RateSince: fmtRateTime(s.RateSince), Deleted: s.Deleted, HistoryEntityID: s.HistoryEntityID,
				SettlementRate: s.SettlementRate, RechargeRate: s.RechargeRate, SelfOperated: s.SelfOperated,
				CostRate: s.CostRate, Profit: s.Profit, Margin: s.Margin, AccountCount: s.AccountCount,
			})
		}
		out = append(out, d)
	}
	response.Success(c, gin.H{"items": out, "total": len(out)})
}

// snapshotToH 快照行 → JSON（old_rate 由 prev_rate 提供，兼容旧前端字段名）。
func snapshotToH(it *repository.RateSnapshot) gin.H {
	h := gin.H{
		"id":            it.ID,
		"scope":         it.Scope,
		"provider_id":   it.ProviderID,
		"entity_type":   it.EntityType,
		"entity_id":     it.EntityID,
		"entity_name":   it.Name,
		"rate":          it.Rate,
		"new_rate":      it.Rate, // 兼容旧字段
		"platform":      it.Platform,
		"first_seen_at": it.FirstSeenAt.Format(rateTimeLayout),
		"last_seen_at":  it.LastSeenAt.Format(rateTimeLayout),
		"observed_at":   it.FirstSeenAt.Format(rateTimeLayout), // 兼容旧字段
		"deleted":       it.Deleted,
	}
	if it.PrevRate != nil {
		h["old_rate"] = *it.PrevRate
		h["prev_rate"] = *it.PrevRate
	}
	return h
}

// History GET /rates/history?scope=&provider_id=&entity_type=&entity_id=&changes_only=&page=&page_size=
func (h *RateHandler) History(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)
	f := repository.SnapshotFilter{
		Scope:      c.Query("scope"),
		EntityType: c.Query("entity_type"),
		EntityID:   c.Query("entity_id"),
		// changes_only=true：只要真正的调整（过滤在 SQL 里做，分页与 total 才对得上）
		ChangesOnly: c.Query("changes_only") == "true",
		Page:        page,
		PageSize:    pageSize,
	}
	if pid := c.Query("provider_id"); pid != "" {
		if v, err := strconv.ParseInt(pid, 10, 64); err == nil {
			f.ProviderID = &v
		}
	}
	items, total, err := h.rateSvc.History(c.Request.Context(), f)
	if err != nil {
		response.InternalError(c, "查询失败: "+err.Error())
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, snapshotToH(it))
	}
	response.Paginated(c, out, total, page, pageSize)
}

// Current GET /rates/current?scope=local|upstream&provider_id=&include_deleted=
// 每实体当前生效倍率 + 上次倍率（供应商分组弹窗用；分组倍率页主列表见 Groups）。
func (h *RateHandler) Current(c *gin.Context) {
	scope := c.Query("scope")
	if scope == "" {
		scope = "upstream"
	}
	if scope != "local" && scope != "upstream" {
		response.BadRequest(c, "scope 须为 local|upstream")
		return
	}
	var providerID *int64
	if pid := c.Query("provider_id"); pid != "" {
		if v, err := strconv.ParseInt(pid, 10, 64); err == nil {
			providerID = &v
		}
	}
	includeDeleted := c.Query("include_deleted") == "true"

	items, err := h.rateSvc.CurrentList(c.Request.Context(), repository.CurrentFilter{
		Scope: scope, ProviderID: providerID, IncludeDeleted: includeDeleted,
	})
	if err != nil {
		response.InternalError(c, "查询失败: "+err.Error())
		return
	}
	var settlementMap map[int64]map[string]float64
	if scope == "upstream" && h.settlements != nil {
		settlementMap, _ = h.settlements.GroupSettlementRates(c.Request.Context(), providerID)
	}
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		row := snapshotToH(it)
		if scope == "upstream" && it.EntityType == "group" {
			row["settlement_rate"] = resolveGroupSettlementRate(settlementMap, it)
		}
		out = append(out, row)
	}
	response.Success(c, gin.H{"items": out, "total": len(out)})
}

func resolveGroupSettlementRate(settlementMap map[int64]map[string]float64, it *repository.RateSnapshot) float64 {
	if it == nil {
		return 1
	}
	if byGroup := settlementMap[it.ProviderID]; byGroup != nil {
		if v, ok := byGroup[strings.TrimSpace(it.Name)]; ok && v > 0 {
			return v
		}
		if v, ok := byGroup[strings.TrimSpace(it.EntityID)]; ok && v > 0 {
			return v
		}
	}
	return 1
}
