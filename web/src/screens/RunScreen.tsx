import { useEffect, useRef, useState } from "react";
import { api, type Card, type Formula, type Live, type Phase, type Run } from "../api.ts";
import { Confirm, ShareDialog } from "../components/Actions.tsx";
import Bench from "../components/Bench.tsx";
import { Banner, FaultBanner, Page, Progress } from "../components/Bits.tsx";
import Curve from "../components/Curve.tsx";
import Help from "../components/Help.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp } from "../hooks.ts";
import { go, href } from "../route.ts";
import { active, takeRun, useStore } from "../store.ts";

/** The phases of a formula. Express never measures quality, so it has nothing to check again either. */
export const phasesOf = (f: Formula | ""): Exclude<Phase, "done">[] =>
  f === "express" ? ["engine", "download", "triage", "tune"] : ["engine", "download", "triage", "quality", "tune", "control"];

const THRESHOLD = { fast: 0.75, balanced: 0.85, quality: 0, "": 0 };

export default function RunScreen() {
  const { i18n, names, learn } = useApp();
  const { t, dur } = i18n;
  const run = useStore((s) => s.run), live = useStore((s) => s.live), streaming = useStore((s) => s.streaming);
  const [ask, setAsk] = useState<"stop" | "abandon" | "report" | null>(null);
  const act = useAction();
  // A model that has no result yet is only known by its identifier: the plan has its name.
  const unnamed = active(run) && run && run.model && !run.ranking?.some((r) => r.model === run.model) ? run.model : "";
  const [, named] = useState("");
  useEffect(() => { if (unnamed && names(unnamed) === unnamed.split("/")[0]) api.plan().then((p) => { learn((p.models ?? []).map((m) => m.offer)); named(unnamed); }, () => {}); }, [unnamed, names, learn]);
  const was = useRef(run?.state);
  useEffect(() => {
    // the trial ends under the user's eyes: the answer comes by itself
    if (run?.state === "done" && was.current && was.current !== "done") go("answer", { id: run.id });
    // the button that had the focus is gone with the old state: the title takes it
    if (was.current !== run?.state && document.activeElement === document.body) document.getElementById("title")?.focus({ preventScroll: true });
    was.current = run?.state;
  }, [run?.state, run?.id]);

  if (!run) return <Page title={t("step.trials")}><div className="waiting"><span className="skeleton w60" /><span className="skeleton block" /></div></Page>;
  const model = !run.model || run.model === "engine" ? t("live.engine") : run.ranking?.find((r) => r.model === run.model)?.name ?? names(run.model);
  const running = run.state === "running";
  const phase = run.phase === "done" ? "engine" : run.phase;
  const title = run.state === "running" ? t(`run.title.${run.phase}`, { x: model }) : t(`run.title.${run.state}`);
  const rows = (run.ranking ?? []).filter((r) => r.out || r.time_s > 0 || r.score >= 0);
  const next = run.phase === "download" && run.need.formula === "express" && rows.length > 0; // a spare
  const why = run.state === "running" ? next ? t("run.why.next") : t(`run.why.${run.phase}`) : run.state === "failed" ? undefined : t(`run.why.${run.state}`);
  const open = running || run.state === "stopping" || run.state === "paused";

  return (
    <Page title={title} sub={why} actions={<>
      {(running || run.state === "stopping") && <>
        <button type="button" className="btn danger" disabled={!running} onClick={() => setAsk("stop")}><Icon name="stop" size={16} />{running ? t("run.stop") : t("run.title.stopping")}</button>
        <span className="gobar-note small mute">{t("run.closeTab")}</span></>}
      {run.state === "paused" && <>
        <button type="button" className="btn danger" onClick={() => setAsk("abandon")}>{t("run.abandon")}</button>
        <button type="button" className="btn primary" disabled={act.busy} onClick={() => act.run(async () => { await takeRun(api.resume); })}><Icon name="play" size={16} />{t("run.resume")}</button></>}
      {run.state === "failed" && <>
        <button type="button" className="btn" onClick={() => setAsk("report")}><Icon name="share" size={16} />{t("run.report")}</button>
        <a className="btn primary" href={href("need")}>{t("run.newPlan")}<Icon name="next" size={16} /></a></>}
      {run.state === "done" && <a className="btn primary" href={href("answer", { id: run.id })}>{t("run.see")}<Icon name="next" size={16} /></a>}
      {run.state === "none" && <a className="btn primary" href={href("pc")}>{t("run.newPlan")}<Icon name="next" size={16} /></a>}
    </>}>
      <p className="sr-only" role="status">{running ? t("run.status", { phase: title, model: run.left_s >= 0 ? t("run.left", { x: dur(Math.round(run.left_s / 600) * 600 || 60) }) : "" }) : title}</p>
      {act.fault && <FaultBanner fault={act.fault} />}
      {run.fault && <FaultBanner fault={run.fault} tone={run.state === "failed" ? "ko" : "warn"} />}
      {open && <Phases run={run} phase={phase} live={live} />}
      {open && (
        <div className="split wide-right">
          {running && <Now run={run} live={live} streaming={streaming} />}
          <section>
            <h2>{t("run.ranking")}</h2>
            {rows.length ? <><Bench rows={rows} threshold={THRESHOLD[run.need.priority]} /><p className="small mute">{t("run.ranking.note")}</p></> : <p className="mute">{t("run.ranking.empty")}</p>}
          </section>
        </div>
      )}
      {!open && rows.length > 0 && <section><h2>{t("run.ranking")}</h2><Bench rows={rows} threshold={THRESHOLD[run.need.priority]} /></section>}
      {ask === "stop" && <Confirm title={t("run.stop.title")} text={t("run.stop.text")} keep={t("run.stop.keep")} act={<><Icon name="stop" size={16} />{t("run.stop")}</>} onAct={async () => { await takeRun(api.stop); }} onClose={() => setAsk(null)} />}
      {ask === "abandon" && <Confirm title={t("run.abandon.title")} text={t("run.abandon.text")} keep={t("run.abandon.keep")} act={t("run.abandon")} onAct={async () => { await takeRun(api.abandon); go("need"); }} onClose={() => setAsk(null)} />}
      {ask === "report" && <ShareDialog kind="problem" id={run.id || undefined} onClose={() => setAsk(null)} />}
    </Page>
  );
}

