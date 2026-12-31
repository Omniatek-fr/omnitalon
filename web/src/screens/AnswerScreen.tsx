import { useEffect, useState } from "react";
import { api, type Answer, type Fault, type Launched, type Option, type Present, type Shell } from "../api.ts";
import { ShareDialog, TrialFault } from "../components/Actions.tsx";
import { Banner, CopyButton, FaultBanner, Page, Radios, Waiting } from "../components/Bits.tsx";
import Dialog from "../components/Dialog.tsx";
import Help from "../components/Help.tsx";
import Icon from "../components/Icon.tsx";
import { hue, useAction, useApp, useLoad } from "../hooks.ts";
import { go, href } from "../route.ts";

export default function AnswerScreen({ id }: { id?: number }) {
  const { i18n } = useApp();
  const { t } = i18n;
  const read = useLoad(() => api.answer(id), [id]);
  const a = read.data;
  if (!a) {
    if (read.fault && /^trial\./.test(read.fault.code)) return <Page title={t("answer.empty")} sub={t("answer.empty.d")} actions={<><span /><a className="btn primary" href={href("pc")}>{t("home.new.do")}<Icon name="next" size={16} /></a></>}><></></Page>;
    return <Page title={t("step.answer")}><Waiting fault={read.fault} onRetry={read.reload} /></Page>;
  }
  return <Sheet key={a.trial_id} a={a} reload={read.reload} />;
}

function Sheet({ a, reload }: { a: Answer; reload: () => void }) {
  const { i18n } = useApp();
  const { t, n, need, score, list, out, fault } = i18n;
  const w = a.winner, tied = a.tied ?? [], outs = (a.others ?? []).filter((r) => r.out), notes = (a.notes ?? []).filter((f) => f.code !== "quality.poor"), poor = a.notes?.find((f) => f.code === "quality.poor");
  const [open, setOpen] = useState<"command" | "export" | "share" | "clean" | null>(null);
  const others = [a.faster && (["faster", a.faster] as const), a.fairer && (["fairer", a.fairer] as const)].filter((x) => !!x);
  return (
    <Page title={need(a.need.need, w.name)} sub={<>{t(`answer.where.${w.where}`, { engine: a.engine.split(" ")[0] })} <Help id="engine" /></>}>
      {poor && <Banner tone="warn"><strong>{fault(poor)}</strong></Banner>}
      {a.below && <Banner tone="warn">{t("answer.below", { x: score(a.threshold) })}</Banner>}
      {a.all_slow && <Banner tone="warn">{t("answer.allSlow")}</Banner>}
      <section className="panel answer">
        <Measures a={a} />
        <Gain a={a} />
        <Launch a={a} onCommand={() => setOpen("command")} />
      </section>
      {tied.length > 0 && <p className="note"><Icon name="dash" size={16} /> {t("answer.tied", { x: list(tied) })}</p>}
      {others.length > 0 && (
        <section><h2>{others.length > 1 ? t("answer.others") : t("answer.others.one")}</h2>
          <ul className="plain sheet">{others.map(([k, o]) => <Other key={k} kind={k} o={o} />)}</ul></section>
      )}
      {outs.length > 0 && (
        <details className="fold"><summary>{n("answer.out", outs.length)}</summary>
          <ul className="plain lines">{outs.map((r) => <li key={r.model}><span><strong>{r.name}</strong> <span className="ko-text">{out(r.out!)}</span><small className="block mute">{fault(r.out!)}</small></span></li>)}</ul>
        </details>
      )}
      {notes.length > 0 && <section><h2>{t("answer.notes")}</h2><ul className="notes">{notes.map((f) => <li key={f.code}>{fault(f)}</li>)}</ul></section>}
      <section>
        <h2>{t("answer.next")}</h2>
        <ul className="plain sheet next">
          <li><div><h3>{t("home.details")}</h3><p className="small mute">{t("home.details.d")}</p></div><a className="btn" href={href("details", { id: a.trial_id })}><Icon name="table" size={16} />{t("answer.details")}</a></li>
          <li><div><h3>{t("answer.export")}</h3><p className="small mute">{t("answer.export.d")}</p></div><button type="button" className="btn" onClick={() => setOpen("export")}><Icon name="copy" size={16} />{t("answer.export.do")}</button></li>
          <li><div><h3>{t("answer.share")}</h3><p className="small mute">{t("answer.share.d")}</p></div><button type="button" className="btn" onClick={() => setOpen("share")}><Icon name="share" size={16} />{t("answer.share.do")}</button></li>
          {(a.losers ?? []).length > 0 && <li><div><h3>{t("answer.clean")}</h3><p className="small mute">{n("answer.clean.d", a.losers!.length, { x: list(a.losers!.map((l) => l.name)) })}</p></div><button type="button" className="btn" onClick={() => setOpen("clean")}><Icon name="trash" size={16} />{t("answer.clean.do")}</button></li>}
        </ul>
      </section>
      {open === "command" && <Command a={a} onClose={() => setOpen(null)} />}
      {open === "export" && <ExportDialog id={a.trial_id} onClose={() => setOpen(null)} />}
      {open === "share" && <ShareDialog kind="card" id={a.trial_id} onClose={() => setOpen(null)} />}
      {open === "clean" && <Cleanup losers={a.losers ?? []} onClose={(done) => { setOpen(null); if (done) reload(); }} />}
    </Page>
  );
}

