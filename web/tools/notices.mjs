// The notices of everything inside the program, in one text the interface serves itself: THIRD_PARTY.md and licenses/ of the
// repository, then the parts of this folder that end up in the page.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const web = fileURLToPath(new URL("..", import.meta.url)), repo = join(web, "..");
const PARTS = ["@fontsource-variable/archivo", "echarts", "react", "react-dom", "scheduler", "tslib", "zrender"];

const files = (dir) => readdirSync(dir).sort().flatMap((f) => { const p = join(dir, f); return statSync(p).isDirectory() ? files(p) : [p]; });
const block = (title, text) => `\n${"=".repeat(100)}\n${title}\n${"=".repeat(100)}\n\n${text.trim()}\n`;

/** The parts of the page and their license files. */
export function parts() {
  return PARTS.map((name) => {
    const dir = join(web, "node_modules", name), pkg = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
    const texts = readdirSync(dir).filter((f) => /^(licen[cs]e|notice|copyrightnotice)/i.test(f)).map((f) => join(dir, f)).flatMap((p) => (statSync(p).isDirectory() ? files(p) : [p]));
    if (!texts.length) throw new Error(`${name}: no license text`);
    return { name, title: `${name} ${pkg.version} (${pkg.license})`, texts };
  });
}

const escape = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
export function notices() {
  const list = parts(), text = [
    readFileSync(join(repo, "THIRD_PARTY.md"), "utf8"),
    `\n## In the interface\n\n${list.map((p) => `- ${p.title}`).join("\n")}\n`,
    ...list.map((p) => block(p.title, p.texts.map((f) => readFileSync(f, "utf8")).join("\n\n"))),
    ...(existsSync(join(repo, "licenses")) ? files(join(repo, "licenses")).map((f) => block(f.slice(repo.length + 1), readFileSync(f, "utf8"))) : []),
  ].join("\n");
  return `<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark"><title>Omnitalon</title></head><body><pre>${escape(text)}</pre></body></html>\n`;
}

/** Vite plugin: /third-party.html while developing, and in dist/. */
export const noticesPlugin = () => ({
  name: "notices",
  configureServer: (s) => void s.middlewares.use("/third-party.html", (_, res) => { res.setHeader("Content-Type", "text/html; charset=utf-8"); res.end(notices()); }),
  generateBundle() { this.emitFile({ type: "asset", fileName: "third-party.html", source: notices() }); },
});
