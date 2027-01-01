// The API of the program, pretended. `npm run dev` puts it behind Vite; `npm run mock` serves dist/ with the headers of the
// real server. Open /?scenario=<name> to choose a state (names: mock/scenarios.mjs); without one, a whole journey can be played.
import { createReadStream, existsSync, statSync } from "node:fs";
import { createServer } from "node:http";
import { extname, join, normalize, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { DONE, SCENARIOS, defaults, details, keepOf, makeAnswer, makeRun, TRIAGED } from "./scenarios.mjs";

const CSP = "default-src 'self'; frame-ancestors 'none'";
const sessions = new Map();

function session(req) {
  const id = /(?:^|; )mock=([\w.-]+)/.exec(req.headers.cookie ?? "")?.[1] ?? "first";
  if (!sessions.has(id)) {
    const s = SCENARIOS[id.split(".")[0]] ?? SCENARIOS.first;
    const st = structuredClone({ ...defaults(), ...s });
    st.trials = st.trials ?? (st.answer ? [{ ...DONE, need: st.answer.need, winner: st.answer.winner.name }] : []);
    st.clients = new Set();
    sessions.set(id, st);
  }
  return sessions.get(id);
}

/** The journey of a trial, faster than life: one phase every few seconds, then the answer. */
const PLAY = [["engine", "", 3], ["download", 0, 6], ["download", 1, 6], ["triage", 0, 8], ["triage", 1, 8], ["triage", 3, 8], ["quality", 0, 12], ["quality", 1, 12], ["tune", 0, 8], ["control", 0, 4]];
function play(st) {
  clearInterval(st.timer);
  st.at ??= { i: 0, done: 0 };
  st.timer = setInterval(() => {
    const [phase, model, total] = PLAY[st.at.i], ids = [TRIAGED[0].model, TRIAGED[1].model, "", TRIAGED[2].model];
    st.run = makeRun({ need: st.need ?? st.run.need, phase, model: model === "" ? "" : ids[model], done: st.at.done, total, setting: phase === "tune" ? ["ub/2048"] : [],
      left_s: st.at.i < 3 ? -1 : 60 * PLAY.length - 60 * st.at.i, ranking: TRIAGED.slice(0, st.at.i < 4 ? 0 : st.at.i < 5 ? 1 : st.at.i < 6 ? 2 : 4) });
    st.download = phase === "download" ? { model: st.run.model, done: st.at.done * 1e9, total: total * 1e9, bps: 48e6 } : undefined;
    if (++st.at.done > total) { st.at.done = 0; st.at.i++; }
    if (st.at.i >= PLAY.length) {
      clearInterval(st.timer);
      st.answer = makeAnswer({ trial_id: 8, need: st.need });
      st.trials = [{ ...DONE, id: 8, need: st.need }, ...st.trials];
      st.run = { ...st.run, state: "done", phase: "done" };
      st.at = undefined;
    }
    send(st, "run", st.run);
  }, 700);
}
const send = (st, name, data) => { for (const res of st.clients) res.write(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`); };

/** What the model does this second: it reads, then writes, then starts again. */
function live(st, tick) {
  const c = st.pc.machine.cards[0], writing = tick % 24 > 3, slow = st.run.phase === "engine" || st.run.phase === "download";
  const base = { cards: c ? [{ ...c, free_mib: slow || c.free_mib < 0 ? c.free_mib : 1240 - (tick % 5) * 12, util_pct: slow ? 3 : 96, temp_c: slow ? 42 : 67 }] : [], ram_free_mib: 17800 + (tick % 7) * 30, download: st.download };
  if (slow) return { ...base, phase: "", tps: 0, tokens: 0 };
  return writing ? { ...base, phase: "write", tps: +(41 + 2.5 * Math.sin(tick / 3) + (tick * 7919 % 13) / 9).toFixed(1), tokens: (tick % 24) * 41 } : { ...base, phase: tick % 24 ? "read" : "load", tps: 0, tokens: 0 };
}

const SHARE = "PC : Windows 11, RTX 3060 Ti (8 Go), 32 Go de mémoire vive\nBesoin : documents, équilibre\nRéponse : Qwen3.5 9B Q4_K_M, llama.cpp b13368\nVitesse : 46 jetons/s, une réponse en 16 s\nQualité : 88 % (80 à 96 %), 60 questions\nGain sur les réglages par défaut : 16 %\n";

const REPORT = `OMNITALON - FICHIER DE DIAGNOSTIC / DIAGNOSTIC FILE\n\n######## PROGRAM\nomnitalon 0.1.0, windows/amd64, llama.cpp b13368\nfolder <data>\n\n######## LAST TRIALS\ntrial 8, 2027-01-12T21:14:00Z, failed\nfault engine.start variant=vulkan\n\n######## LOG OF THE PROGRAM\n${"2027/01/12 21:14:02 engine vulkan: refused after 3.1 s: engine.start variant=vulkan\n".repeat(40)}`;

async function route(st, req, res, path, q, body) {
  const ok = (x) => { res.writeHead(200, { "Content-Type": "application/json", "Cache-Control": "no-store" }); res.end(JSON.stringify(x ?? null)); };
  const fail = (status, code, params) => { res.writeHead(status, { "Content-Type": "application/json" }); res.end(JSON.stringify({ code, params })); };
  const setRun = (r) => { st.run = r; send(st, "run", r); ok(r); };
  const flip = (id, removed) => { st.plan.models = st.plan.models.map((m) => (m.offer.id === id ? { ...m, removed } : m)); ok(st.plan); };
  const other = () => (st.answer && q.get("id") === "5" ? { ...st.answer, trial_id: 5 } : st.answer);
  switch (`${req.method} ${path}`) {
    case "POST session": res.writeHead(204); return res.end();
    case "GET pc": return ok(st.pc);
    case "POST pc/read": await new Promise((r) => setTimeout(r, 400)); return ok(st.pc);
    case "GET need": return st.need ? ok(st.need) : fail(409, "need.missing");
    case "GET need/keep": return ok(keepOf(st.pc.machine, q.get("length")));
    case "PUT need": st.need = body; st.plan.need = body; return ok(body);
    case "GET plan": return st.need ? ok({ ...st.plan, need: st.need }) : fail(409, "need.missing");
    case "POST plan/models": {
      if (!/\.gguf$/i.test(body.path)) return fail(400, "path.wrong", { why: "model" });
      const name = body.path.split(/[\\/]/).pop().replace(/\.gguf$/i, ""), first = st.plan.models[0] ?? { offer: { files: [] }, fit: "card", need_mib: 0, download_s: 0, lang_ok: true };
      st.plan.models.push({ ...first, on_disk: true, removed: false, offer: { ...first.offer, id: `user/${name}`, name, quant: "", reason: "user", source_url: undefined, license: { id: "", url: "", free: true } } });
      return ok(st.plan);
    }
    case "DELETE plan/models": return flip(q.get("id"), true);
    case "POST plan/models/restore": return flip(q.get("id"), false);
    case "GET run": return ok(st.run);
    case "POST run/start": if (["running", "paused"].includes(st.run.state)) return fail(409, "trial.open"); setRun(makeRun({ need: st.need, phase: "engine", model: "", ranking: [], done: 0, total: 3, left_s: -1 })); return play(st);
    case "POST run/stop": clearInterval(st.timer); setTimeout(() => { st.run = { ...st.run, state: "paused" }; send(st, "run", st.run); }, 900); return setRun({ ...st.run, state: "stopping" });
    case "POST run/resume": setRun({ ...st.run, state: "running", fault: undefined }); return play(st);
    case "POST run/abandon": st.at = undefined; return setRun({ ...defaults().run });
    case "GET answer": return st.answer ? ok(other()) : fail(404, "trial.missing");
    case "GET details": return st.answer ? ok(details(other())) : fail(404, "trial.missing");
    case "GET trials": return ok(st.trials);
    case "GET launch": return ok(st.launched);
    case "POST launch": await new Promise((r) => setTimeout(r, 900)); st.launched = { running: true, model: st.answer.winner.model, chat_url: "http://127.0.0.1:21110/", api_url: "http://127.0.0.1:21110/v1" }; return ok(st.launched);
    case "POST launch/stop": st.launched = { running: false, model: "", chat_url: "", api_url: "" }; return ok(st.launched);
    case "GET command": { const c = details(st.answer).command, l = q.get("shell") === "powershell" ? "& " : ""; return ok({ text: l + c.map((x) => (/[\\ ]/.test(x) ? (q.get("shell") === "cmd" ? `"${x}"` : `'${x}'`) : x)).join(" ") }); }
    case "POST shortcut": return ok({ path: "C:\\Users\\moi\\Desktop\\Qwen3.5 9B.lnk" });
    case "GET export": return ok(q.get("to") === "ollama"
      ? { text: "FROM C:\\Users\\moi\\AppData\\Local\\Omnitalon\\models\\Qwen3.5-9B-Q4_K_M.gguf\nPARAMETER num_ctx 32768\nPARAMETER num_batch 2048\nPARAMETER temperature 0.7", kept: ["ub/2048"], lost: ["spec/ngram"] }
      : { text: "Context Length: 32768\nEvaluation Batch Size: 2048\nTemperature: 0.7", kept: ["ub/2048"], lost: ["spec/ngram"] });
    case "POST cleanup": { const xs = st.answer.losers.filter((l) => body.ids.includes(l.id)); if (body.confirm) st.answer.losers = st.answer.losers.filter((l) => !xs.includes(l)); return ok(xs); }
    case "GET share": return ok({ text: SHARE, url: `https://github.com/Omniatek-fr/omnitalon/issues/new?${new URLSearchParams({ template: `${q.get("kind")}.yml`, details: SHARE })}` });
    case "GET report": await new Promise((r) => setTimeout(r, 600)); return ok({ text: REPORT });
    case "POST report": return ok({ path: "C:\\Users\\moi\\Downloads\\omnitalon-report-2027-01-12-2114.txt" });
    case "GET folder": { const p = q.get("path") || st.settings.folder, f = { path: p, free_mib: -1, small: false };
      if (!/^[A-Z]:\\/i.test(p)) return ok({ ...f, fault: { code: "path.wrong", params: { why: "absolute" } } });
      return ok(/^E/i.test(p) ? { ...f, fault: { code: "disk.gone" } } : /^D/i.test(p) ? { ...f, free_mib: 12.4 * 1024, small: true } : { ...f, free_mib: st.pc.machine.disk_free_mib }); }
    case "GET pick": return ok({ can: !st.noPick });
    case "POST pick": await new Promise((r) => setTimeout(r, 1200)); return ok(st.pickFault ? { path: "", fault: { code: st.pickFault } } : { path: body.what === "model" ? "D:\\modeles\\mon-modele-7b.Q4_K_M.gguf" : "D:\\modeles" });
    case "GET settings": return ok(st.settings);
    case "PUT settings": if (/^E/i.test(body.folder)) return fail(409, "disk.gone"); st.settings = body; return ok(body);
    case "POST quit": res.writeHead(204); return res.end();
    default: return fail(404, "internal");
  }
}

export async function mock(req, res, next) {
  const url = new URL(req.url, "http://localhost");
  const wanted = url.searchParams.get("scenario");
  if (wanted !== null && !url.pathname.startsWith("/api/")) {
    res.writeHead(302, { "Set-Cookie": `mock=${wanted}.${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}; Path=/; SameSite=Lax`, Location: `${url.pathname}#/${SCENARIOS[wanted]?.screen ?? ""}` });
    return res.end();
  }
  if (!url.pathname.startsWith("/api/v1/")) return next();
  const st = session(req);
  if (st.lost) return req.socket.destroy();
  if (st.denied) { res.writeHead(401, { "Content-Type": "application/json" }); return res.end('{"code":"session.needed"}'); }
  const path = url.pathname.slice("/api/v1/".length);
  if (path === "events") {
    if (st.noStream) { res.writeHead(204); return res.end(); }
    res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-store" });
    st.clients.add(res);
    res.write(`event: run\ndata: ${JSON.stringify(st.run)}\n\n`);
    if (st.notice) res.write(`event: notice\ndata: ${JSON.stringify(st.notice)}\n\n`);
    // a frozen scenario starts with a minute of samples, so that a capture shows a real curve
    let tick = 0;
    const one = () => { if (st.run.state === "running") res.write(`event: live\ndata: ${JSON.stringify(live(st, tick++))}\n\n`); };
    if (!st.at) for (let i = 0; i < 62; i++) one();
    const timer = setInterval(one, 1000);
    req.on("close", () => { clearInterval(timer); st.clients.delete(res); });
    return;
  }
  let raw = "";
  for await (const chunk of req) raw += chunk;
  await route(st, req, res, path, url.searchParams, raw ? JSON.parse(raw) : undefined);
}

// the types internal/server knows, and no other
const TYPES = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".woff2": "font/woff2" };

/** dist/ with the headers of the real server: what breaks under its policy breaks here too. */
export function serve(port = 0) {
  const root = fileURLToPath(new URL("../dist", import.meta.url));
  const server = createServer((req, res) => mock(req, res, () => {
    const path = normalize(join(root, decodeURIComponent(new URL(req.url, "http://localhost").pathname)));
    const file = path === root + sep || path === root ? join(root, "index.html") : path;
    if (!file.startsWith(root) || !existsSync(file) || !statSync(file).isFile()) { res.writeHead(404); return res.end(); }
    res.writeHead(200, { "Content-Type": TYPES[extname(file)] ?? "application/octet-stream", "Content-Security-Policy": CSP, "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer" });
    createReadStream(file).pipe(res);
  }));
  return new Promise((done) => server.listen(port, "127.0.0.1", () => done(server)));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  if (!existsSync(new URL("../dist/index.html", import.meta.url))) { console.error("dist/ is missing: npm run build"); process.exit(1); }
  const server = await serve(Number(process.argv[2] ?? 21180));
  const base = `http://127.0.0.1:${server.address().port}`;
  console.log(`${base}/?scenario=first\nscenarios: ${Object.keys(SCENARIOS).join(", ")}`);
}
