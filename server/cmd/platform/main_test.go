package main

import (
	"context"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gin-gonic/gin"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/config"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/memory"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/repository"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/indexer"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/keys"
)

func init() { gin.SetMode(gin.TestMode) }

// Concurrent requests during a router swap must see one complete engine's response
func TestRouterHandlerSwapIsAtomic(t *testing.T) {
	h := &routerHandler{}
	r1 := gin.New()
	r1.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "v1") })
	h.set(r1)

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "v1" {
		t.Fatalf("before swap: status=%d body=%q", w.Code, w.Body.String())
	}

	r2 := gin.New()
	r2.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "v2") })
	h.set(r2)

	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "v2" {
		t.Fatalf("after swap: status=%d body=%q", w.Code, w.Body.String())
	}
}

// fakeKeyProvider is a minimal keys.Provider test double that counts Close calls
type fakeKeyProvider struct {
	mu     sync.Mutex
	closed int
}

func (f *fakeKeyProvider) Address(ctx context.Context) (common.Address, error) {
	return common.Address{}, nil
}
func (f *fakeKeyProvider) SignTx(ctx context.Context, tx *types.Transaction, chainID *big.Int) (*types.Transaction, error) {
	return tx, nil
}
func (f *fakeKeyProvider) Reload(ctx context.Context) error { return nil }
func (f *fakeKeyProvider) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return nil
}

var _ keys.Provider = (*fakeKeyProvider)(nil)

// Registry cleanup closes providers from both initial wiring and later rebuilds
func TestProviderRegistryTracksAllGenerations(t *testing.T) {
	reg := &providerRegistry{}
	gen1 := &fakeKeyProvider{}
	gen2 := &fakeKeyProvider{}
	reg.add(nil) // no-op sanity: adding an empty/nil slice must not panic
	reg.add([]keys.Provider{gen1})
	reg.add([]keys.Provider{gen2})

	reg.closeAll()
	if gen1.closed != 1 {
		t.Errorf("gen1.closed = %d, want 1", gen1.closed)
	}
	if gen2.closed != 1 {
		t.Errorf("gen2.closed = %d, want 1", gen2.closed)
	}
}

// Read deployed addresses and auditor from the Project record
func TestAddressesFromProject(t *testing.T) {
	p := &models.Project{
		Addresses: models.Addresses{
			Token:            "0xT001",
			Compliance:       "0xC001",
			SupplyController: "0xS001",
			Vault:            "0xV001",
			RedemptionEscrow: "0xE001",
			Strategy:         "0xST01",
			QuoteToken:       "0xQ001",
		},
		Auditor: "0xAUD1",
	}
	gotAddrs, gotAuditor := addressesFromProject(p)
	if gotAddrs != p.Addresses {
		t.Errorf("addresses = %+v, want %+v", gotAddrs, p.Addresses)
	}
	if gotAuditor != p.Auditor {
		t.Errorf("auditor = %q, want %q", gotAuditor, p.Auditor)
	}
}

// Missing or inactive projects disable address-dependent services; watchProject wires
// them once Active
func TestLoadProjectAddressesOnlyWhenActive(t *testing.T) {
	ctx := context.Background()

	// No record at all: zero set
	repos := memory.New()
	if addrs, auditor := loadProjectAddresses(ctx, repos); addrs != (models.Addresses{}) || auditor != "" {
		t.Fatalf("no project: got addrs=%+v auditor=%q, want zero", addrs, auditor)
	}

	// Computed addresses remain gated until the project becomes Active
	full := models.Addresses{
		Token:            "0xT001",
		Compliance:       "0xC001",
		SupplyController: "0xS001",
		Vault:            "0xV001",
		RedemptionEscrow: "0xE001",
		Strategy:         "0xST01",
		QuoteToken:       "0xQ001",
	}
	repos = memory.New()
	if err := repos.Projects.Upsert(ctx, &models.Project{Status: models.ProjectStatusDeploying, Addresses: full, Auditor: "0xAUD1"}); err != nil {
		t.Fatal(err)
	}
	if addrs, _ := loadProjectAddresses(ctx, repos); addrs != (models.Addresses{}) {
		t.Fatalf("deploying project: got addrs=%+v, want zero (gated until Active)", addrs)
	}

	// Active project: full set + auditor
	repos = memory.New()
	if err := repos.Projects.Upsert(ctx, &models.Project{Status: models.ProjectStatusActive, Addresses: full, Auditor: "0xAUD1"}); err != nil {
		t.Fatal(err)
	}
	addrs, auditor := loadProjectAddresses(ctx, repos)
	if addrs != full {
		t.Errorf("active project: addrs = %+v, want %+v", addrs, full)
	}
	if auditor != "0xAUD1" {
		t.Errorf("active project: auditor = %q, want 0xAUD1", auditor)
	}
}

