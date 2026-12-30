package assets

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/auditpkg"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/memory"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/eip712"
	"github.com/devlab-rwa/rwa-platform-evm/server/internal/ipfs"
)

type stubIPFS struct{ calls int }

func (s *stubIPFS) AddRaw(ctx context.Context, data []byte) (string, error) {
	s.calls++
	return "bafkstub", nil
}

// stubDurabilityIPFS also implements Publish, keyed by record id, which
// CreateRecord uses when available
type stubDurabilityIPFS struct {
	stubIPFS
	published map[string]bool
}

func (s *stubDurabilityIPFS) Publish(ctx context.Context, id string, data []byte) (string, error) {
	s.calls++
	return "bafkstub", nil
}

func newTestService(t *testing.T, auditorKey *ecdsa.PrivateKey, controllerAddr, vaultAddr common.Address) (*RecordService, *memory.AssetRecordRepository) {
	t.Helper()
	records := memory.NewAssetRecordRepository()
	packages := memory.NewAuditPackageRepository()
	attestations := memory.NewAttestationRepository()
	domainCfg := eip712.Domain{
		Name:              "RWA-Supply-Attestation",
		Version:           "1",
		ChainID:           big.NewInt(31337),
		VerifyingContract: controllerAddr,
	}
	auditor := crypto.PubkeyToAddress(auditorKey.PublicKey)
	svc := NewRecordService(records, packages, attestations, &stubIPFS{}, controllerAddr, vaultAddr, domainCfg, auditor)
	return svc, records
}

func TestCreateRecordPersistsPendingRecord(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, records := newTestService(t, auditorKey, common.Address{}, common.Address{})

	req := CreateRecordRequest{
		RecordID: "GOLD-BAR-99",
		Asset:    json.RawMessage(`{"serialNumber":"99","weightGrams":"500","purity":"999.9"}`),
		Amount:   "500000000000000000000",
	}
	rec, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req)
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	if rec.Status != "Pending" {
		t.Errorf("Status = %s, want Pending", rec.Status)
	}
	if rec.RecordKey == "" || rec.MetadataDigest == "" || rec.Nonce == "" {
		t.Errorf("expected recordKey/metadataDigest/nonce to be populated: %+v", rec)
	}
	// shared/eip712/types.md: recordKey = keccak256(bytes(recordId))
	if want := crypto.Keccak256Hash([]byte("GOLD-BAR-99")).Hex(); rec.RecordKey != want {
		t.Errorf("RecordKey = %s, want keccak256(recordId) %s", rec.RecordKey, want)
	}
	if rec.Amount != req.Amount || rec.ProjectID != profile.ProjectID {
		t.Errorf("amount/projectId = %s/%s, want %s/%s", rec.Amount, rec.ProjectID, req.Amount, profile.ProjectID)
	}
	if rec.ValidUntil <= time.Now().Unix() {
		t.Errorf("ValidUntil = %d, want a future expiry", rec.ValidUntil)
	}

	stored, err := records.Get(context.Background(), "GOLD-BAR-99")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.RecordID != rec.RecordID {
		t.Errorf("stored mismatch")
	}
}

// TestBuildPackageDeterministicRebuild checks that BuildPackage returns the same
// bytes for the same record state
func TestBuildPackageDeterministicRebuild(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	controllerAddr := common.HexToAddress("0x0000000000000000000000000000000000C0DE")
	vaultAddr := common.HexToAddress("0x0000000000000000000000000000000000FADE")
	svc, _ := newTestService(t, auditorKey, controllerAddr, vaultAddr)

	req := CreateRecordRequest{
		RecordID: "GOLD-BAR-PKG",
		Asset:    json.RawMessage(`{"serialNumber":"1","weightGrams":"100","purity":"999.9"}`),
		Amount:   "100000000000000000000",
	}
	rec, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req)
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}

	first, err := svc.BuildPackage(context.Background(), rec, profile.Digest, profile.Canonical)
	if err != nil {
		t.Fatalf("BuildPackage: %v", err)
	}
	opened, err := auditpkg.OpenPackage(first)
	if err != nil {
		t.Fatalf("OpenPackage: %v", err)
	}
	if opened.Manifest.PrimaryType != "MintAttestation" {
		t.Errorf("PrimaryType = %q", opened.Manifest.PrimaryType)
	}
	second, err := svc.BuildPackage(context.Background(), rec, profile.Digest, profile.Canonical)
	if err != nil {
		t.Fatalf("BuildPackage (rebuild): %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("expected byte-identical package on rebuild for the same record state")
	}
}

