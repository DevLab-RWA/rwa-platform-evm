package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/blockchain"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/memory"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
)

// reconcilerFixture uses memory KYC/transaction repositories and FakeClient to drive
// Pending-to-Confirmed submission as the background loop does
type reconcilerFixture struct {
	r      *WebhookReconciler
	events *memory.KYCEventRepository
	txRepo *memory.TransactionRepository
	client *blockchain.FakeClient
	txs    blockchain.TxManager
	signer blockchain.Signer
	from   common.Address
}

func newReconcilerFixture(t *testing.T) *reconcilerFixture {
	t.Helper()
	events := memory.NewKYCEventRepository()
	txRepo := memory.NewTransactionRepository()
	client := blockchain.NewFakeClient()
	txs := blockchain.NewTxManager(client, txRepo, big.NewInt(31337), blockchain.FeeModeLegacy)
	priv, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer := blockchain.NewStaticKeySigner(priv)
	status := NewStatusService(txs, common.HexToAddress("0x00000000000000000000000000000000C0A1"), signer)
	r := NewWebhookReconciler(events, txRepo, status)
	r.settle = 0 // see TestReconcilerWaitsBeforeSendingAgain
	return &reconcilerFixture{
		signer: signer,
		from:   crypto.PubkeyToAddress(priv.PublicKey),
		r:      r,
		events: events,
		txRepo: txRepo,
		client: client,
		txs:    txs,
	}
}

// seedAccepted stores and claims the state ProcessDecision leaves for relay, bypassing
// webhook handling
func (f *reconcilerFixture) seedAccepted(t *testing.T, id, address, provider, eventID, outcome string, occurredAt time.Time) *models.KYCEvent {
	t.Helper()
	ctx := context.Background()
	won, err := f.events.ClaimLatestForAddress(ctx, address, occurredAt, kycEventIDKey(provider, eventID))
	if err != nil {
		t.Fatal(err)
	}
	if !won {
		t.Fatalf("seedAccepted: claim for %s/%s did not win", provider, eventID)
	}
	e := &models.KYCEvent{
		ID:          id,
		Address:     address,
		Provider:    provider,
		EventID:     eventID,
		Status:      outcome,
		Outcome:     outcome,
		ApplyStatus: models.KYCApplyAccepted,
		OccurredAt:  occurredAt,
		ReceivedAt:  occurredAt,
		PayloadHash: id,
	}
	if err := f.events.Create(ctx, e); err != nil {
		t.Fatal(err)
	}
	return e
}

func (f *reconcilerFixture) get(t *testing.T, id string) *models.KYCEvent {
	t.Helper()
	all, err := f.events.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("event %s not found", id)
	return nil
}

// TestWebhookReconcilerSubmitsThenConfirms covers the normal path: Accepted,
// then Applying once a transaction is submitted, then Applied only after the
// transaction confirms
func TestWebhookReconcilerSubmitsThenConfirms(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D1"
	f.seedAccepted(t, "evt-d1", addr, "test-provider", "evt-d1", "Allowed", time.Now().UTC())

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (submit): %v", err)
	}
	got := f.get(t, "evt-d1")
	if got.ApplyStatus != models.KYCApplyApplying || got.TxID == "" {
		t.Fatalf("got %+v, want Applying with a TxID", got)
	}

	tx, err := f.txRepo.Get(ctx, got.TxID)
	if err != nil {
		t.Fatal(err)
	}
	if acct, status := submittedStatus(t, tx); acct != common.HexToAddress(addr) || status != 1 {
		t.Fatalf("relayed setStatus(%s, %d), want (%s, 1 = Allowed)", acct, status, addr)
	}
	f.client.SetReceipt(common.HexToHash(tx.TxHash), &types.Receipt{Status: types.ReceiptStatusSuccessful, BlockNumber: big.NewInt(1)})
	if err := f.txs.RefreshStatuses(ctx, 0); err != nil {
		t.Fatal(err)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (confirm): %v", err)
	}
	got = f.get(t, "evt-d1")
	if got.ApplyStatus != models.KYCApplyApplied {
		t.Fatalf("ApplyStatus = %s, want Applied", got.ApplyStatus)
	}
}

