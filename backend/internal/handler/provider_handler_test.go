package handler

import (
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
