# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open the repository's
**Security** tab and choose **Report a vulnerability**. Do not open a public
issue, pull request or discussion for a security problem.

Include:

- the commit or release you tested;
- the affected component: `contracts/`, `server/`, `signer/`, `web/` or
  `investor-web/`;
- the steps or a test that reproduces the problem;
- the result you got and the result you expected.

You should get a first response within a week. Fixes go into the default
branch and the next release; older releases do not get backported fixes.
Deployed contracts are not upgradeable, so a contract fix applies to new
deployments only.

## What counts as a vulnerability

- Supply is minted or burned without a valid signature from the current auditor,
  or a signature is replayed.
- A caller without the required role moves funds, changes a role, a price or a
  compliance status, or pauses a contract.
- Funded redemption escrow is paid to anyone other than the recorded
  beneficiary.
- The signer shows the auditor something other than what it signs, or accepts a
  package that does not match its digests or the local policy.
- The server exposes a key or a secret, skips authentication, or accepts a
  forged or replayed webhook.

## Known limits

These are documented. Open a regular issue to discuss them:

- The admin can replace the auditor with immediate effect through
  `SupplyController.setAuditor`. The auditor signature therefore does not
  protect against a malicious or compromised admin. Use a multisig admin.
- The admin can freeze balances and force transfers. This is part of ERC-7943.
- The contracts have not had an external audit.
- The Docker stack in `docker/` is for local development only.

If you operate a deployment and suspect a compromise, follow the
[incident response guide](docs/security/incident-response.md).
