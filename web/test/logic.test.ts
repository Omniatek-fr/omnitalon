import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run, Trial } from "../src/api.ts";
import { href, landing, parseRoute, reachable } from "../src/route.ts";
import { shareURL } from "../src/share.ts";

const run = (state: string) => ({ state }) as Run, trial = (state: string) => ({ state }) as Trial;

test("the page opens where the user was", () => {
  assert.equal(landing(run("none"), []), "pc");
  assert.equal(landing(run("paused"), [trial("done")]), "trials"); // resumed after an interruption
  assert.equal(landing(run("running"), []), "trials");
  assert.equal(landing(run("none"), [trial("abandoned")]), "pc");
  assert.equal(landing(run("none"), [trial("done")]), "home");
});

test("an address goes to its screen, an unknown one to none", () => {
  const r = parseRoute(href("details", { id: 3, tab: "tuning" }));
  assert.equal(r.screen, "details");
  assert.equal(r.q.get("id"), "3");
  assert.equal(parseRoute("#t=secret").screen, "");
});

test("the steps before the trials close while a trial is open", () => {
  assert.equal(reachable("trials", "running", "chat", false).plan, false);
  assert.equal(reachable("answer", "none", "chat", true).plan, true);
  assert.equal(reachable("pc", "none", "", false).plan, false);
});

test("the form receives the text as the user left it", () => {
  const url = "https://github.com/o/r/issues/new?template=card.yml&details=PC+%3A+a+%26+b";
  const share = { text: "PC : a & b", url };
  assert.equal(shareURL(share, share.text), url);
  assert.equal(new URL(shareURL(share, "PC : c")).searchParams.get("details"), "PC : c");
  assert.equal(new URL(shareURL(share, "PC : c")).searchParams.get("template"), "card.yml");
  assert.ok(shareURL(share, "é ".repeat(5000)).length <= 6000);
});
