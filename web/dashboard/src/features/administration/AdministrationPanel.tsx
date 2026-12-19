import Icon from "../../components/Icon";
import { streamURL } from "../../lib/http";
import type { MouseEvent, ReactNode } from "react";

type Props = {
  google?: boolean;
  deleteAllOpen: boolean;
  deleteAllBusy: boolean;
  deleteAllError: string;
  onClose: () => void;
  onOpenDeleteAll: () => void;
  onCloseDeleteAll: () => void;
  onDeleteAll: () => void;
};

function Backdrop({ children, className, onMouseDown }: { children: ReactNode; className: string; onMouseDown: (event: MouseEvent<HTMLDivElement>) => void }) {
  return <div className={className} onMouseDown={onMouseDown}>{children}</div>;
}

export default function AdministrationPanel({ google, deleteAllOpen, deleteAllBusy, deleteAllError, onClose, onOpenDeleteAll, onCloseDeleteAll, onDeleteAll }: Props) {
  const closeSettingsOnBackdrop = (event: MouseEvent<HTMLDivElement>) => {
    if (event.target === event.currentTarget) onClose();
  };
  const closeDeleteAllOnBackdrop = (event: MouseEvent<HTMLDivElement>) => {
    if (event.target === event.currentTarget && !deleteAllBusy) onCloseDeleteAll();
  };

  return (
    <>
      {!deleteAllOpen && (
        <Backdrop className="fixed inset-0 z-40 flex items-end md:items-center justify-center bg-black/30 p-4" onMouseDown={closeSettingsOnBackdrop}>
          <section className="bg-white border border-line rounded-[16px] shadow-xl w-full max-w-[380px] p-5">
            <div className="flex items-start justify-between gap-4 mb-5">
              <div>
                <div className="font-semibold text-[18px]">Settings</div>
                <p className="text-[13px] text-muted mt-1">Manage your workspace.</p>
              </div>
              <button type="button" onClick={onClose} aria-label="Close settings" className="w-7 h-7 rounded-lg text-muted hover:bg-panel hover:text-ink">×</button>
            </div>
            {google && (
              <form method="post" action={streamURL("/api/v1/auth/logout")} className="mb-4">
                <button className="rounded-lg border border-line px-4 py-2 text-sm hover:bg-panel">Sign out</button>
              </form>
            )}
            <div className="border-t border-line pt-4">
              <div className="text-[11px] tracking-[0.1em] uppercase text-muted mb-2">Chat history</div>
              <button type="button" onClick={onOpenDeleteAll} className="w-full flex items-center gap-3 rounded-[10px] border border-red-200 bg-white px-3.5 py-3 text-left text-danger hover:bg-red-50 transition">
                <Icon name="Trash2" />
                <span>
                  <span className="block text-[13.5px] font-medium">Delete all chats</span>
                  <span className="block text-[12px] text-danger mt-0.5">Permanently remove every saved conversation</span>
                </span>
              </button>
            </div>
          </section>
        </Backdrop>
      )}

      {deleteAllOpen && (
        <Backdrop className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4" onMouseDown={closeDeleteAllOnBackdrop}>
          <section className="bg-white border border-line rounded-[16px] shadow-xl w-full max-w-[360px] p-6">
            <div className="w-10 h-10 rounded-full bg-red-50 text-danger flex items-center justify-center mb-4"><Icon name="Trash2" /></div>
            <div className="font-semibold text-[18px] mb-1">Delete all chats?</div>
            <p className="text-[13px] leading-[1.5] text-muted mb-2">This permanently removes every saved conversation and cannot be undone.</p>
            <p className="text-[12px] text-muted mb-5">Your indexed documents will not be affected.</p>
            {deleteAllError && <p className="text-[12px] text-danger mb-3">{deleteAllError}</p>}
            <div className="flex justify-end gap-2">
              <button type="button" onClick={onCloseDeleteAll} disabled={deleteAllBusy} className="text-[13.5px] text-muted border border-line rounded-lg px-3.5 py-2 hover:bg-panel transition disabled:opacity-50">Cancel</button>
              <button type="button" onClick={onDeleteAll} disabled={deleteAllBusy} className="text-[13.5px] text-white bg-danger rounded-lg px-3.5 py-2 flex items-center gap-2 hover:bg-red-800 transition disabled:opacity-60">
                {deleteAllBusy ? "Deleting…" : "Delete all"}
              </button>
            </div>
          </section>
        </Backdrop>
      )}
    </>
  );
}
