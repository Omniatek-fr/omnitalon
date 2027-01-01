import { lazy, Suspense, useState, type ReactNode } from "react";
import { api, type Answer, type Details as D, type Family, type Ranked, type Tuning } from "../api.ts";
import Bench from "../components/Bench.tsx";
import { CopyButton, Page, Tag, Waiting } from "../components/Bits.tsx";
import Help from "../components/Help.tsx";
import { hue, useApp, useLoad } from "../hooks.ts";
import type { Key } from "../i18n.ts";
import { href } from "../route.ts";

const ScoreTimeChart = lazy(() => import("../components/Chart.tsx").then((m) => ({ default: m.ScoreTimeChart })));
const TuningChart = lazy(() => import("../components/Chart.tsx").then((m) => ({ default: m.TuningChart })));

const TABS = ["models", "tuning", "families", "conditions"] as const;
type Tab = (typeof TABS)[number];

export default function Details({ id, tab }: { id?: number; tab: string | null }) {
  const { i18n: { t, date } } = useApp();
  const read = useLoad(() => api.details(id), [id]);
  const d = read.data, a = d?.answer;
  const at: Tab = (TABS as readonly string[]).includes(tab ?? "") ? (tab as Tab) : "models";
  return (
    <Page title={t("details.title")} sub={a && t("details.sub", { need: a.need.need ? t(`need.${a.need.need}`) : "", x: date(a.at) })}>
      {!d ? <Waiting fault={read.fault} onRetry={read.reload} /> : <>
        <nav className="tabs" aria-label={t("details.tabs")}>{TABS.map((x) => <a key={x} href={href("details", { id, tab: x === "models" ? undefined : x })} aria-current={x === at ? "page" : undefined}>{t(`details.tab.${x}`)}</a>)}</nav>
        {at === "models" && <Models d={d} />}
        {at === "tuning" && <Tunings rows={d.tuning ?? []} />}
        {at === "families" && <Families families={d.families ?? {}} models={d.models ?? []} winner={a?.winner.model} />}
        {at === "conditions" && a && <Conditions a={a} command={d.command ?? []} />}
      </>}
    </Page>
  );
}

const Figure = ({ title, children }: { title: string; children: ReactNode }) => (
  <figure className="panel chart-panel"><figcaption>{title}</figcaption><Suspense fallback={<div className="skeleton block" />}>{children}</Suspense></figure>
);

function Models({ d }: { d: D }) {
  const { i18n: { t, tps, took, size, score, num, out } } = useApp();
  const rows = d.models ?? [], a = d.answer, scored = rows.filter((r) => r.score >= 0 && r.asked > 0 && r.time_s > 0);
  const cell = (label: string, x: number, f: (x: number) => string) => <td className={`n ${x > 0 ? "" : "nil"}`} data-label={label}>{x > 0 ? f(x) : "–"}</td>;
  return (
    <>
      <Bench rows={rows} threshold={a?.threshold} winner={a?.winner.model} tied={a?.tied ?? []} />
      {scored.length > 1 && <Figure title={t("details.chart.xy")}><ScoreTimeChart rows={scored} threshold={a?.threshold ?? 0} /></Figure>}
      <h2>{t("details.table")}</h2>
      <div className="panel wrap"><table className="stackable">
        <thead><tr><th scope="col">{t("bench.model")}</th><th scope="col" className="n">{t("details.score")}</th><th scope="col" className="n">{t("details.asked")}</th><th scope="col" className="n">{t("details.write")} <Help id="token" /></th><th scope="col" className="n">{t("details.read")}</th>
          <th scope="col" className="n">{t("details.first")}</th><th scope="col" className="n">{t("details.time")}</th><th scope="col" className="n">{t("details.mem")}</th></tr></thead>
        <tbody>{rows.map((r) => (
          <tr key={r.model}><th scope="row"><i className="chip" style={{ background: `var(${hue(r.model)})` }} />{r.name}{r.out && <> <Tag tone="ko" icon="cross">{out(r.out)}</Tag></>}</th>
            <td className={`n ${r.out && r.score < 0 ? "nil" : ""}`} data-label={t("details.score")}><span>{r.score >= 0 && r.asked > 0 ? <>{score(r.score, a?.threshold)} {r.lo >= 0 && <small className="mute">{t("unit.range", { a: num(r.lo * 100), b: num(r.hi * 100) })}</small>}</> : t("bench.unscored")}</span></td>
            {cell(t("details.asked"), r.asked, num)}{cell(t("details.write"), r.write_tps, tps)}{cell(t("details.read"), r.read_tps, tps)}{cell(t("details.first"), r.ttft_s, took)}{cell(t("details.time"), r.time_s, took)}{cell(t("details.mem"), r.used_mib, size)}</tr>))}</tbody>
      </table></div>
    </>
  );
}

