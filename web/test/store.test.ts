import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run } from "../src/api.ts";

const tick = () => new Promise((r) => setTimeout(r, 5));

test("a slow answer never covers what the stream said meanwhile", async () => {
  const heard: Record<string, (e: { data: string }) => void> = {};
  Object.assign(globalThis, {
    document: { hidden: false, addEventListener() {} },
    EventSource: class { addEventListener(name: string, f: (e: { data: string }) => void) { heard[name] = f; } close() {} },
    fetch: async () => new Response(JSON.stringify({ id: 1, state: "running" })),
  });
  const { connect, getState, takeRun } = await import("../src/store.ts");
  connect();
  await tick();
  assert.equal(getState().run?.state, "running");

  let answer = (_: Run) => {};
  const slow = takeRun(() => new Promise<Run>((r) => { answer = r; }));
  heard.run({ data: '{"id":1,"state":"paused"}' });
  answer({ id: 1, state: "running" } as Run);
  assert.equal((await slow).state, "running");
  assert.equal(getState().run?.state, "paused");

  // nothing newer was said: the answer of a call counts
  await takeRun(async () => ({ id: 1, state: "stopping" }) as Run);
  assert.equal(getState().run?.state, "stopping");
});
