import { useLayoutEffect, useRef, type ReactNode } from "react";

export default function Dialog({ label, onClose, children, drawer = false, busy = false, panel = false }: {
  label: string;
  onClose: () => void;
  children: ReactNode;
  drawer?: boolean;
  panel?: boolean;
  busy?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  return (
    <dialog ref={ref} aria-label={label} onCancel={(event) => { event.preventDefault(); if (!busy) onClose(); }}
      onClick={(event) => { if (!busy && event.target === event.currentTarget) onClose(); }}
      className={panel ? "m-0 ml-auto h-dvh max-h-none w-full max-w-[42rem] overflow-hidden shadow-2xl" : drawer ? "drawer" : "m-auto w-[420px] max-w-[92vw] rounded-2xl border border-black/5 shadow-lg"}>
      {children}
    </dialog>
  );
}
