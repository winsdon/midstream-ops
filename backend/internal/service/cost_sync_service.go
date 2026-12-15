package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"sub2api-account-monitor/internal/config"
	"sub2api-account-monitor/internal/pkg/keyidentity"
	"sub2api-account-monitor/internal/repository"
)

// CostSyncService 同步上游供应商的真实成本（per-key 实扣）到本地库。
//
// 口径：上游 actual_cost = 倍率折后实扣，即我们真正付给供应商的金额。
// 本站 usage_logs 的 total_cost × account_rate_multiplier 只是本站视角的估算，
// 在账号倍率未维护时会等于官价，与真实支出可差一个数量级，故仅作对照。
type CostSyncService struct {
	providerRepo *repository.ProviderRepo
	costRepo     *repository.UpstreamCostRepo
	pg           *repository.PG
	client       *Sub2apiClient
	newapiClient *NewAPIClient
	tokens       *providerTokenManager
	cfg          *config.Config
	now          func() time.Time
}

// NewCostSyncService 创建 CostSyncService。
func NewCostSyncService(
	providerRepo *repository.ProviderRepo,
	costRepo *repository.UpstreamCostRepo,
	pg *repository.PG,
	cfg *config.Config,
) *CostSyncService {
	timeout := time.Duration(cfg.Cost.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := NewSub2apiClient(timeout)
	newapiClient := NewNewAPIClient(timeout)
	return &CostSyncService{
		providerRepo: providerRepo,
		costRepo:     costRepo,
		pg:           pg,
		client:       client,
		newapiClient: newapiClient,
		tokens:       newTokenManager(providerRepo, client, newapiClient),
		cfg:          cfg,
		now:          time.Now,
	}
}

// backfillDays 首次同步时回补的历史天数（上游逐日接口上限 90）。
const backfillDays = 90

// catchUpWindow 返回本轮需用逐日接口重拉的窗口天数（含今天），0 = 无需补。
//
// 常规同步只写「今天」一行：零点前最后一次同步之后到 24:00 的消耗、停机或连续失败的
// 那几天都永远补不上。finalizedThrough 记录已终结到哪天，落后于昨天就把
// (finalizedThrough, 昨天] 连同今天一起重拉一遍；写入走 GREATEST，重拉不会冲掉已采数据。
// 从未终结（升级前的老数据）按满窗口重拉一次，顺带修复历史上漏掉的零点尾巴。
func catchUpWindow(finalizedThrough *string, now time.Time) int {
	if finalizedThrough == nil || *finalizedThrough == "" {
		return backfillDays
	}
	f, err := time.ParseInLocation("2006-01-02", *finalizedThrough, now.Location())
	if err != nil {
		return backfillDays
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := int(math.Round(today.Sub(f).Hours() / 24))
	if days < 2 { // 已终结到昨天（或更晚）
		return 0
	}
	if days > backfillDays {
		return backfillDays
	}
	return days
}

// SyncOneByID 同步指定供应商（手动触发用）。
func (s *CostSyncService) SyncOneByID(ctx context.Context, providerID int64, backfill bool) error {
	p, err := s.providerRepo.GetByID(ctx, providerID)
	if err != nil {
		return err
	}
	if p.BalanceType != "sub2api" {
		return fmt.Errorf("供应商 %s 的余额获取方式为 %s，无法同步上游成本", p.Name, p.BalanceType)
	}
	fingerprints, err := s.accountFingerprints(ctx)
	if err != nil {
		return err
	}
	return s.SyncOne(ctx, p, fingerprints, backfill)
}

// SyncOne 同步单个供应商：拉 key 列表 → 匹配账号 → 拉今日实扣 → 落库。
// backfill=true 时额外拉每个 key 的逐日历史。
func (s *CostSyncService) SyncOne(
	ctx context.Context,
	p *repository.Provider,
	fingerprints map[string]repository.AccountKeyFingerprint,
	backfill bool,
) error {
	// Freeze the accounting day before any network I/O. A slow fetch or retry
	// may finish after midnight, but its values still belong to this window.
	syncAt := s.now().In(s.cfg.Location)
	state := repository.CostSyncState{ProviderID: p.ID}
	prev, prevErr := s.SyncState(ctx, p.ID)

	keys, usage, fetchErr := s.fetchKeysAndUsage(ctx, p, syncAt)
	// 用量部分失败时仍保存已获取的 key 映射与成功结果，失败项不补零。
	if fetchErr != nil && len(keys) == 0 {
		msg := truncate(fetchErr.Error(), 500)
		state.LastError = &msg
		_ = s.costRepo.SaveSyncState(ctx, state)
		return fetchErr
	}
	storedFingerprints := s.storedKeyFingerprints(ctx, p.ID)
	overrides := s.groupRateOverrides(ctx, p)

	mappings := make([]repository.UpstreamKeyMapping, 0, len(keys))
	costs := make([]repository.UpstreamKeyCost, 0, len(keys))
	today := syncAt.Format("2006-01-02")

	var matched int64
	for _, k := range keys {
		m := repository.UpstreamKeyMapping{
			ProviderID:    p.ID,
			UpstreamKeyID: k.ID,
			KeyName:       k.Name,
			Status:        k.Status,
		}
		if k.Group != nil {
			m.GroupName = strings.TrimSpace(k.Group.Name)
		}
		if rate := resolveUpstreamKeyRate(k, overrides); rate != nil {
			m.RateMultiplier = rate
		}
		// 按 api_key 明文指纹匹配本站账号；明文不落库、不外传。
		// 揭 key 被限流时沿用上次指纹，避免空值把已匹配记录冲掉。
		var fp string
		if k.Key != "" {
			fp = keyidentity.Fingerprint(k.Key)
		} else {
			fp = storedFingerprints[k.ID]
		}
		m.KeyFingerprint = fp
		groupName := ""
		if k.Group != nil {
			groupName = k.Group.Name
		}
		if acc, ok := matchCostAccount(fp, k.Name, groupName, fingerprints); ok {
			m.AccountID = &acc.AccountID
			m.AccountName = acc.AccountName
			matched++
		}
		mappings = append(mappings, m)

		if u, ok := usage[k.ID]; ok {
			costs = append(costs, repository.UpstreamKeyCost{
				ProviderID:    p.ID,
				UpstreamKeyID: k.ID,
				KeyName:       k.Name,
				AccountID:     m.AccountID,
				UsageDate:     today,
				ActualCost:    u.TodayActualCost,
				Requests:      u.Requests,
			})
		}
	}

	if err := s.costRepo.UpsertMappings(ctx, mappings); err != nil {
		return fmt.Errorf("写入 key 映射失败: %w", err)
	}
	if err := s.costRepo.UpsertCosts(ctx, costs); err != nil {
		return fmt.Errorf("写入今日成本失败: %w", err)
	}
	if fetchErr != nil {
		msg := truncate(fetchErr.Error(), 500)
		state.LastError = &msg
	}

	now := s.now()
	if fetchErr == nil {
		state.LastSyncedAt = &now
	}
	state.KeysTotal = int64(len(keys))
	state.KeysMatched = matched
	// 今日结果先落库：补齐可能很长（受限站点 90 天要近一小时）并被超时打断，
	// 不能让它拖住、甚至吞掉本轮今日同步的状态。
	if saveErr := s.costRepo.SaveSyncState(ctx, state); saveErr != nil {
		return saveErr
	}

	yesterday := syncAt.AddDate(0, 0, -1).Format("2006-01-02")
	switch {
	case fetchErr != nil:
		// key 列表不全时不回补，下轮重试
	case backfill:
		if err := s.backfillHistory(ctx, p, keys, mappings, backfillDays, syncAt); err != nil {
			// 回补失败不影响今日成本：记录告警，下轮重试
			log.Printf("[cost-sync] 供应商 %s 历史回补失败（今日成本已写入）: %v", p.Name, err)
		} else {
			state.BackfilledAt = &now
			state.FinalizedThrough = &yesterday
			log.Printf("[cost-sync] 供应商 %s 历史回补完成（%d 天 × %d keys）", p.Name, backfillDays, len(keys))
		}
	case prevErr == nil && (prev.FinalizedThrough != nil || prev.BackfilledAt != nil):
		// 状态读失败时宁可这轮不补，也不按「从未终结」去满窗口重拉；
		// 从未回补过的站由首次回补负责，这里不抢。
		if days := catchUpWindow(prev.FinalizedThrough, syncAt); days > 0 {
			if err := s.backfillHistory(ctx, p, keys, mappings, days, syncAt); err != nil {
				log.Printf("[cost-sync] 供应商 %s 补齐近 %d 天成本失败，下轮重试: %v", p.Name, days, err)
			} else {
				state.FinalizedThrough = &yesterday
				log.Printf("[cost-sync] 供应商 %s 已补齐近 %d 天成本（终结到 %s）", p.Name, days, yesterday)
			}
		}
	}
	if state.BackfilledAt == nil && state.FinalizedThrough == nil {
		// 补齐无进展（未触发或被打断）：今日状态已保存，逐日断点已由回补自行推进
		return fetchErr
	}
	if saveErr := s.costRepo.SaveSyncState(ctx, state); saveErr != nil {
		return saveErr
	}
	return fetchErr
}

// backfillHistory 逐 key 拉取最近 days 天（含今天）的逐日用量并落库。
// 首次同步传 backfillDays；跨零点/停机后的补齐传实际缺口天数。
func (s *CostSyncService) backfillHistory(
	ctx context.Context,
	p *repository.Provider,
	keys []ProviderAPIKey,
	mappings []repository.UpstreamKeyMapping,
	days int,
	asOf time.Time,
) error {
	if p.Platform == "new-api" {
		return s.backfillNewAPIHistory(ctx, p, keys, mappings, days, asOf)
	}
	accByKey := make(map[int64]*int64, len(mappings))
	for _, m := range mappings {
		accByKey[m.UpstreamKeyID] = m.AccountID
	}

	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return err
	}

	var firstErr error
	for _, k := range keys {
		items, err := s.client.GetAPIKeyDailyUsage(ctx, p.BaseURL, sess.AccessToken, k.ID, days)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		costs := make([]repository.UpstreamKeyCost, 0, len(items))
		for _, it := range items {
			costs = append(costs, repository.UpstreamKeyCost{
				ProviderID:    p.ID,
				UpstreamKeyID: k.ID,
				KeyName:       k.Name,
				AccountID:     accByKey[k.ID],
				UsageDate:     it.Date,
				ActualCost:    it.ActualCost,
				OfficialCost:  it.Cost,
				Requests:      it.Requests,
			})
		}
		if err := s.costRepo.UpsertCosts(ctx, costs); err != nil {
			return err
		}
	}
	return firstErr
}

// backfillNewAPIHistory 按本地日界逐日查询最近 days 天（含今天）的 token 用量。
func (s *CostSyncService) backfillNewAPIHistory(
	ctx context.Context,
	p *repository.Provider,
	keys []ProviderAPIKey,
	mappings []repository.UpstreamKeyMapping,
	days int,
	asOf time.Time,
) error {
	s.configureNewAPILimit(p)
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return err
	}
	quotaPerUnit := s.newAPIQuotaPerUnit(ctx, p)
	tokens := make([]NewAPIToken, 0, len(keys))
	accByKey := make(map[int64]*int64, len(mappings))
	for _, m := range mappings {
		accByKey[m.UpstreamKeyID] = m.AccountID
	}
	for _, key := range keys {
		group := ""
		if key.Group != nil {
			group = key.Group.Name
		}
		tokens = append(tokens, NewAPIToken{ID: key.ID, Name: key.Name, Group: group})
	}

	now := asOf.In(s.cfg.Location)
	for offset := days - 1; offset >= 0; offset-- {
		day := now.AddDate(0, 0, -offset)
		start, end := s.cfg.DayRange(day)
		usage, usageErr := s.newapiClient.GetTokensUsage(ctx, p.BaseURL, sess.NewAPI, tokens, start, end, quotaPerUnit)
		if IsUnauthorized(usageErr) {
			sess, err = s.tokens.refresh(ctx, p)
			if err != nil {
				return err
			}
			usage, usageErr = s.newapiClient.GetTokensUsage(ctx, p.BaseURL, sess.NewAPI, tokens, start, end, quotaPerUnit)
		}
		if usageErr != nil {
			return usageErr
		}
		date := day.Format("2006-01-02")
		costs := make([]repository.UpstreamKeyCost, 0, len(keys))
		for _, key := range keys {
			u := usage[key.ID]
			costs = append(costs, repository.UpstreamKeyCost{
				ProviderID:    p.ID,
				UpstreamKeyID: key.ID,
				KeyName:       key.Name,
				AccountID:     accByKey[key.ID],
				UsageDate:     date,
				ActualCost:    u.TodayActualCost,
				Requests:      u.Requests,
			})
		}
		if err := s.costRepo.UpsertCosts(ctx, costs); err != nil {
			return err
		}
		// 已过去的日期补完即记断点；今天（offset 0）尚未结束，不能终结
		if offset > 0 {
			if err := s.costRepo.AdvanceFinalized(ctx, p.ID, date); err != nil {
				return err
			}
		}
	}
	return nil
}

