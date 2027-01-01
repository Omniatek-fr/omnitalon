import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { FORMULAS, LENGTHS, NEEDS, PRIORITIES } from "../src/api.ts";
import { makeI18n, pickLang, type PluralKey } from "../src/i18n.ts";
import { STEPS } from "../src/route.ts";

const read = (p: string) => readFileSync(new URL(p, import.meta.url), "utf8");
const texts = { fr: JSON.parse(read("../src/i18n/fr.json")) as Record<string, string>, en: JSON.parse(read("../src/i18n/en.json")) as Record<string, string> };
const params = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join();

test("both languages have the same keys and the same values to fill in", () => {
  assert.deepEqual(Object.keys(texts.fr).sort(), Object.keys(texts.en).sort());
  for (const [k, v] of Object.entries(texts.fr)) {
    assert.ok(v.trim() && texts.en[k].trim(), `${k} is empty`);
    assert.equal(params(v), params(texts.en[k]), k);
  }
});

test("every code of the contract has a sentence in both languages", () => {
  const section = read("../../docs/architecture.md").split("## Codes")[1];
  const codes = [...section.split("Every code")[0].matchAll(/`([a-z]+\.[a-z0-9]+|internal)`/g)].map((m) => m[1]);
  assert.ok(codes.length >= 24, `only ${codes.length} codes found`);
  for (const c of codes) for (const lang of ["fr", "en"] as const) assert.ok(texts[lang][`fault.${c}`], `${lang}: fault.${c}`);
});