// Missing and normal checkpoints are safe; ReconciliationRequired gates readiness and
// dependent ticks
func TestIndexerUnsafe(t *testing.T) {
	repos := memory.New()
	ctx := context.Background()
	const chainID = 31337

	unsafe, err := indexerUnsafe(ctx, repos, chainID)
	if err != nil {
		t.Fatalf("no checkpoint yet: %v", err)
	}
	if unsafe {
		t.Fatal("expected NOT unsafe with no checkpoint yet")
	}

	if err := repos.IndexerCheckpoints.Set(ctx, &models.IndexerCheckpoint{
		ChainID:       chainID,
		Address:       indexer.CheckpointAddress,
		LastBlock:     100,
		LastBlockHash: "0xabc",
	}); err != nil {
		t.Fatal(err)
	}
	unsafe, err = indexerUnsafe(ctx, repos, chainID)
	if err != nil {
		t.Fatal(err)
	}
	if unsafe {
		t.Fatal("expected NOT unsafe for a normal checkpoint")
	}

	if err := repos.IndexerCheckpoints.Set(ctx, &models.IndexerCheckpoint{
		ChainID:                chainID,
		Address:                indexer.CheckpointAddress,
		LastBlock:              100,
		LastBlockHash:          "0xabc",
		ReconciliationRequired: true,
	}); err != nil {
		t.Fatal(err)
	}
	unsafe, err = indexerUnsafe(ctx, repos, chainID)
	if err != nil {
		t.Fatal(err)
	}
	if !unsafe {
		t.Fatal("expected unsafe once ReconciliationRequired is set")
	}
}

// countingCheckpoints counts every Get so a test can tell how often the ticker checked safety
type countingCheckpoints struct {
	repository.IndexerCheckpointRepository
	gets atomic.Int32
}

func (c *countingCheckpoints) Get(ctx context.Context, chainID int64, address string) (*models.IndexerCheckpoint, error) {
	c.gets.Add(1)
	return c.IndexerCheckpointRepository.Get(ctx, chainID, address)
}

// Skip fn while ReconciliationRequired, then resume; synctest advances ticks without real waits
func TestRunIndexDependentTickerSkipsWhileUnsafe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const chainID = 31337
		const interval = time.Second
		repos := memory.New()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		unsafeCP := &models.IndexerCheckpoint{
			ChainID:                chainID,
			Address:                indexer.CheckpointAddress,
			LastBlock:              100,
			LastBlockHash:          "0xabc",
			ReconciliationRequired: true,
		}
		if err := repos.IndexerCheckpoints.Set(ctx, unsafeCP); err != nil {
			t.Fatal(err)
		}
		checks := &countingCheckpoints{IndexerCheckpointRepository: repos.IndexerCheckpoints}
		repos.IndexerCheckpoints = checks

		var calls atomic.Int32
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			runIndexDependentTicker(ctx, repos, config.Config{ChainID: chainID}, interval, "test", func(context.Context) error {
				calls.Add(1)
				return nil
			})
		}()

		// three ticks while unsafe: each checks safety, none runs fn
		time.Sleep(3*interval + interval/2)
		synctest.Wait()
		if got := checks.gets.Load(); got != 3 {
			t.Fatalf("safety checks after 3 ticks = %d, want 3", got)
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("fn called %d times while unsafe, want 0", got)
		}

		safeCP := *unsafeCP
		safeCP.ReconciliationRequired = false
		if err := repos.IndexerCheckpoints.Set(ctx, &safeCP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(interval)
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("fn calls after one safe tick = %d, want 1", got)
		}

		cancel()
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("the ticker did not stop after its context was cancelled")
		}
	})
}