function Tunings({ rows }: { rows: Tuning[] }) {
  const { i18n: { t, settings, tps, took, pct, out } } = useApp();
  if (!rows.length) return <p className="empty">{t("details.tuning.none")}</p>;
  const rounds = [...new Set(rows.map((r) => r.round))].sort();
  const sign = (g: number) => (Math.abs(g) < 0.05 ? pct(0) : `${g > 0 ? "+" : "−"}${pct(Math.abs(g) / 100, 1)}`);
  return (
    <>
      <p className="mute">{t("details.tuning.rule")} <Help id="defaults" /></p>
      {rounds.map((n) => {
        const of = rows.filter((r) => r.round === n);
        return (
          <section key={n}>
            <h2>{t(n <= 1 ? "details.round.1" : "details.round.2")}</h2>
            <Figure title={t("details.chart.tune")}><TuningChart rows={of} /></Figure>
            <div className="panel wrap"><table className="stackable">
              <thead><tr><th scope="col">{t("details.setting")}</th><th scope="col" className="n">{t("details.gain")}</th><th scope="col" className="n">{t("details.time")}</th><th scope="col" className="n">{t("details.write")}</th><th scope="col" className="n">{t("details.read")}</th><th scope="col">{t("details.state")}</th></tr></thead>
              <tbody>{of.map((r, i) => (
                <tr key={i}><th scope="row">{r.settings?.length ? settings(r.settings) : t("details.start")}</th>
                  <td className="n" data-label={t("details.gain")}>{r.settings?.length && !r.fault ? sign(r.gain_pct) : "–"}</td>
                  <td className="n" data-label={t("details.time")}>{r.time_s > 0 ? took(r.time_s) : "–"}</td><td className="n" data-label={t("details.write")}>{r.write_tps > 0 ? tps(r.write_tps) : "–"}</td><td className="n" data-label={t("details.read")}>{r.read_tps > 0 ? tps(r.read_tps) : "–"}</td>
                  <td data-label={t("details.state")}>{r.fault ? <Tag tone="ko" icon="cross">{out(r.fault)}</Tag> : r.kept ? <Tag tone="ok" icon="check">{t("details.kept")}</Tag> : r.settings?.length ? <Tag>{t("details.notKept")}</Tag> : "–"}</td></tr>))}</tbody>
            </table></div>
          </section>
        );
      })}
    </>
  );
}

function Families({ families, models, winner }: { families: Record<string, Family[]>; models: Ranked[]; winner?: string }) {
  const { i18n: { t, has, num, pct }, names } = useApp();
  const ids = Object.keys(families).filter((id) => families[id]?.length);
  const [picked, setPicked] = useState(winner && ids.includes(winner) ? winner : ids[0]);
  if (!ids.length) return <p className="empty">{t("details.families.none")}</p>;
  const name = (id: string) => models.find((m) => m.model === id)?.name ?? names(id);
  const color = `var(${hue(picked)})`;
  return (
    <>
      <p className="mute">{t("details.families.rule")}</p>
      {ids.length > 1 && <label className="field pick"><span>{t("details.families.model")}</span><select value={picked} onChange={(e) => setPicked(e.target.value)}>{ids.map((id) => <option key={id} value={id}>{name(id)}</option>)}</select></label>}
      <ul className="plain panel families">{families[picked].map((f) => (
        <li key={f.family}><span>{has(`family.${f.family}`) ? t(`family.${f.family}` as Key) : f.family}</span>
          <span className="track" aria-hidden="true"><i className="fill" style={{ width: `${f.asked ? (100 * f.right) / f.asked : 0}%`, background: color }} /></span>
          <span className="val">{f.asked ? pct(f.right / f.asked) : "–"}<small>{t("details.families.of", { a: num(f.right, 1), b: f.asked })}</small></span></li>))}</ul>
    </>
  );
}

function Conditions({ a, command }: { a: Answer; command: string[] }) {
  const { i18n: { t, has, num, size, settings } } = useApp();
  const w = a.winner, m = a.machine;
  const rows: [string, ReactNode][] = [
    [t("details.cond.pc"), [m.os_version || m.os, m.cpu, ...(m.cards ?? []).filter((c) => c.kind !== "unified").map((c) => `${c.name} ${c.total_mib > 0 ? size(c.total_mib) : ""}`), m.ram_total_mib > 0 && `${t("pc.ram")} ${size(m.ram_total_mib)}`].filter(Boolean).join(", ")],
    [t("details.cond.engine"), a.engine],
    [t("details.cond.variant"), has(`variant.${w.variant}`) ? t(`variant.${w.variant}` as Key) : w.variant],
    [t("details.cond.file"), <>{w.name} {w.quant} <Help id="quant" /></>],
    [t("details.cond.ctx"), <>{t("unit.tokens", { x: num(a.ctx) })} <Help id="ctx" /></>],
    [t("details.cond.settings"), settings(w.settings)],
    [t("details.cond.think"), t(w.think ? "details.cond.think.on" : "details.cond.think.off")],
    [t("need.keep"), a.need.shared && a.need.keep_mib ? size(a.need.keep_mib) : ""],
    [t("details.cond.formula"), a.need.formula ? t(`plan.${a.need.formula}`) : ""],
    [t("details.cond.lang"), a.need.test_lang ? t(`need.lang.${a.need.test_lang}`) : ""],
    [t("details.cond.bank"), a.bank],
  ];
  return (
    <>
      <dl className="panel defs">{rows.filter(([, v]) => v).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>
      <p className="note">{t("details.cond.limits")}</p>
      {command.length > 0 && <section><div className="spread"><h2>{t("details.cond.command")}</h2><CopyButton className="btn small-btn" text={command.join(" ")} /></div><pre className="cmd" tabIndex={0}>{command.join(" ")}</pre></section>}
    </>
  );
}
