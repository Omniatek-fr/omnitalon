import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { api, type Fault, type Formula, type Plan, type Planned } from "../api.ts";
import { TrialFault } from "../components/Actions.tsx";
import { useBrowse } from "../components/Browse.tsx";
import { Banner, FaultBanner, Page, Progress, Radios, Tag, Waiting } from "../components/Bits.tsx";
import Help from "../components/Help.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { go, href } from "../route.ts";
import { takeRun, useStore } from "../store.ts";

/** Total time of the plan: the trials, and the downloads when their speed is known. */
export function planTime(plan: Plan): { test: number; download: number; known: boolean } {
  const kept = (plan.models ?? []).filter((m) => !m.removed && !m.spare && !m.on_disk);
  return {
    test: plan.formulas?.find((f) => f.formula === plan.need.formula)?.test_s ?? -1,
    download: kept.reduce((s, m) => s + Math.max(0, m.download_s), 0),
    known: kept.every((m) => m.download_s >= 0),
  };
}

export default function PlanScreen() {
  const { i18n, learn, setPC, settings } = useApp();
  const { t, n, dur, size, num, list } = i18n;
  const run = useStore((s) => s.run);
  const plan = useLoad(api.plan);
  const act = useAction(), start = useAction();
  const p = plan.data;
  useEffect(() => { if (p) learn((p.models ?? []).map((m) => m.offer)); }, [p, learn]);

  if (!p) return <Page title={t("step.plan")}>{plan.fault?.code === "need.missing"
    ? <FaultBanner fault={plan.fault} tone="warn" action={<a className="btn" href={href("need")}>{t("step.need")}</a>} />
    : <Waiting fault={plan.fault} onRetry={plan.reload} />}</Page>;

  const models = p.models ?? [], kept = models.filter((m) => !m.removed && !m.spare), spares = models.some((m) => m.spare), problems = p.problems ?? [];
  const time = planTime(p), total = time.test < 0 ? -1 : time.test + (time.known ? time.download : 0);
  const open = run && ["running", "stopping", "paused"].includes(run.state) ? run : null;
  const short = p.room.free_mib >= 0 ? p.room.need_mib - p.room.free_mib : 0;
  const noCard = models.length > 0 && models.every((m) => m.fit === "ram");
  const formula = (f: Formula) => act.run(async () => {
    plan.setData({ ...p, need: { ...p.need, formula: f } }); // the choice shows at once, the models follow
    try { await api.setNeed({ ...p.need, formula: f }); } finally { await plan.reload(); }
  });
  const processor = (on: boolean) => act.run(async () => { await api.setNeed({ ...p.need, processor: on }); await plan.reload(); });
  const reread = () => act.run(async () => { setPC(await api.readPC()); await plan.reload(); });
  /** What helps against a problem: only the ways that work are offered. */
  const ways = (f: Fault) => f.code === "net.offline" ? <button type="button" className="btn" onClick={plan.reload}><Icon name="reload" size={16} />{t("common.retry")}</button>
    : f.code === "disk.gone" || f.code === "disk.room" ? <div className="row">
      {f.code === "disk.gone" && <button type="button" className="btn" disabled={act.busy} onClick={reread}><Icon name="reload" size={16} />{t("common.retry")}</button>}
      <a className="btn" href={href("settings", { from: "plan" })}>{t("plan.folder.change")}</a>
    </div>
    : f.code === "card.busy" || f.code === "plan.empty" ? <div className="row">
      {f.code === "card.busy" && <button type="button" className="btn" disabled={act.busy} onClick={reread}><Icon name="reload" size={16} />{t("pc.reread")}</button>}
      {f.params?.processor === true && <button type="button" className="btn" disabled={act.busy} onClick={() => processor(true)}>{t("plan.useProcessor")}</button>}
      {f.params?.shorter === true && <a className="btn" href={href("need")}>{t("plan.shorter")}</a>}
    </div> : undefined;
  const change = (f: () => Promise<Plan>) => act.run(async () => plan.setData(await f()));
  const launch = () => start.run(async () => { await takeRun(api.start); go("trials"); });

  return (
    <Page title={kept.length ? n("plan.title", kept.length, { x: total < 0 ? "" : t("common.about", { x: dur(total) }) }).replace(/, $/, "") : t("plan.title.empty")}
      sub={kept.length ? (spares ? t("plan.sub.spares", { x: list(kept.map((m) => m.offer.name)) }) : t("plan.sub")) : problems[0]?.code === "card.busy" ? undefined : t("plan.sub.empty")}
      actions={<>
        <a className="btn" href={href("need")}><Icon name="back" size={16} />{t("nav.back")}</a>
        {kept.length > 0 && !problems.length && <span className="gobar-note small mute">{t("plan.keepOpen")}</span>}
        <button type="button" className="btn primary" disabled={start.busy || act.busy || !!open || !kept.length || problems.length > 0} onClick={launch}>
          <Icon name="play" size={16} />{start.busy ? t("plan.start.busy") : t("plan.start")}</button>
      </>}>
      {open && <Banner tone="info" action={<a className="btn" href={href("trials")}>{t("run.follow")}</a>}>{t("run.elsewhere.block")}</Banner>}
      {start.fault && (start.fault.code === "trial.open" ? <FaultBanner fault={start.fault} action={<a className="btn" href={href("trials")}>{t("run.follow")}</a>} /> : <TrialFault fault={start.fault} />)}
      {act.fault && <FaultBanner fault={act.fault} />}
      {problems.map((f) => <FaultBanner key={f.code} fault={f} tone="warn" action={ways(f)} />)}
      {p.need.processor && <Banner tone="info" action={<button type="button" className="btn" disabled={act.busy} onClick={() => processor(false)}>{t("plan.useCard")}</button>}>{t("plan.onProcessor")}</Banner>}

      <Radios layout="cards" legend={<>{t("plan.formula")} <Help id="formula" /></>} value={p.need.formula} onChange={formula}
        options={(p.formulas ?? []).map((f) => ({
          value: f.formula, label: t(`plan.${f.formula}`), hint: t(`plan.${f.formula}.d`), badge: f.formula === "full" ? <Tag>{t("plan.advised")}</Tag> : undefined,
          note: f.test_s >= 0 ? <span className="choice-fig n">{t("common.about", { x: dur(f.test_s) })}</span> : undefined,
        }))} />
      {noCard && <p className="small mute">{t("plan.cpuTimes")}</p>}

      <section aria-busy={act.busy || plan.busy}>
        <div className="spread"><h2>{t("plan.models")} <Help id="model" /></h2><span className="small mute">{t("plan.ctx", { x: t("unit.tokens", { x: num(p.ctx) }) })} <Help id="ctx" /></span></div>
        {models.length > 0 && <ul className="plain sheet">{models.map((m) => <Row key={m.offer.id} m={m} onFlip={() => { if (!act.busy) void change(() => (m.removed ? api.restoreModel(m.offer.id) : api.removeModel(m.offer.id))); }} />)}</ul>}
        {kept.length > 0 && (
          <div className="room">
            <Progress done={p.room.need_mib} total={p.room.free_mib} label={t("pc.disk")} />
            <span className="small">{p.room.need_mib > 0 ? t("plan.room", { x: size(p.room.need_mib) }) : t("plan.room.none")}{p.room.free_mib >= 0 && t("plan.room.free", { x: size(p.room.free_mib) })}
              {short > 0 && <strong className="ko-text"> {t("plan.room.short", { x: size(short) })}</strong>}
              {time.test >= 0 && p.room.need_mib > 0 && <span className="mute"> · {time.known ? t("plan.time.download", { x: dur(time.download) }) : t("plan.time.noSpeed")}</span>}</span>
          </div>
        )}
        {kept.length > 0 && settings && <p className="small mute where">{t("plan.folder", { x: settings.folder })} · <a href={href("settings", { from: "plan" })}>{t("plan.folder.change")}</a></p>}
        <AddModel onAdded={plan.setData} />
      </section>
    </Page>
  );
}