/** The whole trial on one line: what is done, what is running, what is left. */
function Phases({ run, phase, live }: { run: Run; phase: Exclude<Phase, "done">; live: Live | null }) {
  const { i18n: { t, dur, size, unit } } = useApp();
  const list = phasesOf(run.need.formula), at = list.indexOf(phase), d = live?.download;
  const checking = !!d && d.bps < 0 && d.done > 0; // what an interrupted download left is read again
  const text = checking ? t("live.checking") : d ? t("live.download", { a: size(d.done / 1048576), b: size(d.total / 1048576) }) : run.total > 0 ? t("run.stepOf", { a: Math.min(run.done + 1, run.total), b: run.total }) : "";
  const speed = d && d.bps > 0 ? ` · ${unit(d.bps / 1e6, "megabyte-per-second", d.bps < 1e7 ? 1 : 0)}` : "";
  return (
    <section className="panel phases" aria-label={t("run.phases")}>
      <ol>{list.map((p, i) => {
        const state = i < at ? "done" : i === at ? "current" : "todo";
        return <li key={p} className={state} aria-current={i === at ? "step" : undefined}><span className="phase-bar" /><span className="phase-name">{state === "done" && <Icon name="check" size={14} />}{t(`phase.${p}`)}<span className="sr-only"> ({t(`steps.${state}`)})</span></span></li>;
      })}</ol>
      <div className="phase-line">
        <Progress done={d ? d.done : run.done} total={d ? d.total : run.total} label={t(`phase.${phase}`)} text={text} />
        <span className="n">{text}{speed}</span>
        {run.state === "running" && <strong className="n">{run.left_s >= 0 ? t("run.left", { x: t("common.about", { x: dur(run.left_s) }) }) : t("run.left.unknown")}</strong>}
      </div>
    </section>
  );
}

/** What the model is doing this very second. */
function Now({ run, live, streaming }: { run: Run; live: Live | null; streaming: boolean }) {
  const { i18n: { t, num, size, settings } } = useApp();
  const curve = useStore((s) => s.curve);
  const writing = live && (live.phase === "write" || live.phase === "think") && live.tps > 0;
  const loading = run.phase === "download" || run.phase === "engine";
  return (
    <section>
      <h2>{t("run.now")}</h2>
      {!streaming && <Banner tone="info">{t("live.off")}</Banner>}
      {live && <div className="panel now" aria-live="off">
        {!loading && <>
          <div className="now-head">
            <span className="now-fig"><span className="val">{writing ? num(live.tps, live.tps < 20 ? 1 : 0) : "–"}</span> <span className="small mute">{t("unit.tpsShort")} <Help id="token" /></span></span>
            <span className="now-do"><strong>{t(`live.${live.phase}`)}</strong>{live.tokens > 0 && <small className="mute">{t("live.tokens", { x: num(live.tokens) })}</small>}</span>
          </div>
          <Curve values={curve} /></>}
        {run.phase === "tune" && <p className="small">{t("live.setting", { x: settings(run.setting) })}</p>}
        <div className="gauges">
          {(live.cards ?? []).filter((c) => c.kind === "dedicated" || c.kind === "shared" && c.total_mib > 0).map((c) => <CardGauge key={c.id} c={c} alone={live.cards?.length === 1} />)}
          {live.ram_free_mib >= 0 && <div className="gauge"><span className="small mute">{t("live.ramFree")}</span><span className="n">{size(live.ram_free_mib)}</span></div>}
        </div>
      </div>}
    </section>
  );
}

function CardGauge({ c, alone }: { c: Card; alone: boolean }) {
  const { i18n: { t, size, unit, pct } } = useApp();
  const known = c.total_mib > 0 && c.free_mib >= 0, used = c.total_mib - c.free_mib, text = !known ? t("pc.unreadable") : t("common.of", { a: size(used), b: size(c.total_mib) });
  const label = alone ? t("live.cardMem") : c.name;
  return (
    <div className="gauge grow">
      <span className="small mute">{label}</span>
      {known && <Progress done={used} total={c.total_mib} label={label} text={text} />}
      <span className="n">{text}{c.temp_c >= 0 && c.util_pct >= 0 && <small className="mute"> · {t("live.temp", { x: unit(c.temp_c, "celsius"), y: pct(c.util_pct / 100) })}</small>}</span>
    </div>
  );
}
