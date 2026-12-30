// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {Script, console2} from "forge-std/Script.sol";
import {RWAFactory} from "../src/RWAFactory.sol";
import {ComplianceTokenDeployer} from "../src/factory/ComplianceTokenDeployer.sol";
import {MarketDeployer} from "../src/factory/MarketDeployer.sol";
import {StrategyDeployer} from "../src/factory/StrategyDeployer.sol";
import {SupplyControllerDeployer} from "../src/factory/SupplyControllerDeployer.sol";
import {IncomeDistributorDeployer} from "../src/factory/IncomeDistributorDeployer.sol";
import {RedemptionEscrowDeployer} from "../src/factory/RedemptionEscrowDeployer.sol";
import {IRWAFactory} from "../src/interfaces/IRWAFactory.sol";
import {MockERC20} from "../test/mocks/token/MockERC20.sol";

/// @notice Deploys a project through a new RWAFactory on the `--rpc-url` chain and logs its addresses
///
/// Usage:
///   forge script script/Deploy.s.sol --broadcast --rpc-url http://localhost:8545 -vv
///
/// On a public network add `--slow --skip-simulation --gas-estimate-multiplier 100`, so that the
/// node sets the gas limits. Forge's own limit for factory.deploy() is higher than Ethereum allows
/// for one transaction (EIP-7825), and too low where creating contracts costs more.
///
/// Env overrides configure the project; roles default to the `DEPLOYER_PK` account.
/// `QUOTE_TOKEN` defaults to a new MockERC20("USD Coin", "USDC", 6).
/// Other chains than 31337 have no test defaults: the script names the first variable it misses.
/// `ALLOW_TEST_DEFAULTS=true` brings them back, for a public testnet.
/// Only an absent variable gets its default: an empty or malformed value stops the script before
/// it sends a transaction, and so does a mixed-case address with a wrong EIP-55 checksum.
/// On chain ID 31337, `DEPLOYER_PK` defaults to public Anvil account 0 and
/// `ADMIN_TRANSFER_DELAY` to 0. Elsewhere the key is required and the delay defaults to
/// `PRODUCTION_MIN_ADMIN_TRANSFER_DELAY` (one day). See the guard errors below for
/// missing keys and the explicit zero-delay override.
/// The script accepts at most 30 days for `ADMIN_TRANSFER_DELAY`, since a longer one cannot be shortened soon.
/// `AUDITOR_CHANGE_DELAY` follows the same rules with a seven-day default; the factory caps it at 90 days.
/// @dev Shared deployment logic without `run()`, so Deploy, DeployFactory and E2EFlow can
///      define Forge's default entrypoint independently
abstract contract DeployBase is Script {
    // Anvil's default account 0, also the signer of shared/vectors/mint-eip712.json
    uint256 internal constant ANVIL_ACCT0_PK = 0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80;
    uint256 internal constant ANVIL_CHAIN_ID = 31337;

    // Default delay outside chain ID 31337 when ADMIN_TRANSFER_DELAY is unset;
    // gives operators time to react to an admin transfer initiated with a compromised key
    uint48 internal constant PRODUCTION_MIN_ADMIN_TRANSFER_DELAY = 1 days;

    // The contracts accept any delay, and a mistyped one would block admin transfers for years
    uint48 internal constant MAX_ADMIN_TRANSFER_DELAY = 30 days;

    // Default notice outside chain ID 31337 before a new auditor can take effect
    uint48 internal constant DEFAULT_AUDITOR_CHANGE_DELAY = 7 days;

    /// @dev Missing DEPLOYER_PK is rejected outside chain ID 31337: the fallback key is public
    ///      and would expose every role assigned to its account
    error RefusingAnvilKeyFallbackOnNonAnvilChain(uint256 chainId);

    /// @dev Outside chain ID 31337, a zero delay requires ALLOW_ZERO_ADMIN_TRANSFER_DELAY=true;
    ///      production deployments should retain the two-step admin transfer delay
    error RefusingZeroAdminTransferDelayOnNonAnvilChain(uint256 chainId);

    /// @dev Outside chain ID 31337, a zero delay requires ALLOW_ZERO_AUDITOR_CHANGE_DELAY=true;
    ///      without a delay the admin can appoint its own auditor and mint in one transaction
    error RefusingZeroAuditorChangeDelayOnNonAnvilChain(uint256 chainId);

    /// @dev Rejects env values above the destination field's range before narrowing
    error EnvValueOutOfRange(string name, uint256 value, uint256 max);

    /// @dev Outside chain ID 31337 this variable has no default unless ALLOW_TEST_DEFAULTS=true
    error MissingEnvValue(string name);

    /// @dev The variable is set to an empty string
    error EmptyEnvValue(string name);

    /// @dev The address has mixed case but not the EIP-55 checksum, so a character is probably wrong
    error AddressChecksumMismatch(string name);

    function _deployerPrivateKey() internal view returns (uint256) {
        if (block.chainid == ANVIL_CHAIN_ID) {
            return vm.envOr("DEPLOYER_PK", ANVIL_ACCT0_PK);
        }
        // Require DEPLOYER_PK outside chain ID 31337
        try vm.envUint("DEPLOYER_PK") returns (uint256 pk) {
            return pk;
        } catch {
            revert RefusingAnvilKeyFallbackOnNonAnvilChain(block.chainid);
        }
    }

    function deployAll() internal returns (IRWAFactory.Deployment memory dep, RWAFactory factory, address quoteToken) {
        uint256 deployerPk = _deployerPrivateKey();
        address deployer = vm.addr(deployerPk);

        // Build config field by field to avoid stack-too-deep without --via-ir
        IRWAFactory.ProjectConfig memory config = _readConfig(deployer);
        quoteToken = config.quoteToken;

        vm.startBroadcast(deployerPk);

        if (quoteToken == address(0)) {
            quoteToken = address(new MockERC20("USD Coin", "USDC", 6));
            config.quoteToken = quoteToken;
        }

        // Deploy helpers before the factory; see ComplianceTokenDeployer for the size constraint
        factory = new RWAFactory(
            address(new ComplianceTokenDeployer()),
            address(new MarketDeployer()),
            address(new SupplyControllerDeployer()),
            address(new RedemptionEscrowDeployer()),
            address(new IncomeDistributorDeployer()),
            address(new StrategyDeployer())
        );
        dep = factory.deploy(config);

        vm.stopBroadcast();

        _logDeployment(factory, dep, config);
    }

    function _readConfig(address deployer) private view returns (IRWAFactory.ProjectConfig memory config) {
        config.name = _env("TOKEN_NAME", string("Gold Bar Token"));
        config.symbol = _env("TOKEN_SYMBOL", string("GBT"));
        config.decimals = uint8(_envBounded("TOKEN_DECIMALS", 18, type(uint8).max));
        config.profileDigest = _env("PROFILE_DIGEST", keccak256("e2e-profile"));
        config.projectId = _env("PROJECT_ID", keccak256("e2e-project"));
        config.quoteToken = _env("QUOTE_TOKEN", address(0));
        // STRATEGY_KIND: 0 = Fixed (default), 1 = Oracle; Oracle defaults prices/pricer to zero
        bool oracle = _envBounded("STRATEGY_KIND", 0, 1) == 1;
        _requireProjectValues(oracle);
        config.strategyKind = oracle ? IRWAFactory.StrategyKind.Oracle : IRWAFactory.StrategyKind.Fixed;
        config.purchasePricePerWholeToken = _env("PURCHASE_PRICE", oracle ? uint256(0) : uint256(2_000_000));
        config.redemptionPricePerWholeToken = _env("REDEMPTION_PRICE", oracle ? uint256(0) : uint256(1_950_000));
        config.priceFeed = _env("PRICE_FEED", address(0));
        config.priceMaxAge = uint64(_envBounded("PRICE_MAX_AGE", 0, type(uint64).max));
        config.purchaseSpreadBps = uint16(_envBounded("PURCHASE_SPREAD_BPS", 0, type(uint16).max));
        config.redemptionSpreadBps = uint16(_envBounded("REDEMPTION_SPREAD_BPS", 0, type(uint16).max));
        config.sequencerUptimeFeed = _env("SEQUENCER_UPTIME_FEED", address(0));
        config.sequencerGracePeriod = uint64(_envBounded("SEQUENCER_GRACE_PERIOD", 0, type(uint64).max));
        // Oracle projects must set DEALING_CUTOFF to cover the maximum delay from valuation to publication
        config.dealingCutoff = uint64(_envBounded("DEALING_CUTOFF", 0, type(uint64).max));
        config.minPurchaseQuote = _env("MIN_PURCHASE_QUOTE", uint256(0));
        config.redemptionTimeout = uint64(_envBounded("REDEMPTION_TIMEOUT", 14 days, type(uint64).max));
        // Set PURCHASE_TIMEOUT above DEALING_CUTOFF plus the feed's longest normal update interval
        config.purchaseTimeout = uint64(_envBounded("PURCHASE_TIMEOUT", 7 days, type(uint64).max));
        config.admin = _env("ADMIN", deployer);
        config.auditor = _env("AUDITOR", deployer);
        config.complianceOperator = _env("COMPLIANCE_OPERATOR", deployer);
        config.pricer = _env("PRICER", oracle ? address(0) : deployer);
        config.treasurer = _env("TREASURER", deployer);
        config.redemptionManager = _env("REDEMPTION_MANAGER", deployer);
        config.incomeManager = _env("INCOME_MANAGER", deployer);
        config.treasury = _env("TREASURY", deployer);
        config.adminTransferDelay = _adminTransferDelay();
        config.auditorChangeDelay = _auditorChangeDelay();
    }

    /// @dev A test default on a real chain sells the token for a mock anyone can mint, or makes the
    ///      deployer the auditor. A zero QUOTE_TOKEN also stands for the mock.
    function _requireProjectValues(bool oracle) private view {
        if (block.chainid == ANVIL_CHAIN_ID || _env("ALLOW_TEST_DEFAULTS", false)) return;
        string[10] memory names = [
            "TOKEN_NAME",
            "TOKEN_SYMBOL",
            "PROFILE_DIGEST",
            "PROJECT_ID",
            "QUOTE_TOKEN",
            "ADMIN",
            "AUDITOR",
            "TREASURY",
            "PURCHASE_PRICE",
            "REDEMPTION_PRICE"
        ];
        for (uint256 i = 0; i < (oracle ? 8 : names.length); i++) {
            if (!_isSet(names[i])) revert MissingEnvValue(names[i]);
        }
        if (_env("QUOTE_TOKEN", address(0)) == address(0)) revert MissingEnvValue("QUOTE_TOKEN");
    }

    function _envBounded(string memory name, uint256 defaultValue, uint256 max) private view returns (uint256 value) {
        value = _env(name, defaultValue);
        if (value > max) revert EnvValueOutOfRange(name, value, max);
    }

    /// @dev Used instead of vm.envOr, which also returns the default for a malformed value: a
    ///      mistyped TREASURY would become the deployer. The vm.env* readers revert and name the variable.
    function _env(string memory name, address defaultValue) private view returns (address value) {
        if (!_isSet(name)) return defaultValue;
        value = vm.envAddress(name);
        string memory text = vm.envString(name);
        // vm.contains also accepts the checksummed address without 0x; lower-case ones have no checksum
        if (!vm.contains(vm.toString(value), text) && !vm.contains(vm.toLowercase(text), text)) {
            revert AddressChecksumMismatch(name);
        }
    }

    function _env(string memory name, uint256 defaultValue) private view returns (uint256) {
        return _isSet(name) ? vm.envUint(name) : defaultValue;
    }

    function _env(string memory name, bytes32 defaultValue) private view returns (bytes32) {
        return _isSet(name) ? vm.envBytes32(name) : defaultValue;
    }

    function _env(string memory name, bool defaultValue) private view returns (bool) {
        return _isSet(name) ? vm.envBool(name) : defaultValue;
    }

    function _env(string memory name, string memory defaultValue) private view returns (string memory) {
        return _isSet(name) ? vm.envString(name) : defaultValue;
    }

    /// @dev Virtual because tests cannot remove a variable from the environment
    function _isSet(string memory name) internal view virtual returns (bool) {
        if (!vm.envExists(name)) return false;
        if (bytes(vm.envString(name)).length == 0) revert EmptyEnvValue(name);
        return true;
    }

    /// @dev Applies the chain-dependent delay defaults and explicit zero-delay override documented above
    function _adminTransferDelay() private view returns (uint48) {
        uint256 delay = _envBounded(
            "ADMIN_TRANSFER_DELAY",
            block.chainid == ANVIL_CHAIN_ID ? 0 : PRODUCTION_MIN_ADMIN_TRANSFER_DELAY,
            MAX_ADMIN_TRANSFER_DELAY
        );
        if (block.chainid != ANVIL_CHAIN_ID && delay == 0 && !_env("ALLOW_ZERO_ADMIN_TRANSFER_DELAY", false)) {
            revert RefusingZeroAdminTransferDelayOnNonAnvilChain(block.chainid);
        }
        // forge-lint: disable-next-line(unsafe-typecast)
        return uint48(delay);
    }

    /// @dev _envBounded rejects values above uint48 before narrowing
    function _auditorChangeDelay() private view returns (uint48) {
        uint256 delay = _envBounded(
            "AUDITOR_CHANGE_DELAY", block.chainid == ANVIL_CHAIN_ID ? 0 : DEFAULT_AUDITOR_CHANGE_DELAY, type(uint48).max
        );
        if (block.chainid != ANVIL_CHAIN_ID && delay == 0 && !_env("ALLOW_ZERO_AUDITOR_CHANGE_DELAY", false)) {
            revert RefusingZeroAuditorChangeDelayOnNonAnvilChain(block.chainid);
        }
        // forge-lint: disable-next-line(unsafe-typecast)
        return uint48(delay);
    }

    function _logDeployment(
        RWAFactory factory,
        IRWAFactory.Deployment memory dep,
        IRWAFactory.ProjectConfig memory config
    ) private pure {
        console2.log("=== RWA project deployed ===");
        console2.log("factory           ", address(factory));
        console2.log("token             ", dep.token);
        console2.log("compliance        ", dep.compliance);
        console2.log("supplyController  ", dep.supplyController);
        console2.log("vault             ", dep.vault);
        console2.log("redemptionEscrow  ", dep.redemptionEscrow);
        console2.log("strategy          ", dep.strategy);
        console2.log("incomeDistributor ", dep.incomeDistributor);
        console2.log("quoteToken        ", config.quoteToken);
        console2.log("=== Roles and treasury ===");
        console2.log("admin             ", config.admin);
        console2.log("auditor           ", config.auditor);
        console2.log("complianceOperator", config.complianceOperator);
        console2.log("pricer            ", config.pricer);
        console2.log("treasurer         ", config.treasurer);
        console2.log("redemptionManager ", config.redemptionManager);
        console2.log("incomeManager     ", config.incomeManager);
        console2.log("treasury          ", config.treasury);
        console2.log("=== Settings, compare them with your plan ===");
        console2.log("name, symbol      ", config.name, config.symbol);
        console2.log("decimals          ", config.decimals);
        console2.log("profileDigest     ", vm.toString(config.profileDigest));
        console2.log("projectId         ", vm.toString(config.projectId));
        console2.log("adminTransferDelay", config.adminTransferDelay);
        console2.log("auditorChangeDelay", config.auditorChangeDelay);
        console2.log("minPurchaseQuote  ", config.minPurchaseQuote);
        console2.log("redemptionTimeout ", config.redemptionTimeout);
        console2.log("purchaseTimeout   ", config.purchaseTimeout);
        if (config.strategyKind == IRWAFactory.StrategyKind.Oracle) {
            console2.log("priceFeed         ", config.priceFeed);
            console2.log("priceMaxAge       ", config.priceMaxAge);
            console2.log("dealingCutoff     ", config.dealingCutoff);
            console2.log("spreads (bps)     ", config.purchaseSpreadBps, config.redemptionSpreadBps);
            console2.log("sequencerFeed     ", config.sequencerUptimeFeed);
            console2.log("sequencerGrace    ", config.sequencerGracePeriod);
        } else {
            console2.log("purchasePrice     ", config.purchasePricePerWholeToken);
            console2.log("redemptionPrice   ", config.redemptionPricePerWholeToken);
        }
    }
}

contract Deploy is DeployBase {
    function run() external returns (IRWAFactory.Deployment memory dep, RWAFactory factory, address quoteToken) {
        (dep, factory, quoteToken) = deployAll();
    }
}
