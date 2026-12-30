import { useEffect, useState, type FormEvent } from "react";
import { api } from "../api.ts";
import { Confirm, ShareDialog } from "../components/Actions.tsx";
import { FaultBanner, Page, Radios, Waiting } from "../components/Bits.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { quit } from "../store.ts";

export default function Settings() {
  const { i18n: { t }, settings, saveSettings, pc, setPC } = useApp();
  const read = useLoad(async () => { if (!pc) setPC(await api.pc()); });
  const act = useAction();
  const [folder, setFolder] = useState(settings?.folder ?? "");
  const [saved, setSaved] = useState(false);
  const [ask, setAsk] = useState<"stop" | "report" | null>(null);
  useEffect(() => { if (settings) setFolder(settings.folder); }, [settings]);
  if (!settings) return <Page title={t("settings.title")}><Waiting fault={read.fault} onRetry={read.reload} /></Page>;
  const save = (e: FormEvent) => { e.preventDefault(); setSaved(false); void act.run(async () => { await saveSettings({ ...settings, folder: folder.trim() }); setSaved(true); }); };
  return (
    <Page title={t("settings.title")}>
      {act.fault && <FaultBanner fault={act.fault} />}
      <div className="settings">
        <section><Radios layout="inline" legend={t("settings.lang")} value={(settings.lang || "auto") as "auto" | "fr" | "en"} onChange={(v) => act.run(() => saveSettings({ ...settings, lang: v === "auto" ? "" : v }))}
          options={(["auto", "fr", "en"] as const).map((v) => ({ value: v, label: t(`settings.lang.${v}`) }))} /></section>
        <section>
          <form className="add" onSubmit={save}>
            <label className="field"><span className="as-h2">{t("settings.folder")}</span><input type="text" value={folder} onChange={(e) => { setFolder(e.target.value); setSaved(false); }} spellCheck={false} autoComplete="off" /></label>
            <button type="submit" className="btn" disabled={act.busy || !folder.trim() || folder.trim() === settings.folder}>{t("settings.folder.save")}</button>
          </form>
          <p className="small mute">{t("settings.folder.d")}</p>
          <p role="status" className="small ok-text">{saved && <><Icon name="check" size={14} /> {t("settings.saved")}</>}</p>
        </section>
        <section><h2>{t("settings.hosts")}</h2><p className="mute">{t("settings.hosts.d")}</p>
          {pc ? <ul className="hosts">{(pc.hosts ?? []).map((h) => <li key={h}><code>{h}</code></li>)}</ul> : <Waiting fault={read.fault} onRetry={read.reload} />}</section>
        <section><h2>{t("settings.about")}</h2>{pc && <p className="mute">{t("settings.version", { x: pc.version })}</p>}
          <div className="row"><a className="btn" href="/third-party.html" target="_blank" rel="noreferrer"><Icon name="documents" size={16} />{t("settings.notices")}<span className="sr-only"> ({t("common.newTab")})</span></a>
            <button type="button" className="btn" onClick={() => setAsk("report")}><Icon name="share" size={16} />{t("settings.report")}</button></div></section>
        <section><h2>{t("settings.stop")}</h2><p className="mute">{t("settings.stop.d")}</p>
          <button type="button" className="btn danger" onClick={() => setAsk("stop")}><Icon name="power" size={16} />{t("settings.stop")}</button></section>
      </div>
      {ask === "stop" && <Confirm title={t("settings.stop.title")} text={t("settings.stop.d")} keep={t("settings.stop.keep")} act={<><Icon name="power" size={16} />{t("settings.stop")}</>} onAct={quit} onClose={() => setAsk(null)} />}
      {ask === "report" && <ShareDialog kind="problem" onClose={() => setAsk(null)} />}
    </Page>
  );
}
