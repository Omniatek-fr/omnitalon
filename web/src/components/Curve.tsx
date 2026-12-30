import { useT } from "../hooks.ts";

const W = 600, H = 96, SPAN = 90;

/** Speed of the last seconds. Time without writing leaves a gap. */
export default function Curve({ values }: { values: (number | null)[] }) {
  const { t, num } = useT();
  const known = values.filter((v): v is number => v != null);
  const top = Math.max(1, ...known) * 1.15;
  const start = SPAN - values.length;
  const x = (i: number) => ((start + i) / (SPAN - 1)) * W, y = (v: number) => H - 2 - (v / top) * (H - 8);
  const runs: [number, number][][] = [];
  let cur: [number, number][] = [];
  values.forEach((v, i) => { if (v != null) cur.push([x(i), y(v)]); else if (cur.length) { runs.push(cur); cur = []; } });
  if (cur.length) runs.push(cur);
  for (const r of runs) if (r.length === 1) r.push([r[0][0] + W / SPAN / 2, r[0][1]]); // one second alone still shows
  const line = (r: [number, number][]) => r.map(([a, b]) => `${a.toFixed(1)},${b.toFixed(1)}`).join(" ");
  return (
    <div className="curve-box">
      <svg className="curve" viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img"
        aria-label={known.length ? t("live.curve", { a: num(Math.min(...known)), b: num(Math.max(...known)) }) : t("live.")}>
        <line className="axis" x1="0" x2={W} y1={H - 1} y2={H - 1} />
        {runs.map((r, i) => (
          <g key={i}><polygon points={`${r[0][0]},${H - 1} ${line(r)} ${r[r.length - 1][0]},${H - 1}`} /><polyline points={line(r)} /></g>
        ))}
      </svg>
      <div className="curve-foot small mute"><span>{t("live.curve.span")}</span>{known.length > 0 && <span>{t("live.curve.top", { x: t("unit.tps", { x: num(Math.max(...known)) }) })}</span>}</div>
    </div>
  );
}
