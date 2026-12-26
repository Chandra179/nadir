import { useEffect, useRef, useState } from "react";
import type { Claim, Turn } from "../../lib/api-contract";
import { checkClaims } from "./api";

const labels = {
  supported: "Supported",
  unsupported: "Unsupported",
  conflict: "Conflict",
  uncertain: "Uncertain",
  uncited: "Uncited",
};

export default function ClaimChecks({ turn, onCitation }: { turn: Turn; onCitation: (id: number) => void }) {
  const [claims, setClaims] = useState<Claim[]>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [open, setOpen] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);

  async function run() {
    if (claims) return setOpen(!open);
    if (pending) return;
    const controller = new AbortController();
    active.current = controller;
    setError("");
    setPending(true);
    try {
      const result = await checkClaims(turn, controller.signal);
      setClaims(result.claims ?? []);
      setOpen(true);
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "Could not check the answer.");
    } finally {
      setPending(false);
    }
  }

  const supported = claims?.filter((claim) => claim.status === "supported").length;
  return <div className="mt-1 text-[13px]">
    <button type="button" disabled={pending} onClick={() => void run()} aria-expanded={open}
      className="rounded-full border border-line px-3 py-1 text-muted hover:bg-wash disabled:opacity-70">
      {pending ? "Checking claims…" : error ? "Retry claim check" : claims ? `Claims · ${supported} of ${claims.length} supported ${open ? "⌃" : "⌄"}` : "Check claims"}
    </button>
    {error && <p className="mt-2 text-danger" role="alert">{error}</p>}
    {open && claims && <section aria-label="Claim checks" className="mt-3 rounded-xl border border-line px-4">
      <p className="py-3 text-muted">{claims.length ? "Checked against the passages for this answer." : "No checkable claims found."}</p>
      {claims.map((claim, index) => <div key={index} className="border-t border-line py-3">
        <div className="flex flex-wrap items-center gap-2">
          <strong className={claim.status === "supported" ? "text-emerald-800" : claim.status === "uncertain" || claim.status === "uncited" ? "text-amber-800" : "text-danger"}>
            {labels[claim.status] ?? "Uncertain"}
          </strong>
          {claim.citations?.map((id) => turn.citations?.some((source) => source.number === id) &&
            <button key={id} type="button" aria-label={`View source ${id}`} onClick={() => onCitation(id)}
              className="rounded bg-wash px-1.5 text-accent hover:bg-accent hover:text-white">[{id}]</button>)}
        </div>
        <p className="mt-1 text-sm">{claim.text}</p>
        <p className="mt-1 text-muted">{claim.reason}</p>
      </div>)}
    </section>}
  </div>;
}
