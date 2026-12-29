// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {Deploy, DeployBase} from "../../script/Deploy.s.sol";
import {DeployFactory} from "../../script/DeployFactory.s.sol";
import {IRWAFactory} from "../../src/interfaces/IRWAFactory.sol";
import {RWAFactory} from "../../src/RWAFactory.sol";
import {IncomeDistributor} from "../../src/IncomeDistributor.sol";
import {RWAToken} from "../../src/RWAToken.sol";
import {SupplyController} from "../../src/SupplyController.sol";
import {Vault} from "../../src/Vault.sol";
import {OraclePriceStrategy} from "../../src/pricing/OraclePriceStrategy.sol";
import {MockERC20} from "../mocks/token/MockERC20.sol";
import {MockAggregatorV3} from "../mocks/oracle/MockAggregatorV3.sol";

/// @dev There is no unsetEnv cheatcode, so the value "unset" stands for an absent variable
contract DeployWithUnset is Deploy {
    function _isSet(string memory name) internal view override returns (bool) {
        return super._isSet(name) && !vm.contains(vm.envString(name), "unset");
    }
}

/// @notice Tests chain-31337 public-key fallback, ADMIN_TRANSFER_DELAY defaults/guards, values
///         required off Anvil, strategy env bounds, empty and malformed env values and DeployFactory's inherited key guard;
///         excludes E2EFlow's INVESTOR_PK guard
/// @dev Keep all suite writes to the variables of DeployBase in this test: vm.setEnv changes
///      process-wide state, so parallel test functions could race.
///      _clearDeployEnv() removes dependence on the operator's exported values.
contract DeployScriptTest is Test {
    string[11] private _addressVars = [
        "ADMIN",
        "AUDITOR",
        "COMPLIANCE_OPERATOR",
        "PRICER",
        "TREASURER",
        "REDEMPTION_MANAGER",
        "INCOME_MANAGER",
        "TREASURY",
        "QUOTE_TOKEN",
        "PRICE_FEED",
        "SEQUENCER_UPTIME_FEED"
    ];
    string[18] private _otherVars = [
        "TOKEN_NAME",
        "TOKEN_SYMBOL",
        "TOKEN_DECIMALS",
        "PROFILE_DIGEST",
        "PROJECT_ID",
        "STRATEGY_KIND",
        "PURCHASE_PRICE",
        "REDEMPTION_PRICE",
        "PRICE_MAX_AGE",
        "PURCHASE_SPREAD_BPS",
        "REDEMPTION_SPREAD_BPS",
        "SEQUENCER_GRACE_PERIOD",
        "DEALING_CUTOFF",
        "MIN_PURCHASE_QUOTE",
        "REDEMPTION_TIMEOUT",
        "PURCHASE_TIMEOUT",
        "ADMIN_TRANSFER_DELAY",
        "AUDITOR_CHANGE_DELAY"
    ];

    /// @dev An empty DEPLOYER_PK makes vm.envOr use its default and vm.envUint revert into the key guard
    function _clearDeployEnv() private {
        vm.setEnv("DEPLOYER_PK", "");
        for (uint256 i = 0; i < _addressVars.length; i++) {
            vm.setEnv(_addressVars[i], "unset");
        }
        for (uint256 i = 0; i < _otherVars.length; i++) {
            vm.setEnv(_otherVars[i], "unset");
        }
        vm.setEnv("ALLOW_ZERO_ADMIN_TRANSFER_DELAY", "unset");
        vm.setEnv("ALLOW_ZERO_AUDITOR_CHANGE_DELAY", "unset");
        vm.setEnv("ALLOW_TEST_DEFAULTS", "unset");
    }

    function test_deployScripts_anvilKeyFallbackAndAdminDelayGuards() public {
        // Ignore the operator's exported deploy settings
        _clearDeployEnv();

        // 1. Chain 31337 defaults to the public Anvil key and zero admin delay
        assertEq(block.chainid, 31337);
        Deploy anvilScript = new DeployWithUnset();
        (IRWAFactory.Deployment memory dep,,) = anvilScript.run();
        assertTrue(dep.token != address(0));
        assertEq(RWAToken(dep.token).defaultAdminDelay(), 0);
        assertEq(SupplyController(dep.supplyController).auditorChangeDelay(), 0);
        IncomeDistributor distributor = IncomeDistributor(dep.incomeDistributor);
        assertEq(distributor.token(), dep.token);
        assertEq(distributor.getRoleMemberCount(distributor.INCOME_MANAGER_ROLE()), 1);

        vm.chainId(1); // pretend this is mainnet

        // 2. Other chain IDs require DEPLOYER_PK
        Deploy revertScript = new DeployWithUnset();
        vm.expectRevert(abi.encodeWithSelector(DeployBase.RefusingAnvilKeyFallbackOnNonAnvilChain.selector, 1));
        revertScript.run();

        // 3. DeployFactory shares the key guard
        DeployFactory revertFactoryScript = new DeployFactory();
        vm.expectRevert(abi.encodeWithSelector(DeployBase.RefusingAnvilKeyFallbackOnNonAnvilChain.selector, 1));
        revertFactoryScript.run();

        // 4. An explicit key permits deployment; unset delay defaults to one day
        vm.setEnv("DEPLOYER_PK", "0x1234567890123456789012345678901234567890123456789012345678901234");
        _assertProjectValuesAreRequired();
        vm.setEnv("ALLOW_TEST_DEFAULTS", "true");
        Deploy successScript = new DeployWithUnset();
        (dep,,) = successScript.run();
        assertTrue(dep.token != address(0));
        assertEq(RWAToken(dep.token).defaultAdminDelay(), 1 days);
        assertEq(SupplyController(dep.supplyController).auditorChangeDelay(), 7 days);

        // 5. DeployFactory also accepts the explicit key
        DeployFactory successFactoryScript = new DeployFactory();
        RWAFactory factory = successFactoryScript.run();
        assertTrue(address(factory).code.length > 0);
        assertEq(factory.version(), "rwa-v5");

        // 6. Reject explicit zero delay outside chain 31337
        vm.setEnv("ADMIN_TRANSFER_DELAY", "0");
        Deploy zeroDelayScript = new DeployWithUnset();
        vm.expectRevert(abi.encodeWithSelector(DeployBase.RefusingZeroAdminTransferDelayOnNonAnvilChain.selector, 1));
        zeroDelayScript.run();

        // 7. Accept zero delay with the explicit override
        vm.setEnv("ALLOW_ZERO_ADMIN_TRANSFER_DELAY", "true");
        Deploy overrideScript = new DeployWithUnset();
        (dep,,) = overrideScript.run();
        assertEq(RWAToken(dep.token).defaultAdminDelay(), 0);

        // 8. Accept 30 days
        vm.setEnv("ADMIN_TRANSFER_DELAY", vm.toString(uint256(30 days)));
        Deploy maxDelayScript = new DeployWithUnset();
        (dep,,) = maxDelayScript.run();
        assertEq(RWAToken(dep.token).defaultAdminDelay(), 30 days);

        // 9. Reject more, including one day in milliseconds and values that would wrap to zero
        uint256[3] memory tooLong = [uint256(30 days) + 1, 86_400_000, (uint256(type(uint48).max) + 1) * 3];
        for (uint256 i = 0; i < tooLong.length; i++) {
            vm.setEnv("ADMIN_TRANSFER_DELAY", vm.toString(tooLong[i]));
            vm.expectRevert(
                abi.encodeWithSelector(
                    DeployBase.EnvValueOutOfRange.selector, string("ADMIN_TRANSFER_DELAY"), tooLong[i], uint256(30 days)
                )
            );
            maxDelayScript.run();
        }
        vm.setEnv("ADMIN_TRANSFER_DELAY", "unset");

        _assertMalformedEnvIsRefused();
        _assertRoleHoldersFromEnv();
        _assertAuditorDelayEnvGuards();
        _assertStrategyEnvGuards();
        _clearDeployEnv();
    }

    /// @dev Called only by the env-guard test to keep one writer. Leaves every variable unset.
    function _assertProjectValuesAreRequired() private {
        string[2][10] memory required = [
            ["TOKEN_NAME", "Vault Gold"],
            ["TOKEN_SYMBOL", "VGLD"],
            ["PROFILE_DIGEST", vm.toString(keccak256("profile"))],
            ["PROJECT_ID", vm.toString(keccak256("project"))],
            ["QUOTE_TOKEN", vm.toString(address(new MockERC20("USD Coin", "USDC", 6)))],
            ["ADMIN", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"],
            ["AUDITOR", "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"],
            ["TREASURY", "0x90F79bf6EB2c4f870365E785982E1f101E93b906"],
            ["PURCHASE_PRICE", "3000000"],
            ["REDEMPTION_PRICE", "2900000"]
        ];
        Deploy script = new DeployWithUnset();
        for (uint256 i = 0; i < required.length; i++) {
            vm.expectRevert(abi.encodeWithSelector(DeployBase.MissingEnvValue.selector, required[i][0]));
            script.run();
            vm.setEnv(required[i][0], required[i][1]);
        }
        (IRWAFactory.Deployment memory dep,, address quoteToken) = script.run();
        assertEq(vm.toString(quoteToken), required[4][1]);
        assertEq(RWAToken(dep.token).symbol(), "VGLD");

        // Zero would deploy the mock
        vm.setEnv("QUOTE_TOKEN", vm.toString(address(0)));
        vm.expectRevert(abi.encodeWithSelector(DeployBase.MissingEnvValue.selector, string("QUOTE_TOKEN")));
        script.run();
        for (uint256 i = 0; i < required.length; i++) {
            vm.setEnv(required[i][0], "unset");
        }
    }

    /// @dev Called only by the env-guard test to keep one writer. No bad value may fall back to a default.
    function _assertMalformedEnvIsRefused() private {
        Deploy script = new DeployWithUnset();
        for (uint256 i = 0; i < _addressVars.length; i++) {
            string memory name = _addressVars[i];
            _assertEmptyIsRefused(script, name);
            _assertRefused(script, name, "0x70997970C51812dc3A010C7d01b50e0d17dc79C"); // one character short
            _assertRefused(script, name, " 0x70997970C51812dc3A010C7d01b50e0d17dc79C8");
            _assertRefused(script, name, "treasury.eth");

            // The last character is wrong, so the checksum is too
            vm.setEnv(name, "0x70997970C51812dc3A010C7d01b50e0d17dc79C9");
            vm.expectRevert(abi.encodeWithSelector(DeployBase.AddressChecksumMismatch.selector, name));
            script.run();
            vm.setEnv(name, "unset");
        }
        for (uint256 i = 0; i < _otherVars.length; i++) {
            _assertEmptyIsRefused(script, _otherVars[i]);
            if (i > 1) _assertRefused(script, _otherVars[i], "2_000_000"); // any text is a valid name or symbol
        }
        _assertRefused(script, "PROFILE_DIGEST", "0xabc1");

        vm.setEnv("ADMIN_TRANSFER_DELAY", "0");
        _assertRefused(script, "ALLOW_ZERO_ADMIN_TRANSFER_DELAY", "ture");
        vm.setEnv("ADMIN_TRANSFER_DELAY", "unset");
        vm.setEnv("AUDITOR_CHANGE_DELAY", "0");
        _assertRefused(script, "ALLOW_ZERO_AUDITOR_CHANGE_DELAY", "ture");
        vm.setEnv("AUDITOR_CHANGE_DELAY", "unset");
    }

    function _assertEmptyIsRefused(Deploy script, string memory name) private {
        vm.setEnv(name, "");
        vm.expectRevert(abi.encodeWithSelector(DeployBase.EmptyEnvValue.selector, name));
        script.run();
        vm.setEnv(name, "unset");
    }

    /// @dev The text of a cheatcode error depends on the Forge version, but it names the variable
    function _assertRefused(Deploy script, string memory name, string memory value) private {
        vm.setEnv(name, value);
        try script.run() {
            fail(string.concat(name, " accepted ", value));
        } catch (bytes memory reason) {
            assertTrue(vm.contains(string(reason), string.concat("$", name)), string.concat(name, " is not named"));
        }
        vm.setEnv(name, "unset");
    }

    /// @dev Called only by the env-guard test to keep one writer
    function _assertRoleHoldersFromEnv() private {
        // With a checksum, in lower case and without 0x
        vm.setEnv("ADMIN", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8");
        vm.setEnv("AUDITOR", "0x3c44cdddb6a900fa2b585dd299e03d12fa4293bc");
        vm.setEnv("TREASURY", "90F79bf6EB2c4f870365E785982E1f101E93b906");
        Deploy script = new DeployWithUnset();
        (IRWAFactory.Deployment memory dep,,) = script.run();
        assertEq(RWAToken(dep.token).defaultAdmin(), 0x70997970C51812dc3A010C7d01b50e0d17dc79C8);
        assertEq(SupplyController(dep.supplyController).auditor(), 0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC);
        assertEq(Vault(dep.vault).treasury(), 0x90F79bf6EB2c4f870365E785982E1f101E93b906);
        vm.setEnv("ADMIN", "unset");
        vm.setEnv("AUDITOR", "unset");
        vm.setEnv("TREASURY", "unset");
    }

    /// @dev Called only by the env-guard test to keep one writer
    function _assertAuditorDelayEnvGuards() private {
        vm.setEnv("AUDITOR_CHANGE_DELAY", "0");
        Deploy zeroScript = new DeployWithUnset();
        vm.expectRevert(abi.encodeWithSelector(DeployBase.RefusingZeroAuditorChangeDelayOnNonAnvilChain.selector, 1));
        zeroScript.run();

        vm.setEnv("ALLOW_ZERO_AUDITOR_CHANGE_DELAY", "true");
        Deploy overrideScript = new DeployWithUnset();
        (IRWAFactory.Deployment memory dep,,) = overrideScript.run();
        assertEq(SupplyController(dep.supplyController).auditorChangeDelay(), 0);
        vm.setEnv("ALLOW_ZERO_AUDITOR_CHANGE_DELAY", "unset");

        // max + 1 would wrap to zero
        uint256 overMax = uint256(type(uint48).max) + 1;
        vm.setEnv("AUDITOR_CHANGE_DELAY", vm.toString(overMax));
        Deploy overflowScript = new DeployWithUnset();
        vm.expectRevert(
            abi.encodeWithSelector(
                DeployBase.EnvValueOutOfRange.selector,
                string("AUDITOR_CHANGE_DELAY"),
                overMax,
                uint256(type(uint48).max)
            )
        );
        overflowScript.run();
        vm.setEnv("AUDITOR_CHANGE_DELAY", "unset");
    }

    /// @dev Called only by the env-guard test to keep one writer
    function _assertStrategyEnvGuards() private {
        // 11. Reject unknown STRATEGY_KIND values
        vm.setEnv("STRATEGY_KIND", "2");
        Deploy kindScript = new DeployWithUnset();
        vm.expectRevert(
            abi.encodeWithSelector(
                DeployBase.EnvValueOutOfRange.selector, string("STRATEGY_KIND"), uint256(2), uint256(1)
            )
        );
        kindScript.run();

        // 12. Reject values outside the destination type before narrowing
        MockAggregatorV3 priceFeed = new MockAggregatorV3(8, 1e8);
        vm.setEnv("STRATEGY_KIND", "1");
        vm.setEnv("PRICE_FEED", vm.toString(address(priceFeed)));
        vm.setEnv("PRICE_MAX_AGE", "3600");
        vm.setEnv("DEALING_CUTOFF", "7200");
        vm.setEnv("PURCHASE_SPREAD_BPS", "70000");
        Deploy spreadScript = new DeployWithUnset();
        vm.expectRevert(
            abi.encodeWithSelector(
                DeployBase.EnvValueOutOfRange.selector,
                string("PURCHASE_SPREAD_BPS"),
                uint256(70_000),
                uint256(type(uint16).max)
            )
        );
        spreadScript.run();
        vm.setEnv("PURCHASE_SPREAD_BPS", "unset");

        // 13. Oracle uses zero defaults for Fixed-only price and pricer fields
        Deploy oracleScript = new DeployWithUnset();
        (IRWAFactory.Deployment memory dep,,) = oracleScript.run();
        assertEq(OraclePriceStrategy(dep.strategy).feed(), address(priceFeed));
        assertEq(OraclePriceStrategy(dep.strategy).maxAge(), 3600);
        assertEq(OraclePriceStrategy(dep.strategy).dealingCutoff(), 7200);
        assertEq(OraclePriceStrategy(dep.strategy).purchaseSpreadBps(), 0);
        assertEq(OraclePriceStrategy(dep.strategy).quotePurchase(1 ether), 1_000_000);
        assertEq(Vault(dep.vault).purchaseTimeout(), 7 days);

        // An explicit PURCHASE_TIMEOUT overrides the default
        vm.setEnv("PURCHASE_TIMEOUT", "172800");
        Deploy timeoutScript = new DeployWithUnset();
        (dep,,) = timeoutScript.run();
        assertEq(Vault(dep.vault).purchaseTimeout(), 2 days);
        vm.setEnv("PURCHASE_TIMEOUT", "unset");
    }
}
