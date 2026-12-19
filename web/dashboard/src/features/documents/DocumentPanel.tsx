import { useCallback, useEffect, useState } from "react";
import Dialog from "../../components/Dialog";
import Icon from "../../components/Icon";
import type { DocumentsResponse } from "../../lib/api-contract";
import { listDocuments } from "./api";

export default function DocumentPanel({ revision, onClose }: { revision: number; onClose: () => void }) {
  const [status, setStatus] = useState<DocumentsResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    try { setStatus(await listDocuments()); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load indexed files"); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { void refresh(); }, [revision, refresh]);

  return (
    <Dialog label="Documents" onClose={onClose}>
      <section id="document-inventory" aria-label="Indexed documents" className="p-6">
        <div className="flex items-center justify-between gap-2">
          <h2 className="font-semibold text-lg mr-auto">{status ? `${status.count} indexed ${status.count === 1 ? "file" : "files"}` : "Indexed files"}</h2>
          <button type="button" onClick={() => void refresh()} disabled={loading} className="text-xs text-accent">{loading ? "Loading…" : "Refresh"}</button>
          <button type="button" onClick={onClose} aria-label="Close documents" className="rounded-lg p-2 hover:bg-wash"><Icon name="X" /></button>
        </div>
        <p className="text-xs text-muted mt-2">Upload Markdown using Add files in the chat. PDF import requires hosted PDF intake to be enabled.</p>
        {error && <p role="alert" className="text-xs text-danger mt-2">{error}</p>}
        {status && <ul className="mt-3 divide-y divide-line text-sm break-all">{status.documents.map((file) => <li key={file.file_path} className="flex items-center gap-2 py-3"><Icon name="FileText" />{file.file_path}</li>)}</ul>}
        {status?.count === 0 && <p className="text-xs mt-3">No documents indexed yet.</p>}
        {status?.last_import && (
          <div className="border-t border-line mt-3 pt-3 text-xs">
            <p>Last import this server run: {new Date(status.last_import.completed_at).toLocaleString()}</p>
            <p className="mt-1">{status.last_import.result.processed} processed, {status.last_import.result.skipped} unchanged, {status.last_import.result.failed} failed.</p>
            {status.last_import.result.error && <p className="text-danger mt-1">{status.last_import.result.error}</p>}
            {status.last_import.result.files?.filter((file) => file.status === "failed").map((file, index) => <p key={`${file.name}-${index}`} className="text-danger mt-1">{file.name}: {file.error}{file.published ? " (update is visible; cleanup needs a retry)" : ""}</p>)}
          </div>
        )}
      </section>
    </Dialog>
  );
}
