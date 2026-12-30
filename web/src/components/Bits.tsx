import { useId, useRef, useState, type ReactNode } from "react";
import type { Fault } from "../api.ts";
import { useT } from "../hooks.ts";
import Icon, { type IconName } from "./Icon.tsx";

export type Tone = "ok" | "warn" | "ko" | "info";
const TONE_ICON: Record<Tone, IconName> = { ok: "check", warn: "alert", ko: "alert", info: "dash" };

export function Banner({ tone, children, action, onClose, alert }: { tone: Tone; children: ReactNode; action?: ReactNode; onClose?: () => void; alert?: boolean }) {
  const { t } = useT();
  return (
    <div className={`banner ${tone}`} role={alert ? "alert" : undefined}>
      {tone !== "info" && <Icon name={TONE_ICON[tone]} size={18} />}
      <div className="grow">{children}</div>
      {action}
      {onClose && <button type="button" className="bare" aria-label={t("common.dismiss")} onClick={onClose}><Icon name="cross" size={16} /></button>}
    </div>
  );
}

export function FaultBanner({ fault, tone = "ko", action, onClose }: { fault: Fault; tone?: Tone; action?: ReactNode; onClose?: () => void }) {
  return <Banner tone={tone} alert={tone === "ko"} action={action} onClose={onClose}>{useT().fault(fault)}</Banner>;
}

export const Tag = ({ tone, icon, children }: { tone?: Tone; icon?: IconName; children: ReactNode }) => (
  <span className={`tag ${tone ?? ""}`}>{icon && <Icon name={icon} size={12} />}{children}</span>
);

export function Progress({ done, total, label, text }: { done: number; total: number; label: string; text?: string }) {
  const pct = total > 0 ? Math.min(100, (100 * done) / total) : 0;
  return (
    <div className="bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(pct)} aria-valuetext={text}>
      <i style={{ width: `${pct}%` }} />
    </div>
  );
}

/** Page while its data is read, or could not be. */
export function Waiting({ fault, onRetry }: { fault: Fault | null; onRetry: () => void }) {
  const { t } = useT();
  if (!fault) return <div className="waiting" role="status"><span className="skeleton w60" /><span className="skeleton w40" /><span className="skeleton block" /><span className="sr-only">{t("common.loading")}</span></div>;
  return <FaultBanner fault={fault} action={<button type="button" className="btn" onClick={onRetry}><Icon name="reload" size={16} />{t("common.retry")}</button>} />;
}

export type Choice<V extends string> = { value: V; label: string; hint?: string; icon?: IconName; note?: ReactNode; badge?: ReactNode };
/** One question, one answer: native radio buttons under full-size targets. */
export function Radios<V extends string>({ legend, value, options, onChange, layout = "rows" }: {
  legend: ReactNode; value: V | ""; options: Choice<V>[]; onChange: (v: V) => void; layout?: "rows" | "cards" | "inline";
}) {
  const name = useId();
  return (
    <fieldset className={`choices ${layout}`}>
      <legend>{legend}</legend>
      <div className="choices-in">
        {options.map((o) => (
          <label key={o.value} className={`choice ${value === o.value ? "on" : ""}`}>
            <input type="radio" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} />
            {o.icon && <Icon name={o.icon} size={20} />}
            <span className="choice-text"><span className="choice-label">{o.label}{o.badge}</span>{o.hint && <small>{o.hint}</small>}{o.note}</span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}

/** Copies a text; when the browser refuses, says so. */
export function CopyButton({ text, label, className = "btn" }: { text: string | (() => Promise<string>); label?: string; className?: string }) {
  const { t } = useT();
  const [said, setSaid] = useState<"" | "done" | "failed">("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(typeof text === "string" ? text : await text());
      setSaid("done");
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setSaid(""), 2500);
    } catch { setSaid("failed"); }
  };
  return (
    <>
      <button type="button" className={className} onClick={copy}><Icon name={said === "done" ? "check" : "copy"} size={16} />{said === "done" ? t("common.copied") : label ?? t("common.copy")}</button>
      <span role="status" className={said === "failed" ? "small warn-text" : "sr-only"}>{said === "failed" ? t("common.copyFailed") : said === "done" ? t("common.copied") : ""}</span>
    </>
  );
}

export function Switch({ on, label, hint, onFlip, disabled }: { on: boolean; label: string; hint: string; onFlip: () => void; disabled?: boolean }) {
  const { t } = useT();
  const id = useId();
  return (
    <div className="switch-line">
      <button id={id} type="button" role="switch" aria-checked={on} aria-describedby={`${id}h`} className="switch" disabled={disabled} onClick={onFlip}><i aria-hidden="true" /></button>
      <div><label htmlFor={id}><strong>{label}</strong></label> <Tag tone={on ? "ok" : undefined}>{on ? t("settings.on") : t("settings.off")}</Tag><p id={`${id}h`} className="small mute">{hint}</p></div>
    </div>
  );
}

/** A page: its title takes the focus when the screen changes. */
export function Page({ title, sub, children, actions }: { title: ReactNode; sub?: ReactNode; children: ReactNode; actions?: ReactNode }) {
  return (
    <>
      <div className="page">
        <div className="page-head"><h1 tabIndex={-1} id="title">{title}</h1>{sub && <p className="sub">{sub}</p>}</div>
        {children}
      </div>
      {actions && <div className="gobar"><div className="gobar-in">{actions}</div></div>}
    </>
  );
}
