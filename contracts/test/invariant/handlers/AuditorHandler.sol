// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {TestBase} from "../../helpers/TestBase.sol";
import {ISupplyController} from "../../../src/interfaces/ISupplyController.sol";
import {RWAToken} from "../../../src/RWAToken.sol";
import {SupplyController} from "../../../src/SupplyController.sol";
import {Vault} from "../../../src/Vault.sol";

/// @notice Mixes auditor changes, pauses and time with mint and burn attempts signed by any key
/// @dev Keeps its own model of who the auditor should be, independent of contract getters
contract AuditorHandler is TestBase {
    uint256[3] internal keys = [uint256(0xB0B), 0xAAA1, 0xAAA2];

    address public ghost_auditor;
    address public ghost_pending;
    uint256 public ghost_effectiveAt;
    uint256 public ghost_unauthorized;
    uint256 public ghost_earlyAccepts;
    uint256 public ghost_supply;

    uint256 public totalCalls;
    uint256 public ok_mint;
    uint256 public ok_burn;
    uint256 public ok_accept;
    uint256 internal seq;

    constructor(RWAToken token_, SupplyController controller_, Vault vault_, address admin_) {
        token = token_;
        supplyController = controller_;
        vault = vault_;
        admin = admin_;
        ghost_auditor = vm.addr(keys[0]);
    }

    /// @dev The invariant contract deploys the project; this handler only drives it
    function setUp() public override {}

    function warp(uint256 secondsForward) external {
        totalCalls++;
        // Whole days: raw fuzz values are often too small to outlast the delay
        vm.warp(block.timestamp + (secondsForward % 8 + 1) * 1 days);
    }

    function schedule(uint256 keySeed) external {
        totalCalls++;
        // Replace a pending change only sometimes: each replacement restarts the delay
        if (ghost_pending != address(0) && keySeed % 5 != 0) return;
        address next = vm.addr(keys[keySeed % 3]);
        vm.prank(admin);
        try supplyController.scheduleAuditorChange(next) {
            ghost_pending = next;
            ghost_effectiveAt = block.timestamp + AUDITOR_CHANGE_DELAY;
        } catch {}
    }

    function cancel() external {
        // Cancel rarely, so that changes also get accepted
        totalCalls++;
        if (seq++ % 4 != 0) return;
        vm.prank(admin);
        try supplyController.cancelAuditorChange() {
            ghost_pending = address(0);
        } catch {}
    }

    function accept(address caller) external {
        totalCalls++;
        vm.prank(caller);
        try supplyController.acceptAuditorChange() {
            if (ghost_pending == address(0) || block.timestamp < ghost_effectiveAt) ghost_earlyAccepts++;
            ghost_auditor = ghost_pending;
            ghost_pending = address(0);
            ok_accept++;
        } catch {}
    }

    function togglePause() external {
        totalCalls++;
        bool paused = token.paused();
        // Stay mostly unpaused so that supply operations get through
        if (!paused && seq++ % 4 != 0) return;
        vm.prank(admin);
        if (paused) token.unpause();
        else token.pause();
    }

    /// @dev The auditor in force half of the time, otherwise any of the three keys
    function _key(uint256 seed) internal view returns (uint256) {
        if (seed % 2 == 0) {
            for (uint256 i = 0; i < keys.length; i++) {
                if (vm.addr(keys[i]) == ghost_auditor) return keys[i];
            }
        }
        return keys[(seed / 2) % keys.length];
    }

    function mint(uint256 claimedSeed, uint256 signerSeed, uint256 amount) external {
        totalCalls++;
        uint256 id = ++seq;
        amount = bound(amount, 1, 1_000 ether);
        uint256 signer = _key(signerSeed);
        ISupplyController.MintAttestation memory a =
            _mintAttestation(vm.addr(_key(claimedSeed)), amount, vm.toString(id), id);
        bytes memory sig = _signMint(a, signer);
        try supplyController.mint(a, sig) {
            if (vm.addr(signer) != ghost_auditor) ghost_unauthorized++;
            ghost_supply += amount;
            ok_mint++;
        } catch {}
    }

    function burn(uint256 claimedSeed, uint256 signerSeed, uint256 amount) external {
        totalCalls++;
        uint256 id = ++seq;
        amount = bound(amount, 1, 100 ether);
        uint256 signer = _key(signerSeed);
        ISupplyController.BurnAttestation memory b =
            _burnAttestation(vm.addr(_key(claimedSeed)), amount, bytes32(id), id);
        bytes memory sig = _signBurn(b, signer);
        try supplyController.burn(b, sig) {
            if (vm.addr(signer) != ghost_auditor) ghost_unauthorized++;
            ghost_supply -= amount;
            ok_burn++;
        } catch {}
    }
}
