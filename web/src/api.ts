// Mirror of internal/api/api.go and of the types it embeds. JSON under /api/v1; an error is a Fault with a 4xx or 5xx status.

export type Fault = { code: string; params?: Record<string, unknown> };

export type Card = {
  id: string; name: string; vendor: string; kind: "dedicated" | "shared" | "unified"; source: string;
  total_mib: number; free_mib: number; util_pct: number; temp_c: number;
};
export type Program = { name: string; used_mib: number };
export type Machine = {
  os: string; os_version: string; cpu: string; threads: number; fast_cores?: number;
  ram_total_mib: number; ram_free_mib: number; disk_free_mib: number;
  cards: Card[] | null; cards_unread?: boolean; programs: Program[] | null; driver: string; cuda: string; monitored: boolean;
};
export type Present = { id: string; name: string; size_mib: number; ours: boolean };
export type PC = {
  machine: Machine; fits_mib: number; where: "card" | "ram"; present: Present[] | null;
  folder: string; hosts: string[] | null; version: string; warnings: Fault[] | null;
};

export const NEEDS = ["chat", "documents", "code", "tools", "reason"] as const;
export const LENGTHS = ["messages", "pages", "huge"] as const;
export const PRIORITIES = ["fast", "balanced", "quality"] as const;
export const FORMULAS = ["express", "full", "night"] as const;
export type NeedID = (typeof NEEDS)[number];
export type Length = (typeof LENGTHS)[number];
export type Priority = (typeof PRIORITIES)[number];
export type Formula = (typeof FORMULAS)[number];
export type Need = {
  need: NeedID | ""; length: Length | ""; priority: Priority | ""; shared: boolean; formula: Formula | ""; test_lang: "fr" | "en" | ""; processor: boolean;
  keep_mib: number;
};
export type KeepChoice = { keep_mib: number; model: string; size_mib: number };
export type Keep = { where: "card" | "ram"; advised_mib: number; choices: KeepChoice[] | null };

export type Offer = {
  id: string; name: string; quant: string; arch: string; repo?: string; revision?: string;
  files: { path: string; size: number; sha256: string; role: string }[] | null;
  experts: boolean; ctx_train: number; min_build: number; languages: string[] | null;
  license: { id: string; url: string; free: boolean }; sampling: Record<string, unknown> | null;
  thinking: string; reason: string; source_url?: string;
};
export type Planned = {
  offer: Offer; fit: "card" | "spill" | "ram"; need_mib: number; on_disk: boolean; download_s: number; removed: boolean; spare: boolean; lang_ok: boolean;
};
export type Plan = {
  need: Need; ctx: number; models: Planned[] | null; formulas: { formula: Formula; test_s: number }[] | null;
  room: { need_mib: number; free_mib: number }; problems: Fault[] | null;
};

export type RunState = "none" | "running" | "stopping" | "paused" | "done" | "failed";
export type Phase = "engine" | "download" | "triage" | "quality" | "tune" | "control" | "done";
export type Tally = { right: number; asked: number };
export type Ranked = {
  model: string; name: string; score: number; lo: number; hi: number; asked: number; first?: Tally;
  read_tps: number; write_tps: number; ttft_s: number; time_s: number; used_mib: number; out?: Fault;
};
export type Run = {
  id: number; state: RunState; need: Need; phase: Phase; model: string; setting: string[] | null;
  done: number; total: number; left_s: number; ranking: Ranked[] | null; variant: string; fault?: Fault;
};
export type Live = {
  phase: "" | "load" | "read" | "think" | "write"; tps: number; tokens: number;
  cards: Card[] | null; ram_free_mib: number; download?: { model: string; done: number; total: number; bps: number };
};

export type Option = Ranked & { quant: string; variant: string; think: boolean; settings: string[] | null; where: "card" | "spill" | "ram" };
export type Answer = {
  trial_id: number; at: string; need: Need; ctx: number; winner: Option; gain_pct: number; tuned: boolean;
  threshold: number; below: boolean; all_slow: boolean; tied: string[] | null; faster?: Option; fairer?: Option;
  others: Ranked[] | null; machine: Machine; engine: string; bank: string; notes: Fault[] | null; losers: Present[] | null;
};
export type Tuning = {
  settings: string[] | null; round: number; read_tps: number; write_tps: number; time_s: number; gain_pct: number; kept: boolean; fault?: Fault;
};
export type Family = { family: string; right: number; asked: number };
export type Details = {
  answer?: Answer; models: Ranked[] | null; tuning: Tuning[] | null; families: Record<string, Family[]> | null; command: string[] | null;
};
export type Launched = { running: boolean; starting?: boolean; model: string; chat_url: string; api_url: string; fault?: Fault };
export type Export = { text: string; kept: string[] | null; lost: string[] | null };
export type Settings = { lang: string; folder: string; check_updates: boolean };
/** What the window of the system lets the user choose. */
export type Ask = { what: "folder" | "model"; start: string; title: string };
export type Picked = { path: string; fault?: Fault };
export type Folder = { path: string; free_mib: number; small: boolean; fault?: Fault };
export type Trial = { id: number; at: string; state: string; need: Need; winner: string };
export type Shell = "powershell" | "cmd" | "bash";
export type Share = { text: string; url: string };