// TestWebhookReconcilerRetriesAfterTxFailed checks that a rejected send returns the
// event to Accepted for same-key resubmission next tick
func TestWebhookReconcilerRetriesAfterTxFailed(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D2"
	f.seedAccepted(t, "evt-d2", addr, "test-provider", "evt-d2", "Allowed", time.Now().UTC())

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (submit): %v", err)
	}
	got := f.get(t, "evt-d2")
	firstTxID := got.TxID

	tx, err := f.txRepo.Get(ctx, firstTxID)
	if err != nil {
		t.Fatal(err)
	}
	tx.Status = models.TxFailed
	if err := f.txRepo.Update(ctx, tx); err != nil {
		t.Fatal(err)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (detect failed): %v", err)
	}
	got = f.get(t, "evt-d2")
	if got.ApplyStatus != models.KYCApplyAccepted || got.TxID != "" {
		t.Fatalf("got %+v, want Accepted with TxID cleared after a TxFailed broadcast", got)
	}

	// The next tick resubmits under the same idempotency key, so TxManager
	// reuses the same transaction record id
	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (resubmit): %v", err)
	}
	got = f.get(t, "evt-d2")
	if got.ApplyStatus != models.KYCApplyApplying || got.TxID != firstTxID {
		t.Fatalf("got %+v, want Applying reusing tx id %s", got, firstTxID)
	}
}

// TestWebhookReconcilerMarksRevertedTxFailed checks that a reverted
// transaction ends the event as Failed and is not retried
func TestWebhookReconcilerMarksRevertedTxFailed(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D3"
	f.seedAccepted(t, "evt-d3", addr, "test-provider", "evt-d3", "Blocked", time.Now().UTC())

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.get(t, "evt-d3")
	tx, err := f.txRepo.Get(ctx, got.TxID)
	if err != nil {
		t.Fatal(err)
	}
	if acct, status := submittedStatus(t, tx); acct != common.HexToAddress(addr) || status != 2 {
		t.Fatalf("relayed setStatus(%s, %d), want (%s, 2 = Blocked)", acct, status, addr)
	}
	f.client.SetReceipt(common.HexToHash(tx.TxHash), &types.Receipt{Status: types.ReceiptStatusFailed, BlockNumber: big.NewInt(1)})
	if err := f.txs.RefreshStatuses(ctx, 0); err != nil {
		t.Fatal(err)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	got = f.get(t, "evt-d3")
	if got.ApplyStatus != models.KYCApplyFailed {
		t.Fatalf("ApplyStatus = %s, want Failed", got.ApplyStatus)
	}
}

// TestWebhookReconcilerSupersedesStaleAcceptedEvent checks that an Accepted
// event whose address has since been claimed by a newer decision is marked
// Superseded and never submitted
func TestWebhookReconcilerSupersedesStaleAcceptedEvent(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D4"
	t0 := time.Now().UTC().Add(-time.Hour)
	f.seedAccepted(t, "evt-d4-old", addr, "test-provider", "evt-d4-old", "Blocked", t0)
	// A newer delivery claims the address while the older Accepted event is queued
	f.seedAccepted(t, "evt-d4-new", addr, "test-provider", "evt-d4-new", "Allowed", t0.Add(time.Minute))

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	old := f.get(t, "evt-d4-old")
	if old.ApplyStatus != models.KYCApplySuperseded {
		t.Fatalf("old event ApplyStatus = %s, want Superseded", old.ApplyStatus)
	}
	if old.TxID != "" {
		t.Fatalf("superseded event must never have been submitted, got TxID %q", old.TxID)
	}
	newer := f.get(t, "evt-d4-new")
	if newer.ApplyStatus != models.KYCApplyApplying {
		t.Fatalf("newer event ApplyStatus = %s, want Applying (it should have been the one submitted)", newer.ApplyStatus)
	}
}

// TestWebhookReconcilerRetriesAfterTxReorged checks that an orphaned transaction clears
// TxID, restores Accepted and resubmits under the same key next tick
func TestWebhookReconcilerRetriesAfterTxReorged(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D6"
	f.seedAccepted(t, "evt-d6", addr, "test-provider", "evt-d6", "Allowed", time.Now().UTC())

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (submit): %v", err)
	}
	got := f.get(t, "evt-d6")
	firstTxID := got.TxID

	tx, err := f.txRepo.Get(ctx, firstTxID)
	if err != nil {
		t.Fatal(err)
	}
	tx.Status = models.TxReorged
	if err := f.txRepo.Update(ctx, tx); err != nil {
		t.Fatal(err)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (detect reorged): %v", err)
	}
	got = f.get(t, "evt-d6")
	if got.ApplyStatus != models.KYCApplyAccepted || got.TxID != "" {
		t.Fatalf("got %+v, want Accepted with TxID cleared after a TxReorged linked transaction", got)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (resubmit): %v", err)
	}
	got = f.get(t, "evt-d6")
	if got.ApplyStatus != models.KYCApplyApplying || got.TxID != firstTxID {
		t.Fatalf("got %+v, want Applying reusing tx id %s", got, firstTxID)
	}
}

