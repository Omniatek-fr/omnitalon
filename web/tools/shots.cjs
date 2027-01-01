// Opens every screen of the built interface, in both languages, both themes and three sizes, and fails on a console error, a
// request to the outside, a horizontal scroll, a text left as a key, or a screen without its title.
//   npm run build && npm run shots -- [--only=pc,answer] [--out=shots] [--quick]      (Playwright is installed apart: NODE_PATH)
const { execSync } = require("node:child_process");
const { mkdirSync, rmSync } = require("node:fs");
const { join } = require("node:path");
let chromium;
for (const where of ["playwright", `${process.env.HOME}/.local/lib/node_modules/playwright`]) try { ({ chromium } = require(where)); break; } catch { /* next */ }
if (!chromium) ({ chromium } = require(join(execSync("npm root -g").toString().trim(), "playwright")));

const arg = (n) => process.argv.find((a) => a.startsWith(`--${n}=`))?.split("=")[1];
const only = arg("only")?.split(","), out = arg("out") ?? join(__dirname, "../shots"), quick = process.argv.includes("--quick");
const SIZES = quick ? [[1366, 768], [390, 844]] : [[1366, 768], [1093, 614], [390, 844]];
const LANGS = quick ? ["fr"] : ["fr", "en"], THEMES = quick ? ["light"] : ["light", "dark"];

const click = (sel) => async (p) => { await p.locator(sel).first().click(); await p.waitForTimeout(350); };
const open = (hash) => async (p) => { await p.evaluate((h) => { location.hash = h; }, hash); await p.locator(".skeleton").first().waitFor({ state: "detached" }); await p.waitForTimeout(350); };
const next = (n) => click(`.next > li:nth-child(${n}) button`);
const report = (sel) => async (p) => { await click(sel)(p); await p.locator("dialog textarea").waitFor(); };
const shared = async (p) => { await open("#/need")(p); await p.locator("input[value=shared]").check(); await p.locator(".keep select").scrollIntoViewIfNeeded(); };
/** Windows and folds that no address opens: [scenario, name, what to do]. */
const MORE = [
  ["triage", "stop", click(".gobar .btn.danger")], ["triage", "help", click(".now .help")],
  ["triage", "help-closed", async (p) => { await click(".now .help")(p); await click("dialog header button")(p); await p.mouse.move(2, 300); await p.waitForTimeout(100); if (await p.locator(".bubble").count()) throw new Error("the bubble stays after its window is closed"); }],
  ["triage", "help-beside", async (p) => { await click(".now .help")(p); await p.mouse.click(4, 4); await p.waitForTimeout(350); if (await p.locator("dialog[open], .bubble").count()) throw new Error("a click beside the window leaves something open"); }],
  ["paused", "abandon", click(".gobar .btn.danger")], ["failed", "report", report(".gobar .btn:not(.primary)")], ["paused-offline", "report", report(".banner .btn")],
  ["need", "missing", click(".gobar .primary")], ["need", "shared", shared], ["mac", "shared", shared], ["nocard", "shared", shared], ["plan", "add", async (p) => { await p.locator(".fold summary").click(); const f = p.getByRole("textbox", { name: /GGUF/ }); if ((await f.count()) !== 1) throw new Error("the path field has no name"); await f.fill("notes.txt"); await p.locator(".add .btn").click(); await p.waitForTimeout(350); }],
  ["need", "missing", click(".gobar .primary")], ["plan", "add", async (p) => { await p.locator(".fold summary").click(); const f = p.getByRole("textbox", { name: /GGUF/ }); if ((await f.count()) !== 1) throw new Error("the path field has no name"); await f.fill("notes.txt"); await p.locator(".add [type=submit]").click(); await p.waitForTimeout(350); }],
  ["answer", "command", click(".launch .btn:nth-child(3)")], ["answer", "shortcut", click(".launch .btn:nth-child(2)")], ["answer", "export", next(2)], ["answer", "share", next(3)], ["answer", "clean", next(4)],
  ["answer", "clean-list", async (p) => { await next(4)(p); await click("dialog .primary")(p); }], ["one-failed", "open", click(".fold summary")],
  ["details", "tip", async (p) => { const b = await p.locator(".chart").first().boundingBox(); await p.mouse.wheel(0, b.y - 100); await p.waitForTimeout(400); const c = await p.locator(".chart").first().boundingBox(); for (let x = 60; x < c.width - 20 && !(await p.locator(".chart-tip").count()); x += 6) for (const y of [40, 48, 56, 64]) await p.mouse.move(c.x + x, c.y + y); if (!(await p.locator(".chart-tip").count())) throw new Error("no tip on the chart"); }],
  ["details", "tuning", click(".tabs a:nth-child(2)")], ["details", "families", click(".tabs a:nth-child(3)")], ["details", "conditions", click(".tabs a:nth-child(4)")],
  ["unreadable", "answer", open("#/answer")], ["unreadable", "conditions", open("#/details?tab=conditions")],
  ["plan", "browse", async (p) => { await p.locator(".fold summary").click(); await p.locator(".add .btn").first().click(); await p.waitForFunction(() => document.querySelector(".add input").value.endsWith(".gguf")); }],
  ["settings", "window", click(".add .btn")],
  ["settings", "browse", async (p) => { await click(".add .btn")(p); await p.locator(".settings .warn-text").waitFor(); if (!(await p.evaluate(() => document.activeElement.matches(".add [type=submit]")))) throw new Error("the next step does not have the focus"); }],
  ["settings-pick", "open", async (p) => { await click(".add .btn")(p); await p.locator(".banner").waitFor(); }],
  ["settings", "report", report(".settings [class=row] > .btn")], ["settings", "report-saved", async (p) => { await report(".settings [class=row] > .btn")(p); await click("dialog .primary")(p); await p.getByText("omnitalon-report-").waitFor(); }],
  ["settings", "report-github", async (p) => { await report(".settings [class=row] > .btn")(p); await click("dialog footer .btn")(p); await p.locator("dialog a.btn").waitFor(); }],
  ["settings", "stop", click(".settings > section:last-child .danger")], ["settings", "quit", async (p) => { await click(".settings > section:last-child .danger")(p); await click("dialog .danger")(p); }],
];
// The program answers with an error on purpose there: the browser writes it in its console.
const EXPECTED = { lost: /Failed to load resource/, denied: /401/, need: /409/, first: /409/, mac: /409/, nocard: /409/, polling: /EventSource|MIME/ };

