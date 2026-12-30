// The only module that pulls ECharts in, by parts, and only when the Details page asks for a chart.
import { useEffect, useRef } from "react";
import { BarChart, ScatterChart } from "echarts/charts";
import { GridComponent, MarkLineComponent, TooltipComponent } from "echarts/components";
import { init, use, type ComposeOption, type EChartsType } from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import type { BarSeriesOption, ScatterSeriesOption } from "echarts/charts";
import type { GridComponentOption, MarkLineComponentOption, TooltipComponentOption } from "echarts/components";
import type { Ranked, Tuning } from "../api.ts";
import { hue, useT } from "../hooks.ts";
import type { I18n } from "../i18n.ts";

use([BarChart, ScatterChart, GridComponent, MarkLineComponent, TooltipComponent, CanvasRenderer]);
type Option = ComposeOption<BarSeriesOption | ScatterSeriesOption | GridComponentOption | MarkLineComponentOption | TooltipComponentOption>;
type Tokens = { ink: string; mute: string; line: string; panel: string; none: string; font: string; of: (name: string) => string };

const readTokens = (el: Element): Tokens => {
  const css = getComputedStyle(el), v = (n: string) => css.getPropertyValue(n).trim();
  return { ink: v("--ink"), mute: v("--mute"), line: v("--line"), panel: v("--panel"), none: v("--s-none"), font: v("--font"), of: v };
};

/** Draws again when the theme, the language or the width class changes. */
function Chart({ build, height, alt }: { build: (t: Tokens, narrow: boolean) => Option; height: number; alt: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current!, dark = matchMedia("(prefers-color-scheme: dark)"), still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const chart: EChartsType = init(el);
    let narrow = el.clientWidth < 600;
    const draw = () => chart.setOption({ animation: !still, animationDuration: 250, ...build(readTokens(el), narrow) }, true);
    draw();
    const ro = new ResizeObserver(() => { chart.resize(); const now = el.clientWidth < 600; if (now !== narrow) { narrow = now; draw(); } });
    ro.observe(el);
    dark.addEventListener("change", draw);
    return () => { dark.removeEventListener("change", draw); ro.disconnect(); chart.dispose(); };
  }, [build]);
  return <div className="chart" role="img" aria-label={alt} ref={ref} style={{ height }} />;
}

/** Built with nodes: the page forbids inline styles, and names are data. */
function card(title: string, lines: string[]): HTMLElement {
  const box = document.createElement("div"), h = document.createElement("strong");
  box.className = "chart-tip";
  h.textContent = title;
  box.append(h, ...lines.map((l) => { const d = document.createElement("div"); d.textContent = l; return d; }));
  return box;
}
const tooltip = (k: Tokens): TooltipComponentOption => ({ trigger: "item", backgroundColor: k.panel, borderColor: k.line, confine: true, textStyle: { color: k.ink, fontFamily: k.font, fontSize: 13 } });
const valueAxis = (k: Tokens, name: string, f: (x: number) => string) => ({
  type: "value" as const, name, nameLocation: "middle" as const, nameTextStyle: { color: k.mute, fontFamily: k.font, fontSize: 12 },
  axisLabel: { color: k.mute, fontFamily: k.font, fontSize: 12, hideOverlap: true, formatter: f }, axisLine: { show: false }, axisTick: { show: false }, splitLine: { lineStyle: { color: k.line } },
});

