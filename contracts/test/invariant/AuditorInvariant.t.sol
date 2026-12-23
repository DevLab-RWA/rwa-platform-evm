// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {TestBase} from "../helpers/TestBase.sol";
import {AuditorHandler} from "./handlers/AuditorHandler.sol";

/// @notice No sequence of auditor changes, pauses and waiting lets supply move without a signature
///         from the auditor in force
contract AuditorInvariantTest is TestBase {
    AuditorHandler internal handler;

    function setUp() public override {
        super.setUp();
        handler = new AuditorHandler(token, supplyController, vault, admin);
        bytes4[] memory selectors = new bytes4[](7);
        selectors[0] = AuditorHandler.warp.selector;
        selectors[1] = AuditorHandler.schedule.selector;
        selectors[2] = AuditorHandler.cancel.selector;
        selectors[3] = AuditorHandler.accept.selector;
        selectors[4] = AuditorHandler.togglePause.selector;
        selectors[5] = AuditorHandler.mint.selector;
        selectors[6] = AuditorHandler.burn.selector;
        targetContract(address(handler));
        targetSelector(FuzzSelector({addr: address(handler), selectors: selectors}));
    }

    /// forge-config: default.invariant.runs = 64
    function invariant_supplyMovesOnlyWithTheCurrentAuditor() public view {
        assertEq(handler.ghost_unauthorized(), 0);
        assertEq(token.totalSupply(), handler.ghost_supply());
    }

    /// forge-config: default.invariant.runs = 64
    function invariant_auditorChangesOnlyAfterTheDelay() public view {
        assertEq(handler.ghost_earlyAccepts(), 0);
        assertEq(supplyController.auditor(), handler.ghost_auditor());
        assertEq(supplyController.pendingAuditor(), handler.ghost_pending());
    }

    /// @dev Catches a handler that only reverts
    function afterInvariant() public view {
        if (handler.totalCalls() < 400) return;
        assertGt(handler.ok_mint(), 0, "mint never reached");
        assertGt(handler.ok_burn(), 0, "burn never reached");
        assertGt(handler.ok_accept(), 0, "accept never reached");
    }
}
