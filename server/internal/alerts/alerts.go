// Package alerts evaluates caller-loaded domain state without chain or database access.
// cmd/platform runs the evaluators on a ticker and reports their alerts.
package alerts

import (
	"fmt"
	"time"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
)

// Alert is one finding from an evaluator
type Alert struct {
	Kind         string // "pending_redemption_sla", "funded_claim_failure", "pending_purchase_sla", "auditor_change_scheduled", "transaction_blocked" or "kyc_decision_waiting"
	RedemptionID string // set for redemption findings
	OrderID      string // set for purchase-order findings
	TxID         string // set for transaction findings
	Message      string
	Since        time.Time // when the condition being alerted on started
	Age          time.Duration
}

// EvaluatePendingRedemptionSLA alerts for each Pending redemption whose on-chain
// creation time is at least threshold old. Pending means requested but unfunded, with
// no payment guarantee; the alert flags requests needing operator attention.
func EvaluatePendingRedemptionSLA(requests []*models.RedemptionRequest, threshold time.Duration, now time.Time) []Alert {
	var out []Alert
	for _, r := range requests {
		if r.Status != models.RedemptionPending {
			continue
		}
		createdAt := time.Unix(r.CreatedAt, 0).UTC()
		age := now.Sub(createdAt)
		if age < threshold {
			continue
		}
		out = append(out, Alert{
			Kind:         "pending_redemption_sla",
			RedemptionID: r.ID,
			Since:        createdAt,
			Age:          age,
			Message:      fmt.Sprintf("redemption %s has been Pending for %s (SLA %s)", r.ID, age.Round(time.Second), threshold),
		})
	}
	return out
}

// EvaluateFundedClaimFailure alerts for each redemption still Funded at least threshold
// after FundedAt, when the server indexed RedemptionFunded. Requests without FundedAt
// are skipped. A delayed completion may indicate a broken permissionless
// claimRedemption flow or a missing beneficiary notification; it does not establish
// whether anyone submitted a claim.
func EvaluateFundedClaimFailure(requests []*models.RedemptionRequest, threshold time.Duration, now time.Time) []Alert {
	var out []Alert
	for _, r := range requests {
		if r.Status != models.RedemptionFunded {
			continue
		}
		if r.FundedAt.IsZero() {
			continue
		}
		fundedAt := r.FundedAt.UTC()
		age := now.Sub(fundedAt)
		if age < threshold {
			continue
		}
		out = append(out, Alert{
			Kind:         "funded_claim_failure",
			RedemptionID: r.ID,
			Since:        fundedAt,
			Age:          age,
			Message:      fmt.Sprintf("redemption %s has been Funded for %s without being claimed (SLA %s)", r.ID, age.Round(time.Second), threshold),
		})
	}
	return out
}

// EvaluateScheduledAuditorChange alerts while an auditor change is scheduled and not yet
// accepted or cancelled. After acceptance the new auditor authorizes mints and burns, so
// operators should confirm that they expected it.
func EvaluateScheduledAuditorChange(p *models.Project, now time.Time) []Alert {
	if p == nil || p.Security == nil || p.Security.PendingAuditor == "" {
		return nil
	}
	s := p.Security
	effectiveAt := time.Unix(s.PendingAuditorEffectiveAt, 0).UTC()
	scheduledAt := effectiveAt
	if p.AuditorChangeDelay != nil {
		scheduledAt = effectiveAt.Add(-time.Duration(*p.AuditorChangeDelay) * time.Second)
	}
	return []Alert{{
		Kind:  "auditor_change_scheduled",
		Since: scheduledAt,
		Age:   max(now.Sub(scheduledAt), 0),
		Message: fmt.Sprintf("auditor change from %s to %s is scheduled and can be accepted by anyone from %s; cancel it if unexpected",
			s.Auditor, s.PendingAuditor, effectiveAt.Format(time.RFC3339)),
	}}
}

// EvaluatePendingPurchaseSLA reports Pending orders whose on-chain creation time is at
// least threshold old. Check pricing, settlement, pause and compliance conditions when
// investigating; the order's age does not identify the cause.
func EvaluatePendingPurchaseSLA(orders []*models.PurchaseOrder, threshold time.Duration, now time.Time) []Alert {
	var out []Alert
	for _, o := range orders {
		if o.Status != models.PurchaseOrderPending {
			continue
		}
		createdAt := time.Unix(o.CreatedAt, 0).UTC()
		age := now.Sub(createdAt)
		if age < threshold {
			continue
		}
		out = append(out, Alert{
			Kind:    "pending_purchase_sla",
			OrderID: o.ID,
			Since:   createdAt,
			Age:     age,
			Message: fmt.Sprintf("purchase order %s has been Pending for %s (SLA %s); check the price feed and the keeper", o.ID, age.Round(time.Second), threshold),
		})
	}
	return out
}

// EvaluateBlockedTransactions reports transactions that ran out of fee bumps. Each blocks
// every later transaction of its signing key, compliance decisions included.
func EvaluateBlockedTransactions(txs []*models.Transaction, now time.Time) []Alert {
	var out []Alert
	for _, tx := range txs {
		if tx.Status != models.TxNeedsIntervention {
			continue
		}
		out = append(out, Alert{
			Kind:  "transaction_blocked",
			TxID:  tx.ID,
			Since: tx.UpdatedAt,
			Age:   max(now.Sub(tx.UpdatedAt), 0),
			Message: fmt.Sprintf("transaction %s (%s, nonce %d) of %s was not mined after all its fee bumps and blocks that key",
				tx.ID, tx.Kind, tx.Nonce, tx.From),
		})
	}
	return out
}

// KYCDecisionSLA is how long an accepted KYC decision may wait for its transaction
const KYCDecisionSLA = 10 * time.Minute

// EvaluateWaitingDecisions reports KYC decisions that no transaction carries yet, for example
// because the compliance key is not loaded or the RPC does not answer
func EvaluateWaitingDecisions(events []*models.KYCEvent, threshold time.Duration, now time.Time) []Alert {
	var out []Alert
	for _, e := range events {
		age := now.Sub(e.ReceivedAt)
		if e.ApplyStatus != models.KYCApplyAccepted || age < threshold {
			continue
		}
		out = append(out, Alert{
			Kind:  "kyc_decision_waiting",
			Since: e.ReceivedAt,
			Age:   age,
			Message: fmt.Sprintf("the %s decision for %s has waited %s for its transaction; check the compliance key and the RPC",
				e.Outcome, e.Address, age.Round(time.Second)),
		})
	}
	return out
}