// TestWebhookReconcilerReopensApplyStatusAfterPostConfirmationReorg checks that a
// reorged Applied event returns to Accepted for resubmission
func TestWebhookReconcilerReopensApplyStatusAfterPostConfirmationReorg(t *testing.T) {
	f := newReconcilerFixture(t)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D7"
	f.seedAccepted(t, "evt-d7", addr, "test-provider", "evt-d7", "Allowed", time.Now().UTC())

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (submit): %v", err)
	}
	got := f.get(t, "evt-d7")
	txID := got.TxID

	tx, err := f.txRepo.Get(ctx, txID)
	if err != nil {
		t.Fatal(err)
	}
	f.client.SetReceipt(common.HexToHash(tx.TxHash), &types.Receipt{Status: types.ReceiptStatusSuccessful, BlockNumber: big.NewInt(1)})
	if err := f.txs.RefreshStatuses(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (confirm): %v", err)
	}
	got = f.get(t, "evt-d7")
	if got.ApplyStatus != models.KYCApplyApplied {
		t.Fatalf("precondition: ApplyStatus = %s, want Applied", got.ApplyStatus)
	}

	// A reorg after the event reached Applied drops the confirming block
	tx, err = f.txRepo.Get(ctx, txID)
	if err != nil {
		t.Fatal(err)
	}
	tx.Status = models.TxReorged
	if err := f.txRepo.Update(ctx, tx); err != nil {
		t.Fatal(err)
	}

	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (reopen): %v", err)
	}
	got = f.get(t, "evt-d7")
	if got.ApplyStatus != models.KYCApplyAccepted || got.TxID != "" {
		t.Fatalf("got %+v, want reopened to Accepted with TxID cleared after the linked tx reorged", got)
	}

	// A later tick resubmits it like any other Accepted event
	if err := f.r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile (resubmit): %v", err)
	}
	got = f.get(t, "evt-d7")
	if got.ApplyStatus != models.KYCApplyApplying || got.TxID != txID {
		t.Fatalf("got %+v, want Applying reusing tx id %s", got, txID)
	}
}

