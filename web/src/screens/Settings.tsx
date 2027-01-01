import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Folder } from "../api.ts";
import { Confirm, Diagnostic } from "../components/Actions.tsx";
import { useBrowse } from "../components/Browse.tsx";
import { FaultBanner, Page, Radios, Waiting } from "../components/Bits.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { href, useRoute } from "../route.ts";
import { quit } from "../store.ts";

export default function Settings() {
  const { i18n: { t }, settings, saveSettings, pc, setPC } = useApp();
  const read = useLoad(async () => { if (!pc) setPC(await api.pc()); });
  const act = useAction(), keep = useRef<HTMLButtonElement>(null), fromPlan = useRoute().q.get("from") === "plan";
  const [folder, setFolder] = useState(settings?.folder ?? "");
  const [saved, setSaved] = useState(false);
  const browse = useBrowse("folder", folder, act, keep, (path) => { setFolder(path); setSaved(false); });
  const [ask, setAsk] = useState<"stop" | null>(null);
  useEffect(() => { if (settings) setFolder(settings.folder); }, [settings]);
  if (!settings) return <Page title={t("settings.title")}><Waiting fault={read.fault} onRetry={read.reload} /></Page>;
  const save = (e: FormEvent) => { e.preventDefault(); setSaved(false); void act.run(async () => { await saveSettings({ ...settings, folder: folder.trim() }); setSaved(true); api.pc().then(setPC, () => {}); }); }; // the room is the one of another disk
  return (
    <Page title={t("settings.title")} actions={fromPlan && <a className="btn" href={href("plan")}><Icon name="back" size={16} />{t("settings.back")}</a>}>
      {act.fault && <FaultBanner fault={act.fault} />}
      <div className="settings">
        <section><Radios layout="inline" legend={t("settings.lang")} value={(settings.lang || "auto") as "auto" | "fr" | "en"} onChange={(v) => act.run(() => saveSettings({ ...settings, lang: v === "auto" ? "" : v }))}
          options={(["auto", "fr", "en"] as const).map((v) => ({ value: v, label: t(`settings.lang.${v}`) }))} /></section>
        <section>
          <form className="add" onSubmit={save}>
            <label className="field"><span className="as-h2">{t("settings.folder")}</span><input type="text" value={folder} onChange={(e) => { setFolder(e.target.value); setSaved(false); }} spellCheck={false} autoComplete="off" /></label>
            {browse.button}
            <button ref={keep} type="submit" className="btn" disabled={act.busy || !folder.trim() || folder.trim() === settings.folder}>{t("settings.folder.save")}</button>
          </form>
          {browse.note}
          <Room path={folder.trim()} saved={settings.folder} />
          <p className="small mute">{t("settings.folder.d")}</p>
          <p role="status" className="small ok-text">{saved && <><Icon name="check" size={14} /> {t("settings.saved")}</>}</p>
        </section>
        <section><h2>{t("settings.hosts")}</h2><p className="mute">{t("settings.hosts.d")}</p>
          {pc ? <ul className="hosts">{(pc.hosts ?? []).map((h) => <li key={h}><code>{h}</code></li>)}</ul> : <Waiting fault={read.fault} onRetry={read.reload} />}</section>
        <section><h2>{t("settings.trouble")}</h2><p className="mute">{t("settings.trouble.d")}</p>
          <div className="row"><Diagnostic /></div></section>
        <section><h2>{t("settings.about")}</h2>{pc && <p className="mute">{t("settings.version", { x: pc.version })}</p>}
          <div className="row"><a className="btn" href="/third-party.html" target="_blank" rel="noreferrer"><Icon name="documents" size={16} />{t("settings.notices")}<span className="sr-only"> ({t("common.newTab")})</span></a></div></section>
        <section><h2>{t("settings.stop")}</h2><p className="mute">{t("settings.stop.d")}</p>
          <button type="button" className="btn danger" onClick={() => setAsk("stop")}><Icon name="power" size={16} />{t("settings.stop")}</button></section>
      </div>
      {ask === "stop" && <Confirm title={t("settings.stop.title")} text={t("settings.stop.d")} keep={t("settings.stop.keep")} act={<><Icon name="power" size={16} />{t("settings.stop")}</>} onAct={quit} onClose={() => setAsk(null)} />}
    </Page>
  );
}

const RESERVE = 5 * 1024; // models.DiskReserveMiB
/** The free room of the disk of a folder, or why this folder cannot do, as the user types it. */
function Room({ path, saved }: { path: string; saved: string }) {
  const { i18n } = useApp(), { t, size } = i18n;
  const [f, setF] = useState<Folder | null>(null);
  useEffect(() => {
    let here = true;
    let timer: ReturnType<typeof setTimeout>;
    const look = (wait: number) => { timer = setTimeout(() => api.folder(path).then((x) => {
      if (!here) return;
      setF(x);
      if (x.fault?.code === "disk.gone") look(3000); // until it is plugged in
    }, () => { if (here) setF(null); }), wait); };
    if (path) look(path === saved ? 0 : 400);
    return () => { here = false; clearTimeout(timer); };
  }, [path, saved]);
  return (
    <p role="status" className="small">{path && f && (f.fault ? <span className="warn-text"><Icon name="alert" size={14} /> {i18n.fault(f.fault)}</span>
      : f.free_mib >= 0 && <><strong>{t("settings.folder.free", { x: size(f.free_mib) })}</strong>{f.small && <span className="warn-text"> <Icon name="alert" size={14} /> {t("settings.folder.small", { x: size(RESERVE) })}</span>}</>)}</p>
  );
}
