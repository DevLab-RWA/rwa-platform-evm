import { useEffect, useState, type ReactNode } from "react";
import { isAddress, zeroAddress, type Address } from "viem";
import { RoleGate } from "../../components/RoleGate";
import { useWalletContext } from "../../context/walletContextValue";
import type { components } from "../../lib/api-types";
import { formatDuration, formatUnixSeconds } from "../../lib/format";
import { safeHttpsHref } from "../../lib/legal";
import { ROLES } from "../../lib/roles";
import { exportSafeBatch, type ContractCall } from "../../lib/safeBatch";
import { useTxRoute } from "../../lib/txRoute";
import {
  acceptAuditorChangeCall,
  cancelAuditorChangeCall,
  describeWalletError,
  scheduleAuditorChangeCall,
  sendGovernanceCall,
  setDisclosureUriCall,
  waitForTxReceipt,
} from "../../lib/wallet";

type Project = components["schemas"]["Project"];

interface SectionProps {
  project: Project;
  chainId: number;
  onChanged: () => void;
}

// useNow returns the browser's Unix time, refreshed every second while enabled
function useNow(enabled: boolean): number {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000));
  useEffect(() => {
    if (!enabled) return;
    const tick = () => setNow(Math.floor(Date.now() / 1000));
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [enabled]);
  return now;
}

// useCall sends one call from the connected wallet, or exports it when the RoleGate chose a Safe
function useCall(chainId: number, onChanged: () => void) {
  const from = useWalletContext().address;
  const route = useTxRoute();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);

  async function run(name: string, call: ContractCall, success: string) {
    setError(null);
    setDone(null);
    if (route.kind === "safe") {
      setDone(exportSafeBatch(chainId, route.safe, name, [call]));
      return;
    }
    if (!from) {
      setError("Connect a wallet first.");
      return;
    }
    setBusy(true);
    try {
      await waitForTxReceipt(await sendGovernanceCall(chainId, from, call));
      setDone(success);
      onChanged();
    } catch (err) {
      setError(describeWalletError(err));
    } finally {
      setBusy(false);
    }
  }

  const result: ReactNode = (
    <>
      {error && (
        <p className="async-state--error" role="alert">
          {error}
        </p>
      )}
      {done && <p role="status">{done}</p>}
    </>
  );
  return { run, busy, setError, result };
}

/** Auditor, change delay and any scheduled change of an rwa-v5 project */
export function AuditorSection({ project, chainId, onChanged }: SectionProps) {
  const pending = project.pendingAuditor;
  const effectiveAt = project.pendingAuditorEffectiveAt ?? 0;
  const now = useNow(Boolean(pending));
  const ready = now >= effectiveAt;
  const controller = project.addresses?.supplyController as Address | undefined;
  const delay = project.auditorChangeDelay ?? 0;

  return (
    <section className="card">
      <h2>Auditor</h2>
      <dl className="tx-preview__grid">
        <div className="tx-preview__row">
          <dt>Current auditor</dt>
          <dd className="mono">{project.auditor ?? "-"}</dd>
        </div>
        <div className="tx-preview__row">
          <dt>Change delay</dt>
          <dd>{delay === 0 ? "None" : formatDuration(delay)}</dd>
        </div>
        {pending && (
          <>
            <div className="tx-preview__row">
              <dt>Scheduled auditor</dt>
              <dd className="mono">{pending}</dd>
            </div>
            <div className="tx-preview__row">
              <dt>Can be accepted from</dt>
              <dd>
                {formatUnixSeconds(effectiveAt)}{" "}
                {ready ? "(now)" : `(in ${formatDuration(effectiveAt - now)})`}
              </dd>
            </div>
          </>
        )}
      </dl>
      <p className="field__hint">
        {delay === 0
          ? "This project has no delay: the admin can replace the auditor without notice."
          : `The issuer cannot change the auditor without announcing it on chain ${delay} seconds in advance.`}{" "}
        The current auditor keeps signing until the change is accepted, and a
        scheduled change stays acceptable until it is accepted, replaced or
        cancelled.
      </p>
      {pending && controller && (
        <AcceptAuditor
          controller={controller}
          chainId={chainId}
          ready={ready}
          onChanged={onChanged}
        />
      )}
      {controller && (
        <RoleGate
          roles={project.roles}
          rolesByContract={project.rolesByContract}
          contracts={["supplyController"]}
          role={ROLES.admin}
          action="schedule or cancel an auditor change"
        >
          <ScheduleAuditor
            controller={controller}
            current={project.auditor}
            pending={pending}
            chainId={chainId}
            onChanged={onChanged}
          />
        </RoleGate>
      )}
    </section>
  );
}

