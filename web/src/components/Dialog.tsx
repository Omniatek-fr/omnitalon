import { useEffect, useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useT } from "../hooks.ts";
import Icon from "./Icon.tsx";

/** A window over the page: Escape, the cross or a click beside it close it, and the focus goes back where it was. */
export default function Dialog({ title, onClose, children, actions, wide }: { title: string; onClose: () => void; children: ReactNode; actions?: ReactNode; wide?: boolean }) {
  const { t } = useT();
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const back = document.activeElement as HTMLElement | null;
    ref.current?.showModal();
    return () => { if (back?.isConnected) back.focus({ preventScroll: true }); };
  }, []);
  return createPortal(
    <dialog ref={ref} className={`dialog ${wide ? "wide" : ""}`} aria-labelledby={id} onClose={onClose} onMouseDown={(e) => { if (e.target === ref.current) { e.preventDefault(); ref.current?.close(); } }}>
      <div className="dialog-in">
        <header><h2 id={id}>{title}</h2>
          <button type="button" className="bare" aria-label={t("common.close")} onClick={() => ref.current?.close()}><Icon name="cross" size={18} /></button></header>
        {children}
        {actions && <footer className="row end">{actions}</footer>}
      </div>
    </dialog>, document.body);
}