// fetchKeys 只拉上游 key 列表（分组归集用，不打用量接口）。
func (s *CostSyncService) fetchKeys(ctx context.Context, p *repository.Provider) ([]ProviderAPIKey, error) {
	if p.Platform == "new-api" {
		keys, _, err := s.fetchNewAPIKeysAndUsage(ctx, p, s.now())
		return keys, err
	}
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return nil, err
	}
	keys, err := s.client.GetAPIKeys(ctx, p.BaseURL, sess.AccessToken)
	if err != nil {
		if !IsUnauthorized(err) {
			return nil, err
		}
		if sess, err = s.tokens.refresh(ctx, p); err != nil {
			return nil, err
		}
		if keys, err = s.client.GetAPIKeys(ctx, p.BaseURL, sess.AccessToken); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// fetchKeysAndUsage 拉取 key 列表与今日用量，含一次 401 重登。
func (s *CostSyncService) fetchKeysAndUsage(ctx context.Context, p *repository.Provider, asOf time.Time) ([]ProviderAPIKey, map[int64]APIKeyUsage, error) {
	if p.Platform == "new-api" {
		return s.fetchNewAPIKeysAndUsage(ctx, p, asOf)
	}
	keys, err := s.fetchKeys(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	if len(keys) == 0 {
		return keys, map[int64]APIKeyUsage{}, nil
	}
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return nil, nil, err
	}

	ids := make([]int64, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.ID)
	}
	usage, err := s.client.GetAPIKeysUsage(ctx, p.BaseURL, sess.AccessToken, ids)
	if err != nil {
		return nil, nil, err
	}
	// This endpoint returns an undated "today" value and may batch requests.
	// Across midnight its rows can even span two days. Keep mappings but discard
	// ambiguous costs; the next sync and dated history catch-up recover them.
	if s.now().In(s.cfg.Location).Format("2006-01-02") != asOf.In(s.cfg.Location).Format("2006-01-02") {
		return keys, nil, errors.New("上游今日用量查询跨过零点，日期不明确，本轮不写成本，等待下轮同步")
	}
	return keys, usage, nil
}

