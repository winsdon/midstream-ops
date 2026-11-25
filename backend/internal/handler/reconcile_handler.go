package handler

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"sub2api-account-monitor/internal/config"
	"sub2api-account-monitor/internal/pkg/response"
	"sub2api-account-monitor/internal/repository"
	"sub2api-account-monitor/internal/service"

	"github.com/gin-gonic/gin"
)

// 充值登记入参约束。
const (
	rechargeNoteMaxLen     = 500
	rechargeFutureTolerant = time.Hour // 允许充值时间略晚于当前（客户端时钟偏差）
	rateMismatchRatio      = 0.01      // 实际汇率与站点充值倍率偏差超过 1% 时提示
)

// ReconcileHandler 上游充值记账与余额对账处理器。
type ReconcileHandler struct {
	svc *service.ReconcileService
	cfg *config.Config
}

// NewReconcileHandler 创建 ReconcileHandler。
func NewReconcileHandler(svc *service.ReconcileService, cfg *config.Config) *ReconcileHandler {
	return &ReconcileHandler{svc: svc, cfg: cfg}
}

// rechargeDTO 充值记录 + 到账核对结果（金额为上游计价单位，paid_cny 为人民币）。
type rechargeDTO struct {
	ID               int64   `json:"id"`
	PaidCNY          float64 `json:"paid_cny"`
	CreditedExpected float64 `json:"credited_expected"`
	OccurredAt       string  `json:"occurred_at"`
	// OccurredAtISO 带时区的 RFC3339：前端编辑回填用。occurred_at 是站点时区的展示串，
	// 浏览器时区与站点不同时按本地时间解析会让时间每存一次偏移一次。
	OccurredAtISO string  `json:"occurred_at_iso"`
	Note          string  `json:"note"`
	Operator      string  `json:"operator"`
	CreatedAt     string  `json:"created_at"`
	Credited      float64 `json:"credited"`
	Shortfall     float64 `json:"shortfall"`
	Status        string  `json:"status"` // ok | pending | short | missing | unknown
	Alerted       bool    `json:"alerted"`
	ActualRate    float64 `json:"actual_rate"`   // 付款 ÷ 应到账 = 1 上游单位实付多少元
	RateMismatch  bool    `json:"rate_mismatch"` // 与站点充值倍率不一致
}

// balanceEventDTO 余额异动。
type balanceEventDTO struct {
	ID             int64   `json:"id"`
	Kind           string  `json:"kind"`
	Amount         float64 `json:"amount"`
	BalanceBefore  float64 `json:"balance_before"`
	BalanceAfter   float64 `json:"balance_after"`
	ConsumedBefore float64 `json:"consumed_before"`
	ConsumedAfter  float64 `json:"consumed_after"`
	FromAt         string  `json:"from_at"`
	ToAt           string  `json:"to_at"`
	Status         string  `json:"status"`
	Note           string  `json:"note"`
	Notified       bool    `json:"notified"`
	Unclaimed      float64 `json:"unclaimed"` // 入账事件：未被任何登记充值认领的余量（> 0 = 未登记入账）
}

// reconcileSummaryDTO 弹窗顶部汇总。
type reconcileSummaryDTO struct {
	RechargeRate   float64 `json:"recharge_rate"`
	Tolerance      float64 `json:"tolerance"` // 上游单位
	OpenAnomalies  int     `json:"open_anomalies"`
	DeductionTotal float64 `json:"deduction_total"` // 不明扣减累计（上游单位）
	ShortfallTotal float64 `json:"shortfall_total"` // 到账不足 / 未到账差额累计（上游单位）
	UnclaimedTotal float64 `json:"unclaimed_total"` // 未登记入账累计（上游单位）
	PaidTotalCNY   float64 `json:"paid_total_cny"`  // 登记充值实付累计
	ExpectedTotal  float64 `json:"expected_total"`  // 登记充值应到累计
	CreditedTotal  float64 `json:"credited_total"`  // 登记充值实到累计
}

// respondReconcileErr 统一错误映射。
func respondReconcileErr(c *gin.Context, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		response.NotFound(c, "站点或记录不存在")
		return
	}
	response.InternalError(c, err.Error())
}

// Get GET /providers/:id/reconcile 对账全貌。
func (h *ReconcileHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.View(c.Request.Context(), id)
	if err != nil {
		respondReconcileErr(c, err)
		return
	}
	rate := view.Provider.RechargeRate
	if rate <= 0 {
		rate = 1
	}
	sum := reconcileSummaryDTO{RechargeRate: rate, Tolerance: view.Tolerance}

	recharges := make([]rechargeDTO, 0, len(view.Recharges))
	// 倒序展示（最新在上）；匹配已在 service 层按时间顺序完成
	for i := len(view.Recharges) - 1; i >= 0; i-- {
		r := view.Recharges[i]
		m := view.Matches[r.ID]
		d := rechargeDTO{
			ID: r.ID, PaidCNY: r.PaidCNY, CreditedExpected: r.CreditedExpected,
			OccurredAt: h.fmt(r.OccurredAt), OccurredAtISO: r.OccurredAt.UTC().Format(time.RFC3339), Note: r.Note, Operator: r.Operator, CreatedAt: h.fmt(r.CreatedAt),
			Credited: m.Credited, Shortfall: m.Shortfall, Status: m.Status, Alerted: r.AlertedAt != nil,
		}
		if r.CreditedExpected > 0 {
			d.ActualRate = r.PaidCNY / r.CreditedExpected
			d.RateMismatch = math.Abs(d.ActualRate-rate)/rate > rateMismatchRatio
		}
		sum.PaidTotalCNY += r.PaidCNY
		sum.ExpectedTotal += r.CreditedExpected
		sum.CreditedTotal += m.Credited
		if m.Status == service.RechargeStatusShort || m.Status == service.RechargeStatusMissing {
			sum.ShortfallTotal += m.Shortfall
		}
		recharges = append(recharges, d)
	}

	events := make([]balanceEventDTO, 0, len(view.Events))
	for _, e := range view.Events {
		d := balanceEventDTO{
			ID: e.ID, Kind: e.Kind, Amount: e.Amount,
			BalanceBefore: e.BalanceBefore, BalanceAfter: e.BalanceAfter,
			ConsumedBefore: e.ConsumedBefore, ConsumedAfter: e.ConsumedAfter,
			FromAt: h.fmt(e.FromAt), ToAt: h.fmt(e.ToAt), Status: e.Status, Note: e.Note,
			Notified: e.NotifiedAt != nil, Unclaimed: view.Unclaimed[e.ID],
		}
		switch e.Kind {
		case repository.BalanceEventDeduction:
			sum.DeductionTotal += e.Amount
		case repository.BalanceEventCredit:
			sum.UnclaimedTotal += d.Unclaimed
		}
		if e.Kind != repository.BalanceEventCredit && e.Status == repository.BalanceEventOpen {
			sum.OpenAnomalies++
		}
		events = append(events, d)
	}

	response.Success(c, gin.H{"summary": sum, "recharges": recharges, "events": events})
}

