import { useSyncExternalStore } from "react";
import { api, onHeard, type Fault, type Live, type Run } from "./api.ts";

const POLL = 3000, HIDDEN = 30000, REOPEN = 10000, CURVE = 90;

export type State = {
  run: Run | null;
  live: Live | null;
  /** Speed of the last seconds; null while the model is not writing. */
  curve: (number | null)[];
  notices: Fault[];
  /** Is the live stream open? Otherwise the state is read every few seconds. */
  streaming: boolean;
  link: "ok" | "lost" | "denied" | "quit";
};

let state: State = { run: null, live: null, curve: [], notices: [], streaming: false, link: "ok" };
const listeners = new Set<() => void>();
function set(patch: Partial<State>) {
  state = { ...state, ...patch };
  listeners.forEach((f) => f());
}
const subscribe = (f: () => void) => { listeners.add(f); return () => { listeners.delete(f); }; };
export const getState = () => state;
export const useStore = <T,>(pick: (s: State) => T): T => useSyncExternalStore(subscribe, () => pick(state));

export const active = (run: Run | null) => run?.state === "running" || run?.state === "stopping";

function setRun(run: Run) {
  // a new model or a new phase starts a new curve: its speed has nothing to do with the previous one
  const same = state.run && state.run.id === run.id && state.run.model === run.model;
  set({ run, ...(same ? {} : { curve: [] }), ...(active(run) ? {} : { live: null, curve: [] }) });
}
/** Applies what a call says of the trial, unless the stream said something newer before its answer came. */
export async function takeRun(call: () => Promise<Run>): Promise<Run> {
  const before = told, run = await call();
  if (told === before) setRun(run);
  return run;
}
export const dismiss = (f: Fault) => set({ notices: state.notices.filter((x) => x !== f) });
/** Stops the program. The stream is closed first: its end would make the page ask a program that is gone. */
export async function quit() {
  stream?.close();
  stream = null;
  clearTimeout(timer);
  try { await api.quit(); } catch (e) { void tick(); throw e; }
  set({ link: "quit", streaming: false });
}

let stream: EventSource | null = null;
let timer: ReturnType<typeof setTimeout> | undefined;
let reopenAt = 0;
let misses = 0;
/** Runs heard on the stream so far. */
let told = 0;

onHeard((there) => {
  if (state.link === "quit") return;
  if (there === null) return set({ link: "denied" });
  misses = there ? 0 : misses + 1;
  if (there && state.link !== "ok") set({ link: "ok" });
  if (misses >= 2 && state.link === "ok") set({ link: "lost" });
});

function open() {
  const es = (stream = new EventSource("/api/v1/events"));
  const on = <T,>(name: string, f: (data: T) => void) => es.addEventListener(name, (e) => f(JSON.parse((e as MessageEvent<string>).data) as T));
  es.onopen = () => { if (es === stream) set({ streaming: true, link: "ok" }); };
  on<Run>("run", (run) => { told++; setRun(run); });
  on<Live>("live", (live) => {
    const writing = live.phase === "write" || live.phase === "think";
    set({ live, curve: [...state.curve, writing && live.tps > 0 ? live.tps : null].slice(-CURVE) });
  });
  on<Fault>("notice", (f) => set({ notices: [...state.notices.filter((x) => x.code !== f.code), f].slice(-3) }));
  es.onerror = () => {
    if (es !== stream) return;
    es.close();
    stream = null;
    reopenAt = Date.now() + REOPEN;
    set({ streaming: false, live: null });
    tick();
  };
}

/** Without a stream: read the state, and try the stream again from time to time. */
async function tick() {
  clearTimeout(timer);
  if (state.link === "quit" || state.link === "denied") return;
  if (!stream) {
    try { await takeRun(api.run); } catch { /* the link state says it */ }
    if (!document.hidden && !stream && state.link === "ok" && Date.now() >= reopenAt) open();
  }
  if (!stream) timer = setTimeout(tick, document.hidden ? HIDDEN : POLL);
}

/** A hidden tab gives its stream back: a browser only grants six connections to the program, all tabs together. */
export function connect() {
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) { stream?.close(); stream = null; set({ streaming: false, live: null }); }
    else reopenAt = 0;
    void tick();
  });
  void tick();
}
