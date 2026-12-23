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
	checksPageLimit        = 50        // 展开对账明细时返回最近 50 条
)

// ReconcileHandler 上游充值记账与对账处理器。
type ReconcileHandler struct {
	svc *service.ReconcileService
	cfg *config.Config
}

// NewReconcileHandler 创建 ReconcileHandler。
func NewReconcileHandler(svc *service.ReconcileService, cfg *config.Config) *ReconcileHandler {
	return &ReconcileHandler{svc: svc, cfg: cfg}
}

// rechargeDTO 充值记录 + 到账核对 + 对账汇总（额度为上游计价单位，paid_cny 为人民币）。
type rechargeDTO struct {
	ID               int64   `json:"id"`
	PaidCNY          float64 `json:"paid_cny"`
	CreditedExpected float64 `json:"credited_expected"`
	OccurredAt       string  `json:"occurred_at"`
	// OccurredAtISO 带时区的 RFC3339：前端编辑回填用。occurred_at 是站点时区的展示串，
	// 浏览器时区与站点不同时按本地时间解析会让时间每存一次偏移一次。
	OccurredAtISO string `json:"occurred_at_iso"`
	Note          string `json:"note"`
	Operator      string `json:"operator"`
	CreatedAt     string `json:"created_at"`

	Status       string  `json:"status"` // ok | over | short | pending | missing | unknown
	Shortfall    float64 `json:"shortfall"`
	ActualRate   float64 `json:"actual_rate"`   // 付款 ÷ 应到账 = 1 上游单位实付多少元
	RateMismatch bool    `json:"rate_mismatch"` // 与站点充值倍率不一致

	// 到账核对（未识别到到账时为 null）
	BalanceBefore  *float64 `json:"balance_before"`
	CreditedActual *float64 `json:"credited_actual"`
	AnchorBalance  *float64 `json:"anchor_balance"` // 起算余额 = 充值前余额 + 实到 − 期间消耗
	ArrivedAt      *string  `json:"arrived_at"`

	// 对账汇总
	CheckCount       int     `json:"check_count"`
	OpenDeductions   int     `json:"open_deductions"`
	DeductionTotal   float64 `json:"deduction_total"`
	UnrecordedCredit float64 `json:"unrecorded_credit"`
	OpenUnrecorded   int     `json:"open_unrecorded"` // 待确认入账的未登记入账次数
}

// checkDTO 一次对账。
type checkDTO struct {
	ID           int64   `json:"id"`
	CheckpointAt string  `json:"checkpoint_at"`
	SnapshotAt   string  `json:"snapshot_at"`
	Theoretical  float64 `json:"theoretical"`
	Actual       float64 `json:"actual"`
	PeriodSpend  float64 `json:"period_spend"`
	Diff         float64 `json:"diff"`
	PeriodChange float64 `json:"period_change"`
	Status       string  `json:"status"` // ok | deduction | unrecorded_credit | gap
	Acked        bool    `json:"acked"`
	Note         string  `json:"note"`
	Notified     bool    `json:"notified"`
}

// reconcileSummaryDTO 弹窗顶部汇总。
type reconcileSummaryDTO struct {
	Enabled          bool    `json:"enabled"`
	RechargeRate     float64 `json:"recharge_rate"`
	Tolerance        float64 `json:"tolerance"` // 上游单位
	IntervalHours    int     `json:"interval_hours"`
	OpenAnomalies    int     `json:"open_anomalies"`    // 未确认的不明扣减 + 到账不足 / 未到账
	DeductionTotal   float64 `json:"deduction_total"`   // 不明扣减累计（上游单位）
	ShortfallTotal   float64 `json:"shortfall_total"`   // 到账差额累计（上游单位）
	UnrecordedCredit float64 `json:"unrecorded_credit"` // 未登记入账累计（上游单位）
	OpenUnrecorded   int     `json:"open_unrecorded"`   // 待确认入账的未登记入账次数（提示，不计入异常）
}

// respondReconcileErr 统一错误映射。
func respondReconcileErr(c *gin.Context, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		response.NotFound(c, "站点或记录不存在")
		return
	}
	if errors.Is(err, service.ErrCheckNotAckable) {
		response.BadRequest(c, err.Error())
		return
	}
	response.InternalError(c, err.Error())
}

