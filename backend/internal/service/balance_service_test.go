package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"sub2api-account-monitor/internal/repository"
)

func newCachedSub2apiProvider(baseURL string) *repository.Provider {
	exp := time.Now().Add(time.Hour)
	return &repository.Provider{
		ID:             1,
		Name:           "walk",
		Platform:       "sub2api",
		AuthMode:       "password",
		BaseURL:        baseURL,
		AccessToken:    "cached-tok",
		TokenExpiresAt: &exp,
	}
}

func TestFetchSub2apiDegradesToAuthMeWhenDashboardTimesOut(t *testing.T) {
	var statsCalls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/me":
			_, _ = w.Write([]byte(`{"code":0,"data":{"balance":123.45}}`))
		case "/api/v1/usage/dashboard/stats":
			statsCalls.Add(1)
			time.Sleep(250 * time.Millisecond)
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := NewSub2apiClientWithStatsTimeout(300*time.Millisecond, 70*time.Millisecond)
	svc := &BalanceService{
		client: client,
		tokens: newTokenManager(nil, client, nil),
	}

	bal, stats, err := svc.fetchSub2api(context.Background(), newCachedSub2apiProvider(srv.URL))
	if err != nil {
		t.Fatalf("仪表盘超时但 /auth/me 已拿到余额时应降级成功，实际报错: %v", err)
	}
	if bal == nil || *bal != 123.45 {
		t.Fatalf("balance = %v, want 123.45", bal)
	}
	if stats != nil {
		t.Fatalf("仪表盘超时时 stats 应为 nil，实际: %+v", stats)
	}
	if n := statsCalls.Load(); n != 1 {
		t.Fatalf("仪表盘超时不应重叠重试: statsCalls = %d, want 1", n)
	}
}

func TestFetchSub2apiReturnsStatsWhenSlowWithinStatsTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/me":
			_, _ = w.Write([]byte(`{"code":0,"data":{"balance":88.8}}`))
		case "/api/v1/usage/dashboard/stats":
			time.Sleep(160 * time.Millisecond)
			_, _ = w.Write([]byte(`{"code":0,"data":{"today_actual_cost":12.3,"total_actual_cost":456.7}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := NewSub2apiClientWithStatsTimeout(80*time.Millisecond, 500*time.Millisecond)
	svc := &BalanceService{
		client: client,
		tokens: newTokenManager(nil, client, nil),
	}

	bal, stats, err := svc.fetchSub2api(context.Background(), newCachedSub2apiProvider(srv.URL))
	if err != nil {
		t.Fatalf("fetchSub2api: %v", err)
	}
	if bal == nil || *bal != 88.8 {
		t.Fatalf("balance = %v, want 88.8", bal)
	}
	if stats == nil || stats.TodayActualCost == nil || *stats.TodayActualCost != 12.3 {
		t.Fatalf("stats = %+v, want today_actual_cost=12.3", stats)
	}
}

func TestFetchSub2apiFailsFastWhenAuthMeTimesOut(t *testing.T) {
	var statsCalls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/me":
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte(`{"code":0,"data":{"balance":10}}`))
		case "/api/v1/usage/dashboard/stats":
			statsCalls.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		}
	}))
	t.Cleanup(srv.Close)

	client := NewSub2apiClientWithStatsTimeout(50*time.Millisecond, 500*time.Millisecond)
	svc := &BalanceService{
		client: client,
		tokens: newTokenManager(nil, client, nil),
	}

	if _, _, err := svc.fetchSub2api(context.Background(), newCachedSub2apiProvider(srv.URL)); err == nil {
		t.Fatal("轻量 /auth/me 超时时应直接返回错误")
	}
	if n := statsCalls.Load(); n != 0 {
		t.Fatalf("/auth/me 已超时，不应再苦等仪表盘: statsCalls = %d, want 0", n)
	}
}
