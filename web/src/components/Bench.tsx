import type { Ranked } from "../api.ts";
import { hue, useT } from "../hooks.ts";
import { Tag } from "./Bits.tsx";
import Help from "./Help.tsx";
import Icon from "./Icon.tsx";

/** The bench: one line per model, the first on top. Score with its margin, threshold, and time of an answer on the same line. */
export default function Bench({ rows, threshold = 0, winner, tied = [] }: { rows: Ranked[]; threshold?: number; winner?: string; tied?: string[] }) {
  const { t, n, score, num, took, out } = useT();
  const shown = [...rows.filter((r) => !r.out), ...rows.filter((r) => r.out)];
  const slowest = Math.max(1e-9, ...shown.map((r) => r.time_s));
  let rank = 0;
  return (
    <div className="bench-box">
      <div className="bench" role="table" aria-label={t("bench.label")}>
        <div className="bench-head" role="row">
          <span role="columnheader"><span className="sr-only">{t("bench.rank")}</span></span>
          <span role="columnheader">{t("bench.model")}</span>
          <span role="columnheader" className="scale">{t("bench.score")} <Help id="margin" /></span>
          <span role="columnheader" aria-hidden="true" />
          <span role="columnheader">{t("bench.time")} <Help id="time" /></span>
        </div>
        {shown.map((r) => {
          const color = `var(${hue(r.model)})`, scored = r.score >= 0 && r.asked > 0;
          if (!r.out) rank++;
          const isWinner = r.model === winner, isTied = tied.includes(r.name);
          return (
            <div className={`bench-row ${r.out ? "out" : ""}`} role="row" key={r.model}>
              <span role="cell" className="rank">{r.out ? <Icon name="dash" size={16} /> : rank}</span>
              <span role="cell" className="name"><i className="chip" style={{ background: color }} /><span>{r.name}</span>
                {isWinner && <Tag tone="ok" icon="check">{t("bench.winner")}</Tag>}{isTied && <Tag>{t("bench.tied")}</Tag>}
                {r.out ? <Tag tone="ko" icon="cross">{out(r.out)}</Tag> : scored && <small>{n("bench.asked", r.asked)}</small>}</span>
              <span role="cell" className="track">
                {threshold > 0 && <i className="thline" style={{ left: `${threshold * 100}%` }} />}
                {scored && <><i className="fill" style={{ width: `${r.score * 100}%`, background: color }} />
                  {r.lo >= 0 && <i className="whisker" style={{ left: `${r.lo * 100}%`, width: `${(r.hi - r.lo) * 100}%` }} />}</>}
              </span>
              <span role="cell" className="val">{scored ? <>{score(r.score, threshold)}{r.lo >= 0 && <small>{t("unit.range", { a: num(r.lo * 100), b: num(r.hi * 100) })}</small>}</> : <small>{t("bench.unscored")}</small>}</span>
              <span role="cell" className="time">{r.time_s > 0 ? <><span className="val">{took(r.time_s)}</span><small className="per mute">{t("bench.per")}</small><span className="mini"><i style={{ width: `${(100 * r.time_s) / slowest}%`, background: color }} /></span></> : <Icon name="dash" size={14} />}</span>
            </div>
          );
        })}
      </div>
      {threshold > 0 && shown.some((r) => r.score >= 0) && <p className="bench-key small mute"><i aria-hidden="true" />{t("bench.threshold", { x: score(threshold) })} <Help id="threshold" /></p>}
    </div>
  );
}