// Get GET /providers/:id/reconcile 充值列表 + 到账核对 + 对账汇总（明细按需另取）。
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
	sum := reconcileSummaryDTO{Enabled: view.Enabled, RechargeRate: rate, Tolerance: view.Tolerance, IntervalHours: view.IntervalHours}

	out := make([]rechargeDTO, 0, len(view.Recharges))
	for i := len(view.Recharges) - 1; i >= 0; i-- { // 倒序展示（最新在上）
		rv := view.Recharges[i]
		d := h.toRechargeDTO(rv, rate)
		sum.OpenAnomalies += rv.Stats.OpenDeductions
		sum.DeductionTotal += rv.Stats.DeductionTotal
		sum.UnrecordedCredit += rv.Stats.UnrecordedCredit
		sum.OpenUnrecorded += rv.Stats.OpenUnrecorded
		if rv.Status == service.RechargeStatusShort || rv.Status == service.RechargeStatusMissing {
			sum.OpenAnomalies++
			sum.ShortfallTotal += rv.Shortfall
		}
		out = append(out, d)
	}
	response.Success(c, gin.H{"summary": sum, "recharges": out})
}

func (h *ReconcileHandler) toRechargeDTO(rv service.RechargeView, rate float64) rechargeDTO {
	r := rv.Recharge
	d := rechargeDTO{
		ID: r.ID, PaidCNY: r.PaidCNY, CreditedExpected: r.CreditedExpected,
		OccurredAt: h.fmt(r.OccurredAt), OccurredAtISO: r.OccurredAt.UTC().Format(time.RFC3339),
		Note: r.Note, Operator: r.Operator, CreatedAt: h.fmt(r.CreatedAt),
		Status: rv.Status, Shortfall: rv.Shortfall,
		CheckCount: rv.Stats.Total, OpenDeductions: rv.Stats.OpenDeductions,
		DeductionTotal: rv.Stats.DeductionTotal, UnrecordedCredit: rv.Stats.UnrecordedCredit,
		OpenUnrecorded: rv.Stats.OpenUnrecorded,
	}
	if r.CreditedExpected > 0 {
		d.ActualRate = r.PaidCNY / r.CreditedExpected
		d.RateMismatch = math.Abs(d.ActualRate-rate)/rate > rateMismatchRatio
	}
	if a := r.Arrival; a != nil {
		before, credited, anchor := a.BalanceBefore, a.CreditedActual, a.AnchorBalance
		arrived := h.fmt(a.ArrivedAt)
		d.BalanceBefore, d.CreditedActual, d.AnchorBalance, d.ArrivedAt = &before, &credited, &anchor, &arrived
	}
	return d
}

// Checks GET /providers/:id/recharges/:rid/checks 一笔充值最近 50 条对账记录。
func (h *ReconcileHandler) Checks(c *gin.Context) {
	id, rid, ok := parseIDs(c, "rid")
	if !ok {
		return
	}
	checks, err := h.svc.Checks(c.Request.Context(), id, rid, checksPageLimit)
	if err != nil {
		respondReconcileErr(c, err)
		return
	}
	out := make([]checkDTO, 0, len(checks))
	for _, ck := range checks {
		out = append(out, checkDTO{
			ID: ck.ID, CheckpointAt: h.fmt(ck.CheckpointAt), SnapshotAt: h.fmt(ck.SnapshotAt),
			Theoretical: ck.Theoretical, Actual: ck.Actual, PeriodSpend: ck.PeriodSpend,
			Diff: ck.Diff, PeriodChange: ck.PeriodChange, Status: ck.Status,
			Acked: ck.Acked, Note: ck.Note, Notified: ck.NotifiedAt != nil,
		})
	}
	response.Success(c, gin.H{"items": out})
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

// UpdateRecharge PUT /providers/:id/recharges/:rid（到账结果与对账记录清空重算）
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

// AckCheck POST /providers/:id/recharge-checks/:cid/ack {note}
// 不明扣减 = 已核实；未登记入账 = 确认入账。
func (h *ReconcileHandler) AckCheck(c *gin.Context) {
	id, cid, ok := parseIDs(c, "cid")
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
	if err := h.svc.AckCheck(c.Request.Context(), id, cid, note); err != nil {
		respondReconcileErr(c, err)
		return
	}
	response.Success(c, nil)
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