func (s *CostSyncService) fetchNewAPIKeysAndUsage(ctx context.Context, p *repository.Provider, asOf time.Time) ([]ProviderAPIKey, map[int64]APIKeyUsage, error) {
	s.configureNewAPILimit(p)
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	quotaPerUnit := s.newAPIQuotaPerUnit(ctx, p)
	start, end := s.cfg.DayRange(asOf)
	stored := s.storedKeyFingerprints(ctx, p.ID)

	fetch := func(auth NewAPIAuth) ([]ProviderAPIKey, map[int64]APIKeyUsage, error) {
		tokens, err := s.newapiClient.ListTokens(ctx, p.BaseURL, auth)
		if err != nil {
			return nil, nil, err
		}
		keys := make([]ProviderAPIKey, 0, len(tokens))
		skipReveal := false
		for i := range tokens {
			key := unmaskedTokenKey(tokens[i].Key)
			needReveal := key == "" && stored[tokens[i].ID] == ""
			if needReveal && !skipReveal {
				revealed, rerr := s.newapiClient.GetTokenKey(ctx, p.BaseURL, auth, tokens[i].ID)
				if rerr != nil {
					if IsUnauthorized(rerr) {
						return nil, nil, rerr
					}
					if errors.Is(rerr, ErrRateLimited) {
						skipReveal = true
						log.Printf("[cost-sync] 供应商 %s token key 被限流，本轮停止揭 key，继续同步用量", p.Name)
					}
				} else {
					key = revealed
				}
			}
			keys = append(keys, newAPIProviderKey(tokens[i], key))
		}
		usage, err := s.newapiClient.GetTokensUsage(ctx, p.BaseURL, auth, tokens, start, end, quotaPerUnit)
		return keys, usage, err
	}

	keys, usage, err := fetch(sess.NewAPI)
	if IsUnauthorized(err) {
		sess, err = s.tokens.refresh(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		return fetch(sess.NewAPI)
	}
	return keys, usage, err
}

// configureNewAPILimit applies the provider override before every cost-sync
// path. Provider fields are authoritative when set; deployment config remains
// a fallback for existing installations that have not populated the fields.
func (s *CostSyncService) configureNewAPILimit(p *repository.Provider) {
	if p == nil || s.newapiClient == nil {
		return
	}
	maxConcurrency, intervalMS := p.CostMaxConcurrency, p.CostIntervalMS
	if s.cfg != nil && (maxConcurrency <= 0 || intervalMS <= 0) {
		limit, ok := s.cfg.Cost.ProviderLimits[p.Name]
		if !ok {
			limit, ok = s.cfg.Cost.ProviderLimits[p.BaseURL]
		}
		if ok {
			if maxConcurrency <= 0 {
				maxConcurrency = limit.MaxConcurrency
			}
			if intervalMS <= 0 {
				intervalMS = limit.IntervalMS
			}
		}
	}
	s.newapiClient.SetTokenUsageLimit(p.BaseURL, maxConcurrency, intervalMS)
}

func (s *CostSyncService) storedKeyFingerprints(ctx context.Context, providerID int64) map[int64]string {
	if s.costRepo == nil {
		return map[int64]string{}
	}
	m, err := s.costRepo.KeyFingerprints(ctx, providerID)
	if err != nil || m == nil {
		return map[int64]string{}
	}
	return m
}

func newAPIProviderKey(token NewAPIToken, key string) ProviderAPIKey {
	out := ProviderAPIKey{
		ID:     token.ID,
		Name:   token.Name,
		Key:    key,
		Status: string(token.Status),
	}
	if g := strings.TrimSpace(token.Group); g != "" {
		out.Group = &struct {
			Name           string  `json:"name"`
			RateMultiplier float64 `json:"rate_multiplier"`
		}{Name: g}
	}
	return out
}

func (s *CostSyncService) newAPIQuotaPerUnit(ctx context.Context, p *repository.Provider) float64 {
	// new-api 的 quota_per_unit 可在站点配置中变化；每次成本同步都刷新，失败时客户端
	// 自带 500000 fallback。不能把数据库里的历史/默认值当成当前站点值。
	quotaPerUnit := s.newapiClient.GetQuotaPerUnit(ctx, p.BaseURL)
	p.QuotaPerUnit = quotaPerUnit
	if s.providerRepo != nil {
		_ = s.providerRepo.UpdateSession(ctx, p.ID, p.SessionCookie, p.UpstreamUserID, quotaPerUnit)
	}
	return quotaPerUnit
}

// NeedsBackfillFor 判断单个供应商是否还没做过历史回补（查询失败降级为 false，只同步今日）。
func (s *CostSyncService) NeedsBackfillFor(ctx context.Context, providerID int64) bool {
	m, err := s.costRepo.NeedsBackfill(ctx, []int64{providerID})
	if err != nil {
		return false
	}
	return m[providerID]
}

// groupRateOverrides 拉该站当前用户的有效分组倍率。失败返回空表，不阻断成本同步。
func (s *CostSyncService) groupRateOverrides(ctx context.Context, p *repository.Provider) map[string]float64 {
	out := map[string]float64{}
	sess, err := s.tokens.ensure(ctx, p)
	if err != nil {
		return out
	}
	if p.Platform == "new-api" {
		rates, err := s.newapiClient.GetGroupRates(ctx, p.BaseURL, sess.NewAPI)
		if err != nil {
			return out
		}
		for _, r := range rates {
			if r.Ratio > 0 {
				out[r.Name] = r.Ratio
			}
		}
		return out
	}
	rates, err := s.client.GetGroupRates(ctx, p.BaseURL, sess.AccessToken)
	if err != nil {
		return out
	}
	for _, r := range rates {
		if r.Rate > 0 {
			out[r.Name] = r.Rate
		}
	}
	return out
}

// resolveUpstreamKeyRate 取该上游 key 的有效计费倍率。
// 优先 key 顶层字段，其次专属/有效分组倍率，再退回 key.group 默认倍率。
func resolveUpstreamKeyRate(key ProviderAPIKey, groupOverrides map[string]float64) *float64 {
	if key.RateMultiplier > 0 {
		rate := key.RateMultiplier
		return &rate
	}
	groupName := ""
	var groupRate float64
	if key.Group != nil {
		groupName = strings.TrimSpace(key.Group.Name)
		groupRate = key.Group.RateMultiplier
	}
	if groupName != "" {
		if override := groupOverrides[groupName]; override > 0 {
			return &override
		}
	}
	if groupRate > 0 {
		return &groupRate
	}
	return nil
}

// KeyCosts 返回某供应商在闭区间内的 per-key 成本明细（供应商详情页用）。
// 只读本地库，不打上游。
func (s *CostSyncService) KeyCosts(ctx context.Context, providerID int64, startDate, endDate string) ([]repository.KeyCostRow, error) {
	return s.costRepo.KeyCosts(ctx, providerID, startDate, endDate)
}

// GroupSettlements 返回某供应商已配置的分组结算倍率列表。
func (s *CostSyncService) GroupSettlements(ctx context.Context, providerID int64) ([]repository.GroupSettlement, error) {
	return s.costRepo.ProviderGroupSettlements(ctx, providerID)
}

// SetGroupSettlementRate 设置某供应商某上游分组的结算倍率（1 表示回归默认）。
func (s *CostSyncService) SetGroupSettlementRate(ctx context.Context, providerID int64, groupName string, rate float64) error {
	return s.costRepo.SetGroupSettlementRate(ctx, providerID, groupName, rate)
}

// SyncStates 返回全部供应商的成本同步状态（供应商列表挂 cost_last_error 用）。
func (s *CostSyncService) SyncStates(ctx context.Context) (map[int64]repository.CostSyncState, error) {
	if s == nil || s.costRepo == nil {
		return map[int64]repository.CostSyncState{}, nil
	}
	return s.costRepo.SyncStates(ctx)
}

// SyncState 返回某供应商的成本同步状态；无记录时返回零值（LastSyncedAt 为 nil）。
func (s *CostSyncService) SyncState(ctx context.Context, providerID int64) (repository.CostSyncState, error) {
	states, err := s.costRepo.SyncStates(ctx)
	if err != nil {
		return repository.CostSyncState{}, err
	}
	st, ok := states[providerID]
	if !ok {
		return repository.CostSyncState{ProviderID: providerID}, nil
	}
	return st, nil
}

// accountFingerprints 返回 sha256(api_key) → 账号 的映射。
func (s *CostSyncService) accountFingerprints(ctx context.Context) (map[string]repository.AccountKeyFingerprint, error) {
	if s.pg == nil || s.pg.Pool() == nil {
		return map[string]repository.AccountKeyFingerprint{}, nil
	}
	list, err := s.pg.ListAccountKeyFingerprints(ctx)
	if err != nil {
		return nil, err
	}
	return uniqueAccountFingerprints(list), nil
}

// uniqueAccountFingerprints 对重复 key 使用 AccountID=0 的歧义哨兵，禁止静默后写覆盖前写。
func uniqueAccountFingerprints(list []repository.AccountKeyFingerprint) map[string]repository.AccountKeyFingerprint {
	out := make(map[string]repository.AccountKeyFingerprint, len(list))
	for _, f := range list {
		if f.Fingerprint == "" {
			continue
		}
		if _, exists := out[f.Fingerprint]; exists {
			out[f.Fingerprint] = repository.AccountKeyFingerprint{Fingerprint: f.Fingerprint}
			continue
		}
		out[f.Fingerprint] = f
	}
	return out
}

// matchCostAccount 优先按指纹匹配。指纹重复时明确拒绝 fallback；仅在指纹不存在时，
// 才按去掉「【供应商】」前缀后的账号名与 token 名/group 做唯一匹配。
func matchCostAccount(
	fingerprint, tokenName, group string,
	accounts map[string]repository.AccountKeyFingerprint,
) (repository.AccountKeyFingerprint, bool) {
	if fingerprint != "" {
		if account, exists := accounts[fingerprint]; exists {
			return account, account.AccountID > 0
		}
	}
	aliases := []string{strings.TrimSpace(tokenName), strings.TrimSpace(group)}
	candidates := make(map[int64]repository.AccountKeyFingerprint)
	for _, account := range accounts {
		if account.AccountID <= 0 {
			continue
		}
		accountAlias := costAccountAlias(account.AccountName)
		for _, alias := range aliases {
			if alias != "" && strings.EqualFold(accountAlias, alias) {
				candidates[account.AccountID] = account
				break
			}
		}
	}
	if len(candidates) != 1 {
		return repository.AccountKeyFingerprint{}, false
	}
	for _, account := range candidates {
		return account, true
	}
	return repository.AccountKeyFingerprint{}, false
}

// KeyGroupHit 上游分组下用 key 指纹（与成本明细同一套规则）匹配到的本站账号。
type KeyGroupHit struct {
	AccountID   int64
	AccountName string
}

// groupAccountsByKeys 按上游 key 所属分组归集本站账号。
// 匹配规则与成本明细完全一致：优先 sha256(api_key)，失败才回退唯一别名。
func groupAccountsByKeys(keys []ProviderAPIKey, fingerprints map[string]repository.AccountKeyFingerprint) map[string][]KeyGroupHit {
	out := map[string][]KeyGroupHit{}
	seen := map[string]map[int64]struct{}{}
	for _, k := range keys {
		group := ""
		if k.Group != nil {
			group = strings.TrimSpace(k.Group.Name)
		}
		if group == "" {
			continue
		}
		fp := ""
		if k.Key != "" {
			fp = keyidentity.Fingerprint(k.Key)
		}
		acc, ok := matchCostAccount(fp, k.Name, group, fingerprints)
		if !ok {
			continue
		}
		if seen[group] == nil {
			seen[group] = map[int64]struct{}{}
		}
		if _, dup := seen[group][acc.AccountID]; dup {
			continue
		}
		seen[group][acc.AccountID] = struct{}{}
		out[group] = append(out[group], KeyGroupHit{AccountID: acc.AccountID, AccountName: acc.AccountName})
	}
	return out
}

// GroupLinkedAccount 分组弹窗里展示的本站账号（不含密钥）。
type GroupLinkedAccount struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Platform       string   `json:"platform"`
	Status         string   `json:"status"`
	RateMultiplier float64  `json:"rate_multiplier"`
	Groups         []string `json:"groups"`
}

