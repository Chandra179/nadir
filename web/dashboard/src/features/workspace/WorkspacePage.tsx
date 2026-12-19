import { useCallback, useEffect, useRef, useState } from "react";

import Icon from "../../components/Icon";
import Dialog from "../../components/Dialog";
import type { Session, Turn } from "../../lib/api-contract";
import { useTurnStream } from "../../hooks/useTurnStream";
import AdministrationPanel from "../administration/AdministrationPanel";
import { cancelTurn, startTurn } from "../chat/api";
import Composer from "../chat/Composer";
import TurnCard from "../chat/TurnCard";
import { ingestDocuments } from "../documents/api";
import DocumentPanel from "../documents/DocumentPanel";
import { deleteAllSessions, deleteSession, getSession, listSessions } from "../history/api";
import SessionList from "../history/SessionList";

function withSequence(turn: Turn, sequence: number): Turn {
  return { ...turn, sequence };
}

function messageFrom(cause: unknown, fallback: string): string {
  return cause instanceof Error ? cause.message : fallback;
}

const mobileQuery = "(max-width: 880px)";

export default function WorkspacePage({ google = false }: { google?: boolean }) {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [activeSessionID, setActiveSessionID] = useState<string | null>(null);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [pendingTurn, setPendingTurn] = useState<Turn | null>(null);
  const [query, setQuery] = useState("");
  const [editQuery, setEditQuery] = useState("");
  const [editSequence, setEditSequence] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [mobile, setMobile] = useState(() => window.matchMedia?.(mobileQuery).matches ?? false);
  const [collapsed, setCollapsed] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [documentsOpen, setDocumentsOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [deleteSessionTarget, setDeleteSessionTarget] = useState<Session | null>(null);
  const [deleteAllOpen, setDeleteAllOpen] = useState(false);
  const [deleteAllBusy, setDeleteAllBusy] = useState(false);
  const [deleteAllError, setDeleteAllError] = useState("");
  const [uploading, setUploading] = useState(false);
  const [documentMessage, setDocumentMessage] = useState<string | null>(null);
  const [attachedFiles, setAttachedFiles] = useState<string[]>([]);
  const [documentRevision, setDocumentRevision] = useState(0);
  const readerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const media = window.matchMedia?.(mobileQuery);
    const resize = () => {
      setMobile(media.matches);
      setSidebarOpen(false);
    };
    media?.addEventListener("change", resize);
    return () => media?.removeEventListener("change", resize);
  }, []);

  const refreshSessions = useCallback(async () => {
    try {
      setSessions((await listSessions()).sessions);
    } catch (cause) {
      setError(messageFrom(cause, "Could not load conversations"));
    }
  }, []);

  const onToken = useCallback((turnID: string, text: string) => {
    setTurns((current) => current.map((turn) => (
      turn.turn_id === turnID
        ? { ...turn, answer: `${turn.answer ?? ""}${text}`, has_answer: true }
        : turn
    )));
  }, []);

  const onDone = useCallback((turnID: string) => {
    setTurns((current) => current.map((turn) => (
      turn.turn_id === turnID ? { ...turn, streaming: false } : turn
    )));
    setBusy(false);
    void refreshSessions();
  }, [refreshSessions]);

  const onGenerationError = useCallback((turnID: string, text: string) => {
    setBusy(false);
    setTurns((current) => current.map((turn) => (
      turn.turn_id === turnID
        ? { ...turn, generate_error: text, streaming: false }
        : turn
    )));
  }, []);

  const onResync = useCallback(() => {
    setBusy(false);
    if (!activeSessionID) {
      setError("The live answer window expired. Start the conversation again.");
      return;
    }
    void getSession(activeSessionID)
      .then((detail) => {
        setTurns(detail.turns.map(withSequence));
        setError("The live answer window expired; the conversation was reloaded.");
      })
      .catch((cause) => setError(messageFrom(cause, "Could not reload conversation")));
  }, [activeSessionID]);

  const onDisconnected = useCallback(() => {
    setBusy(false);
    setError("The answer stream disconnected.");
  }, []);

  const { activeTurnID, start: startStream, close: closeStream } = useTurnStream({
    onToken,
    onDone,
    onGenerationError,
    onResync,
    onDisconnected,
  });

  useEffect(() => {
    const reader = readerRef.current;
    if (reader) reader.scrollTop = reader.scrollHeight;
  }, [pendingTurn, turns]);

  const selectSession = useCallback(async (id: string) => {
    closeStream();
    setPendingTurn(null);
    setError(null);
    try {
      const detail = await getSession(id);
      setActiveSessionID(id);
      setTurns(detail.turns.map(withSequence));
      setEditSequence(null);
      setEditQuery("");
      window.history.pushState({}, "", `/sessions/${encodeURIComponent(id)}`);
    } catch (cause) {
      setError(messageFrom(cause, "Could not load conversation"));
    }
  }, [closeStream]);

  const newChat = useCallback(() => {
    closeStream();
    setActiveSessionID(null);
    setTurns([]);
    setPendingTurn(null);
    setQuery("");
    setEditQuery("");
    setEditSequence(null);
    setAttachedFiles([]);
    setError(null);
    setSidebarOpen(false);
    window.history.pushState({}, "", "/");
  }, [closeStream]);

  useEffect(() => {
    void refreshSessions();
    const id = window.location.pathname.match(/^\/sessions\/([^/]+)$/)?.[1];
    if (id) void selectSession(decodeURIComponent(id));

    const onPopState = () => {
      const current = window.location.pathname.match(/^\/sessions\/([^/]+)$/)?.[1];
      if (current) void selectSession(decodeURIComponent(current));
      else newChat();
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [newChat, refreshSessions, selectSession]);

  const submit = useCallback(async (requestedQuery = query, requestedEditSequence: number | null = editSequence) => {
    const text = requestedQuery.trim();
    if (!text || busy) return;

    const editing = requestedEditSequence !== null;
    const originalTurn = editing ? turns[requestedEditSequence] : undefined;
    const files = editing ? (originalTurn?.attached_files ?? []) : attachedFiles;
    setBusy(true);
    setError(null);
    if (editing) setTurns((current) => current.slice(0, requestedEditSequence));
    setPendingTurn({
      query: text,
      attached_files: files,
      session_id: activeSessionID ?? "",
      top_k: 0,
      generate: true,
      results: [],
      count: 0,
      elapsed_ms: 0,
      from_cache: false,
      has_answer: false,
      streaming: false,
    });
    setQuery("");
    setEditQuery("");
    setEditSequence(null);

    try {
      const turn = await startTurn({
        query: text,
        generate: true,
        session_id: activeSessionID ?? undefined,
        attached_files: files.length ? files : undefined,
        edit: editing,
        edit_sequence: requestedEditSequence ?? undefined,
      });
      const nextSessionID = turn.session_id || activeSessionID;
      if (nextSessionID && nextSessionID !== activeSessionID) {
        setActiveSessionID(nextSessionID);
        window.history.pushState({}, "", `/sessions/${encodeURIComponent(nextSessionID)}`);
      }
      if (!editing) setAttachedFiles([]);
      setPendingTurn(null);
      setTurns((current) => [...current, withSequence(turn, current.length)]);
      if (turn.streaming) {
        startStream(turn);
      } else {
        setBusy(false);
        void refreshSessions();
      }
    } catch (cause) {
      setPendingTurn(null);
      setBusy(false);
      setError(messageFrom(cause, "Could not start turn"));
    }
  }, [activeSessionID, attachedFiles, busy, editSequence, query, refreshSessions, startStream, turns]);

  const upload = useCallback(async (files: File[]) => {
    setUploading(true);
    setDocumentMessage(null);
    try {
      const response = await ingestDocuments(files);
      const imported = response.names ?? (response.failed === 0 ? files.map((file) => file.name) : []);
      setAttachedFiles((current) => [...new Set([...current, ...imported])]);
      const failures = response.files?.filter((file) => file.status === "failed").map((file) => `${file.name}: ${file.error ?? "Import failed"}${file.published ? " (update is visible; cleanup needs a retry)" : ""}`) ?? [];
      setDocumentMessage(`${response.processed} processed, ${response.skipped} unchanged, ${response.failed} failed.${failures.length ? ` ${failures.join(" ")}` : ""}`);
    } catch (cause) {
      setDocumentMessage(messageFrom(cause, "Import failed"));
    } finally {
      setUploading(false);
      setDocumentRevision((value) => value + 1);
    }
  }, []);

  const confirmDeleteSession = useCallback(async () => {
    const target = deleteSessionTarget;
    if (!target) return;
    setDeleteSessionTarget(null);
    try {
      await deleteSession(target.id);
      if (activeSessionID === target.id) newChat();
      await refreshSessions();
    } catch (cause) {
      setError(messageFrom(cause, "Could not delete conversation"));
    }
  }, [activeSessionID, deleteSessionTarget, newChat, refreshSessions]);

  const removeAll = useCallback(async () => {
    if (deleteAllBusy) return;
    setDeleteAllBusy(true);
    setDeleteAllError("");
    try {
      await deleteAllSessions();
      setDeleteAllOpen(false);
      setDeleteAllBusy(false);
      newChat();
      setSessions([]);
    } catch (cause) {
      setDeleteAllBusy(false);
      setDeleteAllError(messageFrom(cause, "Could not delete chats. Please try again."));
    }
  }, [deleteAllBusy, newChat]);

  const editTurn = useCallback((turn: Turn, sequence: number) => {
    setEditQuery(turn.query);
    setEditSequence(sequence);
    window.setTimeout(() => {
      document.querySelector(`[data-turn-sequence="${sequence}"]`)?.scrollIntoView({ behavior: "smooth", block: "center" });
    }, 0);
  }, []);

  const stop = useCallback(() => {
    if (!activeTurnID) return;
    void cancelTurn(activeTurnID).finally(() => {
      closeStream();
      setBusy(false);
    });
  }, [activeTurnID, closeStream]);

  const empty = !turns.length && !pendingTurn;
  const sidebar = (
    <SessionList
      sessions={sessions}
      activeSessionId={activeSessionID}
      mobile={mobile}
      collapsed={!mobile && collapsed}
      onToggle={() => mobile ? setSidebarOpen(false) : setCollapsed((value) => !value)}
      onSelect={(id) => { setSidebarOpen(false); void selectSession(id); }}
      onNew={newChat}
      onDelete={(session) => { setSidebarOpen(false); setDeleteSessionTarget(session); }}
      onSettings={() => { setSidebarOpen(false); setSettingsOpen(true); }}
      onDocuments={() => { setSidebarOpen(false); setDocumentsOpen(true); }}
    />
  );

  return (
    <div className="flex h-dvh overflow-hidden relative bg-white">
      {deleteSessionTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4" onMouseDown={(event) => { if (event.target === event.currentTarget) setDeleteSessionTarget(null); }}>
          <section className="bg-white border border-line rounded-[16px] shadow-xl w-full max-w-[340px] p-6 text-center">
            <div className="font-semibold text-[16px] mb-1">Delete chat?</div>
            <p className="text-[13px] text-muted mb-5 truncate">{deleteSessionTarget.title}</p>
            <div className="flex justify-center gap-2">
              <button type="button" onClick={() => setDeleteSessionTarget(null)} className="text-[13.5px] text-muted border border-line rounded-lg px-3.5 py-2 hover:bg-panel transition">Cancel</button>
              <button type="button" onClick={() => void confirmDeleteSession()} className="text-[13.5px] text-white bg-danger rounded-lg px-3.5 py-2 flex items-center gap-2 hover:bg-red-800 transition">
                <Icon name="Trash2" size={14} />
                Delete
              </button>
            </div>
          </section>
        </div>
      )}

      {mobile ? (
        <>
          <button type="button" aria-label="Open sidebar" aria-expanded={sidebarOpen} aria-haspopup="dialog"
            className="absolute left-2.5 top-2.5 z-10 grid size-11 place-items-center rounded-xl text-muted bg-white hover:bg-wash"
            onClick={() => setSidebarOpen(true)}>
            <Icon name="Menu" size={20} />
          </button>
          {sidebarOpen && <Dialog label="Navigation" drawer onClose={() => setSidebarOpen(false)}>{sidebar}</Dialog>}
        </>
      ) : sidebar}
      {documentsOpen && <DocumentPanel revision={documentRevision} onClose={() => setDocumentsOpen(false)} />}

      <main className={`flex flex-col min-w-0 min-h-0 flex-1 overflow-y-auto ${mobile ? "pt-14" : ""} ${empty ? "pb-8" : ""}`}>
        <div id="reader" ref={readerRef} className={empty ? "mt-auto shrink-0" : "flex-1 min-h-0 overflow-y-auto overflow-x-hidden overscroll-contain"}>
          <div id="reader-inner" className="mx-auto max-w-[768px] px-5 md:px-6 pt-8 pb-4">
            {error && <div className="feedback feedback-err mb-4" role="alert">{error}</div>}
            {empty ? (
              <div id="empty-state" className="text-center">
                <span className="inline-block text-accent"><Icon name="Layers" size={46} /></span>
                <h1 className="mt-4 mb-2 text-[clamp(32px,3.1vw,48px)] leading-tight tracking-tight font-bold">Ask your documents</h1>
                <p className="text-muted">Ask a question about your indexed notes. Open a citation to check the source.</p>
              </div>
            ) : (
              <>
                {turns.map((turn, index) => (
                  <TurnCard
                    key={`${turn.turn_id ?? turn.query}-${index}`}
                    turn={turn}
                    sequence={index}
                    editing={editSequence === index}
                    editQuery={editQuery}
                    onEdit={() => editTurn(turn, index)}
                    onEditQueryChange={setEditQuery}
                    onEditSubmit={() => void submit(editQuery, index)}
                    onCancelEdit={() => { setEditSequence(null); setEditQuery(""); }}
                  />
                ))}
                {pendingTurn && <TurnCard turn={pendingTurn} pending onEdit={() => {}} />}
              </>
            )}
          </div>
        </div>

        <Composer
          query={query}
          attachedFiles={attachedFiles}
          busy={busy}
          activeTurnID={activeTurnID}
          uploading={uploading}
          uploadMessage={documentMessage}
          onQueryChange={setQuery}
          onSubmit={() => void submit()}
          onStop={stop}
          onUpload={upload}
          onRemoveAttachment={(name) => setAttachedFiles((current) => current.filter((file) => file !== name))}
        />
        {empty && (
          <div className="mx-auto mb-auto flex flex-wrap justify-center gap-1 px-4 max-w-3xl">
            {["What's the secant formula, and when do I use it instead of tangent?", "How does chunk overlap affect retrieval quality?"].map((prompt) => (
              <button key={prompt} type="button" onClick={() => void submit(prompt, null)}
                className="flex items-center gap-1.5 rounded-xl p-2 text-[13px] text-muted hover:bg-wash hover:text-accent">
                <span className="text-accent"><Icon name="ArrowUpRight" size={16} /></span>{prompt}
              </button>
            ))}
          </div>
        )}
      </main>

      {(settingsOpen || deleteAllOpen) && (
        <AdministrationPanel
          google={google}
          deleteAllOpen={deleteAllOpen}
          deleteAllBusy={deleteAllBusy}
          deleteAllError={deleteAllError}
          onClose={() => setSettingsOpen(false)}
          onOpenDeleteAll={() => { setSettingsOpen(false); setDeleteAllError(""); setDeleteAllOpen(true); }}
          onCloseDeleteAll={() => setDeleteAllOpen(false)}
          onDeleteAll={() => void removeAll()}
        />
      )}
    </div>
  );
}
