import type { Trial } from "../api.ts";
import { api } from "../api.ts";
import { Banner, Page, Tag } from "../components/Bits.tsx";
import Icon from "../components/Icon.tsx";
import { useApp, useLoad } from "../hooks.ts";
import type { Key } from "../i18n.ts";
import { href } from "../route.ts";
import { useStore } from "../store.ts";

export default function Home({ trials }: { trials: Trial[] }) {
  const { i18n: { t, need, date, has, took, score, pct, fault } } = useApp();
  const run = useStore((s) => s.run);
  const last = useLoad(() => api.answer());
  const a = last.data, w = a?.winner, poor = a?.notes?.find((f) => f.code === "quality.poor");
  const past = trials.filter((x) => x.id !== a?.trial_id && x.state !== "running" && x.state !== "paused");
  const open = run && ["running", "stopping", "paused"].includes(run.state);
  return (
    <Page title={t("home.answer")}>
      {open && <Banner tone="info" action={<a className="btn" href={href("trials")}>{t("run.follow")}</a>}>{t(run.state === "paused" ? "run.elsewhere.paused" : "run.elsewhere")}</Banner>}
      <div className="home">
        <section className="panel home-answer">
          {w && a ? <>
            <h2>{need(a.need.need, w.name)}</h2>
            <p className="mute small">{t("home.answer.when", { x: date(a.at) })}</p>
            <ul className="home-figs"><li><strong className="val">{took(w.time_s)}</strong><small>{t("bench.time")}</small></li>
              <li><strong className="val">{w.score >= 0 ? score(w.score, a.threshold) : w.first ? t("answer.first", w.first) : "–"}</strong><small>{w.score >= 0 || w.first ? t("bench.score") : t("answer.option.unscored")}</small></li>
              {a.gain_pct > 0 && <li><strong className="val">+{pct(a.gain_pct / 100)}</strong><small>{t("details.gain")}</small></li>}</ul>
            {poor && <p className="warn-text small">{fault(poor)}</p>}
            <a className="btn primary" href={href("answer")}>{t("home.answer.see")}<Icon name="next" size={16} /></a>
          </> : last.busy ? <div className="waiting"><span className="skeleton w60" /><span className="skeleton block" /></div> : <p>{t("answer.empty")}</p>}
        </section>
        <div className="home-side">
          <a className="home-entry" href={href("pc")}><Icon name="plus" size={22} /><span><strong>{t("home.new")}</strong><small>{t("home.new.d")}</small></span><Icon name="next" /></a>
          <a className="home-entry" href={href("details")}><Icon name="table" size={22} /><span><strong>{t("home.details")}</strong><small>{t("home.details.d")}</small></span><Icon name="next" /></a>
        </div>
      </div>
      {past.length > 0 && <section><h2>{t("home.past")}</h2>
        <ul className="plain sheet past">{past.slice(0, 10).map((x) => {
          const label = <><strong>{x.need.need ? t(`need.${x.need.need}`) : `#${x.id}`}</strong><span>{x.winner}</span><small className="mute">{date(x.at)}</small></>;
          return <li key={x.id}>{x.state === "done" ? <a href={href("answer", { id: x.id })}>{label}<Icon name="next" size={16} /></a>
            : <div>{label}<Tag tone={x.state === "failed" ? "ko" : undefined} icon={x.state === "failed" ? "cross" : "dash"}>{has(`trial.state.${x.state}`) ? t(`trial.state.${x.state}` as Key) : x.state}</Tag></div>}</li>;
        })}</ul></section>}
    </Page>
  );
}
