import { useState } from "react";
import { api, type Card, type PC } from "../api.ts";
import { Banner, FaultBanner, Page, Tag, Waiting } from "../components/Bits.tsx";
import Help from "../components/Help.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { go } from "../route.ts";

export default function PcScreen() {
  const { i18n, pc, setPC, learn } = useApp();
  const { t, n, size } = i18n;
  const first = useLoad(async () => { if (pc) return; const d = await api.pc(); learn(d.present ?? []); setPC(d); });
  const again = useAction();
  const [said, setSaid] = useState(false);
  if (!pc) return <Page title={t("step.pc")}><Waiting fault={first.fault} onRetry={first.reload} /></Page>;

  const m = pc.machine, cards = m.cards ?? [], programs = (m.programs ?? []).filter((p) => p.used_mib !== 0), present = pc.present ?? [];
  const own = cards.filter((c) => c.kind !== "shared"), main = own.reduce<Card | null>((a, c) => (!a || c.total_mib > a.total_mib ? c : a), null);
  const held = pc.where === "card" ? (pc.warnings ?? []).find((w) => w.code === "card.busy") : undefined;
  const kind = held && pc.fits_mib >= 0 && pc.fits_mib < 1024 ? "busy" /* no model of the list is that small */ : pc.fits_mib < 0 ? (pc.where === "card" ? "unknown" : "blind") : pc.fits_mib === 0 ? "nothing" : pc.where === "card" ? "card" : "ram";
  const sub = kind === "ram" && cards.length > 0 && !main ? "integrated" : kind === "blind" ? "unknown" : kind;
  const warnings = (pc.warnings ?? []).filter((w) => w.code !== "card.unmonitored" && !(kind === "busy" && w === held));
  const reread = () => again.run(async () => { setSaid(false); const d = await api.readPC(); learn(d.present ?? []); setPC(d); setSaid(true); });

  return (
    <Page title={t(`pc.title.${kind}`, { x: size(pc.fits_mib) })} sub={sub === "busy" ? i18n.fault(held!) : t(`pc.sub.${sub}`)}
      actions={<>
        <button type="button" className="btn" onClick={reread} disabled={again.busy}><Icon name="reload" size={16} />{again.busy ? t("common.loading") : t("pc.reread")}</button>
        <span className="sr-only" role="status">{said ? t("pc.reread.done") : ""}</span>
        <button type="button" className="btn primary" onClick={() => go("need")}>{t("pc.next")}<Icon name="next" size={16} /></button>
      </>}>
      {again.fault && <FaultBanner fault={again.fault} />}
      {warnings.map((w) => <FaultBanner key={w.code} fault={w} tone="warn" />)}
      <Memory pc={pc} card={main} />
      {!m.monitored && own.length > 0 && <Banner tone="warn"><strong>{t("pc.unmonitored.title")}</strong> {i18n.fault({ code: "card.unmonitored" })}</Banner>}
      <div className="split">
        <section>
          <h2>{t("step.pc")}</h2>
          <dl className="facts">
            <div><dt>{cards.length > 1 ? t("pc.cards") : t("pc.card")}</dt><dd>{cards.length === 0 ? t(m.cards_unread ? "pc.unreadable" : "pc.card.none") : cards.map((c) => (
              <span key={c.id} className="block">{c.name}{c.kind === "shared" && <small className="mute"> ({t("pc.card.integrated")})</small>}{c.kind === "unified" && <small className="mute"> ({t("pc.card.unified", { x: size(c.total_mib) })})</small>}</span>))}</dd></div>
            <div><dt>{t("pc.ram")} <Help id="ram" /></dt><dd>{m.ram_total_mib < 0 ? t("pc.unreadable") : m.ram_free_mib < 0 ? size(m.ram_total_mib) : t("pc.freeOf", { a: size(m.ram_free_mib), b: size(m.ram_total_mib) })}</dd></div>
            <div><dt>{t("pc.disk")}</dt><dd>{m.disk_free_mib < 0 ? t("pc.unreadable") : t("pc.free", { x: size(m.disk_free_mib) })}</dd></div>
            <div><dt>{t("pc.cpu")}</dt><dd>{m.cpu || t("common.unknown")}</dd></div>
            <div><dt>{t("pc.system")}</dt><dd>{m.os_version || m.os}</dd></div>
          </dl>
        </section>
        <div className="stack">
          {own.length > 0 && (m.monitored || programs.length > 0) && (
            <section>
              <h2>{t("pc.programs.title")}</h2>
              {programs.length === 0 ? <p className="mute">{t("pc.programs.none")}</p> : <>
                <ul className="plain lines">{programs.slice(0, 4).map((p) => <li key={p.name}><span>{p.name.replace(/\.exe$/i, "")}</span><span className="n">{p.used_mib < 0 ? t("pc.unreadable") : size(p.used_mib)}</span></li>)}</ul>
                <p className="small mute">{t("pc.programs.hint")}</p></>}
            </section>
          )}
          {present.length > 0 && (
            <details className="fold"><summary>{n("pc.present", present.length)}</summary>
              <ul className="plain lines">{present.map((p) => <li key={p.id}><span>{p.name} <Tag>{p.ours ? t("pc.present.ours") : t("pc.present.yours")}</Tag></span><span className="n">{size(p.size_mib)}</span></li>)}</ul>
            </details>
          )}
        </div>
      </div>
    </Page>
  );
}

/** The memory that decides: what is taken, what is free, and the biggest model that fits. On a Mac, the only one there is. */
function Memory({ pc, card }: { pc: PC; card: Card | null }) {
  const { i18n: { t, size } } = useApp();
  const m = pc.machine;
  const onCard = pc.where === "card" && card !== null && card.kind !== "unified";
  const total = onCard ? card.total_mib : m.ram_total_mib, free = onCard ? card.free_mib : m.ram_free_mib;
  if (total <= 0) return null;
  const known = free >= 0, used = known ? total - free : 0;
  const pct = (x: number) => `${Math.max(0, Math.min(100, (100 * x) / total))}%`;
  return (
    <section className="panel memory">
      <div className="memory-head"><h2>{onCard ? t("pc.vram") : t("pc.ram")} <Help id={onCard ? "vram" : "ram"} /></h2><span className="n">{size(total)}</span></div>
      <div className="meter" aria-hidden="true">
        {known && <i className="used" style={{ width: pct(used) }} />}
        {pc.fits_mib > 0 && <i className="fits" style={{ left: pct(used), width: pct(pc.fits_mib) }} />}
      </div>
      <div className="meter-key">
        <span><i className="swatch used" />{known ? t("pc.used", { x: size(used) }) : t("pc.usedUnknown")}</span>
        {pc.fits_mib > 0 && <span><i className="swatch fits" />{t("pc.fitsMark", { x: size(pc.fits_mib) })} <Help id="model" /></span>}
        {known && <span className="mute">{t("pc.free", { x: size(free) })}</span>}
      </div>
    </section>
  );
}