function Measures({ a }: { a: Answer }) {
  const { i18n: { t, took, tps, score, size, num } } = useApp();
  const w = a.winner, color = `var(${hue(w.model)})`, scored = w.score >= 0 && w.asked > 0;
  const before = a.gain_pct > 0 ? w.time_s * (1 + a.gain_pct / 100) : 0;
  const card = w.where === "ram" ? null : (a.machine.cards ?? []).filter((c) => c.kind === "dedicated").sort((x, y) => y.total_mib - x.total_mib)[0];
  const total = card ? card.total_mib : a.machine.ram_total_mib;
  return (
    <div className="measures">
      <div>
        <h2>{t("answer.speed")} <Help id="time" /></h2>
        <p className="big">{t("answer.speed.v", { x: took(w.time_s) })}</p>
        <div className="pair" aria-hidden="true">
          {before > 0 && <span className="pair-row"><span><i className="then" style={{ width: "100%" }} /></span><small>{took(before)}, {t("answer.speed.default")}</small></span>}
          <span className="pair-row"><span><i style={{ width: before ? `${(100 * w.time_s) / before}%` : "100%", background: color }} /></span>{before > 0 && <small>{took(w.time_s)}, {t("answer.speed.tuned")}</small>}</span>
        </div>
        <p className="small mute">{tps(w.write_tps)} <Help id="token" /></p>
      </div>
      <div>
        <h2>{t("answer.quality")} <Help id="margin" /></h2>
        {scored ? <>
          <p className="big">{score(w.score, a.threshold)}</p>
          <div className="track lone" aria-hidden="true">
            <i className="fill" style={{ width: `${w.score * 100}%`, background: color }} />
            {a.threshold > 0 && <i className="thline" style={{ left: `${a.threshold * 100}%` }} />}
            <i className="whisker" style={{ left: `${w.lo * 100}%`, width: `${(w.hi - w.lo) * 100}%` }} />
          </div>
          <p className="small mute">{t("answer.quality.hint", { a: score(w.lo), b: score(w.hi), n: num(w.asked) })}{a.threshold > 0 && <> · {t("bench.threshold", { x: score(a.threshold) })} <Help id="threshold" /></>}</p>
        </> : <>
          <p className={w.first ? "big" : "big mute"}>{w.first ? t("answer.first", w.first) : t("answer.quality.none")}</p>
          <p className="small mute">{w.first ? t("answer.first.hint", w.first) : t("answer.quality.none.hint")}</p>
          <button type="button" className="btn small-btn" onClick={() => { void api.setNeed({ ...a.need, formula: "full" }).then(() => go("plan"), () => go("need")); }}>{t("answer.quality.measure")}</button>
        </>}
      </div>
      <div>
        <h2>{t("answer.memory")} <Help id={card ? "vram" : "ram"} /></h2>
        {w.used_mib > 0 ? <>
          <p className="big">{size(w.used_mib)}</p>
          {total > 0 && <><div className="meter thin" aria-hidden="true"><i style={{ width: `${Math.min(100, (100 * w.used_mib) / total)}%`, background: color }} /></div>
          <p className="small mute">{card ? t("answer.memory.card", { x: size(total) }) : t("answer.memory.ram", { x: size(total) })}</p></>}
        </> : <p className="big mute">{t(w.where === "ram" ? "answer.memory.none" : "pc.unreadable")}</p>}
      </div>
    </div>
  );
}

