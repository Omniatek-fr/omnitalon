// A pretend program: its data for every state the interface has to show. Models are real names, measures are invented.
const GB = 1024;
const file = (gb) => [{ path: "model.gguf", size: Math.round(gb * GB * 1048576), sha256: "0".repeat(64), role: "weights" }];
const free = { id: "Apache-2.0", url: "https://www.apache.org/licenses/LICENSE-2.0", free: true };
const offer = (id, name, quant, gb, more = {}) => ({
  id, name, quant, arch: "qwen35", files: file(gb), experts: false, ctx_train: 262144, min_build: 0, languages: ["fr", "en"],
  license: free, sampling: { temperature: 0.7 }, thinking: "switchable", reason: "", ...more,
});
export const OFFERS = [
  offer("qwen3.5-9b/q4_k_m", "Qwen3.5 9B", "Q4_K_M", 5.3, { reason: "reason.first_choice_8gb", source_url: "https://atomic.chat/blog/guides/best-local-llm-8gb" }),
  offer("ornith-1.5-9b/q4_k_m", "Ornith 1.5 9B", "Q4_K_M", 5.4, { languages: ["en"], reason: "reason.coding_tuned", source_url: "https://huggingface.co/ornith-ai/Ornith-1.5-9B" }),
  offer("qwen4-35b-a3b/ud-iq2_s", "Qwen4 35B-A3B", "UD-IQ2_S", 13.1, { experts: true, reason: "reason.best_without_thinking", source_url: "https://artificialanalysis.ai/models/open-source/small" }),
  offer("qwen3.5-4b/q4_k_m", "Qwen3.5 4B", "Q4_K_M", 2.6, { reason: "reason.small_all_round", source_url: "https://atomic.chat/blog/guides/best-local-llm-8gb" }),
  offer("lfm3-1.7b/q8_0", "LFM3 1.7B", "Q8_0", 1.7, { reason: "reason.first_small_multilingual", source_url: "https://huggingface.co/LiquidAI/LFM3-1.7B", license: { id: "LFM 1.0", url: "https://huggingface.co/LiquidAI/LFM3-1.7B", free: false } }),
  offer("nanbeige4.3-3b/q4_k_m", "Nanbeige 4.3 3B", "Q4_K_M", 2.6, { languages: ["en", "zh"], reason: "reason.top_under_20b", source_url: "https://artificialanalysis.ai/models/open-source/small" }),
];
const [Q9, ORNITH, Q35, Q4, LFM, NAN] = OFFERS;

const CARD = { id: "0000:03:00.0", name: "NVIDIA GeForce RTX 3060 Ti", vendor: "nvidia", kind: "dedicated", source: "nvidia-smi", total_mib: 8192, free_mib: 7010, util_pct: 4, temp_c: 41 };
const MACHINE = {
  os: "windows", os_version: "Windows 11 25H2", cpu: "Intel Core i5-12400F", threads: 12, ram_total_mib: 32 * GB, ram_free_mib: 22.4 * GB, disk_free_mib: 214 * GB,
  cards: [CARD], programs: [{ name: "chrome.exe", used_mib: 612 }, { name: "Discord.exe", used_mib: 228 }, { name: "dwm.exe", used_mib: 184 }], driver: "581.29", cuda: "13.1", monitored: true,
};
const PC = {
  machine: MACHINE, fits_mib: 5650, where: "card", folder: "C:\\Users\\moi\\AppData\\Local\\Omnitalon\\models", version: "0.1.0", warnings: [],
  present: [{ id: "user/mistral-7b-instruct", name: "mistral-7b-instruct", size_mib: 4170, ours: false }],
  hosts: ["github.com", "release-assets.githubusercontent.com", "huggingface.co", "cdn-lfs.huggingface.co", "pypi.org", "files.pythonhosted.org"],
};
const NEED = { need: "documents", length: "pages", priority: "balanced", shared: false, formula: "full", test_lang: "fr", processor: false, keep_mib: 0 };