/** Status 0: the program did not answer at all. */
export class ApiError extends Error {
  fault: Fault;
  status: number;
  constructor(fault: Fault, status: number) {
    super(fault.code);
    this.fault = fault;
    this.status = status;
  }
}

/** Told of every call that shows whether the program is there (true), silent (false) or refuses this page (null). */
let heard: (there: boolean | null) => void = () => {};
export const onHeard = (f: typeof heard) => { heard = f; };

async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/v1/${path}`, {
      method, credentials: "same-origin", signal,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    if (!signal?.aborted) heard(false); // given up by the page itself
    throw new ApiError({ code: "internal" }, 0);
  }
  if (path !== "session") heard(res.status === 401 ? null : true); // see main.tsx
  const text = await res.text();
  let data: unknown;
  try { data = text ? JSON.parse(text) : undefined; } catch { data = undefined; }
  if (!res.ok) {
    const f = data as Fault | undefined;
    throw new ApiError(f && typeof f.code === "string" ? f : { code: "internal" }, res.status);
  }
  return data as T;
}

const query = (q: Record<string, string | number | undefined>) => {
  const s = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) if (v !== undefined) s.set(k, String(v));
  return s.size ? `?${s}` : "";
};

export const api = {
  session: (token: string) => call<void>("POST", "session", { token }),
  pc: () => call<PC>("GET", "pc"),
  readPC: () => call<PC>("POST", "pc/read"),
  need: () => call<Need>("GET", "need"),
  keep: (need: string, length: string) => call<Keep>("GET", `need/keep${query({ need, length })}`),
  setNeed: (n: Need) => call<Need | undefined>("PUT", "need", n),
  plan: () => call<Plan>("GET", "plan"),
  addModel: (path: string) => call<Plan>("POST", "plan/models", { path }),
  removeModel: (id: string) => call<Plan>("DELETE", `plan/models${query({ id })}`),
  restoreModel: (id: string) => call<Plan>("POST", `plan/models/restore${query({ id })}`),
  run: () => call<Run>("GET", "run"),
  start: () => call<Run>("POST", "run/start"),
  stop: () => call<Run>("POST", "run/stop"),
  resume: () => call<Run>("POST", "run/resume"),
  abandon: () => call<Run>("POST", "run/abandon"),
  answer: (id?: number) => call<Answer>("GET", `answer${query({ id })}`),
  details: (id?: number) => call<Details>("GET", `details${query({ id })}`),
  trials: () => call<Trial[] | null>("GET", "trials"),
  launch: (id?: number) => call<Launched>("POST", `launch${query({ id })}`),
  stopLaunch: () => call<Launched | undefined>("POST", "launch/stop"),
  launched: () => call<Launched>("GET", "launch"),
  command: (shell: Shell, id?: number) => call<{ text: string }>("GET", `command${query({ id, shell })}`),
  shortcut: (id?: number) => call<{ path: string }>("POST", `shortcut${query({ id })}`),
  export: (to: "ollama" | "lmstudio", id?: number) => call<Export>("GET", `export${query({ id, to })}`),
  cleanup: (ids: string[], confirm: boolean) => call<Present[] | null | undefined>("POST", "cleanup", confirm ? { ids, confirm } : { ids }),
  share: (kind: "card" | "problem", lang: string, id?: number) => call<Share>("GET", `share${query({ id, kind, lang })}`),
  report: () => call<{ text: string }>("GET", "report"),
  saveReport: () => call<{ path: string }>("POST", "report"),
  settings: () => call<Settings>("GET", "settings"),
  setSettings: (s: Settings) => call<Settings | undefined>("PUT", "settings", s),
  folder: (path?: string) => call<Folder>("GET", `folder${query({ path })}`),
  canPick: () => call<{ can: boolean }>("GET", "pick"),
  /** Waits until the user closes the window of the system; "" when it is canceled. */
  pick: async (ask: Ask, signal: AbortSignal) => {
    const p = await call<Picked>("POST", "pick", ask, signal);
    if (p.fault) throw new ApiError(p.fault, 200);
    return p.path;
  },
  quit: () => call<void>("POST", "quit"),
};
