import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type Fault, type NeedID, type PC, type Settings as SettingsT, type Trial } from "./api.ts";
import { TrialFault } from "./components/Actions.tsx";
import { FaultBanner, Waiting } from "./components/Bits.tsx";
import Header from "./components/Header.tsx";
import { Logo } from "./components/Icon.tsx";
import { AppContext, faultOf, useT, type App as AppT } from "./hooks.ts";
import { makeI18n, pickLang } from "./i18n.ts";
import en from "./i18n/en.json";
import fr from "./i18n/fr.json";
import { href, landing, STEPS, trialID, useRoute, type Screen } from "./route.ts";
import AnswerScreen from "./screens/AnswerScreen.tsx";
import Details from "./screens/Details.tsx";
import Home from "./screens/Home.tsx";
import NeedScreen from "./screens/NeedScreen.tsx";
import PcScreen from "./screens/PcScreen.tsx";
import PlanScreen from "./screens/PlanScreen.tsx";
import RunScreen from "./screens/RunScreen.tsx";
import Settings from "./screens/Settings.tsx";
import { dismiss, takeRun, useStore } from "./store.ts";

export default function App() {
  const [settings, setSettings] = useState<SettingsT | null>(null);
  const [pc, setPC] = useState<PC | null>(null);
  const known = useRef(new Map<string, string>());
  const lang = pickLang(settings?.lang ?? "", navigator.languages);
  const mac = pc ? pc.machine.os === "darwin" : /Macintosh/.test(navigator.userAgent); // the browser is on the same machine
  const i18n = useMemo(() => makeI18n(lang, lang === "fr" ? fr : en, mac), [lang, mac]);
  useEffect(() => { document.documentElement.lang = lang; }, [lang]);

  const saveSettings = useCallback(async (s: SettingsT) => { setSettings((await api.setSettings(s)) ?? s); }, []);
  const learn = useCallback((models: { id: string; name: string }[]) => { for (const m of models) known.current.set(m.id, m.name); }, []);
  // a name never read: the identifier without its compression says enough
  const names = useCallback((id: string) => known.current.get(id) ?? id.replace(/^user\//, "").split("/")[0], []);
  const app: AppT = useMemo(() => ({ i18n, settings, saveSettings, names, learn, pc, setPC }), [i18n, settings, saveSettings, names, learn, pc]);

  return <AppContext.Provider value={app}><Shell onSettings={setSettings} /></AppContext.Provider>;
}

function Shell({ onSettings }: { onSettings: (s: SettingsT) => void }) {
  const { t, dur } = useT();
  const route = useRoute();
  const link = useStore((s) => s.link), run = useStore((s) => s.run), notices = useStore((s) => s.notices);
  const [trials, setTrials] = useState<Trial[] | null>(null);
  const [need, setNeed] = useState<NeedID | "">("");
  const [fault, setFault] = useState<Fault | null>(null);
  const [turn, setTurn] = useState(0);
  const title = useRef<Screen | "">("");

  // First reading, and again when the program comes back.
  useEffect(() => {
    if (link !== "ok") return;
    let alive = true;
    void (async () => {
      try {
        const [s, r, list] = await Promise.all([api.settings(), takeRun(api.run), api.trials()]);
        if (!alive) return;
        onSettings(s);
        setTrials(list ?? []);
        setFault(null);
        if (!route.screen) location.replace(href(landing(r, list ?? [])));
      } catch (e) { if (alive) setFault(faultOf(e)); }
    })();
    return () => { alive = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [link, turn]);
  // A trial that ends or is given up changes the list.
  useEffect(() => { if (trials && (run?.state === "done" || run?.state === "none")) api.trials().then((l) => setTrials(l ?? []), () => {}); /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [run?.state]);

  const screen = route.screen || "pc";
  // The tab says what is going on while the user is elsewhere.
  useEffect(() => {
    const step = (STEPS as readonly string[]).includes(screen) ? t(`step.${screen as (typeof STEPS)[number]}`) : screen === "home" ? t("nav.home") : screen === "details" ? t("details.title") : t("settings.title");
    const now = run?.state === "running" ? (run.left_s >= 0 ? t("run.left", { x: dur(run.left_s) }) : t("trial.state.running")) : run?.state === "paused" ? t("run.title.paused") : step;
    document.title = t("run.tabTitle", { x: now });
  }, [screen, run?.state, run?.left_s, t, dur]);
  // A new screen starts at its top, and its title takes the focus.
  useEffect(() => {
    if (title.current && title.current !== screen) { scrollTo(0, 0); document.getElementById("title")?.focus({ preventScroll: true }); }
    title.current = screen;
  }, [screen]);

  if (link !== "ok") return <Gone link={link} />;
  const answered = !!trials?.some((x) => x.state === "done") || run?.state === "done";
  const id = trialID(route);
  const pages: Record<Screen, () => ReactNode> = {
    pc: () => <PcScreen />, need: () => <NeedScreen onNeed={(n) => setNeed(n.need)} />, plan: () => <PlanScreen />, trials: () => <RunScreen />,
    answer: () => <AnswerScreen id={id} />, home: () => <Home trials={trials ?? []} />, details: () => <Details id={id} tab={route.q.get("tab")} />, settings: () => <Settings />,
  };
  const elsewhere = run && screen !== "trials" && screen !== "plan" && screen !== "home" && ["running", "stopping", "paused"].includes(run.state);
  return (
    <>
      <a className="skip" href="#main" onClick={(e) => { e.preventDefault(); document.getElementById("title")?.focus(); }}>{t("app.skip")}</a>
      <Header screen={screen} need={need || run?.need.need} answered={answered} />
      <main id="main">
        {elsewhere && <div className="strip" role="status"><span>{t(run.state === "paused" ? "run.elsewhere.paused" : "run.elsewhere")}</span> <a href={href("trials")}>{t("run.follow")}</a></div>}
        {notices.length > 0 && <div className="notices" role="status">{notices.map((f) => {
          const Shown = /^(engine|sandbox)\.(?!changed)|^internal$/.test(f.code) ? TrialFault : FaultBanner; // the others are not failures
          return <Shown key={f.code} fault={f} tone="warn" onClose={() => dismiss(f)} />;
        })}</div>}
        {trials && route.screen ? pages[screen]() : <div className="page"><Waiting fault={fault} onRetry={() => setTurn(turn + 1)} /></div>}
      </main>
    </>
  );
}

/** The program is not there any more: say why, and what to do. */
function Gone({ link }: { link: "lost" | "denied" | "quit" }) {
  const { t } = useT();
  return (
    <main className="gone"><Logo size={56} /><h1 id="title" tabIndex={-1}>{t(`gone.${link}.title`)}</h1><p>{t(`gone.${link}.text`)}</p>{link === "lost" && <p className="mute" role="status">{t("gone.lost.retrying")}</p>}</main>
  );
}