/** The amounts that a shared PC may leave to the other programs, as models.RangeOf and app.Keep give them. */
export const keepOf = ({ cards, ram_total_mib: ram, ram_free_mib: free }, length) => {
  const c = cards?.find((x) => x.kind !== "shared"), mac = c?.kind === "unified", gib = (x) => Math.ceil(x / GB - 0.5);
  const least = c ? 2 : Math.max(2, Math.ceil(Math.min(4, ram / GB / 4))), advised = mac ? Math.max(2, gib(ram / 8)) : c ? 2 : Math.max(least, gib(ram / 4));
  const most = Math.max(advised, gib((c && !mac ? c.total_mib : ram) / 2)), cache = length === "messages" ? 0.5 : 1, choices = [];
  for (let k = least; k <= most; k++) {
    const room = mac ? Math.min(c.total_mib / GB - 1, free / GB - k) : c ? (c.free_mib < 0 ? c.total_mib - GB : c.free_mib) / GB - k : free / GB - k;
    const o = OFFERS.filter((x) => (x.files[0].size / GB ** 3) * 1.1 + cache <= room).sort((a, b) => b.files[0].size - a.files[0].size)[0];
    if (k > advised && !o) break;
    choices.push({ keep_mib: k * GB, model: o?.name ?? "", size_mib: o ? Math.round(o.files[0].size / 1048576) : 0 });
  }
  return { where: c ? "card" : "ram", advised_mib: advised * GB, choices };
};

const ranked = (o, score, asked, read, write, time, used, more = {}) => {
  const m = asked ? 1.96 * Math.sqrt((score * (1 - score)) / asked) : 0;
  return { model: o.id, name: o.name, score, lo: score < 0 ? -1 : Math.max(0, score - m), hi: score < 0 ? -1 : Math.min(1, score + m), asked, read_tps: read, write_tps: write, ttft_s: +(12000 / read).toFixed(2), time_s: time, used_mib: used, ...more };
};
const option = (r, o, more = {}) => ({ ...r, quant: o.quant, variant: "cuda13", think: false, settings: [], where: "card", ...more });
const out = (o, code) => ranked(o, -1, 0, -1, -1, -1, -1, { out: { code } });
const loser = (o) => ({ id: o.id, name: o.name, size_mib: Math.round(o.files[0].size / 1048576), ours: true });

const TUNED = ranked(Q9, 0.883, 60, 2310, 46.2, 16, 7012);
const W0 = ranked(Q9, 0.883, 60, 1890, 41.1, 18.5, 6890), R2 = ranked(Q35, 0.917, 60, 760, 38.4, 28.8, 7340), R3 = ranked(Q4, 0.75, 12, 3900, 84.5, 9, 4120);

const answer = (p = {}) => ({
  trial_id: 7, at: "2027-01-12T21:14:00Z", need: NEED, ctx: 32768,
  winner: option(TUNED, Q9, { settings: ["ub/2048", "spec/ngram"] }), gain_pct: 15.6, tuned: true, threshold: 0.85, below: false, all_slow: false, tied: [],
  faster: option(R3, Q4), fairer: option(R2, Q35, { where: "spill" }), others: [R2, R3], machine: MACHINE, engine: "llama.cpp b13368", bank: "2027.1",
  notes: [], losers: [loser(Q35), loser(Q4)], ...p,
});
const TUNING = [
  [[], 1, 1890, 41.1, 18.5, 0, false], [["ub/1024"], 1, 2105, 41, 17.9, 3.4, true], [["ub/2048"], 1, 2310, 40.9, 17.4, 6.3, true], [["spec/ngram"], 1, 1885, 46.8, 17.1, 8.2, true],
  [[], 2, 1894, 41, 18.5, 0, false], [["ub/2048", "spec/ngram"], 2, 2310, 46.2, 16, 15.6, true], [["spec/ngram"], 2, 1888, 46.6, 17.1, 8.2, false],
].map(([settings, round, read_tps, write_tps, time_s, gain_pct, kept]) => ({ settings, round, read_tps, write_tps, time_s, gain_pct, kept }));
TUNING.splice(4, 0, { settings: ["spec/mtp"], round: 1, read_tps: -1, write_tps: -1, time_s: -1, gain_pct: 0, kept: false, fault: { code: "engine.start" } });
const families = (k) => [["extraction", 18, 17], ["summary", 14, 12], ["long_context", 16, 14], ["instructions", 12, 10]].map(([family, asked, r]) => ({ family, asked, right: Math.max(0, r - k) }));
export const details = (a) => ({
  answer: a, models: [a.winner, ...a.others], tuning: a.tuned ? TUNING : [], families: a.winner.score < 0 ? {} : { [a.winner.model]: families(0), [Q35.id]: families(-1), [Q4.id]: families(3) },
  command: ["llama-server.exe", "-m", "C:\\Users\\moi\\AppData\\Local\\Omnitalon\\models\\Qwen3.5-9B-Q4_K_M.gguf", "-c", "32768", "-ub", "2048", "--spec-type", "ngram-mod", "--fit", "on", "--fit-target", "1024", "--cors-origins", "localhost"],
});

