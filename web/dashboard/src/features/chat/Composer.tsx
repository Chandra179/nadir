import Icon from "../../components/Icon";
import { useEffect, useRef, type KeyboardEvent } from "react";

export type Attachment = {
  name: string;
  batch?: symbol;
  indexing?: boolean;
  error?: string;
  retryFile?: File;
};

type Props = {
  guest?: boolean;
  query: string;
  attachments: Attachment[];
  busy: boolean;
  activeTurnID: string | null;
  uploading: boolean;
  blocked: boolean;
  onQueryChange: (query: string) => void;
  onSubmit: () => void;
  onStop: () => void;
  picker: React.RefObject<HTMLInputElement | null>;
  onUpload: (files: File[], replace?: string) => Promise<void>;
  onRemoveAttachment: (name: string) => void;
};

export default function Composer({
  guest,
  query,
  attachments,
  busy,
  activeTurnID,
  uploading,
  blocked,
  onQueryChange,
  onSubmit,
  onStop,
  picker,
  onUpload,
  onRemoveAttachment,
}: Props) {
  const replacement = useRef<string | undefined>(undefined);
  useEffect(() => {
    const input = picker.current;
    const reset = () => { replacement.current = undefined; };
    input?.addEventListener("cancel", reset);
    return () => input?.removeEventListener("cancel", reset);
  }, [picker]);
  const choose = (name?: string) => {
    replacement.current = name;
    picker.current?.click();
  };
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    input.style.height = "auto";
    input.style.height = `${Math.min(input.scrollHeight, 160)}px`;
  }, [query]);

  const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      onSubmit();
    }
  };

  const stopMode = busy || activeTurnID !== null;

  return (
    <div className="flex-none px-5 md:px-6 pt-3.5 pb-5">
      <form
        className="mx-auto max-w-[720px]"
        onSubmit={(event) => { event.preventDefault(); onSubmit(); }}
      >
        <div className={guest ? "composer-box guest-composer grid grid-cols-[auto_1fr_auto] items-center gap-x-2 p-2" : "composer-box px-4 pt-3 pb-2"}>
          <div id="composer-attachments" aria-live="polite" className="col-span-full flex flex-wrap gap-2 min-w-0 max-h-[26dvh] overflow-y-auto not-empty:mb-2">
            {attachments.map(({ name, batch, indexing, error, retryFile }) => (
              <div key={name} className={`flex w-fit max-w-[min(100%,18rem)] items-center gap-2 rounded-xl border p-1.5 ${error ? "bg-red-50 border-red-200" : "bg-panel border-line"}`}>
                <span className="shrink-0 rounded-lg bg-wash text-accent text-xs font-semibold px-1.5 py-1">
                  {name.toLowerCase().endsWith(".pdf") ? "PDF" : "MD"}
                </span>
                <div className="min-w-0 text-xs">
                  <div className="font-medium text-sm text-ink truncate" title={name}>{name}</div>
                  {error && (
                    <>
                      <div className="text-red-800 break-words">{error}</div>
                      <div className="flex gap-4">
                        {retryFile && (
                          <button type="button" disabled={busy || uploading} onClick={() => void onUpload([retryFile])}
                            className="text-accent font-semibold py-1 disabled:opacity-50">Retry</button>
                        )}
                        <button type="button" disabled={busy || uploading} onClick={() => choose(name)}
                          className="text-accent font-semibold py-1 disabled:opacity-50">Replace file</button>
                      </div>
                    </>
                  )}
                </div>
                {batch ? (
                  <span role="status" title={indexing ? "Indexing" : "Uploading"}
                    className="size-4 shrink-0 rounded-full border-2 border-accent border-t-transparent motion-safe:animate-spin">
                    <span className="sr-only">{indexing ? "Indexing" : "Uploading"} {name}</span>
                  </span>
                ) : !error && <span className="sr-only">Ready to ask</span>}
                <button type="button" aria-label={`Dismiss ${name}`} onClick={() => onRemoveAttachment(name)}
                  title="Remove from this message only" className="size-7 shrink-0 rounded-full hover:bg-wash text-xl text-muted">×</button>
              </div>
            ))}
          </div>
          <textarea
            ref={inputRef}
            aria-label={guest ? "Ask Nadir" : "Ask about your documents"}
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={handleKeyDown}
            placeholder={guest ? "Ask Nadir…" : "Ask about your documents…"}
            rows={1}
            required
            className={`w-full min-w-0 resize-none bg-transparent outline-none text-base min-h-10 placeholder:text-muted max-h-[160px] ${guest ? "col-start-2 row-start-2 py-2 leading-6" : "leading-[1.6] pb-2.5"}`}
          />
          <div className={guest ? "contents" : "flex items-center gap-2"}>
            <div className="col-start-1 row-start-2 flex items-center">
              <button
                type="button"
                onClick={() => choose()}
                disabled={busy || uploading}
                aria-label="Add files"
                title="Add files (PDF or Markdown)"
                className="h-10 px-2 rounded-xl text-muted text-sm flex items-center gap-2 hover:bg-wash hover:text-accent transition"
              >
                <Icon name="Paperclip" size={guest ? 21 : 18} />{!guest && " Add files"}
              </button>
              <input
                id="document-picker"
                ref={picker}
                type="file"
                accept=".md,.pdf"
                multiple
                className="hidden"
                disabled={busy || uploading}
                onChange={(event) => {
                  const files = Array.from(event.target.files ?? []);
                  if (files.length) void onUpload(files, replacement.current);
                  event.currentTarget.value = "";
                  replacement.current = undefined;
                }}
              />
              {!guest && <span className="text-xs text-muted">PDF · MD</span>}
            </div>
            <button
              type={stopMode ? "button" : "submit"}
              disabled={!stopMode && (blocked || (guest && !query.trim()))}
              onClick={stopMode ? onStop : undefined}
              aria-label={stopMode ? "Stop response" : "Send message"}
              className="col-start-3 row-start-2 ml-auto disabled:opacity-40 size-9 rounded-full bg-accent text-white flex items-center justify-center hover:bg-accent-dark transition"
            >
              {stopMode ? <StopIcon /> : <Icon name="ArrowUp" size={20} />}
            </button>
          </div>
        </div>
        <div id="composer-hint" className="text-center text-[12px] text-muted mt-2">
          {guest
            ? "Guest chats and files clear on refresh, when you leave, or after 15 minutes idle. AI providers process your content."
            : "Check citations against your notes. Nadir cannot observe live system state."}
        </div>
      </form>
    </div>
  );
}

function StopIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <rect x="7" y="7" width="10" height="10" rx="1.5" />
    </svg>
  );
}