// GroupAccountBucket 一个上游分组下匹配到的本站账号。
type GroupAccountBucket struct {
	Group    string               `json:"group"`
	Accounts []GroupLinkedAccount `json:"accounts"`
}

// GroupAccountsResult 按上游 key 归组的本站账号。
type GroupAccountsResult struct {
	Items  []GroupAccountBucket `json:"items"`
	Source string               `json:"source"` // live_keys | stored_map
	Error  string               `json:"error,omitempty"`
}

// AccountsByUpstreamGroup 按成本明细同一套 key 匹配，给出每个上游分组对应哪些本站账号。
// 优先打上游拉 key 列表；凭据不齐或拉取失败时，回退到上次成本同步写入的映射。
func (s *CostSyncService) AccountsByUpstreamGroup(ctx context.Context, providerID int64) (GroupAccountsResult, error) {
	p, err := s.providerRepo.GetByID(ctx, providerID)
	if err != nil {
		return GroupAccountsResult{}, err
	}

	var hits map[string][]KeyGroupHit
	source := "stored_map"
	fetchErr := ""

	if p.CredentialsReady() {
		if keys, kErr := s.fetchKeys(ctx, p); kErr != nil {
			fetchErr = kErr.Error()
		} else {
			fps, fErr := s.accountFingerprints(ctx)
			if fErr != nil {
				return GroupAccountsResult{}, fErr
			}
			hits = groupAccountsByKeys(keys, fps)
			source = "live_keys"
		}
	} else {
		fetchErr = "站点凭据未配置，无法拉取上游 key"
	}

	if source != "live_keys" {
		stored, sErr := s.costRepo.MappedAccountsByGroup(ctx, providerID)
		if sErr != nil {
			return GroupAccountsResult{}, sErr
		}
		hits = map[string][]KeyGroupHit{}
		for g, list := range stored {
			for _, h := range list {
				hits[g] = append(hits[g], KeyGroupHit{AccountID: h.AccountID, AccountName: h.AccountName})
			}
		}
		source = "stored_map"
	}

	hydrated, err := s.hydrateGroupHits(ctx, hits)
	if err != nil {
		return GroupAccountsResult{}, err
	}
	return GroupAccountsResult{Items: hydrated, Source: source, Error: fetchErr}, nil
}

