package service

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"sub2api-account-monitor/internal/config"
	"sub2api-account-monitor/internal/repository"
)

// BalanceService 供应商余额采集编排（平台中性：sub2api / new-api 分发）。
type BalanceService struct {
	providerRepo *repository.ProviderRepo
	balanceRepo  *repository.BalanceRepo
	client       *Sub2apiClient
	newapiClient *NewAPIClient
	tokens       *providerTokenManager
	cfg          *config.Config
}

// NewBalanceService 创建 BalanceService。
func NewBalanceService(providerRepo *repository.ProviderRepo, balanceRepo *repository.BalanceRepo, cfg *config.Config) *BalanceService {
	timeout := time.Duration(cfg.Balance.TimeoutSeconds) * time.Second
	statsTimeout := time.Duration(cfg.Balance.StatsTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
		if statsTimeout <= 0 {
			statsTimeout = 60 * time.Second
		}
	}
	if statsTimeout <= 0 {
		statsTimeout = timeout
	}
	if statsTimeout < timeout {
		statsTimeout = timeout
	}
	client := NewSub2apiClientWithStatsTimeout(timeout, statsTimeout)
	newapiClient := NewNewAPIClient(timeout)
	return &BalanceService{
		providerRepo: providerRepo,
		balanceRepo:  balanceRepo,
		client:       client,
		newapiClient: newapiClient,
		tokens:       newTokenManager(providerRepo, client, newapiClient),
		cfg:          cfg,
	}
}

// Client 暴露 sub2api 客户端（供 test-connection）。
func (s *BalanceService) Client() *Sub2apiClient { return s.client }

// NewAPIClient 暴露 new-api 客户端（供 test-connection）。
func (s *BalanceService) NewAPIClient() *NewAPIClient { return s.newapiClient }

// Tokens 暴露 token 管理器（成本同步复用同一登录态）。
func (s *BalanceService) Tokens() *providerTokenManager { return s.tokens }

// collect 执行采集：取会话 → 拉指标 → 落快照 + 更新冗余列。
func (s *BalanceService) collect(ctx context.Context, p *repository.Provider) (*repository.BalanceSnapshot, error) {
	snap := &repository.BalanceSnapshot{
		ProviderID: p.ID,
		Currency:   "USD",
		Source:     "auto",
	}

	balance, metrics, err := s.fetchBalanceAndMetrics(ctx, p)
	if err != nil {
		errStr := truncate(err.Error(), 500)
		snap.Error = &errStr
		if dbErr := s.balanceRepo.InsertSnapshot(ctx, snap); dbErr != nil {
			return nil, dbErr
		}
		_ = s.providerRepo.UpdateBalanceCache(ctx, p.ID, p.LastBalance, &errStr)
		return snap, nil // 返回带 error 的快照，不视为致命
	}

	snap.Balance = balance
	if metrics != nil {
		if mj, mErr := json.Marshal(metrics); mErr == nil {
			ms := string(mj)
			snap.Metrics = &ms
		}
	}
	if err := s.balanceRepo.InsertSnapshot(ctx, snap); err != nil {
		return nil, err
	}
	_ = s.providerRepo.UpdateBalanceCache(ctx, p.ID, balance, nil)
	return snap, nil
}

// fetchBalanceAndMetrics 平台分发：取余额与仪表盘指标，含一次 401 重建会话。
func (s *BalanceService) fetchBalanceAndMetrics(ctx context.Context, p *repository.Provider) (*float64, *DashboardStats, error) {
	if p.Platform == "new-api" {
		return s.fetchNewAPI(ctx, p)
	}
	return s.fetchSub2api(ctx, p)
}