func TestReissueRecordRotatesNonceAndExpiryPreservingIdentity(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, records := newTestService(t, auditorKey, common.Address{}, common.Address{})

	req := CreateRecordRequest{
		RecordID: "GOLD-BAR-REISSUE",
		Asset:    json.RawMessage(`{"serialNumber":"7","weightGrams":"100","purity":"999.9"}`),
		Amount:   "100000000000000000000",
	}
	rec, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req)
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	// the attestation window lapsed before the record was minted
	rec.ValidUntil = time.Now().Add(-time.Hour).Unix()
	if err := records.Update(context.Background(), rec); err != nil {
		t.Fatalf("Update: %v", err)
	}
	oldNonce, oldValidUntil := rec.Nonce, rec.ValidUntil

	reissued, err := svc.ReissueRecord(context.Background(), rec.RecordID)
	if err != nil {
		t.Fatalf("ReissueRecord: %v", err)
	}
	if reissued.Nonce == oldNonce {
		t.Error("expected a fresh nonce, got the same one")
	}
	if reissued.ValidUntil <= oldValidUntil || reissued.ValidUntil <= time.Now().Unix() {
		t.Errorf("expected a fresh future validUntil, got %d", reissued.ValidUntil)
	}
	if reissued.RecordID != rec.RecordID || reissued.MetadataDigest != rec.MetadataDigest ||
		reissued.RecordKey != rec.RecordKey || reissued.CID != rec.CID || reissued.Amount != rec.Amount {
		t.Errorf("reissue changed immutable identity: %+v vs %+v", reissued, rec)
	}
	if reissued.Status != models.RecordStatusPending {
		t.Errorf("Status = %s, want Pending", reissued.Status)
	}
	stored, err := records.Get(context.Background(), rec.RecordID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.Nonce != reissued.Nonce {
		t.Error("reissued nonce was not persisted")
	}
}

func TestReissueRecordRejectsNonPending(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, records := newTestService(t, auditorKey, common.Address{}, common.Address{})

	req := CreateRecordRequest{
		RecordID: "GOLD-BAR-SIGNED",
		Asset:    json.RawMessage(`{"serialNumber":"8","weightGrams":"100","purity":"999.9"}`),
		Amount:   "100000000000000000000",
	}
	rec, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req)
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	rec.Status = models.RecordStatusMinted
	if err := records.Update(context.Background(), rec); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := svc.ReissueRecord(context.Background(), rec.RecordID); !errors.Is(err, ErrRecordNotReissuable) {
		t.Errorf("ReissueRecord on Minted = %v, want ErrRecordNotReissuable", err)
	}

	if _, err := svc.ReissueRecord(context.Background(), "NO-SUCH-RECORD"); !errors.Is(err, ErrRecordNotFound) {
		t.Errorf("ReissueRecord on missing = %v, want ErrRecordNotFound", err)
	}
}

func TestCreateRecordRejectsInvalidAsset(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, _ := newTestService(t, auditorKey, common.Address{}, common.Address{})

	req := CreateRecordRequest{
		RecordID: "BAD-1",
		Asset:    json.RawMessage(`{"serialNumber":"1"}`),
		Amount:   "1000",
	}
	if _, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req); err == nil {
		t.Fatal("expected error for asset missing required fields")
	}
}

