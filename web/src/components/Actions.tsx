// Windows used from several screens: a yes or no question, a text to share, and the diagnostic file.
import { useState, type ReactNode } from "react";
import { api, type Fault } from "../api.ts";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { shareURL } from "../share.ts";
import { CopyButton, FaultBanner, Waiting, type Tone } from "./Bits.tsx";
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

/** The button of every screen where something failed, and its window: the file is read here before it is sent to anybody. */
export function Diagnostic({ id }: { id?: number }) {
  const { i18n: { t } } = useApp();
  const [open, setOpen] = useState<"" | "file" | "github">("");
  const close = () => setOpen("");
  return (
    <>
      <button type="button" className="btn" onClick={() => setOpen("file")}><Icon name="documents" size={16} />{t("diag.title")}</button>
      {open === "file" && <DiagnosticDialog onGitHub={() => setOpen("github")} onClose={close} />}
      {open === "github" && <ShareDialog kind="problem" id={id} onClose={close} />}
    </>
  );
}

function DiagnosticDialog({ onGitHub, onClose }: { onGitHub: () => void; onClose: () => void }) {
  const { i18n: { t } } = useApp();
  const read = useLoad(api.report), save = useAction();
  const [path, setPath] = useState("");
  const text = read.data?.text;
  return (
    <Dialog wide title={t("diag.title")} onClose={onClose} actions={<>
      <button type="button" className="btn" onClick={onGitHub}><Icon name="link" size={16} />{t("diag.github")}</button>
      {text && <>
        <CopyButton text={text} label={t("share.copy")} />
        <button type="button" className="btn primary" disabled={save.busy} onClick={() => save.run(async () => setPath((await api.saveReport()).path))}><Icon name="download" size={16} />{t("diag.save")}</button></>}</>}>
      <p>{t("diag.text")}</p>
      {text ? <label className="field"><span>{t("diag.label")}</span><textarea rows={12} value={text} readOnly spellCheck={false} /></label>
        : <>{!read.fault && <p className="small mute">{t("diag.reading")}</p>}<Waiting fault={read.fault} onRetry={read.reload} /></>}
      {save.fault && <FaultBanner fault={save.fault} />}
      <p role="status" className="small ok-text">{path && <><Icon name="check" size={14} /> {t("diag.saved")} <code>{path}</code></>}</p>
    </Dialog>
  );
}

/** A fault of a trial or of a model, with the way to have it understood. */
export const TrialFault = ({ fault, id, tone, onClose }: { fault: Fault; id?: number; tone?: Tone; onClose?: () => void }) => (
  <FaultBanner fault={fault} tone={tone} onClose={onClose} action={<Diagnostic id={id} />} />
);
