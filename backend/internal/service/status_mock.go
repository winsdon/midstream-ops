package service

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"sub2api-account-monitor/internal/repository"
)

// 渠道状态图的 mock 数据源（设置页「模拟数据」开关打开时使用）。
//
// 【只替换时间线，不替换看板】本文件产出的是 GroupStatusTimelinePoint —— 与
// 远端库 GroupStatusTimeline 同构的原始点，照常喂给 buildStatusBoard。分组、
// 倍率、勾选范围、排序、状态判定、色板、底部文案全部沿用真实链路，mock 与真实
// 的差别只有「点从哪来」这一处，不存在第二套需要同步维护的组装逻辑。

const (
	// mockDelayedShare 色块落在「延迟」的概率，其余为「正常」。
	//
	// 右上角状态由最近一块的首字 P50 决定（见 currentStatus），所以卡片层面
	// 「延迟」的占比也自然是这个数，不需要再单独控制。
	mockDelayedShare = 0.10

	// 正常块的首字 P50 区间（毫秒）：远低于 statusSlowTTFTMs，健康分恒为 100。
	mockNormalTTFTMinMs = 1_200.0
	mockNormalTTFTMaxMs = 6_000.0

	// 延迟块的首字 P50 区间（毫秒）：落在 ttftPenalty 的线性段（10–30s）内，
	// 扣 12–30 分。下限取 18s 而不是刚过线的 10s：10.5s 只扣不到 1 分，色块仍是
	// 最深的绿，右上角却写着「延迟」，卡片自相矛盾。
	mockDelayedTTFTMinMs = 18_000.0
	mockDelayedTTFTMaxMs = 30_000.0

	// mockDelayedMinScore 延迟块的最低健康分（100 − 线性段最大扣分 30）。
	// 高于 statusInterruptScore，所以 mock 看板永远不会被判为「出现过中断」。
	mockDelayedMinScore = 70

	// mockMaxErrorRate 单块错误率上限。低于 errorPenalty 的起扣线（1%），
	// 既不扣分也不会触发「异常」，只让成功率读数不是一排整齐的 100.0%。
	mockMaxErrorRate = 0.008

	// 每个分组的请求量基线（次/分钟）与缓存命中率区间。按分组固定，
	// 图上的排序（按请求量降序）才不会每次推送都乱跳。
	mockRequestsPerMinuteMin = 8.0
	mockRequestsPerMinuteMax = 120.0
	mockCacheRateMin         = 0.55
	mockCacheRateMax         = 0.88

	// mockTokensPerRequest 每次请求折算的 token 数，只用于让缓存率有分母。
	mockTokensPerRequest = 12_000

	// mockProfileStream 分组画像随机流的第二个种子（与时间槽的种子区分开）。
	mockProfileStream = 0x6d6f636b70726f66
)

// mockGroupProfile 一个分组在 mock 下的固定画像。
type mockGroupProfile struct {
	requestsPerMinute float64
	cacheRate         float64
}

// mockStatusTimeline 为每个分组的每个色块生成一个时间线点（纯函数）。
//
// 输出按「分组（入参顺序）→ 色块（由早到晚）」排列，桶起点为 since + j*block，
// 与 buildStatusBoard 的分桶逐秒对齐。
//
// 【为什么是确定性的】种子取「分组 id + 色块所在的绝对时间槽」，而不是每次调用
// 现掷骰子：
//   - 同一时刻反复出图结果一致 —— 否则「预览」和紧接着的「立即推送」是两张图；
//   - 时间往后推，历史色块整体左移而不是重新洗牌 —— 群里连续两张图对得上。
func mockStatusTimeline(groups []repository.PGGroup, since time.Time, window time.Duration) []repository.GroupStatusTimelinePoint {
	if window <= 0 {
		window = statusWindowDefaultMinutes * time.Minute
	}
	block := window / statusBlockCount
	if block <= 0 {
		block = window
	}
	// 时间槽按整秒划分；不足 1 秒的块（只可能来自测试里的极端窗口）折成 1 秒，避免除零。
	blockSeconds := max(int64(block/time.Second), 1)

	points := make([]repository.GroupStatusTimelinePoint, 0, len(groups)*statusBlockCount)
	for _, g := range groups {
		profile := mockProfileOf(g.ID)
		for j := 0; j < statusBlockCount; j++ {
			bucket := since.Add(time.Duration(j) * block)
			slot := bucket.Unix() / blockSeconds
			points = append(points, mockBlockPoint(g.ID, profile, bucket, slot, block))
		}
	}
	return points
}

// mockProfileOf 由分组 id 推出固定画像。
func mockProfileOf(groupID int64) mockGroupProfile {
	rng := rand.New(rand.NewPCG(mix64(uint64(groupID)), mockProfileStream))
	return mockGroupProfile{
		requestsPerMinute: uniform(rng, mockRequestsPerMinuteMin, mockRequestsPerMinuteMax),
		cacheRate:         uniform(rng, mockCacheRateMin, mockCacheRateMax),
	}
}

// mockBlockPoint 生成单个（分组, 时间槽）的点。
func mockBlockPoint(groupID int64, profile mockGroupProfile, bucket time.Time, slot int64, block time.Duration) repository.GroupStatusTimelinePoint {
	rng := rand.New(rand.NewPCG(mix64(uint64(groupID)), mix64(uint64(slot))))

	// 请求量在基线上下浮动 20%；下限夹到样本门槛，保证任何窗口下都不会画出灰块。
	requests := profile.requestsPerMinute * block.Minutes() * uniform(rng, 0.8, 1.2)
	ok := max(int64(math.Round(requests)), statusMinSamples)
	errCount := int64(float64(ok) * uniform(rng, 0, mockMaxErrorRate))

	ttft := uniform(rng, mockNormalTTFTMinMs, mockNormalTTFTMaxMs)
	if rng.Float64() < mockDelayedShare {
		ttft = uniform(rng, mockDelayedTTFTMinMs, mockDelayedTTFTMaxMs)
	}

	tokens := ok * mockTokensPerRequest
	cacheRead := int64(float64(tokens) * profile.cacheRate)
	cacheCreation := (tokens - cacheRead) * 6 / 10
	return repository.GroupStatusTimelinePoint{
		GroupID:             groupID,
		Bucket:              bucket,
		Ok:                  ok,
		Err:                 errCount,
		FirstTokP50:         &ttft,
		InputTokens:         tokens - cacheRead - cacheCreation,
		CacheReadTokens:     cacheRead,
		CacheCreationTokens: cacheCreation,
	}
}

// uniform 返回 [lo, hi) 上的均匀随机数。
func uniform(rng *rand.Rand, lo, hi float64) float64 {
	return lo + rng.Float64()*(hi-lo)
}

// mix64 splitmix64 的终混函数：把相邻的整数（连续的分组 id、连续的时间槽）
// 打散成互不相关的种子，否则相邻分组的色块序列会肉眼可见地相似。
func mix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// statusPushMockCaption mock 模式下图片下方的说明。
//
// 与 statusPushCaption 的区别是去掉了「真实流量」和 SLA 排除口径两段：
// 那两句是在描述真实数据怎么算，mock 数据不是这么来的，不能照抄。
func statusPushMockCaption(title string, cardCount int, window time.Duration) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = defaultStatusPushTitle
	}
	return fmt.Sprintf("%s｜%d 个渠道｜近 %d 分钟｜色块=每 %s 健康分",
		title, cardCount, int(window.Minutes()), blockDurationText(window))
}
