import type { NeedID } from "../api.ts";
import { useApp } from "../hooks.ts";
import { href, reachable, STEPS, type Screen, type StepID } from "../route.ts";
import { active, useStore } from "../store.ts";
import Icon, { Logo } from "./Icon.tsx";

export default function Header({ screen, need, answered }: { screen: Screen; need: NeedID | "" | undefined; answered: boolean }) {
  const { i18n: { t, lang }, settings, saveSettings } = useApp();
  const run = useStore((s) => s.run);
  const at = (STEPS as readonly string[]).indexOf(screen);
  const can = at >= 0 ? reachable(screen as StepID, run?.state, need, answered) : null;
  const other = lang === "fr" ? "en" : "fr";
  return (
    <header className="top">
      <div className="top-in">
        <a className="brand" href={href(answered ? "home" : active(run) ? "trials" : "pc")} aria-label="Omnitalon"><Logo /><span>Omnitalon</span></a>
        {can && (
          <nav className="steps" aria-label={t("steps.label")}>
            <p className="steps-short" aria-hidden="true"><strong>{t(`step.${STEPS[at]}`)}</strong> <span>{t("steps.count", { n: at + 1 })}</span></p>
            <ol>
              {STEPS.map((s, i) => {
                const state = i < at ? "done" : i === at ? "current" : "todo";
                const inside = <><span className="dot">{state === "done" ? <Icon name="check" size={13} /> : i + 1}</span><span className="word">{t(`step.${s}`)}</span><span className="sr-only"> ({t(`steps.${state}`)})</span></>;
                return <li key={s} className={state}>{i !== at && can[s] ? <a href={href(s)}>{inside}</a> : <span aria-current={i === at ? "step" : undefined}>{inside}</span>}</li>;
              })}
            </ol>
          </nav>
        )}
        <nav className="tools" aria-label={t("nav.main")}>
          {settings && <button type="button" className="tool lang" lang={other} aria-label={t("nav.lang")} title={t("nav.lang")} onClick={() => void saveSettings({ ...settings, lang: other }).catch(() => {})}>{other.toUpperCase()}</button>}
          {answered && <a className="tool" href={href("home")} aria-current={screen === "home" ? "page" : undefined}><Icon name="home" /><span className="word">{t("nav.home")}</span></a>}
          <a className="tool" href={href("settings")} aria-current={screen === "settings" ? "page" : undefined}><Icon name="sliders" /><span className="word">{t("nav.settings")}</span></a>
        </nav>
      </div>
    </header>
  );
}
