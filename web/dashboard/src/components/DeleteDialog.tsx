import Dialog from "./Dialog";

type Props = {
  chatTitle?: string;
  busy?: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: () => void;
};

export default function DeleteDialog({ chatTitle, busy, error, onCancel, onConfirm }: Props) {
  const all = chatTitle === undefined;
  const heading = all ? "Delete all chats?" : "Delete chat?";
  return (
    <Dialog label={heading} onClose={onCancel} busy={busy}>
      <section className="p-5 sm:p-6">
        <h2 className="font-semibold tracking-tight text-lg">{heading}</h2>
        <p className="mt-2 text-sm leading-relaxed text-muted">
          {all ? "All saved chats will be permanently deleted. Your documents will stay in your workspace." : (
            <>This will permanently delete <strong className="font-medium text-ink wrap-anywhere">“{chatTitle}”</strong>.</>
          )}
        </p>
        {error && <p role="alert" className="text-sm text-danger mt-3">{error}</p>}
        <div className="mt-6 flex justify-end gap-2 text-sm font-medium">
          <button type="button" disabled={busy} onClick={onCancel} className="rounded-xl border border-line px-4 py-2 hover:bg-panel disabled:opacity-50">
            Cancel
          </button>
          <button type="button" disabled={busy} onClick={onConfirm} className="rounded-xl bg-danger px-4 py-2 text-white hover:bg-red-800 disabled:opacity-60">
            {busy ? "Deleting…" : all ? "Delete all" : "Delete"}
          </button>
        </div>
      </section>
    </Dialog>
  );
}
