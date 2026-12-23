// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {TestBase} from "../helpers/TestBase.sol";
import {ISupplyController} from "../../src/interfaces/ISupplyController.sol";

/// @notice A malicious admin holding every issuer role tries to mint with its own key before
///         auditorChangeDelay has passed since the change was first announced
contract AuditorBypassTest is TestBase {
    function testFuzz_adminCannotMintBeforeTheAnnouncedDelay(uint8[12] memory actions, uint32[12] memory waits) public {
        uint256 announced = block.timestamp;
        vm.prank(admin);
        supplyController.scheduleAuditorChange(admin);

        for (uint256 i = 0; i < actions.length; i++) {
            uint256 next = block.timestamp + bound(waits[i], 0, 1 days);
            if (next >= announced + AUDITOR_CHANGE_DELAY) next = announced + AUDITOR_CHANGE_DELAY - 1;
            vm.warp(next);
            _act(actions[i] % 6);
            _assertAdminCannotMint(i);
        }
    }

    function _act(uint8 action) private {
        address target = address(supplyController);
        bytes memory data;
        if (action == 0) data = abi.encodeCall(ISupplyController.scheduleAuditorChange, (admin));
        else if (action == 1) data = abi.encodeCall(ISupplyController.acceptAuditorChange, ());
        else if (action == 2) data = abi.encodeCall(ISupplyController.cancelAuditorChange, ());
        else if (action == 3) data = abi.encodeCall(ISupplyController.scheduleAuditorChange, (outsider));
        else if (action == 4) (target, data) = (address(token), abi.encodeWithSignature("pause()"));
        else (target, data) = (address(token), abi.encodeWithSignature("unpause()"));
        vm.prank(admin);
        // Reverting steps are part of the search
        (bool ok,) = target.call(data);
        ok;
    }

    function _assertAdminCannotMint(uint256 nonce) private {
        // Try both the admin's own identity and a forged signature for the real auditor
        ISupplyController.MintAttestation memory own = _mintAttestation(admin, 1 ether, "BYPASS", nonce);
        ISupplyController.MintAttestation memory forged = _mintAttestation(auditor, 1 ether, "BYPASS", nonce);
        bytes memory ownSig = _signMint(own, ADMIN_PK);
        bytes memory forgedSig = _signMint(forged, ADMIN_PK);
        vm.startPrank(admin);
        vm.expectRevert();
        supplyController.mint(own, ownSig);
        vm.expectRevert();
        supplyController.mint(forged, forgedSig);
        vm.stopPrank();
        assertEq(token.totalSupply(), 0);
    }
}