// Acceptance is permissionless, so it needs a connected wallet but no role
function AcceptAuditor({
  controller,
  chainId,
  ready,
  onChanged,
}: {
  controller: Address;
  chainId: number;
  ready: boolean;
  onChanged: () => void;
}) {
  const connected = useWalletContext().address !== null;
  const { run, busy, result } = useCall(chainId, onChanged);
  return (
    <div>
      <button
        type="button"
        className="button button--primary"
        disabled={busy || !ready || !connected}
        onClick={() =>
          run(
            "Accept auditor change",
            acceptAuditorChangeCall(controller),
            "Auditor changed.",
          )
        }
      >
        {busy ? "Submitting…" : "Accept auditor change"}
      </button>
      <p className="field__hint">
        Any connected wallet can accept once the delay has passed.
      </p>
      {result}
    </div>
  );
}

function ScheduleAuditor({
  controller,
  current,
  pending,
  chainId,
  onChanged,
}: {
  controller: Address;
  current: string | undefined;
  pending: string | undefined;
  chainId: number;
  onChanged: () => void;
}) {
  const [value, setValue] = useState("");
  const { run, busy, setError, result } = useCall(chainId, onChanged);

  function schedule() {
    const next = value.trim();
    if (!isAddress(next, { strict: false }) || next === zeroAddress) {
      setError("New auditor must be a nonzero address.");
      return;
    }
    if (next.toLowerCase() === current?.toLowerCase()) {
      setError("This address is already the auditor.");
      return;
    }
    void run(
      "Schedule auditor change",
      scheduleAuditorChangeCall(controller, next),
      "Auditor change scheduled.",
    );
  }

  return (
    <div>
      <div className="field">
        <label htmlFor="new-auditor">New auditor address</label>
        <input
          id="new-auditor"
          className="mono"
          value={value}
          onChange={(e) => setValue(e.target.value)}
        />
      </div>
      {pending && (
        <p className="field__hint">
          Scheduling another auditor replaces the pending change and restarts
          the delay.
        </p>
      )}
      <div className="tx-preview__actions">
        <button
          type="button"
          className="button button--secondary"
          onClick={schedule}
          disabled={busy || !value}
        >
          {busy ? "Submitting…" : "Schedule auditor change"}
        </button>
        {pending && (
          <button
            type="button"
            className="button button--danger"
            onClick={() =>
              run(
                "Cancel auditor change",
                cancelAuditorChangeCall(controller),
                "Auditor change cancelled.",
              )
            }
            disabled={busy}
          >
            Cancel scheduled change
          </button>
        )}
      </div>
      {result}
    </div>
  );
}

/** Issuer-set disclosure URI of an rwa-v5 token; only https: values become links */
export function DisclosureSection({
  project,
  chainId,
  onChanged,
}: SectionProps) {
  const uri = project.disclosureUri;
  const href = uri ? safeHttpsHref(uri) : null;
  const token = project.addresses?.token as Address | undefined;
  return (
    <section className="card">
      <h2>Disclosure</h2>
      <dl className="tx-preview__grid">
        <div className="tx-preview__row">
          <dt>Disclosure URI</dt>
          <dd className="mono">
            {href ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {uri}
              </a>
            ) : (
              uri || "None"
            )}
          </dd>
        </div>
      </dl>
      <p className="field__hint">
        Public link to the issuer&apos;s disclosure documents, stored on the
        token. The platform does not check what it points to. It follows the
        ERC-8104 draft, which may change.
      </p>
      {token && (
        <RoleGate
          roles={project.roles}
          rolesByContract={project.rolesByContract}
          contracts={["token"]}
          role={ROLES.admin}
          action="set the disclosure URI"
        >
          <DisclosureForm
            token={token}
            current={uri}
            chainId={chainId}
            onChanged={onChanged}
          />
        </RoleGate>
      )}
    </section>
  );
}

function DisclosureForm({
  token,
  current,
  chainId,
  onChanged,
}: {
  token: Address;
  current: string | undefined;
  chainId: number;
  onChanged: () => void;
}) {
  const [value, setValue] = useState("");
  const { run, busy, setError, result } = useCall(chainId, onChanged);

  function save() {
    const uri = value.trim();
    if (!/^(https|ipfs):\/\/\S+$/i.test(uri)) {
      setError("Enter an https:// or ipfs:// URI without spaces.");
      return;
    }
    void run(
      "Set disclosure URI",
      setDisclosureUriCall(token, uri),
      "Disclosure URI updated.",
    );
  }

  return (
    <div>
      <div className="field">
        <label htmlFor="new-disclosure-uri">New disclosure URI</label>
        <input
          id="new-disclosure-uri"
          value={value}
          placeholder="https:// or ipfs://"
          onChange={(e) => setValue(e.target.value)}
        />
      </div>
      <div className="tx-preview__actions">
        <button
          type="button"
          className="button button--secondary"
          onClick={save}
          disabled={busy || !value}
        >
          {busy ? "Submitting…" : "Set disclosure URI"}
        </button>
        {current && (
          <button
            type="button"
            className="button button--danger"
            onClick={() =>
              run(
                "Withdraw disclosure URI",
                setDisclosureUriCall(token, ""),
                "Disclosure URI withdrawn.",
              )
            }
            disabled={busy}
          >
            Withdraw disclosure URI
          </button>
        )}
      </div>
      {result}
    </div>
  );
}