func (s *CostSyncService) hydrateGroupHits(ctx context.Context, hits map[string][]KeyGroupHit) ([]GroupAccountBucket, error) {
	names := make([]string, 0, len(hits))
	for g := range hits {
		names = append(names, g)
	}
	sort.Strings(names)

	byID := map[int64]repository.PGAccount{}
	groupMap := map[int64][]string{}
	if s.pg != nil && s.pg.Available() {
		if accs, err := s.pg.ListActiveAccounts(ctx); err == nil {
			for _, a := range accs {
				byID[a.ID] = a
			}
		}
		if gm, err := s.pg.AccountGroups(ctx); err == nil {
			groupMap = gm
		}
	}

	out := make([]GroupAccountBucket, 0, len(names))
	for _, g := range names {
		accs := make([]GroupLinkedAccount, 0, len(hits[g]))
		for _, h := range hits[g] {
			row := GroupLinkedAccount{ID: h.AccountID, Name: h.AccountName, Groups: []string{}}
			if a, ok := byID[h.AccountID]; ok {
				row.Name = a.Name
				row.Platform = a.Platform
				row.Status = a.Status
				row.RateMultiplier = a.RateMultiplier
				row.Groups = groupMap[a.ID]
				if row.Groups == nil {
					row.Groups = []string{}
				}
			}
			accs = append(accs, row)
		}
		out = append(out, GroupAccountBucket{Group: g, Accounts: accs})
	}
	return out, nil
}