const planned = (o, fit, s, more = {}) => ({ offer: o, fit, need_mib: 0, on_disk: false, download_s: s, removed: false, spare: false, lang_ok: o.languages.includes("fr"), ...more });
const plan = (p = {}) => ({
  need: NEED, ctx: 32768, models: [planned(Q9, "card", 118), planned(Q35, "spill", 290), planned(Q4, "card", 58, { on_disk: true })],
  formulas: [{ formula: "express", test_s: 1500 }, { formula: "full", test_s: 3900 }, { formula: "night", test_s: 21600 }], room: { need_mib: 18.4 * GB, free_mib: 214 * GB }, problems: [], ...p,
});

const NONE = { id: 0, state: "none", need: { need: "", length: "", priority: "", shared: false, formula: "", test_lang: "", processor: false, keep_mib: 0 }, phase: "engine", model: "", setting: [], done: 0, total: 0, left_s: -1, ranking: [], variant: "" };
const run = (p = {}) => ({ id: 8, state: "running", need: NEED, phase: "triage", model: Q35.id, setting: [], done: 7, total: 20, left_s: 3480, ranking: [ranked(Q9, 0.833, 12, 1890, 41.1, 18.5, 6890)], variant: "cuda13", ...p });
const tri = [ranked(Q9, 0.875, 40, 1890, 41.1, 18.5, 6890), ranked(Q35, 0.925, 40, 760, 38.4, 28.8, 7340), ranked(Q4, 0.75, 12, 3900, 84.5, 9, 4120), out(LFM, "model.wrong")];

const DONE = { id: 7, at: "2027-01-12T21:14:00Z", state: "done", need: NEED, winner: Q9.name };
const OLD = [DONE, { id: 5, at: "2026-12-30T18:02:00Z", state: "done", need: { ...NEED, need: "chat", length: "messages", priority: "fast" }, winner: Q4.name }, { id: 4, at: "2026-12-30T09:40:00Z", state: "abandoned", need: { ...NEED, need: "code" }, winner: "" }];
const without = (m) => ({ ...PC, machine: { ...MACHINE, ...m } });
const noCard = { cards: [], programs: [], monitored: true, driver: "", cuda: "", ram_total_mib: 16 * GB, ram_free_mib: 9.8 * GB };
const BLIND = { ...noCard, ram_total_mib: -1, ram_free_mib: -1, disk_free_mib: -1 };
const cpu = (o, s, asked, write, time) => ranked(o, s, asked, 92, write, time, 3300);