// A held name/chain lease blocks another replica; release allows the next tick to
// acquire, run fn and release
func TestRunAsReconcilerLeaderSerializesConcurrentReplicas(t *testing.T) {
	repos := memory.New()
	ctx := context.Background()
	cfg := config.Config{ChainID: 31337}

	token, ok, err := repos.NonceLeases.Acquire(ctx, "reconciler:test/leader:31337", "other-replica", time.Minute)
	if err != nil || !ok {
		t.Fatalf("simulated other replica failed to acquire: ok=%v err=%v", ok, err)
	}

	var calls int
	runAsReconcilerLeader(ctx, repos, cfg, "test/leader", func(context.Context) { calls++ })
	if calls != 0 {
		t.Fatalf("expected fn NOT to run while another replica holds the lease, got %d calls", calls)
	}

	if err := repos.NonceLeases.Release(ctx, "reconciler:test/leader:31337", "other-replica", token); err != nil {
		t.Fatal(err)
	}

	runAsReconcilerLeader(ctx, repos, cfg, "test/leader", func(context.Context) { calls++ })
	if calls != 1 {
		t.Fatalf("expected fn to run once the lease is free, got %d calls", calls)
	}

	// Returning from fn releases the lease for the next tick
	_, ok, err = repos.NonceLeases.Acquire(ctx, "reconciler:test/leader:31337", "other-replica", time.Minute)
	if err != nil || !ok {
		t.Fatalf("expected the lease to be free again after runAsReconcilerLeader returned: ok=%v err=%v", ok, err)
	}
}

// A pass longer than the lease keeps it; losing the lease ends the pass
func TestRunAsReconcilerLeaderRenewsLease(t *testing.T) {
	const key = "reconciler:test/long:31337"
	cfg := config.Config{ChainID: 31337}
	acquire := func(t *testing.T, repos *repository.Repositories) bool {
		t.Helper()
		_, ok, err := repos.NonceLeases.Acquire(t.Context(), key, "other-replica", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	t.Run("kept", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			repos := memory.New()
			runAsReconcilerLeader(t.Context(), repos, cfg, "test/long", func(ctx context.Context) {
				for i := 0; i < 5; i++ {
					time.Sleep(reconcilerLeaseTTL)
					if ctx.Err() != nil {
						t.Fatal("the pass was stopped although it held the lease")
					}
					if acquire(t, repos) {
						t.Fatal("another replica took the lease during the pass")
					}
				}
			})
			if !acquire(t, repos) {
				t.Error("the lease is still held after the pass")
			}
		})
	})

	t.Run("lost", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			repos := memory.New()
			repos.NonceLeases = lostLeases{repos.NonceLeases}
			runAsReconcilerLeader(t.Context(), repos, cfg, "test/long", func(ctx context.Context) {
				select {
				case <-ctx.Done():
				case <-time.After(reconcilerLeaseTTL):
					t.Error("the pass went on after the lease was lost")
				}
			})
		})
	})
}

// lostLeases answers every renewal as if another replica had taken the lease over
type lostLeases struct {
	repository.NonceLeaseRepository
}

func (lostLeases) Renew(context.Context, string, string, uint64, time.Duration) (bool, error) {
	return false, nil
}

func TestCachedCheckReusesResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		failing := errors.New("chain: down")
		check := cachedCheck(func(ctx context.Context) error {
			calls++
			if _, ok := ctx.Deadline(); !ok {
				t.Error("the check has no time limit")
			}
			if calls == 1 {
				return failing
			}
			return nil
		})
		for i := 0; i < 5; i++ {
			if err := check(); !errors.Is(err, failing) {
				t.Fatalf("check %d = %v, want the first result", i, err)
			}
		}
		time.Sleep(readyCheckTTL)
		if err := check(); err != nil || calls != 2 {
			t.Fatalf("after the TTL: error %v, %d calls, want nil and 2", err, calls)
		}
	})
}

// Watch Security.Strategy after Vault.setStrategy, including on restart; retain
// Addresses.Strategy as the deployment baseline
func TestAddressesFromProjectPrefersLiveStrategy(t *testing.T) {
	p := &models.Project{
		Addresses: models.Addresses{Token: "0xT001", Vault: "0xV001", Strategy: "0xST01"},
		Auditor:   "0xAUD1",
	}

	// No projection yet (or no swap recorded): the baseline stands
	if got, _ := addressesFromProject(p); got.Strategy != "0xST01" {
		t.Errorf("strategy = %q with no projection, want the deploy baseline 0xST01", got.Strategy)
	}
	p.Security = &models.SecurityState{}
	if got, _ := addressesFromProject(p); got.Strategy != "0xST01" {
		t.Errorf("strategy = %q with an empty projection, want the deploy baseline 0xST01", got.Strategy)
	}

	// A swap recorded by the projector wins, and nothing else moves
	p.Security.Strategy = "0xST02"
	got, auditor := addressesFromProject(p)
	if got.Strategy != "0xST02" {
		t.Errorf("strategy = %q after a swap, want the live 0xST02", got.Strategy)
	}
	if got.Vault != "0xV001" || got.Token != "0xT001" || auditor != "0xAUD1" {
		t.Errorf("unrelated wiring changed: %+v auditor=%q", got, auditor)
	}
}
