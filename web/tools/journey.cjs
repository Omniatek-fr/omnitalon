// Goes through the whole program with "omnitalon --demo", as a user does, in a real browser: the five steps, a stop, a resume, a
// reload, a second tab, the launch, the details, the settings, the end. Fails on a console error, a request to the outside, a
// horizontal scroll, a text left as a key, or a step that does not come.
//   node tools/journey.cjs <omnitalon program> [--out=folder] [--lang=fr,en] [--size=1366x768,1093x614] [--formula=full]
const { execSync, spawn } = require("node:child_process");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
let chromium;
for (const where of ["playwright", `${process.env.HOME}/.local/lib/node_modules/playwright`]) try { ({ chromium } = require(where)); break; } catch { /* next */ }
if (!chromium) ({ chromium } = require(join(execSync("npm root -g").toString().trim(), "playwright")));

const arg = (n, or) => process.argv.find((a) => a.startsWith(`--${n}=`))?.split("=")[1] ?? or;
const program = process.argv[2], out = arg("out", join(__dirname, "../shots/journey")), formula = arg("formula", "full");
const langs = arg("lang", "fr,en").split(","), sizes = arg("size", "1366x768,1093x614").split(",").map((s) => s.split("x").map(Number));

async function journey(browser, lang, [w, h]) {
  const child = spawn(program, ["--demo", "--no-browser"], { stdio: ["ignore", "pipe", "inherit"] });
  const ended = new Promise((r) => child.on("exit", (code) => r(code)));
  const url = await new Promise((ok, ko) => { let s = ""; child.stdout.on("data", (d) => { s += d; const m = /http:\S+/.exec(s); if (m) ok(m[0]); }); setTimeout(() => ko(new Error("no address")), 15000).unref(); });
  const base = new URL(url).origin, bad = [], where = `${lang} ${w}x${h}`;
  const ctx = await browser.newContext({ viewport: { width: w, height: h }, locale: lang === "fr" ? "fr-FR" : "en-US", reducedMotion: "reduce" });
  const watch = (p) => {
    p.on("console", (m) => { if (m.type() === "error") bad.push(m.text()); });
    p.on("pageerror", (e) => bad.push(String(e)));
    p.on("requestfailed", (r) => { if (!/ERR_ABORTED/.test(r.failure()?.errorText ?? "")) bad.push(`failed: ${r.method()} ${r.url()}`); });
    p.on("request", (r) => { if (!r.url().startsWith(base) && !/^http:\/\/127\.0\.0\.1:2111\d\//.test(r.url())) bad.push(`outside: ${r.url()}`); });
  };
  let n = 0;
  const shot = async (p, name) => {
    await p.locator(".skeleton").first().waitFor({ state: "detached", timeout: 8000 }).catch(() => bad.push(`${name}: still loading`));
    await p.waitForTimeout(250);
    const seen = await p.evaluate(() => ({ wide: document.documentElement.scrollWidth - innerWidth, text: document.body.innerText, h1: document.querySelectorAll("h1").length, lang: document.documentElement.lang }));
    if (seen.wide > 0) bad.push(`${name}: horizontal scroll of ${seen.wide} px`);
    if (seen.h1 !== 1 || seen.lang !== lang) bad.push(`${name}: ${seen.h1} titles, language ${seen.lang}`);
    const key = /\b(app|nav|steps?|common|unit|help|pc|need|plan|reason|run|phase|live|bench|out|answer|home|details|settings|gone|fault|variant|set|family)\.[a-z][\w.]+\b|\{\w+\}|undefined|NaN/.exec(seen.text.replace(/\S+\.(txt|gguf|exe|com|org|co|cpp|yml|json)\b/g, ""));
    if (key) bad.push(`${name}: raw text ${key[0]}`);
    await p.screenshot({ path: join(out, `${lang}-${w}-${String(++n).padStart(2, "0")}-${name}.png`) });
  };
  const at = (p, screen, ms = 10000) => p.waitForFunction((s) => location.hash.startsWith(`#/${s}`), screen, { timeout: ms });
  try {
    const page = await ctx.newPage();
    watch(page);
    await page.goto(url);
    await at(page, "pc");
    await shot(page, "pc");
    if ((await page.evaluate(() => location.href)).includes("#t=")) bad.push("the key stays in the address");
    await page.locator(".gobar .primary").click();
    await at(page, "need");
    await page.locator(".need-grid label").first().click();
    await shot(page, "need");
    await page.locator(".gobar .primary").click();
    await at(page, "plan");
    await shot(page, "plan");
    if (formula !== "full") await page.locator(`input[value="${formula}"]`).check({ force: true });
    // a model is removed, then put back
    await page.locator(".model button.small-btn").last().click();
    await page.locator(".model.off").first().waitFor();
    await shot(page, "plan-removed");
    await page.locator(".model.off button.small-btn").first().click();
    await page.locator(".model.off").first().waitFor({ state: "detached" });
    await page.locator(".gobar .primary").click();
    await at(page, "trials");
    await page.waitForTimeout(2500);
    await shot(page, "download");
    await page.locator(".bench, table, [class*=bench]").first().waitFor({ timeout: 90000 });
    await page.waitForTimeout(1500);
    await shot(page, "trials");

    await page.reload();
    await at(page, "trials");
    await shot(page, "reloaded");
    const second = await ctx.newPage(); // a second tab of the same browser shares the session
    watch(second);
    await second.goto(base);
    await at(second, "trials");
    await shot(second, "second-tab");
    await second.close();
    const stranger = await browser.newContext(), refused = await stranger.newPage(); // another browser has no key
    await refused.goto(base);
    await refused.locator("main.gone").waitFor({ timeout: 8000 }).catch(() => bad.push("a page without a key is not refused"));
    await stranger.close();

    await page.locator(".gobar .btn.danger").click();
    await shot(page, "stop");
    await page.locator("dialog .danger").click();
    await page.locator(".gobar .primary").waitFor({ timeout: 8000 });
    await shot(page, "paused");
    await page.locator(".gobar .primary").click();
    await page.waitForTimeout(1500);
    await shot(page, "resumed");
    await at(page, "answer", 300000); // the end of the trial brings the answer
    await shot(page, "answer");
    await page.screenshot({ path: join(out, `${lang}-${w}-answer-full.png`), fullPage: true });

    await page.locator(".launch .big-btn").click();
    const open = page.locator(".launch a.big-btn");
    await open.waitFor({ timeout: 10000 });
    await shot(page, "launched");
    const [chat] = await Promise.all([ctx.waitForEvent("page"), open.click()]);
    await chat.waitForLoadState();
    if (!/Omnitalon|llama/i.test(await chat.title())) bad.push("the chat page does not open");
    await chat.close();
    await page.locator(".launch .danger").click();
    await page.locator(".launch button.big-btn").waitFor({ timeout: 10000 });
    await page.locator(".launch .btn:nth-child(3)").click();
    await shot(page, "command");
    await page.keyboard.press("Escape");
    for (const [i, name] of [[2, "export"], [3, "share"], [4, "clean"]]) {
      await page.locator(`.next > li:nth-child(${i}) button`).click();
      await shot(page, name);
      if (name === "clean") {
        await page.locator("dialog .primary").click();
        await page.waitForTimeout(400);
        await shot(page, "clean-list");
      }
      await page.keyboard.press("Escape");
      await page.locator("dialog").waitFor({ state: "detached" });
    }
    await page.locator(".next > li:nth-child(1) a").click();
    await at(page, "details");
    await page.locator(".chart canvas").first().waitFor({ timeout: 8000 });
    await shot(page, "details");
    for (const i of [2, 3, 4]) {
      await page.locator(`.tabs a:nth-child(${i})`).click();
      if (i === 2) await page.locator(".chart canvas").first().waitFor({ timeout: 8000 });
      await shot(page, `details-${i}`);
    }
    await page.goto(`${base}/`);
    await at(page, "home");
    await shot(page, "home");
    await page.evaluate(() => { location.hash = "#/settings"; });
    await shot(page, "settings");
    await page.locator(".settings .row button").first().click(); // the diagnostic file, which the demo does not write
    await page.locator("dialog textarea").waitFor({ timeout: 60000 });
    if (!/Demo card/.test(await page.locator("dialog textarea").inputValue())) bad.push("the diagnostic file does not describe the PC");
    await page.locator("dialog .primary").click();
    await page.getByText("(demo) omnitalon-report.txt").waitFor({ timeout: 8000 });
    await shot(page, "diagnostic");
    await page.keyboard.press("Escape");
    await page.locator("dialog").waitFor({ state: "detached" });
    await page.locator(".settings > section:last-child .danger").click();
    await page.locator("dialog .danger").click();
    await page.locator("main.gone").waitFor();
    await shot(page, "quit");
    const code = await Promise.race([ended, new Promise((r) => setTimeout(() => r("still running"), 10000))]);
    if (code !== 0) bad.push(`the program ends with ${code}`);
  } catch (e) {
    bad.push(String(e).split("\n").slice(0, 3).join(" "));
    const p = ctx.pages()[0];
    if (p) await p.screenshot({ path: join(out, `${lang}-${w}-failed.png`) }).catch(() => {});
  }
  child.kill();
  await ended;
  await ctx.close();
  console.log(bad.length ? `FAILED ${where}\n  ${[...new Set(bad)].join("\n  ")}` : `ok ${where}, ${n} captures`);
  return bad.length === 0;
}

(async () => {
  if (!program) throw new Error("usage: node tools/journey.cjs <omnitalon program>");
  mkdirSync(out, { recursive: true });
  const browser = await chromium.launch();
  const all = await Promise.all(langs.flatMap((l) => sizes.map((s) => journey(browser, l, s)))); // each has its own port
  await browser.close();
  process.exit(all.every(Boolean) ? 0 : 1);
})();