func mustProfileAndDigest(t *testing.T) ([32]byte, *Profile) {
	t.Helper()
	result, profile := ValidateProfile([]byte(goldGramProfile))
	if !result.Valid {
		t.Fatalf("profile fixture invalid: %v", result.Errors)
	}
	return profile.Digest, profile
}

// TestCreateRecordReservesRecordBeforePublish checks that a duplicate RecordID, even
// with different metadata, fails before Publish and preserves the original publication
// row
func TestCreateRecordReservesRecordBeforePublish(t *testing.T) {
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	auditor := crypto.PubkeyToAddress(auditorKey.PublicKey)
	controllerAddr := common.HexToAddress("0x0000000000000000000000000000000000C0DE")
	vaultAddr := common.HexToAddress("0x0000000000000000000000000000000000FADE")

	records := memory.NewAssetRecordRepository()
	packages := memory.NewAuditPackageRepository()
	attestations := memory.NewAttestationRepository()
	domainCfg := eip712.Domain{Name: "RWA-Supply-Attestation", Version: "1", ChainID: big.NewInt(31337), VerifyingContract: controllerAddr}
	ipfsStub := &stubDurabilityIPFS{published: map[string]bool{}}
	svc := NewRecordService(records, packages, attestations, ipfsStub, controllerAddr, vaultAddr, domainCfg, auditor)

	req1 := CreateRecordRequest{RecordID: "DUP-1", Asset: json.RawMessage(`{"serialNumber":"1","weightGrams":"1","purity":"999"}`), Amount: "1"}
	if _, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req1); err != nil {
		t.Fatal(err)
	}
	if ipfsStub.calls != 1 {
		t.Fatalf("expected exactly one publish for the first create, got %d", ipfsStub.calls)
	}

	req2 := CreateRecordRequest{RecordID: "DUP-1", Asset: json.RawMessage(`{"serialNumber":"2","weightGrams":"2","purity":"999"}`), Amount: "1"}
	if _, err := svc.CreateRecord(context.Background(), profile, profile.ProjectID, req2); err == nil {
		t.Fatal("expected duplicate create to be rejected at record reservation")
	}
	if ipfsStub.calls != 1 {
		t.Fatalf("publish must NOT run for a duplicate create; call count = %d", ipfsStub.calls)
	}
}

// flakyIPFS refuses content while down
type flakyIPFS struct {
	*ipfs.FakeClient
	down bool
}

func (f *flakyIPFS) AddRaw(ctx context.Context, data []byte) (string, error) {
	if f.down {
		return "", errors.New("connection refused")
	}
	return f.FakeClient.AddRaw(ctx, data)
}

// A record stored while IPFS was down cannot be packaged until its metadata is published
func TestBuildPackagePublishesWhatCreateCouldNot(t *testing.T) {
	ctx := context.Background()
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, records := newTestService(t, auditorKey, common.HexToAddress("0xC0DE"), common.HexToAddress("0xFADE"))
	node := &flakyIPFS{FakeClient: ipfs.NewFakeClient(), down: true}
	backup := ipfs.Destination{Name: "backup", Client: &flakyIPFS{FakeClient: ipfs.NewFakeClient(), down: true}}
	publications := ipfs.NewReplicationManager(node, []ipfs.Destination{backup}, 1, memory.NewPublicationRepository())
	svc.ipfs = publications

	req := CreateRecordRequest{RecordID: "BAR-IPFS", Asset: json.RawMessage(`{"serialNumber":"1","weightGrams":"1","purity":"999"}`), Amount: "1"}
	if _, err := svc.CreateRecord(ctx, profile, profile.ProjectID, req); !errors.Is(err, ErrMetadataNotPublished) {
		t.Fatalf("CreateRecord with IPFS down: %v, want ErrMetadataNotPublished", err)
	}
	rec, err := records.Get(ctx, "BAR-IPFS")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BuildPackage(ctx, rec, profile.Digest, profile.Canonical); !errors.Is(err, ErrMetadataNotPublished) {
		t.Fatalf("BuildPackage with IPFS down: %v, want ErrMetadataNotPublished", err)
	}

	node.down = false
	if _, err := svc.BuildPackage(ctx, rec, profile.Digest, profile.Canonical); err != nil {
		t.Fatalf("BuildPackage with only the backup down: %v", err)
	}
	if done, err := publications.IsPublished(ctx, rec.RecordID, rec.CID); err != nil || !done {
		t.Fatalf("the metadata is not published: %v, %v", done, err)
	}
	// Published once, the package no longer depends on the node
	node.down = true
	if _, err := svc.BuildPackage(ctx, rec, profile.Digest, profile.Canonical); err != nil {
		t.Fatalf("BuildPackage after publication: %v", err)
	}
}