/** Right answers against time: up and left is better. */
export function ScoreTimeChart({ rows, threshold }: { rows: Ranked[]; threshold: number }) {
  const i18n = useT();
  const build = useScatter(rows, threshold, i18n);
  return (
    <>
      <ul className="legend" aria-hidden="true">{rows.map((r) => <li key={r.model}><i className="chip" style={{ background: `var(${hue(r.model)})` }} />{r.name}</li>)}</ul>
      <Chart build={build} height={340} alt={i18n.t("details.chart.xy.alt")} />
    </>
  );
}
function useScatter(rows: Ranked[], threshold: number, i: I18n) {
  return useStable((k: Tokens, narrow: boolean): Option => {
    const top = Math.max(...rows.map((r) => r.time_s));
    return {
      grid: { left: 52, right: narrow ? 16 : 24, top: 16, bottom: 48 }, tooltip: tooltip(k),
      xAxis: { ...valueAxis(k, i.t("details.chart.time"), (x) => i.num(x, 1)), nameGap: 30, min: 0, boundaryGap: ["0", "25%"] },
      yAxis: { ...valueAxis(k, i.t("details.chart.score"), (x) => i.num(x)), nameGap: 34, min: 0, max: 100 },
      series: rows.map((r, n) => ({
        type: "scatter", name: r.name, symbolSize: 14, data: [[r.time_s, r.score * 100]],
        itemStyle: { color: k.of(hue(r.model)), borderColor: k.panel, borderWidth: 2, opacity: 1 },
        label: { show: !narrow, position: r.time_s > top * 0.7 ? "left" : "right", distance: 9, formatter: r.name, color: k.ink, fontFamily: k.font, fontSize: 12, textBorderColor: k.panel, textBorderWidth: 3 }, labelLayout: { moveOverlap: "shiftY" },
        tooltip: { formatter: () => card(r.name, [i.t("answer.option.score", { x: i.score(r.score) }), i.t("answer.option.time", { x: i.took(r.time_s) })]) },
        markLine: {
          symbol: "none", silent: true, animation: false, lineStyle: { color: k.ink, width: 1.5, type: "solid" }, label: { show: false },
          data: [...(r.lo >= 0 ? [[{ coord: [r.time_s, r.lo * 100] }, { coord: [r.time_s, r.hi * 100] }] as [{ coord: number[] }, { coord: number[] }]] : []), ...(n === 0 && threshold > 0 ? [limitLine(k, i, threshold)] : [])],
        },
      })),
    };
  }, [rows, threshold, i]);
}
const limitLine = (k: Tokens, i: I18n, x: number) => ({ yAxis: x * 100, lineStyle: { color: k.mute, type: [6, 4], width: 1.5 },
  label: { show: true, position: "insideEndBottom" as const, formatter: i.t("bench.threshold", { x: i.score(x) }), color: k.mute, fontFamily: k.font, fontSize: 12 } });

/** Time of an answer for each setting: shorter is better, the ones kept carry the colour. */
export function TuningChart({ rows }: { rows: Tuning[] }) {
  const i = useT();
  const shown = rows.filter((r) => !r.fault && r.time_s > 0);
  const build = useStable((k: Tokens, narrow: boolean): Option => {
    return {
      grid: { left: narrow ? 132 : 316, right: 60, top: 8, bottom: 44 }, tooltip: tooltip(k),
      xAxis: { ...valueAxis(k, i.t("details.chart.time"), (x) => i.num(x, 1)), nameGap: 28, min: 0 },
      yAxis: {
        type: "category", inverse: true, data: shown.map((r) => i.settings(r.settings)), axisTick: { show: false }, axisLine: { lineStyle: { color: k.line } },
        axisLabel: { color: k.ink, fontFamily: k.font, fontSize: 12.5, lineHeight: 15, width: narrow ? 120 : 300, overflow: "break" },
      },
      series: [{
        type: "bar", barMaxWidth: 18, data: shown.map((r) => ({ value: r.time_s, itemStyle: { color: r.kept ? k.of("--s0") : k.none, borderRadius: [0, 4, 4, 0] } })),
        label: { show: true, position: "right", color: k.ink, fontFamily: k.font, fontSize: 12.5, formatter: (p) => i.took(p.value as number) },
        tooltip: { formatter: (p) => { const r = shown[p.dataIndex]; return card(i.settings(r.settings), [i.t("answer.option.time", { x: i.took(r.time_s) }), i.tps(r.write_tps)]); } },
      }],
    };
  }, [rows, i]);
  return <Chart build={build} height={56 + shown.length * 40} alt={i.t("details.chart.tune.alt")} />;
}

/** The same function as long as its inputs are the same. */
function useStable<F>(f: F, deps: unknown[]): F {
  const ref = useRef<{ f: F; deps: unknown[] }>(null);
  if (!ref.current || ref.current.deps.some((d, n) => d !== deps[n])) ref.current = { f, deps };
  return ref.current.f;
}