(async () => {
  const { serve } = await import("../mock/server.mjs"), { SCENARIOS } = await import("../mock/scenarios.mjs");
  const server = await serve(), base = `http://127.0.0.1:${server.address().port}`;
  const jobs = [];
  for (const [w, h] of SIZES) for (const lang of LANGS) for (const theme of THEMES) {
    for (const s of Object.keys(SCENARIOS)) jobs.push({ s, name: s, w, h, lang, theme });
    for (const [s, n, act] of MORE) jobs.push({ s, name: `${s}+${n}`, act, w, h, lang, theme });
  }
  const todo = jobs.filter((j) => !only || only.includes(j.name) || only.includes(j.s));
  if (!only) rmSync(out, { recursive: true, force: true });
  mkdirSync(out, { recursive: true });
  const browser = await chromium.launch();
  const total = todo.length;
  let failed = 0;
  const one = async ({ s, name, act, w, h, lang, theme }) => {
    const ctx = await browser.newContext({ viewport: { width: w, height: h }, locale: lang === "fr" ? "fr-FR" : "en-US", colorScheme: theme, reducedMotion: "reduce" });
    const page = await ctx.newPage(), bad = [];
    page.on("console", (m) => { if (m.type() === "error" && !(EXPECTED[s]?.test(m.text()) || (name.endsWith("+add") && /400/.test(m.text())))) bad.push(m.text()); });
    page.on("pageerror", (e) => bad.push(String(e)));
    page.on("request", (r) => { if (!r.url().startsWith(base)) bad.push(`outside: ${r.url()}`); });
    try {
      await page.goto(`${base}/?scenario=${s}`);
      await page.locator("h1").first().waitFor({ timeout: 8000 });
      await page.locator(".skeleton").first().waitFor({ state: "detached", timeout: 8000 }).catch(() => bad.push("still loading"));
      await page.waitForTimeout(250);
      if (act) await act(page);
      const seen = await page.evaluate(() => ({ wide: document.documentElement.scrollWidth - innerWidth, text: document.body.innerText, lang: document.documentElement.lang, title: document.title, h1: document.querySelectorAll("h1").length }));
      if (seen.wide > 0) bad.push(`horizontal scroll: ${seen.wide} px`);
      if (seen.lang !== lang) bad.push(`language ${seen.lang}`);
      if (seen.h1 !== 1) bad.push(`${seen.h1} titles`);
      const key = /\b(app|nav|steps?|common|unit|help|pc|need|plan|reason|run|phase|live|bench|out|answer|home|details|settings|gone|fault|variant|set|family)\.[a-z][\w.]+\b|\{\w+\}|undefined|NaN/.exec(seen.text.replace(/\S+\.(txt|gguf|exe|com|org|co|cpp|yml)\b/g, ""));
      if (key) bad.push(`raw text: ${key[0]}`);
      const minus = /[-−]1\s(Mo|MB|Go|GB|s)\b/.exec(seen.text);
      if (minus) bad.push(`an unreadable value is shown: ${minus[0]}`);
      await page.screenshot({ path: join(out, `${name}-${w}-${lang}-${theme}.png`) });
      if (!act && theme === "light") await page.screenshot({ path: join(out, `${name}-${w}-${lang}-${theme}-full.png`), fullPage: true });
    } catch (e) { bad.push(String(e).split("\n")[0]); }
    if (bad.length) { failed++; console.log(`FAILED ${name} ${w}x${h} ${lang} ${theme}: ${[...new Set(bad)].slice(0, 3).join(" | ")}`); }
    await ctx.close();
  };
  await Promise.all(Array.from({ length: 4 }, async () => { for (let j; (j = todo.shift()); ) await one(j); }));
  await browser.close();
  server.closeAllConnections();
  server.close();
  console.log(failed ? `${failed} of ${total} failed` : `${total} captures, no fault: ${out}`);
  process.exit(failed ? 1 : 0);
})();