// A single node without backups has no publication records, so its failure must not hide a
// package whose metadata was published before
func TestBuildPackageWithoutPublicationRecords(t *testing.T) {
	ctx := context.Background()
	_, profile := mustProfileAndDigest(t)
	auditorKey, _ := crypto.GenerateKey()
	svc, records := newTestService(t, auditorKey, common.HexToAddress("0xC0DE"), common.HexToAddress("0xFADE"))
	node := &flakyIPFS{FakeClient: ipfs.NewFakeClient()}
	svc.ipfs = node
	req := CreateRecordRequest{RecordID: "BAR-ONE", Asset: json.RawMessage(`{"serialNumber":"1","weightGrams":"1","purity":"999"}`), Amount: "1"}
	if _, err := svc.CreateRecord(ctx, profile, profile.ProjectID, req); err != nil {
		t.Fatal(err)
	}
	rec, err := records.Get(ctx, "BAR-ONE")
	if err != nil {
		t.Fatal(err)
	}
	node.down = true
	if _, err := svc.BuildPackage(ctx, rec, profile.Digest, profile.Canonical); err != nil {
		t.Errorf("BuildPackage with the node down: %v", err)
	}
	req.RecordID = "BAR-TWO"
	if _, err := svc.CreateRecord(ctx, profile, profile.ProjectID, req); !errors.Is(err, ErrMetadataNotPublished) {
		t.Errorf("CreateRecord with the node down: %v, want ErrMetadataNotPublished", err)
	}
}

// After a mint the package must stay the one the auditor signed, whoever is the auditor now
func TestBuildPackageKeepsSignedAuditor(t *testing.T) {
	for _, status := range []models.RecordStatus{models.RecordStatusSigned, models.RecordStatusMinted} {
		t.Run(string(status), func(t *testing.T) {
			ctx := context.Background()
			_, profile := mustProfileAndDigest(t)
			auditorKey, _ := crypto.GenerateKey()
			svc, _ := newTestService(t, auditorKey, common.HexToAddress("0xC0DE"), common.HexToAddress("0xFADE"))
			req := CreateRecordRequest{RecordID: "BAR-OLD", Asset: json.RawMessage(`{"serialNumber":"1","weightGrams":"1","purity":"999"}`), Amount: "1"}
			rec, err := svc.CreateRecord(ctx, profile, profile.ProjectID, req)
			if err != nil {
				t.Fatal(err)
			}
			build := func() []byte {
				t.Helper()
				zip, err := svc.BuildPackage(ctx, rec, profile.Digest, profile.Canonical)
				if err != nil {
					t.Fatal(err)
				}
				return zip
			}
			signed := build()
			row, err := svc.packages.Get(ctx, rec.RecordID)
			if err != nil {
				t.Fatal(err)
			}

			svc.SetAuditor(common.HexToAddress("0xA0D1"))
			rec.Status = status
			if !bytes.Equal(build(), signed) {
				t.Error("the package changed with the auditor")
			}
			if after, err := svc.packages.Get(ctx, rec.RecordID); err != nil || *after != *row {
				t.Errorf("the stored row changed: %+v, %v, want %+v", after, err, row)
			}

			rec.Status = models.RecordStatusPending
			if bytes.Equal(build(), signed) {
				t.Error("a Pending record must be packaged for the current auditor")
			}
		})
	}
}
