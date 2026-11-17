package repository

import (
	"context"
	"testing"
)

func TestCostAggregatesDeduplicateProvidersPreservingArchivedHistory(t *testing.T) {
	r, _, providers := newCostTestDB(t)
	ctx := context.Background()
	old := mustRatedSite(t, providers, "archived", 0.1, false)
	active := mustRatedSite(t, providers, "active", 0.1, false)
	other := mustRatedSite(t, providers, "different-site", 1, false)
	for _, p := range []*Provider{old, active, other} {
		url := "https://same.example"
		if p.ID == active.ID {
			url += "/"
		}
		if p.ID == other.ID {
			url = "https://other.example"
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE providers SET base_url = ?, cost_sync_paused = ? WHERE id = ?`, url, p.ID == old.ID, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	account := int64(477)
	if _, err := r.db.ExecContext(ctx, `INSERT INTO provider_accounts(provider_id, account_id) VALUES (?,?)`, active.ID, account); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*Provider{old, active, other} {
		if err := r.UpsertMappings(ctx, []UpstreamKeyMapping{
			{ProviderID: p.ID, UpstreamKeyID: 43, AccountID: &account, KeyFingerprint: "same-real-key"},
			{ProviderID: p.ID, UpstreamKeyID: 49, KeyFingerprint: "unmatched-key"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Unequal observations still represent one bill. The archived collector has
	// the larger value; ownership selects active, while MAX preserves that value.
	if err := r.UpsertCosts(ctx, []UpstreamKeyCost{
		{ProviderID: old.ID, UpstreamKeyID: 43, AccountID: &account, UsageDate: "2026-11-12", ActualCost: 100, OfficialCost: 150},
		{ProviderID: active.ID, UpstreamKeyID: 43, AccountID: &account, UsageDate: "2026-11-12", ActualCost: 80, OfficialCost: 120},
		{ProviderID: other.ID, UpstreamKeyID: 43, AccountID: &account, UsageDate: "2026-11-12", ActualCost: 7},
		{ProviderID: old.ID, UpstreamKeyID: 49, UsageDate: "2026-11-12", ActualCost: 3},
		{ProviderID: active.ID, UpstreamKeyID: 49, UsageDate: "2026-11-12", ActualCost: 4},
		// No fingerprint: never infer identity from account ID or equal amounts.
		{ProviderID: old.ID, UpstreamKeyID: 50, AccountID: &account, UsageDate: "2026-11-12", ActualCost: 10},
		{ProviderID: active.ID, UpstreamKeyID: 50, AccountID: &account, UsageDate: "2026-11-12", ActualCost: 10},
		// An archived provider's sole historical observation must survive.
		{ProviderID: old.ID, UpstreamKeyID: 43, AccountID: &account, UsageDate: "2026-11-11", ActualCost: 20},
	}); err != nil {
		t.Fatal(err)
	}
	byAccount, err := r.CostByAccount(ctx, "2026-11-11", "2026-11-12")
	if err != nil {
		t.Fatal(err)
	}
	if got := byAccount[account]; got.ActualCost != 21 || got.OfficialCost != 15 {
		t.Fatalf("account = %+v, want actual=21 official=15", got)
	}
	byDay, err := r.CostByDay(ctx, "2026-11-11", "2026-11-12")
	if err != nil {
		t.Fatal(err)
	}
	if byDay["2026-11-11"].ActualCost != 2 || byDay["2026-11-12"].ActualCost != 19.4 {
		t.Fatalf("daily = %+v", byDay)
	}
	byProvider, err := r.CostByProvider(ctx, "2026-11-11", "2026-11-12")
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]float64{old.ID: 3, active.ID: 11.4, other.ID: 7} {
		if got := byProvider[id].ActualCost; got != want {
			t.Fatalf("provider %d cost=%v want=%v", id, got, want)
		}
		keys, err := r.KeyCosts(ctx, id, "2026-11-11", "2026-11-12")
		if err != nil {
			t.Fatal(err)
		}
		var total float64
		for _, key := range keys {
			total += key.ActualCost
		}
		if total != want {
			t.Fatalf("provider %d key costs=%v want=%v", id, total, want)
		}
	}
	// Reads must not delete the underlying audit observations.
	var count int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM upstream_key_costs`).Scan(&count); err != nil || count != 8 {
		t.Fatalf("raw rows=%d err=%v", count, err)
	}
}
