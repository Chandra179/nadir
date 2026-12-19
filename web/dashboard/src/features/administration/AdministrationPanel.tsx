import DeleteDialog from "../../components/DeleteDialog";
import Dialog from "../../components/Dialog";
import Icon from "../../components/Icon";
import { streamURL } from "../../lib/http";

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

export default function AdministrationPanel({ google, deleteAllOpen, deleteAllBusy, deleteAllError, onClose, onOpenDeleteAll, onCloseDeleteAll, onDeleteAll }: Props) {
  if (deleteAllOpen) {
    return <DeleteDialog busy={deleteAllBusy} error={deleteAllError} onCancel={onCloseDeleteAll} onConfirm={onDeleteAll} />;
  }
  return (
    <Dialog label="Settings" onClose={onClose}>
      <section className="p-5">
        <div className="flex items-center justify-between mb-4">
          <h2 className="font-semibold text-lg">Settings</h2>
          <button type="button" onClick={onClose} aria-label="Close settings" className="rounded-lg p-2 text-muted hover:bg-panel">
            <Icon name="X" />
          </button>
        </div>
        {google && (
          <form method="post" action={streamURL("/api/v1/auth/logout")} className="mb-4">
            <button className="rounded-lg border border-line px-4 py-2 text-sm hover:bg-panel">Sign out</button>
          </form>
        )}
        <div className="border-t border-line pt-4">
          <h3 className="text-xs font-medium text-muted mb-2">Chat history</h3>
          <button type="button" onClick={onOpenDeleteAll} className="flex w-full items-center gap-2 rounded-lg p-2 text-sm text-danger hover:bg-red-50">
            <Icon name="Trash2" size={16} /> Delete all chats
          </button>
        </div>
      </section>
    </Dialog>
  );
}
