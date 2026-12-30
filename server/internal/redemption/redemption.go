// Package redemption reads request state derived only from indexed events
// (projector.go). Clients quote via RedemptionEscrow.previewRedeem; investor wallets
// submit request/claim/cancel, treasurers fund and redemption managers reject, subject
// to contract role checks. This package builds or submits none of these transactions.
package redemption

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/bindings"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/blockchain"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/repository"
)

// Service reads redemption requests and live compliance/preview state
type Service struct {
	client         blockchain.Client
	escrow         bindings.RedemptionEscrow
	escrowAddr     common.Address
	repo           repository.RedemptionRequestRepository
	registry       bindings.ComplianceRegistry
	complianceAddr common.Address

	allowedMu sync.Mutex
	allowed   map[common.Address]allowedResult
}

// The public request list reads isAllowed for every row, so results are reused for a moment
const (
	allowedTTL     = 5 * time.Second
	maxAllowedRows = 10_000
)

type allowedResult struct {
	allowed bool
	readAt  time.Time
}

// New constructs a Service; zero complianceAddr makes IsBeneficiaryAllowed return false
// without a chain call
func New(client blockchain.Client, escrowAddr common.Address, repo repository.RedemptionRequestRepository, complianceAddr common.Address) *Service {
	return &Service{
		client:         client,
		escrow:         bindings.NewRedemptionEscrow(),
		escrowAddr:     escrowAddr,
		repo:           repo,
		registry:       bindings.NewComplianceRegistry(),
		complianceAddr: complianceAddr,
		allowed:        map[common.Address]allowedResult{},
	}
}

// IsBeneficiaryAllowed reads ComplianceRegistry.isAllowed(address), at most allowedTTL old,
// for api Schemas.Redemption.beneficiaryAllowed, not eligibility at request time. Funding
// independently rechecks eligibility on execution.
func (s *Service) IsBeneficiaryAllowed(ctx context.Context, address common.Address) (bool, error) {
	if s.complianceAddr == (common.Address{}) {
		return false, nil
	}
	s.allowedMu.Lock()
	known, ok := s.allowed[address]
	s.allowedMu.Unlock()
	if ok && time.Since(known.readAt) < allowedTTL {
		return known.allowed, nil
	}
	data, err := s.registry.PackIsAllowed(address)
	if err != nil {
		return false, err
	}
	out, err := blockchain.Call(ctx, s.client, s.complianceAddr, data)
	if err != nil {
		return false, fmt.Errorf("redemption: ComplianceRegistry.isAllowed: %w", err)
	}
	allowed, err := s.registry.UnpackIsAllowed(out)
	if err != nil {
		return false, err
	}
	s.allowedMu.Lock()
	defer s.allowedMu.Unlock()
	if len(s.allowed) >= maxAllowedRows {
		clear(s.allowed)
	}
	s.allowed[address] = allowedResult{allowed: allowed, readAt: time.Now()}
	return allowed, nil
}

// List returns all requests matching status (empty means all); API pagination uses
// ListPage
func (s *Service) List(ctx context.Context, status string) ([]*models.RedemptionRequest, error) {
	return s.repo.List(ctx, status)
}

// ListPage uses keyset pagination by newest CreatedAt, with optional status and
// case-insensitive beneficiary address filters. Empty cursor starts the first page;
// empty address disables that filter (see
// repository.RedemptionRequestRepository.ListPage).
func (s *Service) ListPage(ctx context.Context, status, address, cursor string, limit int) ([]*models.RedemptionRequest, string, error) {
	return s.repo.ListPage(ctx, status, address, cursor, limit)
}

// Get returns one redemption request by ID
func (s *Service) Get(ctx context.Context, id string) (*models.RedemptionRequest, error) {
	return s.repo.Get(ctx, id)
}

// Confirmations returns currentBlock - FundedAtBlock for Funded requests with a nonzero
// funding block no later than currentBlock, otherwise 0. currentBlock usually comes
// from the indexer checkpoint.
func Confirmations(r *models.RedemptionRequest, currentBlock uint64) uint64 {
	if r.Status != models.RedemptionFunded || r.FundedAtBlock == 0 || currentBlock < r.FundedAtBlock {
		return 0
	}
	return currentBlock - r.FundedAtBlock
}

// Claimable implements api Schemas.Redemption's `claimable` field: true only
// when the status is Funded and Confirmations is at least finalityConfirmations
func Claimable(r *models.RedemptionRequest, currentBlock, finalityConfirmations uint64) bool {
	return r.Status == models.RedemptionFunded && Confirmations(r, currentBlock) >= finalityConfirmations
}