// TestWebhookReconcilerLeavesAcceptedEventWithoutStatusService checks that
// without a compliance signer the event stays Accepted and is never reported
// Applied
func TestWebhookReconcilerLeavesAcceptedEventWithoutStatusService(t *testing.T) {
	events := memory.NewKYCEventRepository()
	txRepo := memory.NewTransactionRepository()
	r := NewWebhookReconciler(events, txRepo, nil)
	ctx := context.Background()
	addr := "0x00000000000000000000000000000000000000D5"
	occurredAt := time.Now().UTC()
	if _, err := events.ClaimLatestForAddress(ctx, addr, occurredAt, kycEventIDKey("test-provider", "evt-d5")); err != nil {
		t.Fatal(err)
	}
	if err := events.Create(ctx, &models.KYCEvent{
		ID:          "evt-d5",
		Address:     addr,
		Provider:    "test-provider",
		EventID:     "evt-d5",
		Outcome:     "Allowed",
		ApplyStatus: models.KYCApplyAccepted,
		OccurredAt:  occurredAt,
		ReceivedAt:  occurredAt,
		PayloadHash: "evt-d5",
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	all, err := events.List(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("events = %v, err %v", all, err)
	}
	if all[0].ApplyStatus != models.KYCApplyAccepted {
		t.Fatalf("ApplyStatus = %s, want it to stay Accepted (never fabricate Applied without a signer)", all[0].ApplyStatus)
	}
}

// submittedStatus reads the (account, status) arguments of a setStatus transaction
func submittedStatus(t *testing.T, tx *models.Transaction) (common.Address, int64) {
	t.Helper()
	raw := common.FromHex(tx.Data)
	if len(raw) != 4+3*32 {
		t.Fatalf("calldata is %d bytes, want a setStatus call of 100", len(raw))
	}
	return common.BytesToAddress(raw[4:36]), new(big.Int).SetBytes(raw[36:68]).Int64()
}

// Events without a decision must not displace one, in either order of delivery
func TestPendingEventKeepsUnsentDecision(t *testing.T) {
	const addr = "0x00000000000000000000000000000000000000A1"
	for _, outcome := range []string{"Allowed", "Blocked"} {
		for name, pendingFirst := range map[string]bool{"decision first": false, "decision delayed": true} {
			t.Run(outcome+" "+name, func(t *testing.T) {
				ctx := context.Background()
				f := newReconcilerFixture(t)
				svc := NewWebhookService(f.events, memory.NewInvestorRepository(), testSecret)
				process := func(id, status string, age time.Duration) {
					t.Helper()
					wp := validPayload(id, addr, status)
					wp.OccurredAt = time.Now().Add(-age).Unix()
					raw, err := json.Marshal(wp)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := svc.Process(ctx, raw, sign(raw, testSecret), true); err != nil {
						t.Fatalf("%s: %v", id, err)
					}
				}
				if pendingFirst {
					process("evt-pending", "Pending", 0)
				}
				process("evt-decision", outcome, time.Minute)
				if !pendingFirst {
					process("evt-pending", "Pending", 0)
				}
				if waiting, err := svc.ApprovalInFlight(ctx, addr); err != nil || waiting != (outcome == "Allowed") {
					t.Errorf("ApprovalInFlight = %v, %v", waiting, err)
				}
				if err := f.r.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
				events, err := f.events.List(ctx)
				if err != nil || len(events) != 2 {
					t.Fatal(events, err)
				}
				for _, e := range events {
					want := models.KYCApplyRecorded
					if e.EventID == "evt-decision" {
						want = models.KYCApplyApplying
					}
					if e.ApplyStatus != want {
						t.Errorf("%s is %s, want %s", e.EventID, e.ApplyStatus, want)
					}
				}
			})
		}
	}
}

// tick runs what the platform's background loops run
func (f *reconcilerFixture) tick(t *testing.T) {
	t.Helper()
	if err := f.txs.RefreshStatuses(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (f *reconcilerFixture) mine(tx *models.Transaction) {
	f.client.SetReceipt(common.HexToHash(tx.TxHash), &types.Receipt{Status: types.ReceiptStatusSuccessful, BlockNumber: big.NewInt(90)})
	f.client.SetNonce(f.from, tx.Nonce+1)
	f.client.SetMinedNonce(f.from, tx.Nonce+1)
}

// A decision is applied when its transaction's fee was raised, whichever of the two
// transactions is mined
func TestReconcilerFollowsReplacedTransaction(t *testing.T) {
	ctx := context.Background()
	for _, originalMined := range []bool{false, true} {
		t.Run(fmt.Sprintf("original mined %v", originalMined), func(t *testing.T) {
			f := newReconcilerFixture(t)
			f.seedAccepted(t, "evt", "0x00000000000000000000000000000000000000D1", "p", "evt", "Blocked", time.Now().UTC())
			f.tick(t)
			original, err := f.txRepo.Get(ctx, f.get(t, "evt").TxID)
			if err != nil {
				t.Fatal(err)
			}
			replacement, err := f.txs.Replace(ctx, original.ID, f.signer, 20)
			if err != nil {
				t.Fatal(err)
			}
			f.tick(t)

			mined := replacement
			if originalMined {
				mined = original
			}
			f.mine(mined)
			for i := 0; i < 3; i++ {
				f.tick(t)
			}
			if got := f.get(t, "evt"); got.ApplyStatus != models.KYCApplyApplied || got.TxID != mined.ID {
				t.Errorf("event is %s with transaction %s, want applied with %s", got.ApplyStatus, got.TxID, mined.ID)
			}
			if len(f.client.SentTxs) != 2 {
				t.Errorf("sent %d transactions, want the original and its replacement", len(f.client.SentTxs))
			}
		})
	}
}

// A decision is sent again when another transaction took its nonce, also after a
// replacement
func TestReconcilerRetriesAfterNonceConsumedExternally(t *testing.T) {
	ctx := context.Background()
	for _, replaced := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced %v", replaced), func(t *testing.T) {
			f := newReconcilerFixture(t)
			f.seedAccepted(t, "evt", "0x00000000000000000000000000000000000000D2", "p", "evt", "Blocked", time.Now().UTC())
			f.tick(t)
			lost, err := f.txRepo.Get(ctx, f.get(t, "evt").TxID)
			if err != nil {
				t.Fatal(err)
			}
			if replaced {
				if lost, err = f.txs.Replace(ctx, lost.ID, f.signer, 20); err != nil {
					t.Fatal(err)
				}
				f.tick(t)
			}
			sent := len(f.client.SentTxs)

			f.client.SetNonce(f.from, lost.Nonce+1)
			f.client.SetMinedNonce(f.from, lost.Nonce+1)
			for i := 0; i < 4; i++ {
				f.tick(t)
			}
			if got := len(f.client.SentTxs) - sent; got != 1 {
				t.Fatalf("sent %d transactions after the nonce was lost, want 1", got)
			}
			retry := f.client.SentTxs[sent]
			if retry.Nonce() != lost.Nonce+1 {
				t.Errorf("retry nonce = %d, want %d", retry.Nonce(), lost.Nonce+1)
			}
			f.mine(&models.Transaction{TxHash: retry.Hash().Hex(), Nonce: retry.Nonce()})
			for i := 0; i < 2; i++ {
				f.tick(t)
			}
			if got := f.get(t, "evt"); got.ApplyStatus != models.KYCApplyApplied {
				t.Errorf("event is %s, want applied after the retry was mined", got.ApplyStatus)
			}
		})
	}
}

// A lagging node hides a mined transaction for a while: the decision must not be sent twice
func TestReconcilerWaitsBeforeSendingAgain(t *testing.T) {
	ctx := context.Background()
	for _, status := range []models.TxStatus{models.TxReorged, models.TxNonceConsumedExternally} {
		t.Run(string(status), func(t *testing.T) {
			f := newReconcilerFixture(t)
			f.r.settle = reopenDelay
			f.seedAccepted(t, "evt", "0x00000000000000000000000000000000000000D3", "p", "evt", "Allowed", time.Now().UTC())
			lose := func(ago time.Duration) {
				t.Helper()
				tx, err := f.txRepo.Get(ctx, f.get(t, "evt").TxID)
				if err != nil {
					t.Fatal(err)
				}
				tx.Status, tx.UpdatedAt = status, time.Now().Add(-ago)
				if err := f.txRepo.Update(ctx, tx); err != nil {
					t.Fatal(err)
				}
			}
			reconcile := func() {
				t.Helper()
				for range 3 {
					if err := f.r.Reconcile(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			reconcile()
			lose(reopenDelay - 10*time.Second)
			reconcile()
			if got := f.get(t, "evt"); got.ApplyStatus != models.KYCApplyApplying || len(f.client.SentTxs) != 1 {
				t.Fatalf("before the delay: event is %s, sent %d transactions, want Applying and 1", got.ApplyStatus, len(f.client.SentTxs))
			}
			lose(reopenDelay)
			reconcile()
			if len(f.client.SentTxs) != 2 {
				t.Fatalf("after the delay: sent %d transactions, want 2", len(f.client.SentTxs))
			}
		})
	}
}
