import { isGuest } from "../../lib/http";
import NadirMark from "../../components/NadirMark";
import { useRef, useState } from "react";
import Icon from "../../components/Icon";
import type { Session } from "../../lib/api-contract";

type Props = {
  sessions: Session[];
  activeSessionId: string | null;
  collapsed: boolean;
  mobile: boolean;
  onToggle: () => void;
  onSelect: (id: string) => void;
  onNew: () => void;
  onDelete: (session: Session) => void;
  onSettings: () => void;
  onDocuments: () => void;
};

export default function SessionList({
  sessions, activeSessionId, collapsed, mobile, onToggle, onSelect, onNew, onDelete, onSettings, onDocuments,
}: Props) {
  const [width, setWidth] = useState(savedWidth);
  const resizable = !mobile && !collapsed;
  const toggle = mobile ? "Close sidebar" : collapsed ? "Expand sidebar" : "Collapse sidebar";
  return (
    <>
      <aside style={resizable ? { width } : undefined} id="sidebar" aria-label="Workspace" className={`sidebar ${collapsed ? "rail" : ""}`}>
        <div className="flex items-center justify-between mb-3">
          {!collapsed && (
            <div className="flex items-center gap-2.5 pl-2.5 text-[18px] font-bold tracking-tight">
              <NadirMark size={24} />Nadir
            </div>
          )}
          <button type="button" className="sidebar-action" aria-label={toggle} title={toggle} aria-expanded={!collapsed} onClick={onToggle}>
            <Icon name={mobile ? "X" : collapsed ? "PanelLeftOpen" : "PanelLeftClose"} size={17} />
          </button>
        </div>
        <button type="button" onClick={onNew} className="sidebar-action" aria-label="New chat" title="New chat">
          <Icon name="SquarePen" />{!collapsed && "New chat"}
        </button>
        <button type="button" onClick={onDocuments} className="sidebar-action" aria-label="Documents" title="Documents">
          <Icon name="Library" />{!collapsed && "Documents"}
        </button>
        {collapsed ? (
          <button type="button" onClick={onToggle} className="sidebar-action" aria-label="Chat history" title="Chat history">
            <Icon name="History" />
          </button>
        ) : (
          <>
            <h2 className="mt-5 mb-1 px-2.5 text-[13px] font-medium text-muted">Recent chats</h2>
            <div className="min-h-0 overflow-y-auto space-y-0.5">
              {!sessions.length && <p className="px-2.5 py-2 text-sm text-muted">No chats yet</p>}
              {sessions.map((session) => (
                <div key={session.id} className={`chat-row flex items-center rounded-lg hover:bg-black/5 ${activeSessionId === session.id ? "bg-black/5 text-ink" : "text-ink/85"}`}>
                  <button type="button" onClick={() => onSelect(session.id)} aria-current={activeSessionId === session.id ? "page" : undefined}
                    className="flex flex-1 items-center gap-2.5 min-w-0 text-left text-sm pl-2.5 py-1.5">
                    <span className="truncate">{session.title || "New chat"}</span>
                  </button>
                  <button type="button" aria-label={`Delete chat ${session.title || "New chat"}`} title="Delete chat" onClick={() => onDelete(session)}
                    className="chat-delete grid size-8 mr-1 place-items-center rounded-md text-muted hover:bg-red-50 hover:text-danger">
                    <Icon name="Trash2" size={15} />
                  </button>
                </div>
              ))}
            </div>
          </>
        )}
        <button type="button" onClick={onSettings} aria-label="Open settings" title="Settings" className="sidebar-action mt-auto">
          <Icon name="Settings" />{!collapsed && "Settings"}
        </button>
      </aside>
      {resizable && <SidebarDivider width={width} onResize={setWidth} />}
    </>
  );
}

const min = 208;
const max = 420;
const initial = 264;
const key = "nadir.sidebarWidth";

function savedWidth() {
  if (isGuest()) return initial;
  try {
    const width = Number(localStorage.getItem(key));
    if (width >= min && width <= max) return width;
  } catch { /* Storage may be disabled. */ }
  return initial;
}

function SidebarDivider({ width, onResize }: {
  width: number;
  onResize: (width: number) => void;
}) {
  const drag = useRef<{ id: number; offset: number } | null>(null);
  function resize(value: number, save = true) {
    const next = Math.max(min, Math.min(max, Math.round(value)));
    onResize(next);
    if (save && !isGuest()) {
      try { localStorage.setItem(key, String(next)); } catch { /* Keep in memory. */ }
    }
  }

  return (
    <div role="separator" tabIndex={0} aria-label="Resize sidebar" aria-orientation="vertical"
      aria-controls="sidebar" aria-valuenow={width} aria-valuemin={min} aria-valuemax={max}
      aria-valuetext={`${width} pixels`} className="sidebar-divider"
      title="Drag or use ← and → to resize. Double-click to reset."
      onDoubleClick={() => resize(initial)}
      onKeyDown={(event) => {
        const step = event.shiftKey ? 32 : 8;
        switch (event.key) {
          case "ArrowLeft": resize(width - step); break;
          case "ArrowRight": resize(width + step); break;
          case "Home": resize(min); break;
          case "End": resize(max); break;
          default: return;
        }
        event.preventDefault();
      }}
      onPointerDown={(event) => {
        if (event.button !== 0 || drag.current) return;
        event.currentTarget.setPointerCapture(event.pointerId);
        drag.current = { id: event.pointerId, offset: event.clientX - width };
      }}
      onPointerMove={(event) => {
        if (drag.current?.id === event.pointerId) resize(event.clientX - drag.current.offset, false);
      }}
      onPointerUp={(event) => {
        if (drag.current?.id !== event.pointerId) return;
        resize(event.clientX - drag.current.offset);
        drag.current = null;
      }}
      onLostPointerCapture={() => { drag.current = null; }}
    />
  );
}
