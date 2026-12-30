// Windows used from several screens: a yes or no question, and a text to share.
import { useState, type ReactNode } from "react";
import { api } from "../api.ts";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { shareURL } from "../share.ts";
import { CopyButton, FaultBanner, Waiting } from "./Bits.tsx";
import Dialog from "./Dialog.tsx";
import Icon from "./Icon.tsx";

export function Confirm({ title, text, keep, act, onAct, onClose }: { title: string; text: string; keep: string; act: ReactNode; onAct: () => Promise<void>; onClose: () => void }) {
  const go = useAction();
  return (
    <Dialog title={title} onClose={onClose} actions={<>
      <button type="button" className="btn" onClick={onClose}>{keep}</button>
      <button type="button" className="btn danger" disabled={go.busy} onClick={() => go.run(async () => { await onAct(); onClose(); })}>{act}</button></>}>
      <p>{text}</p>
      {go.fault && <FaultBanner fault={go.fault} />}
    </Dialog>
  );
}

export function ShareDialog({ kind, id, onClose }: { kind: "card" | "problem"; id?: number; onClose: () => void }) {
  const { i18n: { t, lang } } = useApp();
  const [text, setText] = useState<string | null>(null);
  const read = useLoad(async () => { const s = await api.share(kind, lang, id); setText(s.text); return s; });
  const s = read.data;
  return (
    <Dialog wide title={t(`share.title.${kind}`)} onClose={onClose} actions={s && text !== null && <>
      {s.url && <a className="btn" href={shareURL(s, text)} target="_blank" rel="noreferrer"><Icon name="link" size={16} />{t("share.open")}</a>}
      <CopyButton className="btn primary" text={text} label={t("share.copy")} /></>}>
      <p>{t("share.text")}</p>
      {!s || text === null ? <Waiting fault={read.fault} onRetry={read.reload} />
        : <label className="field"><span>{t("share.label")}</span><textarea rows={12} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} /></label>}
    </Dialog>
  );
}