// fetchSub2api sub2api：轻量取余额保底（登录余额或 /auth/me）+ /usage/dashboard/stats 补指标。
//
// 与 fetchNewAPI 同构：优先拿到余额，再拉大表聚合的仪表盘统计。仪表盘超时或报错时，
// 只要已有余额就降级只落余额快照，不把整站打红、不阻断余额告警/倍率/成本同步。
func (s *BalanceService) fetchSub2api(ctx context.Context, p *repository.Provider) (*float64, *DashboardStats, error) {
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	balance := sess.Balance
	refreshed := false

	// 复用缓存 token / refresh token 时登录响应不含余额；先调轻量的 /auth/me 保底，
	// 同时在轻量接口上完成 401 探测与会话刷新，避免 401 拖到慢仪表盘才发现。
	if balance == nil {
		b, bErr := s.client.GetBalance(ctx, p.BaseURL, sess.AccessToken)
		if bErr != nil && IsUnauthorized(bErr) {
			sess, err = s.tokens.refresh(ctx, p)
			if err != nil {
				return nil, nil, err
			}
			refreshed = true
			balance = sess.Balance
			if balance == nil {
				b, bErr = s.client.GetBalance(ctx, p.BaseURL, sess.AccessToken)
			} else {
				bErr = nil
			}
		}
		if bErr != nil && isTimeoutError(bErr) {
			// 连轻量的 /auth/me 都超时，说明上游整站不可达，不再继续苦等 60s 仪表盘
			return nil, nil, bErr
		}
		if bErr == nil && b != nil {
			balance = b
		}
	}

	stats, err := s.client.GetDashboardStats(ctx, p.BaseURL, sess.AccessToken)
	if err != nil && IsUnauthorized(err) && !refreshed {
		sess, err = s.tokens.refresh(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		if sess.Balance != nil {
			balance = sess.Balance
		} else if balance == nil {
			if b, bErr := s.client.GetBalance(ctx, p.BaseURL, sess.AccessToken); bErr == nil && b != nil {
				balance = b
			}
		}
		stats, err = s.client.GetDashboardStats(ctx, p.BaseURL, sess.AccessToken)
	}
	if err != nil {
		// 仪表盘失败但已有余额（登录响应或 /auth/me）：降级返回余额，metrics 为 nil
		if balance != nil {
			log.Printf("[balance] 供应商 %s 仪表盘指标拉取失败（余额已获取，降级落库）: %v", p.Name, err)
			return balance, nil, nil
		}
		return nil, nil, err
	}

	// 兜底：若前面未取到余额（如 /auth/me 瞬时返回非超时错误），再试一次
	if balance == nil {
		if b, bErr := s.client.GetBalance(ctx, p.BaseURL, sess.AccessToken); bErr == nil {
			balance = b
		}
	}
	return balance, stats, nil
}

// fetchNewAPI new-api：/user/self 的 quota 折美元 + /log/self/stat 今日消耗。
// 复用 DashboardStats 结构（只填 new-api 能给的字段），快照格式与 sub2api 一致。
func (s *BalanceService) fetchNewAPI(ctx context.Context, p *repository.Provider) (*float64, *DashboardStats, error) {
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return nil, nil, err
	}

	self, err := s.newapiClient.GetSelf(ctx, p.BaseURL, sess.NewAPI)
	if err != nil {
		if IsUnauthorized(err) {
			sess, err = s.tokens.refresh(ctx, p)
			if err != nil {
				return nil, nil, err
			}
			self, err = s.newapiClient.GetSelf(ctx, p.BaseURL, sess.NewAPI)
		}
		if err != nil {
			return nil, nil, err
		}
	}

	qpu := p.QuotaPerUnit
	if qpu <= 0 {
		qpu = s.newapiClient.GetQuotaPerUnit(ctx, p.BaseURL)
		_ = s.providerRepo.UpdateSession(ctx, p.ID, p.SessionCookie, p.UpstreamUserID, qpu)
		p.QuotaPerUnit = qpu
	}
	balance := self.Quota / qpu

	// 今日消耗（失败不阻断余额落库）
	stats := &DashboardStats{}
	start, end := s.cfg.TodayRange()
	if quota, requests, err := s.newapiClient.GetTodayStat(ctx, p.BaseURL, sess.NewAPI, start, end); err == nil {
		cost := quota / qpu
		stats.TodayActualCost = &cost
		if requests > 0 {
			stats.TodayRequests = &requests
		}
	}
	total := self.UsedQuota / qpu
	stats.TotalActualCost = &total

	return &balance, stats, nil
}

// RecordManual 手动记账（source=manual）。
func (s *BalanceService) RecordManual(ctx context.Context, providerID int64, balance float64) (*repository.BalanceSnapshot, error) {
	if _, err := s.providerRepo.GetByID(ctx, providerID); err != nil {
		return nil, err
	}
	snap := &repository.BalanceSnapshot{
		ProviderID: providerID,
		Balance:    &balance,
		Currency:   "USD",
		Source:     "manual",
	}
	if err := s.balanceRepo.InsertSnapshot(ctx, snap); err != nil {
		return nil, err
	}
	_ = s.providerRepo.UpdateBalanceCache(ctx, providerID, &balance, nil)
	return snap, nil
}

// History 返回快照历史。
func (s *BalanceService) History(ctx context.Context, providerID int64, days int) ([]*repository.BalanceSnapshot, error) {
	return s.balanceRepo.History(ctx, providerID, days)
}

// LatestSnapshots 批量返回各供应商最新快照（列表页展示今日消费等指标）。
func (s *BalanceService) LatestSnapshots(ctx context.Context) (map[int64]*repository.BalanceSnapshot, error) {
	return s.balanceRepo.LatestSnapshots(ctx)
}
