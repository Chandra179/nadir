import { useEffect, useRef, type ReactNode } from "react";

export default function Dialog({ label, onClose, children, drawer = false }: {
  label: string;
  onClose: () => void;
  children: ReactNode;
  drawer?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  return (
    <dialog ref={ref} aria-label={label} onCancel={onClose}
      onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}
      className={drawer ? "drawer" : "m-auto w-[460px] max-w-[92vw] rounded-2xl shadow-xl"}>
      {children}
    </dialog>
  );
}
