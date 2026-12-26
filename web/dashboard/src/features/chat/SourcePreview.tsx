import { useEffect, useRef, useState } from "react";
import Dialog from "../../components/Dialog";
import Icon from "../../components/Icon";
import type { Citation } from "../../lib/api-contract";
import { previewDocument } from "./api";

// A line anchor may point to the section heading. Prefer the exact passage
// after that heading and never highlight unrelated text on a failed match.
function locate(text: string, citation: Citation) {
  let anchor = 0;
  for (let line = 1; line < citation.line_start; line++) {
    const end = text.indexOf("\n", anchor);
    if (end === -1) break;
    anchor = end + 1;
  }
  const excerpt = citation.text.replace(/\r\n/g, "\n").replace(/\n\[truncated\]$/, "").trim();
  if (!excerpt) return null;
  const start = text.indexOf(excerpt, anchor);
  if (start >= 0 && !text.slice(anchor, start).includes("\n")) return { start, end: start + excerpt.length };

  // The index strips Markdown emphasis and joins soft line breaks. Match
  // nearby formatted text while keeping offsets in the original document.
  // The passage can begin before the anchor for sentence-window retrieval.
  const radius = Math.max(8192, excerpt.length * 3);
  const offset = Math.max(0, anchor - radius);
  const region = text.slice(offset, anchor + radius);
  const positions: number[] = [];
  const plain = region.replace(/\s+|[*_`]+|[^\s*_`]+/g, (run: string, index: number) => {
    if (/^[*_`]/.test(run)) return "";
    const normalized = /^\s/.test(run) ? " " : run;
    for (let i = 0; i < normalized.length; i++) positions.push(offset + index + i);
    return normalized;
  });
  const needle = excerpt.replace(/\s+/g, " ");
  if (!needle) return null;
  const local = positions.findIndex((i) => i >= anchor);
  let match = plain.indexOf(needle, local);
  if (match < 0) match = plain.lastIndexOf(needle, local);
  return match < 0 ? null : { start: positions[match], end: positions[match + needle.length - 1] + 1 };
}

export default function SourcePreview({ citation, onClose }: { citation: Citation; onClose: () => void }) {
  const { file_path, source_sha, line_start, header } = citation;
  const [document, setDocument] = useState<string | null>(source_sha ? null : "");
  const highlight = useRef<HTMLElement>(null);

  useEffect(() => {
    if (!source_sha) return;
    const controller = new AbortController();
    void previewDocument(file_path, source_sha, controller.signal).then(({ text }) => {
      if (!controller.signal.aborted) setDocument(text.replace(/\r\n/g, "\n"));
    }).catch(() => {
      if (!controller.signal.aborted) setDocument("");
    });
    return () => controller.abort();
  }, [file_path, source_sha]);

  const jump = () => { highlight.current?.scrollIntoView?.({ block: "center" }); };
  useEffect(jump, [document]);
  const match = document && locate(document, citation);
  const display = (text: string) => text.replace(/^<!-- (Page \d+) -->$/gm, "— $1 —");

  return <Dialog label="Document preview" panel onClose={onClose}>
    <div className="flex h-full flex-col">
      <header className="flex items-start gap-3 border-b border-line px-5 py-4">
        <span className="mt-1 rounded-lg bg-wash p-2 text-accent"><Icon name="FileText" /></span>
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-base font-semibold" title={file_path}>{file_path}</h2>
          <p className="line-clamp-2 wrap-anywhere text-sm text-muted">{header || "Document preview"}</p>
        </div>
        <button type="button" aria-label="Close preview" title="Close preview" onClick={onClose} className="rounded-full p-2 hover:bg-panel"><Icon name="X" /></button>
      </header>
      <div className="flex items-center justify-between gap-2 bg-panel px-5 py-3 text-sm">
        <span className="text-muted"><b className="text-accent">Source {citation.number}</b>{line_start > 0 && <> · Line {line_start}</>}</span>
        {match && <button className="font-medium text-accent hover:underline" onClick={jump}>Jump to citation</button>}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-6 sm:px-9" tabIndex={0} aria-label="Document text">
        {document === null && <p role="status" className="mb-4 text-sm text-muted">Opening document…</p>}
        {document !== null && !match && <p role="status" className="mb-4 text-sm text-muted">
          {document ? "This excerpt differs from the document formatting. The saved passage appears first." : "Full document unavailable. Showing the saved passage."}
        </p>}
        <article className="whitespace-pre-wrap wrap-anywhere text-[15px] leading-7">
          {match && display(document.slice(0, match.start))}
          <mark ref={highlight} className="box-decoration-clone rounded-sm bg-amber-100 py-0.5 text-ink">
            {match ? display(document.slice(match.start, match.end)) : citation.text}
          </mark>
          {match ? display(document.slice(match.end)) : document && <div className="mt-6 border-t border-line pt-6">{display(document)}</div>}
        </article>
      </div>
    </div>
  </Dialog>;
}
