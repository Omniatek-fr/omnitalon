import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { ApiError, type Fault, type PC, type Settings } from "./api.ts";
import type { I18n } from "./i18n.ts";

export type App = {
  i18n: I18n;
  settings: Settings | null;
  saveSettings: (s: Settings) => Promise<void>;
  /** Names of the models by identifier, learned from everything read so far. */
  names: (id: string) => string;
  learn: (models: { id: string; name: string }[]) => void;
  pc: PC | null;
  setPC: (pc: PC) => void;
};
export const AppContext = createContext<App>(null as unknown as App);
export const useApp = () => useContext(AppContext);
export const useT = () => useContext(AppContext).i18n;

export const faultOf = (e: unknown): Fault => (e instanceof ApiError ? e.fault : { code: "internal" });

/** Reads once, and again on demand. Data stays on screen while it is read again. */
export function useLoad<T>(load: () => Promise<T>, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null);
  const [fault, setFault] = useState<Fault | null>(null);
  const [busy, setBusy] = useState(true);
  const ref = useRef(load);
  ref.current = load;
  const turn = useRef(0);
  const reload = useCallback(async () => {
    const mine = ++turn.current;
    setBusy(true);
    try {
      const d = await ref.current();
      if (mine === turn.current) { setData(d); setFault(null); }
    } catch (e) {
      if (mine === turn.current) setFault(faultOf(e));
    }
    if (mine === turn.current) setBusy(false);
  }, []);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { void reload(); return () => { turn.current++; }; }, deps);
  return { data, setData, fault, busy, reload };
}

/** One action at a time, with its error. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [fault, setFault] = useState<Fault | null>(null);
  const run = useCallback(async (f: () => Promise<void>) => {
    setBusy(true);
    setFault(null);
    try { await f(); } catch (e) { setFault(faultOf(e)); }
    setBusy(false);
  }, []);
  return { busy, fault, run, setFault };
}

/** A model keeps its hue on this PC: eight hues in order of first appearance, then the neutral one. */
const HUES = "omnitalon.hues";
export function hue(id: string): string {
  let known: string[] = [];
  try { known = JSON.parse(localStorage.getItem(HUES) ?? "[]") as string[]; } catch { /* storage refused: every model neutral after the first ones */ }
  let i = known.indexOf(id);
  if (i < 0) {
    i = known.push(id) - 1;
    try { localStorage.setItem(HUES, JSON.stringify(known)); } catch { /* same */ }
  }
  return i < 8 ? `--s${i}` : "--s-none";
}
