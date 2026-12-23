package service

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

// mockGroups 造 n 个公开分组（id 从 1 起）。
func mockGroups(n int) []repository.PGGroup {
	out := make([]repository.PGGroup, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, group(int64(i), fmt.Sprintf("分组-%d", i)))
	}
	return out
}

// mock 时间线喂给真实的 buildStatusBoard 后，每张卡都必须是「满 8 块有数据、
// 状态只有正常 / 延迟」—— 没有灰块、没有异常、没有无流量。
func TestMockStatusTimelineOnlyNormalOrDelayed(t *testing.T) {
	groups := mockGroups(50)
	now, window := boardNow(), boardWindow()
	points := mockStatusTimeline(groups, now.Add(-window), window)

	if want := len(groups) * statusBlockCount; len(points) != want {
		t.Fatalf("points = %d, want %d（每个分组每块一个点）", len(points), want)
	}

	board := buildStatusBoard(groups, points, nil, now, window)
	if len(board.Cards) != len(groups) {
		t.Fatalf("cards = %d, want %d", len(board.Cards), len(groups))
	}
	for _, c := range board.Cards {
		if c.StatusLevel != "ok" && c.StatusLevel != "warn" {
			t.Errorf("%s 状态 = %s(%s), mock 只允许 正常 / 延迟", c.Name, c.Status, c.StatusLevel)
		}
		if len(c.Blocks) != statusBlockCount {
			t.Fatalf("%s blocks = %d, want %d", c.Name, len(c.Blocks), statusBlockCount)
		}
		for j, b := range c.Blocks {
			if !b.HasData {
				t.Errorf("%s 第 %d 块是灰块，mock 不该出现无数据", c.Name, j)
			}
			if b.Score < mockDelayedMinScore {
				t.Errorf("%s 第 %d 块分数 = %d, 延迟块最低也应 >= %d", c.Name, j, b.Score, mockDelayedMinScore)
			}
		}
		if c.SuccessText == "-" || c.CacheText == "-" {
			t.Errorf("%s 成功率/缓存率不该为空: %q / %q", c.Name, c.SuccessText, c.CacheText)
		}
	}
	// 只有正常 / 延迟时，看板必然被判为健康（首字慢不算中断）。
	if !boardHealthy(board.Cards) {
		t.Error("mock 看板应判为健康")
	}
}

// 正常约 90%、延迟约 10%：色块与右上角状态两个口径都要落在这个比例附近。
// 种子是确定性的，所以这里的统计值不会随运行抖动。
func TestMockStatusTimelineDelayShareIsAboutTenPercent(t *testing.T) {
	groups := mockGroups(2000)
	now, window := boardNow(), boardWindow()
	points := mockStatusTimeline(groups, now.Add(-window), window)

	delayedBlocks := 0
	for _, p := range points {
		if p.FirstTokP50 == nil {
			t.Fatal("mock 点必须带首字 P50，否则状态判定会落回上一块")
		}
		if *p.FirstTokP50 > statusSlowTTFTMs {
			delayedBlocks++
		}
	}
	if share := float64(delayedBlocks) / float64(len(points)); share < 0.08 || share > 0.12 {
		t.Errorf("延迟色块占比 = %.3f, want 约 0.10", share)
	}

	delayedCards := 0
	board := buildStatusBoard(groups, points, nil, now, window)
	for _, c := range board.Cards {
		if c.StatusLevel == "warn" {
			delayedCards++
		}
	}
	if share := float64(delayedCards) / float64(len(board.Cards)); share < 0.07 || share > 0.13 {
		t.Errorf("延迟卡片占比 = %.3f, want 约 0.10", share)
	}
}

// 同一时刻反复生成必须一致：否则「预览」和紧接着的「立即推送」是两张不同的图。
func TestMockStatusTimelineIsDeterministic(t *testing.T) {
	groups := mockGroups(20)
	now, window := boardNow(), boardWindow()
	a := mockStatusTimeline(groups, now.Add(-window), window)
	b := mockStatusTimeline(groups, now.Add(-window), window)
	if !reflect.DeepEqual(a, b) {
		t.Error("相同输入两次生成的结果不一致")
	}
}

// 时间往后推一块，图上的历史必须整体左移一格，而不是重新洗牌：
// 群里上一张图里发黄的那一格，下一张图里应该还在（只是靠左了一格）。
func TestMockStatusTimelineShiftsWithTime(t *testing.T) {
	groups := mockGroups(5)
	now, window := boardNow(), boardWindow()
	block := window / statusBlockCount
	earlier := mockStatusTimeline(groups, now.Add(-window), window)
	later := mockStatusTimeline(groups, now.Add(-window).Add(block), window)

	for g := range groups {
		for j := 0; j < statusBlockCount-1; j++ {
			e := earlier[g*statusBlockCount+j+1]
			l := later[g*statusBlockCount+j]
			if e.GroupID != l.GroupID || e.Ok != l.Ok || e.Err != l.Err || *e.FirstTokP50 != *l.FirstTokP50 {
				t.Fatalf("分组 %d：前一张第 %d 块与后一张第 %d 块不一致", e.GroupID, j+1, j)
			}
		}
	}
}

