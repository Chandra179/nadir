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
  const toggle = mobile ? "Close sidebar" : collapsed ? "Expand sidebar" : "Collapse sidebar";
  return (
    <aside id="sidebar" aria-label="Workspace" className={`sidebar ${collapsed ? "rail" : ""}`}>
      <div className="flex items-center justify-between mb-5">
        {!collapsed && (
          <div className="flex items-center gap-2.5 pl-2.5 text-[23px] font-bold tracking-tight">
            <span className="text-accent"><Icon name="Layers" size={28} /></span>Nadir
          </div>
        )}
        <button type="button" className="sidebar-action" aria-label={toggle} title={toggle} aria-expanded={!collapsed} onClick={onToggle}>
          <Icon name={mobile ? "X" : collapsed ? "PanelLeftOpen" : "PanelLeftClose"} size={20} />
        </button>
      </div>
      <button type="button" onClick={onNew} className="sidebar-action primary" aria-label="New chat" title="New chat">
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
          <h2 className="mt-8 mb-2 px-2.5 text-[11px] font-semibold tracking-widest uppercase text-muted">Recent chats</h2>
          <div className="min-h-0 overflow-y-auto space-y-1">
            {!sessions.length && <p className="px-2.5 py-2 text-sm text-muted">No chats yet</p>}
            {sessions.map((session) => (
              <div key={session.id} className={`flex items-center rounded-xl hover:bg-wash ${activeSessionId === session.id ? "bg-wash text-accent" : "text-muted"}`}>
                <button type="button" onClick={() => onSelect(session.id)} aria-current={activeSessionId === session.id ? "page" : undefined}
                  className="flex flex-1 items-center gap-2.5 min-w-0 text-left text-[13px] pl-2.5 py-3">
                  <Icon name="MessageSquare" />
                  <span className="truncate">{session.title || "New chat"}</span>
                </button>
                <button type="button" aria-label="Chat options" title="Delete chat" onClick={() => onDelete(session)}
                  className="grid size-9 place-items-center rounded-lg hover:text-ink">
                  <Icon name="Ellipsis" />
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
  );
}
