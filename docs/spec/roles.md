# Role and mutability matrix

Each governance contract maintains its own roles through `AccessControlEnumerable` and
`AccessControlDefaultAdminRules`. Role IDs are frozen.

| Role                      | ID                                     | Hosted on                 | Powers                                                                                                                                                                                                                                       |
| ------------------------- | -------------------------------------- | ------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `DEFAULT_ADMIN_ROLE`      | `0x00` (OpenZeppelin default)          | every governance contract | grant and revoke the contract's roles; `SupplyController.scheduleAuditorChange` and `cancelAuditorChange`; `Vault.setTreasury`, `setStrategy` and `setMinPurchaseQuote`; `RWAToken.setFrozenTokens`, `forcedTransfer` and `setDisclosureURI` |
| `PAUSER_ROLE`             | `keccak256("PAUSER_ROLE")`             | RWAToken                  | `pause` / `unpause`, the project-wide emergency flag                                                                                                                                                                                         |
| `COMPLIANCE_ROLE`         | `keccak256("COMPLIANCE_ROLE")`         | ComplianceRegistry        | `setStatus` / `setStatuses` (wallet status and expiry)                                                                                                                                                                                       |
| `PRICER_ROLE`             | `keccak256("PRICER_ROLE")`             | FixedPriceStrategy        | `setPurchasePrice` / `setRedemptionPrice`                                                                                                                                                                                                    |
| `TREASURER_ROLE`          | `keccak256("TREASURER_ROLE")`          | Vault, RedemptionEscrow   | `Vault.withdrawProceeds`, `Vault.rejectPurchase`, `RedemptionEscrow.fundRedemption`                                                                                                                                                          |
| `REDEMPTION_MANAGER_ROLE` | `keccak256("REDEMPTION_MANAGER_ROLE")` | RedemptionEscrow          | `rejectRedemption`                                                                                                                                                                                                                           |
| `INCOME_MANAGER_ROLE`     | `keccak256("INCOME_MANAGER_ROLE")`     | IncomeDistributor         | `createDistribution`, `extendClaimDeadline`                                                                                                                                                                                                  |

At deployment, `config.admin` holds `DEFAULT_ADMIN_ROLE` on each governance contract and
`PAUSER_ROLE` on the token. Other roles go to their configured holders. Per-contract admin
transfers can later leave different admins.

- Transfer admin authority per contract with `beginDefaultAdminTransfer`, then
  `acceptDefaultAdminTransfer` after `adminTransferDelay`; `grantRole` cannot transfer it.
  The transfer moves no other role: grant `PAUSER_ROLE` to its new holder and revoke it from the
  old admin. Contracts accept any delay, zero included; `Deploy.s.sol` and the Setup form accept
  at most 30 days. `Deploy.s.sol` defaults to 0 on Anvil and one day elsewhere,
  refusing 0 off Anvil unless `ALLOW_ZERO_ADMIN_TRANSFER_DELAY=true`. The admin console's Setup
  form defaults to two days.
  The delay governs admin transfer, not other actions by the current admin.
- Freezing and forced transfers require `DEFAULT_ADMIN_ROLE`. Pausers have no seizure power;
  compliance may use a server hot key, while legal enforcement belongs to the issuer's admin,
  usually a multisig.
- Redemption management follows `REDEMPTION_MANAGER_ROLE`; there is no separate manager setter.
  The escrow prices through the Vault's current strategy, so `Vault.setStrategy` changes both.
  Existing forward orders retain their request-time strategy.
- The auditor is a SupplyController address, not a role. It authorizes mint and burn by EOA or
  ERC-1271 signature. The issuer cannot change the auditor without announcing it on chain
  `auditorChangeDelay` seconds in advance: the admin calls `scheduleAuditorChange`, emitting
  `AuditorChangeScheduled`, and after the delay anyone can call `acceptAuditorChange`, emitting
  `AuditorChanged`. The admin can cancel or replace a scheduled change. The delay is immutable, at
  most 90 days. `Deploy.s.sol` defaults to 0 on Anvil and 7 days elsewhere, refusing 0 off Anvil
  unless `ALLOW_ZERO_AUDITOR_CHANGE_DELAY=true`; the Setup form defaults to 7 days. The factory
  accepts 0, which lets the admin schedule and accept in one transaction batch.
  The delay gives notice. It does not stop an admin who waits it out.
- The factory uses bootstrap `COMPLIANCE_ROLE` to allowlist the Vault and escrow, then renounces
  it before `deploy` returns. It never holds `DEFAULT_ADMIN_ROLE`. Deployment verification
  enumerates the defined governance roles and rejects unexpected holders, including residual
  factory rights.
