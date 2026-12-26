import { streamURL } from "../../lib/http";
import NadirMark from "../../components/NadirMark";
import { useCallback, useEffect, useRef, useState } from "react";

import Icon from "../../components/Icon";
import DeleteDialog from "../../components/DeleteDialog";
import Dialog from "../../components/Dialog";
import type { Session, Turn } from "../../lib/api-contract";
import { useTurnStream } from "../../hooks/useTurnStream";
import AdministrationPanel from "../administration/AdministrationPanel";
import { cancelTurn, startTurn } from "../chat/api";
import Composer, { type Attachment } from "../chat/Composer";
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

export default function WorkspacePage({ google = false, guest = false, loginFailed = false }: { google?: boolean; guest?: boolean; loginFailed?: boolean }) {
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
  const picker = useRef<HTMLInputElement>(null);
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const uploading = attachments.some((item) => item.batch !== undefined);
  const blocked = uploading || attachments.some((item) => item.error);
  const [documentRevision, setDocumentRevision] = useState(0);
  const navigation = useRef(0);
  const followStream = useRef(true);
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
    const view = navigation.current;
    setBusy(false);
    if (!activeSessionID) {
      setError("The live answer window expired. Start the conversation again.");
      return;
    }
    void getSession(activeSessionID)
      .then((detail) => {
        if (view !== navigation.current) return;
        setTurns(detail.turns.map(withSequence));
        setError("The live answer window expired; the conversation was reloaded.");
      })
      .catch((cause) => { if (view === navigation.current) setError(messageFrom(cause, "Could not reload conversation")); });
  }, [activeSessionID]);

  const onDisconnected = useCallback(() => {
    setBusy(false);
    setError("The answer stream disconnected.");
  }, []);

  const { activeTurnID, start: startStream, close: closeStream } = useTurnStream({
    onMetadata: (id, metadata) => {
      setTurns((current) => current.map((turn) => turn.turn_id === id ? { ...turn, ...metadata } : turn));
    },
    onToken,
    onDone,
    onGenerationError,
    onResync,
    onDisconnected,
  });

  useEffect(() => {
    const reader = readerRef.current;
    if (reader && followStream.current) reader.scrollTop = reader.scrollHeight;
  }, [pendingTurn, turns]);

  const selectSession = useCallback(async (id: string, push = true) => {
    const view = ++navigation.current;
    setBusy(true);
    closeStream();
    setPendingTurn(null);
    setError(null);
    try {
      const detail = await getSession(id);
      if (view !== navigation.current) return;
      followStream.current = true;
      setActiveSessionID(id);
      setAttachments([]);
      setTurns(detail.turns.map(withSequence));
      setEditSequence(null);
      setEditQuery("");
      if (!guest && push) window.history.pushState({}, "", `/sessions/${encodeURIComponent(id)}`);
    } catch (cause) {
      if (view === navigation.current) setError(messageFrom(cause, "Could not load conversation"));
    } finally {
      if (view === navigation.current) setBusy(false);
    }
  }, [closeStream, guest]);

  const newChat = useCallback((push = true) => {
    ++navigation.current;
    followStream.current = true;
    setBusy(false);
    closeStream();
    setActiveSessionID(null);
    setTurns([]);
    setPendingTurn(null);
    setQuery("");
    setEditQuery("");
    setEditSequence(null);
    setAttachments([]);
    setError(null);
    setSidebarOpen(false);
    if (!guest && push) window.history.pushState({}, "", "/");
  }, [closeStream, guest]);

  useEffect(() => {
    if (guest) return;
    void refreshSessions();
    const id = window.location.pathname.match(/^\/sessions\/([^/]+)$/)?.[1];
    if (id) void selectSession(decodeURIComponent(id), false);

    const onPopState = () => {
      const current = window.location.pathname.match(/^\/sessions\/([^/]+)$/)?.[1];
      if (current) void selectSession(decodeURIComponent(current), false);
      else newChat(false);
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [guest, newChat, refreshSessions, selectSession]);

  const submit = useCallback(async (requestedQuery = query, requestedEditSequence: number | null = null) => {
    const text = requestedQuery.trim();
    if (!text || busy || blocked) return;

    const view = navigation.current;
    followStream.current = true;
    const editing = requestedEditSequence !== null;
    const originalTurn = editing ? turns[requestedEditSequence] : undefined;
    const files = editing ? (originalTurn?.attached_files ?? []) : attachments.map((item) => item.name);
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
      if (view !== navigation.current) return;
      const nextSessionID = turn.session_id || activeSessionID;
      if (nextSessionID && nextSessionID !== activeSessionID) {
        setActiveSessionID(nextSessionID);
        if (!guest) window.history.pushState({}, "", `/sessions/${encodeURIComponent(nextSessionID)}`);
      }
      if (!editing) setAttachments([]);
      setPendingTurn(null);
      setTurns((current) => [...current, withSequence(turn, current.length)]);
      if (turn.streaming) {
        startStream(turn);
      } else {
        setBusy(false);
        void refreshSessions();
      }
    } catch (cause) {
      if (view !== navigation.current) return;
      if (editing) setTurns(turns);
      setPendingTurn(null);
      setBusy(false);
      if (!editing) setQuery((draft) => draft || requestedQuery);
      setError(messageFrom(cause, "Could not start turn"));
    }
  }, [activeSessionID, attachments, blocked, busy, guest, query, refreshSessions, startStream, turns]);

  const upload = useCallback(async (files: File[], replace?: string) => {
    const batch = Symbol();
    const byName = new Map(files.map((file) => [file.name, file]));
    const pending = [...byName.keys()].map((name) => ({ name, batch }));
    setAttachments((current) => [
      ...current.filter((item) => item.name !== replace && !pending.some((file) => file.name === item.name)),
      ...pending,
    ]);
    // Ignore late progress or results for dismissed files and previous conversations.
    const update = (change: (item: Attachment) => Attachment) =>
      setAttachments((current) => current.map((item) => item.batch === batch ? change(item) : item));
    try {
      const response = await ingestDocuments(files, () => update((item) => ({ ...item, indexing: true })));
      update(({ name }) => {
        const result = response.files?.find((file) => file.name === name && file.status === "failed");
        if (result?.status === "failed") {
          const reason = result.error || "Import failed";
          const pdfDisabled = reason.includes("PDF intake is disabled");
          const error = pdfDisabled
            ? "PDF uploads are disabled. Choose a Markdown file (.md)."
            : reason + (result.published ? " (update is visible; cleanup needs a retry)" : "");
          return { name, error, retryFile: pdfDisabled ? undefined : byName.get(name) };
        }
        if (response.names?.includes(name) || response.failed === 0 || response.files?.some((file) => file.name === name)) return { name };
        return { name, retryFile: byName.get(name), error: response.error || "Import failed" };
      });
    } catch (cause) {
      update(({ name }) => ({ name, retryFile: byName.get(name), error: messageFrom(cause, "Import failed") }));
    } finally {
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
    closeStream();
    const view = navigation.current;
    setTurns((current) => current.map((turn) => turn.turn_id === activeTurnID
      ? { ...turn, streaming: false, answer_mode: "canceled" } : turn));
    setBusy(false);
    void cancelTurn(activeTurnID).catch((cause) => {
      if (view === navigation.current) setError(messageFrom(cause, "Could not stop response"));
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
      onNew={() => newChat()}
      onDelete={(session) => { setSidebarOpen(false); setDeleteSessionTarget(session); }}
      onSettings={() => { setSidebarOpen(false); setSettingsOpen(true); }}
      onDocuments={() => { setSidebarOpen(false); setDocumentsOpen(true); }}
    />
  );

  return (
    <div className="flex h-dvh overflow-hidden relative bg-white">
      {deleteSessionTarget && (
        <DeleteDialog
          chatTitle={deleteSessionTarget.title || "New chat"}
          onCancel={() => setDeleteSessionTarget(null)}
          onConfirm={() => void confirmDeleteSession()}
        />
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

      <div className="flex min-w-0 min-h-0 flex-1 flex-col">
        {guest && (
          <header className="flex min-h-16 items-center justify-end gap-1 pl-12 pr-3 sm:gap-3">
            <button popoverTarget="guest-info" className="rounded-full px-2 py-2 text-xs font-medium text-muted hover:bg-wash">
              Guest<span className="hidden sm:inline"> · Temporary</span> <span aria-hidden="true">⌄</span>
            </button>
            <div popover="auto" id="guest-info" className="fixed inset-auto right-3 top-14 m-0 w-72 max-w-[92vw] rounded-2xl border border-line bg-panel p-4 text-sm text-ink shadow-lg">
              <strong>Temporary guest session</strong>
              <p className="mt-2 text-muted">Chats and files clear when you refresh, leave, or stay idle for 15 minutes. AI providers process your content.</p>
              {(!empty || sessions.length > 0 || documentRevision > 0) && (
                <button className="mt-3 text-danger" onClick={() => {
                  if (window.confirm("Clear all guest chats and files? This cannot be undone.")) window.location.assign("/");
                }}>Clear chats &amp; files</button>
              )}
            </div>
            <a href={streamURL("/api/v1/auth/google")} className="shrink-0 rounded-full bg-ink px-3 py-2.5 text-xs sm:text-sm font-medium text-white hover:bg-accent-dark">
              Sign in with Google
            </a>
          </header>
        )}
        <main className={`flex flex-col min-w-0 min-h-0 flex-1 overflow-y-auto ${mobile && !guest ? "pt-14" : ""} ${empty ? "pb-8 justify-center-safe" : ""}`}>
          <div id="reader" ref={readerRef} onScroll={({ currentTarget }) => {
            followStream.current = currentTarget.scrollHeight - currentTarget.clientHeight - currentTarget.scrollTop < 72;
          }} className={empty ? "shrink-0" : "flex-1 min-h-0 overflow-y-auto overflow-x-hidden overscroll-contain"}>
            <div id="reader-inner" className="mx-auto max-w-[768px] px-5 md:px-6 pt-8 pb-4">
              {loginFailed && <p role="alert" className="mb-4 text-center text-sm text-danger">Google sign-in didn’t finish. You can still chat as a guest.</p>}
              {error && <div className="feedback feedback-err mb-4" role="alert">{error}</div>}
              {empty ? (
                guest ? (
                  <h1 id="empty-state" className="text-center text-[clamp(26px,3vw,36px)] font-medium tracking-tight">How can I help?</h1>
                ) : <div id="empty-state" className="text-center">
                  <div className="flex justify-center"><NadirMark size={48} /></div>
                  <h1 className="mt-4 mb-2 text-[clamp(32px,3.1vw,48px)] leading-tight tracking-tight font-bold">Ask your documents</h1>
                  <p className="text-muted">Ask a question about your indexed notes. Open a citation to check the source.</p>
                </div>
              ) : (
                <>
                  {turns.map((turn, index) => (
                    <TurnCard
                      key={`${turn.session_id}-${turn.turn_id ?? turn.query}-${index}`}
                      turn={turn}
                      sequence={index}
                      editing={editSequence === index}
                      editQuery={editQuery}
                      onAddFiles={busy || uploading ? undefined : () => picker.current?.click()}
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
            guest={guest}
            query={query}
            attachments={attachments}
            busy={busy}
            activeTurnID={activeTurnID}
            uploading={uploading}
            blocked={blocked}
            onQueryChange={setQuery}
            onSubmit={() => void submit()}
            onStop={stop}
            picker={picker}
            onUpload={upload}
            onRemoveAttachment={(name) => setAttachments((current) => current.filter((item) => item.name !== name))}
          />
        </main>
      </div>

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
