import { useSyncExternalStore } from "react";
import type { NeedID, Run, Trial } from "./api.ts";

export const SCREENS = ["pc", "need", "plan", "trials", "answer", "home", "details", "settings"] as const;
export type Screen = (typeof SCREENS)[number];
export const STEPS = ["pc", "need", "plan", "trials", "answer"] as const;
export type StepID = (typeof STEPS)[number];
export type Route = { screen: Screen | ""; q: URLSearchParams };

/** The screen lives in the fragment: the server only has one page to serve. */
export function parseRoute(hash: string): Route {
  const [path, query = ""] = hash.replace(/^#\/?/, "").split("?");
  return { screen: (SCREENS as readonly string[]).includes(path) ? (path as Screen) : "", q: new URLSearchParams(query) };
}

export const href = (screen: Screen, q: Record<string, string | number | undefined> = {}) => {
  const s = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== "") s.set(k, String(v));
  return `#/${screen}${s.size ? `?${s}` : ""}`;
};
export const go = (screen: Screen, q?: Record<string, string | number | undefined>) => { location.hash = href(screen, q); };

const listen = (f: () => void) => { addEventListener("hashchange", f); return () => removeEventListener("hashchange", f); };
export const useRoute = () => parseRoute(useSyncExternalStore(listen, () => location.hash));
export const trialID = (r: Route) => Number(r.q.get("id")) || undefined;

/** Where to open: an open trial first, then what is already known, then the first step. */
export function landing(run: Run | null, trials: Trial[]): Screen {
  if (run && ["running", "stopping", "paused", "failed"].includes(run.state)) return "trials";
  return trials.some((t) => t.state === "done") ? "home" : "pc";
}

/** Steps the user may go to from here. */
export function reachable(at: StepID, run: string | undefined, need: NeedID | "" | undefined, answered: boolean): Record<StepID, boolean> {
  const busy = run === "running" || run === "stopping" || run === "paused";
  return {
    pc: !busy, need: !busy, plan: !busy && !!need && STEPS.indexOf(at) >= 2,
    trials: busy || run === "failed", answer: answered && at === "answer",
  };
}
