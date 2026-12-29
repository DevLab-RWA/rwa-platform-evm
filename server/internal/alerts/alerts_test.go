package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
)

func TestEvaluatePendingRedemptionSLA(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	threshold := 48 * time.Hour

	requests := []*models.RedemptionRequest{
		{ID: "old-pending", Status: models.RedemptionPending, CreatedAt: now.Add(-72 * time.Hour).Unix()},
		{ID: "fresh-pending", Status: models.RedemptionPending, CreatedAt: now.Add(-1 * time.Hour).Unix()},
		{ID: "exactly-at-threshold", Status: models.RedemptionPending, CreatedAt: now.Add(-threshold).Unix()},
		{ID: "old-but-funded", Status: models.RedemptionFunded, CreatedAt: now.Add(-72 * time.Hour).Unix()},
		{ID: "rebuilt-recently", Status: models.RedemptionFunded, FundedAt: now.Add(-48 * time.Hour), UpdatedAt: now},
		{ID: "no-funded-at", Status: models.RedemptionFunded, UpdatedAt: now.Add(-48 * time.Hour)},
		{ID: "old-but-completed", Status: models.RedemptionCompleted, CreatedAt: now.Add(-72 * time.Hour).Unix()},
	}

	got := EvaluatePendingRedemptionSLA(requests, threshold, now)

	// Pending records aged 72h or exactly 48h alert. Fresh Pending records and both
	// non-Pending states do not, regardless of age.
	if len(got) != 2 {
		t.Fatalf("got %d alerts, want 2: %+v", len(got), got)
	}
	ids := map[string]bool{got[0].RedemptionID: true, got[1].RedemptionID: true}
	if !ids["old-pending"] || !ids["exactly-at-threshold"] {
		t.Errorf("alerts = %+v, want old-pending and exactly-at-threshold", got)
	}
	for _, a := range got {
		if a.Kind != "pending_redemption_sla" {
			t.Errorf("Kind = %q", a.Kind)
		}
	}
}

func TestEvaluateFundedClaimFailure(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	threshold := 24 * time.Hour

	requests := []*models.RedemptionRequest{
		{ID: "stuck-funded", Status: models.RedemptionFunded, FundedAt: now.Add(-48 * time.Hour)},
		{ID: "exactly-at-threshold", Status: models.RedemptionFunded, FundedAt: now.Add(-threshold)},
		{ID: "one-second-short", Status: models.RedemptionFunded, FundedAt: now.Add(-threshold + time.Second)},
		{ID: "recently-funded", Status: models.RedemptionFunded, FundedAt: now.Add(-1 * time.Hour)},
		{ID: "rebuilt-recently", Status: models.RedemptionFunded, FundedAt: now.Add(-48 * time.Hour), UpdatedAt: now},
		{ID: "no-funded-at", Status: models.RedemptionFunded, UpdatedAt: now.Add(-48 * time.Hour)},
		{ID: "old-but-completed", Status: models.RedemptionCompleted, UpdatedAt: now.Add(-48 * time.Hour)},
		{ID: "old-but-pending", Status: models.RedemptionPending, UpdatedAt: now.Add(-48 * time.Hour)},
	}

	got := EvaluateFundedClaimFailure(requests, threshold, now)

	// Age uses FundedAt (funding-index time), not UpdatedAt; recent rebuilds still alert,
	// while requests without FundedAt are skipped
	want := []string{"stuck-funded", "exactly-at-threshold", "rebuilt-recently"}
	if len(got) != len(want) {
		t.Fatalf("got %d alerts, want %v: %+v", len(got), want, got)
	}
	for i, id := range want {
		if got[i].RedemptionID != id {
			t.Errorf("alert %d = %q, want %q", i, got[i].RedemptionID, id)
		}
	}
	if got[0].Kind != "funded_claim_failure" {
		t.Errorf("Kind = %q", got[0].Kind)
	}
}

func TestEvaluatorsReturnNilForNoFindings(t *testing.T) {
	now := time.Now()
	requests := []*models.RedemptionRequest{
		{ID: "fine", Status: models.RedemptionPending, CreatedAt: now.Unix()},
	}
	if got := EvaluatePendingRedemptionSLA(requests, 48*time.Hour, now); len(got) != 0 {
		t.Errorf("got %d alerts, want 0: %+v", len(got), got)
	}
	if got := EvaluateFundedClaimFailure(requests, 24*time.Hour, now); len(got) != 0 {
		t.Errorf("got %d alerts, want 0: %+v", len(got), got)
	}
}

func TestEvaluatorsHandleEmptyInput(t *testing.T) {
	now := time.Now()
	if got := EvaluatePendingRedemptionSLA(nil, time.Hour, now); len(got) != 0 {
		t.Errorf("got %d alerts for nil input, want 0", len(got))
	}
	if got := EvaluateFundedClaimFailure(nil, time.Hour, now); len(got) != 0 {
		t.Errorf("got %d alerts for nil input, want 0", len(got))
	}
}