function Gain({ a }: { a: Answer }) {
  const { i18n: { t, pct } } = useApp();
  return (
    <p className={`gain ${a.gain_pct > 0 ? "up" : ""}`}>
      <Icon name={a.tuned ? "check" : "dash"} size={18} />
      {!a.tuned ? t("answer.gain.untried") : a.gain_pct > 0 ? t("answer.gain", { x: pct(a.gain_pct / 100) }) : t("answer.gain.none")} <Help id="defaults" />
    </p>
  );
}

function Launch({ a, onCommand }: { a: Answer; onCommand: () => void }) {
  const { i18n: { t }, names } = useApp();
  const [on, setOn] = useState<Launched | null>(null);
  const [died, setDied] = useState<Fault | null>(null); // the program says it once
  const [path, setPath] = useState("");
  const act = useAction();
  useEffect(() => {
    let alive = true;
    const read = () => { if (!document.hidden) api.launched().then((l) => { if (alive) { setOn(l); if (l.fault || l.running) setDied(l.fault ?? null); } }, () => {}); };
    read();
    const timer = setInterval(read, 3000);
    return () => { alive = false; clearInterval(timer); };
  }, []);
  const here = on?.running && on.model === a.winner.model;
  const fault = act.fault ?? died;
  return (
    <div className="launch">
      <div className="row">
        {here ? <>
          <a className="btn primary big-btn" href={on.chat_url} target="_blank" rel="noreferrer"><Icon name="chat" size={18} />{t("answer.open")}<span className="sr-only"> ({t("common.newTab")})</span></a>
          <button type="button" className="btn danger" disabled={act.busy} onClick={() => act.run(async () => { await api.stopLaunch(); setOn(await api.launched()); })}><Icon name="stop" size={16} />{t("answer.stop")}</button>
        </> : <button type="button" className="btn primary big-btn" disabled={act.busy || on?.running || on?.starting} onClick={() => act.run(async () => setOn(await api.launch(a.trial_id)))}><Icon name="play" size={18} />{act.busy || on?.starting ? t("answer.launching") : t("answer.launch")}</button>}
        <button type="button" className="btn" onClick={() => act.run(async () => setPath((await api.shortcut(a.trial_id)).path))}><Icon name="shortcut" size={16} />{t("answer.shortcut")}</button>
        <button type="button" className="btn" onClick={onCommand}><Icon name="copy" size={16} />{t("answer.command")}</button>
      </div>
      <div role="status">
        {here && <p className="ok-text small"><Icon name="check" size={16} /> {t("answer.running", { x: a.winner.name })}</p>}
        {on?.running && !here && <p className="small">{t("answer.running.other", { x: names(on.model) })} <button type="button" className="linklike" onClick={() => act.run(async () => { await api.stopLaunch(); setOn(await api.launched()); })}>{t("answer.stop")}</button></p>}
        {path && <p className="small ok-text"><Icon name="check" size={16} /> {t("answer.shortcut.done", { x: path })}</p>}
      </div>
      {here && on.api_url && <div className="api"><span className="small mute">{t("answer.api")} <Help id="api" /></span><code>{on.api_url}</code><CopyButton className="btn small-btn" text={on.api_url} /></div>}
      {fault && <TrialFault fault={fault} id={a.trial_id} />}
    </div>
  );
}

function Other({ kind, o }: { kind: "faster" | "fairer"; o: Option }) {
  const { i18n: { t, took, score } } = useApp();
  return (
    <li className="other"><span className="other-kind"><i className="chip" style={{ background: `var(${hue(o.model)})` }} />{t(`answer.${kind}`)}</span>
      <strong>{o.name}</strong>
      <span className="mute">{t("answer.option.time", { x: took(o.time_s) })}, {o.score >= 0 ? t("answer.option.score", { x: score(o.score) }) : o.first ? t("answer.option.first", o.first) : t("answer.option.unscored")}</span></li>
  );
}

