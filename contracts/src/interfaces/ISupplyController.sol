// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

/// @title ISupplyController
/// @notice Validates EIP-712 auditor attestations and mints/burns supply.
/// @dev Stable interface; see docs/spec/contracts.md and shared/eip712.
///
/// EIP-712 domain:
///   name:    "RWA-Supply-Attestation"
///   version: "1"
///   chainId: current chain
///   verifyingContract: SupplyController address
interface ISupplyController {
    struct MintAttestation {
        address auditor;
        bytes32 profileDigest;
        bytes32 recordKey;
        bytes32 metadataDigest;
        uint256 amount;
        uint256 nonce;
        uint64 validUntil;
        address vault;
    }

    struct BurnAttestation {
        address auditor;
        bytes32 profileDigest;
        bytes32 operationId;
        bytes32 metadataDigest;
        uint256 amount;
        uint256 nonce;
        uint64 validUntil;
        address vault;
    }

    event Minted(
        bytes32 indexed recordKey,
        bytes32 indexed metadataDigest,
        address indexed vault,
        uint256 amount,
        uint256 nonce,
        address auditor
    );

    event Burned(
        bytes32 indexed operationId,
        bytes32 indexed metadataDigest,
        address indexed vault,
        uint256 amount,
        uint256 nonce,
        address auditor
    );

    event AuditorChanged(address indexed previousAuditor, address indexed newAuditor, address indexed caller);

    event AuditorChangeScheduled(address indexed current, address indexed pending, uint48 effectiveAt);

    event AuditorChangeCancelled(address indexed pending);

    error ProjectPaused();
    error WrongAuditor(address expected, address provided);
    error WrongProfileDigest(bytes32 expected, bytes32 provided);
    error WrongVault(address expected, address provided);
    error AttestationExpired(uint64 validUntil, uint256 nowTs);
    error NonceAlreadyUsed(uint256 nonce);
    error RecordKeyAlreadyUsed(bytes32 recordKey);
    error OperationIdAlreadyUsed(bytes32 operationId);
    error ZeroAmount();
    error InvalidSignature();
    error InsufficientVaultInventory(uint256 amount, uint256 balance);
    error ZeroAddressAuditor();
    error AuditorUnchanged(address auditor);
    error NoPendingAuditorChange();
    error AuditorChangeNotReady(uint48 effectiveAt, uint256 nowTs);

    function mint(MintAttestation calldata attestation, bytes calldata signature) external;

    function burn(BurnAttestation calldata attestation, bytes calldata signature) external;

    /// @notice Announces an auditor change that can be accepted after `auditorChangeDelay`; admin-only
    /// @dev Replaces an already scheduled change and restarts the delay
    function scheduleAuditorChange(address newAuditor) external;

    /// @notice Applies a scheduled auditor change once its delay has passed; callable by anyone
    function acceptAuditorChange() external;

    /// @notice Withdraws a scheduled auditor change; admin-only
    function cancelAuditorChange() external;

    /// @notice Auditor whose signatures mint and burn accept now
    function auditor() external view returns (address);

    /// @notice Seconds between scheduling and accepting an auditor change; fixed at deployment
    function auditorChangeDelay() external view returns (uint48);

    /// @notice Scheduled auditor, or zero when no change is scheduled
    function pendingAuditor() external view returns (address);

    /// @notice Earliest time the scheduled change can be accepted, or zero when none is scheduled
    function pendingAuditorEffectiveAt() external view returns (uint48);

    function profileDigest() external view returns (bytes32);

    function vault() external view returns (address);

    function token() external view returns (address);

    function nonceUsed(uint256 nonce) external view returns (bool);

    function recordKeyUsed(bytes32 recordKey) external view returns (bool);

    function operationIdUsed(bytes32 operationId) external view returns (bool);

    function MINT_ATTESTATION_TYPEHASH() external view returns (bytes32);

    function BURN_ATTESTATION_TYPEHASH() external view returns (bytes32);
}
