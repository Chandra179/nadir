import Icon from "../../components/Icon";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";

type Props = {
  query: string;
  attachedFiles: string[];
  busy: boolean;
  activeTurnID: string | null;
  uploading: boolean;
  uploadMessage: string | null;
  onQueryChange: (query: string) => void;
  onSubmit: () => void;
  onStop: () => void;
  picker: React.RefObject<HTMLInputElement | null>;
  onUpload: (files: File[]) => Promise<void>;
  onRemoveAttachment: (name: string) => void;
};

export default function Composer({
  query,
  attachedFiles,
  busy,
  activeTurnID,
  uploading,
  uploadMessage,
  onQueryChange,
  onSubmit,
  onStop,
  picker,
  onUpload,
  onRemoveAttachment,
}: Props) {
  const [fileMenuOpen, setFileMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    const closeMenu = (event: MouseEvent) => {
      if (!menuRef.current?.contains(event.target as Node)) setFileMenuOpen(false);
    };
    document.addEventListener("mousedown", closeMenu);
    return () => document.removeEventListener("mousedown", closeMenu);
  }, []);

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
        {attachedFiles.length > 0 && (
          <div id="composer-attachments" className="flex flex-wrap gap-2.5 mb-2.5">
            {attachedFiles.map((file) => (
              <div key={file} className="relative flex items-center gap-2.5 w-[196px] flex-none bg-panel border border-line rounded-[14px] pl-2.5 pr-7 py-2">
                <div className="w-8 h-8 rounded-[9px] bg-wash text-accent flex items-center justify-center flex-none">
                  <Icon name="FileText" size={16} />
                </div>
                <div className="min-w-0">
                  <div className="text-[12px] font-semibold text-ink truncate">{file}</div>
                  <div className="text-[10.5px] text-muted">File</div>
                </div>
                <button
                  type="button"
                  onClick={() => onRemoveAttachment(file)}
                  aria-label={`Dismiss ${file}`}
                  className="absolute top-1 right-1 w-4 h-4 rounded-full bg-ink text-white flex items-center justify-center text-[9px] leading-none hover:bg-black"
                >
                  ×
                </button>
              </div>
            ))}
          </div>
        )}

        <div className="composer-box px-4 pt-3 pb-2">
          <textarea
            ref={inputRef}
            aria-label="Ask about your documents"
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={handleKeyDown}
            placeholder="Ask about your documents…"
            rows={1}
            required
            className="w-full resize-none bg-transparent outline-none text-base min-h-10 leading-[1.6] pb-2.5 placeholder:text-muted max-h-[160px]"
          />
          <div className="flex items-center gap-2">
            <div ref={menuRef} className="relative">
              <button
                type="button"
                onClick={() => setFileMenuOpen((open) => !open)}
                aria-expanded={fileMenuOpen}
                aria-haspopup="menu"
                aria-label="Add files"
                className="h-10 px-2 rounded-xl text-muted text-sm flex items-center gap-2 hover:bg-wash hover:text-accent transition"
              >
                <Icon name="Paperclip" /> {uploading ? "Uploading…" : "Add files"}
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
                  if (files.length) void onUpload(files);
                  event.currentTarget.value = "";
                  setFileMenuOpen(false);
                }}
              />
              {fileMenuOpen && (
                <div className="absolute bottom-[calc(100%+8px)] left-0 w-[250px] max-w-[72vw] bg-white border border-line rounded-[11px] shadow-lg p-1.5 z-20" role="menu">
                  <label htmlFor="document-picker" className="flex items-center gap-2 px-2.5 py-2 rounded-[7px] text-[14px] text-muted cursor-pointer hover:bg-panel hover:text-ink">
                    <Icon name="FileText" /> Import Markdown or PDF
                  </label>
                  <div className="px-2.5 pt-1.5 pb-0.5 text-[12px] text-muted">PDF requires hosted PDF intake to be enabled.</div>
                </div>
              )}
            </div>
            <button
              type={stopMode ? "button" : "submit"}
              onClick={stopMode ? onStop : undefined}
              aria-label={stopMode ? "Stop response" : "Send message"}
              className="ml-auto size-9 rounded-full bg-accent text-white flex items-center justify-center hover:bg-accent-dark transition"
            >
              {stopMode ? <StopIcon /> : <Icon name="ArrowUp" size={20} />}
            </button>
          </div>
        </div>
        {uploadMessage && <div className="feedback mt-2 text-center" role="status">{uploadMessage}</div>}
        <div id="composer-hint" className="text-center text-[12px] text-muted mt-2">Check citations against your notes. Nadir cannot observe live system state.</div>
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