const HELD = { code: "card.busy", params: { card: CARD.name, used_mib: 5992, total_mib: 8192, fits_mib: 5300, programs: ["game.exe", "chrome.exe"], processor: true } };
/** Each scenario: the screen to open, and what differs from a calm PC where nothing was tried yet. */
export const SCENARIOS = {
  first: { screen: "pc" },
  nocard: { screen: "pc", pc: { ...without(noCard), fits_mib: 5800, where: "ram", present: [] } },
  integrated: { screen: "pc", pc: { ...without({ ...noCard, cards: [{ ...CARD, id: "0", name: "Intel Iris Xe Graphics", vendor: "intel", kind: "shared", source: "dxgi+pdh", total_mib: -1, free_mib: -1 }] }), fits_mib: 5800, where: "ram", present: [] } },
  mac: { screen: "pc", pc: { ...without({ os: "darwin", os_version: "macOS 15.7 (24G222)", cpu: "Apple M2 Pro", threads: 10, fast_cores: 6, driver: "", cuda: "", ram_total_mib: 16 * GB, ram_free_mib: 9.8 * GB,
    cards: [{ ...CARD, id: "apple", name: "Apple M2 Pro", vendor: "apple", kind: "unified", source: "sysctl+vm_stat", total_mib: 10922, free_mib: 9.8 * GB, util_pct: -1, temp_c: -1 }],
    programs: [{ name: "Google Chrome", used_mib: 1840 }, { name: "Slack", used_mib: 610 }] }), fits_mib: 6100, warnings: [] } },
  unmonitored: { screen: "pc", pc: { ...without({ cards: [{ ...CARD, name: "AMD Radeon RX 6600", vendor: "amd", source: "", free_mib: -1, util_pct: -1, temp_c: -1 }], programs: [], monitored: false, driver: "", cuda: "" }), warnings: [{ code: "card.unmonitored" }], fits_mib: 5200 } },
  busy: { screen: "pc", pc: { ...without({ cards: [{ ...CARD, free_mib: 2200 }], programs: [{ name: "game.exe", used_mib: 4900 }, ...MACHINE.programs] }), fits_mib: 900, warnings: [HELD] } },
  "nothing-fits": { screen: "pc", pc: { ...without({ ...noCard, ram_total_mib: 4 * GB, ram_free_mib: 1.1 * GB }), fits_mib: 0, where: "ram", present: [] } },
  unreadable: { screen: "pc", pc: { ...without(BLIND), fits_mib: -1, where: "ram", present: [] }, answer: answer({ machine: { ...MACHINE, ...BLIND }, winner: option(TUNED, Q9, { where: "ram", variant: "cpu" }) }) },
  need: { screen: "need" },
  plan: { screen: "plan", need: NEED },
  "plan-cpu": { screen: "plan", need: NEED, plan: plan({ models: [planned(Q4, "ram", -1), planned(LFM, "ram", -1), planned(NAN, "ram", -1, { removed: true })], formulas: [{ formula: "express", test_s: 5400 }, { formula: "full", test_s: 12600 }, { formula: "night", test_s: 36000 }], room: { need_mib: 4.3 * GB, free_mib: 61 * GB } }) },
  "plan-empty": { screen: "plan", need: NEED, plan: plan({ models: [], room: { need_mib: 0, free_mib: 61 * GB }, problems: [{ code: "plan.empty" }] }) },
  "plan-busy": { screen: "plan", need: NEED, plan: plan({ models: [], room: { need_mib: 0, free_mib: 61 * GB }, problems: [HELD] }) },
  "plan-express": { screen: "plan", need: { ...NEED, formula: "express" }, plan: plan({ need: { ...NEED, formula: "express" }, models: [planned(Q9, "card", 118), planned(Q35, "spill", 290, { spare: true }), planned(Q4, "card", 58, { on_disk: true, spare: true })], room: { need_mib: 5.3 * GB, free_mib: 214 * GB } }) },
  "plan-processor": { screen: "plan", need: { ...NEED, processor: true }, plan: plan({ need: { ...NEED, processor: true }, models: [planned(Q4, "ram", 58)], room: { need_mib: 2.6 * GB, free_mib: 214 * GB } }) },
  "no-room": { screen: "plan", need: NEED, plan: plan({ room: { need_mib: 18.4 * GB, free_mib: 11.2 * GB }, problems: [{ code: "disk.room" }] }) },
  "disk-gone": { screen: "plan", need: NEED, settings: { lang: "", folder: "E:\\modeles", check_updates: true }, plan: plan({ room: { need_mib: 18.4 * GB, free_mib: -1 }, problems: [{ code: "disk.gone" }] }) },
  offline: { screen: "plan", need: NEED, plan: plan({ problems: [{ code: "net.offline" }], models: plan().models.map((m) => ({ ...m, download_s: -1 })) }) },
  "other-tab": { screen: "plan", need: NEED, run: run() },
  engine: { screen: "trials", run: run({ phase: "engine", model: "", done: 0, total: 3, left_s: -1, ranking: [] }), download: { model: "engine", done: 141e6, total: 229711961, bps: 38e6 } },
  download: { screen: "trials", need: NEED, run: run({ phase: "download", model: Q35.id, done: 1, total: 3, left_s: 4210, ranking: [] }), download: { model: Q35.id, done: 5.9e9, total: 14.07e9, bps: 48.2e6 } },
  triage: { screen: "trials", need: NEED, run: run() },
  quality: { screen: "trials", run: run({ phase: "quality", model: Q9.id, done: 81, total: 120, left_s: 1960, ranking: tri }), notice: { code: "trial.slept" } },
  tuning: { screen: "trials", run: run({ phase: "tune", model: Q9.id, setting: ["ub/2048"], done: 3, total: 8, left_s: 540, ranking: tri }) },
  polling: { screen: "trials", need: NEED, run: run(), noStream: true },
  paused: { screen: "trials", run: run({ state: "paused", phase: "quality", model: Q9.id, done: 81, total: 120, left_s: 1960, ranking: tri }) },
  "paused-offline": { screen: "trials", run: run({ state: "paused", phase: "download", done: 1, total: 3, ranking: [], fault: { code: "net.offline" } }) },
  failed: { screen: "trials", run: run({ state: "failed", phase: "engine", model: "", ranking: [], fault: { code: "engine.start" } }) },
  answer: { screen: "answer", answer: answer() },
  running: { screen: "answer", answer: answer(), launched: { running: true, model: Q9.id, chat_url: "http://127.0.0.1:21110/", api_url: "http://127.0.0.1:21110/v1" } },
  express: { screen: "answer", answer: answer({ need: { ...NEED, formula: "express" }, winner: option(ranked(Q9, -1, 0, 2310, 46.2, 16, 7012, { first: { right: 9, asked: 12 } }), Q9, { settings: ["ub/2048"] }), gain_pct: 9.4, threshold: 0.85, faster: undefined, fairer: undefined, others: [], losers: [] }) },
  poor: { screen: "answer", answer: answer({ need: { ...NEED, formula: "express" }, winner: option(ranked(LFM, -1, 0, 3900, 84.5, 9, 4120, { first: { right: 5, asked: 12 } }), LFM), gain_pct: 0, faster: undefined, fairer: undefined, others: [out(Q4, "model.wrong"), out(NAN, "disk.room")], losers: [loser(Q4)], notes: [{ code: "quality.poor", params: { right: 5, asked: 12 } }] }) },
  default: { screen: "answer", answer: answer({ winner: option(W0, Q9), gain_pct: 0, fairer: undefined }) },
  tie: { screen: "answer", answer: answer({ tied: [Q35.name], fairer: undefined }) },
  below: { screen: "answer", answer: answer({ winner: option(ranked(Q4, 0.733, 60, 3900, 84.5, 9, 4120), Q4), below: true, faster: undefined, fairer: undefined, others: [ranked(Q9, 0.717, 60, 1890, 41.1, 18.5, 6890)] }) },
  slow: { screen: "answer", pc: { ...without(noCard), fits_mib: 5800, where: "ram" }, answer: answer({ machine: { ...MACHINE, ...noCard }, winner: option(cpu(Q4, 0.867, 60, 6.4, 208), Q4, { where: "ram", variant: "cpu", settings: ["threads/6"] }), all_slow: true, gain_pct: 6, faster: option(cpu(LFM, 0.6, 12, 7.8, 151), LFM, { where: "ram", variant: "cpu" }), fairer: undefined, others: [cpu(LFM, 0.6, 12, 7.8, 151)], losers: [loser(LFM)] }) },
  "one-failed": { screen: "answer", answer: answer({ others: [R3, out(Q35, "engine.start"), out(ORNITH, "model.wrong")], fairer: undefined, notes: [{ code: "sandbox.off" }, { code: "model.reach", params: { ctx: 65536 } }, { code: "tune.refused" }] }) },
  home: { screen: "home", answer: answer(), trials: OLD },
  details: { screen: "details", answer: answer({ need: { ...NEED, shared: true, keep_mib: 2048 }, others: [R2, R3, out(LFM, "model.wrong")] }), trials: OLD },
  settings: { screen: "settings" },
  "settings-gone": { screen: "settings", settings: { lang: "", folder: "E:\\modeles", check_updates: true }, noPick: true },
  "settings-pick": { screen: "settings", pickFault: "pick.open" },
  denied: { screen: "", denied: true },
  lost: { screen: "", lost: true },
};

export const defaults = () => ({
  pc: PC, need: null, plan: plan(), run: NONE, answer: null, trials: null, launched: { running: false, model: "", chat_url: "", api_url: "" },
  settings: { lang: "", folder: PC.folder, check_updates: true },
});
export { answer as makeAnswer, plan as makePlan, run as makeRun, tri as TRIAGED, DONE };