test("typography: real apostrophes, and no line break before French punctuation", () => {
  for (const lang of ["fr", "en"] as const) for (const [k, v] of Object.entries(texts[lang])) assert.doesNotMatch(v, /'/, `${lang}: ${k}`);
  for (const [k, v] of Object.entries(texts.fr)) {
    assert.doesNotMatch(v, / [:;?!%»]|« /, k);
    assert.doesNotMatch(v.replace(/https?:\S+|D:\\/g, ""), /[a-zà-ÿ][:;?!%]/i, k);
  }
});

// Every value a key can be built from: `plan.${formula}` covers plan.express, plan.full and plan.night, and nothing else.
const RUN = ["engine", "download", "triage", "quality", "tune", "control", "done", "none", "stopping", "paused"];
const BUILT: Record<string, readonly string[]> = {
  "step.*": STEPS, "steps.*": ["done", "current", "todo"], "gone.*.title": ["lost", "denied", "quit"], "gone.*.text": ["lost", "denied", "quit"],
  "pc.title.*": ["busy", "card", "ram", "nothing", "unknown", "blind"], "pc.sub.*": ["card", "ram", "integrated", "nothing", "unknown"],
  "need.*": [...NEEDS, ...LENGTHS, ...PRIORITIES, "alone", "shared"], "need.*.d": [...NEEDS, ...LENGTHS, ...PRIORITIES, "alone", "shared"], "need.for.*": NEEDS, "need.keep.*": ["card", "ram"], "need.lang.*": ["fr", "en"],
  "plan.*": FORMULAS, "plan.*.d": FORMULAS, "plan.fit.*": ["card", "spill", "ram"],
  "run.title.*": [...RUN, "failed"], "run.why.*": RUN, "phase.*": RUN.slice(0, 6), "live.*": ["", "load", "read", "think", "write"],
  "answer.*": ["faster", "fairer"], "answer.where.*": ["card", "spill", "ram"], "shell.*": ["powershell", "cmd", "bash"], "share.title.*": ["card", "problem"],
  "details.tab.*": ["models", "tuning", "families", "conditions"], "trial.state.*": ["done", "running", "paused", "abandoned", "failed"],
  "variant.*": ["cuda13", "cuda12", "vulkan", "metal", "cpu"], "settings.lang.*": ["auto", "fr", "en"], "pick.title.*": ["folder", "model"],
};
// what the engine, the bank or a newer program may name: any value
const OPEN = ["mac.*", "fault.*", "out.*", "family.*", "help.*.t", "help.*.s", "help.*.m"];

test("no text is left unused", () => {
  const dir = (d: string): string => readdirSync(new URL(d, import.meta.url), { withFileTypes: true }).map((f) => (f.isDirectory() ? dir(`${d}${f.name}/`) : /\.tsx?$/.test(f.name) ? read(`${d}${f.name}`) : "")).join("\n");
  const src = dir("../src/"), used = new Set<string>();
  for (const k of new Set([...src.matchAll(/`([a-z]+\.(?:[\w.]|\$\{[^}`]*\})+)`/g)].map((m) => m[1].replace(/\$\{[^}]*\}/g, "*")))) {
    if (OPEN.includes(k)) continue;
    assert.ok(BUILT[k], `${k}: say here which values it takes`);
    for (const v of BUILT[k]) { assert.ok(k.replace("*", v) in texts.fr, `${k} has no text for "${v}"`); used.add(k.replace("*", v)); }
  }
  const unused = Object.keys(texts.fr).filter((k) => {
    if (k.startsWith("mac.")) return !(k.slice(4) in texts.fr); // takes the place of another
    if (/^(fault|out|family|reason)\./.test(k) || used.has(k) || src.includes(`"${k.replace(/_(one|other)$/, "")}"`)) return false;
    return !(k.startsWith("help.") && src.includes(`"${k.split(".")[1]}"`));
  });
  assert.deepEqual(unused, []);
});

test("numbers and units follow the language", () => {
  const fr = makeI18n("fr", texts.fr), en = makeI18n("en", texts.en), flat = (s: string) => s.replace(/\s/g, " ");
  assert.equal(flat(fr.size(10_445)), "10,2 Go");
  assert.equal(flat(en.size(10_445)), "10.2 GB");
  assert.equal(flat(fr.dur(3900)), "1 h 5 min");
  assert.equal(flat(fr.dur(1500)), "25 min");
  assert.equal(flat(fr.dur(60)), "1 min");
  assert.equal(flat(fr.took(208)), "3 min 28 s");
  assert.equal(flat(fr.took(9.42)), "9,4 s");
  assert.equal(flat(fr.pct(0.88)), "88 %");
  // 84.7 % must not read as 85 % when 85 % is what is asked
  assert.equal(flat(fr.score(0.847, 0.85)), "84,7 %");
  assert.equal(flat(fr.score(0.85, 0.85)), "85 %");
  assert.equal(flat(fr.n("answer.out" as PluralKey, 0)), "0 modèle écarté");
  assert.equal(flat(en.n("answer.out" as PluralKey, 0)), "0 models set aside");
});

test("a Mac has its own words, and shares its memory", () => {
  const fr = makeI18n("fr", texts.fr, true), en = makeI18n("en", texts.en, true);
  assert.match(fr.t("pc.title.card", { x: 5 }), /dans la mémoire de ton Mac/);
  assert.match(en.t("pc.present_other", { n: 2 }), /already on your Mac$/);
  assert.match(fr.fault({ code: "engine.macos", params: { found: "12.7", need: "13.3" } }), /macOS 12\.7, .* macOS 13\.3/);
  assert.match(en.fault({ code: "engine.intel", params: { why: "rosetta" } }), /made for Intel/);
  for (const i of [fr, en]) for (const k of Object.keys(texts.fr)) if (!k.startsWith("mac.")) assert.doesNotMatch(i.t(k as "pc.card"), /\bPCs?\b/, k);
});

test("a code or a setting this version does not know still gives words", () => {
  const fr = makeI18n("fr", texts.fr);
  assert.equal(fr.fault({ code: "engine.new" }), texts.fr["fault.internal"]);
  assert.equal(fr.fault({ code: "path.wrong", params: { why: "network" } }), texts.fr["fault.path.wrong.network"]);
  assert.equal(fr.fault({ code: "path.wrong", params: { why: "new" } }), texts.fr["fault.path.wrong"]);
  assert.match(fr.fault({ code: "model.reach", params: { ctx: 65536 } }), /65\s536/);
  assert.equal(fr.fault({ code: "model.reach" }), texts.fr["fault.model.reach"]);
  const busy = { used_mib: 6451, total_mib: 8192, fits_mib: 5200 }, flat = (s: string) => s.replace(/\s/g, " ");
  assert.match(flat(fr.fault({ code: "card.busy", params: { ...busy, programs: ["ollama.exe", "game"] } })), /6,3 Go sur 8 Go .* par ollama et game\..* 5,1 Go/);
  assert.match(fr.fault({ code: "card.busy", params: { ...busy, programs: [] } }), /par d’autres programmes\./);
  assert.equal(fr.fault({ code: "card.busy", params: { used_mib: -1, programs: ["game"] } }), texts.fr["fault.card.busy"]);
  assert.equal(fr.out({ code: "engine.new" }), texts.fr["out.other"]);
  assert.equal(fr.settings(["zz/9"]), "zz/9");
  assert.equal(fr.settings([]), texts.fr["set.none"]);
});

test("the language is the one chosen, else the first one of the browser that exists", () => {
  assert.equal(pickLang("en", ["fr-FR"]), "en");
  assert.equal(pickLang("", ["de-DE", "fr-CA", "en"]), "fr");
  assert.equal(pickLang("", ["de-DE"]), "en");
});
