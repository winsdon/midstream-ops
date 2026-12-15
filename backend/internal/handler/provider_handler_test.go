package handler

import (
	"math"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

func TestFormatProviderTimeUsesConfiguredLocation(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	got := formatProviderTime(time.Date(2026, 7, 28, 16, 30, 0, 0, time.UTC), loc)
	if got != "2026-07-29 00:30:00" {
		t.Fatalf("formatProviderTime() = %q, want %q", got, "2026-07-29 00:30:00")
	}
}

func TestProviderDTOUsesConfiguredLocationForBalanceUpdate(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	balanceAt := time.Date(2026, 7, 28, 16, 30, 0, 0, time.UTC)

	dto := toDTO(&repository.Provider{LastBalanceAt: &balanceAt}, 0, loc)
	if dto.LastBalanceAt == nil || *dto.LastBalanceAt != "2026-07-29 00:30:00" {
		t.Fatalf("LastBalanceAt = %v, want %q", dto.LastBalanceAt, "2026-07-29 00:30:00")
	}
}

func TestCostLastErrorOmitsEmpty(t *testing.T) {
	if got := costLastError(repository.CostSyncState{}); got != nil {
		t.Fatalf("空状态应省略, 得到 %v", got)
	}
	blank := "  "
	if got := costLastError(repository.CostSyncState{LastError: &blank}); got != nil {
		t.Fatalf("空白错误应省略, 得到 %v", got)
	}
	msg := "token 用量请求失败: timeout"
	got := costLastError(repository.CostSyncState{LastError: &msg})
	if got == nil || *got != msg {
		t.Fatalf("应透出成本错误, 得到 %v", got)
	}
}

func TestSyncStateDTOUsesConfiguredLocation(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	lastSuccessAt := time.Date(2026, 7, 28, 16, 30, 0, 0, time.UTC)
	dur := int64(24350)

	dto := toSyncStateDTO(repository.CollectorState{
		LastSuccessAt:  &lastSuccessAt,
		LastDurationMs: &dur,
	}, loc)
	if dto.LastSuccessAt == nil || *dto.LastSuccessAt != "2026-07-29 00:30:00" {
		t.Fatalf("LastSuccessAt = %v, want %q", dto.LastSuccessAt, "2026-07-29 00:30:00")
	}
	if dto.LastDurationMs == nil || *dto.LastDurationMs != 24350 {
		t.Fatalf("LastDurationMs = %v, want 24350", dto.LastDurationMs)
	}
}

func TestValidateGroupSettlementRequest(t *testing.T) {
	ptr := func(v float64) *float64 { return &v }

	if _, _, msg := validateGroupSettlementRequest(saveGroupSettlementRequest{GroupName: "  ", SettlementRate: ptr(3)}); msg == "" {
		t.Fatal("空白分组名应被拒绝")
	}
	if _, _, msg := validateGroupSettlementRequest(saveGroupSettlementRequest{GroupName: "awsb-all-DK"}); msg == "" {
		t.Fatal("缺省 settlement_rate 应被拒绝")
	}
	for _, bad := range []float64{0, -1, 10001, math.NaN(), math.Inf(1)} {
		if _, _, msg := validateGroupSettlementRequest(saveGroupSettlementRequest{GroupName: "awsb-all-DK", SettlementRate: ptr(bad)}); msg == "" {
			t.Fatalf("非法倍率 %v 应被拒绝", bad)
		}
	}

	g, r, msg := validateGroupSettlementRequest(saveGroupSettlementRequest{GroupName: " awsb-all-DK ", SettlementRate: ptr(3)})
	if msg != "" || g != "awsb-all-DK" || r != 3 {
		t.Fatalf("got (%q, %v, %q), want (\"awsb-all-DK\", 3, \"\")", g, r, msg)
	}

	_, r, msg = validateGroupSettlementRequest(saveGroupSettlementRequest{GroupName: "awsb-all-DK", SettlementRate: ptr(1.0000000001)})
	if msg != "" || r != 1 {
		t.Fatalf("接近 1 的值应归一为 1, got (%v, %q)", r, msg)
	}
}

func TestResolveGroupSettlementRate(t *testing.T) {
	m := map[int64]map[string]float64{
		7: {"awsb-all-DK": 3, "bad-zero": 0},
	}
	if got := resolveGroupSettlementRate(m, &repository.RateSnapshot{ProviderID: 7, Name: "awsb-all-DK"}); got != 3 {
		t.Fatalf("got %v, want 3", got)
	}
	if got := resolveGroupSettlementRate(m, &repository.RateSnapshot{ProviderID: 7, Name: "bad-zero"}); got != 1 {
		t.Fatalf("非正值应回退 1, got %v", got)
	}
	if got := resolveGroupSettlementRate(m, &repository.RateSnapshot{ProviderID: 7, Name: "other"}); got != 1 {
		t.Fatalf("未配置分组应回退 1, got %v", got)
	}
}