// rechargeRequest 登记 / 修改充值入参。
type rechargeRequest struct {
	PaidCNY          float64 `json:"paid_cny"`
	CreditedExpected float64 `json:"credited_expected"`
	OccurredAt       string  `json:"occurred_at"` // YYYY-MM-DD HH:mm:ss（站点时区）或 RFC3339
	Note             string  `json:"note"`
}

// parse 校验并转换入参；返回的错误文案直接给前端。
func (h *ReconcileHandler) parse(c *gin.Context) (repository.RechargeParams, bool) {
	var req rechargeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体格式不正确")
		return repository.RechargeParams{}, false
	}
	bad := func(msg string) (repository.RechargeParams, bool) {
		response.BadRequest(c, msg)
		return repository.RechargeParams{}, false
	}
	if !(req.PaidCNY > 0) || math.IsInf(req.PaidCNY, 0) {
		return bad("付款金额必须大于 0")
	}
	if !(req.CreditedExpected > 0) || math.IsInf(req.CreditedExpected, 0) {
		return bad("应到账额度必须大于 0")
	}
	at, err := h.parseTime(req.OccurredAt)
	if err != nil {
		return bad("充值时间格式不正确，应为 YYYY-MM-DD HH:mm:ss")
	}
	if at.After(time.Now().Add(rechargeFutureTolerant)) {
		return bad("充值时间不能晚于当前时间")
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > rechargeNoteMaxLen {
		return bad("备注过长（最多 500 字）")
	}
	return repository.RechargeParams{
		PaidCNY: req.PaidCNY, CreditedExpected: req.CreditedExpected,
		OccurredAt: at, Note: note, Operator: operatorOf(c),
	}, true
}

func (h *ReconcileHandler) parseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.ParseInLocation("2006-01-02 15:04:05", s, h.loc())
}

// CreateRecharge POST /providers/:id/recharges
func (h *ReconcileHandler) CreateRecharge(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	p, ok := h.parse(c)
	if !ok {
		return
	}
	r, err := h.svc.CreateRecharge(c.Request.Context(), id, p)
	if err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, gin.H{"id": r.ID})
}

// UpdateRecharge PUT /providers/:id/recharges/:rid
func (h *ReconcileHandler) UpdateRecharge(c *gin.Context) {
	id, rid, ok := parseIDs(c, "rid")
	if !ok {
		return
	}
	p, ok := h.parse(c)
	if !ok {
		return
	}
	if _, err := h.svc.UpdateRecharge(c.Request.Context(), id, rid, p); err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, gin.H{"id": rid})
}

// DeleteRecharge DELETE /providers/:id/recharges/:rid
func (h *ReconcileHandler) DeleteRecharge(c *gin.Context) {
	id, rid, ok := parseIDs(c, "rid")
	if !ok {
		return
	}
	if err := h.svc.DeleteRecharge(c.Request.Context(), id, rid); err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, nil)
}

// AckEvent POST /providers/:id/balance-events/:eid/ack {note}
func (h *ReconcileHandler) AckEvent(c *gin.Context) {
	id, eid, ok := parseIDs(c, "eid")
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&req) // 备注可省略
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > rechargeNoteMaxLen {
		response.BadRequest(c, "备注过长（最多 500 字）")
		return
	}
	if err := h.svc.AckEvent(c.Request.Context(), id, eid, note); err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, nil)
}

// Rescan POST /providers/:id/reconcile/rescan 用保留期内全部快照重跑检测（不推送）。
func (h *ReconcileHandler) Rescan(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	added, err := h.svc.Rescan(c.Request.Context(), id)
	if err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, gin.H{"added": added})
}

func (h *ReconcileHandler) loc() *time.Location {
	if h.cfg != nil && h.cfg.Location != nil {
		return h.cfg.Location
	}
	return time.Local
}

func (h *ReconcileHandler) fmt(t time.Time) string {
	return t.In(h.loc()).Format("2006-01-02 15:04:05")
}

// parseIDs 解析 :id 与第二个路径参数。
func parseIDs(c *gin.Context, second string) (int64, int64, bool) {
	id, ok := parseID(c)
	if !ok {
		return 0, 0, false
	}
	sub, err := strconv.ParseInt(c.Param(second), 10, 64)
	if err != nil || sub <= 0 {
		response.BadRequest(c, "无效的 "+second)
		return 0, 0, false
	}
	return id, sub, true
}
