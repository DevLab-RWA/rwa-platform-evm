package project

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/bindings"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
)

func TestVerifyDeploymentV5StoresTheAuditorChangeDelay(t *testing.T) {
	for _, oracle := range []bool{false, true} {
		p := verifyV3(t, newVerifyFixtureOpts(t, fixtureOpts{v4: true, v5: true, oracle: oracle}))
		if p.Status != models.ProjectStatusActive {
			t.Fatalf("oracle=%t: Status = %s (%s)", oracle, p.Status, p.VerificationNote)
		}
		if p.Version != "rwa-v5" || p.AuditorChangeDelay == nil || *p.AuditorChangeDelay != 604800 {
			t.Errorf("version=%q delay=%v, want rwa-v5 and the signed 604800", p.Version, p.AuditorChangeDelay)
		}
		// everything rwa-v4 records is still recorded
		if p.PurchaseTimeout != 604800 || p.Addresses.IncomeDistributor == "" || (oracle && p.Oracle.DealingCutoff != 7200) {
			t.Errorf("v4 fields lost: %+v", p)
		}
	}
}

func TestVerifyDeploymentV5RejectsAnotherDelay(t *testing.T) {
	f := newVerifyFixtureOpts(t, fixtureOpts{v4: true, v5: true})
	stubFor(t, f.client, f.controllerAddr, bindings.NewSupplyController().ABI, "auditorChangeDelay", big.NewInt(0))
	requireFailed(t, verifyV3(t, f), "controller.auditorChangeDelay = 0, want 604800")
}

func TestVerifyDeploymentV4DoesNotReadTheAuditorDelay(t *testing.T) {
	f := newVerifyFixtureOpts(t, fixtureOpts{v4: true})
	if p := verifyV3(t, f); p.Status != models.ProjectStatusActive || p.AuditorChangeDelay != nil {
		t.Fatalf("status=%s delay=%v", p.Status, p.AuditorChangeDelay)
	}
	want := common.Bytes2Hex(selectorOf("auditorChangeDelay()"))
	for _, call := range f.client.Calls {
		if common.Bytes2Hex(call.Data[:4]) == want {
			t.Error("an rwa-v4 verification called auditorChangeDelay()")
		}
	}
}

func TestReconcileSecurityScheduledAuditorChange(t *testing.T) {
	first := addr("0x0000000000000000000000000000000000000a11")
	second := addr("0x0000000000000000000000000000000000000a12")
	repos := setup(t)
	baseline := reconcile(t, repos).Auditor

	expect := func(step, auditor, pending string, effectiveAt int64) {
		t.Helper()
		s := reconcile(t, repos)
		if s.Auditor != auditor || s.PendingAuditor != pending || s.PendingAuditorEffectiveAt != effectiveAt {
			t.Errorf("%s: auditor=%s pending=%s at %d, want %s, %s at %d", step, s.Auditor, s.PendingAuditor, s.PendingAuditorEffectiveAt, auditor, pending, effectiveAt)
		}
	}
	schedule := func(block uint64, logIndex uint, pending, effectiveAt string) {
		addEvent(t, repos, supplyAddr, "AuditorChangeScheduled", block, logIndex, map[string]any{"current": baseline, "pending": pending, "effectiveAt": effectiveAt})
	}

	expect("no schedule", baseline, "", 0)
	schedule(10, 0, first, "1000")
	expect("scheduled", baseline, first, 1000)
	// a replacement emits the cancellation and the new schedule in one transaction
	addEvent(t, repos, supplyAddr, "AuditorChangeCancelled", 11, 0, map[string]any{"pending": first})
	schedule(11, 1, second, "2000")
	expect("replaced", baseline, second, 2000)
	addEvent(t, repos, supplyAddr, "AuditorChanged", 12, 0, map[string]any{"newAuditor": second})
	expect("accepted", second, "", 0)
	schedule(13, 0, first, "3000")
	expect("scheduled again", second, first, 3000)
	addEvent(t, repos, supplyAddr, "AuditorChangeCancelled", 14, 0, map[string]any{"pending": first})
	expect("cancelled", second, "", 0)
}

func TestReconcileSecurityDisclosureURI(t *testing.T) {
	repos := setup(t)
	if got := reconcile(t, repos).DisclosureURI; got != "" {
		t.Fatalf("baseline = %q, want none", got)
	}
	addEvent(t, repos, tokenAddr, "DisclosureURIUpdated", 10, 0, map[string]any{"uri": "ipfs://one"})
	addEvent(t, repos, tokenAddr, "DisclosureURIUpdated", 11, 0, map[string]any{"uri": "ipfs://two"})
	if got := reconcile(t, repos).DisclosureURI; got != "ipfs://two" {
		t.Errorf("uri = %q, want the latest", got)
	}
	addEvent(t, repos, tokenAddr, "DisclosureURIUpdated", 12, 0, map[string]any{"uri": ""})
	if got := reconcile(t, repos).DisclosureURI; got != "" {
		t.Errorf("uri = %q after withdrawal", got)
	}
}

func TestMalformedAuditorScheduleIsReported(t *testing.T) {
	for name, data := range map[string]map[string]any{
		"bad address": {"pending": "nonsense", "effectiveAt": "1"},
		"no time":     {"pending": adminA},
	} {
		repos := setup(t)
		addEvent(t, repos, supplyAddr, "AuditorChangeScheduled", 10, 0, data)
		if _, _, err := pendingAuditor(t.Context(), repos.ChainEvents, secChainID, supplyAddr); err == nil || !strings.Contains(err.Error(), "malformed") {
			t.Errorf("%s: err = %v, want a malformed-event error", name, err)
		}
	}
}
