package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sub2api-account-monitor/internal/config"
	"sub2api-account-monitor/internal/pkg/secretbox"
	"sub2api-account-monitor/internal/repository"
)

// Real HTTP requests and a real isolated database reproduce the ant2 failure:
// yesterday's 471.64 must never become today's permanent high-water mark.
func TestCostSyncNewAPIMidnightKeepsQueryDate(t *testing.T) {
	for _, phase := range []string{"token_list", "usage", "rates", "auth_retry"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			store := newTestStore(t)
			providerRepo := repository.NewProviderRepo(store, &secretbox.Box{})
			costRepo := repository.NewUpstreamCostRepo(store)
			loc := time.FixedZone("CST", 8*60*60)
			before := time.Date(2026, 11, 17, 23, 59, 56, 0, loc)
			after := before.Add(time.Minute)
			var clock atomic.Int64
			clock.Store(before.Unix())
			var usageCalls atomic.Int64
			var providerID int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/status":
					fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
				case "/api/token/":
					if phase == "token_list" {
						clock.Store(after.Unix())
					}
					fmt.Fprint(w, `{"success":true,"data":{"items":[{"id":44,"name":"ant2-key","key":"sk-midnight-test-key","status":1}],"total":1}}`)
				case "/api/log/self/stat":
					call := usageCalls.Add(1)
					if phase == "usage" || phase == "auth_retry" {
						clock.Store(after.Unix())
					}
					if phase == "auth_retry" && call == 1 {
						if err := providerRepo.UpdateTokenPair(ctx, providerID, "fresh-pat", "", nil); err != nil {
							t.Errorf("update test token: %v", err)
						}
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					start, _ := strconv.ParseInt(r.URL.Query().Get("start_timestamp"), 10, 64)
					end, _ := strconv.ParseInt(r.URL.Query().Get("end_timestamp"), 10, 64)
					day := time.Unix(start, 0).In(loc).Format("2006-01-02")
					if end-start != 86400 {
						t.Errorf("query window = %d seconds", end-start)
					}
					quota := 4763906
					if day == "2026-11-17" {
						quota = 235820023
					} else if day != "2026-11-18" {
						t.Errorf("unexpected query date %s", day)
					}
					fmt.Fprintf(w, `{"success":true,"data":{"quota":%d,"rpm":1}}`, quota)
				case "/api/user/self/groups":
					if phase == "rates" {
						clock.Store(after.Unix())
					}
					fmt.Fprint(w, `{"success":true,"data":{"default":1}}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			p, err := providerRepo.Create(ctx, repository.CreateParams{
				Name: "ant2", BalanceType: "sub2api", Platform: "new-api", AuthMode: "user_key",
				BaseURL: srv.URL, AccessToken: "pat", UpstreamUserID: "32",
			})
			if err != nil {
				t.Fatal(err)
			}
			providerID = p.ID
			svc := NewCostSyncService(providerRepo, costRepo, nil, &config.Config{
				Location: loc, Cost: config.CostConfig{TimeoutSeconds: 3},
			})
			svc.now = func() time.Time { return time.Unix(clock.Load(), 0) }
			if err := svc.SyncOne(ctx, p, nil, false); err != nil {
				t.Fatal(err)
			}
			assertMidnightCost(t, store, p.ID, "2026-11-17", 1, 471.640046)
			assertMidnightCost(t, store, p.ID, "2026-11-18", 0, 0)
			if phase == "auth_retry" && usageCalls.Load() != 2 {
				t.Fatalf("usage calls = %d, want initial + retry", usageCalls.Load())
			}
			if err := svc.SyncOne(ctx, p, nil, false); err != nil {
				t.Fatal(err)
			}
			assertMidnightCost(t, store, p.ID, "2026-11-17", 1, 471.640046)
			assertMidnightCost(t, store, p.ID, "2026-11-18", 1, 9.527812)
		})
	}
}

func TestCostSyncMidnightCatchUpDoesNotFinalizeUnfinishedDay(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	providerRepo := repository.NewProviderRepo(store, &secretbox.Box{})
	costRepo := repository.NewUpstreamCostRepo(store)
	loc := time.FixedZone("CST", 8*60*60)
	before := time.Date(2026, 11, 17, 23, 59, 56, 0, loc)
	var clock atomic.Int64
	clock.Store(before.Unix())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/status":
			fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":100000}}`)
		case "/api/token/":
			fmt.Fprint(w, `{"success":true,"data":{"items":[{"id":44,"name":"ant2-key","key":"sk-midnight-test-key","status":1}],"total":1}}`)
		case "/api/log/self/stat":
			clock.Store(before.Add(time.Minute).Unix())
			fmt.Fprint(w, `{"success":true,"data":{"quota":100000,"rpm":1}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := providerRepo.Create(ctx, repository.CreateParams{
		Name: "ant2", BalanceType: "sub2api", Platform: "new-api", AuthMode: "user_key",
		BaseURL: srv.URL, AccessToken: "pat", UpstreamUserID: "32",
	})
	if err != nil {
		t.Fatal(err)
	}
	stale := "2026-11-15"
	if err := costRepo.SaveSyncState(ctx, repository.CostSyncState{ProviderID: p.ID, FinalizedThrough: &stale}); err != nil {
		t.Fatal(err)
	}
	svc := NewCostSyncService(providerRepo, costRepo, nil, &config.Config{Location: loc, Cost: config.CostConfig{TimeoutSeconds: 3}})
	svc.now = func() time.Time { return time.Unix(clock.Load(), 0) }
	for _, wantFinalized := range []string{"2026-11-16", "2026-11-17"} {
		if err := svc.SyncOne(ctx, p, nil, false); err != nil {
			t.Fatal(err)
		}
		state, err := svc.SyncState(ctx, p.ID)
		if err != nil || state.FinalizedThrough == nil || *state.FinalizedThrough != wantFinalized {
			t.Fatalf("finalized=%v err=%v, want %s", state.FinalizedThrough, err, wantFinalized)
		}
		assertMidnightCost(t, store, p.ID, "2026-11-16", 1, 1)
	}
	assertMidnightCost(t, store, p.ID, "2026-11-18", 1, 1)
}

func TestCostSyncSub2APIMidnightDiscardsUndatedUsage(t *testing.T) {
	for _, phase := range []string{"usage", "rates"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			store := newTestStore(t)
			providerRepo := repository.NewProviderRepo(store, &secretbox.Box{})
			costRepo := repository.NewUpstreamCostRepo(store)
			loc := time.FixedZone("CST", 8*60*60)
			before := time.Date(2026, 11, 17, 23, 59, 56, 0, loc)
			var clock atomic.Int64
			clock.Store(before.Unix())
			var usageCalls atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/keys":
					fmt.Fprint(w, `{"code":0,"data":{"items":[{"id":44,"name":"ant2-key","key":"sk-midnight-test-key"}],"total":1}}`)
				case "/api/v1/usage/dashboard/api-keys-usage":
					call := usageCalls.Add(1)
					cost := 9.527812
					if call == 1 {
						cost = 471.640046
					}
					if phase == "usage" {
						clock.Store(before.Add(time.Minute).Unix())
					}
					fmt.Fprintf(w, `{"code":0,"data":{"stats":{"44":{"api_key_id":44,"today_actual_cost":%f}}}}`, cost)
				default:
					if phase == "rates" {
						clock.Store(before.Add(time.Minute).Unix())
					}
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			p, err := providerRepo.Create(ctx, repository.CreateParams{
				Name: "sub2-midnight", BalanceType: "sub2api", Platform: "sub2api", AuthMode: "token",
				BaseURL: srv.URL, AccessToken: "pat",
			})
			if err != nil {
				t.Fatal(err)
			}
			svc := NewCostSyncService(providerRepo, costRepo, nil, &config.Config{Location: loc, Cost: config.CostConfig{TimeoutSeconds: 3}})
			svc.now = func() time.Time { return time.Unix(clock.Load(), 0) }
			err = svc.SyncOne(ctx, p, nil, false)
			if phase == "usage" {
				if err == nil || !strings.Contains(err.Error(), "跨过零点") {
					t.Fatalf("expected ambiguous-date error, got %v", err)
				}
				assertMidnightCost(t, store, p.ID, "2026-11-17", 0, 0)
				state, stateErr := svc.SyncState(ctx, p.ID)
				if stateErr != nil || state.LastError == nil || state.LastSyncedAt != nil || state.FinalizedThrough != nil {
					t.Fatalf("ambiguous usage marked successful: %+v / %v", state, stateErr)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				assertMidnightCost(t, store, p.ID, "2026-11-17", 1, 471.640046)
			}
			assertMidnightCost(t, store, p.ID, "2026-11-18", 0, 0)
			if err := svc.SyncOne(ctx, p, nil, false); err != nil {
				t.Fatal(err)
			}
			assertMidnightCost(t, store, p.ID, "2026-11-18", 1, 9.527812)
		})
	}
}

func assertMidnightCost(t *testing.T, store *repository.Store, providerID int64, date string, wantRows int, wantCost float64) {
	t.Helper()
	var rows int
	var cost float64
	if err := store.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(actual_cost),0) FROM upstream_key_costs WHERE provider_id=? AND usage_date=?`, providerID, date).Scan(&rows, &cost); err != nil {
		t.Fatal(err)
	}
	if rows != wantRows || cost != wantCost {
		t.Fatalf("%s: rows=%d cost=%v, want rows=%d cost=%v", date, rows, cost, wantRows, wantCost)
	}
}
