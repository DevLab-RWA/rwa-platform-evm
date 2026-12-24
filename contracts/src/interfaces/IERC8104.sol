// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

/// @title IERC8104
/// @notice Canonical disclosure URI for ERC-20 tokens
/// @dev Follows the ERC-8104 draft (ethereum/ERCs pull request 1409), which may still change.
///      The draft defines no ERC-165 identifier, so supportsInterface does not report one.
interface IERC8104 {
    /// @notice Issuer disclosure URI; an empty string means none is published
    function disclosureURI() external view returns (string memory);
}
