import type fr from "./i18n/fr.json";
import type { Fault, NeedID } from "./api.ts";

export type Lang = "fr" | "en";
export type Key = keyof typeof fr;
/** Base of a key that has a _one and a _other form. */
export type PluralKey = Key extends infer K ? (K extends `${infer B}_other` ? B : never) : never;
export type Params = Record<string, string | number>;

const GIB = 1024;

export function pickLang(setting: string, browser: readonly string[]): Lang {
  if (setting === "fr" || setting === "en") return setting;
  const first = browser.map((l) => l.slice(0, 2)).find((l) => l === "fr" || l === "en");
  return first === "fr" ? "fr" : "en";
}

/** Texts and formats of a language. Numbers and units come from Intl; sentences from the JSON file. On a Mac, the sentence
 *  "mac.<key>" takes the place of <key> when there is one, and the others say Mac for PC. */
export function makeI18n(lang: Lang, texts: Record<string, string>, mac = false) {
  const locale = lang === "fr" ? "fr-FR" : "en-US";
  const plural = new Intl.PluralRules(locale);
  const cache = new Map<string, Intl.NumberFormat>();
  const nf = (o: Intl.NumberFormatOptions) => {
    const k = JSON.stringify(o);
    let f = cache.get(k);
    if (!f) cache.set(k, (f = new Intl.NumberFormat(locale, o)));
    return f;
  };
  const num = (x: number, digits = 0) => nf({ maximumFractionDigits: digits }).format(x);
  const unit = (x: number, u: string, digits = 0) => nf({ style: "unit", unit: u, unitDisplay: "short", maximumFractionDigits: digits }).format(x);
  const fill = (s: string, p?: Params) => s.replace(/\{(\w+)\}/g, (m, k: string) => (p && k in p ? (typeof p[k] === "number" ? num(p[k]) : String(p[k])) : m));

  const has = (k: string): k is Key => k in texts;
  const text = (k: string) => (mac ? texts[`mac.${k}`] ?? texts[k]?.replace(/\bPC(s?)\b/g, "Mac$1") : texts[k]);
  const t = (k: Key, p?: Params) => fill(text(k) ?? k, p);
  const n = (k: PluralKey, count: number, p?: Params) => t(`${k}_${plural.select(count) === "one" ? "one" : "other"}` as Key, { n: count, ...p });

  /** 1 h 5 min, 25 min, 9.4 s. From ten minutes up, to the nearest five: an estimate is not a stopwatch. */
  const dur = (s: number) => {
    if (s < 20) return unit(s, "second", 1);
    if (s < 60) return unit(s, "second");
    let min = Math.round(s / 60);
    if (min >= 10) min = Math.round(min / 5) * 5;
    const h = Math.floor(min / 60);
    return [h && unit(h, "hour"), (min % 60 || !h) && unit(min % 60, "minute")].filter(Boolean).join(" ");
  };
  /** A measured time, to the second under ten minutes. */
  const took = (s: number) => {
    const r = Math.round(s);
    return r < 60 || r >= 600 ? dur(s) : [unit(Math.floor(r / 60), "minute"), r % 60 && unit(r % 60, "second")].filter(Boolean).join(" ");
  };
  /** Sizes are given in MiB and shown as Windows shows them. */
  const size = (mib: number) => (mib < 1000 ? unit(mib, "megabyte") : unit(mib / GIB, "gigabyte", mib / GIB < 100 ? 1 : 0));
  const list = (xs: string[]) => new Intl.ListFormat(locale, { type: "conjunction" }).format(xs);
  const pct = (x: number, digits = 0) => nf({ style: "percent", maximumFractionDigits: digits }).format(x);

  return {
    lang, t, n, has, num, unit, dur, took, size, pct,
    /** A score that rounding would push to the threshold keeps a decimal. */
    score: (x: number, threshold = 0) => pct(x, x < threshold && Math.round(x * 100) >= Math.round(threshold * 100) ? 1 : 0),
    tps: (x: number) => t("unit.tps", { x: num(x, x < 20 ? 1 : 0) }),
    date: (iso: string) => {
      const d = new Date(iso);
      return isNaN(+d) ? iso : new Intl.DateTimeFormat(locale, { dateStyle: "long", timeStyle: "short" }).format(d);
    },
    list,
    /** The sentence of a fault: the one of its reason, the one that needs its values, or the plain one. */
    fault: (f: Fault) => {
      const p: Params = {}, k = `fault.${f.code}`;
      for (const [name, v] of Object.entries(f.params ?? {})) {
        if (Array.isArray(v)) p[name] = v.length ? list(v.map((x) => String(x).replace(/\.exe$/i, ""))) : t("pc.programs.others");
        else if (name.endsWith("_mib")) { if (Number(v) >= 0) p[name.slice(0, -4)] = size(Number(v)); } // "used_mib" fills {used}
        else p[name] = v as string | number;
      }
      const why = p.why ?? p.reason;
      const full = has(`${k}.with`) ? t(`${k}.with` as Key, p) : "{";
      return !full.includes("{") ? full : t(has(`${k}.${why}`) ? (`${k}.${why}` as Key) : has(k) ? k : "fault.internal");
    },
    out: (f: Fault) => t(has(`out.${f.code}`) ? (`out.${f.code}` as Key) : "out.other"),
    need: (id: NeedID | "", model: string) => (id ? t("answer.title", { need: t(`need.for.${id}`), model }) : t("answer.title.default", { model })),
    /** The words for a list of engine settings; a name this version does not know is shown as it is. */
    settings: (list: string[] | null | undefined) => (!list?.length ? t("set.none") : list.map((s) => setting(s, t)).join(" + ")),
  };
}
export type I18n = ReturnType<typeof makeI18n>;

function setting(name: string, t: (k: Key, p?: Params) => string): string {
  const [kind, value = ""] = name.split("/");
  switch (kind) {
    case "ub": return t("set.ub", { x: Number(value) || value });
    case "cache": return t("set.cache");
    case "spec": return value === "mtp" ? t("set.mtp") : value === "ngram" ? t("set.ngram") : name;
    case "placement": return t("set.placement", { x: value.replace(/\D/g, "") });
    case "experts": return value === "all" ? t("set.experts.all") : t("set.experts", { x: value.replace(/\D/g, "") });
    case "ctx": return t("set.ctx");
    case "think": return t("set.think");
    case "flash_attn": return t("set.flash");
    case "temp": case "top_k": case "top_p": case "min_p": case "presence_penalty": case "repeat_penalty": return t("set.sampling", { x: name });
    case "threads": return t("set.threads", { x: value });
    default: return name;
  }
}
