// Command reindex deletes chain_events for stored child addresses, the chain's shared
// indexer checkpoint/hash history, purchases, purchase_orders, redemption_requests and the
// rwa-v3 income read models (income_distributions, income_claims). Factory events, Asset Profiles,
// prepared income snapshots (income_preparations), investor OwnershipVerified flags,
// audit logs and idempotency records remain.
//
// Deployments indexed before RWAToken Transfer logs were stored need one reindex before
// POST /api/v1/income/distributions can prepare snapshots.
//
// Stop the platform first; it rebuilds the data after it starts again, reindex does not
// scan. Use server/ops/reindex_rehearsal.sh for before/after counts or internal/indexer's
// TestReindexRehearsalReconstructsIdenticalReadModel for a fake-chain check.
//
// Usage: go run ./cmd/reindex --config <path> [--yes]
//
// Reads platform's YAML config and requires confirmation unless --yes is set.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/config"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/mongodb"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/indexer"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func main() {
	yes := flag.Bool("yes", false, "skip the interactive confirmation prompt (scripted use)")
	configPath := flag.String("config", "", "path to the YAML configuration file (required)")
	flag.Parse()

	if *configPath == "" {
		log.Fatalf("reindex: --config <path> is required")
	}
	cfg, err := config.LoadFile(*configPath)
	if err != nil {
		log.Fatalf("reindex: config: %v", err)
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelConnect()

	client, err := dal.Connect(connectCtx, cfg.MongoURI)
	if err != nil {
		log.Fatalf("reindex: connecting to MongoDB: %v", err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database(cfg.MongoDB)
	repos := mongodb.New(db)

	p, err := repos.Projects.Get(connectCtx)
	if err != nil {
		log.Fatalf("reindex: loading project record (contract addresses come from the database, not config): %v", err)
	}
	addresses := rescanned(p)

	fmt.Println("=== reindex rehearsal ===")
	fmt.Printf("chainId=%d mongoDb=%s\n", cfg.ChainID, cfg.MongoDB)
	for role, addr := range addresses {
		fmt.Printf("  %-16s %s\n", role, addr)
	}
	fmt.Println("This will DROP chain_events, indexer_checkpoints, purchases, purchase_orders,")
	fmt.Println("redemption_requests, income_distributions and income_claims. The platform server rebuilds")
	fmt.Println("them from the chain. Stop it now and start it when this command is done: until the rebuild")
	fmt.Println("ends it would show incomplete data. Asset profiles, investor ownership flags, and audit")
	fmt.Println("logs are NOT touched.")

	if !*yes {
		fmt.Print("\nType \"yes\" to proceed: ")
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		if strings.TrimSpace(line) != "yes" {
			fmt.Println("aborted.")
			os.Exit(1)
		}
	}

	// Starts after the answer: large collections take minutes to delete
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	before := snapshotCounts(ctx, db)
	fmt.Printf("\nbefore: %+v\n", before)

	// Discard block-hash history alongside the checkpoint for the rescan
	resetCheckpoint := func() {
		if _, err := db.Collection("indexer_checkpoints").DeleteMany(ctx, bson.M{"chainId": cfg.ChainID, "address": indexer.CheckpointAddress}); err != nil {
			log.Fatalf("reindex: resetting indexer checkpoint: %v", err)
		}
		if _, err := db.Collection("indexer_block_hashes").DeleteMany(ctx, bson.M{"chainId": cfg.ChainID}); err != nil {
			log.Fatalf("reindex: resetting indexer block hash history: %v", err)
		}
	}
	// First, so that an interrupted run still leads to a full rescan
	resetCheckpoint()
	for role, addr := range addresses {
		if addr == "" {
			continue
		}
		n, err := repos.ChainEvents.DeleteFromBlock(ctx, cfg.ChainID, addr, 0)
		if err != nil {
			log.Fatalf("reindex: dropping chain_events for %s (%s): %v", role, addr, err)
		}
		fmt.Printf("dropped %d chain_events for %s (%s)\n", n, role, addr)
	}
	if err := repos.Purchases.DeleteAll(ctx); err != nil {
		log.Fatalf("reindex: dropping purchases: %v", err)
	}
	if err := repos.PurchaseOrders.DeleteAll(ctx); err != nil {
		log.Fatalf("reindex: dropping purchase_orders: %v", err)
	}
	if err := repos.RedemptionRequests.DeleteAll(ctx); err != nil {
		log.Fatalf("reindex: dropping redemption_requests: %v", err)
	}
	// Income read models are derived from events; prepared snapshots are not and stay
	for _, coll := range []string{"income_distributions", "income_claims"} {
		if _, err := db.Collection(coll).DeleteMany(ctx, bson.M{}); err != nil {
			log.Fatalf("reindex: dropping %s: %v", coll, err)
		}
	}

	// Again, because a platform left running has saved a new checkpoint past the deleted events
	resetCheckpoint()

	fmt.Println("\nDone. Read models are empty. Start the platform server: it re-scans the chain from")
	fmt.Println("the configured start block and rebuilds them.")
}

// rescanned returns the addresses whose events the platform reads again. Events of the factory
// and of replaced strategies stay: the platform scans only the current strategy.
func rescanned(p *models.Project) map[string]string {
	strategy := p.Addresses.Strategy
	if p.Security != nil && p.Security.Strategy != "" {
		strategy = p.Security.Strategy
	}
	return map[string]string{
		"token":             p.Addresses.Token,
		"compliance":        p.Addresses.Compliance,
		"supplyController":  p.Addresses.SupplyController,
		"vault":             p.Addresses.Vault,
		"redemptionEscrow":  p.Addresses.RedemptionEscrow,
		"strategy":          strategy,
		"incomeDistributor": p.Addresses.IncomeDistributor,
	}
}

// snapshotCounts reads current collection counts, using -1 on errors; the external
// rehearsal script polls before/after counts while platform rebuilds
func snapshotCounts(ctx context.Context, db *mongo.Database) map[string]int64 {
	counts := map[string]int64{}
	for _, coll := range []string{"chain_events", "purchases", "purchase_orders", "redemption_requests", "income_distributions", "income_claims"} {
		n, err := db.Collection(coll).CountDocuments(ctx, bson.M{})
		if err != nil {
			counts[coll] = -1
			continue
		}
		counts[coll] = n
	}
	return counts
}
