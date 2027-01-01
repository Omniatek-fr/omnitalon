import { useEffect, useState } from "react";
import { api, LENGTHS, NEEDS, PRIORITIES, type Need } from "../api.ts";
import { FaultBanner, Page, Radios, Waiting } from "../components/Bits.tsx";
import Icon from "../components/Icon.tsx";
import { useAction, useApp, useLoad } from "../hooks.ts";
import { go } from "../route.ts";

/** Answers already filled in, except the main use. */
export const withDefaults = (n: Partial<Need> | null, lang: "fr" | "en"): Need => ({
  need: n?.need ?? "", length: n?.length || "messages", priority: n?.priority || "balanced", shared: n?.shared ?? false,
  formula: n?.formula || "full", test_lang: n?.test_lang || lang, processor: false, // a new need starts with the card again
  keep_mib: n?.keep_mib ?? 0,
});

export default function NeedScreen({ onNeed }: { onNeed: (n: Need) => void }) {
  const { i18n: { t, lang, size } } = useApp();
  const read = useLoad(async () => {
    try { return await api.need(); } catch (e) { if ((e as { fault?: { code: string } }).fault?.code === "need.missing") return null; throw e; }
  });
  const save = useAction();
  const [need, setNeed] = useState<Need | null>(null);
  const [missed, setMissed] = useState(false);
  useEffect(() => { if (!read.busy && !read.fault) setNeed((n) => n ?? withDefaults(read.data, lang)); }, [read.busy, read.fault, read.data, lang]);
  const keep = useLoad(() => api.keep(need?.need ?? "", need?.length ?? ""), [need?.need, need?.length]).data;

  if (!need) return <Page title={t("need.title")}><Waiting fault={read.fault} onRetry={read.reload} /></Page>;
  const change = (p: Partial<Need>) => { setMissed(false); setNeed({ ...need, ...p }); };
  const amounts = keep?.choices ?? [], kept = amounts.filter((c) => c.keep_mib <= (need.keep_mib || keep!.advised_mib)).at(-1) ?? amounts[0];
  const next = () => {
    if (!need.need) { setMissed(true); document.querySelector<HTMLInputElement>(".need-grid input")?.focus(); return; }
    void save.run(async () => { const n = { ...need, keep_mib: !kept ? need.keep_mib : kept.keep_mib === keep!.advised_mib ? 0 : kept.keep_mib }; await api.setNeed(n); onNeed(n); go("plan"); });
  };
  return (
    <Page title={t("need.title")} sub={t("need.sub")}
      actions={<>
        <button type="button" className="btn" onClick={() => go("pc")}><Icon name="back" size={16} />{t("nav.back")}</button>
        {missed && <span role="alert" className="warn-text">{t("need.missing")}</span>}
        <button type="button" className="btn primary" disabled={save.busy} onClick={next}>{t("need.next")}<Icon name="next" size={16} /></button>
      </>}>
      {save.fault && <FaultBanner fault={save.fault} />}
      <div className="need-grid">
        <Radios legend={t("need.use")} value={need.need} onChange={(v) => change({ need: v })}
          options={NEEDS.map((v) => ({ value: v, label: t(`need.${v}`), hint: t(`need.${v}.d`), icon: v }))} />
        <div className="stack">
          <Radios layout="cards" legend={t("need.length")} value={need.length} onChange={(v) => change({ length: v })}
            options={LENGTHS.map((v) => ({ value: v, label: t(`need.${v}`), hint: t(`need.${v}.d`) }))} />
          <Radios layout="cards" legend={t("need.priority")} value={need.priority} onChange={(v) => change({ priority: v })}
            options={PRIORITIES.map((v) => ({ value: v, label: t(`need.${v}`), hint: t(`need.${v}.d`) }))} />
          <div>
            <Radios layout="cards" legend={t("need.sharing")} value={need.shared ? "shared" : "alone"} onChange={(v) => change({ shared: v === "shared" })}
              options={(["alone", "shared"] as const).map((v) => ({ value: v, label: t(`need.${v}`), hint: v === "shared" && kept ? t(`need.keep.${keep!.where}`, { x: size(kept.keep_mib) }) : t(`need.${v}.d`) }))} />
            {need.shared && kept && <div className="keep">
              <label className="field"><span>{t("need.keep")}</span>
                <select value={kept.keep_mib} onChange={(e) => change({ keep_mib: Number(e.target.value) })}>
                  {amounts.map((c) => <option key={c.keep_mib} value={c.keep_mib}>{c.keep_mib === keep!.advised_mib ? t("need.keep.advised", { x: size(c.keep_mib) }) : size(c.keep_mib)}</option>)}
                </select></label>
              <p role="status" className="small mute">{kept.model ? t("need.keep.fits", { model: kept.model, x: size(kept.size_mib) }) : t("need.keep.none")}</p>
            </div>}
          </div>
          <Radios layout="inline" legend={t("need.testLang")} value={need.test_lang} onChange={(v) => change({ test_lang: v })}
            options={(["fr", "en"] as const).map((v) => ({ value: v, label: t(`need.lang.${v}`) }))} />
        </div>
      </div>
    </Page>
  );
}
