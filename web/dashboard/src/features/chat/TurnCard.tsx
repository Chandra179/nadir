import NadirMark from "../../components/NadirMark";
import Icon from "../../components/Icon";
import { useEffect, useId, useState } from "react";

import type { Citation, Result, Turn } from "../../lib/api-contract";

type Props = {
  turn: Turn;
  onEdit: () => void;
  sequence?: number;
  editing?: boolean;
  editQuery?: string;
  onEditQueryChange?: (query: string) => void;
  onEditSubmit?: () => void;
  onCancelEdit?: () => void;
  onAddFiles?: () => void;
  pending?: boolean;
};

function scoreText(score: number): string {
  return score.toFixed(3);
}

function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1400);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      // Clipboard access is optional in insecure browser contexts.
    }
  };

  return (
    <button type="button" onClick={() => void copy()} aria-label={copied ? "Copied" : label} title={label} className="p-1.5 text-muted hover:text-ink rounded-md transition">
      {copied ? (
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M20 6L9 17l-5-5" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" /></svg>
      ) : (
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" aria-hidden="true"><rect x="8" y="8" width="14" height="14" rx="2.5" stroke="currentColor" strokeWidth="1.7" /><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" /></svg>
      )}
    </button>
  );
}

function EditIcon() {
  return <svg width="15" height="15" viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" /></svg>;
}

function AttachmentCards({ files }: { files: string[] }) {
  if (!files.length) return null;
  return (
    <div className="flex flex-wrap justify-end gap-2 mb-2">
      {files.map((file) => (
        <div key={file} className="w-[118px] bg-panel border border-line rounded-[12px] px-2.5 py-2.5 flex flex-col items-start gap-2">
          <div className="w-7 h-7 rounded-[7px] bg-wash text-accent flex items-center justify-center"><Icon name="FileText" size={16} /></div>
          <div className="text-[12px] text-muted truncate w-full">{file}</div>
        </div>
      ))}
    </div>
  );
}

function EditForm({ editQuery, onEditQueryChange, onSubmit, onCancel }: { editQuery: string; onEditQueryChange: (query: string) => void; onSubmit: () => void; onCancel: () => void }) {
  return (
    <div className="w-full max-w-full mb-3.5">
      <form
        className="composer-box px-[18px] pt-[14px] pb-[12px]"
        onSubmit={(event) => { event.preventDefault(); onSubmit(); }}
      >
        <textarea
          value={editQuery}
          onChange={(event) => onEditQueryChange(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey) {
              event.preventDefault();
              onSubmit();
            }
          }}
          rows={2}
          required
          autoFocus
          className="w-full resize-none bg-transparent outline-none text-[16px] leading-[1.6] pb-2.5 max-h-[200px]"
        />
        <div className="flex justify-end gap-2 mt-1">
          <button type="button" onClick={onCancel} className="text-[13.5px] text-muted border border-line rounded-lg px-3.5 py-1.5 hover:bg-panel transition">Cancel</button>
          <button type="submit" className="text-[13.5px] text-white bg-accent rounded-lg px-3.5 py-1.5 hover:bg-accent-dark transition">Send</button>
        </div>
      </form>
    </div>
  );
}