// costAccountAlias 去掉账号名的【】前缀，得到与上游 key 名比对用的别名。
//
// 【与供应商归属无关，勿随前缀归属一起删】这里做的是「上游 key 名 ↔ 本站账号名」
// 的模糊配对，是指纹匹配失败时的成本匹配 fallback。供应商归属已改由
// provider_accounts 表决定（013 迁移），但成本匹配仍需要这个别名 ——
// 删掉会让上游 key 匹配率下降，成本显示为缺失。
func costAccountAlias(name string) string {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "【") {
		if end := strings.Index(name, "】"); end >= 0 {
			return strings.TrimSpace(name[end+len("】"):])
		}
	}
	return name
}

// Cleanup 清理超过保留期的成本记录。retention_days <= 0（默认）= 永久保留。
//
// upstream_key_costs 是本站唯一一份权威成本账，而上游日志随时会被清、回补不回来，
// 删掉就再也找不回；粒度是 key × 天，几年也只有几万行，没有删的必要。
func (s *CostSyncService) Cleanup(ctx context.Context) {
	days := s.cfg.Cost.RetentionDays
	if days <= 0 {
		return
	}
	before := time.Now().In(s.cfg.Location).AddDate(0, 0, -days).Format("2006-01-02")
	if n, err := s.costRepo.DeleteOlderThan(ctx, before); err != nil {
		log.Printf("[cost-sync] 清理历史成本失败: %v", err)
	} else if n > 0 {
		log.Printf("[cost-sync] 清理历史成本 %d 行（早于 %s）", n, before)
	}
}