function Row({ m, onFlip }: { m: Planned; onFlip: () => void }) {
  const { i18n: { t, has, size, dur } } = useApp();
  const o = m.offer, bytes = (o.files ?? []).reduce((s, f) => s + f.size, 0) / 1048576;
  const reason = /^reason\./.test(o.reason) && has(o.reason) ? o.reason : o.id.startsWith("user/") ? "reason.user" : "reason.default";
  return (
    <li className={`model ${m.removed ? "off" : ""}`}>
      <div className="model-main">
        <h3>{o.name} {o.quant && <small className="mute">{o.quant} <Help id="quant" /></small>}{m.removed ? <Tag>{t("plan.removed")}</Tag> : m.spare && <Tag>{t("plan.spare")}</Tag>}</h3>
        <p className="small mute meta">
          <span className="why">{t(reason)}{o.source_url && <> <a className="small" href={o.source_url} target="_blank" rel="noreferrer">{t("plan.source")}<Icon name="link" size={13} /><span className="sr-only"> ({o.name}, {t("common.newTab")})</span></a></>}</span>
          <span className={m.fit === "spill" ? "warn-text" : ""}><Icon name={m.fit === "spill" ? "alert" : "check"} size={14} /> {t(`plan.fit.${m.fit}`)}{m.fit === "spill" && <> <Help id="spill" /></>}</span>
          {!m.lang_ok && <span className="warn-text"><Icon name="alert" size={14} /> {t("plan.langNo")}</span>}
          {!o.license.free && o.license.url && <a href={o.license.url} target="_blank" rel="noreferrer">{t("plan.licence", { x: o.license.id })}<Icon name="link" size={13} /><span className="sr-only"> ({t("common.newTab")})</span></a>}
          {m.spare && <span>{t("plan.spare.d")}</span>}
        </p>
      </div>
      <div className="model-size"><span className="val">{size(bytes)}</span><small className="mute">{m.on_disk ? t("plan.onDisk") : m.download_s >= 0 ? t("plan.download", { x: dur(m.download_s) }) : t("plan.download.unknown")}</small></div>
      <button type="button" className="btn small-btn" onClick={onFlip} aria-label={t(m.removed ? "plan.restoreX" : "plan.removeX", { x: o.name })}>{t(m.removed ? "plan.restore" : "plan.remove")}</button>
    </li>
  );
}

function AddModel({ onAdded }: { onAdded: (p: Plan) => void }) {
  const { i18n: { t } } = useApp();
  const [path, setPath] = useState(""), id = useId();
  const add = useAction(), submit = useRef<HTMLButtonElement>(null);
  const browse = useBrowse("model", path, add, submit, setPath);
  // Windows copies a path between quotes
  const send = (e: FormEvent) => { e.preventDefault(); void add.run(async () => { onAdded(await api.addModel(path.trim().replace(/^"(.*)"$/, "$1"))); setPath(""); }); };
  return (
    <details className="fold"><summary>{t("plan.add")}</summary>
      <form className="add" onSubmit={send}>
        <div className="field"><span><label htmlFor={id}>{t("plan.add.label")}</label> <Help id="gguf" /></span><input id={id} type="text" value={path} onChange={(e) => setPath(e.target.value)} spellCheck={false} autoComplete="off" /></div>
        {browse.button}
        <button ref={submit} type="submit" className="btn" disabled={add.busy || !path.trim()}><Icon name="plus" size={16} />{t("plan.add.do")}</button>
      </form>
      {browse.note}
      {add.fault && <FaultBanner fault={add.fault} />}
      <p className="small mute">{t("plan.add.hint")}</p>
    </details>
  );
}