// 桶起点必须与 buildStatusBoard 的分桶逐秒对齐（since + j*block），
// 否则整张图的色块会错位或被当成窗口外的点丢掉。
func TestMockStatusTimelineBucketsAlignWithBoard(t *testing.T) {
	now, window := boardNow(), boardWindow()
	points := mockStatusTimeline(mockGroups(1), now.Add(-window), window)
	for j, p := range points {
		if want := bucketAt(now, window, j); !p.Bucket.Equal(want) {
			t.Errorf("第 %d 块 bucket = %s, want %s", j, p.Bucket, want)
		}
	}
}

// 打开 mock 后取时间线不碰远端库：这里的 PG 是零值（一查就失败），
// 能拿到点本身就证明走的是 mock 分支。
func TestStatusPushServiceTimelineUsesMockWhenEnabled(t *testing.T) {
	st := defaultStatusPush()
	st.MockData = true
	// 默认配置的白名单是空的（一个分组都不推），这里显式勾上三个。
	st.IncludedGroupIDs = []int64{1, 2, 3}
	svc := statusPushTestService(t, st)

	groups := mockGroups(3)
	now, window := boardNow(), boardWindow()
	points, err := svc.timeline(t.Context(), st, groups, now.Add(-window), window)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if want := len(groups) * statusBlockCount; len(points) != want {
		t.Errorf("points = %d, want %d", len(points), want)
	}
}

// mock 只为推送范围内的公开分组造数据：分组必须是真实的那批。
func TestStatusPushServiceTimelineMockRespectsSelection(t *testing.T) {
	st := defaultStatusPush()
	st.MockData = true
	st.IncludedGroupIDs = []int64{2, 4}
	svc := statusPushTestService(t, st)

	groups := []repository.PGGroup{
		group(1, "A"), group(2, "B"), group(3, "C"), group(4, "D-exclusive", exclusive()),
	}
	now, window := boardNow(), boardWindow()
	points, err := svc.timeline(t.Context(), st, groups, now.Add(-window), window)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	for _, p := range points {
		if p.GroupID != 2 {
			t.Errorf("出现了不在推送范围内的分组 %d（只应有 2：4 是专属分组）", p.GroupID)
		}
	}
	if len(points) != statusBlockCount {
		t.Errorf("points = %d, want %d", len(points), statusBlockCount)
	}
}

// 开关默认关闭；老配置（JSON 里没有这个字段）读出来也是关闭 —— 升级后群里的图不变。
func TestStatusPushSettingsMockDataDefaultsOff(t *testing.T) {
	if defaultStatusPush().MockData {
		t.Error("默认配置不该打开 mock")
	}
	var old StatusPushSettings
	if err := json.Unmarshal([]byte(`{"enabled":true,"interval_minutes":60}`), &old); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	old.normalize()
	if old.MockData {
		t.Error("老配置不该被读成 mock")
	}

	on := StatusPushSettings{MockData: true}
	on.normalize()
	raw, err := json.Marshal(on)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"mock_data":true`) {
		t.Errorf("序列化结果缺少 mock_data: %s", raw)
	}
}

// mock 时消息正文不能再写「真实流量」与 SLA 口径：那两句描述的是真实数据的算法。
func TestStatusPushMockCaptionDoesNotClaimRealTraffic(t *testing.T) {
	got := statusPushMockCaption("渠道状态", 11, 90*time.Minute)
	for _, banned := range []string{"真实流量", "SLA"} {
		if strings.Contains(got, banned) {
			t.Errorf("mock caption = %q, 不该包含 %q", got, banned)
		}
	}
	for _, want := range []string{"渠道状态", "11 个渠道", "近 90 分钟", "11.25 分钟"} {
		if !strings.Contains(got, want) {
			t.Errorf("mock caption = %q, 应包含 %q", got, want)
		}
	}
	if !strings.HasPrefix(statusPushMockCaption("  ", 1, time.Hour), defaultStatusPushTitle) {
		t.Error("标题为空时应回落默认标题")
	}
}

// 推送用哪句说明只由开关决定：关着就必须还是原来那句（含口径），一个字都不能变。
func TestStatusPushSettingsCaptionFollowsSwitch(t *testing.T) {
	st := defaultStatusPush()
	want := statusPushCaption(st.Title, 5, time.Duration(st.WindowMinutes)*time.Minute, DefaultIgnoredStatusCodes)
	if got := st.caption(5); got != want {
		t.Errorf("关闭 mock 时 caption = %q, want %q", got, want)
	}
	st.MockData = true
	if got := st.caption(5); got != statusPushMockCaption(st.Title, 5, time.Duration(st.WindowMinutes)*time.Minute) {
		t.Errorf("打开 mock 时 caption = %q, 应为 mock 说明", got)
	}
}

// 窗口再怎么极端也不能 panic 或画出灰块（纯函数对任意输入都要有定义）。
func TestMockStatusTimelineHandlesDegenerateWindow(t *testing.T) {
	groups := mockGroups(2)
	for _, window := range []time.Duration{0, -time.Minute, 4 * time.Nanosecond, time.Second} {
		points := mockStatusTimeline(groups, boardNow(), window)
		if len(points) != len(groups)*statusBlockCount {
			t.Fatalf("window=%s: points = %d", window, len(points))
		}
		for _, p := range points {
			if p.Ok < statusMinSamples {
				t.Errorf("window=%s: ok = %d, 低于样本门槛会画成灰块", window, p.Ok)
			}
		}
	}
}
