import { useEffect, useId, useState } from "react";
import { createPortal } from "react-dom";
import { useT } from "../hooks.ts";
import type { Key } from "../i18n.ts";
import Dialog from "./Dialog.tsx";

export type HelpID = Key extends infer K ? (K extends `help.${infer I}.t` ? I : never) : never;
const W = 280, GAP = 8;

/** The "?" of a technical term: the essential on hover or focus, the rest on click. */
export default function Help({ id }: { id: HelpID }) {
  const { t } = useT();
  const bubbleID = useId();
  const [at, setAt] = useState<{ x: number; y: number; up: boolean } | null>(null);
  const [open, setOpen] = useState(false);
  const title = t(`help.${id}.t`), short = t(`help.${id}.s`);
  const show = (e: { currentTarget: Element }) => {
    const r = e.currentTarget.getBoundingClientRect();
    const up = r.bottom + 130 > innerHeight;
    setAt({ x: Math.max(GAP, Math.min(r.left + r.width / 2 - W / 2, innerWidth - W - GAP)), y: up ? r.top - GAP : r.bottom + GAP, up });
  };
  const hide = () => setAt(null);
  useEffect(() => {
    if (!at) return;
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") hide(); };
    addEventListener("scroll", hide, true);
    addEventListener("keydown", key);
    return () => { removeEventListener("scroll", hide, true); removeEventListener("keydown", key); };
  }, [at]);
  return (
    <>
      <button type="button" className="help" aria-label={t("help.open", { x: title })} aria-haspopup="dialog" aria-describedby={at ? bubbleID : undefined}
        onMouseEnter={show} onMouseLeave={hide} onFocus={(e) => { if (!open) show(e); /* else the window closes and gives the focus back */ }} onBlur={hide}
        onClick={(e) => { e.preventDefault(); e.stopPropagation(); hide(); setOpen(true); }}>?</button>
      {at && createPortal(<div className={`bubble ${at.up ? "up" : ""}`} role="tooltip" id={bubbleID} style={{ left: at.x, top: at.y, width: W }}>{short}</div>, document.body)}
      {open && <Dialog title={title} onClose={() => setOpen(false)}><p><strong>{short}</strong></p><p>{t(`help.${id}.m`)}</p></Dialog>}
    </>
  );
}