function SearchTrace({ turn }: { turn: Turn }) {
  const [open, setOpen] = useState(!turn.has_answer && !turn.answer);
  const [raw, setRaw] = useState(false);
  const rawSearch = JSON.stringify({
    query: turn.query,
    ...(turn.rewritten_query ? { rewritten: turn.rewritten_query } : {}),
    top_k: turn.top_k,
    generate: turn.generate,
  }, null, 2);

  return (
    <div className="flex gap-2.5 py-1.5">
      <span className="w-4 text-center text-muted flex-none"><Icon name="Search" size={16} /></span>
      <div className="flex-1 min-w-0">
        <div className="flex flex-wrap gap-1.5 items-baseline text-[14px]">
          <span className="font-semibold text-muted">Tool</span><span className="text-muted">·</span>
          <span className="text-muted">Retrieve relevant passages</span>
        </div>
        <div className="ml-0.5 mt-1.5 border-l-[1.5px] border-line pl-3.5">
          <button type="button" onClick={() => setOpen((value) => !value)} className="w-full text-left flex items-center gap-1.5 py-0.5 text-[13px] text-muted font-mono">
            <svg className={`w-2.5 h-2.5 text-muted transition-transform ${open ? "rotate-90" : ""}`} viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="m9 6 6 6-6 6" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" /></svg>
            <span><b className="text-ink font-semibold">Search</b> · &quot;{turn.query}&quot;</span>
          </button>
          {open && (
            <div className="pt-2">
              {turn.results.length ? (
                <div className="bg-panel border border-line rounded-[7px] py-2">
                  {turn.results.map((result, index) => <SearchResult key={`${result.file_path}-${result.line_start}-${index}`} result={result} rank={result.retrieval_rank ?? index + 1} />)}
                </div>
              ) : (
                <p className="text-[13px] text-muted">No matching chunks.</p>
              )}
              <button type="button" onClick={() => setRaw((value) => !value)} className="mt-2 font-mono text-[12px] text-muted border border-line rounded-md px-2.5 py-1 hover:text-accent hover:border-accent">&lt;/&gt; Inspect</button>
              {raw && <pre className="mt-2 font-mono text-[12.5px] leading-relaxed text-muted bg-panel border border-line rounded-[7px] px-3 py-2 overflow-x-auto">{rawSearch}{`\n→ ${turn.count} chunks · ${turn.elapsed_ms}ms${turn.from_cache ? " · cached" : ""}`}</pre>}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function SearchResult({ result, rank }: { result: Result; rank: number }) {
  return (
    <div className="grid grid-cols-[24px_1fr_auto] gap-2.5 items-baseline px-3 py-[3px] font-mono text-[12.5px]">
      <span className="text-muted" aria-label={`Retrieval rank ${rank}`}>#{rank}</span>
      <span className="text-muted truncate"><b className="text-ink font-medium">{result.file_path}</b>{result.header ? ` · ${result.header}` : ""} · L{result.line_start}<span className="sr-only">{result.text}</span></span>
      <span className="text-muted">{scoreText(result.score)}</span>
    </div>
  );
}

function ThinkTrace({ turn }: { turn: Turn }) {
  const [contextOpen, setContextOpen] = useState(false);
  return (
    <div className="flex gap-2.5 py-1.5">
      <span className="w-4 text-center text-muted flex-none"><Icon name="Brain" size={16} /></span>
      <div className="flex-1 min-w-0">
        <div className="text-[14px]">
          <span className="font-semibold text-muted">Think</span><span className="text-muted"> · </span>
          <span className="text-muted">Selecting relevant evidence and generating the answer.</span>
        </div>
        {turn.generate_error && <div className="ml-0.5 mt-1.5 text-[14px] text-danger">{turn.generate_error}</div>}
        {turn.prompt && (
          <div className="ml-0.5 mt-1.5 border-l-[1.5px] border-line pl-3.5">
            <button type="button" onClick={() => setContextOpen((value) => !value)} className="font-mono text-[12px] text-muted border border-line rounded-md px-2.5 py-1 hover:text-accent hover:border-accent">&lt;/&gt; Inspect context sent to the LLM</button>
            {contextOpen && <pre className="mt-2 font-mono text-[12.5px] leading-relaxed text-muted bg-panel border border-line rounded-[7px] px-3 py-2 overflow-x-auto whitespace-pre-wrap">{turn.prompt}</pre>}
          </div>
        )}
      </div>
    </div>
  );
}

function PendingTrace() {
  return <p role="status" className="py-1.5 text-sm text-muted animate-pulse">Thinking…</p>;
}

function AnswerText({ text, citations, sourcePrefix, onCitation }: { text: string; citations: Citation[]; sourcePrefix: string; onCitation: (number: number) => void }) {
  const byNumber = new Map(citations.map((citation) => [citation.number, citation]));
  const link = (number: string, label: string, key: string) => {
    const citation = byNumber.get(Number(number));
    return citation ? (
      <a
        key={key}
        href={`#${sourcePrefix}-${citation.number}`}
        onClick={() => onCitation(citation.number)}
        aria-label={`Source ${citation.number}: ${citation.file_path}${citation.line_start > 0 ? `, line ${citation.line_start}` : ""}`}
        className="text-accent underline decoration-accent/40 underline-offset-2 hover:decoration-accent"
      >{label}</a>
    ) : label;
  };
  return text.split(/(\[\s*\d+(?:\s*,\s*\d+)*\s*\])/g).map((part, index) => {
    const group = /^\[([\d,\s]+)\]$/.exec(part)?.[1];
    if (!group) return part;
    if (!group.includes(",")) return link(group.trim(), part, String(index));
    return <span key={index}>[{group.split(/(\d+)/g).map((token, position) => /^\d+$/.test(token) ? link(token, token, `${index}-${position}`) : token)}]</span>;
  });
}

function EvidenceSources({ citations, sourcePrefix, selected, onSelect }: { citations: Citation[]; sourcePrefix: string; selected: number | null; onSelect: (number: number | null) => void }) {
  if (!citations.length) return null;
  return (
    <section aria-label="Answer sources" className="mt-3 border-t border-line pt-2">
      <h3 className="text-[13px] font-semibold text-muted">Sources</h3>
      <ol className="mt-1 space-y-1">
        {citations.map((citation) => (
          <li key={citation.number} id={`${sourcePrefix}-${citation.number}`} className="scroll-mt-5 rounded-md target:bg-panel">
            <button
              type="button"
              aria-expanded={selected === citation.number}
              aria-controls={`${sourcePrefix}-${citation.number}-text`}
              onClick={() => onSelect(selected === citation.number ? null : citation.number)}
              className="w-full text-left text-[12.5px] text-muted px-2 py-1 hover:bg-panel rounded-md"
            >
              <span className="font-semibold text-accent">[{citation.number}]</span>{" "}
              {citation.file_path}{citation.header ? ` · ${citation.header}` : ""}{citation.line_start > 0 ? ` · L${citation.line_start}` : ""}
            </button>
            <div id={`${sourcePrefix}-${citation.number}-text`} hidden={selected !== citation.number} className="px-2 pb-2">
              <p className="text-[11.5px] text-muted">Retrieved #{citation.retrieval_rank}{citation.truncated ? " · Excerpt shortened" : ""}</p>
              <pre className="mt-1 whitespace-pre-wrap text-[12.5px] leading-relaxed text-muted">{citation.text}</pre>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

function LegacySources({ turn }: { turn: Turn }) {
  const [open, setOpen] = useState(false);
  if (!turn.results.length || turn.citations?.length) return null;
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)} className="mt-3 text-[12.5px] text-muted">
      <summary className="cursor-pointer">Retrieved passages</summary>
      {open && <>
      <p className="mt-1 text-muted">This saved answer has no citation mapping.</p>
      <ul className="mt-2 space-y-2">
        {turn.results.map((result, index) => (
          <li key={`${result.file_path}-${result.line_start}-${index}`}>
            <p>{result.file_path}{result.header ? ` · ${result.header}` : ""}{result.line_start > 0 ? ` · L${result.line_start}` : ""}</p>
            <pre className="whitespace-pre-wrap leading-relaxed">{result.text}</pre>
          </li>
        ))}
      </ul>
      </>}
    </details>
  );
}

export default function TurnCard({ onAddFiles, turn, sequence = turn.sequence ?? 0, editing = false, editQuery = turn.query, onEdit, onEditQueryChange = () => {}, onEditSubmit = () => {}, onCancelEdit = () => {}, pending = false }: Props) {
  const sourcePrefix = `answer-source-${useId().replaceAll(":", "")}`;
  const [selectedCitation, setSelectedCitation] = useState<number | null>(null);
  const citations = turn.citations ?? [];
  if (pending) {
    return (
      <div className="mb-8" data-pending-turn>
        <AttachmentCards files={turn.attached_files ?? []} />
        <div className="flex flex-col items-end mb-3.5">
          <div data-copy-text className="question">{turn.query}</div>
        </div>
        <PendingTrace />
      </div>
    );
  }

  const hasAnswer = Boolean(turn.has_answer || turn.answer);
  const noMatches = !turn.answer_mode && !hasAnswer && !turn.streaming && !turn.generate_error && !turn.results.length;
  const hasTrace = !turn.error && (hasAnswer || turn.stream_url || turn.generate_error);
  const showThinkTrace = hasTrace && (!turn.streaming || !hasAnswer || Boolean(turn.generate_error));
  const searched = !turn.answer_mode || turn.answer_mode === "document" || turn.answer_mode === "no_match";
  const trace = !searched ? (
    turn.generate_error ? <p role="alert" className="text-danger">{turn.generate_error}</p> :
      turn.streaming && !hasAnswer ? <PendingTrace /> : null
  ) : (
    <div className="flex flex-col gap-0.5 mb-3.5">
      <SearchTrace turn={turn} />
      {showThinkTrace && <ThinkTrace turn={turn} />}
    </div>
  );

  return (
    <div className="mb-8" data-turn-sequence={sequence}>
      <AttachmentCards files={turn.attached_files ?? []} />
      <div className="sr-only" aria-label="Retrieved passage text">
        {turn.results.map((result, index) => <span key={`${result.file_path}-${result.line_start}-text-${index}`}>{result.text}</span>)}
      </div>

      <div className="nadir-turn-q flex flex-col items-end">
        {!editing ? (
          <div data-copy-text className="question">{turn.query}</div>
        ) : (
          <EditForm
            editQuery={editQuery}
            onEditQueryChange={onEditQueryChange}
            onSubmit={onEditSubmit}
            onCancel={onCancelEdit}
          />
        )}

        {!editing && (
          <div className="nadir-msg-actions flex items-center gap-0.5 mt-1 mb-2">
            <CopyButton text={turn.query} label="Copy question" />
            <button type="button" onClick={onEdit} aria-label="Edit question" title="Edit" className="p-1.5 text-muted hover:text-ink rounded-md transition"><EditIcon /></button>
          </div>
        )}
      </div>

      {turn.error ? (
        <p className="text-[14px] text-danger">{turn.error}</p>
      ) : (
        <>
          {hasAnswer && !turn.generate_error ? (
            <div className="flex items-center gap-2 text-xs text-accent font-semibold mb-4">
              <NadirMark size={18} /> Nadir
              {turn.answer_mode === "general" && <span className="font-normal text-muted">· General AI</span>}
              {citations.length > 0 && <span>· {citations.length} {citations.length === 1 ? "source" : "sources"}</span>}
            </div>
          ) : noMatches ? (
            <>
              <p className="text-base leading-relaxed">I couldn’t find a matching passage. Try rephrasing your question or adding a document.</p>
              <details className="mt-3 text-sm text-muted">
                <summary className="cursor-pointer hover:text-accent">Search details</summary>
                {trace}
              </details>
            </>
          ) : trace}

          {hasAnswer && (
            <div className={`nadir-turn-a text-base text-ink leading-[1.7] ${turn.streaming ? "nadir-streaming" : ""}`}>
              <p className="whitespace-pre-wrap" data-copy-text><AnswerText text={turn.answer ?? ""} citations={citations} sourcePrefix={sourcePrefix} onCitation={setSelectedCitation} /></p>
              <div className="nadir-msg-actions flex items-center gap-0.5 mt-1.5 -ml-1.5"><CopyButton text={turn.answer ?? ""} /></div>
              <EvidenceSources citations={citations} sourcePrefix={sourcePrefix} selected={selectedCitation} onSelect={setSelectedCitation} />
              <LegacySources turn={turn} />
              {turn.answer_mode === "upload" && !turn.streaming && (
                <button type="button" disabled={!onAddFiles} onClick={onAddFiles}
                  className="mt-2 inline-flex items-center gap-2 rounded-lg border border-line px-3 py-2 text-sm hover:bg-wash disabled:opacity-50">
                  <Icon name="Paperclip" /> Add files
                </button>
              )}
              {searched && !turn.generate_error && (
                <details className="mt-3 text-sm text-muted">
                  <summary className="cursor-pointer hover:text-accent">Retrieval and generation details</summary>
                  {trace}
                </details>
              )}
            </div>
          )}
          {!hasAnswer && turn.streaming && (
            <div className="nadir-turn-a text-base text-ink leading-[1.7] nadir-streaming">
              <p className="nadir-answer" data-copy-text />
              <div className="nadir-msg-actions flex items-center gap-0.5 mt-1.5 -ml-1.5"><CopyButton text="" /></div>
            </div>
          )}
        </>
      )}
    </div>
  );
}