func TestEvaluatePendingPurchaseSLA(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	threshold := 24 * time.Hour

	orders := []*models.PurchaseOrder{
		{ID: "old-pending", Status: models.PurchaseOrderPending, CreatedAt: now.Add(-48 * time.Hour).Unix()},
		{ID: "fresh-pending", Status: models.PurchaseOrderPending, CreatedAt: now.Add(-time.Hour).Unix()},
		{ID: "exactly-at-threshold", Status: models.PurchaseOrderPending, CreatedAt: now.Add(-threshold).Unix()},
		{ID: "old-but-settled", Status: models.PurchaseOrderSettled, CreatedAt: now.Add(-48 * time.Hour).Unix()},
		{ID: "old-but-refunded", Status: models.PurchaseOrderRefunded, CreatedAt: now.Add(-48 * time.Hour).Unix()},
		{ID: "old-but-cancelled", Status: models.PurchaseOrderCancelled, CreatedAt: now.Add(-48 * time.Hour).Unix()},
		{ID: "old-but-rejected", Status: models.PurchaseOrderRejected, CreatedAt: now.Add(-48 * time.Hour).Unix()},
	}

	got := EvaluatePendingPurchaseSLA(orders, threshold, now)

	// only Pending orders aged 48h or exactly 24h alert
	if len(got) != 2 {
		t.Fatalf("got %d alerts, want 2: %+v", len(got), got)
	}
	ids := map[string]bool{got[0].OrderID: true, got[1].OrderID: true}
	if !ids["old-pending"] || !ids["exactly-at-threshold"] {
		t.Errorf("alerts = %+v, want old-pending and exactly-at-threshold", got)
	}
	for _, a := range got {
		if a.Kind != "pending_purchase_sla" || a.RedemptionID != "" {
			t.Errorf("alert = %+v, want kind pending_purchase_sla and no redemption id", a)
		}
	}
}

func TestEvaluateScheduledAuditorChange(t *testing.T) {
	now := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	delay := int64(7 * 24 * 3600)
	for name, p := range map[string]*models.Project{
		"no project":      nil,
		"not reconciled":  {},
		"nothing pending": {Security: &models.SecurityState{Auditor: "0xa"}},
	} {
		if got := EvaluateScheduledAuditorChange(p, now); len(got) != 0 {
			t.Errorf("%s: got %+v, want no alert", name, got)
		}
	}
	p := &models.Project{AuditorChangeDelay: &delay, Security: &models.SecurityState{
		Auditor: "0xa", PendingAuditor: "0xb", PendingAuditorEffectiveAt: now.Add(24 * time.Hour).Unix(),
	}}
	got := EvaluateScheduledAuditorChange(p, now)
	if len(got) != 1 || got[0].Kind != "auditor_change_scheduled" || got[0].Age != 6*24*time.Hour {
		t.Fatalf("got %+v, want one alert raised six days ago", got)
	}
	// a matured change stays acceptable, so it keeps alerting
	if got := EvaluateScheduledAuditorChange(p, now.Add(30*24*time.Hour)); len(got) != 1 {
		t.Errorf("matured change: got %d alerts, want 1", len(got))
	}
}

func TestEvaluateBlockedTransactions(t *testing.T) {
	now := time.Now().UTC()
	got := EvaluateBlockedTransactions([]*models.Transaction{
		{ID: "stuck", Status: models.TxNeedsIntervention, UpdatedAt: now.Add(-time.Hour)},
		{ID: "pending", Status: models.TxPending, UpdatedAt: now.Add(-time.Hour)},
	}, now)
	if len(got) != 1 || got[0].TxID != "stuck" || got[0].Kind != "transaction_blocked" || got[0].Age != time.Hour {
		t.Errorf("alerts = %+v, want one for the stuck transaction", got)
	}
}

func TestEvaluateWaitingDecisions(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	event := func(address string, status models.KYCApplyStatus, age time.Duration) *models.KYCEvent {
		return &models.KYCEvent{Address: address, Outcome: "Allowed", ApplyStatus: status, ReceivedAt: now.Add(-age)}
	}
	got := EvaluateWaitingDecisions([]*models.KYCEvent{
		event("0xWAITING", models.KYCApplyAccepted, time.Hour),
		event("0xFRESH", models.KYCApplyAccepted, time.Minute),
		event("0xSENT", models.KYCApplyApplying, time.Hour),
	}, KYCDecisionSLA, now)
	if len(got) != 1 || got[0].Kind != "kyc_decision_waiting" || got[0].Age != time.Hour || !strings.Contains(got[0].Message, "0xWAITING") {
		t.Fatalf("alerts = %+v, want one for 0xWAITING", got)
	}
}