function Command({ a, onClose }: { a: Answer; onClose: () => void }) {
  const { i18n: { t } } = useApp();
  const shells: Shell[] = a.machine.os === "windows" ? ["powershell", "cmd"] : ["bash"];
  const [shell, setShell] = useState<Shell>(shells[0]);
  const read = useLoad(() => api.command(shell, a.trial_id), [shell]);
  return (
    <Dialog wide title={t("answer.command.title")} onClose={onClose} actions={read.data && <CopyButton className="btn primary" text={read.data.text} label={t("answer.command")} />}>
      <p>{t("answer.command.text")}</p>
      {shells.length > 1 && <Radios layout="inline" legend={t("answer.command.shell")} value={shell} onChange={setShell} options={shells.map((s) => ({ value: s, label: t(`shell.${s}`) }))} />}
      {read.data ? <pre className="cmd" tabIndex={0}>{read.data.text}</pre> : <Waiting fault={read.fault} onRetry={read.reload} />}
    </Dialog>
  );
}

function ExportDialog({ id, onClose }: { id: number; onClose: () => void }) {
  const { i18n: { t, settings } } = useApp();
  const [to, setTo] = useState<"ollama" | "lmstudio">("ollama");
  const read = useLoad(() => api.export(to, id), [to]);
  const e = read.data;
  return (
    <Dialog wide title={t("answer.export.title")} onClose={onClose} actions={e && <CopyButton className="btn primary" text={e.text} />}>
      <Radios layout="inline" legend={t("answer.export.to")} value={to} onChange={setTo} options={[{ value: "ollama", label: "Ollama" }, { value: "lmstudio", label: "LM Studio" }]} />
      {!e ? <Waiting fault={read.fault} onRetry={read.reload} /> : <>
        <h3>{t("answer.export.text")}</h3>
        <pre className="cmd" tabIndex={0}>{e.text}</pre>
        <dl className="facts two">
          <div><dt>{t("answer.export.kept")}</dt><dd>{e.kept?.length ? e.kept.map((s) => <span className="block" key={s}><Icon name="check" size={14} /> {settings([s])}</span>) : t("common.none")}</dd></div>
          <div><dt>{t("answer.export.lost")}</dt><dd>{e.lost?.length ? e.lost.map((s) => <span className="block" key={s}><Icon name="cross" size={14} /> {settings([s])}</span>) : t("common.none")}</dd></div>
        </dl></>}
    </Dialog>
  );
}

/** Two looks before anything is deleted: the choice, then the exact list given by the program. */
function Cleanup({ losers, onClose }: { losers: Present[]; onClose: (done: boolean) => void }) {
  const { i18n: { t, size } } = useApp();
  const [picked, setPicked] = useState(losers.map((l) => l.id));
  const [plan, setPlan] = useState<Present[] | null>(null);
  const [done, setDone] = useState(false);
  const act = useAction();
  const sum = (xs: Present[]) => size(xs.reduce((s, x) => s + x.size_mib, 0));
  const flip = (id: string) => setPicked(picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id]);
  return (
    <Dialog title={t("answer.clean.title")} onClose={() => onClose(done)} actions={done ? <button type="button" className="btn primary" onClick={() => onClose(true)}>{t("common.close")}</button> : <>
      <button type="button" className="btn" onClick={() => (plan ? setPlan(null) : onClose(false))}>{plan ? t("nav.back") : t("common.cancel")}</button>
      {!plan ? <button type="button" className="btn primary" disabled={act.busy || !picked.length} onClick={() => act.run(async () => setPlan((await api.cleanup(picked, false)) ?? []))}>{t("answer.clean.check")}</button>
        : plan.length > 0 && <button type="button" className="btn danger" disabled={act.busy} onClick={() => act.run(async () => { await api.cleanup(plan.map((p) => p.id), true); setDone(true); })}><Icon name="trash" size={16} />{t("answer.clean.confirm", { x: sum(plan) })}</button>}
    </>}>
      {done && plan ? <p role="status" className="ok-text"><Icon name="check" size={16} /> {t("answer.clean.done", { x: sum(plan) })}</p>
        : plan ? <><p>{plan.length ? t("answer.clean.list") : t("answer.clean.nothing")}</p><ul className="plain lines">{plan.map((p) => <li key={p.id}><span>{p.name}</span><span className="n">{size(p.size_mib)}</span></li>)}</ul></>
        : <><p>{t("answer.clean.pick")}</p><ul className="plain lines">{losers.map((l) => <li key={l.id}><label className="check"><input type="checkbox" checked={picked.includes(l.id)} onChange={() => flip(l.id)} />{l.name}</label><span className="n">{size(l.size_mib)}</span></li>)}</ul></>}
      {act.fault && <FaultBanner fault={act.fault} />}
    </Dialog>
  );
}
